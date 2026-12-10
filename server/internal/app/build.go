package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/logstore"
	"github.com/podgents/podgents/server/internal/machine"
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
	// OriginRunID is the explicitly declared origin run (ART-03). Empty means unassociated; association is not causality.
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
	Branch    *string           `json:"branch"`
	Commit    *string           `json:"commit"`
	BuildArgs map[string]string `json:"build_args"`
	ImageRef  *string           `json:"image_ref"`
	Platform  *string           `json:"platform"`
	// OriginRunID explicitly declares the origin run for this build (ART-03).
	// PODGENTS_RUN_ID is not injected by default and this is not causality; the server validates same workspace and run visibility.
	OriginRunID *string `json:"origin_run_id"`
}

// resolveOriginRun validates an explicitly associated origin run: it must exist in the same workspace.
// Run visibility (private topics) is checked on demand by the HTTP layer via the runs module's read path:
// the app module does not duplicate topic visibility rules, avoiding drift between two implementations.
// Nonexistent and cross-workspace both map to not_found.
func (s *Service) resolveOriginRun(ctx context.Context, workspaceID, runID string) (string, error) {
	runID = strings.TrimSpace(runID)
	if runID == "" {
		return "", nil
	}
	if _, err := uuid.Parse(runID); err != nil {
		return "", errInvalid("origin_run_id", "invalid")
	}
	var exists bool
	if err := s.pool.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM runs WHERE workspace_id = $1 AND id = $2)`,
		workspaceID, runID).Scan(&exists); err != nil {
		return "", errUnavailable("")
	}
	if !exists {
		return "", errNotFound("")
	}
	return runID, nil
}

// CreateBuild queues a build or image resolution. Parameters are frozen at this point; if the branch has a Commit it is pinned immediately.
func (s *Service) CreateBuild(ctx context.Context, workspaceID, appID, actorUserID string,
	in BuildInput, meta RequestMeta) (Build, error) {
	app, err := s.Get(ctx, workspaceID, appID)
	if err != nil {
		return Build{}, err
	}
	var originRunID string
	if in.OriginRunID != nil {
		if originRunID, err = s.resolveOriginRun(ctx, workspaceID, *in.OriginRunID); err != nil {
			return Build{}, err
		}
	}
	params, commitSHA, err := s.buildParams(app, in)
	if err != nil {
		return Build{}, err
	}
	machineID, waiting, err := s.resolveBuildMachine(ctx, workspaceID)
	if err != nil {
		return Build{}, err
	}
	buildID := s.newID()
	if params.Kind == "build" && params.Git != nil {
		if params.Git.ImageTag == "" {
			if commitSHA != "" {
				params.Git.ImageTag = "sha-" + shortSHA(commitSHA)
			} else {
				params.Git.ImageTag = "build-" + strings.ReplaceAll(buildID, "-", "")[:8]
			}
		}
	}
	raw, err := json.Marshal(params)
	if err != nil {
		return Build{}, errInvalid("build", "invalid")
	}
	now := s.now()
	var pinnedAt any
	if commitSHA != "" {
		pinnedAt = now
	}
	if _, err := s.pool.Exec(ctx, `
		INSERT INTO app_builds (id, workspace_id, app_id, kind, state, stage, params,
		                        commit_sha, commit_pinned_at, machine_id, origin_run_id,
		                        created_by, created_at, updated_at)
		VALUES ($1,$2,$3,$4,'queued','queued',$5,NULLIF($6,''),$7,NULLIF($8,'')::uuid,NULLIF($9,'')::uuid,$10,$11,$11)`,
		buildID, workspaceID, appID, params.Kind, raw, commitSHA, pinnedAt, machineID,
		originRunID, actorUserID, now); err != nil {
		return Build{}, errUnavailable("")
	}
	if err := audit.Write(ctx, s.pool, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorUserID,
		Action: "app.build.queued", TargetKind: "app_build", TargetID: buildID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"app_id": appID, "kind": params.Kind, "commit_pinned": commitSHA != ""},
	}); err != nil {
		return Build{}, errUnavailable("")
	}
	s.emit(ctx, v1.EventEnvelope{
		WorkspaceID: workspaceID,
		Type:        v1.EventAppBuildStageChanged,
		Subject:     v1.Subject{AppID: appID, BuildID: buildID},
		Causality:   v1.Causality{TraceID: traceOr(meta.TraceID, meta.RequestID), CorrelationID: buildID},
		Payload:     mustPayload(v1.AppBuildStageChangedPayload{Stage: "queued", Kind: params.Kind}),
	})
	build, err := s.GetBuild(ctx, workspaceID, appID, buildID, 0)
	if err != nil {
		return Build{}, err
	}
	build.WaitingReason = waiting
	return build, nil
}

func shortSHA(commit string) string {
	if len(commit) > 12 {
		return commit[:12]
	}
	return commit
}

func traceOr(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return uuid.NewString()
}

func (s *Service) buildParams(app App, in BuildInput) (BuildParams, string, error) {
	if app.Source == "image" {
		if app.Image == nil {
			return BuildParams{}, "", errUnavailable("app_source_missing")
		}
		image := *app.Image
		if image.ConnectionID == "" {
			image.ConnectionID = app.SourceConnectionID
		}
		if in.ImageRef != nil {
			image.Reference = strings.TrimSpace(*in.ImageRef)
		}
		if in.Platform != nil {
			image.Platform = strings.TrimSpace(*in.Platform)
		}
		if err := validateImageSource(&image); err != nil {
			return BuildParams{}, "", err
		}
		return BuildParams{Kind: "image", Image: &image}, "", nil
	}
	if app.Git == nil {
		return BuildParams{}, "", errUnavailable("app_source_missing")
	}
	git := *app.Git
	if git.ConnectionID == "" {
		git.ConnectionID = app.SourceConnectionID
	}
	if in.Branch != nil {
		git.Branch = strings.TrimSpace(*in.Branch)
	}
	if in.Commit != nil {
		git.Commit = strings.ToLower(strings.TrimSpace(*in.Commit))
	}
	if in.BuildArgs != nil {
		git.BuildArgs = map[string]string{}
		for key, value := range in.BuildArgs {
			git.BuildArgs[key] = value
		}
	}
	if err := validateGitSource(&git); err != nil {
		return BuildParams{}, "", err
	}
	// When a Commit is specified it is pinned before queueing; with only a branch, the executor resolves and pins it when the build starts.
	if git.Commit != "" {
		return BuildParams{Kind: "build", Git: &git}, git.Commit, nil
	}
	return BuildParams{Kind: "build", Git: &git}, "", nil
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

	// assignedAt is when a build last bound here; round-robin reads it and it stays out of the API.
	assignedAt *time.Time
}

// BuildTarget is the workspace build target: the machines that run builds and how builds spread across them.
type BuildTarget struct {
	Strategy string               `json:"strategy"`
	Machines []BuildTargetMachine `json:"machines"`
	// UpdatedAt is the last save; an unconfigured target has none.
	UpdatedAt *time.Time `json:"updated_at,omitempty"`
}

// SetBuildTargetInput replaces the build target; an empty machine list clears it.
type SetBuildTargetInput struct {
	Strategy   string
	MachineIDs []string
}

// machineStates reads the live state of every machine in the workspace, keyed by id; nil means the directory is unavailable.
func (s *Service) machineStates(ctx context.Context, workspaceID string) (map[string]machine.Machine, error) {
	if s.machines == nil {
		return nil, nil
	}
	items, err := s.machines.List(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	out := make(map[string]machine.Machine, len(items))
	for _, item := range items {
		out[item.ID] = item
	}
	return out, nil
}

// applyMachineStates replaces the stored state with the one derived from the last heartbeat, so a machine
// that just dropped is not picked while its stored state waits for the next sweep.
func applyMachineStates(machines []BuildTargetMachine, states map[string]machine.Machine) {
	for i := range machines {
		item, ok := states[machines[i].MachineID]
		if !ok {
			continue
		}
		machines[i].DaemonState = item.DaemonState
		if len(item.Registrations) > 0 {
			machines[i].Revoked = item.Registrations[0].State == "revoked"
		}
	}
}

// buildTargetRows lists the configured machines in scheduling order, including revoked ones so callers
// can tell a stale target apart from an empty one. States are filled in by applyMachineStates.
func (s *Service) buildTargetRows(ctx context.Context, q rowQuerier, workspaceID string) ([]BuildTargetMachine, error) {
	rows, err := q.Query(ctx, `
		SELECT m.id::text, m.name, m.os, m.arch, m.revoked_at IS NOT NULL, w.assigned_at
		FROM workspace_build_machines w
		JOIN machines m ON m.id = w.machine_id
		WHERE w.workspace_id = $1 AND m.kind IN ('user', 'desktop')
		ORDER BY w.position`, workspaceID)
	if err != nil {
		return nil, errUnavailable("")
	}
	defer rows.Close()
	out := make([]BuildTargetMachine, 0)
	for rows.Next() {
		var item BuildTargetMachine
		if err := rows.Scan(&item.MachineID, &item.MachineName, &item.OS, &item.Arch,
			&item.Revoked, &item.assignedAt); err != nil {
			return nil, errUnavailable("")
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, errUnavailable("")
	}
	return out, nil
}

// buildTargetMachines lists the configured machines with their live state.
func (s *Service) buildTargetMachines(ctx context.Context, q rowQuerier, workspaceID string) ([]BuildTargetMachine, error) {
	out, err := s.buildTargetRows(ctx, q, workspaceID)
	if err != nil {
		return nil, err
	}
	states, err := s.machineStates(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	applyMachineStates(out, states)
	return out, nil
}

// resolveBuildMachine picks the machine for a newly queued build. An empty machine keeps the
// build unbound so any configured machine may claim it; the waiting reason reports an all-offline
// target, which keeps the build queued instead of failing it.
func (s *Service) resolveBuildMachine(ctx context.Context, workspaceID string) (string, string, error) {
	// Machine states are read before the transaction: the pool must not be asked for a second connection
	// while the target row lock is held.
	states, err := s.machineStates(ctx, workspaceID)
	if err != nil {
		return "", "", err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", "", errUnavailable("")
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var strategy string
	err = tx.QueryRow(ctx, `SELECT strategy FROM workspace_build_targets WHERE workspace_id = $1 FOR UPDATE`,
		workspaceID).Scan(&strategy)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", errInvalid("build_target", "build_target_not_configured")
	}
	if err != nil {
		return "", "", errUnavailable("")
	}

	machines, err := s.buildTargetRows(ctx, tx, workspaceID)
	if err != nil {
		return "", "", err
	}
	applyMachineStates(machines, states)
	if len(machines) == 0 {
		return "", "", errInvalid("build_target", "build_target_not_configured")
	}
	active, online, preferredID := 0, 0, ""
	for _, item := range machines {
		if item.Revoked {
			continue
		}
		active++
		if item.DaemonState != "online" {
			continue
		}
		online++
		if preferredID == "" {
			preferredID = item.MachineID
		}
	}
	if active == 0 {
		return "", "", errInvalid("build_target", "machine_revoked")
	}
	if online == 0 {
		return "", "machine_offline", nil
	}

	switch strategy {
	case BuildStrategyPreferred:
		return preferredID, "", nil
	case BuildStrategyRoundRobin:
		// Rotation skips revoked and offline machines and picks the one used longest ago; a machine
		// never used for a build goes before every assigned one.
		rotatingID := ""
		var rotatingAt *time.Time
		for i := range machines {
			item := &machines[i]
			if item.Revoked || item.DaemonState != "online" {
				continue
			}
			if rotatingID == "" || assignedLongerAgo(item.assignedAt, rotatingAt) {
				rotatingID, rotatingAt = item.MachineID, item.assignedAt
			}
		}
		if rotatingID == "" {
			return "", "machine_offline", nil
		}
		if _, err := tx.Exec(ctx, `
			UPDATE workspace_build_machines SET assigned_at = $3
			WHERE workspace_id = $1 AND machine_id = $2`, workspaceID, rotatingID, s.now()); err != nil {
			return "", "", errUnavailable("")
		}
		if err := tx.Commit(ctx); err != nil {
			return "", "", errUnavailable("")
		}
		return rotatingID, "", nil
	default:
		// auto: the build stays unbound and the first free machine takes it.
		return "", "", nil
	}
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

// normalizeBuildStrategy keeps an empty strategy on the default and rejects unknown ones.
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

// SetBuildTarget replaces the workspace build target; an empty machine list clears it.
func (s *Service) SetBuildTarget(ctx context.Context, workspaceID, actorID string, in SetBuildTargetInput, meta RequestMeta) (BuildTarget, error) {
	strategy, err := normalizeBuildStrategy(in.Strategy)
	if err != nil {
		return BuildTarget{}, err
	}
	ids := make([]string, 0, len(in.MachineIDs))
	seen := make(map[string]bool, len(in.MachineIDs))
	for _, raw := range in.MachineIDs {
		id := strings.TrimSpace(raw)
		if id == "" || seen[id] {
			continue
		}
		if _, err := uuid.Parse(id); err != nil {
			return BuildTarget{}, errInvalid("machine_id", "invalid_uuid")
		}
		seen[id] = true
		ids = append(ids, id)
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return BuildTarget{}, errUnavailable("")
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if len(ids) > 0 {
		rows, err := tx.Query(ctx, `
			SELECT id::text, revoked_at IS NOT NULL FROM machines
			WHERE workspace_id = $1 AND kind IN ('user', 'desktop') AND id = ANY($2::uuid[])`, workspaceID, ids)
		if err != nil {
			return BuildTarget{}, errUnavailable("")
		}
		found := make(map[string]bool, len(ids))
		for rows.Next() {
			var id string
			var revoked bool
			if err := rows.Scan(&id, &revoked); err != nil {
				rows.Close()
				return BuildTarget{}, errUnavailable("")
			}
			if revoked {
				rows.Close()
				return BuildTarget{}, errInvalid("machine_id", "machine_revoked")
			}
			found[id] = true
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return BuildTarget{}, errUnavailable("")
		}
		for _, id := range ids {
			if !found[id] {
				return BuildTarget{}, errInvalid("machine_id", "machine_not_found")
			}
		}
	}

	if len(ids) == 0 {
		// Clearing drops the machine rows too, otherwise unbound queued builds could still be claimed by them;
		// bound builds are released for the same reason, so nothing runs until a new target is saved.
		if _, err := tx.Exec(ctx, `DELETE FROM workspace_build_machines WHERE workspace_id = $1`, workspaceID); err != nil {
			return BuildTarget{}, errUnavailable("")
		}
		if _, err := tx.Exec(ctx, `DELETE FROM workspace_build_targets WHERE workspace_id = $1`, workspaceID); err != nil {
			return BuildTarget{}, errUnavailable("")
		}
		if _, err := tx.Exec(ctx, `
			UPDATE app_builds SET machine_id = NULL, updated_at = now(), version = version + 1
			WHERE workspace_id = $1 AND state = 'queued' AND machine_id IS NOT NULL`, workspaceID); err != nil {
			return BuildTarget{}, errUnavailable("")
		}
		if err := tx.Commit(ctx); err != nil {
			return BuildTarget{}, errUnavailable("")
		}
		return s.GetBuildTarget(ctx, workspaceID)
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO workspace_build_targets (workspace_id, strategy, updated_by, updated_at)
		VALUES ($1,$2,$3,now())
		ON CONFLICT (workspace_id) DO UPDATE
		SET strategy = EXCLUDED.strategy, updated_by = EXCLUDED.updated_by, updated_at = now()`,
		workspaceID, strategy, actorID); err != nil {
		return BuildTarget{}, errUnavailable("")
	}
	if _, err := tx.Exec(ctx, `
		DELETE FROM workspace_build_machines WHERE workspace_id = $1 AND NOT (machine_id = ANY($2::uuid[]))`,
		workspaceID, ids); err != nil {
		return BuildTarget{}, errUnavailable("")
	}
	// Positions shift past the new range before they are rewritten so a reorder never collides.
	if _, err := tx.Exec(ctx, `UPDATE workspace_build_machines SET position = position + 1000 WHERE workspace_id = $1`,
		workspaceID); err != nil {
		return BuildTarget{}, errUnavailable("")
	}
	for index, id := range ids {
		if _, err := tx.Exec(ctx, `
			INSERT INTO workspace_build_machines (workspace_id, machine_id, position)
			VALUES ($1,$2,$3)
			ON CONFLICT (workspace_id, machine_id) DO UPDATE SET position = EXCLUDED.position`,
			workspaceID, id, index); err != nil {
			return BuildTarget{}, errUnavailable("")
		}
	}
	// Queued builds bound to a machine that left the target are released so a remaining machine can claim them.
	if _, err := tx.Exec(ctx, `
		UPDATE app_builds SET machine_id = NULL, updated_at = now(), version = version + 1
		WHERE workspace_id = $1 AND state = 'queued' AND machine_id IS NOT NULL
		  AND NOT (machine_id = ANY($2::uuid[]))`, workspaceID, ids); err != nil {
		return BuildTarget{}, errUnavailable("")
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
		Action: "app.build_target.updated", TargetKind: "workspace", TargetID: workspaceID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"strategy": strategy, "machine_ids": ids},
	}); err != nil {
		return BuildTarget{}, errUnavailable("")
	}
	if err := tx.Commit(ctx); err != nil {
		return BuildTarget{}, errUnavailable("")
	}
	return s.GetBuildTarget(ctx, workspaceID)
}

