package skill

import (
	"context"
	"embed"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/sqlkit"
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

// ensureBuiltinRows creates the built-in skills the workspace is missing in a single batch write.
func (s *Service) ensureBuiltinRows(ctx context.Context, workspaceID string) error {
	count, err := sqlkit.QueryScalar[int](ctx, s.pool, `
		SELECT count(*) FROM skills
		WHERE workspace_id = $1 AND is_builtin = true AND deleted_at IS NULL`,
		workspaceID)
	if err == nil && count >= len(builtinSpecs) {
		return nil
	}

	keys := make([]string, len(builtinSpecs))
	names := make([]string, len(builtinSpecs))
	descriptions := make([]string, len(builtinSpecs))
	contents := make([]string, len(builtinSpecs))
	reserved := make([]string, len(builtinSpecs))
	for i, spec := range builtinSpecs {
		keys[i] = spec.Key
		names[i] = spec.Name
		descriptions[i] = spec.Description
		contents[i] = spec.Content
		reserved[i] = strings.ToLower(spec.Name)
	}

	return mapAPIError(sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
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
		if _, err := tx.Exec(ctx, `
			WITH inserted AS (
				INSERT INTO skills (workspace_id, name, description, version, source, origin, is_builtin, builtin_key, created_by)
				SELECT $1, b.name, b.description, 1, $2, '{}'::jsonb, true, b.key, NULL
				FROM unnest($3::text[], $4::text[], $5::text[]) AS b(key, name, description)
				ON CONFLICT (workspace_id, builtin_key) WHERE is_builtin = true AND deleted_at IS NULL DO NOTHING
				RETURNING id, builtin_key
			)
			INSERT INTO skill_versions (workspace_id, skill_id, version, content, created_by)
			SELECT $1, i.id, 1, c.content, NULL
			FROM inserted i
			JOIN unnest($3::text[], $6::text[]) AS c(key, content) ON c.key = i.builtin_key
			ON CONFLICT (skill_id, version) DO NOTHING`,
			workspaceID, SourceBuiltin, keys, names, descriptions, contents); err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		return nil
	}), v1.ErrUnavailable)
}

type builtinRow struct {
	ID           string
	Key          string
	Version      int
	UpstreamHash string
	Content      string
}

// alignBuiltinContent moves built-in skills to the content shipped with this release. Only content
// follows the release: descriptions and copies the workspace edited keep their current values. One
// control plane serves a database at a time, so its shipped spec is the newest content.
func (s *Service) alignBuiltinContent(ctx context.Context, workspaceID string) error {
	rows, err := sqlkit.QueryAllCap(ctx, s.pool, len(builtinSpecs), `
		SELECT s.id::text, s.builtin_key, s.version, s.upstream_hash, coalesce(v.content, '')
		FROM skills s
		LEFT JOIN skill_versions v ON v.skill_id = s.id AND v.version = s.version
		WHERE s.workspace_id = $1 AND s.is_builtin = true AND s.deleted_at IS NULL`,
		func(row sqlkit.Scanner) (builtinRow, error) {
			var item builtinRow
			err := row.Scan(&item.ID, &item.Key, &item.Version, &item.UpstreamHash, &item.Content)
			return item, err
		}, workspaceID)
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}

	for _, row := range rows {
		spec, ok := builtinSpecFor(row.Key)
		if !ok {
			continue
		}
		current := contentHash(strings.TrimSpace(row.Content))
		if current == contentHash(spec.Content) || !builtinCopyUntouched(row.Version, row.UpstreamHash, current) {
			continue
		}
		if err := s.applyBuiltinContent(ctx, workspaceID, row.ID); err != nil {
			return err
		}
	}
	return nil
}

// applyBuiltinContent writes the shipped content as a new version for one built-in skill.
func (s *Service) applyBuiltinContent(ctx context.Context, workspaceID, skillID string) error {
	return mapAPIError(sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		var key, upstreamHash, content string
		var version int
		err := tx.QueryRow(ctx, `
			SELECT s.builtin_key, s.version, s.upstream_hash, coalesce(v.content, '')
			FROM skills s
			LEFT JOIN skill_versions v ON v.skill_id = s.id AND v.version = s.version
			WHERE s.workspace_id = $1 AND s.id = $2 AND s.is_builtin = true AND s.deleted_at IS NULL
			FOR UPDATE OF s`, workspaceID, skillID).Scan(&key, &version, &upstreamHash, &content)
		if err != nil {
			if sqlkit.IsNotFound(err) {
				return nil
			}
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		spec, ok := builtinSpecFor(key)
		if !ok {
			return nil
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
		return nil
	}), v1.ErrUnavailable)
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
	out, err := sqlkit.QueryScalars[string](ctx, s.pool, `
		SELECT id::text FROM skills
		WHERE workspace_id = $1 AND is_builtin = true AND builtin_key = ANY($2) AND deleted_at IS NULL
		ORDER BY builtin_key`, workspaceID, keys)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return out, nil
}
