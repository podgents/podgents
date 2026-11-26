// Skill auto-update.
//
// Semantics:
//   - Only repo/runtime-sourced skills can enable auto-update; the control plane periodically pulls the latest content per source.
//   - A new version is created only when content changes; unchanged content just records the sync time, with no empty version or binding change.
//   - A single skill's sync failure is recorded on that skill only (status=failed + reason) and does not interrupt other skills in the same round,
//     nor roll back existing content: after a failure the catalog still serves the last successful content and version.
//   - Sync does not change permission semantics: `workspace.skill.manage` still decides who can toggle it, and the audit records actor=system.
package skill

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
)

// Sync status values, matching the CHECK constraint in the migration.
const (
	SyncOK     = "ok"
	SyncFailed = "failed"
)

// DefaultAutoUpdateInterval is the minimum interval between two syncs of the same skill (used when unset or <= 0).
const DefaultAutoUpdateInterval = 15 * time.Minute

// autoUpdateTick is the loop check interval; it only discovers due entries, so a newly enabled skill syncs within a minute.
const autoUpdateTick = time.Minute

// autoUpdateBatch caps one sync round to avoid fetching too much remote content and stalling the loop.
const autoUpdateBatch = 200

// maxSyncErrorRunes limits the stored failure reason length (only reason codes, never upstream text).
const maxSyncErrorRunes = 200

// autoUpdateTarget is a skill to process in one sync round.
type autoUpdateTarget struct {
	WorkspaceID string
	SkillID     string
	Source      string
	Origin      map[string]any
	Version     int
	Description string
	Content     string
}

// AutoUpdateLoop periodically syncs due auto-update skills and exits when ctx is done.
func (s *Service) AutoUpdateLoop(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = DefaultAutoUpdateInterval
	}
	ticker := time.NewTicker(autoUpdateTick)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			_, _ = s.SyncAutoUpdate(ctx, interval)
		}
	}
}

// SyncAutoUpdate syncs due auto-update skills for this round and returns the number of skills that produced a new version.
// staleAfter is the minimum interval between two syncs of the same skill; <= 0 disables time filtering and syncs all immediately.
// Safe to call repeatedly: unchanged content causes no version writes.
func (s *Service) SyncAutoUpdate(ctx context.Context, staleAfter time.Duration) (int, error) {
	targets, err := s.autoUpdateTargets(ctx, staleAfter)
	if err != nil {
		return 0, err
	}
	bumped := 0
	for _, target := range targets {
		if ctx.Err() != nil {
			return bumped, nil
		}
		changed, err := s.syncOne(ctx, target)
		if err != nil {
			return bumped, err
		}
		if changed {
			bumped++
		}
	}
	return bumped, nil
}

// autoUpdateTargets fetches due skills for this round; never-synced skills come first.
func (s *Service) autoUpdateTargets(ctx context.Context, staleAfter time.Duration) ([]autoUpdateTarget, error) {
	query := `
		SELECT s.workspace_id, s.id, s.source, s.origin, s.version, s.description,
		       coalesce(v.content, '')
		FROM skills s
		LEFT JOIN skill_versions v ON v.skill_id = s.id AND v.version = s.version
		WHERE s.auto_update AND s.deleted_at IS NULL`
	args := []any{autoUpdateBatch}
	if staleAfter > 0 {
		query += ` AND (s.last_synced_at IS NULL OR s.last_synced_at < $2)`
		args = append(args, s.now().Add(-staleAfter))
	}
	query += ` ORDER BY s.last_synced_at NULLS FIRST, s.created_at LIMIT $1`

	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()
	out := make([]autoUpdateTarget, 0)
	for rows.Next() {
		var target autoUpdateTarget
		var originJSON []byte
		if err := rows.Scan(&target.WorkspaceID, &target.SkillID, &target.Source, &originJSON,
			&target.Version, &target.Description, &target.Content); err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		target.Origin = decodeOrigin(originJSON)
		out = append(out, target)
	}
	if err := rows.Err(); err != nil {
		return nil, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return out, nil
}

// syncOne syncs a single skill and reports whether a new version was produced.
func (s *Service) syncOne(ctx context.Context, target autoUpdateTarget) (bool, error) {
	fetched, err := s.latestContent(ctx, target)
	if err != nil {
		s.recordSync(ctx, target, SyncFailed, syncFailureReason(err))
		return false, nil
	}
	content := strings.TrimSpace(fetched.write.Content)
	description := strings.TrimSpace(fetched.write.Description)
	if content == strings.TrimSpace(target.Content) {
		// Content unchanged: record the sync time only, no empty version.
		s.recordSyncSuccess(ctx, target, contentHash(content), fetched.upstreamVersion)
		return false, nil
	}
	if content == "" {
		s.recordSync(ctx, target, SyncFailed, "skill_content_empty")
		return false, nil
	}
	return s.bumpFromSource(ctx, target, content, description, fetched.upstreamVersion)
}

// latestContent fetches the latest content by source: linked upstream URL first, then machine runtime snapshot.
func (s *Service) latestContent(ctx context.Context, target autoUpdateTarget) (importContent, error) {
	if rawURL, _ := target.Origin["url"].(string); strings.TrimSpace(rawURL) != "" {
		allowCustom, _ := target.Origin["custom"].(bool)
		return s.importFromSource(ctx, rawURL, allowCustom)
	}
	switch target.Source {
	case SourceRepo:
		return importContent{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "origin_missing"})
	case SourceRuntime:
		machineID, _ := target.Origin["machine_id"].(string)
		skillPath, _ := target.Origin["path"].(string)
		return s.importFromRuntime(ctx, target.WorkspaceID, machineID, skillPath)
	default:
		return importContent{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"reason": "auto_update_unsupported_source",
		})
	}
}

