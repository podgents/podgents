package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/avatar"
)

const (
	maxAppName        = 80
	maxAppDescription = 2000
	maxBuildArgValue  = 4096
)

// GitSource is the git build source configuration.
type GitSource struct {
	ConnectionID string `json:"connection_id,omitempty"`
	// Repository is the full clone URL (https://host/path.git or ssh).
	Repository string `json:"repository"`
	Branch     string `json:"branch,omitempty"`
	Commit     string `json:"commit,omitempty"`
	// DockerfilePath and ContextDir are relative to the repo root and must not escape it.
	DockerfilePath string            `json:"dockerfile_path"`
	ContextDir     string            `json:"context_dir"`
	BuildCommand   string            `json:"build_command,omitempty"`
	BuildArgs      map[string]string `json:"build_args,omitempty"`
	// Registry target for the built image: registry connection and full repository path.
	RegistryConnectionID string `json:"registry_connection_id,omitempty"`
	ImageRepository      string `json:"image_repository"`
	ImageTag             string `json:"image_tag,omitempty"`
}

// ImageSource is the existing-image source configuration.
type ImageSource struct {
	ConnectionID string `json:"connection_id,omitempty"`
	// Reference is the user-supplied image reference (mutable tag or digest).
	Reference string `json:"reference"`
	// Platform is the expected architecture (e.g. linux/amd64); empty checks the executor's platform.
	Platform string `json:"platform,omitempty"`
}

// App is the app view; contains no secrets.
type App struct {
	ID                 string         `json:"id"`
	Name               string         `json:"name"`
	Description        string         `json:"description"`
	OwnerID            string         `json:"owner_id"`
	Source             string         `json:"source"`
	TrunkBranch        string         `json:"trunk_branch,omitempty"`
	ServicePort        int            `json:"service_port"`
	ServiceName        string         `json:"service_name"`
	WorkloadKind       string         `json:"workload_kind"`
	SourceConnectionID string         `json:"source_connection_id,omitempty"`
	Git                *GitSource     `json:"git,omitempty"`
	Image              *ImageSource   `json:"image,omitempty"`
	ProjectIDs         []string       `json:"project_ids"`
	Avatar             string         `json:"avatar"`
	CreatedBy          string         `json:"created_by"`
	CreatedAt          time.Time      `json:"created_at"`
	UpdatedAt          time.Time      `json:"updated_at"`
	Version            int            `json:"version"`
	LatestVersion      *VersionDigest `json:"latest_version,omitempty"`
}

// VersionDigest is the latest-version summary shown in app lists.
type VersionDigest struct {
	ID            string     `json:"id"`
	ImageDigest   string     `json:"image_digest"`
	CommitSHA     string     `json:"commit_sha,omitempty"`
	CommitMessage string     `json:"commit_message,omitempty"`
	CommitAuthor  string     `json:"commit_author,omitempty"`
	CommitAt      *time.Time `json:"commit_at,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
}

// CreateInput is the create-app request.
type CreateInput struct {
	Name         string       `json:"name"`
	Description  string       `json:"description"`
	OwnerID      string       `json:"owner_id"`
	Source       string       `json:"source"`
	TrunkBranch  string       `json:"trunk_branch"`
	ServicePort  int          `json:"service_port"`
	ServiceName  string       `json:"service_name"`
	WorkloadKind string       `json:"workload_kind"`
	ProjectIDs   []string     `json:"project_ids"`
	Git          *GitSource   `json:"git"`
	Image        *ImageSource `json:"image"`
	// Avatar is the avatar value (see internal/avatar); empty means unset.
	Avatar string `json:"avatar"`
}

// UpdateInput is the update-app request; omitted fields stay unchanged.
type UpdateInput struct {
	Name         *string      `json:"name"`
	Description  *string      `json:"description"`
	OwnerID      *string      `json:"owner_id"`
	Source       *string      `json:"source"`
	TrunkBranch  *string      `json:"trunk_branch"`
	ServicePort  *int         `json:"service_port"`
	ServiceName  *string      `json:"service_name"`
	WorkloadKind *string      `json:"workload_kind"`
	ProjectIDs   *[]string    `json:"project_ids"`
	Git          *GitSource   `json:"git"`
	Image        *ImageSource `json:"image"`
	// Avatar is updated only when provided.
	Avatar *string `json:"avatar"`
}

var (
	envKeyPattern   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)
	gitCommitSHA    = regexp.MustCompile(`^[0-9a-f]{7,64}$`)
	imageTagPattern = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`)
	imageDigestRe   = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
)

func normalizeAppName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", errInvalid("name", "required")
	}
	if utf8.RuneCountInString(name) > maxAppName {
		return "", errInvalid("name", "too_long")
	}
	return name, nil
}

func normalizeDescription(description string) (string, error) {
	description = strings.TrimSpace(description)
	if utf8.RuneCountInString(description) > maxAppDescription {
		return "", errInvalid("description", "too_long")
	}
	return description, nil
}

func validatePort(port int) error {
	if port < 1 || port > 65535 {
		return errInvalid("service_port", "out_of_range")
	}
	return nil
}

