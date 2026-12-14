package release

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/app"
	"github.com/podgents/podgents/server/internal/infra"
)

// CreateInput is the request to start a release or rollback.
//
// AppVersionID and AppConfigVersion must point to the same configuration
// (the config version pins the image version): a release only consumes
// successful versions and no longer resolves branches or mutable tags.
type CreateInput struct {
	EnvironmentID string `json:"environment_id"`
	AppVersionID  string `json:"app_version_id"`
	// AppConfigVersion of 0 uses the environment's latest config version.
	AppConfigVersion int `json:"app_config_version"`
	// Intent is deploy (default) or rollback; rollback requires RollbackOfReleaseID.
	Intent              string `json:"intent"`
	RollbackOfReleaseID string `json:"rollback_of_release_id"`
	HealthReceiptID     string `json:"health_receipt_id,omitempty"`
	// AcknowledgeScopeChange confirms exiting targets after a scope reduction.
	AcknowledgeScopeChange bool `json:"acknowledge_scope_change"`
	// ReplicaChoice is required when the pending edit differs from the confirmed replica baseline: config or baseline.
	ReplicaChoice string `json:"replica_choice"`
	// OverrideAppVersion allows the unified deploy flow to combine a newly built app version with the environment's current config.
	OverrideAppVersion bool `json:"override_app_version,omitempty"`

	// deployID links the release to the unified deploy that asked for it. Only the deploy bridge sets
	// it, so a deploy interrupted before its release returns still resolves what it started.
	deployID string
}

// precheck holds the collected pre-release validation results; missing items are listed at once.
type precheck struct {
	reasons     []Reason
	warnings    []Reason
	snapshot    Snapshot
	scope       infra.ScopeDeltas
	exitTargets []infra.EnvironmentCluster
	targets     []infra.EnvironmentCluster
	baseline    map[string]int
	choice      string
}

// Create starts a release (intent=deploy) or a rollback of history (intent=rollback).
//
// Failure paths leave no partial state: when precheck fails the release is
// recorded as failed with per-item reasons and no writes are made to external clusters.
func (s *Service) Create(ctx context.Context, workspaceID, appID string, in CreateInput, actor Actor,
	meta RequestMeta) (Release, error) {
	if s.apps == nil || s.infra == nil {
		return Release{}, errUnavailable("service_not_configured")
	}
	if !isUUID(appID) {
		return Release{}, errInvalid("app_id", "")
	}
	if !isUUID(in.EnvironmentID) {
		return Release{}, errInvalid("environment_id", "")
	}
	actor, err := s.ResolveActor(ctx, workspaceID, actor)
	if err != nil {
		return Release{}, err
	}
	appItem, err := s.apps.Get(ctx, workspaceID, appID)
	if err != nil {
		return Release{}, err
	}
	intent := strings.TrimSpace(in.Intent)
	if intent == "" {
		intent = "deploy"
	}
	switch intent {
	case "deploy":
		return s.createDeploy(ctx, workspaceID, appItem, in, actor, meta)
	case "rollback":
		return s.createRollback(ctx, workspaceID, appID, in, actor, meta)
	default:
		return Release{}, errInvalid("intent", "must_be_deploy_or_rollback")
	}
}

func (s *Service) createDeploy(ctx context.Context, workspaceID string, appItem app.App, in CreateInput, actor Actor,
	meta RequestMeta) (Release, error) {
	appID := appItem.ID
	var config app.ConfigView
	configVersion := in.AppConfigVersion
	if configVersion <= 0 {
		latest, err := s.apps.GetConfig(ctx, workspaceID, appID, in.EnvironmentID)
		if err != nil {
			var apiErr v1.APIError
			if in.OverrideAppVersion && errors.As(err, &apiErr) && apiErr.Code == v1.ErrNotFound {
				// First-time unified deploy before any explicit config save: initialize a clean default config snapshot.
				saved, saveErr := s.apps.SaveConfig(ctx, workspaceID, appID, in.EnvironmentID, actor.UserID,
					app.ConfigInput{AppVersionID: in.AppVersionID}, meta)
				if saveErr != nil {
					return Release{}, saveErr
				}
				config = saved
			} else {
				return Release{}, err
			}
		} else {
			config = latest
		}
	} else {
		loaded, err := s.apps.GetConfigVersion(ctx, workspaceID, appID, in.EnvironmentID, configVersion)
		if err != nil {
			return Release{}, err
		}
		config = loaded
	}

	if in.AppVersionID != "" {
		if !in.OverrideAppVersion && config.AppVersionID != "" && in.AppVersionID != config.AppVersionID {
			return Release{}, errInvalid("app_version_id", "app_version_mismatch")
		}
		if config.AppVersionID != in.AppVersionID || config.ImageDigest == "" {
			ver, err := s.apps.GetVersion(ctx, workspaceID, appID, in.AppVersionID)
			if err != nil {
				return Release{}, err
			}
			config.AppVersionID = ver.ID
			config.ImageDigest = ver.ImageDigest
			config.ImageRef = ver.ImageRef
		}
	}

	result, err := s.precheckDeploy(ctx, workspaceID, appItem, config, in)
	if err != nil {
		return Release{}, err
	}
	if len(result.reasons) > 0 {
		release, createErr := s.persistPrecheckFailure(ctx, workspaceID, appID, "deploy", actor, meta,
			result, "")
		if createErr != nil {
			return Release{}, createErr
		}
		return Release{}, precheckError("deploy", release, result)
	}
	return s.launch(ctx, workspaceID, appID, "deploy", result.snapshot, actor, meta, in.AcknowledgeScopeChange, in.deployID)
}

