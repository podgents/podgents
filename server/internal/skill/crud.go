package skill

import (
	"context"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// Create creates a skill and writes its first version.
func (s *Service) Create(ctx context.Context, workspaceID, actorID string, in Write, meta RequestMeta) (Skill, error) {
	name, description, content, err := validateWrite(in)
	if err != nil {
		return Skill{}, err
	}
	id, err := sqlkit.WithTxValue(ctx, s.pool, func(tx pgx.Tx) (string, error) {
		id, err := sqlkit.QueryScalar[string](ctx, tx, `
			INSERT INTO skills (workspace_id, name, description, version, created_by)
			VALUES ($1, $2, $3, 1, $4) RETURNING id`,
			workspaceID, name, description, actorID)
		if err != nil {
			if sqlkit.IsUniqueViolation(err) {
				return "", v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "skill_name_exists"})
			}
			return "", v1.NewAPIError(v1.ErrInternal, nil)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO skill_versions (workspace_id, skill_id, version, content, created_by)
			VALUES ($1, $2, 1, $3, $4)`, workspaceID, id, content, actorID); err != nil {
			return "", v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
			Action: "workspace.skill.create", TargetKind: "skill", TargetID: id,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{"version": 1},
		}); err != nil {
			return "", v1.NewAPIError(v1.ErrInternal, nil)
		}
		return id, nil
	})
	if err != nil {
		return Skill{}, mapAPIError(err, v1.ErrUnavailable)
	}
	return s.Get(ctx, workspaceID, id)
}

// validateAutoUpdate allows auto-update only for repo/runtime skills; manual and built-in skills
// have no external source to pull from.
func validateAutoUpdate(source string, enabled bool) error {
	if enabled && (source == SourceManual || source == SourceBuiltin) {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "auto_update", "reason": "auto_update_unsupported_source",
		})
	}
	return nil
}

// Update saves a skill and creates a new version; existing bindings keep their
// pinned version and are unaffected by catalog updates. Submitting only auto_update
// toggles the switch without creating a new version or an empty version.
func (s *Service) Update(ctx context.Context, workspaceID, actorID, skillID string, in Update, ifMatch *int, meta RequestMeta) (Skill, error) {
	if _, err := uuid.Parse(skillID); err != nil {
		return Skill{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	err := sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		var name, description, source string
		var version int
		var autoUpdate, isBuiltin bool
		err := tx.QueryRow(ctx, `
			SELECT name, description, version, source, auto_update, is_builtin FROM skills
			WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL
			FOR UPDATE`, workspaceID, skillID).Scan(&name, &description, &version, &source, &autoUpdate, &isBuiltin)
		if err != nil {
			if sqlkit.IsNotFound(err) {
				return v1.NewAPIError(v1.ErrNotFound, nil)
			}
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		if ifMatch != nil && *ifMatch != version {
			return v1.NewAPIError(v1.ErrPrecondition, map[string]any{
				"expected": version, "actual": *ifMatch,
			})
		}
		if isBuiltin && in.Name != nil && strings.TrimSpace(*in.Name) != name {
			return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "name", "reason": "builtin_skill_name_immutable",
			})
		}
		if in.AutoUpdate != nil {
			if err := validateAutoUpdate(source, *in.AutoUpdate); err != nil {
				return err
			}
		}

		if in.Name == nil && in.Description == nil && in.Content == nil {
			return toggleAutoUpdateTx(ctx, tx, workspaceID, actorID, skillID, in.AutoUpdate, autoUpdate, meta)
		}

		content, err := sqlkit.QueryScalar[string](ctx, tx,
			`SELECT content FROM skill_versions WHERE skill_id = $1 AND version = $2`,
			skillID, version)
		if err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		next := Write{Name: name, Description: description, Content: content}
		if in.Name != nil {
			next.Name = *in.Name
		}
		if in.Description != nil {
			next.Description = *in.Description
		}
		if in.Content != nil {
			next.Content = *in.Content
		}
		nextName, nextDescription, nextContent, err := validateWrite(next)
		if err != nil {
			return err
		}
		newVersion := version + 1
		if _, err := tx.Exec(ctx, `
			INSERT INTO skill_versions (workspace_id, skill_id, version, content, created_by)
			VALUES ($1, $2, $3, $4, $5)`, workspaceID, skillID, newVersion, nextContent, actorID); err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		var updateErr error
		if nextContent != strings.TrimSpace(content) {
			_, updateErr = tx.Exec(ctx, `
				UPDATE skills SET
					name = $2, description = $3, version = $4,
					update_available = false, upstream_version = '', upstream_hash = '',
					last_checked_at = NULL, last_check_error = '',
					updated_at = now()
				WHERE id = $1`, skillID, nextName, nextDescription, newVersion)
		} else {
			_, updateErr = tx.Exec(ctx, `
				UPDATE skills SET name = $2, description = $3, version = $4, updated_at = now()
				WHERE id = $1`, skillID, nextName, nextDescription, newVersion)
		}
		if updateErr != nil {
			if sqlkit.IsUniqueViolation(updateErr) {
				return v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "skill_name_exists"})
			}
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		if in.AutoUpdate != nil {
			if err := setAutoUpdate(ctx, tx, workspaceID, skillID, *in.AutoUpdate); err != nil {
				return err
			}
		}
		details := map[string]any{"version": newVersion}
		if in.AutoUpdate != nil {
			details["auto_update"] = *in.AutoUpdate
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
			Action: "workspace.skill.update", TargetKind: "skill", TargetID: skillID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: details,
		}); err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		return nil
	})
	if err != nil {
		return Skill{}, mapAPIError(err, v1.ErrUnavailable)
	}
	return s.Get(ctx, workspaceID, skillID)
}

// toggleAutoUpdateTx flips only the auto-update switch without creating a new version.
func toggleAutoUpdateTx(ctx context.Context, tx pgx.Tx, workspaceID, actorID, skillID string,
	next *bool, current bool, meta RequestMeta) error {

	if next == nil {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "no_changes"})
	}
	if *next == current {
		return nil
	}
	if err := setAutoUpdate(ctx, tx, workspaceID, skillID, *next); err != nil {
		return err
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
		Action: "workspace.skill.auto_update", TargetKind: "skill", TargetID: skillID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"auto_update": *next},
	}); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	return nil
}

// setAutoUpdate writes the switch; enabling it clears sync state so the next sync is
// not affected by stale state.
func setAutoUpdate(ctx context.Context, tx pgx.Tx, workspaceID, skillID string, enabled bool) error {
	if _, err := tx.Exec(ctx, `
		UPDATE skills SET
			auto_update = $3,
			last_synced_at = CASE WHEN $3 THEN NULL ELSE last_synced_at END,
			last_sync_status = CASE WHEN $3 THEN '' ELSE last_sync_status END,
			last_sync_error = CASE WHEN $3 THEN '' ELSE last_sync_error END,
			updated_at = now()
		WHERE workspace_id = $1 AND id = $2`, workspaceID, skillID, enabled); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	return nil
}

// Delete soft-deletes a skill: it is no longer listed or newly bindable, but
// already-bound versions still resolve.
func (s *Service) Delete(ctx context.Context, workspaceID, actorID, skillID string, ifMatch *int, meta RequestMeta) error {
	if _, err := uuid.Parse(skillID); err != nil {
		return v1.NewAPIError(v1.ErrNotFound, nil)
	}
	return mapAPIError(sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		var version int
		var isBuiltin bool
		err := tx.QueryRow(ctx, `
			SELECT version, is_builtin FROM skills
			WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL
			FOR UPDATE`, workspaceID, skillID).Scan(&version, &isBuiltin)
		if err != nil {
			if sqlkit.IsNotFound(err) {
				return v1.NewAPIError(v1.ErrNotFound, nil)
			}
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		if isBuiltin {
			return v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "builtin_skill_cannot_delete"})
		}
		if ifMatch != nil && *ifMatch != version {
			return v1.NewAPIError(v1.ErrPrecondition, map[string]any{
				"expected": version, "actual": *ifMatch,
			})
		}
		if _, err := tx.Exec(ctx, `
			UPDATE skills SET deleted_at = now(), updated_at = now() WHERE id = $1`, skillID); err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
			Action: "workspace.skill.delete", TargetKind: "skill", TargetID: skillID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
		}); err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		return nil
	}), v1.ErrUnavailable)
}