// GetBuildTarget returns the build target; when unconfigured it returns the default strategy and no machines.
func (s *Service) GetBuildTarget(ctx context.Context, workspaceID string) (BuildTarget, error) {
	out := BuildTarget{Strategy: BuildStrategyAuto, Machines: []BuildTargetMachine{}}
	var updatedAt *time.Time
	err := s.pool.QueryRow(ctx, `SELECT strategy, updated_at FROM workspace_build_targets WHERE workspace_id = $1`,
		workspaceID).Scan(&out.Strategy, &updatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return BuildTarget{}, errUnavailable("")
	}
	out.UpdatedAt = updatedAt
	machines, err := s.buildTargetMachines(ctx, s.pool, workspaceID)
	if err != nil {
		return BuildTarget{}, err
	}
	out.Machines = machines
	return out, nil
}

// RetryBuild queues again with the same parameter snapshot; the original build record is not modified.
func (s *Service) RetryBuild(ctx context.Context, workspaceID, appID, buildID, actorUserID string, meta RequestMeta) (Build, error) {
	previous, err := s.GetBuild(ctx, workspaceID, appID, buildID, 0)
	if err != nil {
		return Build{}, err
	}
	switch previous.State {
	case "failed", "unknown", "cancelled", "queued":
	default:
		return Build{}, errConflict("build_not_retryable")
	}
	// Resolve the target machine before cancelling a queued build so a missing/offline target
	// does not destroy the original queued record without scheduling a replacement.
	machineID, _, err := s.resolveBuildMachine(ctx, workspaceID)
	if err != nil {
		return Build{}, err
	}
	if previous.State == "queued" {
		now := s.now()
		tag, err := s.pool.Exec(ctx, `
			UPDATE app_builds
			SET state = 'cancelled', stage = 'cancelled', lease_expires_at = NULL,
			    finished_at = $3, updated_at = $3, version = version + 1,
			    error = jsonb_build_object('code','build_cancelled','message','重试时取消排队中的构建')
			WHERE workspace_id = $1 AND id = $2 AND state = 'queued'`,
			workspaceID, previous.ID, now)
		if err != nil {
			return Build{}, errUnavailable("")
		}
		if tag.RowsAffected() == 0 {
			return Build{}, errConflict("build_not_retryable")
		}
		if err := s.appendBuildLog(ctx, previous.ID, "warn", "queued", "build_cancelled_by_retry"); err != nil {
			return Build{}, errUnavailable("")
		}
		s.emitBuildFinished(ctx, workspaceID, previous.ID, "cancelled", "queued", "", "build_cancelled", "")
		previous.State = "cancelled"
	}
	raw, err := json.Marshal(previous.Params)
	if err != nil {
		return Build{}, errInvalid("build", "invalid")
	}
	newID := s.newID()
	now := s.now()
	var pinnedAt any
	if previous.CommitSHA != "" {
		pinnedAt = now
	}
	// A retry reuses the same parameter snapshot, so it also carries over the original build's explicitly declared origin run:
	// this is not guessing attribution by time but passing the same explicit reference; otherwise the artifact card would lose its origin run after the retry.
	if _, err := s.pool.Exec(ctx, `
		INSERT INTO app_builds (id, workspace_id, app_id, kind, state, stage, params,
		                        commit_sha, commit_pinned_at, machine_id, attempt, retry_of_build_id,
		                        origin_run_id, created_by, created_at, updated_at)
		VALUES ($1,$2,$3,$4,'queued','queued',$5,NULLIF($6,''),$7,NULLIF($8,'')::uuid,$9,$10,NULLIF($11,'')::uuid,$12,$13,$13)`,
		newID, workspaceID, appID, previous.Kind, raw, previous.CommitSHA, pinnedAt, machineID,
		previous.Attempt+1, previous.ID, previous.OriginRunID, actorUserID, now); err != nil {
		return Build{}, errUnavailable("")
	}
	if err := audit.Write(ctx, s.pool, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorUserID,
		Action: "app.build.retried", TargetKind: "app_build", TargetID: newID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"app_id": appID, "retry_of": previous.ID, "attempt": previous.Attempt + 1},
	}); err != nil {
		return Build{}, errUnavailable("")
	}
	s.emit(ctx, v1.EventEnvelope{
		WorkspaceID: workspaceID,
		Type:        v1.EventAppBuildStageChanged,
		Subject:     v1.Subject{AppID: appID, BuildID: newID},
		Causality:   v1.Causality{TraceID: traceOr(meta.TraceID, meta.RequestID), CorrelationID: newID},
		Payload:     mustPayload(v1.AppBuildStageChangedPayload{Stage: "queued", Kind: previous.Kind, RetryOf: previous.ID}),
	})
	return s.GetBuild(ctx, workspaceID, appID, newID, 0)
}

