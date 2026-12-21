package release

import (
	"context"

	"github.com/podgents/podgents/server/internal/app"
)

// targetRun holds the immutable execution context for one release attempt.
type targetRun struct {
	ReleaseID     string
	AppID         string
	EnvironmentID string
	Intent        string
	Actor         Actor
	Meta          RequestMeta
}

func (s *Service) execute(ctx context.Context, workspaceID string, run targetRun, snapshot Snapshot,
	changeID string) {
	s.executeWithFilter(ctx, workspaceID, run, snapshot, changeID, nil)
}

// executeWithFilter runs targets serially; when only is non-empty it runs only those clusters.
func (s *Service) executeWithFilter(ctx context.Context, workspaceID string, run targetRun, snapshot Snapshot,
	changeID string, only []string) {
	// Detach from client cancellation once execution starts so terminal states are always persisted.
	ctx = context.WithoutCancel(ctx)
	now := s.now()
	if _, err := s.pool.Exec(ctx, `
		UPDATE releases SET state = 'deploying', updated_at = $2
		WHERE workspace_id = $1 AND id = $3 AND state = 'created'`,
		workspaceID, now, run.ReleaseID); err != nil {
		s.opts.Logger.Error("release_state_failed", "error", err, "release_id", run.ReleaseID)
		s.finishChange(ctx, changeID, "failed", map[string]any{"reason": "unavailable"})
		return
	}
	s.emitStage(ctx, workspaceID, run, "preparing")

	environment, err := s.infra.GetEnvironment(ctx, workspaceID, snapshot.EnvironmentID)
	if err != nil {
		s.finishRelease(ctx, workspaceID, run, snapshot, changeID,
			[]Reason{{Code: "environment_unavailable", Detail: "读取环境失败，无法确定目标命名空间"}})
		return
	}
	namespaces := make(map[string]string, len(environment.Clusters))
	clusterNames := make(map[string]string, len(environment.Clusters))
	for _, item := range environment.Clusters {
		namespaces[item.ClusterID] = item.Namespace
		clusterNames[item.ClusterID] = item.ClusterName
	}

	targets, err := s.loadTargets(ctx, workspaceID, run.ReleaseID)
	if err != nil {
		s.opts.Logger.Error("release_targets_load_failed", "error", err, "release_id", run.ReleaseID)
		s.finishChange(ctx, changeID, "failed", map[string]any{"reason": "unavailable"})
		return
	}
	replicas := replicasByCluster(snapshot.Targets)
	reasons := make([]Reason, 0)

	s.emitStage(ctx, workspaceID, run, "deploying")
	selected := stringSet(only)
	activeClusterIDs := make([]string, 0, len(targets))
	for _, target := range targets {
		if len(selected) == 0 || selected[target.ClusterID] {
			activeClusterIDs = append(activeClusterIDs, target.ClusterID)
		}
	}
	prevWorkloads := s.loadTargetWorkloads(ctx, workspaceID, snapshot.AppID, snapshot.EnvironmentID, activeClusterIDs)
	if snapshot.Config.ServiceName == "" {
		snapshot.Config.ServiceName = s.appServiceName(ctx, workspaceID, snapshot.AppID)
	}

	preDeployRan := false
	for index := range targets {
		target := &targets[index]
		if len(selected) > 0 && !selected[target.ClusterID] {
			continue
		}
		if target.ClusterName == "" {
			target.ClusterName = clusterNames[target.ClusterID]
		}
		if target.Namespace == "" {
			target.Namespace = namespaces[target.ClusterID]
		}
		if target.ConfigVersion == 0 {
			target.ConfigVersion = snapshot.ConfigVersion
		}
		prevWorkload := prevWorkloads[target.ClusterID]
		var result Target
		if targetIsExitRow(*target) {
			result = s.exitTarget(ctx, workspaceID, run, *target, snapshot, namespaces, prevWorkload)
		} else {
			result = s.deployTarget(ctx, workspaceID, run, *target, snapshot, replicas[target.ClusterID], namespaces, prevWorkload, &preDeployRan)
		}
		targets[index] = result
		if result.State != "succeeded" && result.State != "exited" {
			reasons = append(reasons, Reason{
				Code: failureCode(result.Error, "target_failed"), Target: result.ClusterID,
				Detail: result.Detail,
			})
		}
	}
	s.emitStage(ctx, workspaceID, run, "finished")
	s.finishRelease(ctx, workspaceID, run, snapshot, changeID, reasons)
}

