// Skill import: copies repo or runtime skills into the workspace skill directory.
//
// Boundaries:
//   - Only explicit sources are accepted (GitHub single-file/directory URLs, or runtime
//     skills reported by a machine in this workspace); no fuzzy search and no fetching
//     from arbitrary sites, so uncontrolled content never enters prompt assets.
//   - Import only copies content and records the origin; name conflicts follow an explicit
//     policy, defaulting to failure rather than silently overwriting others' skills.
//   - Imported skills remain ordinary workspace skills: versioning, binding and deletion
//     semantics are identical to manually created ones.
package skill

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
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

// maxImportBatchPaths is the maximum number of skills accepted in one batch import.
const maxImportBatchPaths = 50

// Import limits: consistent with manual creation, plus a length cap for source URLs.
const (
	maxImportURLRunes = 1024
	maxImportBytes    = 1 << 20
	repoFetchTimeout  = 15 * time.Second
	maxRepoRedirects  = 3
)

// ImportRequest is the input for importing a skill. source selects which source field applies.
type ImportRequest struct {
	Source string `json:"source"`
	// URL is the repo source: a GitHub file/directory URL or a raw URL.
	URL string `json:"url,omitempty"`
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

// Fetcher reads remote content. Tests can inject one; production uses a restricted HTTP client.
type Fetcher func(ctx context.Context, rawURL string) ([]byte, error)

// Import copies a repo or runtime skill into the current workspace.
func (s *Service) Import(ctx context.Context, workspaceID, actorID string, in ImportRequest, meta RequestMeta) (ImportResult, error) {
	onConflict := strings.TrimSpace(in.OnConflict)
	if onConflict == "" {
		onConflict = OnConflictFail
	}
	switch onConflict {
	case OnConflictFail, OnConflictOverwrite, OnConflictRename, OnConflictSkip:
	default:
		return ImportResult{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "on_conflict"})
	}

	var (
		write  Write
		source string
		origin map[string]any
	)
	switch strings.TrimSpace(in.Source) {
	case SourceRepo:
		fetched, err := s.importFromRepo(ctx, in.URL)
		if err != nil {
			return ImportResult{}, err
		}
		write, origin = fetched.write, fetched.origin
		source = SourceRepo
	case SourceRuntime:
		fetched, err := s.importFromRuntime(ctx, workspaceID, in.MachineID, in.Path)
		if err != nil {
			return ImportResult{}, err
		}
		write, origin = fetched.write, fetched.origin
		source = SourceRuntime
	default:
		return ImportResult{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "source"})
	}

	name, description, content, err := validateWrite(write)
	if err != nil {
		return ImportResult{}, err
	}
	write = Write{Name: name, Description: description, Content: content}
	return s.applyImport(ctx, workspaceID, actorID, write, source, origin, onConflict, meta)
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

// maxImportContentBatch is the number of skills whose content is fetched from the Daemon per
// request. With a 20000-character cap per skill, one request stays well under the 1 MiB body limit.
const maxImportContentBatch = 5

// ImportMany batch-imports runtime skills: fetch content in chunks, then apply the conflict policy per item.
func (s *Service) ImportMany(ctx context.Context, workspaceID, actorID, machineID string,
	in ImportRequest, paths []string, meta RequestMeta) (ImportBatch, error) {

	if _, err := uuid.Parse(strings.TrimSpace(machineID)); err != nil {
		return ImportBatch{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "machine_id"})
	}
	clean, err := normalizeImportPaths(paths)
	if err != nil {
		return ImportBatch{}, err
	}
	onConflict := strings.TrimSpace(in.OnConflict)
	if onConflict == "" {
		onConflict = OnConflictFail
	}
	switch onConflict {
	case OnConflictFail, OnConflictOverwrite, OnConflictRename, OnConflictSkip:
	default:
		return ImportBatch{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "on_conflict"})
	}

	out := ImportBatch{Items: make([]ImportBatchItem, 0, len(clean))}
	for start := 0; start < len(clean); start += maxImportContentBatch {
		end := start + maxImportContentBatch
		if end > len(clean) {
			end = len(clean)
		}
		chunk := clean[start:end]
		if s.probeSkills != nil {
			// Missing content does not fail the whole batch: report that item as unavailable and continue.
			_ = s.probeSkills(ctx, workspaceID, machineID, chunk)
		}
		for _, skillPath := range chunk {
			item := ImportBatchItem{Path: skillPath}
			fetched, err := s.readRuntimeSkill(ctx, workspaceID, machineID, skillPath)
			if err != nil {
				item.Result = ImportResult{Status: ImportFailed, Reason: syncFailureReason(err)}
				out.Items = append(out.Items, item)
				continue
			}
			name, description, content, verr := validateWrite(fetched.write)
			if verr != nil {
				item.Result = ImportResult{Status: ImportFailed, Reason: "skill_content_too_large"}
				out.Items = append(out.Items, item)
				continue
			}
			result, err := s.applyImport(ctx, workspaceID, actorID,
				Write{Name: name, Description: description, Content: content},
				SourceRuntime, fetched.origin, onConflict, meta)
			if err != nil {
				item.Result = ImportResult{Status: ImportFailed, Reason: syncFailureReason(err)}
				out.Items = append(out.Items, item)
				continue
			}
			item.Result = result
			item.Tool, _ = fetched.origin["tool"].(string)
			if result.Skill != nil {
				item.Name = result.Skill.Name
			} else {
				item.Name = fetched.write.Name
			}
			out.Items = append(out.Items, item)
		}
	}
	return out, nil
}

