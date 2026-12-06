package skill

import (
	"context"
	"embed"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
)

// Built-in skill keys identify system skills seeded for every workspace.
const (
	BuiltinKeyAgentBrowser = "agent-browser"
	BuiltinKeyAgentDesktop = "agent-desktop"
)

// Versions of the runtime tools the built-in skills belong to; they must match versions.env.
var (
	builtinAgentBrowserVersion = "0.45.0"
	builtinAgentDesktopVersion = "1.4.0"
)

//go:embed builtin/*/SKILL.md
var builtinSkillFS embed.FS

type builtinSpec struct {
	Key         string
	Name        string
	Description string
	Content     string
}

// builtinVersion returns the runtime tool version a built-in skill belongs to.
func builtinVersion(key string) string {
	switch key {
	case BuiltinKeyAgentBrowser:
		return builtinAgentBrowserVersion
	case BuiltinKeyAgentDesktop:
		return builtinAgentDesktopVersion
	default:
		return ""
	}
}

var builtinSpecs = loadBuiltinSpecs()

func loadBuiltinSpecs() []builtinSpec {
	keys := []string{BuiltinKeyAgentBrowser, BuiltinKeyAgentDesktop}
	specs := make([]builtinSpec, 0, len(keys))
	for _, key := range keys {
		raw, err := builtinSkillFS.ReadFile("builtin/" + key + "/SKILL.md")
		if err != nil {
			panic("missing embedded builtin skill " + key + ": " + err.Error())
		}
		content := strings.TrimSpace(strings.ReplaceAll(string(raw), "\r\n", "\n"))
		name, description, _ := parseSkillFile([]byte(content), key)
		if name == "" {
			name = key
		}
		specs = append(specs, builtinSpec{
			Key:         key,
			Name:        name,
			Description: description,
			Content:     content,
		})
	}
	return specs
}

// EnsureBuiltin idempotently provisions system built-in skills for a workspace and moves them
// to the content shipped with this release.
func (s *Service) EnsureBuiltin(ctx context.Context, workspaceID string) error {
	if _, err := uuid.Parse(workspaceID); err != nil {
		return nil
	}
	if err := s.ensureBuiltinRows(ctx, workspaceID); err != nil {
		return err
	}
	return s.alignBuiltinContent(ctx, workspaceID)
}

