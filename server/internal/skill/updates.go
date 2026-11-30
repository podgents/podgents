// Skill source linking, version detection, and manual updates.
package skill

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
)

// LinkSourceInput sets or clears the upstream source linked to a skill.
type LinkSourceInput struct {
	URL         string `json:"url"`
	AllowCustom bool   `json:"allow_custom,omitempty"`
}

// LinkSource associates a skill with an upstream URL or clears a manual link.
func (s *Service) LinkSource(ctx context.Context, workspaceID, actorID, skillID string,
	in LinkSourceInput, ifMatch *int, meta RequestMeta) (Skill, error) {

	if _, err := uuid.Parse(skillID); err != nil {
		return Skill{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	rawURL := strings.TrimSpace(in.URL)
	var resolved resolvedSource
	if rawURL != "" {
		var err error
		resolved, err = resolveSourceTarget(rawURL, in.AllowCustom)
		if err != nil {
			return Skill{}, err
		}
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Skill{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var version int
	var source string
	var isBuiltin bool
	var originJSON []byte
	err = tx.QueryRow(ctx, `
		SELECT version, source, is_builtin, origin FROM skills
		WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL
		FOR UPDATE`, workspaceID, skillID).Scan(&version, &source, &isBuiltin, &originJSON)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Skill{}, v1.NewAPIError(v1.ErrNotFound, nil)
		}
		return Skill{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if isBuiltin {
		return Skill{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "builtin_skill_source_immutable"})
	}
	if ifMatch != nil && *ifMatch != version {
		return Skill{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"expected": version, "actual": *ifMatch,
		})
	}

	origin := decodeOrigin(originJSON)
	if origin == nil {
		origin = map[string]any{}
	}
	nextSource := source
	clearAutoUpdate := false

	if rawURL == "" {
		if source == SourceRuntime {
			delete(origin, "url")
			delete(origin, "provider")
			delete(origin, "custom")
			delete(origin, "detected_from")
			delete(origin, "ref")
			delete(origin, "package")
		} else {
			nextSource = SourceManual
			origin = map[string]any{}
			clearAutoUpdate = true
		}
	} else {
		if source == SourceRuntime {
			origin["url"] = resolved.origin["url"]
			origin["provider"] = resolved.provider
			origin["detected_from"] = "manual"
			if resolved.custom {
				origin["custom"] = true
			} else {
				delete(origin, "custom")
			}
			if ref, ok := resolved.origin["ref"]; ok {
				origin["ref"] = ref
			} else {
				delete(origin, "ref")
			}
			if pkg, ok := resolved.origin["package"]; ok {
				origin["package"] = pkg
			} else {
				delete(origin, "package")
			}
		} else {
			nextSource = SourceRepo
			origin = resolved.origin
		}
	}

	nextOriginJSON, err := json.Marshal(origin)
	if err != nil {
		return Skill{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE skills SET
			source = $3,
			origin = $4,
			auto_update = CASE WHEN $5 THEN false ELSE auto_update END,
			last_checked_at = NULL,
			update_available = false,
			upstream_version = '',
			upstream_hash = '',
			last_check_error = '',
			updated_at = now()
		WHERE workspace_id = $1 AND id = $2`,
		workspaceID, skillID, nextSource, nextOriginJSON, clearAutoUpdate); err != nil {
		return Skill{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
		Action: "workspace.skill.link_source", TargetKind: "skill", TargetID: skillID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"source": nextSource, "linked": rawURL != ""},
	}); err != nil {
		return Skill{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return Skill{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return s.Get(ctx, workspaceID, skillID)
}

// CheckUpdate checks whether a skill's upstream source has newer content. It records only the
// result: the stored version keeps describing the content the skill currently holds.
func (s *Service) CheckUpdate(ctx context.Context, workspaceID, skillID string) (Skill, error) {
	item, err := s.Get(ctx, workspaceID, skillID)
	if err != nil {
		return Skill{}, err
	}
	if !skillHasSource(item) {
		return Skill{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "skill_no_source"})
	}
	fetched, err := s.fetchLatestForSkill(ctx, workspaceID, item)
	if err != nil {
		reason := truncateRunes(syncFailureReason(err), maxSyncErrorRunes)
		_, _ = s.pool.Exec(ctx, `
			UPDATE skills SET last_checked_at = now(), last_check_error = $3
			WHERE workspace_id = $1 AND id = $2`, workspaceID, skillID, reason)
		return s.Get(ctx, workspaceID, skillID)
	}
	upHash := contentHash(fetched.write.Content)
	available := upHash != contentHash(item.Content)
	// A built-in copy aligns from the shipped spec; recording the upstream hash here would read as
	// a workspace edit and stop the copy from following later releases.
	if item.IsBuiltin || item.Source == SourceBuiltin {
		if _, err := s.pool.Exec(ctx, `
			UPDATE skills SET
				last_checked_at = now(),
				update_available = $3,
				last_check_error = ''
			WHERE workspace_id = $1 AND id = $2`,
			workspaceID, skillID, available); err != nil {
			return Skill{}, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		return s.Get(ctx, workspaceID, skillID)
	}
	if _, err := s.pool.Exec(ctx, `
		UPDATE skills SET
			last_checked_at = now(),
			update_available = $3,
			upstream_hash = $4,
			last_check_error = ''
		WHERE workspace_id = $1 AND id = $2`,
		workspaceID, skillID, available, upHash); err != nil {
		return Skill{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return s.Get(ctx, workspaceID, skillID)
}

// CheckAllUpdates checks every source-backed skill in the workspace and returns the refreshed catalog.
func (s *Service) CheckAllUpdates(ctx context.Context, workspaceID string) ([]Skill, error) {
	items, err := s.List(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	var targets []Skill
	for _, item := range items {
		if skillHasSource(item) {
			targets = append(targets, item)
		}
	}
	if len(targets) > 0 {
		sem := make(chan struct{}, 4)
		var wg sync.WaitGroup
		for _, target := range targets {
			if ctx.Err() != nil {
				break
			}
			wg.Add(1)
			go func(skillItem Skill) {
				defer wg.Done()
				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-ctx.Done():
					return
				}
				_, _ = s.CheckUpdate(ctx, workspaceID, skillItem.ID)
			}(target)
		}
		wg.Wait()
	}
	return s.List(ctx, workspaceID)
}

// ApplyUpdate pulls the latest upstream content for a skill and creates a new version if it changed.
func (s *Service) ApplyUpdate(ctx context.Context, workspaceID, actorID, skillID string,
	ifMatch *int, meta RequestMeta) (Skill, error) {

	item, err := s.Get(ctx, workspaceID, skillID)
	if err != nil {
		return Skill{}, err
	}
	if ifMatch != nil && *ifMatch != item.Version {
		return Skill{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"expected": item.Version, "actual": *ifMatch,
		})
	}
	if !skillHasSource(item) {
		return Skill{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "skill_no_source"})
	}
	fetched, err := s.fetchLatestForSkill(ctx, workspaceID, item)
	if err != nil {
		reason := truncateRunes(syncFailureReason(err), maxSyncErrorRunes)
		_, _ = s.pool.Exec(ctx, `
			UPDATE skills SET last_synced_at = now(), last_sync_status = 'failed', last_sync_error = $3,
			    last_checked_at = now(), last_check_error = $3
			WHERE workspace_id = $1 AND id = $2`, workspaceID, skillID, reason)
		return Skill{}, err
	}

	nextContent := strings.TrimSpace(fetched.write.Content)
	if nextContent == "" {
		return Skill{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "skill_content_empty"})
	}
	nextDescription := strings.TrimSpace(fetched.write.Description)
	if nextDescription == "" {
		nextDescription = item.Description
	}
	upHash := contentHash(nextContent)

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Skill{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var version int
	err = tx.QueryRow(ctx, `
		SELECT version FROM skills
		WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL
		FOR UPDATE`, workspaceID, skillID).Scan(&version)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Skill{}, v1.NewAPIError(v1.ErrNotFound, nil)
		}
		return Skill{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if ifMatch != nil && *ifMatch != version {
		return Skill{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"expected": version, "actual": *ifMatch,
		})
	}

	if nextContent == strings.TrimSpace(item.Content) {
		if _, err := tx.Exec(ctx, `
			UPDATE skills SET
				last_synced_at = now(), last_sync_status = 'ok', last_sync_error = '',
				last_checked_at = now(), update_available = false,
				upstream_version = $3, upstream_hash = $4, last_check_error = ''
			WHERE workspace_id = $1 AND id = $2`,
			workspaceID, skillID, fetched.upstreamVersion, upHash); err != nil {
			return Skill{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := tx.Commit(ctx); err != nil {
			return Skill{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		return s.Get(ctx, workspaceID, skillID)
	}

	next := version + 1
	if _, err := tx.Exec(ctx, `
		INSERT INTO skill_versions (workspace_id, skill_id, version, content, created_by)
		VALUES ($1, $2, $3, $4, $5)`, workspaceID, skillID, next, nextContent, actorID); err != nil {
		return Skill{}, v1.NewAPIError(v1.ErrInternal, nil)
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
		workspaceID, skillID, next, nextDescription, fetched.upstreamVersion, upHash); err != nil {
		return Skill{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
		Action: "workspace.skill.update_from_source", TargetKind: "skill", TargetID: skillID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"version": next, "previous_version": version, "source": item.Source},
	}); err != nil {
		return Skill{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return Skill{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return s.Get(ctx, workspaceID, skillID)
}

func skillHasSource(item Skill) bool {
	if item.IsBuiltin || item.Source == SourceBuiltin || item.Source == SourceRepo || item.Source == SourceRuntime {
		return true
	}
	if rawURL, _ := item.Origin["url"].(string); strings.TrimSpace(rawURL) != "" {
		return true
	}
	return false
}

func (s *Service) fetchLatestForSkill(ctx context.Context, workspaceID string, item Skill) (importContent, error) {
	if item.IsBuiltin || item.Source == SourceBuiltin {
		for _, spec := range builtinSpecs {
			if spec.Key == item.BuiltinKey || spec.Name == item.Name {
				return importContent{
					write: Write{Name: spec.Name, Description: spec.Description, Content: spec.Content},
				}, nil
			}
		}
		return importContent{}, v1.NewAPIError(v1.ErrNotFound, map[string]any{"reason": "builtin_spec_not_found"})
	}
	if rawURL, _ := item.Origin["url"].(string); strings.TrimSpace(rawURL) != "" {
		allowCustom, _ := item.Origin["custom"].(bool)
		return s.importFromSource(ctx, rawURL, allowCustom)
	}
	if item.Source == SourceRuntime {
		machineID, _ := item.Origin["machine_id"].(string)
		skillPath, _ := item.Origin["path"].(string)
		return s.importFromRuntime(ctx, workspaceID, machineID, skillPath)
	}
	return importContent{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "skill_no_source"})
}