// DeployFromAppDeploy bridges a finished build from app_deploys into the multi-cluster release engine.
// It honors saved replica changes in pending config while preserving runtime baseline when config replicas
// did not change, and adopts previously saved scope changes without stalling after an async build.
func (s *Service) DeployFromAppDeploy(ctx context.Context, req app.DeployReleaseRequest) (app.DeployReleaseOutcome, error) {
	replicaChoice := s.deployReplicaChoice(ctx, req.WorkspaceID, req.AppID, req.EnvironmentID)
	rel, err := s.Create(ctx, req.WorkspaceID, req.AppID, CreateInput{
		EnvironmentID:          req.EnvironmentID,
		AppVersionID:           req.AppVersionID,
		Intent:                 "deploy",
		ReplicaChoice:          replicaChoice,
		AcknowledgeScopeChange: true,
		OverrideAppVersion:     true,
		deployID:               req.DeployID,
	}, Actor{
		Kind:  req.ActorKind,
		ID:    req.ActorID,
		RunID: req.ActorRunID,
	}, req.Meta)
	if err != nil {
		outcome := app.DeployReleaseOutcome{
			State: "failed",
			Error: &app.BuildFailure{Stage: "deploying", Code: apiReason(err, "release_failed"), Message: err.Error()},
		}
		var apiErr v1.APIError
		if errors.As(err, &apiErr) {
			if rid, ok := apiErr.Details["release_id"].(string); ok {
				outcome.ReleaseID = rid
			}
		}
		return outcome, err
	}
	outcome := app.DeployReleaseOutcome{
		ReleaseID: rel.ID,
		State:     rel.State,
	}
	if rel.State != "succeeded" && len(rel.Reasons) > 0 {
		outcome.Error = &app.BuildFailure{
			Stage:   "deploying",
			Code:    rel.Reasons[0].Code,
			Message: rel.Reasons[0].Detail,
		}
	}
	return outcome, nil
}

// deployReplicaChoice selects "config" when the latest saved config explicitly changed replicas
// compared to the currently effective config version, otherwise keeps the confirmed runtime "baseline".
func (s *Service) deployReplicaChoice(ctx context.Context, workspaceID, appID, environmentID string) string {
	cfg, err := s.apps.GetConfig(ctx, workspaceID, appID, environmentID)
	if err != nil || len(cfg.Effective) == 0 {
		return "config"
	}
	for _, eff := range cfg.Effective {
		if eff.ConfigVersion <= 0 {
			return "config"
		}
		if eff.ConfigVersion < cfg.ConfigVersion {
			prev, prevErr := s.apps.GetConfigVersion(ctx, workspaceID, appID, environmentID, eff.ConfigVersion)
			if prevErr == nil && prev.Replicas != cfg.Replicas {
				return "config"
			}
		}
	}
	return "baseline"
}

// WouldShrinkEffectiveScope reports whether applying clusterIDs would remove any currently active deployment target.
func (s *Service) WouldShrinkEffectiveScope(ctx context.Context, workspaceID, appID, environmentID string, clusterIDs []string) (bool, []string, error) {
	current, err := s.effectiveTargets(ctx, workspaceID, appID, environmentID)
	if err != nil {
		return false, nil, err
	}
	desired := make(map[string]bool, len(clusterIDs))
	for _, id := range clusterIDs {
		desired[id] = true
	}
	exiting := make([]string, 0)
	for clusterID := range current {
		if !desired[clusterID] {
			exiting = append(exiting, clusterID)
		}
	}
	sort.Strings(exiting)
	return len(exiting) > 0, exiting, nil
}

// ActiveAppVersionID returns the app_version_id currently running in an environment, if any.
func (s *Service) ActiveAppVersionID(ctx context.Context, workspaceID, appID, environmentID string) (string, error) {
	var versionID string
	err := s.pool.QueryRow(ctx, `
		SELECT coalesce(app_version_id::text, '')
		FROM deployment_targets
		WHERE workspace_id = $1 AND app_id = $2 AND environment_id = $3
		  AND state <> 'exited' AND app_version_id IS NOT NULL
		ORDER BY updated_at DESC
		LIMIT 1`,
		workspaceID, appID, environmentID).Scan(&versionID)
	if err == nil && versionID != "" {
		return versionID, nil
	}
	err = s.pool.QueryRow(ctx, `
		SELECT app_version_id::text
		FROM releases
		WHERE workspace_id = $1 AND app_id = $2 AND environment_id = $3
		  AND state IN ('succeeded', 'partial')
		ORDER BY created_at DESC
		LIMIT 1`,
		workspaceID, appID, environmentID).Scan(&versionID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", errUnavailable("")
	}
	return versionID, nil
}

