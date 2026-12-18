package release

import (
	"context"
	"sort"
	"strings"

	"github.com/podgents/podgents/server/internal/app"
	"github.com/podgents/podgents/server/internal/infra"
)

// precheck holds the collected pre-release validation results and computed snapshot.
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

// precheckDeploy validates image pinning, targets, scope changes, replica choices, secrets, and registries.
func (s *Service) precheckDeploy(ctx context.Context, workspaceID string, appItem app.App, config app.ConfigView,
	in CreateInput) (precheck, error) {
	appID := appItem.ID
	serviceName := firstNonEmpty(appItem.ServiceName, app.DeriveServiceName(appItem.Name, appID))
	workloadKind := firstNonEmpty(config.WorkloadKind, appItem.WorkloadKind, app.WorkloadKindDeployment)
	result := precheck{baseline: map[string]int{}}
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
		result.reasons = append(result.reasons, Reason{
			Code: "image_not_pinned", Field: "app_version_id",
			Detail: "镜像版本没有固定 digest；请先用该版本完成构建/解析",
		})
	}

	environment, err := s.infra.GetEnvironment(ctx, workspaceID, in.EnvironmentID)
	if err != nil {
		return precheck{}, err
	}
	mapped := activeClusterMap(environment.Clusters)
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
	desiredSet := stringSet(desired)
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
	specs, hasDiff := resolveDeployTargetSpecs(desired, config.Replicas, baseline, choice)
	if hasDiff && choice == "" {
		result.reasons = append(result.reasons, Reason{
			Code: "replica_choice_required", Field: "replica_choice",
			Detail: "已确认副本基线与待部署编辑的副本数不同；请显式选择 config 或 baseline",
		})
	}
	if choice == "baseline" {
		snapshot.ReplicaChoice = "baseline"
	}
	if hasDiff {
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

	s.validateTargetClusters(ctx, workspaceID, desired, mapped, &result, false)

	add, exit := computeScopeChanges(desired, desiredSet, current)
	for _, clusterID := range exit {
		if mapping, ok := mapped[clusterID]; ok {
			result.exitTargets = append(result.exitTargets, mapping)
		}
	}
	result.scope = infra.ScopeDeltas{Add: add, Exit: exit, Detail: "目标未变化"}
	if len(add) > 0 || len(exit) > 0 {
		result.scope.Detail = "部署时按保存范围执行：新增目标部署，退出目标只下线本应用环境的负载与入口后端"
	}
	if len(exit) > 0 && !in.AcknowledgeScopeChange {
		result.reasons = append(result.reasons, Reason{
			Code: "scope_change_acknowledgement_required", Field: "acknowledge_scope_change",
			Detail: "保存范围已缩小；确认后将下线退出目标上的本应用环境负载与入口后端",
		})
	}

	s.validateSecretsAndRegistries(ctx, workspaceID, appID, in.EnvironmentID, config.Secrets, snapshot.Config,
		"历史敏感引用已不可用；请重新保存该秘密并生成新配置版本", &result)

	snapshot.Targets = specs
	snapshot.ExitedTargets = exit
	snapshot.Scope = result.scope
	snapshot.SnapshotDigest = app.SnapshotDigest(appID, in.EnvironmentID, snapshot.AppVersionID,
		snapshot.ConfigVersion, snapshot.ImageDigest, app.AllSecretRefs(snapshot.SecretBindings, snapshot.Config.Components), desired)
	result.snapshot = snapshot
	result.choice = choice
	return result, nil
}

// precheckRollback validates whether a historical snapshot can still run against current environment targets and secrets.
func (s *Service) precheckRollback(ctx context.Context, workspaceID, appID, environmentID string,
	snapshot Snapshot, in CreateInput) (precheck, error) {
	result := precheck{baseline: map[string]int{}, snapshot: snapshot}
	environment, err := s.infra.GetEnvironment(ctx, workspaceID, environmentID)
	if err != nil {
		return precheck{}, err
	}
	mapped := activeClusterMap(environment.Clusters)
	current, err := s.effectiveTargets(ctx, workspaceID, appID, environmentID)
	if err != nil {
		return precheck{}, err
	}
	desired := clusterIDsOf(snapshot.Targets)
	desiredSet := stringSet(desired)

	s.validateTargetClusters(ctx, workspaceID, desired, mapped, &result, true)
	if len(snapshot.Targets) == 0 {
		result.reasons = append(result.reasons, Reason{
			Code: "no_deploy_target", Detail: "历史发布没有目标集群，无法回滚",
		})
	}
	s.validateSecretsAndRegistries(ctx, workspaceID, appID, environmentID, snapshot.SecretBindings, snapshot.Config,
		"历史敏感引用已撤销或不可读；不会套用当前秘密，请显式更换秘密后重新发布", &result)

	add, exit := computeScopeChanges(desired, desiredSet, current)
	result.scope = infra.ScopeDeltas{Add: add, Exit: exit, Detail: "目标未变化"}
	if len(add) > 0 || len(exit) > 0 {
		result.scope.Detail = "回滚会改变目标集合：新增目标重新部署，退出目标下线本应用环境负载与入口后端"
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
		snapshot.ConfigVersion, snapshot.ImageDigest, app.AllSecretRefs(snapshot.SecretBindings, snapshot.Config.Components), desired)
	result.snapshot = snapshot
	return result, nil
}

