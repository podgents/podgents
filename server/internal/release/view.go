package release

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// listWindowMax is the technical upper bound for a single list query, not a product-level limit.
const listWindowMax = 10000

// loadRelease loads one release with its targets and summary.
func (s *Service) loadRelease(ctx context.Context, workspaceID, appID, releaseID string) (Release, error) {
	if !isUUID(releaseID) {
		return Release{}, errInvalid("release_id", "")
	}
	var item Release
	var snapshot, reasons []byte
	var snapshotDigest string
	var rollbackOf, retryOf *string
	var source, branch string
	var mergeRaw []byte
	var commitSHA, commitMessage, commitAuthor string
	var commitAt *time.Time
	err := s.pool.QueryRow(ctx, `
		SELECT r.id::text, r.app_id::text, r.environment_id::text, r.state, r.intent,
		       coalesce(r.app_version_id::text, ''), r.config_version, r.image_ref, r.image_digest,
		       r.snapshot, r.snapshot_digest, r.rollback_of_release_id::text,
		       r.retry_of_release_id::text, r.reasons, r.actor_kind, r.actor_id::text,
		       coalesce(r.agent_run_id::text, ''), r.trace_id, r.created_at, r.updated_at,
		       r.finished_at, coalesce(v.commit_sha, ''), coalesce(v.commit_message, ''),
		       coalesce(v.commit_author, ''), v.commit_at,
		       coalesce(v.source, ''),
		       CASE WHEN v.source = 'git'
		            THEN coalesce(nullif(v.build_params->'git'->>'branch', ''), a.trunk_branch, '')
		            ELSE '' END,
		       coalesce(v.build_params->'integration'->'merge_branches', '[]'::jsonb)
		FROM releases r
		LEFT JOIN app_versions v ON v.id = r.app_version_id
		LEFT JOIN apps a ON a.id = r.app_id
		WHERE r.workspace_id = $1 AND r.app_id = $2 AND r.id = $3`,
		workspaceID, appID, releaseID).Scan(&item.ID, &item.AppID, &item.EnvironmentID, &item.State,
		&item.Intent, &item.AppVersionID, &item.ConfigVersion, &item.ImageRef, &item.ImageDigest,
		&snapshot, &snapshotDigest, &rollbackOf, &retryOf, &reasons,
		&item.Actor.Kind, &item.Actor.ID, &item.Actor.RunID, &item.TraceID,
		&item.CreatedAt, &item.UpdatedAt, &item.FinishedAt,
		&commitSHA, &commitMessage, &commitAuthor, &commitAt,
		&source, &branch, &mergeRaw)
	if errors.Is(err, pgx.ErrNoRows) {
		return Release{}, errNotFound("release_not_found")
	}
	if err != nil {
		return Release{}, errUnavailable("")
	}
	item.CreatedAt = item.CreatedAt.UTC()
	item.UpdatedAt = item.UpdatedAt.UTC()
	item.FinishedAt = utcPointer(item.FinishedAt)
	if rollbackOf != nil {
		item.RollbackOf = *rollbackOf
	}
	if retryOf != nil {
		item.RetryOf = *retryOf
	}
	if err := json.Unmarshal(snapshot, &item.Snapshot); err != nil {
		return Release{}, errUnavailable("snapshot_corrupted")
	}
	if item.Snapshot.SnapshotDigest == "" {
		item.Snapshot.SnapshotDigest = snapshotDigest
	}
	item.SnapshotDigest = snapshotDigest
	item.Reasons = []Reason{}
	if len(reasons) > 0 {
		_ = json.Unmarshal(reasons, &item.Reasons)
	}
	targets, err := s.loadTargets(ctx, workspaceID, releaseID)
	if err != nil {
		return Release{}, err
	}
	item.Targets = make([]Target, 0, len(targets))
	item.ExitedTargets = make([]Target, 0)
	for _, target := range targets {
		if target.State == "exited" || targetIsExitRow(target) {
			item.ExitedTargets = append(item.ExitedTargets, target)
			continue
		}
		item.Targets = append(item.Targets, target)
	}
	item.Scope = item.Snapshot.Scope
	item.Summary = summarize(item, targets)
	item.Summary.Source = source
	item.Summary.Branch = branch
	if len(mergeRaw) > 0 {
		_ = json.Unmarshal(mergeRaw, &item.Summary.MergeBranches)
	}
	item.Summary.CommitSHA = commitSHA
	item.Summary.CommitMessage = commitMessage
	item.Summary.CommitAuthor = commitAuthor
	item.Summary.CommitAt = utcPointer(commitAt)
	if item.State == "succeeded" || item.State == "partial" {
		if err := s.loadHealth(ctx, workspaceID, &item); err != nil {
			return Release{}, err
		}
	}
	return item, nil
}