// bumpFromSource writes a new version from the latest content; the name stays unchanged to avoid binding and display drift.
// If the version was modified concurrently, skip this round and re-evaluate next round.
func (s *Service) bumpFromSource(ctx context.Context, target autoUpdateTarget,
	content, description, upstreamVersion string) (bool, error) {

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var version int
	var owner string
	err = tx.QueryRow(ctx, `
		SELECT version, created_by FROM skills
		WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL AND auto_update
		FOR UPDATE`, target.WorkspaceID, target.SkillID).Scan(&version, &owner)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		return false, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if version != target.Version {
		return false, nil
	}
	next := version + 1
	// Record the skill creator as version author: background sync has no logged-in user, but audit actor is still system.
	if _, err := tx.Exec(ctx, `
		INSERT INTO skill_versions (workspace_id, skill_id, version, content, created_by)
		VALUES ($1, $2, $3, $4, $5)`, target.WorkspaceID, target.SkillID, next, content, owner); err != nil {
		return false, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE skills SET
			version = $3,
			description = $4,
			last_synced_at = now(),
			last_sync_status = 'ok',
			last_sync_error = '',
			last_checked_at = now(),
			update_available = false,
			upstream_version = $5,
			upstream_hash = $6,
			last_check_error = '',
			updated_at = now()
		WHERE workspace_id = $1 AND id = $2`,
		target.WorkspaceID, target.SkillID, next, description, upstreamVersion, contentHash(content)); err != nil {
		return false, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: target.WorkspaceID, ActorKind: "system",
		Action: "workspace.skill.sync", TargetKind: "skill", TargetID: target.SkillID,
		Details: map[string]any{"version": next, "previous_version": version, "source": target.Source},
	}); err != nil {
		return false, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return false, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return true, nil
}

// recordSync updates only sync status, leaving content and version untouched.
func (s *Service) recordSync(ctx context.Context, target autoUpdateTarget, status, reason string) {
	reason = truncateRunes(reason, maxSyncErrorRunes)
	_, _ = s.pool.Exec(ctx, `
		UPDATE skills SET last_synced_at = now(), last_sync_status = $3, last_sync_error = $4
		WHERE workspace_id = $1 AND id = $2`, target.WorkspaceID, target.SkillID, status, reason)
}

func (s *Service) recordSyncSuccess(ctx context.Context, target autoUpdateTarget, hash, upstreamVersion string) {
	_, _ = s.pool.Exec(ctx, `
		UPDATE skills SET
			last_synced_at = now(),
			last_sync_status = 'ok',
			last_sync_error = '',
			last_checked_at = now(),
			update_available = false,
			upstream_version = $3,
			upstream_hash = $4,
			last_check_error = ''
		WHERE workspace_id = $1 AND id = $2`, target.WorkspaceID, target.SkillID, upstreamVersion, hash)
}

// syncFailureReason returns a displayable failure reason code (never the raw upstream error).
func syncFailureReason(err error) string {
	var apiErr v1.APIError
	if errors.As(err, &apiErr) {
		if reason, _ := apiErr.Details["reason"].(string); reason != "" {
			return reason
		}
		if field, _ := apiErr.Details["field"].(string); field != "" {
			return "invalid_" + field
		}
	}
	return "sync_failed"
}