// createRollback builds a new release from a historical release snapshot: no rebuild, no current edits.
func (s *Service) createRollback(ctx context.Context, workspaceID, appID string, in CreateInput, actor Actor,
	meta RequestMeta) (Release, error) {
	releaseID := strings.TrimSpace(in.RollbackOfReleaseID)
	if !isUUID(releaseID) {
		return Release{}, errInvalid("rollback_of_release_id", "required")
	}
	if in.HealthReceiptID != "" {
		if !isUUID(in.HealthReceiptID) {
			return Release{}, errInvalid("health_receipt_id", "invalid_uuid")
		}
		candidate, err := s.rollbackCandidate(ctx, workspaceID, appID, in.EnvironmentID, in.HealthReceiptID)
		if err != nil {
			return Release{}, err
		}
		if candidate != releaseID {
			return Release{}, errConflict("stale_receipt", nil)
		}
	}
	source, err := s.loadRelease(ctx, workspaceID, appID, releaseID)
	if err != nil {
		return Release{}, err
	}
	if source.EnvironmentID != in.EnvironmentID {
		return Release{}, errInvalid("environment_id", "release_environment_mismatch")
	}
	if source.State != "succeeded" && source.State != "partial" {
		return Release{}, errConflict("release_not_rollbackable", map[string]any{
			"state": source.State, "detail": "只能以已完成或部分成功的发布作为回滚目标",
		})
	}
	// The rollback snapshot comes entirely from the historical release: image, config, secret refs and targets are pinned to the past.
	snapshot := source.Snapshot
	snapshot.DatabaseNotice = "回滚只恢复镜像与运行配置，不逆转数据库迁移、持久数据或第三方副作用（DP-07）"
	result, err := s.precheckRollback(ctx, workspaceID, appID, in.EnvironmentID, snapshot, in)
	if err != nil {
		return Release{}, err
	}
	if len(result.reasons) > 0 {
		release, createErr := s.persistPrecheckFailure(ctx, workspaceID, appID, "rollback", actor, meta,
			result, source.ID)
		if createErr != nil {
			return Release{}, createErr
		}
		return Release{}, blockingError("rollback", release, result)
	}
	return s.launchWithSource(ctx, workspaceID, appID, "rollback", result.snapshot, actor, meta,
		in.AcknowledgeScopeChange, source.ID, "", "", in.HealthReceiptID)
}

