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
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/identity"
	"github.com/podgents/podgents/server/internal/sqlkit"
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

func scanSkill(row sqlkit.Scanner) (Skill, error) {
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
	out, err := sqlkit.QueryAll(ctx, s.pool, `
		SELECT `+skillColumns+`
		FROM skills s
		LEFT JOIN skill_versions v ON v.skill_id = s.id AND v.version = s.version
		WHERE s.workspace_id = $1 AND s.deleted_at IS NULL
		ORDER BY s.is_builtin DESC, s.created_at`, scanSkill, workspaceID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return out, nil
}

// Get returns one skill; other workspaces and deleted skills are both reported as not found.
func (s *Service) Get(ctx context.Context, workspaceID, skillID string) (Skill, error) {
	if _, err := uuid.Parse(skillID); err != nil {
		return Skill{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	item, err := sqlkit.QueryOneOrNotFound(ctx, s.pool, v1.NewAPIError(v1.ErrNotFound, nil), `
		SELECT `+skillColumns+`
		FROM skills s
		LEFT JOIN skill_versions v ON v.skill_id = s.id AND v.version = s.version
		WHERE s.workspace_id = $1 AND s.id = $2 AND s.deleted_at IS NULL`,
		scanSkill, workspaceID, skillID)
	if err != nil {
		return Skill{}, mapAPIError(err, v1.ErrUnavailable)
	}
	return item, nil
}

// Refs returns the current state of the given skill IDs, including deleted ones so
// binding validation can report a specific reason. IDs outside the workspace are
// omitted; callers treat them as unavailable without leaking existence.
func (s *Service) Refs(ctx context.Context, workspaceID string, ids []string) (map[string]Ref, error) {
	return s.RefsWith(ctx, s.pool, workspaceID, ids)
}

func (s *Service) RefsWith(ctx context.Context, q sqlkit.Querier, workspaceID string, ids []string) (map[string]Ref, error) {
	if len(ids) == 0 {
		return make(map[string]Ref), nil
	}
	out, err := sqlkit.QueryMap(ctx, q, `
		SELECT id, name, version, deleted_at IS NOT NULL, is_builtin, builtin_key
		FROM skills WHERE workspace_id = $1 AND id = ANY($2::uuid[])`,
		func(row sqlkit.Scanner) (string, Ref, error) {
			var ref Ref
			err := row.Scan(&ref.ID, &ref.Name, &ref.Version, &ref.Deleted, &ref.IsBuiltin, &ref.BuiltinKey)
			return ref.ID, ref, err
		}, workspaceID, ids)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return out, nil
}

// ResolveContent resolves skill content by exact version; it returns missing=true
// when the version does not exist or the skill is deleted. Callers must refuse to
// run in that case and must not substitute a same-named skill's current content.
func (s *Service) ResolveContent(ctx context.Context, workspaceID, skillID string, version int) (string, bool, error) {
	return s.ResolveContentWith(ctx, s.pool, workspaceID, skillID, version)
}

func (s *Service) ResolveContentWith(ctx context.Context, q sqlkit.Querier, workspaceID, skillID string, version int) (string, bool, error) {
	content, err := sqlkit.QueryScalar[string](ctx, q, `
		SELECT v.content
		FROM skill_versions v JOIN skills s ON s.id = v.skill_id
		WHERE v.workspace_id = $1 AND v.skill_id = $2 AND v.version = $3 AND s.deleted_at IS NULL`,
		workspaceID, skillID, version)
	if err != nil {
		if sqlkit.IsNotFound(err) {
			return "", true, nil
		}
		return "", false, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return content, false, nil
}

// decodeOrigin decodes stored JSON into displayable origin info; empty input means
// no origin recorded.
func decodeOrigin(raw []byte) map[string]any {
	origin := sqlkit.UnmarshalJSONOr[map[string]any](raw, nil)
	if len(origin) == 0 {
		return nil
	}
	return origin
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

func mapAPIError(err error, fallback v1.ErrorCode) error {
	if err == nil {
		return nil
	}
	var apiErr v1.APIError
	if errors.As(err, &apiErr) {
		return err
	}
	return v1.NewAPIError(fallback, nil)
}