func (s *Service) buildRow(ctx context.Context, q rowQuerier, workspaceID, appID, buildID string) (Build, error) {
	var item Build
	var params, errJSON, conflictJSON []byte
	var commitSHA, machineID, imageDigest, imageRef, appVersionID, retryOf, originRun *string
	err := q.QueryRow(ctx, `
		SELECT id, app_id, kind, state, stage, params, commit_sha, coalesce(commit_message, ''),
		       coalesce(commit_author, ''), commit_at, commit_pinned_at,
		       machine_id::text, image_digest, image_ref, architecture, os, app_version_id::text,
		       error, conflict, attempt, retry_of_build_id::text, lease_expires_at, origin_run_id::text,
		       created_by, created_at, started_at, finished_at, updated_at, version
		FROM app_builds
		WHERE workspace_id = $1 AND app_id = $2 AND id = $3`,
		workspaceID, appID, buildID).Scan(&item.ID, &item.AppID, &item.Kind, &item.State, &item.Stage,
		&params, &commitSHA, &item.CommitMessage, &item.CommitAuthor, &item.CommitAt,
		&item.CommitPinnedAt, &machineID, &imageDigest, &imageRef,
		&item.Architecture, &item.OS, &appVersionID, &errJSON, &conflictJSON, &item.Attempt, &retryOf,
		&item.LeaseExpiresAt, &originRun, &item.CreatedBy, &item.CreatedAt, &item.StartedAt,
		&item.FinishedAt, &item.UpdatedAt, &item.Version)
	if errors.Is(err, pgx.ErrNoRows) {
		return Build{}, errNotFound("")
	}
	if err != nil {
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
		if err := json.Unmarshal(errJSON, &failure); err == nil {
			item.Error = &failure
		}
	}
	if len(conflictJSON) > 0 {
		var conflict MergeConflict
		if err := json.Unmarshal(conflictJSON, &conflict); err == nil {
			item.Conflict = &conflict
		}
	}
	item.CreatedAt = item.CreatedAt.UTC()
	item.UpdatedAt = item.UpdatedAt.UTC()
	if item.CommitAt != nil {
		utc := item.CommitAt.UTC()
		item.CommitAt = &utc
	}
	if item.CommitPinnedAt != nil {
		utc := item.CommitPinnedAt.UTC()
		item.CommitPinnedAt = &utc
	}
	if item.LeaseExpiresAt != nil {
		utc := item.LeaseExpiresAt.UTC()
		item.LeaseExpiresAt = &utc
	}
	if item.StartedAt != nil {
		utc := item.StartedAt.UTC()
		item.StartedAt = &utc
	}
	if item.FinishedAt != nil {
		utc := item.FinishedAt.UTC()
		item.FinishedAt = &utc
	}
	return item, nil
}