// cleanRelativePath validates that Dockerfile/context paths cannot escape the repo root.
func cleanRelativePath(field, value string, fallback string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		value = fallback
	}
	value = strings.TrimPrefix(value, "./")
	if value == "" {
		value = "."
	}
	if strings.HasPrefix(value, "/") || strings.Contains(value, "\x00") {
		return "", errInvalid(field, "must_be_relative")
	}
	for _, segment := range strings.Split(value, "/") {
		if segment == ".." {
			return "", errInvalid(field, "must_not_escape_repository")
		}
	}
	return value, nil
}

// validGitRepository accepts only the clone address forms the control plane talks to: HTTP(S), ssh://,
// or the scp-like user@host:path. Local and transport-specific forms (file://, ext::) are rejected so a
// stored address cannot read the host filesystem or run a git helper. A leading dash is never a URL.
func validGitRepository(value string) bool {
	if strings.HasPrefix(value, "-") {
		return false
	}
	lower := strings.ToLower(value)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "ssh://") {
		parsed, err := url.Parse(value)
		return err == nil && parsed.Host != "" && parsed.Path != ""
	}
	// scp-like: the colon separates host and path, so a scheme such as file: or ext: has no user@ before it.
	at := strings.IndexByte(value, '@')
	colon := strings.IndexByte(value, ':')
	return at > 0 && colon > at+1 && !strings.ContainsAny(value[:at], ":/")
}

func validateGitSource(in *GitSource) error {
	if in == nil {
		return errInvalid("git", "required")
	}
	in.Repository = strings.TrimSpace(in.Repository)
	if in.Repository == "" {
		return errInvalid("git.repository", "required")
	}
	if len(in.Repository) > 2048 || strings.ContainsAny(in.Repository, " \t\r\n\x00") {
		return errInvalid("git.repository", "invalid")
	}
	if !validGitRepository(in.Repository) {
		return errInvalid("git.repository", "unsupported_scheme")
	}
	in.Branch = strings.TrimSpace(in.Branch)
	in.Commit = strings.ToLower(strings.TrimSpace(in.Commit))
	if in.Commit != "" && !gitCommitSHA.MatchString(in.Commit) {
		return errInvalid("git.commit", "invalid")
	}
	if in.Branch == "" && in.Commit == "" {
		return errInvalid("git.branch", "branch_or_commit_required")
	}
	if len(in.Branch) > 255 {
		return errInvalid("git.branch", "too_long")
	}
	var err error
	if in.DockerfilePath, err = cleanRelativePath("git.dockerfile_path", in.DockerfilePath, "Dockerfile"); err != nil {
		return err
	}
	if in.ContextDir, err = cleanRelativePath("git.context_dir", in.ContextDir, "."); err != nil {
		return err
	}
	in.BuildCommand = strings.TrimSpace(in.BuildCommand)
	if len(in.BuildCommand) > 1024 || strings.ContainsAny(in.BuildCommand, "\x00\r\n") {
		return errInvalid("git.build_command", "invalid")
	}
	if in.BuildArgs == nil {
		in.BuildArgs = map[string]string{}
	}
	for key, value := range in.BuildArgs {
		if !envKeyPattern.MatchString(key) {
			return errInvalid("git.build_args", "invalid_key")
		}
		if len(value) > maxBuildArgValue || strings.ContainsAny(value, "\x00") {
			return errInvalid("git.build_args", "value_too_long")
		}
	}
	in.ImageRepository = strings.TrimSpace(in.ImageRepository)
	if in.ImageRepository == "" {
		return errInvalid("git.image_repository", "required")
	}
	if !validImageRepository(in.ImageRepository) {
		return errInvalid("git.image_repository", "invalid")
	}
	in.ImageTag = strings.TrimSpace(in.ImageTag)
	if in.ImageTag != "" && !imageTagPattern.MatchString(in.ImageTag) {
		return errInvalid("git.image_tag", "invalid")
	}
	return nil
}

func validateImageSource(in *ImageSource) error {
	if in == nil {
		return errInvalid("image", "required")
	}
	in.Reference = strings.TrimSpace(in.Reference)
	if in.Reference == "" {
		return errInvalid("image.reference", "required")
	}
	if !validImageReference(in.Reference) {
		return errInvalid("image.reference", "invalid")
	}
	in.Platform = strings.TrimSpace(in.Platform)
	if in.Platform != "" && !validPlatform(in.Platform) {
		return errInvalid("image.platform", "invalid")
	}
	return nil
}

// validImageRepository validates a repository address without tag/digest (host[:port]/path).
func validImageRepository(value string) bool {
	if strings.TrimSpace(value) == "" || len(value) > 512 || strings.ContainsAny(value, " \t\r\n\x00@") {
		return false
	}
	if strings.HasSuffix(value, "/") || strings.HasPrefix(value, "/") || strings.Contains(value, "//") {
		return false
	}
	if slash := strings.Index(value, "/"); slash >= 0 {
		host := value[:slash]
		rest := value[slash+1:]
		if strings.Contains(rest, ":") {
			return false
		}
		if colon := strings.Index(host, ":"); colon >= 0 {
			port := host[colon+1:]
			if colon == 0 || port == "" || strings.Contains(port, ":") {
				return false
			}
			for _, r := range port {
				if r < '0' || r > '9' {
					return false
				}
			}
		}
	} else if strings.Contains(value, ":") {
		return false
	}
	return true
}