func (s *Service) validateTargetClusters(ctx context.Context, workspaceID string, desired []string,
	mapped map[string]infra.EnvironmentCluster, result *precheck, rollback bool) {
	endpointReasons := s.clusterEndpointReasons(ctx, workspaceID, desired)
	for _, clusterID := range desired {
		mapping, ok := mapped[clusterID]
		if !ok {
			if rollback {
				result.reasons = append(result.reasons, Reason{
					Code: "target_gone", Target: clusterID,
					Detail: "历史快照中的目标集群已不在该环境映射中，无法回滚到该目标",
				})
			} else {
				result.reasons = append(result.reasons, Reason{
					Code: "target_not_found", Target: clusterID,
					Detail: "目标集群不在该环境的映射中（可能已移除映射或环境已变更）",
				})
			}
			continue
		}
		if !clusterUsable(mapping.ClusterState) {
			detail := "集群当前状态为 " + mapping.ClusterState
			if !rollback {
				detail += "，只有 ready/degraded 可作为发布目标"
			}
			result.reasons = append(result.reasons, Reason{
				Code: "cluster_not_deployable", Target: clusterID, Detail: detail,
			})
			continue
		}
		if reason := endpointReasons[clusterID]; reason != "" {
			detail := "集群缺少可用的 API 地址或凭据"
			if !rollback {
				detail += "，无法执行部署"
			}
			result.reasons = append(result.reasons, Reason{
				Code: reason, Target: clusterID, Detail: detail,
			})
			continue
		}
		result.targets = append(result.targets, mapping)
	}
}

func (s *Service) validateSecretsAndRegistries(ctx context.Context, workspaceID, appID, environmentID string,
	secrets []app.SecretRef, spec SnapshotSpec, secretDetail string, result *precheck) {
	if missing := s.apps.AllSecretRefsAvailable(ctx, workspaceID, appID, environmentID, secrets, spec.Components); len(missing) > 0 {
		for _, key := range missing {
			result.reasons = append(result.reasons, Reason{
				Code: "secret_ref_unavailable", Target: key, Detail: secretDetail,
			})
		}
	}
	if regErr := s.precheckRegistryAuths(ctx, workspaceID, spec); regErr != nil {
		result.reasons = append(result.reasons, *regErr)
	}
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

func activeClusterMap(clusters []infra.EnvironmentCluster) map[string]infra.EnvironmentCluster {
	mapped := make(map[string]infra.EnvironmentCluster, len(clusters))
	for _, item := range clusters {
		if item.State == "active" {
			mapped[item.ClusterID] = item
		}
	}
	return mapped
}

func stringSet(values []string) map[string]bool {
	out := make(map[string]bool, len(values))
	for _, value := range values {
		out[value] = true
	}
	return out
}

func resolveDeployTargetSpecs(desired []string, configReplicas int, baseline map[string]int, choice string) ([]TargetSpec, bool) {
	specs := make([]TargetSpec, 0, len(desired))
	hasDiff := false
	for _, clusterID := range desired {
		replicas := configReplicas
		if base, ok := baseline[clusterID]; ok && base != configReplicas {
			hasDiff = true
			if choice == "" || choice == "baseline" {
				replicas = base
			}
		}
		specs = append(specs, TargetSpec{ClusterID: clusterID, Replicas: replicas})
	}
	return specs, hasDiff
}

func computeScopeChanges(desired []string, desiredSet, current map[string]bool) ([]string, []string) {
	add := []string{}
	for _, clusterID := range desired {
		if !current[clusterID] {
			add = append(add, clusterID)
		}
	}
	exit := []string{}
	for clusterID := range current {
		if !desiredSet[clusterID] {
			exit = append(exit, clusterID)
		}
	}
	sort.Strings(add)
	sort.Strings(exit)
	return add, exit
}