// precheckDeploy collects all gaps for a release: image, config, secrets, targets, scope changes and replica differences.
func (s *Service) precheckDeploy(ctx context.Context, workspaceID string, appItem app.App, config app.ConfigView,
	in CreateInput) (precheck, error) {
	appID := appItem.ID
	serviceName := appItem.ServiceName
	if serviceName == "" {
		serviceName = app.DeriveServiceName(appItem.Name, appID)
	}
	workloadKind := config.WorkloadKind
	if workloadKind == "" {
		workloadKind = appItem.WorkloadKind
	}
	if workloadKind == "" {
		workloadKind = app.WorkloadKindDeployment
	}
	result := precheck{baseline: map[string]int{}, targets: nil, exitTargets: nil}
	snapshot := Snapshot{
		AppID: appID, EnvironmentID: in.EnvironmentID,
		AppVersionID: config.AppVersionID, ImageRef: config.ImageRef, ImageDigest: config.ImageDigest,
		ConfigVersion: config.ConfigVersion,
		Config: SnapshotSpec{
			ServicePort: config.ServicePort, ServiceName: serviceName, WorkloadKind: workloadKind,
			RegistryConnectionID: app.PrimaryRegistryConnectionID(appItem),
			Command:              config.Command, Args: config.Args,
			PreDeployCommand: config.PreDeployCommand,
			Resources:        config.Resources, HealthCheck: config.HealthCheck,
			Env: config.Env, Replicas: config.Replicas,
			Ports: config.Ports, Cluster: config.Cluster, Volumes: config.Volumes,
			Components: config.Components, ServiceLinks: config.ServiceLinks,
		},
		SecretBindings: append([]app.SecretRef{}, config.Secrets...),
		SecretRefs:     secretRefStrings(app.AllSecretRefs(config.Secrets, config.Components)),
		ReplicaChoice:  "config",
	}
	if strings.TrimSpace(config.AppVersionID) == "" {
		result.reasons = append(result.reasons, Reason{
			Code: "app_version_required", Field: "app_version_id",
			Detail: "配置版本未绑定应用版本；请先构建应用版本或通过 --version 指定",
		})
	} else if strings.TrimSpace(config.ImageDigest) == "" || !strings.Contains(config.ImageRef, "@sha256:") {
		// The image must be pinned to an immutable content digest so mutable tags cannot yield different content per target.
		result.reasons = append(result.reasons, Reason{
			Code: "image_not_pinned", Field: "app_version_id",
			Detail: "镜像版本没有固定 digest；请先用该版本完成构建/解析",
		})
	}
	if strings.TrimSpace(in.AppVersionID) == "" {
		// Use the image version from the config version; an explicit value was already checked in Create.
		in.AppVersionID = config.AppVersionID
	}

	environment, err := s.infra.GetEnvironment(ctx, workspaceID, in.EnvironmentID)
	if err != nil {
		return precheck{}, err
	}
	mapped := map[string]infra.EnvironmentCluster{}
	for _, item := range environment.Clusters {
		if item.State == "active" {
			mapped[item.ClusterID] = item
		}
	}
	desired := config.ClusterIDs
	if len(desired) == 0 {
		desired = environment.ClusterIDs
	}
	if len(desired) == 0 {
		result.reasons = append(result.reasons, Reason{
			Code: "no_deploy_target", Field: "cluster_ids",
			Detail: "应用环境没有部署目标；先保存部署范围或给环境映射集群",
		})
	}
	desiredSet := map[string]bool{}
	for _, clusterID := range desired {
		desiredSet[clusterID] = true
	}
	current, err := s.effectiveTargets(ctx, workspaceID, appID, in.EnvironmentID)
	if err != nil {
		return precheck{}, err
	}
	baseline, err := s.replicaBaselines(ctx, workspaceID, appID, in.EnvironmentID)
	if err != nil {
		return precheck{}, err
	}
	result.baseline = baseline

	choice := strings.TrimSpace(in.ReplicaChoice)
	switch choice {
	case "", "config", "baseline":
	default:
		result.reasons = append(result.reasons, Reason{
			Code: "replica_choice_invalid", Field: "replica_choice", Detail: "只能为 config 或 baseline",
		})
		choice = ""
	}
	// Replica diff: when the pending edit differs from the confirmed baseline, do not choose silently.
	replicaDiff := make([]map[string]any, 0)
	specs := make([]TargetSpec, 0, len(desired))
	for _, clusterID := range desired {
		replicas := config.Replicas
		base, hasBase := baseline[clusterID]
		if hasBase && base != config.Replicas {
			replicaDiff = append(replicaDiff, map[string]any{
				"cluster_id": clusterID, "baseline": base, "config": config.Replicas,
			})
			if choice == "" || choice == "baseline" {
				replicas = base
			}
		}
		specs = append(specs, TargetSpec{ClusterID: clusterID, Replicas: replicas})
	}
	if len(replicaDiff) > 0 && choice == "" {
		result.reasons = append(result.reasons, Reason{
			Code: "replica_choice_required", Field: "replica_choice",
			Detail: "已确认副本基线与待部署编辑的副本数不同；请显式选择 config 或 baseline",
		})
	}
	if choice == "baseline" {
		snapshot.ReplicaChoice = "baseline"
	}
	if len(replicaDiff) > 0 {
		snapshot.ReplicaBaseline = baseline
	}
	for _, spec := range specs {
		if spec.Replicas == 0 {
			result.warnings = append(result.warnings, Reason{
				Code: "zero_replicas_downtime", Target: spec.ClusterID,
				Detail: "副本数为 0 表示停服：该集群不会有实例，入口也不会有就绪后端",
			})
		}
	}

	// Target availability: missing mappings, detached clusters, missing credentials and non-deployable states are all listed.
	for _, clusterID := range desired {
		mapping, ok := mapped[clusterID]
		if !ok {
			result.reasons = append(result.reasons, Reason{
				Code: "target_not_found", Target: clusterID,
				Detail: "目标集群不在该环境的映射中（可能已移除映射或环境已变更）",
			})
			continue
		}
		if !clusterUsable(mapping.ClusterState) {
			result.reasons = append(result.reasons, Reason{
				Code: "cluster_not_deployable", Target: clusterID,
				Detail: "集群当前状态为 " + mapping.ClusterState + "，只有 ready/degraded 可作为发布目标",
			})
			continue
		}
		usable, reason := s.clusterEndpointAvailable(ctx, workspaceID, clusterID)
		if !usable {
			result.reasons = append(result.reasons, Reason{
				Code: reason, Target: clusterID, Detail: "集群缺少可用的 API 地址或凭据，无法执行部署",
			})
			continue
		}
		result.targets = append(result.targets, mapping)
	}

	// Exit targets: when the saved scope shrank but was not applied, the release must be explicitly confirmed.
	exitSet := map[string]bool{}
	for clusterID := range current {
		if !desiredSet[clusterID] {
			exitSet[clusterID] = true
			if mapping, ok := mapped[clusterID]; ok {
				result.exitTargets = append(result.exitTargets, mapping)
			}
		}
	}
	add := []string{}
	for _, clusterID := range desired {
		if !current[clusterID] {
			add = append(add, clusterID)
		}
	}
	exit := make([]string, 0, len(exitSet))
	for clusterID := range exitSet {
		exit = append(exit, clusterID)
	}
	sort.Strings(exit)
	sort.Strings(add)
	result.scope = infra.ScopeDeltas{Add: add, Exit: exit}
	if len(add) == 0 && len(exit) == 0 {
		result.scope.Detail = "目标未变化"
	} else {
		result.scope.Detail = "部署时按保存范围执行：新增目标部署，退出目标只下线本应用环境的负载与入口后端"
	}
	if len(exit) > 0 && !in.AcknowledgeScopeChange {
		result.reasons = append(result.reasons, Reason{
			Code: "scope_change_acknowledgement_required", Field: "acknowledge_scope_change",
			Detail: "保存范围已缩小；确认后将下线退出目标上的本应用环境负载与入口后端",
		})
	}

	// Historical secret refs must be exactly available: if not, block explicitly rather than falling back to current values.
	if missing := s.apps.AllSecretRefsAvailable(ctx, workspaceID, appID, in.EnvironmentID, config.Secrets, config.Components); len(missing) > 0 {
		for _, key := range missing {
			result.reasons = append(result.reasons, Reason{
				Code: "secret_ref_unavailable", Target: key,
				Detail: "历史敏感引用已不可用；请重新保存该秘密并生成新配置版本",
			})
		}
	}
	if regErr := s.precheckRegistryAuths(ctx, workspaceID, snapshot.Config); regErr != nil {
		result.reasons = append(result.reasons, *regErr)
	}

	snapshot.Targets = specs
	snapshot.ExitedTargets = exit
	snapshot.Scope = result.scope
	snapshot.SnapshotDigest = app.SnapshotDigest(appID, in.EnvironmentID, snapshot.AppVersionID,
		snapshot.ConfigVersion, snapshot.ImageDigest, app.AllSecretRefs(snapshot.SecretBindings, snapshot.Config.Components), desired)
	result.snapshot = snapshot
	result.choice = choice
	return result, nil
}

