// Package skill implements the workspace-scoped skill catalog and its versions.
//
// Rules:
//   - Skills are visible only within their own workspace; binding or running a skill
//     from another workspace is always rejected (no distinction between "not found"
//     and "no permission").
//   - Every save creates a new content version; an agent pins to a version when bound,
//     and runs and snapshots resolve content exactly by version, never by name, so a
//     same-named skill cannot take over.
//   - Deletes are soft: the skill disappears from the catalog and cannot be newly
//     bound; agents still bound to it fail resolution before execution with an
//     explicit `skill_unavailable`, rather than silently continuing or falling back
//     to a same-named skill's current content.
//   - Skill content is prompt asset material and is never written to logs; binding a
//     skill grants no permissions.
//   - Skills can be created manually or imported from repository or machine runtime
//     skills; the source is only for traceability and display, and does not change
//     binding, version, or permission semantics.
//   - Imported skills can enable auto-update: the control plane periodically pulls
//     the latest content from the source and creates a new version only on change;
//     the switch affects catalog content only, and bindings remain pinned.
package skill

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/identity"
)

// RequestMeta carries request identifiers for auditing (shared with the identity module).
type RequestMeta = identity.RequestMeta

// Skill source values. Non-manual sources only describe where a skill came from and
// do not change the skill's capabilities.
const (
	SourceManual  = "manual"
	SourceRepo    = "repo"
	SourceRuntime = "runtime"
	SourceBuiltin = "builtin"
)