// GetBuild returns build details; when logLimit>0 it includes recent logs.
func (s *Service) GetBuild(ctx context.Context, workspaceID, appID, buildID string, logLimit int) (Build, error) {
	item, err := s.buildRow(ctx, s.pool, workspaceID, appID, buildID)
	if err != nil {
		return Build{}, err
	}
	if item.State == "queued" {
		item.WaitingReason = s.waitingReason(ctx, workspaceID, item.MachineID)
	}
	if logLimit > 0 {
		logs, err := s.buildLogs(ctx, buildID, logLimit)
		if err != nil {
			return Build{}, err
		}
		item.Logs = logs
	}
	return item, nil
}

// waitingReason explains what a queued build is waiting for: a bound machine that is not online,
// or, for an unbound build, a target whose machines are all offline.
func (s *Service) waitingReason(ctx context.Context, workspaceID, machineID string) string {
	if machineID == "" {
		target, err := s.buildTargetMachines(ctx, s.pool, workspaceID)
		if err != nil {
			return ""
		}
		active, online := 0, 0
		for _, item := range target {
			if item.Revoked {
				continue
			}
			active++
			if item.DaemonState == "online" {
				online++
			}
		}
		if len(target) == 0 {
			return "build_target_not_configured"
		}
		if active > 0 && online == 0 {
			return "machine_offline"
		}
		if active == 0 {
			return "machine_revoked"
		}
		return ""
	}
	if s.machines == nil {
		return ""
	}
	items, err := s.machines.List(ctx, workspaceID)
	if err != nil {
		return ""
	}
	for _, item := range items {
		if item.ID == machineID {
			if item.Registrations != nil && len(item.Registrations) > 0 && item.Registrations[0].State == "revoked" {
				return "machine_revoked"
			}
			if item.DaemonState != "online" {
				return "machine_offline"
			}
			return ""
		}
	}
	return "machine_not_found"
}

