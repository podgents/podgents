// Skill import: copies repo or runtime skills into the workspace skill directory.
//
// Boundaries:
//   - Only explicit sources are accepted (supported repo/registry URLs, optional custom HTTPS
//     SKILL.md URLs, or runtime skills reported by a machine in this workspace).
//   - Import only copies content and records the origin; name conflicts follow an explicit
//     policy, defaulting to failure rather than silently overwriting others' skills.
//   - Imported skills remain ordinary workspace skills: versioning, binding and deletion
//     semantics are identical to manually created ones.
package skill

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// Conflict policy for duplicate skill names. Defaults to fail: import never overwrites an existing skill.
const (
	OnConflictFail      = "fail"
	OnConflictOverwrite = "overwrite"
	OnConflictRename    = "rename"
	OnConflictSkip      = "skip"
)

// Import result status. conflict/skipped are not errors: callers prompt the user instead of retrying.
const (
	ImportCreated  = "created"
	ImportUpdated  = "updated"
	ImportSkipped  = "skipped"
	ImportConflict = "conflict"
	// ImportFailed is used only for a single failure in batch import: the rest of the batch continues.
	ImportFailed = "failed"
)

// Import limits: consistent with manual creation, plus batch and fetch caps.
const (
	maxImportBatchPaths   = 50
	maxImportContentBatch = 5
	maxImportURLRunes     = 1024
	maxImportBytes        = 1 << 20
	repoFetchTimeout      = 15 * time.Second
	maxRepoRedirects      = 3
)

// ImportRequest is the input for importing a skill. source selects which source field applies.
type ImportRequest struct {
	Source string `json:"source"`
	// URL is the repo or registry source URL.
	URL string `json:"url,omitempty"`
	// AllowCustom accepts arbitrary public HTTPS SKILL.md URLs outside the built-in host allowlist.
	AllowCustom bool `json:"allow_custom,omitempty"`
	// MachineID + Path identify a runtime source: a skill reported by a machine in this workspace.
	MachineID string `json:"machine_id,omitempty"`
	Path      string `json:"path,omitempty"`
	// Paths is the batch form of a runtime source: multiple imports at once, with content fetched in chunks rather than all at once.
	Paths []string `json:"paths,omitempty"`
	// OnConflict defaults to fail.
	OnConflict string `json:"on_conflict,omitempty"`
}

// ImportResult describes the outcome of one import and the resulting skill.
type ImportResult struct {
	Status       string `json:"status"`
	Reason       string `json:"reason,omitempty"`
	Skill        *Skill `json:"skill,omitempty"`
	ExistingID   string `json:"existing_skill_id,omitempty"`
	ExistingName string `json:"existing_skill_name,omitempty"`
	ExistingVer  int    `json:"existing_skill_version,omitempty"`
}

// ImportBatch is the result of a batch runtime-skill import. Each item applies the conflict
// policy independently and one failure does not affect the others; content is fetched from the
// Daemon in chunks of maxImportContentBatch to avoid pulling everything at once.
type ImportBatch struct {
	Items []ImportBatchItem `json:"items"`
}

// ImportBatchItem is one result in a batch import.
type ImportBatchItem struct {
	Path   string       `json:"path"`
	Tool   string       `json:"tool,omitempty"`
	Name   string       `json:"name,omitempty"`
	Result ImportResult `json:"result"`
}

// Fetcher reads remote content. Tests can inject one; production uses a restricted HTTP client.
type Fetcher func(ctx context.Context, rawURL string) ([]byte, error)

type importContent struct {
	write           Write
	origin          map[string]any
	upstreamVersion string
}

// SetFetcher lets tests inject a remote reader.
func (s *Service) SetFetcher(fetcher Fetcher) { s.fetcher = fetcher }

func normalizeOnConflict(raw string) (string, error) {
	onConflict := strings.TrimSpace(raw)
	if onConflict == "" {
		return OnConflictFail, nil
	}
	switch onConflict {
	case OnConflictFail, OnConflictOverwrite, OnConflictRename, OnConflictSkip:
		return onConflict, nil
	default:
		return "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "on_conflict"})
	}
}

