package bot

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/agent"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

func (s *Service) requireStageHumanMember(ctx context.Context, workspaceID string, actor Actor) error {
	if actor.Kind != "user" {
		return forbidden("stage_human_only")
	}
	if _, err := uuid.Parse(actor.UserID); err != nil {
		return forbidden("origin_user_required")
	}
	isMember, err := sqlkit.QueryScalar[bool](ctx, s.pool, `
		SELECT EXISTS (
			SELECT 1 FROM workspace_members
			WHERE workspace_id = $1 AND user_id = $2 AND removed_at IS NULL
		)`, workspaceID, actor.UserID)
	if err != nil {
		return unavailable()
	}
	if !isMember {
		return v1.NewAPIError(v1.ErrWorkspaceScope, nil)
	}
	return nil
}

func loadUserDisplayName(ctx context.Context, q sqlkit.Querier, userID string) string {
	name, _ := sqlkit.QueryScalar[string](ctx, q, `
		SELECT coalesce(nullif(display_name, ''), email, '')
		FROM users WHERE id = $1`, userID)
	return name
}

func (s *Service) resolveVirtualDesktopStageTarget(
	ctx context.Context,
	workspaceID, agentID, sessionName string,
	item agent.Agent,
	cfg botRow,
) (string, string, bool, error) {
	if !v1.IsVirtualDesktopStageSession(sessionName) || normalizeDesktopSource(cfg.DesktopSource) == v1.DesktopSourceLocal {
		return "", sessionName, false, nil
	}
	var leaseID, leaseMachineID string
	qErr := s.pool.QueryRow(ctx, `
		SELECT id::text, machine_id::text
		FROM virtual_desktop_instances
		WHERE workspace_id = $1 AND agent_id = $2 AND state <> 'removing'
		LIMIT 1`, workspaceID, agentID).Scan(&leaseID, &leaseMachineID)
	if qErr == nil && leaseID != "" && leaseMachineID != "" {
		leaseSession := v1.VirtualDesktopInstanceStageSession(leaseID)
		if sessionName == v1.VirtualDesktopStageSession || strings.EqualFold(sessionName, leaseSession) {
			return leaseMachineID, leaseSession, true, nil
		}
	} else if qErr != nil && !sqlkit.IsNotFound(qErr) {
		return "", "", false, unavailable()
	}
	if sessionName != v1.VirtualDesktopStageSession || item.RuntimeKind == "official" || normalizeDesktopSource(cfg.DesktopSource) == v1.DesktopSourcePool || cfg.DesktopMachineID != "" {
		return "", "", false, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"reason":       "vdesktop_not_leased",
			"session_name": sessionName,
		})
	}
	return "", sessionName, false, nil
}

func (s *Service) verifyStageMachine(ctx context.Context, workspaceID, machineID string, actor Actor, allowSharedDesktopPool bool) (string, error) {
	var machineName, machineKind, daemonState, ownerUserID string
	var lastSeen, revokedAt *time.Time
	err := s.pool.QueryRow(ctx, `
		SELECT name, kind, daemon_state, coalesce(owner_user_id::text, ''), last_seen_at, revoked_at
		FROM machines
		WHERE workspace_id = $1 AND id = $2`,
		workspaceID, machineID).Scan(&machineName, &machineKind, &daemonState, &ownerUserID, &lastSeen, &revokedAt)
	if sqlkit.IsNotFound(err) {
		return "", v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"reason": "machine_not_found", "machine_id": machineID,
		})
	}
	if err != nil {
		return "", unavailable()
	}
	if machineKind == "official" {
		return "", v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"reason": "official_runtime_host", "machine_id": machineID,
		})
	}
	if !allowSharedDesktopPool && machineKind == "desktop" && (ownerUserID == "" || ownerUserID != actor.UserID) {
		return "", forbidden("desktop_machine_owner_only")
	}
	if machineKind != "user" && machineKind != "desktop" {
		return "", v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"reason": "machine_unsupported", "machine_id": machineID,
		})
	}
	if revokedAt != nil {
		return "", v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"reason": "machine_revoked", "machine_id": machineID,
		})
	}
	offlineAfter := s.offlineAfter
	if offlineAfter <= 0 {
		offlineAfter = DefaultMachineOfflineAfter
	}
	if lastSeen == nil || lastSeen.Before(s.now().UTC().Add(-offlineAfter)) {
		return "", v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"reason": "machine_offline", "machine_id": machineID, "daemon_state": daemonState,
		})
	}
	return machineName, nil
}

