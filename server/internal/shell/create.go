package shell

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// Create validates the target, creates a queued session, and starts pod exec when targeting a pod.
func (s *Service) Create(ctx context.Context, in CreateInput) (Session, error) {
	if s == nil || s.pool == nil {
		return Session{}, errUnavailable()
	}
	if strings.TrimSpace(in.CreatedBy) == "" {
		return Session{}, v1.NewAPIError(v1.ErrUnauthorized, nil)
	}
	if in.ActorKind != "agent" {
		in.ActorKind = "user"
	}
	if in.Term == "" {
		in.Term = "xterm-256color"
	}
	if in.Cols < 0 || in.Rows < 0 {
		return Session{}, errTargetInvalid("terminal_size_invalid", "")
	}
	if len(in.Command) > 4096 {
		return Session{}, errTargetInvalid("command_too_long", "")
	}

	now := s.now()
	machineID := in.Target.MachineID
	var podCredential ExecCredential
	if in.Target.Kind == KindPod {
		if in.Target.ClusterID == "" {
			return Session{}, errTargetInvalid("cluster_missing", "")
		}
		var err error
		podCredential, err = s.execCredential(ctx, in.Target.WorkspaceID, in.Target.ClusterID)
		if err != nil {
			return Session{}, err
		}
		machineID = ""
	} else if machineID == "" {
		return Session{}, errTargetInvalid("machine_missing", "")
	}

	session, err := runTxValue(ctx, s, func(tx pgx.Tx) (Session, error) {
		var machineName string
		if machineID != "" {
			var err error
			machineName, err = s.lockAndCheckMachine(ctx, tx, in.Target.WorkspaceID, machineID, now)
			if err != nil {
				return Session{}, err
			}
		} else if err := s.lockAndCheckCluster(ctx, tx, in.Target.WorkspaceID, in.Target.ClusterID); err != nil {
			return Session{}, err
		}

		sessionID := uuid.NewString()
		var clusterID, namespace, podName, container any
		if in.Target.Kind == KindPod {
			clusterID = sqlkit.NullString(in.Target.ClusterID)
			namespace = sqlkit.NullString(in.Target.Namespace)
			podName = sqlkit.NullString(in.Target.Pod)
			container = sqlkit.NullString(in.Target.Container)
		}
		session, err := sqlkit.QueryOne(ctx, tx, `
			INSERT INTO shell_sessions (
				id, workspace_id, created_by, actor_kind, actor_id, target_kind, machine_id,
				cluster_id, namespace, pod_name, container, command, term, tty, cols, rows,
				client_addr, expires_at
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18)
			RETURNING `+sessionColumns, scanSession,
			sessionID, in.Target.WorkspaceID, in.CreatedBy, in.ActorKind, in.ActorID, in.Target.Kind, sqlkit.NullString(machineID),
			clusterID, namespace, podName, container, in.Command, in.Term, in.TTY, in.Cols, in.Rows,
			in.ClientAddr, now.Add(s.opts.SessionTTL))
		if err != nil {
			return Session{}, errUnavailable()
		}
		session.Target.MachineName = machineName
		session.Target.ClusterName = in.Target.ClusterName

		auditDetails := map[string]any{
			"session_id": sessionID, "target": formatTargetRef(in.Target.Kind, machineName, in.Target.ClusterName, in.Target.Namespace, in.Target.Pod),
			"cluster_id": in.Target.ClusterID,
			"namespace":  in.Target.Namespace, "pod": in.Target.Pod, "container": in.Target.Container,
			"command_given": in.Command != "", "command_bytes": len(in.Command), "client_addr": in.ClientAddr,
		}
		if machineID != "" {
			auditDetails["machine_id"] = machineID
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: in.Target.WorkspaceID, ActorKind: in.ActorKind, ActorID: in.ActorID,
			Action: "shell.open", TargetKind: in.Target.Kind, TargetID: sessionID,
			RequestID: in.Meta.RequestID, TraceID: in.Meta.TraceID,
			Details: auditDetails,
		}); err != nil {
			return Session{}, errUnavailable()
		}
		return session, nil
	})
	if err != nil {
		return Session{}, err
	}
	if in.Target.Kind == KindPod {
		s.startPodSession(session, podCredential)
	} else {
		s.hub.publish(claimSignalKey(session.WorkspaceID, machineID))
	}
	return session, nil
}

