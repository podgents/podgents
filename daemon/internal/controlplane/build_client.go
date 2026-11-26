package controlplane

import (
	"context"
	"encoding/json"
	"time"
)

// This file implements the app build execution protocol: claim builds, report progress/logs, and submit results.
// All requests authenticate with machine credentials; the claim response carries temporary Git/registry
// credentials for this build. Callers may use them only for this build and must not log, forward, or persist them.

// AppBuildTask is a build or image resolution dispatched to an executor machine.
type AppBuildTask struct {
	BuildID        string             `json:"build_id"`
	WorkspaceID    string             `json:"workspace_id"`
	AppID          string             `json:"app_id"`
	Kind           string             `json:"kind"`
	Params         AppBuildTaskParams `json:"params"`
	CommitSHA      string             `json:"commit_sha,omitempty"`
	Attempt        int                `json:"attempt"`
	LeaseExpiresAt string             `json:"lease_expires_at"`
	GitAuth        *AppBuildAuth      `json:"git_auth,omitempty"`
	RegistryAuth   *AppBuildAuth      `json:"registry_auth,omitempty"`
}

// AppBuildIntegration holds multi-branch integration merge parameters and user conflict resolutions.
type AppBuildIntegration struct {
	TrunkBranch         string                       `json:"trunk_branch"`
	TrunkSHA            string                       `json:"trunk_sha,omitempty"`
	MergeBranches       []string                     `json:"merge_branches"`
	MergeHeads          map[string]string            `json:"merge_heads,omitempty"`
	ConflictResolutions map[string]map[string]string `json:"conflict_resolutions,omitempty"`
}

// AppBuildConflictFile describes one file with unresolved merge conflicts.
type AppBuildConflictFile struct {
	Path            string `json:"path"`
	Base            string `json:"base,omitempty"`
	Ours            string `json:"ours,omitempty"`
	Theirs          string `json:"theirs,omitempty"`
	ConflictContent string `json:"conflict_content"`
	Binary          bool   `json:"binary,omitempty"`
}

// AppBuildMergeConflict describes a paused integration merge conflict returned to the control plane.
type AppBuildMergeConflict struct {
	Branch            string                 `json:"branch"`
	BranchSHA         string                 `json:"branch_sha,omitempty"`
	TrunkBranch       string                 `json:"trunk_branch"`
	TrunkSHA          string                 `json:"trunk_sha,omitempty"`
	MergedBranches    []string               `json:"merged_branches,omitempty"`
	RemainingBranches []string               `json:"remaining_branches,omitempty"`
	MergeHeads        map[string]string      `json:"merge_heads,omitempty"`
	Files             []AppBuildConflictFile `json:"files"`
}

// AppBuildTaskParams mirrors the service's BuildParams.
type AppBuildTaskParams struct {
	Kind        string               `json:"kind"`
	Git         *AppBuildGit         `json:"git,omitempty"`
	Image       *AppBuildImageRef    `json:"image,omitempty"`
	Integration *AppBuildIntegration `json:"integration,omitempty"`
}

// AppBuildGit is a snapshot of source build parameters.
type AppBuildGit struct {
	ConnectionID         string            `json:"connection_id,omitempty"`
	Repository           string            `json:"repository"`
	Branch               string            `json:"branch,omitempty"`
	Commit               string            `json:"commit,omitempty"`
	DockerfilePath       string            `json:"dockerfile_path"`
	ContextDir           string            `json:"context_dir"`
	BuildCommand         string            `json:"build_command,omitempty"`
	BuildArgs            map[string]string `json:"build_args,omitempty"`
	RegistryConnectionID string            `json:"registry_connection_id,omitempty"`
	ImageRepository      string            `json:"image_repository"`
	ImageTag             string            `json:"image_tag,omitempty"`
}

// AppBuildImageRef holds parameters for resolving an existing image.
type AppBuildImageRef struct {
	ConnectionID string `json:"connection_id,omitempty"`
	Reference    string `json:"reference"`
	Platform     string `json:"platform,omitempty"`
}

// AppBuildAuth holds temporary credentials for one build.
type AppBuildAuth struct {
	Host     string `json:"host,omitempty"`
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"`
}

// AppBuildProgress reports a stage or log line; an empty message only renews the lease without writing a log.
type AppBuildProgress struct {
	Stage      string         `json:"stage"`
	Level      string         `json:"level,omitempty"`
	Message    string         `json:"message,omitempty"`
	Attributes map[string]any `json:"attributes,omitempty"`
}

// AppBuildResult is the final build result.
type AppBuildResult struct {
	State         string                 `json:"state"`
	Stage         string                 `json:"stage,omitempty"`
	Message       string                 `json:"message,omitempty"`
	CommitSHA     string                 `json:"commit_sha,omitempty"`
	CommitMessage string                 `json:"commit_message,omitempty"`
	CommitAuthor  string                 `json:"commit_author,omitempty"`
	CommitAt      *time.Time             `json:"commit_at,omitempty"`
	MergeHeads    map[string]string      `json:"merge_heads,omitempty"`
	Conflict      *AppBuildMergeConflict `json:"conflict,omitempty"`
	ImageDigest   string                 `json:"image_digest,omitempty"`
	Architecture  string                 `json:"architecture,omitempty"`
	OS            string                 `json:"os,omitempty"`
	Error         *struct {
		Stage   string `json:"stage,omitempty"`
		Code    string `json:"code,omitempty"`
		Message string `json:"message,omitempty"`
	} `json:"error,omitempty"`
}

// ClaimAppBuild claims a queued build and returns nil when none is available.
func (c *Client) ClaimAppBuild(ctx context.Context) (*AppBuildTask, error) {
	var response struct {
		Build *AppBuildTask `json:"build"`
	}
	if err := c.postRun(ctx, "/api/v1/machines/app-builds/claim", map[string]any{}, &response); err != nil {
		return nil, err
	}
	return response.Build, nil
}

// ReportAppBuildProgress reports a stage and log line and renews the lease.
func (c *Client) ReportAppBuildProgress(ctx context.Context, buildID string, in AppBuildProgress) error {
	return c.postRun(ctx, "/api/v1/machines/app-builds/"+buildID+"/progress", in, nil)
}

// ReportAppBuildResult submits the final build state; repeating the same state is idempotent.
func (c *Client) ReportAppBuildResult(ctx context.Context, buildID string, in AppBuildResult) (json.RawMessage, error) {
	var response json.RawMessage
	if err := c.postRun(ctx, "/api/v1/machines/app-builds/"+buildID+"/result", in, &response); err != nil {
		return nil, err
	}
	return response, nil
}