// validImageReference validates a parseable image reference with optional tag or digest.
func validImageReference(value string) bool {
	if len(value) > 1024 || strings.ContainsAny(value, " \t\r\n\x00") {
		return false
	}
	if at := strings.Index(value, "@"); at >= 0 {
		return imageDigestRe.MatchString(value[at+1:]) && validImageRepository(value[:at])
	}
	lastSlash := strings.LastIndex(value, "/")
	lastColon := strings.LastIndex(value, ":")
	if lastColon > lastSlash {
		return imageTagPattern.MatchString(value[lastColon+1:]) && validImageRepository(value[:lastColon])
	}
	return validImageRepository(value)
}

func validPlatform(value string) bool {
	parts := strings.Split(value, "/")
	if len(parts) != 2 && len(parts) != 3 {
		return false
	}
	for _, part := range parts {
		if part == "" {
			return false
		}
		for _, r := range part {
			if !(r >= 'a' && r <= 'z') && !(r >= '0' && r <= '9') && r != '.' && r != '-' && r != '_' && r != 'v' {
				return false
			}
		}
	}
	return true
}

func normalizeProjectIDs(ids []string) ([]string, error) {
	out := make([]string, 0, len(ids))
	seen := map[string]bool{}
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, err := uuid.Parse(id); err != nil {
			return nil, errInvalid("project_ids", "invalid_uuid")
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out, nil
}

// Create makes an app: validates owner, projects and source, then writes the app, project links and creator grant.
func (s *Service) Create(ctx context.Context, workspaceID, actorUserID string, in CreateInput, meta RequestMeta) (App, error) {
	name, err := normalizeAppName(in.Name)
	if err != nil {
		return App{}, err
	}
	description, err := normalizeDescription(in.Description)
	if err != nil {
		return App{}, err
	}
	if in.OwnerID == "" {
		in.OwnerID = actorUserID
	}
	if _, err := uuid.Parse(in.OwnerID); err != nil {
		return App{}, errInvalid("owner_id", "invalid_uuid")
	}
	if in.ServicePort == 0 {
		in.ServicePort = 8080
	}
	if err := validatePort(in.ServicePort); err != nil {
		return App{}, err
	}
	serviceName, err := normalizeServiceName("service_name", in.ServiceName)
	if err != nil {
		return App{}, err
	}
	workloadKind, err := normalizeWorkloadKind("workload_kind", in.WorkloadKind)
	if err != nil {
		return App{}, err
	}
	projectIDs, err := normalizeProjectIDs(in.ProjectIDs)
	if err != nil {
		return App{}, err
	}
	source := strings.TrimSpace(in.Source)
	trunkBranch := strings.TrimSpace(in.TrunkBranch)
	switch source {
	case "git":
		if in.Git != nil && trunkBranch != "" && strings.TrimSpace(in.Git.Branch) == "" {
			in.Git.Branch = trunkBranch
		}
		if err := validateGitSource(in.Git); err != nil {
			return App{}, err
		}
		if trunkBranch == "" {
			trunkBranch = strings.TrimSpace(in.Git.Branch)
		}
		if trunkBranch == "" {
			trunkBranch = "main"
		}
		if len(trunkBranch) > 255 {
			return App{}, errInvalid("trunk_branch", "too_long")
		}
	case "image":
		trunkBranch = ""
		if err := validateImageSource(in.Image); err != nil {
			return App{}, err
		}
	default:
		return App{}, errInvalid("source", "must_be_git_or_image")
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return App{}, errUnavailable("")
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if err := requireMemberTx(ctx, tx, workspaceID, in.OwnerID); err != nil {
		return App{}, err
	}
	if err := requireManageableProjectsTx(ctx, tx, workspaceID, actorUserID, projectIDs, nil); err != nil {
		return App{}, err
	}
	connectionID, err := s.validateConnectionsTx(ctx, tx, workspaceID, source, in.Git, in.Image)
	if err != nil {
		return App{}, err
	}
	sourceConfig, err := json.Marshal(sourceConfigFor(source, in.Git, in.Image))
	if err != nil {
		return App{}, errInvalid("source", "invalid")
	}
	avatarValue, err := avatar.Resolve(ctx, tx, workspaceID, avatar.KindApp, in.Avatar)
	if err != nil {
		return App{}, err
	}
	appID := s.newID()
	explicitServiceName := serviceName != ""
	if !explicitServiceName {
		serviceName = DeriveServiceName(name, appID)
		var taken bool
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM apps
				WHERE workspace_id = $1 AND service_name = $2 AND deleted_at IS NULL
			)`, workspaceID, serviceName).Scan(&taken); err != nil {
			return App{}, errUnavailable("")
		}
		if taken {
			suffix := strings.ReplaceAll(appID, "-", "")
			if len(suffix) > 6 {
				suffix = suffix[:6]
			}
			prefix := serviceName
			if len(prefix) > 63-1-len(suffix) {
				prefix = strings.TrimRight(prefix[:63-1-len(suffix)], "-")
			}
			serviceName = prefix + "-" + suffix
		}
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO apps (id, workspace_id, name, description, owner_id, source, trunk_branch, service_port,
		                  service_name, workload_kind, source_connection_id, source_config, avatar, created_by)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,NULLIF($11,'')::uuid,$12,$13,$14)`,
		appID, workspaceID, name, description, in.OwnerID, source, trunkBranch, in.ServicePort,
		serviceName, workloadKind, connectionID, sourceConfig, avatarValue.String(), actorUserID); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			if pgErr.ConstraintName == "apps_workspace_service_name" {
				return App{}, errConflict("service_name_exists")
			}
			return App{}, errConflict("app_name_exists")
		}
		return App{}, errUnavailable("")
	}
	for _, projectID := range projectIDs {
		if _, err := tx.Exec(ctx, `
			INSERT INTO project_apps (workspace_id, project_id, app_id, linked_by)
			VALUES ($1,$2,$3,$4)
			ON CONFLICT (project_id, app_id) DO UPDATE SET linked_by = EXCLUDED.linked_by, linked_at = now()`,
			workspaceID, projectID, appID, actorUserID); err != nil {
			return App{}, errUnavailable("")
		}
	}
	// Members creating an app automatically get a grant for it; duplicate appends are skipped.
	if _, err := tx.Exec(ctx, `
		UPDATE workspace_members
		SET app_ids = array_append(app_ids, $3::text), version = version + 1, updated_at = now()
		WHERE workspace_id = $1 AND user_id = $2 AND removed_at IS NULL
		  AND NOT (app_ids @> ARRAY[$3::text])`,
		workspaceID, actorUserID, appID); err != nil {
		return App{}, errUnavailable("")
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorUserID,
		Action: "app.created", TargetKind: "app", TargetID: appID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"source": source, "owner_id": in.OwnerID, "project_ids": projectIDs},
	}); err != nil {
		return App{}, errUnavailable("")
	}
	if err := tx.Commit(ctx); err != nil {
		return App{}, errUnavailable("")
	}
	if s.onAppCreated != nil {
		_ = s.onAppCreated(ctx, workspaceID, "app", appID, name, actorUserID)
	}
	return s.Get(ctx, workspaceID, appID)
}