// ListBuilds returns the app's build history (without log bodies).
// ListBuilds returns the app's build history. When originRunID is non-empty, only builds explicitly associated with that run
// are returned (ART-03 full read path: run detail artifacts contain only the latest 50; beyond that window, read by app + origin run).
func (s *Service) ListBuilds(ctx context.Context, workspaceID, appID, originRunID string, limit int) ([]Build, error) {
	// Pagination window: callers may request offset+limit+1 rows to detect "more", so only a
	// technical cap against unbounded memory is kept; the window is no longer clamped back to the default 50.
	if limit <= 0 {
		limit = 50
	}
	if limit > listWindowMax {
		limit = listWindowMax
	}
	originRunID = strings.TrimSpace(originRunID)
	if originRunID != "" {
		if _, err := uuid.Parse(originRunID); err != nil {
			return nil, errInvalid("origin_run_id", "invalid")
		}
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id::text FROM app_builds
		WHERE workspace_id = $1 AND app_id = $2
		  AND ($3 = '' OR origin_run_id = NULLIF($3,'')::uuid)
		ORDER BY created_at DESC, id DESC LIMIT $4`, workspaceID, appID, originRunID, limit)
	if err != nil {
		return nil, errUnavailable("")
	}
	ids := make([]string, 0)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, errUnavailable("")
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, errUnavailable("")
	}
	out := make([]Build, 0, len(ids))
	for _, id := range ids {
		item, err := s.buildRow(ctx, s.pool, workspaceID, appID, id)
		if err != nil {
			return nil, err
		}
		if item.State == "queued" {
			item.WaitingReason = s.waitingReason(ctx, workspaceID, item.MachineID)
		}
		out = append(out, item)
	}
	return out, nil
}

// ListBuildsByOriginRun returns builds explicitly associated with a run (ART-03 run artifact aggregation).
//
// visibleAppIDs is the set of apps the caller **currently** can see, obtained by the reader (HTTP layer) from the app directory:
// being able to see a run does not imply seeing all apps, so associated builds of invisible apps simply do not appear.
// The association is an explicit reference, not causality, and attribution is never guessed by time window.
func (s *Service) ListBuildsByOriginRun(ctx context.Context, workspaceID, runID string,
	visibleAppIDs []string, limit int) ([]Build, error) {
	if _, err := uuid.Parse(strings.TrimSpace(runID)); err != nil {
		return nil, errInvalid("run_id", "invalid")
	}
	if len(visibleAppIDs) == 0 {
		return []Build{}, nil
	}
	if limit <= 0 {
		limit = 50
	}
	if limit > listWindowMax {
		limit = listWindowMax
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id::text, app_id::text FROM app_builds
		WHERE workspace_id = $1 AND origin_run_id = $2 AND app_id::text = ANY($3::text[])
		ORDER BY created_at DESC, id DESC LIMIT $4`, workspaceID, runID, visibleAppIDs, limit)
	if err != nil {
		return nil, errUnavailable("")
	}
	type buildRef struct{ id, appID string }
	refs := make([]buildRef, 0, limit)
	for rows.Next() {
		var ref buildRef
		if err := rows.Scan(&ref.id, &ref.appID); err != nil {
			rows.Close()
			return nil, errUnavailable("")
		}
		refs = append(refs, ref)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, errUnavailable("")
	}
	out := make([]Build, 0, len(refs))
	for _, ref := range refs {
		item, err := s.buildRow(ctx, s.pool, workspaceID, ref.appID, ref.id)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, nil
}

// buildLogs returns the latest limit logs (internal callers do not need the backward-read truncation state).
func (s *Service) buildLogs(ctx context.Context, buildID string, limit int) ([]BuildLog, error) {
	page, err := s.BuildLogs(ctx, buildID, limit, 0)
	return page.Logs, err
}

// BuildLogPage is the result of one build log read.
//
// Truncated means earlier logs still exist but were cut off by this window; NextBeforeSeq is the log_before_seq
// to pass when continuing to read backward. Logs have a retention cap (MaxLogEntries); the oldest entries
// dropped by the platform do not appear here and must not be treated as "complete history".
type BuildLogPage struct {
	Logs          []BuildLog
	Truncated     bool
	NextBeforeSeq *int64
}

// BuildLogs reads build logs backward by before_seq: only entries with seq < beforeSeq are returned,
// taking the latest limit entries in ascending seq order. beforeSeq<=0 means starting from the newest.
func (s *Service) BuildLogs(ctx context.Context, buildID string, limit int, beforeSeq int64) (BuildLogPage, error) {
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	rows, err := s.pool.Query(ctx, `
		SELECT seq, at, level, coalesce(stage, ''), message
		FROM (
			SELECT seq, at, level, stage, message FROM app_build_logs
			WHERE build_id = $1 AND ($3 <= 0 OR seq < $3)
			ORDER BY seq DESC LIMIT $2
		) recent ORDER BY seq`, buildID, limit+1, beforeSeq)
	if err != nil {
		return BuildLogPage{}, errUnavailable("")
	}
	defer rows.Close()
	items := make([]BuildLog, 0, limit+1)
	for rows.Next() {
		var item BuildLog
		if err := rows.Scan(&item.Seq, &item.At, &item.Level, &item.Stage, &item.Message); err != nil {
			return BuildLogPage{}, errUnavailable("")
		}
		item.At = item.At.UTC()
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return BuildLogPage{}, errUnavailable("")
	}
	page := BuildLogPage{Logs: items}
	if len(items) > limit {
		// The extra row is used only to detect "earlier logs exist" and is not returned to the caller.
		page.Truncated = true
		page.Logs = items[1:]
	}
	if page.Truncated && len(page.Logs) > 0 {
		next := page.Logs[0].Seq
		page.NextBeforeSeq = &next
	}
	return page, nil
}

func (s *Service) appendBuildLog(ctx context.Context, buildID, level, stage, message string) error {
	if level != "warn" && level != "error" {
		level = "info"
	}
	if len(message) > 4000 {
		cut := 4000
		for cut > 0 && !utf8.RuneStart(message[cut]) {
			cut--
		}
		message = message[:cut]
	}
	now := s.now()
	var seq int64
	if err := s.pool.QueryRow(ctx, `
		INSERT INTO app_build_logs (build_id, seq, at, level, stage, message)
		VALUES ($1, (SELECT coalesce(max(seq), 0) + 1 FROM app_build_logs WHERE build_id = $1), $2, $3, $4, $5)
		RETURNING seq`, buildID, now, level, stage, message).Scan(&seq); err != nil {
		return err
	}
	if s.logs != nil {
		var wsID, appID string
		if err := s.pool.QueryRow(ctx, `SELECT workspace_id::text, app_id::text FROM app_builds WHERE id = $1`, buildID).Scan(&wsID, &appID); err == nil {
			_ = s.logs.WriteBatch(ctx, []logstore.Entry{{
				WorkspaceID: wsID,
				TS:          now,
				Source:      "build",
				ResourceID:  buildID,
				Scope:       map[string]any{"app_id": appID, "stage": stage},
				Level:       level,
				Message:     message,
			}})
		}
	}
	// Logs are capped; the oldest entries are dropped beyond the cap, keeping the newest content near the failure stage.
	_, err := s.pool.Exec(ctx, `
		DELETE FROM app_build_logs
		WHERE build_id = $1 AND seq <= $2`, buildID, seq-int64(s.opts.MaxLogEntries))
	return err
}

// --- Executor protocol ---

// ClaimedBuild is a build task handed to an executor machine. Credentials appear only in this response; they are not stored or echoed.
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

// BuildAuth is temporary credentials for one build; the executor uses them only for this build and must not log or persist them.
type BuildAuth struct {
	Host     string `json:"host,omitempty"`
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"`
}

// ClaimBuild claims one queued build for an executor machine; returns nil when there is no task.
func (s *Service) ClaimBuild(ctx context.Context, workspaceID, machineID string) (*ClaimedBuild, error) {
	now := s.now()
	expired, err := s.expireBuildLeases(ctx, workspaceID, machineID, now)
	if err != nil {
		return nil, err
	}
	for _, item := range expired {
		if err := s.appendBuildLog(ctx, item.ID, "warn", "lease", "lease_expired"); err != nil {
			return nil, errUnavailable("")
		}
		s.emitBuildFinished(ctx, item.WorkspaceID, item.ID, "unknown", "", "", "lease_expired", "")
		if finished, gErr := s.GetBuild(ctx, item.WorkspaceID, item.AppID, item.ID, 0); gErr == nil {
			s.advanceDeployForBuild(ctx, item.WorkspaceID, finished, nil)
		}
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, errUnavailable("")
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var buildID, appID, kind, commitSHA string
	var params []byte
	var attempt int
	leaseUntil := now.Add(s.opts.BuildLeaseTTL)
	err = tx.QueryRow(ctx, `
		WITH candidate AS (
			SELECT id FROM app_builds
			WHERE workspace_id = $1 AND state = 'queued'
			  -- Bound builds belong to one machine; unbound builds are taken by any machine the target still lists.
			  AND (machine_id = $2 OR (machine_id IS NULL AND EXISTS (
				SELECT 1 FROM workspace_build_machines w
				WHERE w.workspace_id = app_builds.workspace_id AND w.machine_id = $2
			  )))
			  -- One build per machine at a time (read-side guard for the unique index).
			  AND NOT EXISTS (
				SELECT 1 FROM app_builds running
				WHERE running.machine_id = $2 AND running.state = 'running'
			  )
			ORDER BY created_at
			LIMIT 1
			FOR UPDATE SKIP LOCKED
		)
		UPDATE app_builds b
		SET state = 'running', stage = 'preparing', started_at = coalesce(b.started_at, $3),
		    lease_expires_at = $4, updated_at = $3, version = b.version + 1, machine_id = $2
		FROM candidate WHERE b.id = candidate.id
		RETURNING b.id, b.app_id, b.kind, coalesce(b.commit_sha, ''), b.params, b.attempt`,
		workspaceID, machineID, now, leaseUntil).Scan(&buildID, &appID, &kind, &commitSHA, &params, &attempt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, errUnavailable("")
	}
	var stored BuildParams
	if err := json.Unmarshal(params, &stored); err != nil {
		return nil, errUnavailable("invalid_stored_params")
	}
	claimed := &ClaimedBuild{
		BuildID: buildID, WorkspaceID: workspaceID, AppID: appID, Kind: kind,
		Params: map[string]any{"kind": kind}, CommitSHA: commitSHA, Attempt: attempt,
		LeaseExpiresAt: leaseUntil,
	}
	if stored.Git != nil {
		claimed.Params["git"] = stored.Git
	}
	if stored.Image != nil {
		claimed.Params["image"] = stored.Image
	}
	if stored.Integration != nil {
		claimed.Params["integration"] = stored.Integration
	}
	gitAuth, registryAuth, authErr := s.resolveBuildCredentials(ctx, tx, workspaceID, &stored)
	if authErr != nil {
		// Connection revoked or secret unavailable: fail this build explicitly, without falling back to anonymous or other-workspace credentials.
		if _, err := tx.Exec(ctx, `
			UPDATE app_builds SET state = 'failed', stage = 'preparing', finished_at = $3,
			       updated_at = $3, lease_expires_at = NULL, version = version + 1,
			       error = jsonb_build_object('code','connection_unavailable','message',$4,'stage','preparing')
			WHERE id = $1 AND workspace_id = $2`, buildID, workspaceID, now, authErr.Error()); err != nil {
			return nil, errUnavailable("")
		}
		if err := tx.Commit(ctx); err != nil {
			return nil, errUnavailable("")
		}
		_ = s.appendBuildLog(ctx, buildID, "error", "preparing", "connection_unavailable")
		s.emitBuildFinished(ctx, workspaceID, buildID, "failed", "preparing", "", "connection_unavailable", authErr.Error())
		if finished, gErr := s.GetBuild(ctx, workspaceID, appID, buildID, 0); gErr == nil {
			s.advanceDeployForBuild(ctx, workspaceID, finished, nil)
		}
		return nil, nil
	}
	claimed.GitAuth = gitAuth
	claimed.RegistryAuth = registryAuth
	if err := tx.Commit(ctx); err != nil {
		return nil, errUnavailable("")
	}
	// Log/event failures do not block claiming: the task is already running and must be handed to the executor, otherwise it only waits for lease expiry.
	_ = s.appendBuildLog(ctx, buildID, "info", "preparing", "build_claimed")
	s.emitBuildStage(ctx, workspaceID, appID, buildID, "preparing", kind, "")
	return claimed, nil
}

type expiredBuild struct {
	ID          string
	WorkspaceID string
	AppID       string
}

// ReapExpiredBuilds marks running builds whose leases expired across all workspaces as unknown
// and advances any tracked app_deploys so offline build machines do not leave builds stuck forever.
func (s *Service) ReapExpiredBuilds(ctx context.Context) (int, error) {
	now := s.now()
	expired, err := s.expireBuildLeases(ctx, "", "", now)
	if err != nil {
		return 0, err
	}
	for _, item := range expired {
		_ = s.appendBuildLog(ctx, item.ID, "warn", "lease", "lease_expired")
		s.emitBuildFinished(ctx, item.WorkspaceID, item.ID, "unknown", "", "", "lease_expired", "")
		if finished, gErr := s.GetBuild(ctx, item.WorkspaceID, item.AppID, item.ID, 0); gErr == nil {
			s.advanceDeployForBuild(ctx, item.WorkspaceID, finished, nil)
		}
	}
	return len(expired), nil
}

// StartBuildLeaseReaper runs a periodic background loop expiring abandoned build leases until ctx is cancelled.
func (s *Service) StartBuildLeaseReaper(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = 30 * time.Second
	}
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if count, err := s.ReapExpiredBuilds(ctx); err != nil {
					s.opts.Logger.Warn("build_lease_reap_failed", "error", err)
				} else if count > 0 {
					s.opts.Logger.Info("build_leases_reaped", "count", count)
				}
			}
		}
	}()
}