// precheckRollback checks whether a historical snapshot can still run: secret versions, targets and scope changes.
func (s *Service) precheckRollback(ctx context.Context, workspaceID, appID, environmentID string,
	snapshot Snapshot, in CreateInput) (precheck, error) {
	result := precheck{baseline: map[string]int{}, snapshot: snapshot}
	environment, err := s.infra.GetEnvironment(ctx, workspaceID, environmentID)
	if err != nil {
		return precheck{}, err
	}
	mapped := map[string]infra.EnvironmentCluster{}
	for _, item := range environment.Clusters {
		if item.State == "active" {
			mapped[item.ClusterID] = item
		}
	}
	current, err := s.effectiveTargets(ctx, workspaceID, appID, environmentID)
	if err != nil {
		return precheck{}, err
	}
	desiredSet := map[string]bool{}
	for _, spec := range snapshot.Targets {
		desiredSet[spec.ClusterID] = true
		target, ok := mapped[spec.ClusterID]
		if !ok {
			result.reasons = append(result.reasons, Reason{
				Code: "target_gone", Target: spec.ClusterID,
				Detail: "历史快照中的目标集群已不在该环境映射中，无法回滚到该目标",
			})
			continue
		}
		if !clusterUsable(target.ClusterState) {
			result.reasons = append(result.reasons, Reason{
				Code: "cluster_not_deployable", Target: spec.ClusterID,
				Detail: "集群当前状态为 " + target.ClusterState,
			})
			continue
		}
		usable, reason := s.clusterEndpointAvailable(ctx, workspaceID, spec.ClusterID)
		if !usable {
			result.reasons = append(result.reasons, Reason{
				Code: reason, Target: spec.ClusterID, Detail: "集群缺少可用的 API 地址或凭据",
			})
			continue
		}
		result.targets = append(result.targets, target)
	}
	if len(snapshot.Targets) == 0 {
		result.reasons = append(result.reasons, Reason{
			Code: "no_deploy_target", Detail: "历史发布没有目标集群，无法回滚",
		})
	}
	if missing := s.apps.AllSecretRefsAvailable(ctx, workspaceID, appID, environmentID, snapshot.SecretBindings, snapshot.Config.Components); len(missing) > 0 {
		for _, key := range missing {
			result.reasons = append(result.reasons, Reason{
				Code: "secret_ref_unavailable", Target: key,
				Detail: "历史敏感引用已撤销或不可读；不会套用当前秘密，请显式更换秘密后重新发布",
			})
		}
	}
	if regErr := s.precheckRegistryAuths(ctx, workspaceID, snapshot.Config); regErr != nil {
		result.reasons = append(result.reasons, *regErr)
	}
	add := []string{}
	exit := []string{}
	for _, spec := range snapshot.Targets {
		if !current[spec.ClusterID] {
			add = append(add, spec.ClusterID)
		}
	}
	for clusterID := range current {
		if !desiredSet[clusterID] {
			exit = append(exit, clusterID)
		}
	}
	sort.Strings(add)
	sort.Strings(exit)
	result.scope = infra.ScopeDeltas{Add: add, Exit: exit}
	if len(add) > 0 || len(exit) > 0 {
		result.scope.Detail = "回滚会改变目标集合：新增目标重新部署，退出目标下线本应用环境负载与入口后端"
	} else {
		result.scope.Detail = "目标未变化"
	}
	if len(exit) > 0 && !in.AcknowledgeScopeChange {
		result.reasons = append(result.reasons, Reason{
			Code: "scope_change_acknowledgement_required", Field: "acknowledge_scope_change",
			Detail: "回滚会把当前范围内多出的目标收口下线；确认后执行",
		})
	}
	snapshot.ExitedTargets = exit
	snapshot.Scope = result.scope
	snapshot.ReplicaChoice = "snapshot"
	snapshot.SnapshotDigest = app.SnapshotDigest(appID, environmentID, snapshot.AppVersionID,
		snapshot.ConfigVersion, snapshot.ImageDigest, app.AllSecretRefs(snapshot.SecretBindings, snapshot.Config.Components), clusterIDsOf(snapshot.Targets))
	result.snapshot = snapshot
	return result, nil
}

// launch creates a new release (normal deploy).
func (s *Service) launch(ctx context.Context, workspaceID, appID, intent string, snapshot Snapshot,
	actor Actor, meta RequestMeta, acknowledge bool, deployOf string) (Release, error) {
	return s.launchWithSource(ctx, workspaceID, appID, intent, snapshot, actor, meta, acknowledge, "", "", deployOf, "")
}

