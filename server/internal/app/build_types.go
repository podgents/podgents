package app

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/podgents/podgents/server/internal/sqlkit"
)

// IntegrationSpec captures the trunk baseline, branches to merge, pinned heads,
// and user-supplied file resolutions for an integration build.
type IntegrationSpec struct {
	TrunkBranch         string                       `json:"trunk_branch"`
	TrunkSHA            string                       `json:"trunk_sha,omitempty"`
	MergeBranches       []string                     `json:"merge_branches"`
	MergeHeads          map[string]string            `json:"merge_heads,omitempty"`
	ConflictResolutions map[string]map[string]string `json:"conflict_resolutions,omitempty"`
}

// ConflictFile describes a single file with unresolved merge conflicts.
type ConflictFile struct {
	Path            string `json:"path"`
	Base            string `json:"base,omitempty"`
	Ours            string `json:"ours,omitempty"`
	Theirs          string `json:"theirs,omitempty"`
	ConflictContent string `json:"conflict_content"`
	Binary          bool   `json:"binary,omitempty"`
}

// MergeConflict describes the conflicting branch and files captured when an integration merge pauses.
type MergeConflict struct {
	Branch            string            `json:"branch"`
	BranchSHA         string            `json:"branch_sha,omitempty"`
	TrunkBranch       string            `json:"trunk_branch"`
	TrunkSHA          string            `json:"trunk_sha,omitempty"`
	MergedBranches    []string          `json:"merged_branches,omitempty"`
	RemainingBranches []string          `json:"remaining_branches,omitempty"`
	MergeHeads        map[string]string `json:"merge_heads,omitempty"`
	Files             []ConflictFile    `json:"files"`
}

// BuildParams is the parameter snapshot frozen when a build is created; retries reuse the same snapshot.
type BuildParams struct {
	Kind        string           `json:"kind"`
	Git         *GitSource       `json:"git,omitempty"`
	Image       *ImageSource     `json:"image,omitempty"`
	Integration *IntegrationSpec `json:"integration,omitempty"`
}

// BuildFailure identifies the failing stage and a stable reason without exposing secrets.
type BuildFailure struct {
	Stage   string `json:"stage,omitempty"`
	Code    string `json:"code,omitempty"`
	Message string `json:"message,omitempty"`
}

// BuildLog is one build log entry. Only stage messages safe to display are kept; credentials are never written.
type BuildLog struct {
	Seq     int64     `json:"seq"`
	At      time.Time `json:"at"`
	Level   string    `json:"level"`
	Stage   string    `json:"stage,omitempty"`
	Message string    `json:"message"`
}

// Build is a source build or a resolution of an existing image.
type Build struct {
	ID             string         `json:"id"`
	AppID          string         `json:"app_id"`
	Kind           string         `json:"kind"`
	State          string         `json:"state"`
	Stage          string         `json:"stage"`
	Params         BuildParams    `json:"params"`
	CommitSHA      string         `json:"commit_sha,omitempty"`
	CommitMessage  string         `json:"commit_message,omitempty"`
	CommitAuthor   string         `json:"commit_author,omitempty"`
	CommitAt       *time.Time     `json:"commit_at,omitempty"`
	CommitPinnedAt *time.Time     `json:"commit_pinned_at,omitempty"`
	MachineID      string         `json:"machine_id,omitempty"`
	ImageDigest    string         `json:"image_digest,omitempty"`
	ImageRef       string         `json:"image_ref,omitempty"`
	Architecture   string         `json:"architecture,omitempty"`
	OS             string         `json:"os,omitempty"`
	AppVersionID   string         `json:"app_version_id,omitempty"`
	Error          *BuildFailure  `json:"error,omitempty"`
	Conflict       *MergeConflict `json:"conflict,omitempty"`
	Attempt        int            `json:"attempt"`
	RetryOfBuildID string         `json:"retry_of_build_id,omitempty"`
	LeaseExpiresAt *time.Time     `json:"lease_expires_at,omitempty"`
	// WaitingReason explains what a queued build is waiting for (e.g. machine_offline); it is not a failure.
	WaitingReason string `json:"waiting_reason,omitempty"`
	// OriginRunID is the explicitly declared origin run. Empty means unassociated.
	OriginRunID string     `json:"origin_run_id,omitempty"`
	CreatedBy   string     `json:"created_by"`
	CreatedAt   time.Time  `json:"created_at"`
	StartedAt   *time.Time `json:"started_at,omitempty"`
	FinishedAt  *time.Time `json:"finished_at,omitempty"`
	UpdatedAt   time.Time  `json:"updated_at"`
	Version     int        `json:"version"`
	Logs        []BuildLog `json:"logs,omitempty"`
}

