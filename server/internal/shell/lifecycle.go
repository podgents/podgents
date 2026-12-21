package shell

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

type closeAuditRow struct {
	sessionID   string
	workspaceID string
	actorKind   string
	actorID     string
	targetKind  string
	machineName string
	clusterName string
	namespace   string
	pod         string
}

// Exit records the shell process result and closes the session. Output frames stay until the
// gateway has read them so trailing command output is not lost.
func (s *Service) Exit(ctx context.Context, machineID, sessionID string, exitCode int, errorCode, detail string) error {
	return s.exitSession(ctx, machineID, sessionID, exitCode, errorCode, detail)
}

func (s *Service) exitSession(ctx context.Context, machineID, sessionID string, exitCode int, errorCode, detail string) error {
	now := s.now()
	var changed bool
	err := s.runTx(ctx, func(tx pgx.Tx) error {
		var (
			state string
			err   error
		)
		if machineID != "" {
			state, err = sqlkit.QueryScalar[string](ctx, tx, `
				SELECT state FROM shell_sessions WHERE id = $1 AND machine_id = $2 FOR UPDATE`, sessionID, machineID)
		} else {
			state, err = sqlkit.QueryScalar[string](ctx, tx, `
				SELECT state FROM shell_sessions WHERE id = $1 FOR UPDATE`, sessionID)
		}
		if err != nil {
			if sqlkit.IsNotFound(err) {
				return errNotFound("shell_session_not_found")
			}
			return errUnavailable()
		}
		if state == stateClosed {
			return nil
		}
		if _, err := tx.Exec(ctx, `
			UPDATE shell_sessions
			SET state = 'closed', close_reason = 'exited',
			    exit_code = $3, error_code = NULLIF($4, ''), error_detail = NULLIF($5, ''),
			    command = '',
			    closed_at = coalesce(closed_at, $2), last_seen_at = $2, version = version + 1
			WHERE id = $1`,
			sessionID, now, exitCode, truncate(errorCode, 64), truncate(detail, 500)); err != nil {
			return errUnavailable()
		}
		if err := s.writeCloseAudit(ctx, tx, sessionID, "exited", &exitCode, errorCode); err != nil {
			return errUnavailable()
		}
		changed = true
		return nil
	})
	if err != nil {
		return err
	}
	if changed {
		s.publishBoth(sessionID)
	}
	return nil
}

// Close closes a session and drops its transport frames. Closing an already closed session is a no-op.
func (s *Service) Close(ctx context.Context, sessionID, reason string) error {
	reason = truncate(reason, 64)
	now := s.now()
	err := s.runTx(ctx, func(tx pgx.Tx) error {
		state, err := sqlkit.QueryScalar[string](ctx, tx, `
			SELECT state FROM shell_sessions WHERE id = $1 FOR UPDATE`, sessionID)
		if err != nil {
			if sqlkit.IsNotFound(err) {
				return errNotFound("shell_session_not_found")
			}
			return errUnavailable()
		}
		if state != stateClosed {
			if _, err := tx.Exec(ctx, `
				UPDATE shell_sessions
				SET state = 'closed', close_reason = $2, command = '', closed_at = $3, version = version + 1
				WHERE id = $1`, sessionID, reason, now); err != nil {
				return errUnavailable()
			}
			if err := s.writeCloseAudit(ctx, tx, sessionID, reason, nil, ""); err != nil {
				return errUnavailable()
			}
		}
		if _, err := tx.Exec(ctx, `DELETE FROM shell_frames WHERE session_id = $1`, sessionID); err != nil {
			return errUnavailable()
		}
		return nil
	})
	if err != nil {
		return err
	}
	s.publishBoth(sessionID)
	return nil
}

func (s *Service) writeCloseAudit(ctx context.Context, db sqlkit.Querier, sessionID, reason string, exitCode *int, errorCode string) error {
	row, err := sqlkit.QueryOne(ctx, db, `
		SELECT s.id, s.workspace_id, s.actor_kind, s.actor_id, s.target_kind,
		       coalesce(m.name, ''), coalesce(c.name, ''), coalesce(s.namespace, ''), coalesce(s.pod_name, '')
		FROM shell_sessions s
		LEFT JOIN machines m ON m.id = s.machine_id
		LEFT JOIN clusters c ON c.id = s.cluster_id
		WHERE s.id = $1`, scanCloseAuditRow, sessionID)
	if err != nil {
		return err
	}
	return writeCloseAuditEntry(ctx, db, row, reason, exitCode, errorCode)
}