// expireBuildLeases marks builds with expired leases as unknown and commits, preventing lost results.
// Expired builds produce no version and are not rerun automatically; requeueing requires an explicit retry.
func (s *Service) expireBuildLeases(ctx context.Context, workspaceID, machineID string, now time.Time) ([]expiredBuild, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, errUnavailable("")
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var rows pgx.Rows
	if workspaceID != "" && machineID != "" {
		rows, err = tx.Query(ctx, `
			UPDATE app_builds
			SET state = 'unknown', lease_expires_at = NULL, finished_at = $3, updated_at = $3,
			    version = version + 1,
			    error = jsonb_build_object('code','lease_expired','message','构建租约到期，结果不明；请重试',
			                               'stage', stage, 'at', to_jsonb($3::timestamptz))
			WHERE workspace_id = $1 AND machine_id = $2 AND state = 'running'
			  AND lease_expires_at IS NOT NULL AND lease_expires_at < $3
			RETURNING id::text, workspace_id::text, app_id::text`, workspaceID, machineID, now)
	} else {
		rows, err = tx.Query(ctx, `
			UPDATE app_builds
			SET state = 'unknown', lease_expires_at = NULL, finished_at = $1, updated_at = $1,
			    version = version + 1,
			    error = jsonb_build_object('code','lease_expired','message','构建租约到期，结果不明；请重试',
			                               'stage', stage, 'at', to_jsonb($1::timestamptz))
			WHERE state = 'running'
			  AND lease_expires_at IS NOT NULL AND lease_expires_at < $1
			RETURNING id::text, workspace_id::text, app_id::text`, now)
	}
	if err != nil {
		return nil, errUnavailable("")
	}
	items := make([]expiredBuild, 0)
	for rows.Next() {
		var item expiredBuild
		if err := rows.Scan(&item.ID, &item.WorkspaceID, &item.AppID); err != nil {
			rows.Close()
			return nil, errUnavailable("")
		}
		items = append(items, item)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, errUnavailable("")
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, errUnavailable("")
	}
	return items, nil
}

// RegistryPullAuth holds resolved registry credentials in memory for generating cluster imagePullSecrets.
type RegistryPullAuth struct {
	ConnectionID string
	Host         string
	Username     string
	Password     string
}

func (s *Service) loadConnectionAuth(ctx context.Context, q rowQuerier, workspaceID, connectionID, kind, field string) (*BuildAuth, string, error) {
	if connectionID == "" {
		return nil, "", nil
	}
	var name, endpoint string
	var config []byte
	var secretID *string
	err := q.QueryRow(ctx, `
		SELECT name, endpoint, config, secret_id::text FROM connections
		WHERE workspace_id = $1 AND id = $2 AND kind = $3 AND deleted_at IS NULL`,
		workspaceID, connectionID, kind).Scan(&name, &endpoint, &config, &secretID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, "", fmt.Errorf("%s connection is not available", field)
	}
	if err != nil {
		return nil, "", err
	}
	host := endpoint
	username := ""
	if len(config) > 0 {
		settings := map[string]any{}
		if err := json.Unmarshal(config, &settings); err == nil {
			if value, ok := settings["username"].(string); ok {
				username = value
			}
			if value, ok := settings["host"].(string); ok && value != "" {
				host = value
			}
		}
	}
	if host == "" {
		return nil, "", fmt.Errorf("%s connection has no endpoint", field)
	}
	if secretID == nil {
		return &BuildAuth{Host: host, Username: username}, host, nil
	}
	if s.vault == nil {
		return nil, "", fmt.Errorf("secret key not configured")
	}
	var ciphertext []byte
	var cleared *time.Time
	if err := q.QueryRow(ctx, `
		SELECT ciphertext, cleared_at FROM secrets
		WHERE workspace_id = $1 AND id = $2`, workspaceID, *secretID).Scan(&ciphertext, &cleared); err != nil {
		return nil, "", fmt.Errorf("%s connection secret is not available", field)
	}
	if cleared != nil {
		return nil, "", fmt.Errorf("%s connection secret was cleared", field)
	}
	plaintext, err := s.vault.Open(ciphertext)
	if err != nil {
		return nil, "", fmt.Errorf("%s connection secret cannot be decrypted", field)
	}
	if username == "" {
		username = defaultTokenUsername(host)
	}
	return &BuildAuth{Host: host, Username: username, Password: string(plaintext)}, host, nil
}

// RegistryPullAuths resolves registry connection credentials in memory for cluster imagePullSecrets.
func (s *Service) RegistryPullAuths(ctx context.Context, workspaceID string, connectionIDs []string) (map[string]RegistryPullAuth, error) {
	out := make(map[string]RegistryPullAuth, len(connectionIDs))
	for _, rawID := range connectionIDs {
		connectionID := strings.TrimSpace(rawID)
		if connectionID == "" {
			continue
		}
		if _, exists := out[connectionID]; exists {
			continue
		}
		if _, err := uuid.Parse(connectionID); err != nil {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "registry_connection_id", "reason": "invalid_uuid"})
		}
		auth, host, err := s.loadConnectionAuth(ctx, s.pool, workspaceID, connectionID, "registry", "registry")
		if err != nil {
			return nil, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
				"reason": "registry_credential_unavailable", "connection_id": connectionID, "detail": err.Error(),
			})
		}
		if auth != nil {
			if auth.Host == "" {
				auth.Host = host
			}
			out[connectionID] = RegistryPullAuth{
				ConnectionID: connectionID,
				Host:         auth.Host,
				Username:     auth.Username,
				Password:     auth.Password,
			}
		}
	}
	return out, nil
}

func (s *Service) resolveBuildCredentials(ctx context.Context, tx pgx.Tx, workspaceID string,
	params *BuildParams) (*BuildAuth, *BuildAuth, error) {
	if params.Git != nil {
		gitAuth, _, err := s.loadConnectionAuth(ctx, tx, workspaceID, params.Git.ConnectionID, "git", "git")
		if err != nil {
			return nil, nil, err
		}
		var registryAuth *BuildAuth
		if params.Git.RegistryConnectionID != "" {
			auth, host, err := s.loadConnectionAuth(ctx, tx, workspaceID, params.Git.RegistryConnectionID, "registry", "registry")
			if err != nil {
				return nil, nil, err
			}
			if auth != nil && auth.Host == "" {
				auth.Host = host
			}
			registryAuth = auth
		}
		return gitAuth, registryAuth, nil
	}
	if params.Image != nil {
		auth, _, err := s.loadConnectionAuth(ctx, tx, workspaceID, params.Image.ConnectionID, "registry", "registry")
		if err != nil {
			return nil, nil, err
		}
		return nil, auth, nil
	}
	return nil, nil, nil
}

func defaultTokenUsername(host string) string {
	if strings.Contains(strings.ToLower(host), "github") {
		return "x-access-token"
	}
	return "oauth2"
}

// BuildProgress is the stage and log reported by the executor.
type BuildProgress struct {
	Stage      string         `json:"stage"`
	Level      string         `json:"level"`
	Message    string         `json:"message"`
	Attributes map[string]any `json:"attributes"`
}