// BuildInput is a build request; unspecified fields fall back to the app's source configuration.
type BuildInput struct {
	Branch      *string           `json:"branch"`
	Commit      *string           `json:"commit"`
	BuildArgs   map[string]string `json:"build_args"`
	ImageRef    *string           `json:"image_ref"`
	Platform    *string           `json:"platform"`
	OriginRunID *string           `json:"origin_run_id"`
}

// BuildLogPage is the result of one build log read.
type BuildLogPage struct {
	Logs          []BuildLog
	Truncated     bool
	NextBeforeSeq *int64
}

// ClaimedBuild is a build task handed to an executor machine. Credentials appear only in this response.
type ClaimedBuild struct {
	BuildID        string         `json:"build_id"`
	WorkspaceID    string         `json:"workspace_id"`
	AppID          string         `json:"app_id"`
	Kind           string         `json:"kind"`
	Params         map[string]any `json:"params"`
	CommitSHA      string         `json:"commit_sha,omitempty"`
	Attempt        int            `json:"attempt"`
	LeaseExpiresAt time.Time      `json:"lease_expires_at"`
	GitAuth        *BuildAuth     `json:"git_auth,omitempty"`
	RegistryAuth   *BuildAuth     `json:"registry_auth,omitempty"`
}

// BuildAuth holds temporary credentials for one build.
type BuildAuth struct {
	Host     string `json:"host,omitempty"`
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"`
}

// RegistryPullAuth holds resolved registry credentials in memory for generating cluster imagePullSecrets.
type RegistryPullAuth struct {
	ConnectionID string
	Host         string
	Username     string
	Password     string
}

// BuildProgress is the stage and log reported by the executor.
type BuildProgress struct {
	Stage      string         `json:"stage"`
	Level      string         `json:"level"`
	Message    string         `json:"message"`
	Attributes map[string]any `json:"attributes"`
}

// BuildResult is the final build result. Success requires a Commit (source builds) and an image digest.
type BuildResult struct {
	State         string            `json:"state"`
	Stage         string            `json:"stage"`
	Message       string            `json:"message"`
	Error         *BuildFailure     `json:"error"`
	Conflict      *MergeConflict    `json:"conflict,omitempty"`
	CommitSHA     string            `json:"commit_sha"`
	CommitMessage string            `json:"commit_message,omitempty"`
	CommitAuthor  string            `json:"commit_author,omitempty"`
	CommitAt      *time.Time        `json:"commit_at,omitempty"`
	MergeHeads    map[string]string `json:"merge_heads,omitempty"`
	ImageDigest   string            `json:"image_digest"`
	Architecture  string            `json:"architecture"`
	OS            string            `json:"os"`
}

// Build scheduling strategies: how a newly queued build picks one of the configured machines.
const (
	// BuildStrategyAuto leaves the build unbound so the first idle configured machine claims it.
	BuildStrategyAuto = "auto"
	// BuildStrategyRoundRobin binds builds to the configured machines in rotation.
	BuildStrategyRoundRobin = "round_robin"
	// BuildStrategyPreferred binds builds to the first online machine in the configured order.
	BuildStrategyPreferred = "preferred"
)

// BuildTargetMachine is one machine that runs builds, listed in scheduling order.
type BuildTargetMachine struct {
	MachineID   string `json:"machine_id"`
	MachineName string `json:"machine_name,omitempty"`
	OS          string `json:"os,omitempty"`
	Arch        string `json:"arch,omitempty"`
	DaemonState string `json:"daemon_state,omitempty"`
	Revoked     bool   `json:"revoked,omitempty"`

	assignedAt *time.Time
}

// BuildTarget is the workspace build target: the machines that run builds and how builds spread across them.
type BuildTarget struct {
	Strategy  string               `json:"strategy"`
	Machines  []BuildTargetMachine `json:"machines"`
	UpdatedAt *time.Time           `json:"updated_at,omitempty"`
}

// SetBuildTargetInput replaces the build target; an empty machine list clears it.
type SetBuildTargetInput struct {
	Strategy   string
	MachineIDs []string
}