// launchWithSource persists the release and per-target rows, then executes targets serially.
func (s *Service) launchWithSource(ctx context.Context, workspaceID, appID, intent string, snapshot Snapshot,
	actor Actor, meta RequestMeta, acknowledge bool, rollbackOf, retryOf, deployOf, healthID string) (Release, error) {
	releaseID := s.newID()
	now := s.now()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Release{}, errUnavailable("")
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `
		INSERT INTO releases (id, workspace_id, app_id, environment_id, intent, state, app_version_id,
		                      config_version, image_ref, image_digest, snapshot, snapshot_digest,
		                      rollback_of_release_id, retry_of_release_id, deploy_id, actor_kind, actor_id,
		                      agent_run_id, trace_id, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,'created',NULLIF($6,'')::uuid,$7,$8,$9,$10,$11,
		        NULLIF($12,'')::uuid, NULLIF($13,'')::uuid, NULLIF($14,'')::uuid, $15,$16,NULLIF($17,'')::uuid,$18,$19,$19)`,
		releaseID, workspaceID, appID, snapshot.EnvironmentID, intent, snapshot.AppVersionID,
		snapshot.ConfigVersion, snapshot.ImageRef, snapshot.ImageDigest, marshaled(snapshot),
		snapshot.SnapshotDigest, rollbackOf, retryOf, deployOf, actor.Kind, actor.ID, actor.RunID,
		traceOr(meta.TraceID, meta.RequestID), now); err != nil {
		return Release{}, errUnavailable("")
	}
	for _, spec := range snapshot.Targets {
		if err := insertTarget(ctx, tx, workspaceID, releaseID, appID, snapshot.EnvironmentID,
			spec.ClusterID, "", spec.Replicas, now); err != nil {
			return Release{}, err
		}
	}
	for _, clusterID := range snapshot.ExitedTargets {
		if err := insertTarget(ctx, tx, workspaceID, releaseID, appID, snapshot.EnvironmentID,
			clusterID, "exit", 0, now); err != nil {
			return Release{}, err
		}
	}
	scopeTargets := make([]string, 0, len(snapshot.Targets))
	for _, spec := range snapshot.Targets {
		scopeTargets = append(scopeTargets, spec.ClusterID)
	}
	changeTarget := map[string]any{
		"cluster_ids": scopeTargets, "exited_cluster_ids": snapshot.ExitedTargets,
		"replica_choice": snapshot.ReplicaChoice, "replica_baseline": snapshot.ReplicaBaseline,
		"replicas": replicasByCluster(snapshot.Targets), "scope": snapshot.Scope,
		"acknowledge_scope_change": acknowledge,
	}
	// app_env_changes.kind is the change type (release/rollback/...); intent is the release intent (deploy/rollback).
	changeKind := "release"
	if intent == "rollback" {
		changeKind = "rollback"
	}
	var changeID string
	if healthID != "" {
		// Claim the slot and validate the receipt before publishing any retryable targets.
		// On conflict the entire transaction, including the release, is rolled back.
		changeID = s.newID()
		if err := s.insertChange(ctx, tx, changeID, workspaceID, appID, snapshot.EnvironmentID, changeKind, releaseID, actor, changeTarget, meta); err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "23505" {
				return Release{}, v1.NewAPIError(v1.ErrOperationInFlight, map[string]any{"reason": "change_in_flight"})
			}
			return Release{}, errUnavailable("")
		}
		current, err := currentChange(ctx, tx, healthID, changeID)
		if err != nil {
			return Release{}, errUnavailable("")
		}
		if !current {
			return Release{}, errConflict("stale_receipt", nil)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return Release{}, errUnavailable("")
	}
	if changeID == "" {
		changeID, err = s.beginChange(ctx, workspaceID, appID, snapshot.EnvironmentID, changeKind, releaseID, actor, changeTarget, meta)
		if err != nil {
			// In-flight change conflict: do not start the release; record it as failed with reasons so it doesn't look running.
			if markErr := s.markReleaseFailed(ctx, workspaceID, releaseID, []Reason{{
				Code:   "operation_in_progress",
				Detail: "同一应用环境已有在途变更，本次发布未执行",
			}}); markErr != nil {
				return Release{}, markErr
			}
			s.auditChange(ctx, workspaceID, "app.release.blocked", "release", releaseID, actor, meta, map[string]any{
				"app_id": appID, "environment_id": snapshot.EnvironmentID, "reason": "operation_in_progress",
			})
			return Release{}, err
		}
	}
	s.emit(ctx, v1.EventEnvelope{
		WorkspaceID: workspaceID, Type: v1.EventReleaseCreated,
		Subject:   v1.Subject{ReleaseID: releaseID, AppID: appID},
		Causality: v1.Causality{TraceID: traceOr(meta.TraceID, meta.RequestID), CorrelationID: releaseID},
		Payload: mustPayload(v1.ReleaseCreatedPayload{
			AppID: appID, EnvironmentID: snapshot.EnvironmentID, AppVersionID: snapshot.AppVersionID,
			AppConfigVersion: int64(snapshot.ConfigVersion), TargetIDs: targetIDsOf(snapshot),
			Intent: intent, SnapshotDigest: snapshot.SnapshotDigest,
		}),
	})
	s.emit(ctx, v1.EventEnvelope{
		WorkspaceID: workspaceID, Type: v1.EventReleasePrecheckDone,
		Subject:   v1.Subject{ReleaseID: releaseID, AppID: appID},
		Causality: v1.Causality{TraceID: traceOr(meta.TraceID, meta.RequestID), CorrelationID: releaseID},
		Payload:   mustPayload(v1.ReleasePrecheckDonePayload{OK: true}),
	})
	s.auditChange(ctx, workspaceID, "app.release."+intent, "release", releaseID, actor, meta, map[string]any{
		"app_id": appID, "environment_id": snapshot.EnvironmentID,
		"app_version_id": snapshot.AppVersionID, "config_version": snapshot.ConfigVersion,
		"snapshot_digest": snapshot.SnapshotDigest, "targets": scopeTargets,
		"exited_targets": snapshot.ExitedTargets, "replica_choice": snapshot.ReplicaChoice,
		"rollback_of": rollbackOf, "retry_of": retryOf,
	})
	s.execute(ctx, workspaceID, targetRun{
		ReleaseID: releaseID, AppID: appID, EnvironmentID: snapshot.EnvironmentID,
		Intent: intent, Actor: actor, Meta: meta,
	}, snapshot, changeID)
	return s.loadRelease(ctx, workspaceID, appID, releaseID)
}