func scanCloseAuditRow(row sqlkit.Scanner) (closeAuditRow, error) {
	var item closeAuditRow
	err := row.Scan(&item.sessionID, &item.workspaceID, &item.actorKind, &item.actorID, &item.targetKind,
		&item.machineName, &item.clusterName, &item.namespace, &item.pod)
	return item, err
}

func writeCloseAuditEntry(ctx context.Context, db audit.Execer, row closeAuditRow, reason string, exitCode *int, errorCode string) error {
	details := map[string]any{
		"session_id": row.sessionID, "reason": reason, "error_code": errorCode,
		"target": formatTargetRef(row.targetKind, row.machineName, row.clusterName, row.namespace, row.pod),
	}
	if exitCode != nil {
		details["exit_code"] = *exitCode
	}
	return audit.Write(ctx, db, audit.Entry{
		WorkspaceID: row.workspaceID, ActorKind: row.actorKind, ActorID: row.actorID,
		Action: "shell.close", TargetKind: row.targetKind, TargetID: row.sessionID,
		Details: details,
	})
}

// StartReaper closes expired or abandoned sessions until ctx ends.
func (s *Service) StartReaper(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = 30 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.reap(ctx)
		}
	}
}

// ReapOnce runs one reaper pass; exported for tests and graceful shutdown checks.
func (s *Service) ReapOnce(ctx context.Context) {
	s.reap(ctx)
}

func (s *Service) reap(ctx context.Context) {
	now := s.now()
	s.closeAbandoned(ctx, "expired",
		`state IN ('queued', 'claimed') AND expires_at <= $3`, now, now)
	s.closeAbandoned(ctx, "daemon_lost",
		`state = 'claimed' AND machine_id IS NOT NULL AND coalesce(last_seen_at, claimed_at, created_at) < $3`,
		now, now.Add(-s.opts.DaemonSilence))
	s.closeAbandoned(ctx, "pod_exec_lost",
		`state = 'claimed' AND machine_id IS NULL AND coalesce(last_seen_at, claimed_at, created_at) < $3`,
		now, now.Add(-s.opts.DaemonSilence))
	s.closeAbandoned(ctx, "client_lost",
		`state = 'claimed' AND coalesce(reader_seen_at, claimed_at, created_at) < $3`,
		now, now.Add(-s.opts.ReaderSilence))
	if _, err := s.pool.Exec(ctx, `
		DELETE FROM shell_frames
		WHERE session_id IN (
			SELECT id FROM shell_sessions WHERE state = 'closed' AND closed_at < $1
		)`, now.Add(-time.Hour)); err != nil {
		s.opts.Logger.Warn("shell_reaper_failed", "stage", "frames", "error", err.Error())
	}
}

// closeAbandoned closes matching sessions, bulk-deletes their frames, and writes close audits.
func (s *Service) closeAbandoned(ctx context.Context, reason, condition string, now, cutoff time.Time) {
	ids, err := sqlkit.QueryScalars[string](ctx, s.pool, `
		UPDATE shell_sessions
		SET state = 'closed', close_reason = $1, command = '', closed_at = $2, version = version + 1
		WHERE `+condition+`
		RETURNING id`, reason, now, cutoff)
	if err != nil {
		s.opts.Logger.Warn("shell_reaper_failed", "stage", reason, "error", err.Error())
		return
	}
	if len(ids) == 0 {
		return
	}
	for _, id := range ids {
		s.publishBoth(id)
	}
	if _, err := s.pool.Exec(ctx, `DELETE FROM shell_frames WHERE session_id = ANY($1::uuid[])`, ids); err != nil {
		s.opts.Logger.Warn("shell_reaper_failed", "stage", "frames", "error", err.Error())
	}
	auditRows, err := sqlkit.QueryAllCap(ctx, s.pool, len(ids), `
		SELECT s.id, s.workspace_id, s.actor_kind, s.actor_id, s.target_kind,
		       coalesce(m.name, ''), coalesce(c.name, ''), coalesce(s.namespace, ''), coalesce(s.pod_name, '')
		FROM shell_sessions s
		LEFT JOIN machines m ON m.id = s.machine_id
		LEFT JOIN clusters c ON c.id = s.cluster_id
		WHERE s.id = ANY($1::uuid[])`, scanCloseAuditRow, ids)
	if err != nil {
		s.opts.Logger.Warn("shell_reaper_audit_failed", "stage", reason, "error", err.Error())
		return
	}
	for _, row := range auditRows {
		if err := writeCloseAuditEntry(ctx, s.pool, row, reason, nil, ""); err != nil {
			s.opts.Logger.Warn("shell_reaper_audit_failed", "session_id", row.sessionID, "error", err.Error())
		}
	}
}