// normalizeImportPaths validates the path list of a batch import.
func normalizeImportPaths(paths []string) ([]string, error) {
	out := make([]string, 0, len(paths))
	seen := make(map[string]bool, len(paths))
	for _, raw := range paths {
		skillPath := strings.TrimSpace(raw)
		if skillPath == "" {
			continue
		}
		if len([]rune(skillPath)) > maxImportURLRunes {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "paths"})
		}
		if seen[skillPath] {
			continue
		}
		if len(out) >= maxImportBatchPaths {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "paths"})
		}
		seen[skillPath] = true
		out = append(out, skillPath)
	}
	if len(out) == 0 {
		return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "paths"})
	}
	return out, nil
}

// applyImport resolves name conflicts and writes to the directory inside a transaction.
func (s *Service) applyImport(ctx context.Context, workspaceID, actorID string, write Write,
	source string, origin map[string]any, onConflict string, meta RequestMeta) (ImportResult, error) {

	originJSON, err := json.Marshal(origin)
	if err != nil {
		return ImportResult{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return ImportResult{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var existingID string
	var existingVersion int
	var existingIsBuiltin bool
	err = tx.QueryRow(ctx, `
		SELECT id, version, is_builtin FROM skills
		WHERE workspace_id = $1 AND lower(name) = lower($2) AND deleted_at IS NULL
		FOR UPDATE`, workspaceID, write.Name).Scan(&existingID, &existingVersion, &existingIsBuiltin)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return ImportResult{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	exists := err == nil

	result := ImportResult{}
	switch {
	case exists && onConflict == OnConflictFail:
		return ImportResult{
			Status: ImportConflict, Reason: "skill_name_exists",
			ExistingID: existingID, ExistingName: write.Name, ExistingVer: existingVersion,
		}, nil
	case exists && onConflict == OnConflictSkip:
		return ImportResult{
			Status: ImportSkipped, Reason: "skill_name_exists",
			ExistingID: existingID, ExistingName: write.Name, ExistingVer: existingVersion,
		}, nil
	case exists && existingIsBuiltin && onConflict == OnConflictOverwrite:
		return ImportResult{
			Status: ImportConflict, Reason: "builtin_skill_cannot_overwrite",
			ExistingID: existingID, ExistingName: write.Name, ExistingVer: existingVersion,
		}, nil
	case exists && onConflict == OnConflictOverwrite:
		next := existingVersion + 1
		if _, err := tx.Exec(ctx, `
			INSERT INTO skill_versions (workspace_id, skill_id, version, content, created_by)
			VALUES ($1, $2, $3, $4, $5)`, workspaceID, existingID, next, write.Content, actorID); err != nil {
			return ImportResult{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE skills SET description = $2, version = $3, source = $4, origin = $5, updated_at = now()
			WHERE id = $1`, existingID, write.Description, next, source, originJSON); err != nil {
			return ImportResult{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
			Action: "workspace.skill.import", TargetKind: "skill", TargetID: existingID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{"version": next, "source": source, "on_conflict": onConflict},
		}); err != nil {
			return ImportResult{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := tx.Commit(ctx); err != nil {
			return ImportResult{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		item, err := s.Get(ctx, workspaceID, existingID)
		if err != nil {
			return ImportResult{}, err
		}
		return ImportResult{Status: ImportUpdated, Skill: &item}, nil
	}

	name := write.Name
	if exists && onConflict == OnConflictRename {
		name = s.availableName(ctx, tx, workspaceID, write.Name)
	}

	var id string
	err = tx.QueryRow(ctx, `
		INSERT INTO skills (workspace_id, name, description, version, source, origin, created_by)
		VALUES ($1, $2, $3, 1, $4, $5, $6) RETURNING id`,
		workspaceID, name, write.Description, source, originJSON, actorID).Scan(&id)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return ImportResult{Status: ImportConflict, Reason: "skill_name_exists"}, nil
		}
		return ImportResult{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO skill_versions (workspace_id, skill_id, version, content, created_by)
		VALUES ($1, $2, 1, $3, $4)`, workspaceID, id, write.Content, actorID); err != nil {
		return ImportResult{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
		Action: "workspace.skill.import", TargetKind: "skill", TargetID: id,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"version": 1, "source": source, "on_conflict": onConflict},
	}); err != nil {
		return ImportResult{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return ImportResult{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	item, err := s.Get(ctx, workspaceID, id)
	if err != nil {
		return ImportResult{}, err
	}
	result.Status = ImportCreated
	result.Skill = &item
	return result, nil
}

// availableName generates an available name with a -2 / -3 … suffix on conflict.
func (s *Service) availableName(ctx context.Context, tx pgx.Tx, workspaceID, name string) string {
	for i := 2; i <= 50; i++ {
		suffix := fmt.Sprintf("-%d", i)
		candidate := truncateRunes(name, 80-len([]rune(suffix))) + suffix
		var exists bool
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM skills
				WHERE workspace_id = $1 AND lower(name) = lower($2) AND deleted_at IS NULL)`,
			workspaceID, candidate).Scan(&exists); err != nil {
			return candidate
		}
		if !exists {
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

type importContent struct {
	write  Write
	origin map[string]any
}

// importFromRepo reads SKILL.md from a repo. Supports GitHub file, directory and raw URLs.
func (s *Service) importFromRepo(ctx context.Context, rawURL string) (importContent, error) {
	target, origin, err := repoFetchTarget(rawURL)
	if err != nil {
		return importContent{}, err
	}
	body, err := s.fetch(ctx, target)
	if err != nil {
		return importContent{}, err
	}
	name, description, content := parseSkillFile(body, originNameHint(rawURL))
	if content == "" {
		return importContent{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "skill_content_empty"})
	}
	return importContent{
		write:  Write{Name: name, Description: description, Content: content},
		origin: origin,
	}, nil
}

// importFromRuntime reads runtime skill content from a machine.
//
// Snapshots are produced by on-demand probing and may contain metadata only; when content is
// missing, ask the control plane to probe once and read again. A failed probe still rejects the
// import as "content unavailable" rather than pretending it succeeded.
func (s *Service) importFromRuntime(ctx context.Context, workspaceID, machineID, skillPath string) (importContent, error) {
	content, err := s.readRuntimeSkill(ctx, workspaceID, machineID, skillPath)
	if err == nil || s.probeSkills == nil || !isRuntimeContentMissing(err) {
		return content, err
	}
	if probeErr := s.probeSkills(ctx, workspaceID, machineID, []string{skillPath}); probeErr != nil {
		return importContent{}, err
	}
	return s.readRuntimeSkill(ctx, workspaceID, machineID, skillPath)
}

// isRuntimeContentMissing reports whether the error means the skill was found but the snapshot has no content.
func isRuntimeContentMissing(err error) bool {
	var apiErr v1.APIError
	if !errors.As(err, &apiErr) {
		return false
	}
	reason, _ := apiErr.Details["reason"].(string)
	return reason == "runtime_skill_content_unavailable"
}

func (s *Service) readRuntimeSkill(ctx context.Context, workspaceID, machineID, skillPath string) (importContent, error) {
	if _, err := uuid.Parse(strings.TrimSpace(machineID)); err != nil {
		return importContent{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "machine_id"})
	}
	skillPath = strings.TrimSpace(skillPath)
	if skillPath == "" || len([]rune(skillPath)) > maxImportURLRunes {
		return importContent{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "path"})
	}
	var raw []byte
	err := s.pool.QueryRow(ctx, `
		SELECT runtime_skills FROM machines
		WHERE workspace_id = $1 AND id = $2 AND revoked_at IS NULL`, workspaceID, machineID).Scan(&raw)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return importContent{}, v1.NewAPIError(v1.ErrNotFound, map[string]any{"reason": "machine_not_found"})
		}
		return importContent{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	var records []runtimeSkillRecord
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &records); err != nil {
			return importContent{}, v1.NewAPIError(v1.ErrInternal, map[string]any{"reason": "invalid_stored_runtime_skills"})
		}
	}
	for _, record := range records {
		if record.Path != skillPath {
			continue
		}
		if strings.TrimSpace(record.Content) == "" {
			return importContent{}, v1.NewAPIError(v1.ErrConflict, map[string]any{
				"reason": "runtime_skill_content_unavailable",
			})
		}
		return importContent{
			write: Write{Name: record.Name, Description: record.Description, Content: record.Content},
			origin: map[string]any{
				"kind": SourceRuntime, "machine_id": machineID, "tool": record.Tool, "path": record.Path,
			},
		}, nil
	}
	return importContent{}, v1.NewAPIError(v1.ErrNotFound, map[string]any{"reason": "runtime_skill_not_found"})
}

// runtimeSkillRecord matches the shape written to runtime_skills by machine heartbeats.
type runtimeSkillRecord struct {
	Tool        string    `json:"tool"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Path        string    `json:"path"`
	Hash        string    `json:"hash"`
	Content     string    `json:"content"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// repoFetchTarget normalizes an allowed repo URL into a directly fetchable raw URL and builds origin info.
//
// Only github.com / raw.githubusercontent.com are accepted: no general web fetching, so content
// from arbitrary sites cannot become a skill; a bare repo URL maps to the root SKILL.md on the default branch.
func repoFetchTarget(raw string) (fetchURL string, origin map[string]any, err error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len([]rune(raw)) > maxImportURLRunes {
		return "", nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "url"})
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
		return "", nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "url_unsupported"})
	}
	host := strings.ToLower(parsed.Host)
	segments := splitPath(parsed.Path)
	if len(segments) == 0 || hasDotDot(segments) {
		return "", nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "url_unsupported"})
	}

	switch host {
	case "github.com", "www.github.com":
		if len(segments) < 2 {
			return "", nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "url_unsupported"})
		}
		owner, repo := segments[0], strings.TrimSuffix(segments[1], ".git")
		rest := segments[2:]
		ref, filePath := "HEAD", "SKILL.md"
		switch {
		case len(rest) == 0:
		case (rest[0] == "blob" || rest[0] == "tree" || rest[0] == "raw") && len(rest) >= 3:
			ref = rest[1]
			filePath = strings.Join(rest[2:], "/")
			if rest[0] == "tree" {
				filePath = path.Join(filePath, "SKILL.md")
			}
		default:
			return "", nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "url_unsupported"})
		}
		if !strings.HasSuffix(strings.ToLower(filePath), ".md") {
			return "", nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "url_unsupported"})
		}
		fetchURL = "https://raw.githubusercontent.com/" + owner + "/" + repo + "/" + ref + "/" + filePath
		origin = map[string]any{"kind": SourceRepo, "url": raw, "ref": ref, "path": filePath}
		return fetchURL, origin, nil
	case "raw.githubusercontent.com":
		if len(segments) < 3 || !strings.HasSuffix(strings.ToLower(segments[len(segments)-1]), ".md") {
			return "", nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "url_unsupported"})
		}
		origin = map[string]any{
			"kind": SourceRepo, "url": raw, "ref": segments[2],
			"path": strings.Join(segments[3:], "/"),
		}
		return raw, origin, nil
	default:
		return "", nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "url_host_unsupported"})
	}
}

func splitPath(p string) []string {
	trimmed := strings.Trim(p, "/")
	if trimmed == "" {
		return nil
	}
	return strings.Split(trimmed, "/")
}

func hasDotDot(segments []string) bool {
	for _, segment := range segments {
		if segment == ".." || segment == "." {
			return true
		}
	}
	return false
}

// originNameHint returns the package directory name from the URL as the name fallback when frontmatter is absent.
func originNameHint(raw string) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	segments := splitPath(parsed.Path)
	for i := len(segments) - 1; i >= 0; i-- {
		if strings.HasSuffix(strings.ToLower(segments[i]), ".md") {
			continue
		}
		if i > 0 && (segments[i-1] == "tree" || segments[i-1] == "blob") {
			continue
		}
		if segments[i] == "tree" || segments[i] == "blob" || segments[i] == "raw" {
			continue
		}
		return segments[i]
	}
	if len(segments) >= 2 {
		return strings.TrimSuffix(segments[1], ".git")
	}
	return ""
}

// parseSkillFile reads SKILL.md: frontmatter supplies name and description, the body becomes the content.
func parseSkillFile(body []byte, nameHint string) (name, description, content string) {
	text := strings.ReplaceAll(string(body), "\r\n", "\n")
	trimmed := strings.TrimSpace(text)
	front := map[string]string{}
	if strings.HasPrefix(trimmed, "---\n") {
		if end := strings.Index(trimmed[4:], "\n---"); end >= 0 {
			block := trimmed[4 : 4+end]
			for _, line := range strings.Split(block, "\n") {
				key, value, ok := strings.Cut(line, ":")
				if !ok {
					continue
				}
				key = strings.ToLower(strings.TrimSpace(key))
				value = strings.Trim(strings.TrimSpace(value), `"'`)
				if key == "name" || key == "description" {
					front[key] = value
				}
			}
			rest := trimmed[4+end+4:]
			trimmed = strings.TrimSpace(strings.TrimPrefix(rest, "---"))
		}
	}
	name = strings.TrimSpace(front["name"])
	if name == "" {
		name = strings.TrimSpace(nameHint)
	}
	if name == "" {
		name = "imported-skill"
	}
	description = strings.TrimSpace(front["description"])
	content = strings.TrimSpace(trimmed)
	return name, description, content
}

// fetch reads remote content: size-limited, non-HTTPS redirects rejected, timeouts fail.
func (s *Service) fetch(ctx context.Context, rawURL string) ([]byte, error) {
	fetcher := s.fetcher
	if fetcher == nil {
		fetcher = defaultFetch
	}
	body, err := fetcher(ctx, rawURL)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "repo_fetch_failed"})
	}
	if len(body) > maxImportBytes {
		return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "skill_too_large"})
	}
	if len(strings.TrimSpace(string(body))) == 0 {
		return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "skill_content_empty"})
	}
	return body, nil
}