// targetIsExitRow reports whether the target row represents an exit operation.
func targetIsExitRow(target Target) bool {
	action, _ := target.Workload["action"].(string)
	return action == "exit"
}

func failureCode(failure *Failure, fallback string) string {
	if failure == nil || failure.Code == "" {
		return fallback
	}
	return failure.Code
}

// deployTarget performs one rolling update on a single cluster and verifies rollout and ingress.
func (s *Service) deployTarget(ctx context.Context, workspaceID string, run targetRun, target Target,
	snapshot Snapshot, desired int, namespaces map[string]string, prevWorkload map[string]any, preDeployRan *bool) Target {
	now := s.now()
	target.State = "deploying"
	target.Health = "unknown"
	target.Ingress = "unknown"
	target.StartedAt = &now
	target.ConfigVersion = snapshot.ConfigVersion
	target.Replicas = desired
	s.saveTarget(ctx, workspaceID, target)
	s.emitTarget(ctx, workspaceID, run, target)

	fail := func(stage, code, detail string) Target {
		return s.failTarget(ctx, workspaceID, run, target, stage, code, detail)
	}

	if target.Namespace == "" {
		target.Namespace = namespaces[target.ClusterID]
	}
	if target.Namespace == "" {
		return fail("preparing", "namespace_missing", "环境映射中没有该集群的命名空间，无法部署")
	}
	client, err := s.infra.ClusterClientFor(ctx, workspaceID, target.ClusterID)
	if err != nil {
		return fail("preparing", apiReason(err, "cluster_credential_missing"), "无法连接目标集群："+err.Error())
	}

	secretValues, err := s.apps.SecretValues(ctx, workspaceID, snapshot.AppID, snapshot.EnvironmentID, snapshot.SecretBindings)
	if err != nil {
		return fail("preparing", apiReason(err, "secret_ref_unavailable"), "历史敏感引用不可用，不能部署该快照")
	}
	compSecrets := make(map[string]map[string]string, len(snapshot.Config.Components))
	for _, comp := range snapshot.Config.Components {
		if len(comp.Secrets) == 0 {
			continue
		}
		values, compErr := s.apps.SecretValues(ctx, workspaceID, snapshot.AppID, snapshot.EnvironmentID, comp.Secrets)
		if compErr != nil {
			return fail("preparing", apiReason(compErr, "secret_ref_unavailable"), "组件敏感引用不可用，不能部署该快照")
		}
		compSecrets[comp.Name] = values
	}
	keys := make([]string, 0, len(snapshot.SecretBindings))
	for _, ref := range snapshot.SecretBindings {
		keys = append(keys, ref.Key)
	}
	linkEnv := s.resolveServiceLinkEnv(ctx, workspaceID, snapshot.EnvironmentID, target.Namespace, snapshot.Config.ServiceLinks)
	if snapshot.Config.ServiceName == "" {
		snapshot.Config.ServiceName = s.appServiceName(ctx, workspaceID, snapshot.AppID)
	}
	workload := workloadTarget{
		WorkspaceID: workspaceID, AppID: snapshot.AppID, EnvironmentID: snapshot.EnvironmentID,
		ClusterID: target.ClusterID, Namespace: target.Namespace, ReleaseID: run.ReleaseID,
		ConfigVersion: snapshot.ConfigVersion, Spec: snapshot.Config, Image: snapshot.ImageRef,
		Replicas: desired, SecretKeys: keys, SecretData: secretValues, Attempt: target.Attempt,
	}

	units := workload.units(linkEnv)
	pullAuths, failed := s.resolveUnitPullAuths(ctx, workspaceID, units, fail)
	if failed != nil {
		return *failed
	}

	secretMeta, failed := s.applyTargetSecretsAndPolicy(ctx, client, workload, units, compSecrets, pullAuths, fail)
	if failed != nil {
		return *failed
	}

	componentUnits, primaryUnits := splitWorkloadUnits(units)
	unitSummaries := make([]map[string]any, 0, len(componentUnits))
	var primaryWorkloadMeta, primaryServiceMeta map[string]any
	applyUnit := func(unit workloadUnit) (map[string]any, map[string]any, *Target) {
		callCtx, cancel := context.WithTimeout(ctx, client.Timeout())
		svcMeta, svcErr := applyUnitServices(callCtx, client, unit)
		cancel()
		if svcErr != nil {
			f := fail("deploying", "service_apply_failed", "写入应用 Service 失败："+svcErr.Error())
			return nil, nil, &f
		}
		callCtx, cancel = context.WithTimeout(ctx, client.Timeout())
		wkMeta, _, wkErr := applyUnitWorkload(callCtx, client, unit)
		cancel()
		if wkErr != nil {
			code := "deployment_apply_failed"
			if unit.WorkloadKind == app.WorkloadKindStatefulSet {
				code = "statefulset_apply_failed"
			}
			f := fail("deploying", code, "写入应用负载失败："+wkErr.Error())
			return nil, nil, &f
		}
		return svcMeta, wkMeta, nil
	}

	for _, unit := range componentUnits {
		svcMeta, _, f := applyUnit(unit)
		if f != nil {
			return *f
		}
		summary := map[string]any{
			"component":        unit.ComponentName,
			"workload_kind":    unit.WorkloadKind,
			"workload_name":    unit.WorkloadName,
			"service_name":     unit.ServiceName,
			"headless_service": svcMeta["headless_service"],
			"replicas":         unit.Replicas,
		}
		if len(unit.SecretKeys) > 0 {
			summary["secret_name"] = unit.SecretName
		}
		if unit.PullSecretName != "" {
			summary["pull_secret_name"] = unit.PullSecretName
		}
		unitSummaries = append(unitSummaries, summary)
	}

	if len(componentUnits) > 0 {
		compRollout := s.waitUnitsRollout(ctx, client, componentUnits)
		if !compRollout.Stopped && compRollout.Health != "ready" {
			target.Workload = map[string]any{"namespace": target.Namespace, "components": unitSummaries}
			target.Health = compRollout.Health
			target.Evidence = compRollout.Evidence
			if compRollout.Health == "unknown" {
				return fail("verifying_health", "unknown", compRollout.Detail)
			}
			detail := compRollout.Detail
			if compRollout.Failure != nil && compRollout.Failure.Message != "" {
				detail = compRollout.Failure.Message
			}
			return fail("verifying_health", failureCode(compRollout.Failure, "instances_not_ready"), detail)
		}
	}

	// Skip pre_deploy_command on rollbacks and run at most once across targets in one release.
	if len(workload.Spec.PreDeployCommand) > 0 && run.Intent != "rollback" && (preDeployRan == nil || !*preDeployRan) {
		var preDeployEnv []any
		var preDeployPullSecret string
		if len(primaryUnits) > 0 {
			preDeployEnv = primaryUnits[0].containerEnv()
			preDeployPullSecret = primaryUnits[0].PullSecretName
		} else {
			preDeployEnv = workload.containerEnv()
		}
		jobName, jobErr := runPreDeployJob(ctx, client, workload, preDeployEnv, preDeployPullSecret, s.opts.RolloutTimeout, s.opts.RolloutPollInterval)
		if jobErr != nil {
			failedWorkload := map[string]any{"namespace": target.Namespace, "pre_deploy_job": jobName}
			if len(unitSummaries) > 0 {
				failedWorkload["components"] = unitSummaries
			}
			target.Workload = failedWorkload
			return fail("deploying", "pre_deploy_job_failed", jobErr.Error())
		}
		if preDeployRan != nil {
			*preDeployRan = true
		}
	}

	for _, unit := range primaryUnits {
		svcMeta, wkMeta, f := applyUnit(unit)
		if f != nil {
			return *f
		}
		primaryWorkloadMeta = wkMeta
		primaryServiceMeta = svcMeta
	}

	if len(prevWorkload) > 0 {
		callCtx, cancel := context.WithTimeout(ctx, client.Timeout())
		cleanupStaleWorkloads(callCtx, client, target.Namespace, prevWorkload, units)
		cancel()
	}

	target.Workload = buildTargetWorkloadRecord(target.Namespace, snapshot, desired, secretMeta, primaryWorkloadMeta, primaryServiceMeta, primaryUnits, unitSummaries)
	target.State = "verifying"
	s.saveTarget(ctx, workspaceID, target)

	return s.verifyAndFinishTarget(ctx, workspaceID, client, run, target, snapshot, units, desired)
}