// ensureBuiltinRows creates the built-in skills the workspace is missing.
func (s *Service) ensureBuiltinRows(ctx context.Context, workspaceID string) error {
	var count int
	if err := s.pool.QueryRow(ctx, `
		SELECT count(*) FROM skills
		WHERE workspace_id = $1 AND is_builtin = true AND deleted_at IS NULL`,
		workspaceID).Scan(&count); err == nil && count >= len(builtinSpecs) {
		return nil
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	reserved := make([]string, 0, len(builtinSpecs))
	for _, spec := range builtinSpecs {
		reserved = append(reserved, strings.ToLower(spec.Name))
	}
	if _, err := tx.Exec(ctx, `
		UPDATE skills
		SET name = left(name, 71) || '-' || substr(id::text, 1, 8),
		    updated_at = now()
		WHERE workspace_id = $1
		  AND deleted_at IS NULL
		  AND is_builtin = false
		  AND lower(name) = ANY($2)`, workspaceID, reserved); err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}

	for _, spec := range builtinSpecs {
		var id string
		err := tx.QueryRow(ctx, `
			INSERT INTO skills (workspace_id, name, description, version, source, origin, is_builtin, builtin_key, created_by)
			VALUES ($1, $2, $3, 1, $4, '{}'::jsonb, true, $5, NULL)
			ON CONFLICT (workspace_id, builtin_key) WHERE is_builtin = true AND deleted_at IS NULL DO NOTHING
			RETURNING id::text`,
			workspaceID, spec.Name, spec.Description, SourceBuiltin, spec.Key).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO skill_versions (workspace_id, skill_id, version, content, created_by)
			VALUES ($1, $2, 1, $3, NULL)
			ON CONFLICT (skill_id, version) DO NOTHING`,
			workspaceID, id, spec.Content); err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	return nil
}

// alignBuiltinContent moves built-in skills to the content shipped with this release. Only content
// follows the release: descriptions and copies the workspace edited keep their current values. One
// control plane serves a database at a time, so its shipped spec is the newest content.
func (s *Service) alignBuiltinContent(ctx context.Context, workspaceID string) error {
	rows, err := s.pool.Query(ctx, `
		SELECT s.id::text, s.builtin_key, s.version, s.upstream_hash, coalesce(v.content, '')
		FROM skills s
		LEFT JOIN skill_versions v ON v.skill_id = s.id AND v.version = s.version
		WHERE s.workspace_id = $1 AND s.is_builtin = true AND s.deleted_at IS NULL`,
		workspaceID)
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()

	stale := make([]string, 0, len(builtinSpecs))
	for rows.Next() {
		var id, key, upstreamHash, content string
		var version int
		if err := rows.Scan(&id, &key, &version, &upstreamHash, &content); err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		spec, ok := builtinSpecFor(key)
		if !ok {
			continue
		}
		current := contentHash(strings.TrimSpace(content))
		if current == contentHash(spec.Content) || !builtinCopyUntouched(version, upstreamHash, current) {
			continue
		}
		stale = append(stale, id)
	}
	if err := rows.Err(); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}

	for _, skillID := range stale {
		if err := s.applyBuiltinContent(ctx, workspaceID, skillID); err != nil {
			return err
		}
	}
	return nil
}

// applyBuiltinContent writes the shipped content as a new version for one built-in skill.
func (s *Service) applyBuiltinContent(ctx context.Context, workspaceID, skillID string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var key, upstreamHash string
	var version int
	if err := tx.QueryRow(ctx, `
		SELECT builtin_key, version, upstream_hash FROM skills
		WHERE workspace_id = $1 AND id = $2 AND is_builtin = true AND deleted_at IS NULL
		FOR UPDATE`, workspaceID, skillID).Scan(&key, &version, &upstreamHash); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	spec, ok := builtinSpecFor(key)
	if !ok {
		return nil
	}
	var content string
	if err := tx.QueryRow(ctx, `
		SELECT coalesce(v.content, '')
		FROM skills s
		LEFT JOIN skill_versions v ON v.skill_id = s.id AND v.version = s.version
		WHERE s.workspace_id = $1 AND s.id = $2`, workspaceID, skillID).Scan(&content); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}

	shipped := contentHash(spec.Content)
	current := contentHash(strings.TrimSpace(content))
	if current == shipped || !builtinCopyUntouched(version, upstreamHash, current) {
		return nil
	}

	next := version + 1
	if _, err := tx.Exec(ctx, `
		INSERT INTO skill_versions (workspace_id, skill_id, version, content, created_by)
		VALUES ($1, $2, $3, $4, NULL)`,
		workspaceID, skillID, next, spec.Content); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE skills SET
			version = $3,
			upstream_hash = $4,
			upstream_version = '',
			update_available = false,
			last_check_error = '',
			last_checked_at = now(),
			updated_at = now()
		WHERE workspace_id = $1 AND id = $2`,
		workspaceID, skillID, next, shipped); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "system",
		Action:     "workspace.skill.sync",
		TargetKind: "skill", TargetID: skillID,
		Details: map[string]any{"version": next, "previous_version": version, "source": SourceBuiltin},
	}); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	return nil
}

// builtinCopyUntouched reports whether a built-in copy still matches what the release shipped:
// either the original seed, or the content of the last aligned release.
func builtinCopyUntouched(version int, upstreamHash, currentHash string) bool {
	if upstreamHash != "" {
		return upstreamHash == currentHash
	}
	return version == 1
}

// builtinSpecFor returns the shipped spec for a built-in key.
func builtinSpecFor(key string) (builtinSpec, bool) {
	for _, spec := range builtinSpecs {
		if spec.Key == key {
			return spec, true
		}
	}
	return builtinSpec{}, false
}

// BuiltinSkillIDs ensures the workspace's built-in skills exist and returns their IDs in canonical order.
func (s *Service) BuiltinSkillIDs(ctx context.Context, workspaceID string) ([]string, error) {
	if err := s.EnsureBuiltin(ctx, workspaceID); err != nil {
		return nil, err
	}
	keys := []string{BuiltinKeyAgentBrowser, BuiltinKeyAgentDesktop}
	rows, err := s.pool.Query(ctx, `
		SELECT id::text FROM skills
		WHERE workspace_id = $1 AND is_builtin = true AND builtin_key = ANY($2) AND deleted_at IS NULL
		ORDER BY builtin_key`, workspaceID, keys)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()
	out := make([]string, 0, len(keys))
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		out = append(out, id)
	}
	if err := rows.Err(); err != nil {
		return nil, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return out, nil
}