// Skill is a catalog entry, including its current version content.
type Skill struct {
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Content     string         `json:"content"`
	Version     int            `json:"version"`
	Source      string         `json:"source"`
	IsBuiltin   bool           `json:"is_builtin"`
	BuiltinKey  string         `json:"builtin_key,omitempty"`
	Origin      map[string]any `json:"origin,omitempty"`
	// AutoUpdate reports whether auto-update is enabled; always false for manual skills.
	AutoUpdate bool `json:"auto_update"`
	// LastSyncedAt is the time of the last auto-update attempt (success or failure).
	LastSyncedAt *time.Time `json:"last_synced_at,omitempty"`
	// LastSyncStatus is ok or failed; empty means never synced.
	LastSyncStatus string `json:"last_sync_status,omitempty"`
	LastSyncError  string `json:"last_sync_error,omitempty"`
	// LastCheckedAt is the time of the last version check against the upstream source.
	LastCheckedAt   *time.Time `json:"last_checked_at,omitempty"`
	UpdateAvailable bool       `json:"update_available"`
	// UpstreamVersion is the version the source declares; built-in skills report the bundled
	// runtime tool version their instructions belong to.
	UpstreamVersion string    `json:"upstream_version,omitempty"`
	UpstreamHash    string    `json:"upstream_hash,omitempty"`
	LastCheckError  string    `json:"last_check_error,omitempty"`
	CreatedBy       string    `json:"created_by"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

// Write is the input for creating a skill.
type Write struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Content     string `json:"content"`
}

// Update is the input for modifying a skill; providing any content field
// (name/description/content) creates a new version, while toggling only
// auto_update does not.
type Update struct {
	Name        *string `json:"name"`
	Description *string `json:"description"`
	Content     *string `json:"content"`
	AutoUpdate  *bool   `json:"auto_update"`
}

// Ref is a skill's current catalog state, used for agent config validation and display.
type Ref struct {
	ID         string
	Name       string
	Version    int
	Deleted    bool
	IsBuiltin  bool
	BuiltinKey string
}

// Service is the single entry point to the skill catalog.
type Service struct {
	pool    *pgxpool.Pool
	now     func() time.Time
	fetcher Fetcher
	// probeSkills triggers a runtime skill probe on a machine; non-empty paths
	// requires the content of those skills in the response.
	probeSkills func(ctx context.Context, workspaceID, machineID string, paths []string) error
}

// New constructs the skill service.
func New(pool *pgxpool.Pool) *Service {
	return &Service{pool: pool, now: func() time.Time { return time.Now().UTC() }}
}

// SetClock fixes the time source for tests.
func (s *Service) SetClock(now func() time.Time) { s.now = now }

// SetRuntimeSkillProbe injects the on-demand probe (control plane to daemon).
// When not injected, only existing snapshots are read.
func (s *Service) SetRuntimeSkillProbe(probe func(ctx context.Context, workspaceID, machineID string, paths []string) error) {
	s.probeSkills = probe
}

// skillColumns holds the fixed columns for catalog reads, shared by List and Get to
// avoid column-order drift.
const skillColumns = `s.id, s.name, s.description, s.version,
       coalesce(v.content, ''), s.source, s.is_builtin, s.builtin_key, s.origin, s.auto_update,
       s.last_synced_at, s.last_sync_status, s.last_sync_error,
       s.last_checked_at, s.update_available, s.upstream_version, s.upstream_hash, s.last_check_error,
       coalesce(s.created_by::text, ''), s.created_at, s.updated_at`

// scanner is satisfied by both pgx.Row and pgx.Rows, so single- and multi-row reads
// share one scan path.
type scanner interface {
	Scan(dest ...any) error
}

func scanSkill(row scanner) (Skill, error) {
	var item Skill
	var originJSON []byte
	if err := row.Scan(&item.ID, &item.Name, &item.Description, &item.Version,
		&item.Content, &item.Source, &item.IsBuiltin, &item.BuiltinKey, &originJSON, &item.AutoUpdate,
		&item.LastSyncedAt, &item.LastSyncStatus, &item.LastSyncError,
		&item.LastCheckedAt, &item.UpdateAvailable, &item.UpstreamVersion, &item.UpstreamHash, &item.LastCheckError,
		&item.CreatedBy, &item.CreatedAt, &item.UpdatedAt); err != nil {
		return Skill{}, err
	}
	item.Origin = decodeOrigin(originJSON)
	if item.IsBuiltin {
		item.UpstreamVersion = builtinVersion(item.BuiltinKey)
	}
	item.CreatedAt = item.CreatedAt.UTC()
	item.UpdatedAt = item.UpdatedAt.UTC()
	if item.LastSyncedAt != nil {
		synced := item.LastSyncedAt.UTC()
		item.LastSyncedAt = &synced
	}
	if item.LastCheckedAt != nil {
		checked := item.LastCheckedAt.UTC()
		item.LastCheckedAt = &checked
	}
	return item, nil
}

// List returns the workspace's live skills with their current version content, for
// selection and preview.
func (s *Service) List(ctx context.Context, workspaceID string) ([]Skill, error) {
	if err := s.EnsureBuiltin(ctx, workspaceID); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT `+skillColumns+`
		FROM skills s
		LEFT JOIN skill_versions v ON v.skill_id = s.id AND v.version = s.version
		WHERE s.workspace_id = $1 AND s.deleted_at IS NULL
		ORDER BY s.is_builtin DESC, s.created_at`, workspaceID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()
	out := make([]Skill, 0)
	for rows.Next() {
		item, err := scanSkill(rows)
		if err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return out, nil
}

// Get returns one skill; other workspaces and deleted skills are both reported as not found.
func (s *Service) Get(ctx context.Context, workspaceID, skillID string) (Skill, error) {
	if _, err := uuid.Parse(skillID); err != nil {
		return Skill{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	item, err := scanSkill(s.pool.QueryRow(ctx, `
		SELECT `+skillColumns+`
		FROM skills s
		LEFT JOIN skill_versions v ON v.skill_id = s.id AND v.version = s.version
		WHERE s.workspace_id = $1 AND s.id = $2 AND s.deleted_at IS NULL`, workspaceID, skillID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Skill{}, v1.NewAPIError(v1.ErrNotFound, nil)
		}
		return Skill{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return item, nil
}

// decodeOrigin decodes stored JSON into displayable origin info; empty input means
// no origin recorded.
func decodeOrigin(raw []byte) map[string]any {
	if len(raw) == 0 {
		return nil
	}
	var origin map[string]any
	if err := json.Unmarshal(raw, &origin); err != nil {
		return nil
	}
	if len(origin) == 0 {
		return nil
	}
	return origin
}

// Create creates a skill and writes its first version.
func (s *Service) Create(ctx context.Context, workspaceID, actorID string, in Write, meta RequestMeta) (Skill, error) {
	name, description, content, err := validateWrite(in)
	if err != nil {
		return Skill{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Skill{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var id string
	err = tx.QueryRow(ctx, `
		INSERT INTO skills (workspace_id, name, description, version, created_by)
		VALUES ($1, $2, $3, 1, $4) RETURNING id`,
		workspaceID, name, description, actorID).Scan(&id)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return Skill{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "skill_name_exists"})
		}
		return Skill{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO skill_versions (workspace_id, skill_id, version, content, created_by)
		VALUES ($1, $2, 1, $3, $4)`, workspaceID, id, content, actorID); err != nil {
		return Skill{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
		Action: "workspace.skill.create", TargetKind: "skill", TargetID: id,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"version": 1},
	}); err != nil {
		return Skill{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return Skill{}, v1.NewAPIError(v1.ErrInternal, nil)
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
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Skill{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var name, description, source string
	var version int
	var autoUpdate, isBuiltin bool
	err = tx.QueryRow(ctx, `
		SELECT name, description, version, source, auto_update, is_builtin FROM skills
		WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL
		FOR UPDATE`, workspaceID, skillID).Scan(&name, &description, &version, &source, &autoUpdate, &isBuiltin)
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
	if isBuiltin && in.Name != nil && strings.TrimSpace(*in.Name) != name {
		return Skill{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "name", "reason": "builtin_skill_name_immutable",
		})
	}
	if in.AutoUpdate != nil {
		if err := validateAutoUpdate(source, *in.AutoUpdate); err != nil {
			return Skill{}, err
		}
	}

	if in.Name == nil && in.Description == nil && in.Content == nil {
		return s.toggleAutoUpdate(ctx, tx, workspaceID, actorID, skillID, in.AutoUpdate, autoUpdate, meta)
	}

	var content string
	if err := tx.QueryRow(ctx,
		`SELECT content FROM skill_versions WHERE skill_id = $1 AND version = $2`,
		skillID, version).Scan(&content); err != nil {
		return Skill{}, v1.NewAPIError(v1.ErrInternal, nil)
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
		return Skill{}, err
	}
	newVersion := version + 1
	if _, err := tx.Exec(ctx, `
		INSERT INTO skill_versions (workspace_id, skill_id, version, content, created_by)
		VALUES ($1, $2, $3, $4, $5)`, workspaceID, skillID, newVersion, nextContent, actorID); err != nil {
		return Skill{}, v1.NewAPIError(v1.ErrInternal, nil)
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
		var pgErr *pgconn.PgError
		if errors.As(updateErr, &pgErr) && pgErr.Code == "23505" {
			return Skill{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "skill_name_exists"})
		}
		return Skill{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if in.AutoUpdate != nil {
		if err := setAutoUpdate(ctx, tx, workspaceID, skillID, *in.AutoUpdate); err != nil {
			return Skill{}, err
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
		return Skill{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return Skill{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return s.Get(ctx, workspaceID, skillID)
}

// toggleAutoUpdate only flips the auto-update switch: no new version is created, and
// resubmitting the same value is idempotent.
func (s *Service) toggleAutoUpdate(ctx context.Context, tx pgx.Tx, workspaceID, actorID, skillID string,
	next *bool, current bool, meta RequestMeta) (Skill, error) {

	if next == nil {
		return Skill{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "no_changes"})
	}
	if *next != current {
		if err := setAutoUpdate(ctx, tx, workspaceID, skillID, *next); err != nil {
			return Skill{}, err
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
			Action: "workspace.skill.auto_update", TargetKind: "skill", TargetID: skillID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{"auto_update": *next},
		}); err != nil {
			return Skill{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return Skill{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return s.Get(ctx, workspaceID, skillID)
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
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var version int
	var isBuiltin bool
	err = tx.QueryRow(ctx, `
		SELECT version, is_builtin FROM skills
		WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL
		FOR UPDATE`, workspaceID, skillID).Scan(&version, &isBuiltin)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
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
	return tx.Commit(ctx)
}

// Refs returns the current state of the given skill IDs, including deleted ones so
// binding validation can report a specific reason. IDs outside the workspace are
// omitted; callers treat them as unavailable without leaking existence.
func (s *Service) Refs(ctx context.Context, workspaceID string, ids []string) (map[string]Ref, error) {
	out := make(map[string]Ref, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, name, version, deleted_at IS NOT NULL, is_builtin, builtin_key
		FROM skills WHERE workspace_id = $1 AND id = ANY($2::uuid[])`, workspaceID, ids)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()
	for rows.Next() {
		var ref Ref
		if err := rows.Scan(&ref.ID, &ref.Name, &ref.Version, &ref.Deleted, &ref.IsBuiltin, &ref.BuiltinKey); err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		out[ref.ID] = ref
	}
	if err := rows.Err(); err != nil {
		return nil, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return out, nil
}

// ResolveContent resolves skill content by exact version; it returns missing=true
// when the version does not exist or the skill is deleted. Callers must refuse to
// run in that case and must not substitute a same-named skill's current content.
func (s *Service) ResolveContent(ctx context.Context, workspaceID, skillID string, version int) (string, bool, error) {
	var content string
	err := s.pool.QueryRow(ctx, `
		SELECT v.content
		FROM skill_versions v JOIN skills s ON s.id = v.skill_id
		WHERE v.workspace_id = $1 AND v.skill_id = $2 AND v.version = $3 AND s.deleted_at IS NULL`,
		workspaceID, skillID, version).Scan(&content)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", true, nil
		}
		return "", false, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return content, false, nil
}

func validateWrite(in Write) (string, string, string, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" || len([]rune(name)) > 80 {
		return "", "", "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "name"})
	}
	description := strings.TrimSpace(in.Description)
	if len([]rune(description)) > 500 {
		return "", "", "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "description"})
	}
	content := strings.TrimSpace(in.Content)
	if content == "" || len([]rune(content)) > 20000 {
		return "", "", "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "content"})
	}
	return name, description, content, nil
}
