package bot

import (
	"context"
	"encoding/hex"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// ClaimDaemonWatcher leases one due command or file watcher eligible to execute on machineID.
// Shared official machines never execute host command/file probes.
func (s *Service) ClaimDaemonWatcher(ctx context.Context, workspaceID, machineID string) (DaemonWatcherClaim, error) {
	now := s.now().UTC()
	leaseCutoff := now.Add(-WatcherClaimLease)

	return withAPITxValue(ctx, s, func(tx pgx.Tx) (DaemonWatcherClaim, error) {
		var machineKind string
		var localOwner *string
		if err := tx.QueryRow(ctx, `
			SELECT kind, owner_user_id::text
			FROM machines
			WHERE workspace_id = $1 AND id = $2 AND revoked_at IS NULL`,
			workspaceID, machineID).Scan(&machineKind, &localOwner); err != nil {
			if sqlkit.IsNotFound(err) {
				return DaemonWatcherClaim{}, v1.NewAPIError(v1.ErrUnauthorized, map[string]any{"reason": "machine_revoked"})
			}
			return DaemonWatcherClaim{}, unavailable()
		}
		if machineKind == "official" {
			return DaemonWatcherClaim{Assigned: false}, nil
		}

		row, err := sqlkit.QueryOne(ctx, tx, `
			SELECT w.id::text, w.workspace_id::text, w.agent_id::text, w.name, w.kind, w.target,
			       w.config, w.filter, w.prompt, w.slot_id, w.interval_minutes, w.enabled,
			       w.last_digest, w.last_snapshot, w.last_checked_at, w.last_changed_at, w.last_error,
			       w.next_check_at, w.skip_unchanged_count, w.skip_filtered_count, w.trigger_count,
			       w.created_by_kind, w.created_by_id, coalesce(w.origin_user_id::text, ''),
			       w.version, w.created_at, w.updated_at
			FROM agent_bot_watchers w
			JOIN agent_bots b ON b.workspace_id = w.workspace_id AND b.agent_id = w.agent_id
			JOIN agents a ON a.workspace_id = w.workspace_id AND a.id = w.agent_id
			WHERE w.workspace_id = $1
			  AND w.kind IN ('command', 'file')
			  AND (
			      w.force_run_requested_at IS NOT NULL
			      OR (w.enabled AND NOT b.autonomy_paused AND w.next_check_at IS NOT NULL AND w.next_check_at <= $3)
			  )
			  AND (w.claimed_at IS NULL OR w.claimed_at <= $4)
			  AND b.enabled AND a.enabled AND a.deleted_at IS NULL AND a.archived_at IS NULL
			  AND (
			      (w.slot_id = '' AND (
			          a.machine_id = $2::uuid
			          OR (a.runtime_kind = 'local' AND a.machine_id IS NULL AND a.created_by = $5::uuid)
			          OR EXISTS (
			              SELECT 1 FROM jsonb_array_elements(coalesce(a.runtime_pool->'slots', '[]'::jsonb)) AS s
			              WHERE coalesce((s->>'enabled')::boolean, true)
			                AND coalesce(s->>'runtime_kind', '') <> 'official'
			                AND (
			                    s->>'machine_id' = $2::text
			                    OR (s->>'runtime_kind' = 'local' AND coalesce(s->>'machine_id', '') = '' AND a.created_by = $5::uuid)
			                )
			          )
			      ))
			      OR (w.slot_id <> '' AND (
			          EXISTS (
			              SELECT 1 FROM jsonb_array_elements(coalesce(a.runtime_pool->'slots', '[]'::jsonb)) AS s
			              WHERE s->>'id' = w.slot_id
			                AND coalesce((s->>'enabled')::boolean, true)
			                AND coalesce(s->>'runtime_kind', '') <> 'official'
			                AND (
			                    s->>'machine_id' = $2::text
			                    OR (s->>'runtime_kind' = 'local' AND coalesce(s->>'machine_id', '') = '' AND a.created_by = $5::uuid)
			                )
			          )
			          OR (w.slot_id = 'slot-1' AND jsonb_array_length(coalesce(a.runtime_pool->'slots', '[]'::jsonb)) = 0 AND (
			              a.machine_id = $2::uuid
			              OR (a.runtime_kind = 'local' AND a.machine_id IS NULL AND a.created_by = $5::uuid)
			          ))
			      ))
			  )
			ORDER BY (w.force_run_requested_at IS NOT NULL) DESC, coalesce(w.next_check_at, w.force_run_requested_at) ASC, w.id ASC
			LIMIT 1
			FOR UPDATE OF w SKIP LOCKED`,
			scanWatcherRow, workspaceID, machineID, now, leaseCutoff, localOwner)
		if sqlkit.IsNotFound(err) {
			return DaemonWatcherClaim{Assigned: false}, nil
		}
		if err != nil {
			return DaemonWatcherClaim{}, unavailable()
		}

		if _, err := tx.Exec(ctx, `
			UPDATE agent_bot_watchers
			SET claimed_at = $3, claimed_by_machine_id = $4::uuid
			WHERE workspace_id = $1 AND id = $2`, workspaceID, row.ID, now, machineID); err != nil {
			return DaemonWatcherClaim{}, internalErr()
		}

		timeoutSec := row.Config.TimeoutSeconds
		if timeoutSec <= 0 {
			timeoutSec = DefaultCommandWatcherTimeoutSeconds
		}
		return DaemonWatcherClaim{
			Assigned: true,
			Watcher: &DaemonWatcherTask{
				ID:             row.ID,
				AgentID:        row.AgentID,
				Name:           row.Name,
				Kind:           row.Kind,
				Target:         row.Target,
				Config:         row.Config,
				LastDigest:     row.LastDigest,
				LastSnapshot:   row.LastSnapshot,
				MaxBytes:       MaxHTTPWatcherBytes,
				TimeoutSeconds: timeoutSec,
			},
		}, nil
	})
}

// ReportDaemonWatcher ingests the SHA-256 digest and bounded snapshot/diff reported by a Daemon.
func (s *Service) ReportDaemonWatcher(ctx context.Context, workspaceID, machineID, watcherID string, report DaemonWatcherReport, meta RequestMeta) (WatcherRunResult, error) {
	if _, err := uuid.Parse(watcherID); err != nil {
		return WatcherRunResult{}, notFound("watcher")
	}
	errMsg := strings.TrimSpace(report.Error)
	digest := strings.ToLower(strings.TrimSpace(report.Digest))
	if errMsg == "" {
		if len(digest) != 64 {
			return WatcherRunResult{}, invalid("digest", "invalid_sha256")
		}
		if _, err := hex.DecodeString(digest); err != nil {
			return WatcherRunResult{}, invalid("digest", "invalid_sha256")
		}
	}
	rawBody := []byte(truncateUTF8Bytes(report.Snapshot, MaxWatcherReportSnapshotBytes))
	probe := watcherProbeOutcome{
		Digest:   digest,
		RawBody:  rawBody,
		Snapshot: sanitizeSnapshotUTF8(rawBody, MaxWatcherSnapshotBytes),
		Diff:     truncateUTF8Bytes(strings.ReplaceAll(strings.ToValidUTF8(report.Diff, "\uFFFD"), "\x00", ""), MaxWatcherDiffBytes),
		Error:    truncateRunes(errMsg, MaxWatcherErrorRunes),
	}

	agentID, err := sqlkit.QueryScalar[string](ctx, s.pool, `
		SELECT agent_id::text FROM agent_bot_watchers
		WHERE workspace_id = $1 AND id = $2 AND kind IN ('command', 'file')`,
		workspaceID, watcherID)
	if sqlkit.IsNotFound(err) {
		return WatcherRunResult{}, notFound("watcher")
	}
	if err != nil {
		return WatcherRunResult{}, unavailable()
	}

	return s.applyWatcherProbe(ctx, workspaceID, agentID, watcherID, machineID, probe,
		systemEventSource("machine:"+machineID), meta)
}