const buildSelectCols = `
	id, app_id, kind, state, stage, params, commit_sha, coalesce(commit_message, ''),
	coalesce(commit_author, ''), commit_at, commit_pinned_at,
	machine_id::text, image_digest, image_ref, architecture, os, app_version_id::text,
	error, conflict, attempt, retry_of_build_id::text, lease_expires_at, origin_run_id::text,
	created_by, created_at, started_at, finished_at, updated_at, version`

func scanBuild(row sqlkit.Scanner) (Build, error) {
	var item Build
	var params, errJSON, conflictJSON []byte
	var commitSHA, machineID, imageDigest, imageRef, appVersionID, retryOf, originRun *string
	if err := row.Scan(&item.ID, &item.AppID, &item.Kind, &item.State, &item.Stage,
		&params, &commitSHA, &item.CommitMessage, &item.CommitAuthor, &item.CommitAt,
		&item.CommitPinnedAt, &machineID, &imageDigest, &imageRef,
		&item.Architecture, &item.OS, &appVersionID, &errJSON, &conflictJSON, &item.Attempt, &retryOf,
		&item.LeaseExpiresAt, &originRun, &item.CreatedBy, &item.CreatedAt, &item.StartedAt,
		&item.FinishedAt, &item.UpdatedAt, &item.Version); err != nil {
		if sqlkit.IsNotFound(err) {
			return Build{}, err
		}
		return Build{}, errUnavailable("")
	}
	if len(params) > 0 {
		if err := json.Unmarshal(params, &item.Params); err != nil {
			return Build{}, errUnavailable("invalid_stored_params")
		}
	}
	if commitSHA != nil {
		item.CommitSHA = *commitSHA
	}
	if machineID != nil {
		item.MachineID = *machineID
	}
	if imageDigest != nil {
		item.ImageDigest = *imageDigest
	}
	if imageRef != nil {
		item.ImageRef = *imageRef
	}
	if appVersionID != nil {
		item.AppVersionID = *appVersionID
	}
	if retryOf != nil {
		item.RetryOfBuildID = *retryOf
	}
	if originRun != nil {
		item.OriginRunID = *originRun
	}
	if len(errJSON) > 0 {
		var failure BuildFailure
		if json.Unmarshal(errJSON, &failure) == nil {
			item.Error = &failure
		}
	}
	if len(conflictJSON) > 0 {
		var conflict MergeConflict
		if json.Unmarshal(conflictJSON, &conflict) == nil {
			item.Conflict = &conflict
		}
	}
	item.CreatedAt = item.CreatedAt.UTC()
	item.UpdatedAt = item.UpdatedAt.UTC()
	item.CommitAt = utcPtr(item.CommitAt)
	item.CommitPinnedAt = utcPtr(item.CommitPinnedAt)
	item.LeaseExpiresAt = utcPtr(item.LeaseExpiresAt)
	item.StartedAt = utcPtr(item.StartedAt)
	item.FinishedAt = utcPtr(item.FinishedAt)
	return item, nil
}

func validBuildStage(stage string) bool {
	switch stage {
	case "queued", "preparing", "resolving", "merging", "conflict", "building", "pushing", "inspecting", "succeeded", "failed":
		return true
	}
	return false
}

func validArchitecture(value string) bool {
	if len(value) > 32 {
		return false
	}
	for _, r := range value {
		if !(r >= 'a' && r <= 'z') && !(r >= '0' && r <= '9') && r != '_' && r != '-' {
			return false
		}
	}
	return value != ""
}

// commitMatchesPinned allows an initially pinned short SHA to expand to its full commit SHA.
func commitMatchesPinned(pinned, candidate string) bool {
	if pinned == "" || pinned == candidate {
		return true
	}
	return len(pinned) < len(candidate) && strings.HasPrefix(candidate, pinned)
}

func defaultTokenUsername(host string) string {
	if strings.Contains(strings.ToLower(host), "github") {
		return "x-access-token"
	}
	return "oauth2"
}

// assignedLongerAgo reports whether left was assigned before right; never assigned counts as oldest.
func assignedLongerAgo(left, right *time.Time) bool {
	if left == nil {
		return right != nil
	}
	if right == nil {
		return false
	}
	return left.Before(*right)
}

func normalizeBuildStrategy(strategy string) (string, error) {
	switch strings.TrimSpace(strategy) {
	case "", BuildStrategyAuto:
		return BuildStrategyAuto, nil
	case BuildStrategyRoundRobin:
		return BuildStrategyRoundRobin, nil
	case BuildStrategyPreferred:
		return BuildStrategyPreferred, nil
	default:
		return "", errInvalid("strategy", "invalid")
	}
}