// Import copies a repo or runtime skill into the current workspace.
func (s *Service) Import(ctx context.Context, workspaceID, actorID string, in ImportRequest, meta RequestMeta) (ImportResult, error) {
	onConflict, err := normalizeOnConflict(in.OnConflict)
	if err != nil {
		return ImportResult{}, err
	}

	var (
		fetched importContent
		source  string
	)
	switch strings.TrimSpace(in.Source) {
	case SourceRepo:
		fetched, err = s.importFromSource(ctx, in.URL, in.AllowCustom)
		if err != nil {
			return ImportResult{}, err
		}
		source = SourceRepo
	case SourceRuntime:
		fetched, err = s.importFromRuntime(ctx, workspaceID, in.MachineID, in.Path)
		if err != nil {
			return ImportResult{}, err
		}
		source = SourceRuntime
	default:
		return ImportResult{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "source"})
	}

	name, description, content, err := validateWrite(fetched.write)
	if err != nil {
		return ImportResult{}, err
	}
	write := Write{Name: name, Description: description, Content: content}
	return s.applyImport(ctx, workspaceID, actorID, write, source, fetched.origin, fetched.upstreamVersion, onConflict, meta)
}

// applyImport resolves name conflicts and writes to the directory inside a transaction.
// upstreamVersion is the version the source declares, recorded for display.
func (s *Service) applyImport(ctx context.Context, workspaceID, actorID string, write Write,
	source string, origin map[string]any, upstreamVersion, onConflict string, meta RequestMeta) (ImportResult, error) {

	originJSON, err := json.Marshal(origin)
	if err != nil {
		return ImportResult{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	outcome, err := sqlkit.WithTxValue(ctx, s.pool, func(tx pgx.Tx) (importOutcome, error) {
		var existingID string
		var existingVersion int
		var existingIsBuiltin bool
		err := tx.QueryRow(ctx, `
			SELECT id, version, is_builtin FROM skills
			WHERE workspace_id = $1 AND lower(name) = lower($2) AND deleted_at IS NULL
			FOR UPDATE`, workspaceID, write.Name).Scan(&existingID, &existingVersion, &existingIsBuiltin)
		if err != nil && !sqlkit.IsNotFound(err) {
			return importOutcome{}, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		exists := err == nil

		switch {
		case exists && onConflict == OnConflictFail:
			return importOutcome{result: ImportResult{
				Status: ImportConflict, Reason: "skill_name_exists",
				ExistingID: existingID, ExistingName: write.Name, ExistingVer: existingVersion,
			}}, nil
		case exists && onConflict == OnConflictSkip:
			return importOutcome{result: ImportResult{
				Status: ImportSkipped, Reason: "skill_name_exists",
				ExistingID: existingID, ExistingName: write.Name, ExistingVer: existingVersion,
			}}, nil
		case exists && existingIsBuiltin && onConflict == OnConflictOverwrite:
			return importOutcome{result: ImportResult{
				Status: ImportConflict, Reason: "builtin_skill_cannot_overwrite",
				ExistingID: existingID, ExistingName: write.Name, ExistingVer: existingVersion,
			}}, nil
		case exists && onConflict == OnConflictOverwrite:
			next := existingVersion + 1
			if _, err := tx.Exec(ctx, `
				INSERT INTO skill_versions (workspace_id, skill_id, version, content, created_by)
				VALUES ($1, $2, $3, $4, $5)`, workspaceID, existingID, next, write.Content, actorID); err != nil {
				return importOutcome{}, v1.NewAPIError(v1.ErrInternal, nil)
			}
			if _, err := tx.Exec(ctx, `
				UPDATE skills SET
					description = $2, version = $3, source = $4, origin = $5,
					update_available = false, upstream_version = $6, upstream_hash = $7, last_checked_at = now(), last_check_error = '',
					updated_at = now()
				WHERE id = $1`, existingID, write.Description, next, source, originJSON, upstreamVersion, contentHash(write.Content)); err != nil {
				return importOutcome{}, v1.NewAPIError(v1.ErrInternal, nil)
			}
			if err := audit.Write(ctx, tx, audit.Entry{
				WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
				Action: "workspace.skill.import", TargetKind: "skill", TargetID: existingID,
				RequestID: meta.RequestID, TraceID: meta.TraceID,
				Details: map[string]any{"version": next, "source": source, "on_conflict": onConflict},
			}); err != nil {
				return importOutcome{}, v1.NewAPIError(v1.ErrInternal, nil)
			}
			return importOutcome{result: ImportResult{Status: ImportUpdated}, skillID: existingID}, nil
		}

		name := write.Name
		if exists && onConflict == OnConflictRename {
			name = s.availableName(ctx, tx, workspaceID, write.Name)
		}

		id, err := sqlkit.QueryScalar[string](ctx, tx, `
			INSERT INTO skills (workspace_id, name, description, version, source, origin,
			                    upstream_version, upstream_hash, last_checked_at, created_by)
			VALUES ($1, $2, $3, 1, $4, $5, $6, $7, now(), $8) RETURNING id`,
			workspaceID, name, write.Description, source, originJSON, upstreamVersion,
			contentHash(write.Content), actorID)
		if err != nil {
			if sqlkit.IsUniqueViolation(err) {
				return importOutcome{result: ImportResult{Status: ImportConflict, Reason: "skill_name_exists"}}, nil
			}
			return importOutcome{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO skill_versions (workspace_id, skill_id, version, content, created_by)
			VALUES ($1, $2, 1, $3, $4)`, workspaceID, id, write.Content, actorID); err != nil {
			return importOutcome{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
			Action: "workspace.skill.import", TargetKind: "skill", TargetID: id,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{"version": 1, "source": source, "on_conflict": onConflict},
		}); err != nil {
			return importOutcome{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		return importOutcome{result: ImportResult{Status: ImportCreated}, skillID: id}, nil
	})
	if err != nil {
		return ImportResult{}, mapAPIError(err, v1.ErrUnavailable)
	}
	if outcome.skillID != "" {
		item, err := s.Get(ctx, workspaceID, outcome.skillID)
		if err != nil {
			return ImportResult{}, err
		}
		outcome.result.Skill = &item
	}
	return outcome.result, nil
}

// availableName finds the first free -2..-50 suffix in a single query, falling back to a timestamp.
func (s *Service) availableName(ctx context.Context, tx pgx.Tx, workspaceID, name string) string {
	candidates := make([]string, 0, 49)
	lowerCandidates := make([]string, 0, 49)
	for i := 2; i <= 50; i++ {
		suffix := fmt.Sprintf("-%d", i)
		candidate := truncateRunes(name, 80-len([]rune(suffix))) + suffix
		candidates = append(candidates, candidate)
		lowerCandidates = append(lowerCandidates, strings.ToLower(candidate))
	}
	taken, err := sqlkit.QueryScalars[string](ctx, tx, `
		SELECT lower(name) FROM skills
		WHERE workspace_id = $1 AND deleted_at IS NULL AND lower(name) = ANY($2)`,
		workspaceID, lowerCandidates)
	if err != nil {
		return candidates[0]
	}
	used := make(map[string]struct{}, len(taken))
	for _, existing := range taken {
		used[existing] = struct{}{}
	}
	for i, candidate := range candidates {
		if _, ok := used[lowerCandidates[i]]; !ok {
			return candidate
		}
	}
	return truncateRunes(name, 65) + "-" + strconv.FormatInt(time.Now().Unix(), 10)
}

// truncateRunes truncates by rune count so renamed names stay within the length limit.
func truncateRunes(value string, limit int) string {
	runes := []rune(strings.TrimSpace(value))
	if len(runes) <= limit {
		return string(runes)
	}
	return string(runes[:limit])
}

// importFromRepo reads SKILL.md from a repo. Supports GitHub, GitLab, Gitee, skills.sh, ClawHub, and npm URLs.
func (s *Service) importFromRepo(ctx context.Context, rawURL string) (importContent, error) {
	return s.importFromSource(ctx, rawURL, false)
}