// SetFetcher lets tests inject a remote reader.
func (s *Service) SetFetcher(fetcher Fetcher) { s.fetcher = fetcher }

var cgnatPrefix = netip.MustParsePrefix("100.64.0.0/10")

// isAllowedRepoHost reports whether host matches the GitHub allowlist without port or credentials.
func isAllowedRepoHost(host string) bool {
	switch strings.ToLower(host) {
	case "raw.githubusercontent.com", "github.com", "www.github.com":
		return true
	default:
		return false
	}
}

// validateFetchURL enforces HTTPS and the GitHub host allowlist on every request hop.
func validateFetchURL(rawURL string) (*url.URL, error) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return nil, err
	}
	if parsed.Scheme != "https" {
		return nil, errors.New("non-https url is not allowed")
	}
	if parsed.User != nil {
		return nil, errors.New("url userinfo is not allowed")
	}
	if !isAllowedRepoHost(parsed.Host) {
		return nil, errors.New("fetch host is not allowed")
	}
	return parsed, nil
}

// isBlockedIP reports whether an IP address belongs to loopback, private, link-local, multicast, or CGNAT space.
func isBlockedIP(addr netip.Addr) bool {
	addr = addr.Unmap()
	if !addr.IsValid() {
		return true
	}
	return addr.IsLoopback() ||
		addr.IsPrivate() ||
		addr.IsLinkLocalUnicast() ||
		addr.IsLinkLocalMulticast() ||
		addr.IsMulticast() ||
		addr.IsUnspecified() ||
		cgnatPrefix.Contains(addr)
}