func summarize(item Release, targets []Target) ReleaseSummary {
	summary := ReleaseSummary{
		ID: item.ID, AppID: item.AppID, EnvironmentID: item.EnvironmentID, State: item.State,
		Intent: item.Intent, AppVersionID: item.AppVersionID, ConfigVersion: item.ConfigVersion,
		ImageRef: item.ImageRef, ImageDigest: item.ImageDigest, Actor: item.Actor,
		CreatedAt: item.CreatedAt, FinishedAt: item.FinishedAt, TargetsTotal: len(targets),
	}
	for _, target := range targets {
		switch target.State {
		case "succeeded", "exited":
			summary.TargetsOK++
		default:
			summary.TargetsFailed++
		}
	}
	return summary
}

// Get returns the details of a release.
func (s *Service) Get(ctx context.Context, workspaceID, appID, releaseID string) (Release, error) {
	return s.loadRelease(ctx, workspaceID, appID, releaseID)
}

// List returns release history for the app in the given environment, newest first.
func (s *Service) List(ctx context.Context, workspaceID, appID, environmentID string, limit int) ([]ReleaseSummary, error) {
	if !isUUID(appID) {
		return nil, errInvalid("app_id", "")
	}
	if environmentID != "" && !isUUID(environmentID) {
		return nil, errInvalid("environment_id", "")
	}
	// Pagination window: callers may request offset+limit+1 rows to detect "has more";
	// this only caps unbounded memory instead of forcing the default 50.
	if limit <= 0 {
		limit = 50
	}
	if limit > listWindowMax {
		limit = listWindowMax
	}
	rows, err := s.pool.Query(ctx, `
		SELECT r.id, r.environment_id, r.state, r.intent, coalesce(r.app_version_id::text, ''),
		       r.config_version, r.image_ref, r.image_digest,
		       coalesce(v.commit_sha, ''), coalesce(v.commit_message, ''),
		       coalesce(v.commit_author, ''), v.commit_at,
		       coalesce(v.source, ''),
		       CASE WHEN v.source = 'git'
		            THEN coalesce(nullif(v.build_params->'git'->>'branch', ''), a.trunk_branch, '')
		            ELSE '' END,
		       coalesce(v.build_params->'integration'->'merge_branches', '[]'::jsonb),
		       r.actor_kind, r.actor_id, coalesce(r.agent_run_id::text, ''),
		       r.created_at, r.finished_at,
		       count(t.id) AS total,
		       count(t.id) FILTER (WHERE t.state IN ('succeeded', 'exited')) AS ok,
		       count(t.id) FILTER (WHERE t.state NOT IN ('succeeded', 'exited')) AS failed
		FROM releases r
		LEFT JOIN app_versions v ON v.id = r.app_version_id
		LEFT JOIN apps a ON a.id = r.app_id
		LEFT JOIN release_targets t ON t.release_id = r.id
		WHERE r.workspace_id = $1 AND r.app_id = $2
		  AND ($3 = '' OR r.environment_id = NULLIF($3,'')::uuid)
		GROUP BY r.id, v.id, a.id
		ORDER BY r.created_at DESC
		LIMIT $4`, workspaceID, appID, environmentID, limit)
	if err != nil {
		return nil, errUnavailable("")
	}
	defer rows.Close()
	out := make([]ReleaseSummary, 0, limit)
	for rows.Next() {
		var item ReleaseSummary
		var mergeRaw []byte
		if err := rows.Scan(&item.ID, &item.EnvironmentID, &item.State, &item.Intent, &item.AppVersionID,
			&item.ConfigVersion, &item.ImageRef, &item.ImageDigest,
			&item.CommitSHA, &item.CommitMessage, &item.CommitAuthor, &item.CommitAt,
			&item.Source, &item.Branch, &mergeRaw,
			&item.Actor.Kind, &item.Actor.ID, &item.Actor.RunID,
			&item.CreatedAt, &item.FinishedAt, &item.TargetsTotal, &item.TargetsOK, &item.TargetsFailed); err != nil {
			return nil, errUnavailable("")
		}
		item.AppID = appID
		item.CreatedAt = item.CreatedAt.UTC()
		item.FinishedAt = utcPointer(item.FinishedAt)
		item.CommitAt = utcPointer(item.CommitAt)
		if len(mergeRaw) > 0 {
			_ = json.Unmarshal(mergeRaw, &item.MergeBranches)
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, errUnavailable("")
	}
	return out, nil
}

// RetryFailed retries only failed or unknown targets of a release, reusing its snapshot.
//
// Succeeded targets are not redeployed; unavailable secrets or missing targets in the
// original snapshot return an explicit blocking reason. The parent record returns to
// deploying during the retry, and the retry result determines its final state.
func (s *Service) RetryFailed(ctx context.Context, workspaceID, appID, releaseID string, actor Actor,
	meta RequestMeta) (Release, error) {
	if s.apps == nil || s.infra == nil {
		return Release{}, errUnavailable("service_not_configured")
	}
	actor, err := s.ResolveActor(ctx, workspaceID, actor)
	if err != nil {
		return Release{}, err
	}
	current, err := s.loadRelease(ctx, workspaceID, appID, releaseID)
	if err != nil {
		return Release{}, err
	}
	if hasReason(current.Reasons, "stale_receipt") {
		return Release{}, errConflict("stale_receipt", nil)
	}
	switch current.State {
	case "partial", "failed":
	case "deploying", "created":
		return Release{}, errConflict("release_in_flight", map[string]any{
			"state": current.State, "detail": "发布仍在执行，不能同时重试",
		})
	default:
		return Release{}, errConflict("release_already_succeeded", map[string]any{
			"state": current.State, "detail": "该发布已全部成功，没有需要重试的目标",
		})
	}
	retryable := make([]Target, 0)
	for _, target := range append(append([]Target{}, current.Targets...), current.ExitedTargets...) {
		if target.State == "failed" || target.State == "unknown" {
			retryable = append(retryable, target)
		}
	}
	if len(retryable) == 0 {
		return Release{}, errConflict("no_failed_targets", map[string]any{
			"detail": "该发布没有失败目标可重试",
		})
	}
	// Secret refs in the original snapshot must be available; otherwise block instead of using current secrets.
	if missing := s.apps.AllSecretRefsAvailable(ctx, workspaceID, appID, current.EnvironmentID, current.Snapshot.SecretBindings, current.Snapshot.Config.Components); len(missing) > 0 {
		return Release{}, v1.NewAPIError(v1.ErrSecretRefUnavailable, map[string]any{
			"release_id": current.ID, "keys": missing,
			"detail": "原发布快照的敏感引用已不可用，重试不会套用当前秘密",
		})
	}
	environment, err := s.infra.GetEnvironment(ctx, workspaceID, current.EnvironmentID)
	if err != nil {
		return Release{}, err
	}
	mapped := map[string]infraCluster{}
	for _, item := range environment.Clusters {
		if item.State == "active" {
			mapped[item.ClusterID] = infraCluster{State: item.ClusterState, Namespace: item.Namespace}
		}
	}
	for _, target := range retryable {
		cluster, ok := mapped[target.ClusterID]
		if !ok {
			return Release{}, v1.NewAPIError(v1.ErrTargetGone, map[string]any{
				"release_id": current.ID, "cluster_id": target.ClusterID,
				"detail": "原快照中的目标集群已不在该环境映射中，无法重试",
			})
		}
		if !clusterUsable(cluster.State) {
			return Release{}, errConflict("cluster_not_deployable", map[string]any{
				"release_id": current.ID, "cluster_id": target.ClusterID, "state": cluster.State,
				"detail": "集群当前不可部署，修复后再重试",
			})
		}
		if usable, reason := s.clusterEndpointAvailable(ctx, workspaceID, target.ClusterID); !usable {
			return Release{}, errConflict(reason, map[string]any{
				"release_id": current.ID, "cluster_id": target.ClusterID,
				"detail": "集群缺少可用的 API 地址或凭据",
			})
		}
	}
	changeTarget := map[string]any{
		"retry_of": current.ID, "cluster_ids": targetClusterIDs(retryable),
		"reuse_snapshot": current.SnapshotDigest,
	}
	changeID, err := s.beginChange(ctx, workspaceID, appID, current.EnvironmentID, "retry_failed", releaseID,
		actor, changeTarget, meta)
	if err != nil {
		return Release{}, err
	}
	now := s.now()
	if _, err := s.pool.Exec(ctx, `
		UPDATE releases SET state = 'deploying', finished_at = NULL, updated_at = $3
		WHERE workspace_id = $1 AND id = $2`,
		workspaceID, releaseID, now); err != nil {
		s.finishChange(ctx, changeID, "failed", map[string]any{"reason": "unavailable"})
		return Release{}, errUnavailable("")
	}
	// Failed targets return to pending with an incremented attempt count; succeeded targets are left untouched.
	for _, target := range retryable {
		if _, err := s.pool.Exec(ctx, `
			UPDATE release_targets
			SET state = 'pending', error = NULL, finished_at = NULL, attempt = attempt + 1, updated_at = $3,
			    evidence = jsonb_set(coalesce(evidence, '{}'::jsonb), '{previous_failure}',
			                         coalesce(error, '{}'::jsonb))
			WHERE workspace_id = $1 AND id = $2`,
			workspaceID, target.ID, now); err != nil {
			s.finishChange(ctx, changeID, "failed", map[string]any{"reason": "unavailable"})
			return Release{}, errUnavailable("")
		}
	}
	s.auditChange(ctx, workspaceID, "app.release.retry_failed", "release", releaseID, actor, meta, map[string]any{
		"app_id": appID, "environment_id": current.EnvironmentID,
		"snapshot_digest": current.SnapshotDigest, "cluster_ids": targetClusterIDs(retryable),
	})
	// Execute against failed targets using the original snapshot; its image, config, secrets, and scope are not re-read.
	retrySnapshot := current.Snapshot
	retrySnapshot.Targets = specsForClusters(current.Snapshot.Targets, targetClusterIDs(retryable))
	retrySnapshot.ExitedTargets = exitedSubset(current.Snapshot.ExitedTargets, targetClusterIDs(retryable))
	s.executeForTargets(ctx, workspaceID, targetRun{
		ReleaseID: releaseID, AppID: appID, EnvironmentID: current.EnvironmentID,
		Intent: current.Intent, Actor: actor, Meta: meta,
	}, retrySnapshot, changeID, targetClusterIDs(retryable))
	return s.loadRelease(ctx, workspaceID, appID, releaseID)
}

// executeForTargets runs targets for the given clusters only (retry path), leaving other target results untouched.
func (s *Service) executeForTargets(ctx context.Context, workspaceID string, run targetRun,
	snapshot Snapshot, changeID string, clusterIDs []string) {
	s.executeWithFilter(ctx, workspaceID, run, snapshot, changeID, clusterIDs)
}

type infraCluster struct {
	State     string
	Namespace string
}

func clusterUsable(state string) bool {
	return state == "ready" || state == "degraded"
}

func targetClusterIDs(targets []Target) []string {
	out := make([]string, 0, len(targets))
	for _, target := range targets {
		out = append(out, target.ClusterID)
	}
	sort.Strings(out)
	return out
}

func specsForClusters(specs []TargetSpec, clusterIDs []string) []TargetSpec {
	wanted := map[string]bool{}
	for _, clusterID := range clusterIDs {
		wanted[clusterID] = true
	}
	out := make([]TargetSpec, 0, len(clusterIDs))
	for _, spec := range specs {
		if wanted[spec.ClusterID] {
			out = append(out, spec)
		}
	}
	return out
}

func exitedSubset(exited []string, clusterIDs []string) []string {
	wanted := map[string]bool{}
	for _, clusterID := range clusterIDs {
		wanted[clusterID] = true
	}
	out := make([]string, 0, len(clusterIDs))
	for _, clusterID := range exited {
		if wanted[clusterID] {
			out = append(out, clusterID)
		}
	}
	return out
}