// precheckRegistryAuths validates primary and component registry connections before launching a release.
func (s *Service) precheckRegistryAuths(ctx context.Context, workspaceID string, spec SnapshotSpec) *Reason {
	connIDs := make([]string, 0, 1+len(spec.Components))
	if id := strings.TrimSpace(spec.RegistryConnectionID); id != "" {
		connIDs = append(connIDs, id)
	}
	for _, comp := range spec.Components {
		if id := strings.TrimSpace(comp.RegistryConnectionID); id != "" {
			connIDs = append(connIDs, id)
		}
	}
	if len(connIDs) == 0 {
		return nil
	}
	if _, err := s.apps.RegistryPullAuths(ctx, workspaceID, connIDs); err != nil {
		return &Reason{
			Code:   apiReason(err, "registry_credential_unavailable"),
			Field:  "registry_connection_id",
			Detail: "镜像仓库凭据不可用：" + err.Error(),
		}
	}
	return nil
}

func insertTarget(ctx context.Context, tx pgx.Tx, workspaceID, releaseID, appID, environmentID,
	clusterID, action string, replicas int, now time.Time) error {
	workload := map[string]any{}
	if action == "exit" {
		workload["action"] = "exit"
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO release_targets (workspace_id, release_id, app_id, environment_id, cluster_id,
		                             namespace, state, replicas, workload, updated_at)
		VALUES ($1,$2,$3,$4,$5,'',$6,$7,$8,$9)`,
		workspaceID, releaseID, appID, environmentID, clusterID, "pending", replicas,
		marshaled(workload), now); err != nil {
		return errUnavailable("")
	}
	return nil
}

// markReleaseFailed finalizes the release as failed, keeping reasons and performing no external actions.
func (s *Service) markReleaseFailed(ctx context.Context, workspaceID, releaseID string, reasons []Reason) error {
	now := s.now()
	if _, err := s.pool.Exec(ctx, `
		UPDATE releases SET state = 'failed', reasons = $2, finished_at = $3, updated_at = $3
		WHERE id = $1 AND state IN ('created', 'deploying')`,
		releaseID, marshaled(reasons), now); err != nil {
		return errUnavailable("")
	}
	// Targets never ran: they cannot stay pending forever, so finalize them as failed with the same reason.
	detail, code := "", "release_failed"
	if len(reasons) > 0 {
		detail = reasons[0].Detail
		code = firstNonEmpty(reasons[0].Code, code)
	}
	if _, err := s.pool.Exec(ctx, `
		UPDATE release_targets
		SET state = 'failed', detail = $2, error = $3, finished_at = $4, updated_at = $4
		WHERE workspace_id = $5 AND release_id = $1 AND state = 'pending'`,
		releaseID, detail,
		marshaled(&Failure{Stage: "preparing", Code: code, Message: detail, At: now}),
		now, workspaceID); err != nil {
		return errUnavailable("")
	}
	return nil
}

// persistPrecheckFailure records a release that failed precheck: state failed, per-item reasons kept, no external actions.
func (s *Service) persistPrecheckFailure(ctx context.Context, workspaceID, appID, intent string,
	actor Actor, meta RequestMeta, result precheck, rollbackOf string) (Release, error) {
	releaseID := s.newID()
	now := s.now()
	snapshot := result.snapshot
	reasons := append([]Reason{}, result.reasons...)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Release{}, errUnavailable("")
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `
		INSERT INTO releases (id, workspace_id, app_id, environment_id, intent, state, app_version_id,
		                      config_version, image_ref, image_digest, snapshot, snapshot_digest,
		                      rollback_of_release_id, reasons, actor_kind, actor_id, agent_run_id,
		                      trace_id, created_at, updated_at, finished_at)
		VALUES ($1,$2,$3,$4,$5,'failed',NULLIF($6,'')::uuid,$7,$8,$9,$10,$11,NULLIF($12,'')::uuid,$13,$14,$15,
		        NULLIF($16,'')::uuid,$17,$18,$18,$18)`,
		releaseID, workspaceID, appID, snapshot.EnvironmentID, intent, snapshot.AppVersionID,
		snapshot.ConfigVersion, snapshot.ImageRef, snapshot.ImageDigest, marshaled(snapshot),
		snapshot.SnapshotDigest, rollbackOf, marshaled(reasons), actor.Kind, actor.ID, actor.RunID,
		traceOr(meta.TraceID, meta.RequestID), now); err != nil {
		return Release{}, errUnavailable("")
	}
	if err := tx.Commit(ctx); err != nil {
		return Release{}, errUnavailable("")
	}
	s.emit(ctx, v1.EventEnvelope{
		WorkspaceID: workspaceID, Type: v1.EventReleasePrecheckDone,
		Subject:   v1.Subject{ReleaseID: releaseID, AppID: appID},
		Causality: v1.Causality{TraceID: traceOr(meta.TraceID, meta.RequestID), CorrelationID: releaseID},
		Payload:   mustPayload(v1.ReleasePrecheckDonePayload{OK: false, Reasons: reasonCodes(result.reasons)}),
	})
	s.emit(ctx, v1.EventEnvelope{
		WorkspaceID: workspaceID, Type: v1.EventReleaseFinished,
		Subject:   v1.Subject{ReleaseID: releaseID, AppID: appID},
		Causality: v1.Causality{TraceID: traceOr(meta.TraceID, meta.RequestID), CorrelationID: releaseID},
		Payload: mustPayload(v1.ReleaseFinishedPayload{
			State: v1.ReleaseFailed, Reasons: reasonCodes(result.reasons),
		}),
	})
	s.auditChange(ctx, workspaceID, "app.release.precheck_failed", "release", releaseID, actor, meta, map[string]any{
		"app_id": appID, "environment_id": snapshot.EnvironmentID, "intent": intent,
		"reasons": reasonCodes(result.reasons),
	})
	return s.loadRelease(ctx, workspaceID, appID, releaseID)
}

func reasonCodes(reasons []Reason) []v1.ErrorCode {
	out := make([]v1.ErrorCode, 0, len(reasons))
	for _, reason := range reasons {
		out = append(out, v1.ErrorCode(reason.Code))
	}
	return out
}

// precheckError is the precheck failure response for a normal deploy: 422 precheck_failed with all gaps listed.
func precheckError(intent string, release Release, result precheck) error {
	return v1.NewAPIError(v1.ErrPrecheckFailed, map[string]any{
		"release_id": release.ID, "intent": intent, "reasons": result.reasons,
		"warnings": result.warnings, "scope": result.scope,
		"acknowledge_scope_change_required": len(result.scope.Exit) > 0,
		"replica_choice_required":           hasReason(result.reasons, "replica_choice_required"),
		"detail":                            "预校验未通过：本次发布没有对任何集群执行变更",
	})
}

// blockingError is the blocking response for rollback: secret/target issues use their stable codes, others are precheck_failed.
func blockingError(intent string, release Release, result precheck) error {
	for _, reason := range result.reasons {
		switch reason.Code {
		case "secret_ref_unavailable":
			return v1.NewAPIError(v1.ErrSecretRefUnavailable, map[string]any{
				"release_id": release.ID, "key": reason.Target, "reasons": result.reasons,
				"detail": "历史敏感引用已不可用，回滚不会套用当前秘密",
			})
		case "target_gone":
			return v1.NewAPIError(v1.ErrTargetGone, map[string]any{
				"release_id": release.ID, "cluster_id": reason.Target, "reasons": result.reasons,
				"detail": "历史目标集群已不存在，无法回滚到该目标",
			})
		}
	}
	return precheckError(intent, release, result)
}

func hasReason(reasons []Reason, code string) bool {
	for _, reason := range reasons {
		if reason.Code == code {
			return true
		}
	}
	return false
}

func secretRefStrings(refs []app.SecretRef) []string {
	out := make([]string, 0, len(refs))
	for _, ref := range refs {
		out = append(out, ref.Key+"@"+fmt.Sprint(ref.SecretVersion))
	}
	sort.Strings(out)
	return out
}

func clusterIDsOf(specs []TargetSpec) []string {
	out := make([]string, 0, len(specs))
	for _, spec := range specs {
		out = append(out, spec.ClusterID)
	}
	return out
}

func targetIDsOf(snapshot Snapshot) []string {
	out := make([]string, 0, len(snapshot.Targets)+len(snapshot.ExitedTargets))
	out = append(out, clusterIDsOf(snapshot.Targets)...)
	out = append(out, snapshot.ExitedTargets...)
	return out
}

func replicasByCluster(specs []TargetSpec) map[string]int {
	out := make(map[string]int, len(specs))
	for _, spec := range specs {
		out[spec.ClusterID] = spec.Replicas
	}
	return out
}

// effectiveTargets returns the currently effective (non-exited) target set.
func (s *Service) effectiveTargets(ctx context.Context, workspaceID, appID, environmentID string) (map[string]bool, error) {
	items, err := s.infra.ListDeploymentTargets(ctx, workspaceID, environmentID)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, item := range items {
		if item.AppID != appID || item.State == "exited" {
			continue
		}
		out[item.ClusterID] = true
	}
	return out, nil
}

// replicaBaselines returns the confirmed replica baseline per cluster.
func (s *Service) replicaBaselines(ctx context.Context, workspaceID, appID, environmentID string) (map[string]int, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT cluster_id::text, replicas FROM app_env_replica_baselines
		WHERE workspace_id = $1 AND app_id = $2 AND environment_id = $3`,
		workspaceID, appID, environmentID)
	if err != nil {
		return nil, errUnavailable("")
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var clusterID string
		var replicas int
		if err := rows.Scan(&clusterID, &replicas); err != nil {
			return nil, errUnavailable("")
		}
		out[clusterID] = replicas
	}
	if err := rows.Err(); err != nil {
		return nil, errUnavailable("")
	}
	return out, nil
}

// clusterEndpointAvailable reports whether the target cluster still has usable credentials; unverifiable counts as undeployable.
func (s *Service) clusterEndpointAvailable(ctx context.Context, workspaceID, clusterID string) (bool, string) {
	var apiServer string
	var credentialID *string
	var detached, destroyed *string
	err := s.pool.QueryRow(ctx, `
		SELECT api_server, credential_secret_id, detached_at::text, destroyed_at::text
		FROM clusters WHERE workspace_id = $1 AND id = $2`,
		workspaceID, clusterID).Scan(&apiServer, &credentialID, &detached, &destroyed)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, "target_not_found"
	}
	if err != nil {
		return false, "unavailable"
	}
	if detached != nil {
		return false, "cluster_detached"
	}
	if destroyed != nil {
		return false, "cluster_destroyed"
	}
	if strings.TrimSpace(apiServer) == "" || credentialID == nil {
		return false, "cluster_credential_missing"
	}
	return true, ""
}
