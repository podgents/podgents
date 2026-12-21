package vdesktoppool

import (
	"context"
	"strings"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

func validateGuestPath(guestPath string) (string, error) {
	trimmed := strings.TrimSpace(guestPath)
	if trimmed == "" || strings.ContainsRune(guestPath, 0) || strings.HasPrefix(trimmed, "-") {
		return "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "guest_path"})
	}
	return trimmed, nil
}

func (s *Service) touchInstanceActivity(ctx context.Context, workspaceID, desktopID string, markRunning bool) {
	now := s.now().UTC()
	if markRunning {
		_, _ = s.pool.Exec(ctx, `
			UPDATE virtual_desktop_instances SET state = 'running', last_activity_at = $3, updated_at = $3
			WHERE id = $1 AND workspace_id = $2 AND state <> 'removing'`, desktopID, workspaceID, now)
		return
	}
	_, _ = s.pool.Exec(ctx, `
		UPDATE virtual_desktop_instances SET last_activity_at = $3, updated_at = $3
		WHERE id = $1 AND workspace_id = $2 AND state <> 'removing'`, desktopID, workspaceID, now)
}

// ExecForBot automatically acquires/wakes the Bot's pool desktop and executes argv inside it.
func (s *Service) ExecForBot(
	ctx context.Context,
	workspaceID, agentID string,
	argv []string,
	workDir string,
	env []string,
	stdinBase64 string,
	timeoutSeconds int,
) (v1.VirtualDesktopCommandResult, v1.VirtualDesktopInstance, error) {
	if len(argv) == 0 || len(argv) > 256 {
		return v1.VirtualDesktopCommandResult{}, v1.VirtualDesktopInstance{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "argv"})
	}
	if timeoutSeconds <= 0 {
		timeoutSeconds = 120
	}
	if timeoutSeconds > 300 {
		timeoutSeconds = 300
	}
	inst, err := s.AcquireForBot(ctx, workspaceID, agentID, true)
	if err != nil {
		return v1.VirtualDesktopCommandResult{}, v1.VirtualDesktopInstance{}, err
	}
	spec := specFromInstance(inst)
	res, _, err := s.relay.Dispatch(ctx, workspaceID, inst.MachineID, v1.VirtualDesktopCommand{
		DesktopID:      inst.ID,
		Action:         v1.VirtualDesktopCmdExec,
		Spec:           &spec,
		Argv:           argv,
		WorkDir:        strings.TrimSpace(workDir),
		Env:            env,
		StdinBase64:    stdinBase64,
		TimeoutSeconds: timeoutSeconds,
	}, nil, s.claimTimeout)
	if err != nil {
		return v1.VirtualDesktopCommandResult{}, inst, err
	}
	s.touchInstanceActivity(ctx, workspaceID, inst.ID, true)
	return res, inst, nil
}

// CopyInForBot acquires/wakes the Bot's pool desktop and writes payload to guestPath.
func (s *Service) CopyInForBot(ctx context.Context, workspaceID, agentID, guestPath string, payload []byte) (int64, v1.VirtualDesktopInstance, error) {
	cleanPath, err := validateGuestPath(guestPath)
	if err != nil {
		return 0, v1.VirtualDesktopInstance{}, err
	}
	if int64(len(payload)) > MaxCopyPayloadBytes {
		return 0, v1.VirtualDesktopInstance{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "body", "reason": "file_too_large", "max_bytes": MaxCopyPayloadBytes,
		})
	}
	inst, err := s.AcquireForBot(ctx, workspaceID, agentID, true)
	if err != nil {
		return 0, v1.VirtualDesktopInstance{}, err
	}
	spec := specFromInstance(inst)
	res, _, err := s.relay.Dispatch(ctx, workspaceID, inst.MachineID, v1.VirtualDesktopCommand{
		DesktopID:      inst.ID,
		Action:         v1.VirtualDesktopCmdCopyIn,
		Spec:           &spec,
		GuestPath:      cleanPath,
		TimeoutSeconds: 120,
	}, payload, s.claimTimeout)
	if err != nil {
		return 0, inst, err
	}
	if !res.OK {
		return 0, inst, v1.NewAPIError(v1.ErrUnavailable, map[string]any{
			"reason": firstNonEmpty(res.ErrorCode, "copy_in_failed"),
			"detail": trimBounded(res.ErrorDetail, 240),
		})
	}
	s.touchInstanceActivity(ctx, workspaceID, inst.ID, false)
	return res.SizeBytes, inst, nil
}