func sourceConfigFor(source string, git *GitSource, image *ImageSource) map[string]any {
	if source == "git" && git != nil {
		return map[string]any{
			"repository":             git.Repository,
			"branch":                 git.Branch,
			"commit":                 git.Commit,
			"dockerfile_path":        git.DockerfilePath,
			"context_dir":            git.ContextDir,
			"build_command":          git.BuildCommand,
			"build_args":             git.BuildArgs,
			"registry_connection_id": git.RegistryConnectionID,
			"image_repository":       git.ImageRepository,
			"image_tag":              git.ImageTag,
		}
	}
	if image != nil {
		return map[string]any{"reference": image.Reference, "platform": image.Platform}
	}
	return map[string]any{}
}

func sourceConfigForInput(source string, cfg map[string]any) (git *GitSource, image *ImageSource) {
	if source == "git" {
		git = &GitSource{
			Repository:           stringValue(cfg["repository"]),
			Branch:               stringValue(cfg["branch"]),
			Commit:               stringValue(cfg["commit"]),
			DockerfilePath:       stringValue(cfg["dockerfile_path"]),
			ContextDir:           stringValue(cfg["context_dir"]),
			BuildCommand:         stringValue(cfg["build_command"]),
			RegistryConnectionID: stringValue(cfg["registry_connection_id"]),
			ImageRepository:      stringValue(cfg["image_repository"]),
			ImageTag:             stringValue(cfg["image_tag"]),
			BuildArgs:            map[string]string{},
		}
		if raw, ok := cfg["build_args"].(map[string]any); ok {
			for key, value := range raw {
				if text, ok := value.(string); ok {
					git.BuildArgs[key] = text
				}
			}
		}
		return git, nil
	}
	return nil, &ImageSource{Reference: stringValue(cfg["reference"]), Platform: stringValue(cfg["platform"])}
}

func stringValue(value any) string {
	text, _ := value.(string)
	return text
}

// populateSourceConnectionID bridges the stored source_connection_id column back into Git/Image source structs.
func populateSourceConnectionID(item *App) {
	if item == nil || item.SourceConnectionID == "" {
		return
	}
	if item.Source == "git" && item.Git != nil && item.Git.ConnectionID == "" {
		item.Git.ConnectionID = item.SourceConnectionID
	}
	if item.Source == "image" && item.Image != nil && item.Image.ConnectionID == "" {
		item.Image.ConnectionID = item.SourceConnectionID
	}
}