// safeDialContext resolves hostnames once, rejects private/internal IPs, and dials the verified IP directly.
func safeDialContext(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if isBlockedIP(ip) {
			return nil, errors.New("refused connection to blocked ip")
		}
		return (&net.Dialer{Timeout: repoFetchTimeout}).DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
	}
	addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	var allowed []string
	for _, item := range addrs {
		ip, ok := netip.AddrFromSlice(item.IP)
		if !ok || isBlockedIP(ip) {
			return nil, errors.New("resolved ip is blocked")
		}
		allowed = append(allowed, ip.Unmap().String())
	}
	if len(allowed) == 0 {
		return nil, errors.New("no resolved addresses")
	}
	dialer := &net.Dialer{Timeout: repoFetchTimeout}
	var lastErr error
	for _, targetIP := range allowed {
		conn, dialErr := dialer.DialContext(ctx, network, net.JoinHostPort(targetIP, port))
		if dialErr == nil {
			return conn, nil
		}
		lastErr = dialErr
	}
	return nil, lastErr
}

var defaultHTTPClient = &http.Client{
	Timeout: repoFetchTimeout,
	Transport: &http.Transport{
		DialContext: safeDialContext,
	},
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= maxRepoRedirects {
			return errors.New("too many redirects")
		}
		if _, err := validateFetchURL(req.URL.String()); err != nil {
			return err
		}
		return nil
	},
}

func defaultFetch(ctx context.Context, rawURL string) ([]byte, error) {
	parsed, err := validateFetchURL(rawURL)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "text/plain")
	resp, err := defaultHTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetch %s: status %d", rawURL, resp.StatusCode)
	}
	limited := io.LimitReader(resp.Body, maxImportBytes+1)
	return io.ReadAll(limited)
}