func (s *Service) lockAndCheckMachine(ctx context.Context, tx pgx.Tx, workspaceID, machineID string, now time.Time) (string, error) {
	var machineName, daemonState, machineKind string
	var lastSeen, revoked *time.Time
	err := tx.QueryRow(ctx, `
		SELECT name, daemon_state, last_seen_at, revoked_at, kind
		FROM machines
		WHERE workspace_id = $1 AND id = $2
		FOR UPDATE`, workspaceID, machineID).Scan(&machineName, &daemonState, &lastSeen, &revoked, &machineKind)
	if err != nil {
		if sqlkit.IsNotFound(err) {
			return "", errNotFound("machine_not_found")
		}
		return "", errUnavailable()
	}
	if machineKind != "user" && machineKind != "desktop" {
		return "", v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"reason": "official_runtime_host", "machine_id": machineID,
			"detail": "the official runtime host cannot be used as a terminal target",
		})
	}
	if revoked != nil {
		return "", v1.NewAPIError(v1.ErrPrecondition, map[string]any{"reason": "machine_revoked", "machine_id": machineID})
	}
	if lastSeen == nil || lastSeen.Before(now.Add(-s.opts.OfflineAfter)) {
		return "", v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"reason": "machine_offline", "machine_id": machineID, "daemon_state": daemonState,
			"detail": "the machine Daemon is not reporting; start it and retry",
		})
	}
	open, err := sqlkit.QueryScalar[int](ctx, tx, `
		SELECT count(*) FROM shell_sessions
		WHERE machine_id = $1 AND state IN ('queued', 'claimed')`, machineID)
	if err != nil {
		return "", errUnavailable()
	}
	if open >= s.opts.MaxSessionsPerMachine {
		return "", v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason": "machine_shell_limit", "limit": s.opts.MaxSessionsPerMachine, "machine_id": machineID,
		})
	}
	return machineName, nil
}

func (s *Service) lockAndCheckCluster(ctx context.Context, tx pgx.Tx, workspaceID, clusterID string) error {
	// Lock the cluster row so concurrent creates cannot race on the open-session cap.
	if _, err := sqlkit.QueryScalar[string](ctx, tx, `
		SELECT id FROM clusters
		WHERE workspace_id = $1 AND id = $2
		  AND detached_at IS NULL AND destroyed_at IS NULL
		FOR UPDATE`, workspaceID, clusterID); err != nil {
		if sqlkit.IsNotFound(err) {
			return errNotFound("cluster_not_found")
		}
		return errUnavailable()
	}
	open, err := sqlkit.QueryScalar[int](ctx, tx, `
		SELECT count(*) FROM shell_sessions
		WHERE cluster_id = $1 AND state IN ('queued', 'claimed')`, clusterID)
	if err != nil {
		return errUnavailable()
	}
	if open >= s.opts.MaxSessionsPerCluster {
		return v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason": "cluster_shell_limit", "limit": s.opts.MaxSessionsPerCluster, "cluster_id": clusterID,
		})
	}
	return nil
}

// execCredential loads short-lived exec credentials for a pod session.
func (s *Service) execCredential(ctx context.Context, workspaceID, clusterID string) (ExecCredential, error) {
	if s.opts.ExecCredential == nil {
		return ExecCredential{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"reason": "pod_exec_unavailable", "detail": "cluster exec credentials are not configured",
		})
	}
	credential, err := s.opts.ExecCredential(ctx, workspaceID, clusterID)
	if err != nil {
		return ExecCredential{}, err
	}
	if credential.APIServer == "" || credential.Token == "" {
		return ExecCredential{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"reason": "pod_exec_credential_unavailable", "cluster_id": clusterID,
			"detail": "the cluster credential cannot be used to exec into pods",
		})
	}
	return credential, nil
}