// CopyOutForBot extracts guestPath from the Bot's active pool desktop.
func (s *Service) CopyOutForBot(ctx context.Context, workspaceID, agentID, guestPath string) ([]byte, v1.VirtualDesktopInstance, error) {
	cleanPath, err := validateGuestPath(guestPath)
	if err != nil {
		return nil, v1.VirtualDesktopInstance{}, err
	}
	inst, err := s.AcquireForBot(ctx, workspaceID, agentID, true)
	if err != nil {
		return nil, v1.VirtualDesktopInstance{}, err
	}
	spec := specFromInstance(inst)
	res, data, err := s.relay.Dispatch(ctx, workspaceID, inst.MachineID, v1.VirtualDesktopCommand{
		DesktopID:      inst.ID,
		Action:         v1.VirtualDesktopCmdCopyOut,
		Spec:           &spec,
		GuestPath:      cleanPath,
		TimeoutSeconds: 120,
	}, nil, s.claimTimeout)
	if err != nil {
		return nil, inst, err
	}
	if !res.OK {
		return nil, inst, v1.NewAPIError(v1.ErrUnavailable, map[string]any{
			"reason": firstNonEmpty(res.ErrorCode, "copy_out_failed"),
			"detail": trimBounded(res.ErrorDetail, 240),
		})
	}
	s.touchInstanceActivity(ctx, workspaceID, inst.ID, false)
	return data, inst, nil
}

// StopInstance puts one pooled desktop container to sleep while retaining its lease and home volume.
func (s *Service) StopInstance(ctx context.Context, workspaceID, desktopID, actorKind, actorID string, meta RequestMeta) (v1.VirtualDesktopInstance, error) {
	inst, err := s.getInstance(ctx, workspaceID, desktopID)
	if err != nil {
		return v1.VirtualDesktopInstance{}, err
	}
	if inst.MachineOnline {
		res, _, dispErr := s.relay.Dispatch(ctx, workspaceID, inst.MachineID, v1.VirtualDesktopCommand{
			DesktopID:      inst.ID,
			Action:         v1.VirtualDesktopCmdStop,
			TimeoutSeconds: 30,
		}, nil, s.claimTimeout)
		if dispErr != nil {
			return inst, dispErr
		}
		if !res.OK {
			return inst, v1.NewAPIError(v1.ErrUnavailable, map[string]any{
				"reason": firstNonEmpty(res.ErrorCode, "stop_failed"),
				"detail": trimBounded(res.ErrorDetail, 240),
			})
		}
	}
	now := s.now().UTC()
	_, _ = s.pool.Exec(ctx, `
		UPDATE virtual_desktop_instances
		SET state = 'sleeping', error_reason = '', error_detail = '', updated_at = $3
		WHERE id = $1 AND workspace_id = $2`, inst.ID, workspaceID, now)
	_ = audit.Write(ctx, s.pool, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: actorKind, ActorID: actorID,
		Action: "vdesktop.instance.stop", TargetKind: "virtual_desktop", TargetID: inst.ID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"machine_id": inst.MachineID, "agent_id": inst.AgentID},
	})
	return s.getInstance(ctx, workspaceID, inst.ID)
}

// ResetInstance stops one pooled desktop and wipes its persistent home volume while preserving the lease.
func (s *Service) ResetInstance(ctx context.Context, workspaceID, desktopID, actorKind, actorID string, meta RequestMeta) (v1.VirtualDesktopInstance, error) {
	inst, err := s.getInstance(ctx, workspaceID, desktopID)
	if err != nil {
		return v1.VirtualDesktopInstance{}, err
	}
	if !inst.MachineOnline {
		return inst, v1.NewAPIError(v1.ErrPrecondition, map[string]any{"reason": "machine_offline", "machine_id": inst.MachineID})
	}
	res, _, dispErr := s.relay.Dispatch(ctx, workspaceID, inst.MachineID, v1.VirtualDesktopCommand{
		DesktopID:      inst.ID,
		Action:         v1.VirtualDesktopCmdReset,
		TimeoutSeconds: 45,
	}, nil, s.claimTimeout)
	if dispErr != nil {
		return inst, dispErr
	}
	if !res.OK {
		return inst, v1.NewAPIError(v1.ErrUnavailable, map[string]any{
			"reason": firstNonEmpty(res.ErrorCode, "reset_failed"),
			"detail": trimBounded(res.ErrorDetail, 240),
		})
	}
	now := s.now().UTC()
	_, _ = s.pool.Exec(ctx, `
		UPDATE virtual_desktop_instances
		SET state = 'sleeping', error_reason = '', error_detail = '', last_activity_at = $3, updated_at = $3
		WHERE id = $1 AND workspace_id = $2`, inst.ID, workspaceID, now)
	_ = audit.Write(ctx, s.pool, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: actorKind, ActorID: actorID,
		Action: "vdesktop.instance.reset", TargetKind: "virtual_desktop", TargetID: inst.ID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"machine_id": inst.MachineID, "agent_id": inst.AgentID},
	})
	return s.getInstance(ctx, workspaceID, inst.ID)
}