func (s *Service) resolveTopicAgentMachineID(ctx context.Context, workspaceID, topicID string, item agent.Agent) (string, error) {
	runMachineID, err := sqlkit.QueryScalar[string](ctx, s.pool, `
		SELECT coalesce(machine_id::text, '')
		FROM runs
		WHERE workspace_id = $1 AND topic_id = $2 AND agent_id = $3 AND machine_id IS NOT NULL
		ORDER BY CASE WHEN state IN ('leased', 'running') THEN 0 ELSE 1 END, created_at DESC
		LIMIT 1`, workspaceID, topicID, item.ID)
	if err != nil && !sqlkit.IsNotFound(err) {
		return "", unavailable()
	}
	if runMachineID != "" {
		return runMachineID, nil
	}
	return s.resolveBotMachineID(ctx, workspaceID, item, botRow{})
}

func (s *Service) resolveBotMachineID(ctx context.Context, workspaceID string, item agent.Agent, cfg botRow) (string, error) {
	activeMachineID, err := sqlkit.QueryScalar[string](ctx, s.pool, `
		SELECT coalesce(machine_id::text, '')
		FROM runs
		WHERE workspace_id = $1 AND agent_id = $2
		  AND state IN ('leased', 'running') AND machine_id IS NOT NULL
		ORDER BY created_at DESC
		LIMIT 1`, workspaceID, item.ID)
	if err != nil && !sqlkit.IsNotFound(err) {
		return "", unavailable()
	}
	if activeMachineID != "" {
		return activeMachineID, nil
	}
	if cfg.WakeSlotID != "" {
		for _, slot := range item.RuntimePool.Slots {
			if slot.ID == cfg.WakeSlotID && slot.Enabled && slot.MachineID != "" {
				return slot.MachineID, nil
			}
		}
	}
	var fallbackSlotMachine string
	for _, slot := range item.RuntimePool.Slots {
		if !slot.Enabled || slot.MachineID == "" {
			continue
		}
		if slot.Runtime != nil && slot.Runtime.MachineState == "online" && slot.RuntimeKind != "official" {
			return slot.MachineID, nil
		}
		if fallbackSlotMachine == "" && slot.RuntimeKind != "official" {
			fallbackSlotMachine = slot.MachineID
		}
	}
	if fallbackSlotMachine != "" {
		return fallbackSlotMachine, nil
	}
	if item.MachineID != "" {
		return item.MachineID, nil
	}
	for _, slot := range item.RuntimePool.Slots {
		if slot.Enabled && slot.MachineID != "" {
			return slot.MachineID, nil
		}
	}
	return "", nil
}

// WriteStageAudit appends a tamper-evident audit entry for remote stage control or screenshot actions.
func (s *Service) WriteStageAudit(ctx context.Context, workspaceID, actorKind, actorID, agentID, action string, details map[string]any, meta RequestMeta) {
	if s == nil || s.pool == nil {
		return
	}
	aCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	if err := audit.Write(aCtx, s.pool, audit.Entry{
		WorkspaceID: workspaceID,
		ActorKind:   actorKind,
		ActorID:     actorID,
		Action:      action,
		TargetKind:  "agent",
		TargetID:    agentID,
		RequestID:   meta.RequestID,
		TraceID:     meta.TraceID,
		Details:     details,
	}); err != nil {
		s.logger.Warn("bot_stage_audit_failed", "action", action, "agent_id", agentID, "error", err.Error())
	}
}