func requireMemberTx(ctx context.Context, tx pgx.Tx, workspaceID, userID string) error {
	var exists bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM workspace_members
		 WHERE workspace_id = $1 AND user_id = $2 AND removed_at IS NULL)`,
		workspaceID, userID).Scan(&exists); err != nil {
		return errUnavailable("")
	}
	if !exists {
		return errInvalid("owner_id", "not_workspace_member")
	}
	return nil
}

func requireManageableProjectsTx(ctx context.Context, tx pgx.Tx, workspaceID, actorUserID string, addedIDs, removedIDs []string) error {
	if len(addedIDs) == 0 && len(removedIDs) == 0 {
		return nil
	}
	var role string
	if err := tx.QueryRow(ctx, `
		SELECT role FROM workspace_members
		WHERE workspace_id = $1 AND user_id = $2 AND removed_at IS NULL`,
		workspaceID, actorUserID).Scan(&role); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return v1.NewAPIError(v1.ErrWorkspaceScope, nil)
		}
		return errUnavailable("")
	}
	isAdmin := role == "admin" || role == "superadmin"
	for _, projectID := range addedIDs {
		var createdBy string
		var archived bool
		err := tx.QueryRow(ctx, `
			SELECT created_by::text, (archived_at IS NOT NULL) FROM projects
			WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL`,
			workspaceID, projectID).Scan(&createdBy, &archived)
		if errors.Is(err, pgx.ErrNoRows) {
			return errInvalid("project_ids", "project_not_found")
		}
		if err != nil {
			return errUnavailable("")
		}
		if archived {
			return v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "project_archived", "project_id": projectID})
		}
		if !isAdmin && createdBy != actorUserID {
			return v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "not_project_manager", "project_id": projectID})
		}
	}
	for _, projectID := range removedIDs {
		var createdBy string
		var archived bool
		err := tx.QueryRow(ctx, `
			SELECT created_by::text, (archived_at IS NOT NULL) FROM projects
			WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL`,
			workspaceID, projectID).Scan(&createdBy, &archived)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return errUnavailable("")
		}
		if archived {
			return v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "project_archived", "project_id": projectID})
		}
		if !isAdmin && createdBy != actorUserID {
			return v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "not_project_manager", "project_id": projectID})
		}
	}
	return nil
}

func diffStringSets(current, desired []string) (added, removed []string) {
	currentSet := make(map[string]bool, len(current))
	for _, id := range current {
		currentSet[id] = true
	}
	desiredSet := make(map[string]bool, len(desired))
	for _, id := range desired {
		desiredSet[id] = true
		if !currentSet[id] {
			added = append(added, id)
		}
	}
	for _, id := range current {
		if !desiredSet[id] {
			removed = append(removed, id)
		}
	}
	return added, removed
}

func validateConnectionTx(ctx context.Context, q rowQuerier, workspaceID, field, connectionID, kind string) error {
	if connectionID == "" {
		return nil
	}
	if _, err := uuid.Parse(connectionID); err != nil {
		return errInvalid(field, "invalid_uuid")
	}
	var foundKind string
	err := q.QueryRow(ctx, `
		SELECT kind FROM connections
		WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL`,
		workspaceID, connectionID).Scan(&foundKind)
	if errors.Is(err, pgx.ErrNoRows) {
		return errInvalid(field, "connection_not_found")
	}
	if err != nil {
		return errUnavailable("")
	}
	if foundKind != kind {
		return errInvalid(field, "connection_kind_mismatch")
	}
	return nil
}

// PrimaryRegistryConnectionID returns the registry connection ID configured on an app's delivery source, if any.
func PrimaryRegistryConnectionID(item App) string {
	switch item.Source {
	case "git":
		if item.Git != nil {
			return strings.TrimSpace(item.Git.RegistryConnectionID)
		}
	case "image":
		if item.Image != nil {
			return strings.TrimSpace(item.Image.ConnectionID)
		}
	}
	return ""
}

func (s *Service) validateConnectionsTx(ctx context.Context, tx pgx.Tx, workspaceID, source string,
	git *GitSource, image *ImageSource) (string, error) {
	primary := ""
	if source == "git" && git != nil {
		if err := validateConnectionTx(ctx, tx, workspaceID, "git.connection_id", git.ConnectionID, "git"); err != nil {
			return "", err
		}
		if err := validateConnectionTx(ctx, tx, workspaceID, "git.registry_connection_id", git.RegistryConnectionID, "registry"); err != nil {
			return "", err
		}
		primary = git.ConnectionID
	}
	if source == "image" && image != nil {
		if err := validateConnectionTx(ctx, tx, workspaceID, "image.connection_id", image.ConnectionID, "registry"); err != nil {
			return "", err
		}
		primary = image.ConnectionID
	}
	return primary, nil
}

// Get returns app details with project links and the latest version.
func (s *Service) Get(ctx context.Context, workspaceID, appID string) (App, error) {
	if _, err := uuid.Parse(appID); err != nil {
		return App{}, errNotFound("")
	}
	item, err := s.load(ctx, s.pool, workspaceID, appID)
	if err != nil {
		return App{}, err
	}
	return item, nil
}

type rowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

func (s *Service) load(ctx context.Context, q rowQuerier, workspaceID, appID string) (App, error) {
	var item App
	var sourceConfig []byte
	err := q.QueryRow(ctx, `
		SELECT id, name, description, owner_id, source, trunk_branch, service_port,
		       service_name, workload_kind, coalesce(source_connection_id::text, ''), source_config, avatar,
		       created_by, created_at, updated_at, version
		FROM apps
		WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL`,
		workspaceID, appID).Scan(&item.ID, &item.Name, &item.Description, &item.OwnerID, &item.Source,
		&item.TrunkBranch, &item.ServicePort, &item.ServiceName, &item.WorkloadKind,
		&item.SourceConnectionID, &sourceConfig, &item.Avatar,
		&item.CreatedBy, &item.CreatedAt, &item.UpdatedAt, &item.Version)
	if errors.Is(err, pgx.ErrNoRows) {
		return App{}, errNotFound("")
	}
	if err != nil {
		return App{}, errUnavailable("")
	}
	item.CreatedAt = item.CreatedAt.UTC()
	item.UpdatedAt = item.UpdatedAt.UTC()
	config := map[string]any{}
	if len(sourceConfig) > 0 {
		if err := json.Unmarshal(sourceConfig, &config); err != nil {
			return App{}, errUnavailable("invalid_stored_source")
		}
	}
	item.Git, item.Image = sourceConfigForInput(item.Source, config)
	populateSourceConnectionID(&item)
	if item.Source == "git" && item.TrunkBranch == "" && item.Git != nil {
		item.TrunkBranch = item.Git.Branch
	}
	var projectsRaw []byte
	if err := q.QueryRow(ctx, `
		SELECT coalesce(json_agg(project_id ORDER BY project_id), '[]'::json)
		FROM project_apps WHERE workspace_id = $1 AND app_id = $2`,
		workspaceID, appID).Scan(&projectsRaw); err != nil {
		return App{}, errUnavailable("")
	}
	item.ProjectIDs = []string{}
	if len(projectsRaw) > 0 {
		if err := json.Unmarshal(projectsRaw, &item.ProjectIDs); err != nil {
			return App{}, errUnavailable("invalid_stored_projects")
		}
	}
	var latestID, latestDigest, latestCommit, latestCommitMsg, latestCommitAuthor string
	var latestCommitAt *time.Time
	var latestAt time.Time
	err = q.QueryRow(ctx, `
		SELECT id::text, image_digest, coalesce(commit_sha, ''), coalesce(commit_message, ''),
		       coalesce(commit_author, ''), commit_at, created_at
		FROM app_versions WHERE workspace_id = $1 AND app_id = $2
		ORDER BY created_at DESC LIMIT 1`, workspaceID, appID).Scan(
		&latestID, &latestDigest, &latestCommit, &latestCommitMsg, &latestCommitAuthor, &latestCommitAt, &latestAt)
	if err == nil {
		digest := &VersionDigest{
			ID: latestID, ImageDigest: latestDigest, CommitSHA: latestCommit,
			CommitMessage: latestCommitMsg, CommitAuthor: latestCommitAuthor, CreatedAt: latestAt.UTC(),
		}
		if latestCommitAt != nil {
			utc := latestCommitAt.UTC()
			digest.CommitAt = &utc
		}
		item.LatestVersion = digest
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return App{}, errUnavailable("")
	}
	return item, nil
}

// List returns apps visible to the caller: admins see all, members only granted apps.
// Fetches apps, projects and latest versions in one query to avoid per-app lookups.
func (s *Service) List(ctx context.Context, workspaceID, viewerID string) ([]App, error) {
	var role string
	var appIDs []string
	err := s.pool.QueryRow(ctx, `
		SELECT role, app_ids FROM workspace_members
		WHERE workspace_id = $1 AND user_id = $2 AND removed_at IS NULL`,
		workspaceID, viewerID).Scan(&role, &appIDs)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, v1.NewAPIError(v1.ErrWorkspaceScope, nil)
	}
	if err != nil {
		return nil, errUnavailable("")
	}
	rows, err := s.pool.Query(ctx, `
		SELECT a.id, a.name, a.description, a.owner_id, a.source, a.trunk_branch, a.service_port,
		       a.service_name, a.workload_kind, coalesce(a.source_connection_id::text, ''), a.source_config, a.avatar,
		       a.created_by, a.created_at, a.updated_at, a.version,
		       coalesce(p.project_ids, '[]'::json),
		       coalesce(v.id::text, ''), coalesce(v.image_digest, ''), coalesce(v.commit_sha, ''),
		       coalesce(v.commit_message, ''), coalesce(v.commit_author, ''), v.commit_at,
		       v.created_at
		FROM apps a
		LEFT JOIN LATERAL (
			SELECT json_agg(pa.project_id ORDER BY pa.project_id) AS project_ids
			FROM project_apps pa
			WHERE pa.workspace_id = a.workspace_id AND pa.app_id = a.id::text
		) p ON true
		LEFT JOIN LATERAL (
			SELECT id, image_digest, commit_sha, commit_message, commit_author, commit_at, created_at FROM app_versions
			WHERE workspace_id = a.workspace_id AND app_id = a.id
			ORDER BY created_at DESC LIMIT 1
		) v ON true
		WHERE a.workspace_id = $1 AND a.deleted_at IS NULL
		  AND ($2 <> 'member' OR a.id::text = ANY($3::text[]))
		ORDER BY a.updated_at DESC, a.id`, workspaceID, role, appIDs)
	if err != nil {
		return nil, errUnavailable("")
	}
	defer rows.Close()
	out := make([]App, 0)
	for rows.Next() {
		var item App
		var sourceConfig, projectsRaw []byte
		var latestID, latestDigest, latestCommit, latestCommitMsg, latestCommitAuthor string
		var latestCommitAt, latestAt *time.Time
		if err := rows.Scan(&item.ID, &item.Name, &item.Description, &item.OwnerID, &item.Source,
			&item.TrunkBranch, &item.ServicePort, &item.ServiceName, &item.WorkloadKind,
			&item.SourceConnectionID, &sourceConfig, &item.Avatar, &item.CreatedBy,
			&item.CreatedAt, &item.UpdatedAt, &item.Version, &projectsRaw,
			&latestID, &latestDigest, &latestCommit, &latestCommitMsg, &latestCommitAuthor, &latestCommitAt, &latestAt); err != nil {
			return nil, errUnavailable("")
		}
		item.CreatedAt = item.CreatedAt.UTC()
		item.UpdatedAt = item.UpdatedAt.UTC()
		config := map[string]any{}
		if len(sourceConfig) > 0 {
			if err := json.Unmarshal(sourceConfig, &config); err != nil {
				return nil, errUnavailable("invalid_stored_source")
			}
		}
		item.Git, item.Image = sourceConfigForInput(item.Source, config)
		populateSourceConnectionID(&item)
		if item.Source == "git" && item.TrunkBranch == "" && item.Git != nil {
			item.TrunkBranch = item.Git.Branch
		}
		item.ProjectIDs = []string{}
		if len(projectsRaw) > 0 {
			if err := json.Unmarshal(projectsRaw, &item.ProjectIDs); err != nil {
				return nil, errUnavailable("invalid_stored_projects")
			}
		}
		if latestID != "" && latestAt != nil {
			digest := &VersionDigest{
				ID: latestID, ImageDigest: latestDigest, CommitSHA: latestCommit,
				CommitMessage: latestCommitMsg, CommitAuthor: latestCommitAuthor, CreatedAt: latestAt.UTC(),
			}
			if latestCommitAt != nil {
				utc := latestCommitAt.UTC()
				digest.CommitAt = &utc
			}
			item.LatestVersion = digest
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, errUnavailable("")
	}
	return out, nil
}

// CanManage reports whether the caller may edit app metadata: owner or admin.
func (s *Service) CanManage(ctx context.Context, workspaceID, appID, userID string) (bool, error) {
	var ownerID, role string
	err := s.pool.QueryRow(ctx, `
		SELECT a.owner_id::text, m.role
		FROM apps a
		JOIN workspace_members m ON m.workspace_id = a.workspace_id AND m.user_id = $3 AND m.removed_at IS NULL
		WHERE a.workspace_id = $1 AND a.id = $2 AND a.deleted_at IS NULL`,
		workspaceID, appID, userID).Scan(&ownerID, &role)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, errNotFound("")
	}
	if err != nil {
		return false, errUnavailable("")
	}
	return ownerID == userID || role == "admin" || role == "superadmin", nil
}

// Update modifies app metadata and source; existing versions keep their original commit/digest and build args.
func (s *Service) Update(ctx context.Context, workspaceID, appID, actorUserID string, in UpdateInput,
	ifMatch *int, meta RequestMeta) (App, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return App{}, errUnavailable("")
	}
	defer func() { _ = tx.Rollback(ctx) }()

	current, err := s.loadForUpdate(ctx, tx, workspaceID, appID)
	if err != nil {
		return App{}, err
	}
	if ifMatch != nil && *ifMatch != current.Version {
		return App{}, errPrecondition(current.Version, *ifMatch)
	}
	if in.Name != nil {
		name, err := normalizeAppName(*in.Name)
		if err != nil {
			return App{}, err
		}
		current.Name = name
	}
	if in.Description != nil {
		description, err := normalizeDescription(*in.Description)
		if err != nil {
			return App{}, err
		}
		current.Description = description
	}
	if in.OwnerID != nil {
		if _, err := uuid.Parse(*in.OwnerID); err != nil {
			return App{}, errInvalid("owner_id", "invalid_uuid")
		}
		if err := requireMemberTx(ctx, tx, workspaceID, *in.OwnerID); err != nil {
			return App{}, err
		}
		current.OwnerID = *in.OwnerID
	}
	if in.ServicePort != nil {
		if err := validatePort(*in.ServicePort); err != nil {
			return App{}, err
		}
		current.ServicePort = *in.ServicePort
	}
	if in.ServiceName != nil {
		serviceName, err := normalizeServiceName("service_name", *in.ServiceName)
		if err != nil {
			return App{}, err
		}
		if serviceName == "" {
			serviceName = DeriveServiceName(current.Name, current.ID)
		}
		current.ServiceName = serviceName
	}
	if in.WorkloadKind != nil {
		workloadKind, err := normalizeWorkloadKind("workload_kind", *in.WorkloadKind)
		if err != nil {
			return App{}, err
		}
		current.WorkloadKind = workloadKind
	}
	if in.ServiceName != nil {
		if err := s.validateServiceNameChange(ctx, tx, workspaceID, appID, current.ServiceName); err != nil {
			return App{}, err
		}
	}
	if in.Avatar != nil {
		avatarValue, err := avatar.Resolve(ctx, tx, workspaceID, avatar.KindApp, *in.Avatar)
		if err != nil {
			return App{}, err
		}
		current.Avatar = avatarValue.String()
	}
	source := current.Source
	if in.Source != nil {
		source = strings.TrimSpace(*in.Source)
		if source != "git" && source != "image" {
			return App{}, errInvalid("source", "must_be_git_or_image")
		}
	}
	git, image := current.Git, current.Image
	if in.Git != nil {
		if err := validateGitSource(in.Git); err != nil {
			return App{}, err
		}
		git, image = in.Git, nil
		source = "git"
	}
	if in.Image != nil {
		if err := validateImageSource(in.Image); err != nil {
			return App{}, err
		}
		image, git = in.Image, nil
		source = "image"
	}
	if source == "git" && git == nil {
		return App{}, errInvalid("git", "required_for_source")
	}
	if source == "image" && image == nil {
		return App{}, errInvalid("image", "required_for_source")
	}
	trunkBranch := current.TrunkBranch
	if in.TrunkBranch != nil {
		trimmed := strings.TrimSpace(*in.TrunkBranch)
		if len(trimmed) > 255 {
			return App{}, errInvalid("trunk_branch", "too_long")
		}
		trunkBranch = trimmed
	}
	if source == "git" {
		if trunkBranch == "" && git != nil {
			trunkBranch = strings.TrimSpace(git.Branch)
		}
		if trunkBranch == "" {
			trunkBranch = "main"
		}
		if git != nil && in.TrunkBranch != nil && strings.TrimSpace(*in.TrunkBranch) != "" {
			git.Branch = trunkBranch
		}
	} else {
		trunkBranch = ""
	}
	connectionID, err := s.validateConnectionsTx(ctx, tx, workspaceID, source, git, image)
	if err != nil {
		return App{}, err
	}
	sourceConfig, err := json.Marshal(sourceConfigFor(source, git, image))
	if err != nil {
		return App{}, errInvalid("source", "invalid")
	}
	var projectIDs []string
	var addedProjects, removedProjects []string
	if in.ProjectIDs != nil {
		projectIDs, err = normalizeProjectIDs(*in.ProjectIDs)
		if err != nil {
			return App{}, err
		}
		addedProjects, removedProjects = diffStringSets(current.ProjectIDs, projectIDs)
		if err := requireManageableProjectsTx(ctx, tx, workspaceID, actorUserID, addedProjects, removedProjects); err != nil {
			return App{}, err
		}
	}
	if _, err := tx.Exec(ctx, `
		UPDATE apps
		SET name = $3, description = $4, owner_id = $5, source = $6, trunk_branch = $7, service_port = $8,
		    service_name = $9, workload_kind = $10,
		    source_connection_id = NULLIF($11,'')::uuid, source_config = $12, avatar = $13,
		    version = version + 1, updated_at = now()
		WHERE workspace_id = $1 AND id = $2`,
		workspaceID, appID, current.Name, current.Description, current.OwnerID, source, trunkBranch,
		current.ServicePort, current.ServiceName, current.WorkloadKind, connectionID, sourceConfig, current.Avatar); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			if pgErr.ConstraintName == "apps_workspace_service_name" {
				return App{}, errConflict("service_name_exists")
			}
			return App{}, errConflict("app_name_exists")
		}
		return App{}, errUnavailable("")
	}
	if in.ProjectIDs != nil && (len(addedProjects) > 0 || len(removedProjects) > 0) {
		for _, projectID := range removedProjects {
			if _, err := tx.Exec(ctx, `DELETE FROM project_apps WHERE workspace_id = $1 AND project_id = $2 AND app_id = $3`,
				workspaceID, projectID, appID); err != nil {
				return App{}, errUnavailable("")
			}
		}
		for _, projectID := range addedProjects {
			if _, err := tx.Exec(ctx, `
				INSERT INTO project_apps (workspace_id, project_id, app_id, linked_by)
				VALUES ($1,$2,$3,$4)
				ON CONFLICT (project_id, app_id) DO UPDATE SET linked_by = EXCLUDED.linked_by, linked_at = now()`,
				workspaceID, projectID, appID, actorUserID); err != nil {
				return App{}, errUnavailable("")
			}
		}
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorUserID,
		Action: "app.updated", TargetKind: "app", TargetID: appID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"source": source},
	}); err != nil {
		return App{}, errUnavailable("")
	}
	if err := tx.Commit(ctx); err != nil {
		return App{}, errUnavailable("")
	}
	return s.Get(ctx, workspaceID, appID)
}

func (s *Service) loadForUpdate(ctx context.Context, tx pgx.Tx, workspaceID, appID string) (App, error) {
	item, err := s.load(ctx, tx, workspaceID, appID)
	if err != nil {
		return App{}, err
	}
	var version int
	if err := tx.QueryRow(ctx, `
		SELECT version FROM apps WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL FOR UPDATE`,
		workspaceID, appID).Scan(&version); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return App{}, errNotFound("")
		}
		return App{}, errUnavailable("")
	}
	item.Version = version
	return item, nil
}

// CanAssociate implements topic.AppDirectory: the app exists and the user may link it.
func (s *Service) CanAssociate(ctx context.Context, workspaceID, appID, userID string) (bool, error) {
	if _, err := uuid.Parse(appID); err != nil {
		return false, nil
	}
	var ownerRole string
	var appIDs []string
	err := s.pool.QueryRow(ctx, `
		SELECT m.role, m.app_ids
		FROM apps a
		JOIN workspace_members m ON m.workspace_id = a.workspace_id AND m.user_id = $3 AND m.removed_at IS NULL
		WHERE a.workspace_id = $1 AND a.id = $2 AND a.deleted_at IS NULL`,
		workspaceID, appID, userID).Scan(&ownerRole, &appIDs)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, errUnavailable("")
	}
	if ownerRole == "admin" || ownerRole == "superadmin" {
		return true, nil
	}
	for _, id := range appIDs {
		if id == appID {
			return true, nil
		}
	}
	return false, nil
}

// AppExists implements infra.AppValidator: app_id references must point to a real app in this workspace.
func (s *Service) AppExists(ctx context.Context, workspaceID, appID string) (bool, error) {
	if _, err := uuid.Parse(appID); err != nil {
		return false, nil
	}
	var exists bool
	if err := s.pool.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM apps
		 WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL)`,
		workspaceID, appID).Scan(&exists); err != nil {
		return false, errUnavailable("")
	}
	return exists, nil
}
