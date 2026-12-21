package app

import (
	"context"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/podgents/podgents/server/internal/sqlkit"
)

const (
	maxAppName        = 80
	maxAppDescription = 2000
	maxBuildArgValue  = 4096
)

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
func cleanRelativePath(field, value, fallback string) (string, error) {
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

// validGitRepository accepts only HTTP(S), ssh://, or scp-like user@host:path clone URLs.
func validGitRepository(value string) bool {
	if strings.HasPrefix(value, "-") {
		return false
	}
	lower := strings.ToLower(value)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "ssh://") {
		parsed, err := url.Parse(value)
		return err == nil && parsed.Host != "" && parsed.Path != ""
	}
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
		host, rest := value[:slash], value[slash+1:]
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
	if lastSlash, lastColon := strings.LastIndex(value, "/"), strings.LastIndex(value, ":"); lastColon > lastSlash {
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
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		parsed, err := uuid.Parse(id)
		if err != nil {
			return nil, errInvalid("project_ids", "invalid_uuid")
		}
		canon := parsed.String()
		if !seen[canon] {
			seen[canon] = true
			out = append(out, canon)
		}
	}
	return out, nil
}

func diffStringSets(current, desired []string) (added, removed []string) {
	currentSet := stringSet(current)
	desiredSet := stringSet(desired)
	for _, id := range desired {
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

func resolveUpdatedSource(current App, in UpdateInput) (string, string, *GitSource, *ImageSource, error) {
	source := current.Source
	if in.Source != nil {
		source = strings.TrimSpace(*in.Source)
		if source != "git" && source != "image" {
			return "", "", nil, nil, errInvalid("source", "must_be_git_or_image")
		}
	}
	git, image := current.Git, current.Image
	if in.Git != nil {
		if err := validateGitSource(in.Git); err != nil {
			return "", "", nil, nil, err
		}
		git, image, source = in.Git, nil, "git"
	}
	if in.Image != nil {
		if err := validateImageSource(in.Image); err != nil {
			return "", "", nil, nil, err
		}
		image, git, source = in.Image, nil, "image"
	}
	if source == "git" && git == nil {
		return "", "", nil, nil, errInvalid("git", "required_for_source")
	}
	if source == "image" && image == nil {
		return "", "", nil, nil, errInvalid("image", "required_for_source")
	}
	trunkBranch := current.TrunkBranch
	if in.TrunkBranch != nil {
		trimmed := strings.TrimSpace(*in.TrunkBranch)
		if len(trimmed) > 255 {
			return "", "", nil, nil, errInvalid("trunk_branch", "too_long")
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
	return source, trunkBranch, git, image, nil
}

func validateConnectionTx(ctx context.Context, q sqlkit.Querier, workspaceID, field, connectionID, kind string) error {
	if connectionID == "" {
		return nil
	}
	return validateConnectionsBatchTx(ctx, q, workspaceID, field, []string{connectionID}, kind)
}

func validateConnectionsBatchTx(ctx context.Context, q sqlkit.Querier, workspaceID, field string, connectionIDs []string, kind string) error {
	ids := sqlkit.UniqueNonEmpty(connectionIDs)
	if len(ids) == 0 {
		return nil
	}
	canonIDs := make([]string, 0, len(ids))
	for _, id := range ids {
		parsed, err := uuid.Parse(id)
		if err != nil {
			return errInvalid(field, "invalid_uuid")
		}
		canonIDs = append(canonIDs, parsed.String())
	}
	canonIDs = sqlkit.UniqueNonEmpty(canonIDs)
	found, err := sqlkit.QueryMap(ctx, q, `
		SELECT id::text, kind FROM connections
		WHERE workspace_id = $1 AND id = ANY($2::uuid[]) AND deleted_at IS NULL`,
		func(s sqlkit.Scanner) (string, string, error) {
			var id, foundKind string
			err := s.Scan(&id, &foundKind)
			return id, foundKind, err
		}, workspaceID, canonIDs)
	if err != nil {
		return errUnavailable("")
	}
	for _, id := range canonIDs {
		foundKind, ok := found[id]
		if !ok {
			return errInvalid(field, "connection_not_found")
		}
		if foundKind != kind {
			return errInvalid(field, "connection_kind_mismatch")
		}
	}
	return nil
}

func (s *Service) validateConnectionsTx(ctx context.Context, tx pgx.Tx, workspaceID, source string,
	git *GitSource, image *ImageSource) (string, error) {
	if source == "git" && git != nil {
		if err := validateConnectionTx(ctx, tx, workspaceID, "git.connection_id", git.ConnectionID, "git"); err != nil {
			return "", err
		}
		if err := validateConnectionTx(ctx, tx, workspaceID, "git.registry_connection_id", git.RegistryConnectionID, "registry"); err != nil {
			return "", err
		}
		return git.ConnectionID, nil
	}
	if source == "image" && image != nil {
		if err := validateConnectionTx(ctx, tx, workspaceID, "image.connection_id", image.ConnectionID, "registry"); err != nil {
			return "", err
		}
		return image.ConnectionID, nil
	}
	return "", nil
}
