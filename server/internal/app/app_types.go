package app

import (
	"strings"
	"time"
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

func sourceConfigForInput(source string, cfg map[string]any) (*GitSource, *ImageSource) {
	if source == "git" {
		git := &GitSource{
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