// ReportBuildProgress appends logs, updates the stage and renews the lease. A Commit resolved from the branch is pinned here and cannot change afterward.
func (s *Service) ReportBuildProgress(ctx context.Context, workspaceID, machineID, buildID string, in BuildProgress) error {
	now := s.now()
	var appID, state, currentStage, commitSHA string
	var lease *time.Time
	err := s.pool.QueryRow(ctx, `
		SELECT app_id::text, state, stage, coalesce(commit_sha, ''), lease_expires_at
		FROM app_builds WHERE workspace_id = $1 AND id = $2 AND machine_id = $3`,
		workspaceID, buildID, machineID).Scan(&appID, &state, &currentStage, &commitSHA, &lease)
	if errors.Is(err, pgx.ErrNoRows) {
		return errNotFound("")
	}
	if err != nil {
		return errUnavailable("")
	}
	if state != "running" {
		return errConflict("build_not_running")
	}
	if lease != nil && lease.Before(now) {
		return v1.NewAPIError(v1.ErrLeaseLost, nil)
	}
	stage := strings.TrimSpace(in.Stage)
	if stage == "" {
		stage = currentStage
	}
	if !validBuildStage(stage) {
		return errInvalid("stage", "unknown_stage")
	}
	message := strings.TrimSpace(in.Message)
	if message != "" {
		if err := s.appendBuildLog(ctx, buildID, in.Level, stage, message); err != nil {
			return errUnavailable("")
		}
	}
	if raw, ok := in.Attributes["commit_sha"].(string); ok && raw != "" {
		commit := strings.ToLower(strings.TrimSpace(raw))
		if !gitCommitSHA.MatchString(commit) {
			return errInvalid("commit_sha", "invalid")
		}
		if !commitMatchesPinned(commitSHA, commit) {
			return errConflict("commit_already_pinned")
		}
		if commitSHA == "" || (len(commit) > len(commitSHA) && strings.HasPrefix(commit, commitSHA)) {
			if _, err := s.pool.Exec(ctx, `
				UPDATE app_builds SET commit_sha = $3, commit_pinned_at = coalesce(commit_pinned_at, $4),
				       updated_at = $4, version = version + 1
				WHERE workspace_id = $1 AND id = $2
				  AND (commit_sha IS NULL OR commit_sha = $5)`,
				workspaceID, buildID, commit, now, commitSHA); err != nil {
				return errUnavailable("")
			}
			commitSHA = commit
		}
	}
	leaseUntil := now.Add(s.opts.BuildLeaseTTL)
	if _, err := s.pool.Exec(ctx, `
		UPDATE app_builds SET stage = $3, lease_expires_at = $4, updated_at = $5, version = version + 1
		WHERE workspace_id = $1 AND id = $2`, workspaceID, buildID, stage, leaseUntil, now); err != nil {
		return errUnavailable("")
	}
	if stage != currentStage {
		s.emitBuildStage(ctx, workspaceID, appID, buildID, stage, "", "")
	}
	return nil
}

