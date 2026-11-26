package skill

import (
	"context"
	"embed"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// Built-in skill keys identify system skills seeded for every workspace.
const (
	BuiltinKeyAgentBrowser = "agent-browser"
	BuiltinKeyAgentDesktop = "agent-desktop"
)

//go:embed builtin/*/SKILL.md
var builtinSkillFS embed.FS

type builtinSpec struct {
	Key         string
	Name        string
	Description string
	Content     string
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

// EnsureBuiltin idempotently provisions system built-in skills for a workspace.
func (s *Service) EnsureBuiltin(ctx context.Context, workspaceID string) error {
	if _, err := uuid.Parse(workspaceID); err != nil {
		return nil
	}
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