// UpgradeInstance switches one pooled desktop to a target OCI image (or re-pulls the same tag
// when forcePull is set) while preserving its lease and persistent /home/podgents volume.
func (s *Service) UpgradeInstance(
	ctx context.Context,
	workspaceID, desktopID, actorKind, actorID, image string,
	forcePull bool,
	meta RequestMeta,
) (v1.VirtualDesktopInstance, error) {
	inst, err := s.getInstance(ctx, workspaceID, desktopID)
	if err != nil {
		return v1.VirtualDesktopInstance{}, err
	}
	if inst.State == v1.VirtualDesktopStateRemoving {
		return inst, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "vdesktop_removing"})
	}
	targetImage := strings.TrimSpace(image)
	if targetImage == "" {
		cfgRaw, qErr := sqlkit.QueryScalar[[]byte](ctx, s.pool, `
			SELECT virtual_desktop_pool_config
			FROM machines
			WHERE workspace_id = $1 AND id = $2`, workspaceID, inst.MachineID)
		if qErr == nil {
			targetImage = s.decodePoolConfig(cfgRaw).Image
		} else {
			targetImage = s.effectiveDefaultImage()
		}
	}
	validImage, err := v1.ValidateVirtualDesktopImage(targetImage)
	if err != nil {
		return inst, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field":  "image",
			"detail": err.Error(),
		})
	}
	previousImage := inst.Image
	applyLive := inst.State == v1.VirtualDesktopStateRunning || forcePull
	if applyLive {
		if !inst.MachineOnline {
			return inst, v1.NewAPIError(v1.ErrPrecondition, map[string]any{"reason": "machine_offline", "machine_id": inst.MachineID})
		}
		spec := specFromInstance(inst)
		spec.Image = validImage
		spec.ForcePull = forcePull
		res, _, dispErr := s.relay.Dispatch(ctx, workspaceID, inst.MachineID, v1.VirtualDesktopCommand{
			DesktopID:      inst.ID,
			Action:         v1.VirtualDesktopCmdEnsureStarted,
			Spec:           &spec,
			TimeoutSeconds: 600,
		}, nil, s.claimTimeout)
		if dispErr != nil {
			return inst, dispErr
		}
		if !res.OK {
			return inst, v1.NewAPIError(v1.ErrUnavailable, map[string]any{
				"reason": firstNonEmpty(res.ErrorCode, "upgrade_failed"),
				"detail": trimBounded(res.ErrorDetail, 240),
			})
		}
		now := s.now().UTC()
		_, _ = s.pool.Exec(ctx, `
			UPDATE virtual_desktop_instances
			SET image = $3, state = 'running', error_reason = '', error_detail = '', last_activity_at = $4, updated_at = $4
			WHERE id = $1 AND workspace_id = $2 AND state <> 'removing'`, inst.ID, workspaceID, validImage, now)
	} else {
		now := s.now().UTC()
		_, _ = s.pool.Exec(ctx, `
			UPDATE virtual_desktop_instances
			SET image = $3, updated_at = $4
			WHERE id = $1 AND workspace_id = $2 AND state <> 'removing'`, inst.ID, workspaceID, validImage, now)
	}
	_ = audit.Write(ctx, s.pool, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: actorKind, ActorID: actorID,
		Action: "vdesktop.instance.upgrade", TargetKind: "virtual_desktop", TargetID: inst.ID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{
			"machine_id":     inst.MachineID,
			"agent_id":       inst.AgentID,
			"previous_image": previousImage,
			"image":          validImage,
			"force_pull":     forcePull,
		},
	})
	return s.getInstance(ctx, workspaceID, inst.ID)
}

// ReleaseInstance marks a pooled desktop removing, triggers best-effort container+volume cleanup on
// the host Daemon (falling back to heartbeat ActiveInstanceIDs reconciliation when offline), and
// deletes the row so capacity returns to the workspace pool immediately.
func (s *Service) ReleaseInstance(ctx context.Context, workspaceID, desktopID, actorKind, actorID, reason string, meta RequestMeta) error {
	inst, err := s.getInstance(ctx, workspaceID, desktopID)
	if err != nil {
		return err
	}
	_, _ = s.pool.Exec(ctx, `
		UPDATE virtual_desktop_instances SET state = 'removing', updated_at = $3
		WHERE id = $1 AND workspace_id = $2`, inst.ID, workspaceID, s.now().UTC())
	return s.finalizeInstanceRemoval(ctx, inst, actorKind, actorID, reason, meta)
}

func (s *Service) finalizeInstanceRemoval(ctx context.Context, inst v1.VirtualDesktopInstance, actorKind, actorID, reason string, meta RequestMeta) error {
	if inst.MachineOnline {
		rmCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		_, _, rmErr := s.relay.Dispatch(rmCtx, inst.WorkspaceID, inst.MachineID, v1.VirtualDesktopCommand{
			DesktopID:      inst.ID,
			Action:         v1.VirtualDesktopCmdRemove,
			TimeoutSeconds: 20,
		}, nil, 5*time.Second)
		cancel()
		if rmErr != nil {
			s.logger.Warn("vdesktop_pool_remove_deferred", "desktop_id", inst.ID, "machine_id", inst.MachineID, "error", rmErr.Error())
		}
	}

	if _, err := s.pool.Exec(ctx, `
		DELETE FROM virtual_desktop_instances WHERE id = $1 AND workspace_id = $2`, inst.ID, inst.WorkspaceID); err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	_ = audit.Write(ctx, s.pool, audit.Entry{
		WorkspaceID: inst.WorkspaceID, ActorKind: actorKind, ActorID: actorID,
		Action: "vdesktop.instance.release", TargetKind: "virtual_desktop", TargetID: inst.ID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"machine_id": inst.MachineID, "agent_id": inst.AgentID, "reason": reason},
	})
	return nil
}