func validBuildStage(stage string) bool {
	switch stage {
	case "queued", "preparing", "resolving", "merging", "conflict", "building", "pushing", "inspecting", "succeeded", "failed":
		return true
	}
	return false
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

// ReportBuildResult submits the terminal build state. A deployable version is written only on success with a digest.
func (s *Service) ReportBuildResult(ctx context.Context, workspaceID, machineID, buildID string, in BuildResult) (Build, error) {
	now := s.now()
	build, err := s.buildByMachine(ctx, workspaceID, machineID, buildID)
	if err != nil {
		return Build{}, err
	}
	if build.State != "running" {
		if build.State == in.State {
			return build, nil
		}
		return Build{}, errConflict("build_already_finished")
	}
	switch in.State {
	case "succeeded":
		return s.finishBuildSucceeded(ctx, workspaceID, build, in, now)
	case "conflict":
		return s.finishBuildConflict(ctx, workspaceID, build, in, now)
	case "failed", "unknown":
		return s.finishBuildTerminal(ctx, workspaceID, build, in, now)
	default:
		return Build{}, errInvalid("state", "must_be_succeeded_conflict_failed_or_unknown")
	}
}

func (s *Service) buildByMachine(ctx context.Context, workspaceID, machineID, buildID string) (Build, error) {
	var appID string
	err := s.pool.QueryRow(ctx, `
		SELECT app_id::text FROM app_builds
		WHERE workspace_id = $1 AND id = $2 AND machine_id = $3`,
		workspaceID, buildID, machineID).Scan(&appID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Build{}, errNotFound("")
	}
	if err != nil {
		return Build{}, errUnavailable("")
	}
	return s.buildRow(ctx, s.pool, workspaceID, appID, buildID)
}

func (s *Service) finishBuildSucceeded(ctx context.Context, workspaceID string, build Build, in BuildResult, now time.Time) (Build, error) {
	digest := strings.ToLower(strings.TrimSpace(in.ImageDigest))
	if !imageDigestRe.MatchString(digest) {
		return s.failBuild(ctx, workspaceID, build, "pushing", "artifact_digest_missing",
			"构建成功回报缺少有效镜像 digest，不能生成可部署版本", now)
	}
	commit := build.CommitSHA
	if in.CommitSHA != "" {
		candidate := strings.ToLower(strings.TrimSpace(in.CommitSHA))
		if !gitCommitSHA.MatchString(candidate) {
			return s.failBuild(ctx, workspaceID, build, "resolving", "commit_invalid", "Commit 格式无效", now)
		}
		if !commitMatchesPinned(commit, candidate) {
			return s.failBuild(ctx, workspaceID, build, "resolving", "commit_mismatch", "回报 Commit 与已固定 Commit 不一致", now)
		}
		commit = candidate
	}
	if build.Kind == "build" && commit == "" {
		return s.failBuild(ctx, workspaceID, build, "resolving", "commit_missing", "源码构建缺少固定 Commit，不能生成版本", now)
	}
	imageRef, err := s.versionImageRef(build, digest)
	if err != nil {
		return s.failBuild(ctx, workspaceID, build, "pushing", "image_ref_invalid", err.Error(), now)
	}
	architecture := strings.TrimSpace(in.Architecture)
	osName := strings.TrimSpace(in.OS)
	if architecture != "" && !validArchitecture(architecture) {
		return s.failBuild(ctx, workspaceID, build, "inspecting", "architecture_invalid", "架构标识无效", now)
	}
	commitMessage := strings.TrimSpace(in.CommitMessage)
	if len(commitMessage) > 500 {
		commitMessage = commitMessage[:500]
	}
	commitAuthor := strings.TrimSpace(in.CommitAuthor)
	if len(commitAuthor) > 200 {
		commitAuthor = commitAuthor[:200]
	}
	var commitAt any
	if in.CommitAt != nil {
		commitAt = in.CommitAt.UTC()
	}
	params, _ := json.Marshal(build.Params)
	source := "git"
	if build.Kind == "image" {
		source = "image"
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Build{}, errUnavailable("")
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var versionID string
	err = tx.QueryRow(ctx, `
		INSERT INTO app_versions (workspace_id, app_id, source, commit_sha, commit_message, commit_author, commit_at,
		                          image_digest, image_ref, architecture, os, build_id, build_params, created_by)
		VALUES ($1,$2,$3,NULLIF($4,''),$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)
		ON CONFLICT (workspace_id, app_id, image_digest, coalesce(commit_sha, '')) DO NOTHING
		RETURNING id::text`,
		workspaceID, build.AppID, source, commit, commitMessage, commitAuthor, commitAt,
		digest, imageRef, architecture, osName, build.ID, params, build.CreatedBy).Scan(&versionID)
	if errors.Is(err, pgx.ErrNoRows) {
		// Identical content already exists: reuse the existing version without recording a duplicate.
		if err := tx.QueryRow(ctx, `
			SELECT id::text FROM app_versions
			WHERE workspace_id = $1 AND app_id = $2 AND image_digest = $3
			  AND coalesce(commit_sha, '') = coalesce(NULLIF($4,''), '')`,
			workspaceID, build.AppID, digest, commit).Scan(&versionID); err != nil {
			return Build{}, errUnavailable("")
		}
	} else if err != nil {
		return Build{}, errUnavailable("")
	}
	if _, err := tx.Exec(ctx, `
		UPDATE app_builds
		SET state = 'succeeded', stage = 'succeeded', commit_sha = NULLIF($3,''),
		    commit_message = $4, commit_author = $5, commit_at = $6,
		    commit_pinned_at = coalesce(commit_pinned_at, $7),
		    image_digest = $8, image_ref = $9, architecture = $10, os = $11,
		    app_version_id = $12, lease_expires_at = NULL, finished_at = $7, updated_at = $7,
		    version = version + 1
		WHERE workspace_id = $1 AND id = $2`,
		workspaceID, build.ID, commit, commitMessage, commitAuthor, commitAt, now,
		digest, imageRef, architecture, osName, versionID); err != nil {
		return Build{}, errUnavailable("")
	}
	if err := tx.Commit(ctx); err != nil {
		return Build{}, errUnavailable("")
	}
	if in.Message != "" {
		_ = s.appendBuildLog(ctx, build.ID, "info", "succeeded", in.Message)
	}
	_ = s.appendBuildLog(ctx, build.ID, "info", "succeeded", "build_succeeded")
	s.emit(ctx, v1.EventEnvelope{
		WorkspaceID: workspaceID,
		Type:        v1.EventAppVersionCreated,
		Subject:     v1.Subject{AppID: build.AppID, AppVersionID: versionID, BuildID: build.ID},
		Causality:   v1.Causality{TraceID: build.ID, CorrelationID: build.ID},
		Payload: mustPayload(v1.AppVersionCreatedPayload{
			Source: build.Kind, CommitSHA: commit, ImageDigest: digest,
			ImageRef: imageRef, Architecture: architecture, OS: osName, BuildID: build.ID,
		}),
	})
	s.emitBuildFinished(ctx, workspaceID, build.ID, "succeeded", "succeeded", versionID, "", "")
	finished, err := s.GetBuild(ctx, workspaceID, build.AppID, build.ID, 100)
	if err != nil {
		return Build{}, err
	}
	s.advanceDeployForBuild(ctx, workspaceID, finished, in.MergeHeads)
	return finished, nil
}

// finishBuildConflict pauses an integration build with structured merge conflict details
// so the user can resolve conflicts interactively and resume the deploy.
func (s *Service) finishBuildConflict(ctx context.Context, workspaceID string, build Build, in BuildResult, now time.Time) (Build, error) {
	if in.Conflict == nil || strings.TrimSpace(in.Conflict.Branch) == "" {
		return s.failBuild(ctx, workspaceID, build, "merging", "merge_conflict",
			firstNonEmptyStr(in.Message, "集成合并存在冲突"), now)
	}
	conflictRaw, err := json.Marshal(in.Conflict)
	if err != nil {
		return Build{}, errInvalid("conflict", "invalid")
	}
	failure := in.Error
	if failure == nil {
		failure = &BuildFailure{
			Stage:   "merging",
			Code:    "merge_conflict",
			Message: fmt.Sprintf("合并分支 %s 时发生冲突", in.Conflict.Branch),
		}
	}
	errRaw, _ := json.Marshal(failure)
	if _, err := s.pool.Exec(ctx, `
		UPDATE app_builds
		SET state = 'conflict', stage = 'conflict', error = $3, conflict = $4,
		    lease_expires_at = NULL, finished_at = $5, updated_at = $5, version = version + 1
		WHERE workspace_id = $1 AND id = $2`,
		workspaceID, build.ID, errRaw, conflictRaw, now); err != nil {
		return Build{}, errUnavailable("")
	}
	_ = s.appendBuildLog(ctx, build.ID, "warn", "merging", failure.Message)
	s.emitBuildFinished(ctx, workspaceID, build.ID, "conflict", "conflict", "", "merge_conflict", failure.Message)
	finished, err := s.GetBuild(ctx, workspaceID, build.AppID, build.ID, 100)
	if err != nil {
		return Build{}, err
	}
	s.advanceDeployForBuild(ctx, workspaceID, finished, in.Conflict.MergeHeads)
	return finished, nil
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

// commitMatchesPinned allows an initially pinned 7-39 char short SHA to expand to its full commit SHA.
func commitMatchesPinned(pinned, candidate string) bool {
	if pinned == "" || pinned == candidate {
		return true
	}
	return len(pinned) < len(candidate) && strings.HasPrefix(candidate, pinned)
}

// versionImageRef builds repo@digest server-side from the frozen params, not trusting the full reference reported by the executor.
func (s *Service) versionImageRef(build Build, digest string) (string, error) {
	repository := ""
	if build.Kind == "build" && build.Params.Git != nil {
		repository = build.Params.Git.ImageRepository
	}
	if build.Kind == "image" && build.Params.Image != nil {
		reference := build.Params.Image.Reference
		if at := strings.Index(reference, "@"); at >= 0 {
			reference = reference[:at]
		} else if lastSlash, lastColon := strings.LastIndex(reference, "/"), strings.LastIndex(reference, ":"); lastColon > lastSlash {
			reference = reference[:lastColon]
		}
		repository = reference
	}
	repository = strings.TrimSpace(repository)
	if repository == "" || strings.ContainsAny(repository, "@ \t\r\n\x00") {
		return "", fmt.Errorf("镜像仓库地址无效")
	}
	return repository + "@" + digest, nil
}

func (s *Service) failBuild(ctx context.Context, workspaceID string, build Build, stage, code, message string, now time.Time) (Build, error) {
	return s.finishBuildTerminal(ctx, workspaceID, build, BuildResult{
		State: "failed", Stage: stage,
		Error: &BuildFailure{Stage: stage, Code: code, Message: message},
	}, now)
}

func (s *Service) finishBuildTerminal(ctx context.Context, workspaceID string, build Build, in BuildResult, now time.Time) (Build, error) {
	stage := strings.TrimSpace(in.Stage)
	if stage == "" {
		stage = build.Stage
	}
	if !validBuildStage(stage) {
		stage = "failed"
	}
	failure := in.Error
	if failure == nil && in.State != "succeeded" {
		failure = &BuildFailure{Stage: stage, Code: "build_failed", Message: strings.TrimSpace(in.Message)}
	}
	if failure != nil {
		if failure.Stage == "" {
			failure.Stage = stage
		}
		if len(failure.Message) > 2000 {
			failure.Message = failure.Message[:2000]
		}
	}
	raw, err := json.Marshal(failure)
	if err != nil {
		raw = []byte(`{"code":"build_failed"}`)
	}
	if _, err := s.pool.Exec(ctx, `
		UPDATE app_builds
		SET state = $3, stage = $4, error = $5, lease_expires_at = NULL,
		    finished_at = $6, updated_at = $6, version = version + 1
		WHERE workspace_id = $1 AND id = $2`,
		workspaceID, build.ID, in.State, stage, raw, now); err != nil {
		return Build{}, errUnavailable("")
	}
	if in.Message != "" {
		_ = s.appendBuildLog(ctx, build.ID, "error", stage, in.Message)
	}
	code := ""
	message := ""
	if failure != nil {
		code, message = failure.Code, failure.Message
	}
	s.emitBuildFinished(ctx, workspaceID, build.ID, in.State, stage, "", code, message)
	finished, err := s.GetBuild(ctx, workspaceID, build.AppID, build.ID, 100)
	if err != nil {
		return Build{}, err
	}
	s.advanceDeployForBuild(ctx, workspaceID, finished, in.MergeHeads)
	return finished, nil
}

func (s *Service) emitBuildStage(ctx context.Context, workspaceID, appID, buildID, stage, kind, retryOf string) {
	s.emit(ctx, v1.EventEnvelope{
		WorkspaceID: workspaceID,
		Type:        v1.EventAppBuildStageChanged,
		Subject:     v1.Subject{AppID: appID, BuildID: buildID},
		Causality:   v1.Causality{TraceID: buildID, CorrelationID: buildID},
		Payload:     mustPayload(v1.AppBuildStageChangedPayload{Stage: stage, Kind: kind, RetryOf: retryOf}),
	})
}

func (s *Service) emitBuildFinished(ctx context.Context, workspaceID, buildID, state, stage, versionID, code, message string) {
	// app_id is needed to build the subject; event failures do not affect the business terminal state.
	var appID string
	if err := s.pool.QueryRow(ctx, `
		SELECT app_id::text FROM app_builds WHERE workspace_id = $1 AND id = $2`,
		workspaceID, buildID).Scan(&appID); err != nil {
		return
	}
	s.emit(ctx, v1.EventEnvelope{
		WorkspaceID: workspaceID,
		Type:        v1.EventAppBuildFinished,
		Subject:     v1.Subject{AppID: appID, BuildID: buildID},
		Causality:   v1.Causality{TraceID: buildID, CorrelationID: buildID},
		Payload: mustPayload(v1.AppBuildFinishedPayload{
			State: state, Stage: stage, AppVersionID: versionID, Code: code, Message: message,
		}),
	})
}
