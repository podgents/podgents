package release

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/app"
	"github.com/podgents/podgents/server/internal/infra"
)

// This file is the release execution engine: it rolls each target out on the real cluster,
// reads back evidence, and summarizes the overall result.
//
// Key constraints:
//   - Targets run serially; one target failing does not stop the others, but the release never counts as a success.
//   - When retrying only failed targets, already succeeded targets are not re-run.
//   - Exit targets only take down this app environment's workload and ingress backends on that cluster; a failed exit fails the whole release.
//   - Effective scope (deployment_targets / ApplyScope) is written only after a target truly succeeds.

// targetRun is the context of one release execution.
type targetRun struct {
	ReleaseID     string
	AppID         string
	EnvironmentID string
	Intent        string
	Actor         Actor
	Meta          RequestMeta
}

// execute runs all targets of a release and finalizes the release state.
func (s *Service) execute(ctx context.Context, workspaceID string, run targetRun, snapshot Snapshot,
	changeID string) {
	s.executeWithFilter(ctx, workspaceID, run, snapshot, changeID, nil)
}

// executeWithFilter runs targets; when only is non-empty it runs only those clusters (retrying
// failed targets), leaving other target states untouched and not redeployed.
func (s *Service) executeWithFilter(ctx context.Context, workspaceID string, run targetRun, snapshot Snapshot,
	changeID string, only []string) {
	// Execution does not follow request cancellation once started.
	//
	// The request context is canceled when the client times out or disconnects; using it to write
	// state would fail every finalizing write, leaving the release in deploying and targets in
	// verifying/running. An uncancellable execution context (keeping the request values) is used
	// instead: a client disconnect no longer leaves a persisted release in a zombie state, and
	// terminal states are written with the real cause.
	//
	// This is not an unbounded wait: every cluster call has its own timeout (client.Timeout()),
	// rollout readiness is capped by RolloutTimeout, and targets run serially; failures still write
	// failed/unknown and are never recorded as success.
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
	namespaces := map[string]string{}
	clusterNames := map[string]string{}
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
	selected := map[string]bool{}
	for _, clusterID := range only {
		selected[clusterID] = true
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
		var result Target
		if targetIsExitRow(*target) {
			result = s.exitTarget(ctx, workspaceID, run, *target, snapshot, namespaces)
		} else {
			result = s.deployTarget(ctx, workspaceID, run, *target, snapshot, replicas[target.ClusterID], namespaces, &preDeployRan)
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

// targetIsExitRow reports whether the target row is an exit target: only exit targets carry workload.action=exit.
// It checks the row itself rather than this execution's snapshot, so retries of failed targets are classified correctly.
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

// deployTarget performs one rolling update on a single cluster and reads back evidence.
func (s *Service) deployTarget(ctx context.Context, workspaceID string, run targetRun, target Target,
	snapshot Snapshot, desired int, namespaces map[string]string, preDeployRan *bool) Target {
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
		return fail("preparing", apiReason(err, "cluster_credential_missing"),
			"无法连接目标集群："+err.Error())
	}

	// Secret values are resolved in memory only and written to the cluster Secret; unavailable refs fail explicitly with no fallback to current values.
	secretValues, err := s.apps.SecretValues(ctx, workspaceID, snapshot.AppID, snapshot.EnvironmentID, snapshot.SecretBindings)
	if err != nil {
		return fail("preparing", apiReason(err, "secret_ref_unavailable"),
			"历史敏感引用不可用，不能部署该快照")
	}
	compSecrets := make(map[string]map[string]string, len(snapshot.Config.Components))
	for _, comp := range snapshot.Config.Components {
		if len(comp.Secrets) == 0 {
			continue
		}
		values, compErr := s.apps.SecretValues(ctx, workspaceID, snapshot.AppID, snapshot.EnvironmentID, comp.Secrets)
		if compErr != nil {
			return fail("preparing", apiReason(compErr, "secret_ref_unavailable"),
				"组件敏感引用不可用，不能部署该快照")
		}
		compSecrets[comp.Name] = values
	}
	keys := make([]string, 0, len(snapshot.SecretBindings))
	for _, ref := range snapshot.SecretBindings {
		keys = append(keys, ref.Key)
	}
	linkEnv := s.resolveServiceLinkEnv(ctx, workspaceID, snapshot.EnvironmentID, target.Namespace, snapshot.Config.ServiceLinks)
	// Snapshots created before service names existed fall back to the current app record, so DNS never points at a missing Service.
	if snapshot.Config.ServiceName == "" {
		snapshot.Config.ServiceName = s.appServiceName(ctx, workspaceID, snapshot.AppID)
	}
	prevWorkload := s.loadTargetWorkload(ctx, workspaceID, snapshot.AppID, snapshot.EnvironmentID, target.ClusterID)
	workload := workloadTarget{
		WorkspaceID: workspaceID, AppID: snapshot.AppID, EnvironmentID: snapshot.EnvironmentID,
		ClusterID: target.ClusterID, Namespace: target.Namespace, ReleaseID: run.ReleaseID,
		ConfigVersion: snapshot.ConfigVersion, Spec: snapshot.Config, Image: snapshot.ImageRef,
		Replicas: desired, SecretKeys: keys, SecretData: secretValues, Attempt: target.Attempt,
	}

	units := workload.units(linkEnv)
	regConnIDs := make([]string, 0, len(units))
	for _, unit := range units {
		if unit.RegistryConnectionID != "" {
			regConnIDs = append(regConnIDs, unit.RegistryConnectionID)
		}
	}
	var pullAuths map[string]app.RegistryPullAuth
	if len(regConnIDs) > 0 {
		pullAuths, err = s.apps.RegistryPullAuths(ctx, workspaceID, regConnIDs)
		if err != nil {
			return fail("preparing", apiReason(err, "registry_credential_unavailable"),
				"镜像仓库凭据不可用："+err.Error())
		}
	}

	callCtx, cancel := context.WithTimeout(ctx, client.Timeout())
	secretMeta, err := applySecret(callCtx, client, workload)
	cancel()
	if err != nil {
		return fail("deploying", "secret_apply_failed", "写入应用 Secret 失败："+err.Error())
	}
	for index := range units {
		unit := &units[index]
		if unit.ComponentName != "" {
			callCtx, cancel = context.WithTimeout(ctx, client.Timeout())
			compSecErr := applyComponentSecret(callCtx, client, unit.Namespace, unit.WorkspaceID, unit.SecretName,
				unit.labels(), compSecrets[unit.ComponentName])
			cancel()
			if compSecErr != nil {
				return fail("deploying", "secret_apply_failed", "写入组件 Secret 失败："+compSecErr.Error())
			}
		}
		if unit.RegistryConnectionID != "" {
			auth := pullAuths[unit.RegistryConnectionID]
			pullName := pullSecretName(unit.WorkloadName)
			callCtx, cancel = context.WithTimeout(ctx, client.Timeout())
			applied, pullErr := applyPullSecret(callCtx, client, unit.Namespace, unit.WorkspaceID, pullName,
				unit.labels(), dockerConfigServer(auth.Host, unit.Image), auth.Username, auth.Password)
			cancel()
			if pullErr != nil {
				return fail("deploying", "secret_apply_failed", "写入镜像拉取凭据失败："+pullErr.Error())
			}
			if applied {
				unit.PullSecretName = pullName
			}
		}
	}

	callCtx, cancel = context.WithTimeout(ctx, client.Timeout())
	if err := applyEnvironmentIsolation(callCtx, client, workload, s.opts.IngressNamespaces); err != nil {
		cancel()
		return fail("deploying", "network_policy_apply_failed", "写入环境隔离策略失败："+err.Error())
	}
	cancel()

	componentUnits := make([]workloadUnit, 0, len(units))
	primaryUnits := make([]workloadUnit, 0, 1)
	for _, unit := range units {
		if unit.ComponentName == "" {
			primaryUnits = append(primaryUnits, unit)
		} else {
			componentUnits = append(componentUnits, unit)
		}
	}

	unitSummaries := make([]map[string]any, 0, len(componentUnits))
	var primaryWorkloadMeta, primaryServiceMeta map[string]any
	applyUnit := func(unit workloadUnit) (map[string]any, map[string]any, *Target) {
		callCtx, cancel := context.WithTimeout(ctx, client.Timeout())
		svcMeta, svcErr := applyUnitServices(callCtx, client, unit)
		cancel()
		if svcErr != nil {
			failed := fail("deploying", "service_apply_failed", "写入应用 Service 失败："+svcErr.Error())
			return nil, nil, &failed
		}
		callCtx, cancel = context.WithTimeout(ctx, client.Timeout())
		wkMeta, _, wkErr := applyUnitWorkload(callCtx, client, unit)
		cancel()
		if wkErr != nil {
			code := "deployment_apply_failed"
			if unit.WorkloadKind == app.WorkloadKindStatefulSet {
				code = "statefulset_apply_failed"
			}
			failed := fail("deploying", code, "写入应用负载失败："+wkErr.Error())
			return nil, nil, &failed
		}
		return svcMeta, wkMeta, nil
	}

	for _, unit := range componentUnits {
		svcMeta, _, failed := applyUnit(unit)
		if failed != nil {
			return *failed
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

	// Skip pre_deploy_command on rollbacks and run at most once across multi-cluster targets in one release.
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
		svcMeta, wkMeta, failed := applyUnit(unit)
		if failed != nil {
			return *failed
		}
		primaryWorkloadMeta = wkMeta
		primaryServiceMeta = svcMeta
	}

	if len(prevWorkload) > 0 {
		callCtx, cancel = context.WithTimeout(ctx, client.Timeout())
		cleanupStaleWorkloads(callCtx, client, target.Namespace, prevWorkload, units)
		cancel()
	}

	targetWorkload := map[string]any{
		"namespace":        target.Namespace,
		"service":          primaryServiceMeta["service"],
		"secret":           secretMeta["secret"],
		"image":            snapshot.ImageRef,
		"image_digest":     snapshot.ImageDigest,
		"config_version":   snapshot.ConfigVersion,
		"replicas":         desired,
		"workload_kind":    firstNonEmpty(snapshot.Config.WorkloadKind, app.WorkloadKindDeployment),
		"isolation_policy": "namespace_network_policy",
	}
	if len(primaryUnits) > 0 && primaryUnits[0].PullSecretName != "" {
		targetWorkload["pull_secret"] = primaryUnits[0].PullSecretName
	}
	if dep, ok := primaryWorkloadMeta["deployment"]; ok {
		targetWorkload["deployment"] = dep
	}
	if sts, ok := primaryWorkloadMeta["statefulset"]; ok {
		targetWorkload["statefulset"] = sts
	}
	if alias, ok := primaryServiceMeta["service_alias"]; ok {
		targetWorkload["service_name"] = alias
	} else if snapshot.Config.ServiceName != "" {
		targetWorkload["service_name"] = snapshot.Config.ServiceName
	}
	if headless, ok := primaryServiceMeta["headless_service"]; ok {
		targetWorkload["headless_service"] = headless
	}
	if len(unitSummaries) > 0 {
		targetWorkload["components"] = unitSummaries
	}
	target.Workload = targetWorkload
	target.State = "verifying"
	s.saveTarget(ctx, workspaceID, target)

	return s.verifyAndFinishTarget(ctx, workspaceID, client, run, target, snapshot, units, desired)
}

func (s *Service) verifyAndFinishTarget(ctx context.Context, workspaceID string, client *infra.ClusterClient,
	run targetRun, target Target, snapshot Snapshot, units []workloadUnit, desired int) Target {
	fail := func(stage, code, detail string) Target {
		return s.failTarget(ctx, workspaceID, run, target, stage, code, detail)
	}
	rollout := s.waitUnitsRollout(ctx, client, units)
	target.Health = rollout.Health
	target.Evidence = rollout.Evidence
	if !rollout.Stopped && rollout.Health != "ready" {
		if rollout.Health == "unknown" {
			return fail("verifying_health", "unknown", rollout.Detail)
		}
		detail := rollout.Detail
		if rollout.Failure != nil && rollout.Failure.Message != "" {
			detail = rollout.Failure.Message
		}
		return fail("verifying_health", failureCode(rollout.Failure, "instances_not_ready"), detail)
	}

	s.emitStage(ctx, workspaceID, run, "verifying_ingress")
	ingressState, ingressDetail, ingressEvidence := s.applyIngressForTarget(ctx, workspaceID, run, snapshot, target)
	target.Ingress = ingressState
	target.Detail = firstNonEmpty(ingressDetail, rollout.Detail)
	target.Evidence = mergeEvidence(rollout.Evidence, ingressEvidence)
	if ingressState == "not_ready" && !rollout.Stopped {
		return fail("verifying_ingress", "ingress_not_ready", ingressDetail)
	}

	finished := s.now()
	target.State = "succeeded"
	target.FinishedAt = &finished
	if err := s.markEffective(ctx, workspaceID, run, target, snapshot, desired); err != nil {
		return fail("verifying_health", "unavailable", "部署已执行但平台生效记录写入失败，运行态未确认")
	}
	s.saveTarget(ctx, workspaceID, target)
	s.emitTarget(ctx, workspaceID, run, target)
	return target
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func mergeEvidence(base map[string]any, extra map[string]any) map[string]any {
	out := map[string]any{}
	for key, value := range base {
		out[key] = value
	}
	for key, value := range extra {
		out[key] = value
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func (s *Service) waitUnitsRollout(ctx context.Context, client *infra.ClusterClient, units []workloadUnit) rolloutState {
	deadline := time.Now().Add(s.opts.RolloutTimeout)
	var last rolloutState
	for {
		allReady := true
		allStopped := true
		var combinedPods []podSummary
		unitStates := make([]map[string]any, 0, len(units))
		var pendingState *rolloutState

		for _, unit := range units {
			callCtx, cancel := context.WithTimeout(ctx, client.Timeout())
			st := observeUnitRollout(callCtx, client, unit, "verifying_health", s.now())
			cancel()
			if st.Health == "ready" && !st.Stopped && unit.Replicas > 0 {
				endpointCtx, endpointCancel := context.WithTimeout(ctx, client.Timeout())
				endpointState := observeUnitEndpoints(endpointCtx, client, unit, s.now())
				endpointCancel()
				if endpointState.Health == "ready" {
					st.Evidence = mergeEvidence(st.Evidence, endpointState.Evidence)
				} else {
					endpointState.Evidence = mergeEvidence(st.Evidence, endpointState.Evidence)
					st = endpointState
				}
			}
			unitStates = append(unitStates, map[string]any{
				"component":     firstNonEmpty(unit.ComponentName, "app"),
				"workload_kind": unit.WorkloadKind,
				"workload_name": unit.WorkloadName,
				"health":        st.Health,
				"stopped":       st.Stopped,
				"detail":        st.Detail,
			})
			if st.Health == "unknown" {
				st.Evidence = mergeEvidence(st.Evidence, map[string]any{"units": unitStates})
				return st
			}
			if !st.Stopped {
				allStopped = false
			}
			if st.Health != "ready" && !st.Stopped {
				allReady = false
				if pendingState == nil {
					copied := st
					pendingState = &copied
				}
				podsCtx, cancelPods := context.WithTimeout(ctx, client.Timeout())
				pods, podErr := listPodsForUnit(podsCtx, client, unit.Namespace, unit.WorkloadName)
				cancelPods()
				if podErr == nil && len(pods) > 0 {
					combinedPods = append(combinedPods, pods...)
				}
			}
			if len(units) == 1 {
				last = st
			}
		}

		if allStopped {
			if len(units) > 1 {
				last = rolloutState{
					Health: "not_ready", Stopped: true, Detail: "副本数为 0：应用已停服，没有可接流量的实例",
					Evidence: map[string]any{"stopped": true, "units": unitStates},
				}
			}
			return last
		}
		if allReady {
			if len(units) > 1 {
				last = rolloutState{
					Health: "ready", Detail: fmt.Sprintf("全部 %d 个组件实例就绪", len(units)),
					Evidence: map[string]any{"units": unitStates},
				}
			}
			return last
		}
		if pendingState != nil {
			last = *pendingState
			if len(units) > 1 {
				last.Evidence = mergeEvidence(last.Evidence, map[string]any{"units": unitStates})
			}
		}
		if len(combinedPods) > 0 {
			last.Evidence = mergeEvidence(last.Evidence, map[string]any{"pods": combinedPods})
			if failure := podFailure(combinedPods); failure != nil {
				last.Failure = failure
				return last
			}
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			return last
		}
		select {
		case <-ctx.Done():
			return last
		case <-time.After(s.opts.RolloutPollInterval):
		}
	}
}

// podFailure maps pod waiting reasons to stable reason codes and surfaces actionable pull/crash diagnostics.
func podFailure(pods []podSummary) *Failure {
	codes := map[string]string{
		"ErrImagePull":               "image_pull_failed",
		"ImagePullBackOff":           "image_pull_failed",
		"InvalidImageName":           "image_pull_failed",
		"CrashLoopBackOff":           "container_crash_loop",
		"CreateContainerConfigError": "container_config_error",
		"Unschedulable":              "insufficient_resources",
	}
	for _, pod := range pods {
		if code, ok := codes[pod.Reason]; ok {
			message := "实例 " + pod.Name + " 原因：" + pod.Reason
			if pod.Message != "" {
				message += "（" + pod.Message + "）"
			} else if code == "image_pull_failed" {
				message += "（请检查镜像标签、私有仓库凭据或节点 registries.yaml 配置）"
			}
			return &Failure{
				Stage:   "verifying_health",
				Code:    code,
				Message: message,
			}
		}
	}
	return nil
}

// applyIngressForTarget updates the ingress backend, applies it to the target cluster, and reads back that cluster's gateway state.
func (s *Service) applyIngressForTarget(ctx context.Context, workspaceID string, run targetRun,
	snapshot Snapshot, target Target) (string, string, map[string]any) {
	names := namesForApp(snapshot.AppID)
	routes, err := s.infra.ListIngresses(ctx, workspaceID, snapshot.AppID, snapshot.EnvironmentID)
	if err != nil {
		return "not_ready", "读取应用入口失败：" + err.Error(), nil
	}
	if len(routes) == 0 {
		return "not_configured", "应用环境未配置入口，不因此判失败", nil
	}
	if _, err := s.infra.SetIngressBackend(ctx, workspaceID, snapshot.AppID, snapshot.EnvironmentID,
		names.Service, snapshot.Config.ServicePort); err != nil {
		return "not_ready", "写入入口后端失败：" + apiReason(err, "unavailable"), nil
	}
	states := make([]map[string]any, 0, len(routes))
	detail := ""
	allReady := true
	for _, route := range routes {
		applyCtx, cancel := context.WithTimeout(ctx, s.opts.RolloutTimeout)
		_, operation, err := s.infra.ApplyIngress(applyCtx, workspaceID, route.ID, run.Actor.UserID, run.Meta)
		cancel()
		if err != nil {
			allReady = false
			states = append(states, map[string]any{
				"ingress_id": route.ID, "state": "failed", "detail": apiReason(err, "gateway_apply_failed"),
			})
			detail = "入口下发失败：" + apiReason(err, "gateway_apply_failed")
			continue
		}
		clusterState, clusterDetail := gatewayStateFor(operation, target.ClusterID)
		states = append(states, map[string]any{
			"ingress_id": route.ID, "state": clusterState, "detail": clusterDetail,
			"operation_id": operation.ID, "ingress_state": operation.State,
		})
		if clusterState != "ready" {
			allReady = false
			if detail == "" {
				detail = "入口未就绪：" + clusterDetail
			}
		}
	}
	evidence := map[string]any{"ingress_targets": states, "service": names.Service}
	if allReady {
		return "ready", "入口已同步到该集群并指向应用 Service", evidence
	}
	return "not_ready", detail, evidence
}

// gatewayStateFor extracts the target cluster's observation from an ingress apply operation.
func gatewayStateFor(operation infra.Operation, clusterID string) (string, string) {
	state, detail := "", ""
	for _, step := range operation.Steps {
		if step.Params["cluster_id"] != clusterID {
			continue
		}
		if step.Name == "apply_gateway" && step.State == "failed" && step.Error != nil {
			return "failed", step.Error.Message
		}
		if step.Name == "observe_gateway" {
			if value, ok := step.Result["state"].(string); ok {
				state = value
			}
			if value, ok := step.Result["detail"].(string); ok {
				detail = value
			}
		}
	}
	switch state {
	case "synced":
		return "ready", firstNonEmpty(detail, "网关已同步，后端有就绪端点")
	case "":
		return "not_ready", firstNonEmpty(detail, "入口下发尚未产生观测结果")
	default:
		return "not_ready", firstNonEmpty(detail, "网关层状态："+state)
	}
}

// exitTarget takes down this app environment's workload and ingress backend on the exit target, then reads back to confirm.
func (s *Service) exitTarget(ctx context.Context, workspaceID string, run targetRun, target Target,
	snapshot Snapshot, namespaces map[string]string) Target {
	now := s.now()
	target.State = "deploying"
	target.Health = "unknown"
	target.Ingress = "unknown"
	target.StartedAt = &now
	target.Replicas = 0
	target.ConfigVersion = snapshot.ConfigVersion
	s.saveTarget(ctx, workspaceID, target)

	if target.Namespace == "" {
		target.Namespace = namespaces[target.ClusterID]
	}
	if target.Namespace == "" {
		return s.failTarget(ctx, workspaceID, run, target, "exiting", "namespace_missing",
			"环境映射中没有该集群的命名空间，无法确认退出结果")
	}
	client, err := s.infra.ClusterClientFor(ctx, workspaceID, target.ClusterID)
	if err != nil {
		return s.failTarget(ctx, workspaceID, run, target, "exiting",
			apiReason(err, "cluster_credential_missing"), "无法连接退出目标集群")
	}
	routes, err := s.infra.ListIngresses(ctx, workspaceID, snapshot.AppID, snapshot.EnvironmentID)
	if err != nil {
		return s.failTarget(ctx, workspaceID, run, target, "exiting", "unavailable",
			"读取应用入口失败，无法确认入口后端是否已下线")
	}
	ingressIDs := make([]string, 0, len(routes))
	for _, route := range routes {
		ingressIDs = append(ingressIDs, route.ID)
	}
	prevWorkload := s.loadTargetWorkload(ctx, workspaceID, snapshot.AppID, snapshot.EnvironmentID, target.ClusterID)
	workload := workloadTarget{
		WorkspaceID: workspaceID, AppID: snapshot.AppID, EnvironmentID: snapshot.EnvironmentID,
		ClusterID: target.ClusterID, Namespace: target.Namespace, ReleaseID: run.ReleaseID,
		Spec: snapshot.Config,
	}
	callCtx, cancel := context.WithTimeout(ctx, client.Timeout()*2)
	result := exitWorkloadWithRecord(callCtx, client, workload, ingressIDs, prevWorkload)
	cancel()
	target.Workload = map[string]any{"action": "exit"}
	target.Evidence = map[string]any{"exit": result, "observed_at": s.now().Format(time.RFC3339)}
	if verified, _ := result["verified"].(bool); !verified {
		detail := "退出目标收口失败"
		if failures, ok := result["failures"].([]string); ok && len(failures) > 0 {
			detail += "：" + failures[0]
		}
		return s.failTarget(ctx, workspaceID, run, target, "exiting", "workload_exit_failed", detail)
	}
	finished := s.now()
	target.State = "exited"
	target.Detail = "已下线该集群上的本应用环境负载与入口后端，未删除无关负载"
	target.FinishedAt = &finished
	if err := s.markExited(ctx, workspaceID, run, snapshot, target); err != nil {
		return s.failTarget(ctx, workspaceID, run, target, "exiting", "unavailable",
			"退出已执行但平台记录更新失败，需要核对")
	}
	s.saveTarget(ctx, workspaceID, target)
	s.emitTarget(ctx, workspaceID, run, target)
	return target
}

// markExited registers the deployment target as exited so dependency checks can proceed with detach or destroy.
func (s *Service) markExited(ctx context.Context, workspaceID string, run targetRun, snapshot Snapshot,
	target Target) error {
	if _, err := s.pool.Exec(ctx, `
		UPDATE deployment_targets
		SET state = 'exited', exited_at = $4, updated_at = $4, last_release_id = $5::uuid
		WHERE workspace_id = $1 AND app_id = $2 AND environment_id = $3 AND cluster_id = $6`,
		workspaceID, snapshot.AppID, snapshot.EnvironmentID, s.now(), run.ReleaseID,
		target.ClusterID); err != nil {
		return errUnavailable("")
	}
	return nil
}

// appServiceName reads the app's in-cluster service name, deriving one for records created before it existed.
func (s *Service) appServiceName(ctx context.Context, workspaceID, appID string) string {
	var name, serviceName string
	if err := s.pool.QueryRow(ctx, `
		SELECT name, service_name FROM apps
		WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL`, workspaceID, appID).Scan(&name, &serviceName); err != nil {
		return ""
	}
	if serviceName == "" {
		serviceName = app.DeriveServiceName(name, appID)
	}
	return serviceName
}

func (s *Service) loadTargetWorkload(ctx context.Context, workspaceID, appID, environmentID, clusterID string) map[string]any {
	var raw []byte
	err := s.pool.QueryRow(ctx, `
		SELECT workload FROM deployment_targets
		WHERE workspace_id = $1 AND app_id = $2 AND environment_id = $3 AND cluster_id = $4`,
		workspaceID, appID, environmentID, clusterID).Scan(&raw)
	if err != nil || len(raw) == 0 {
		return nil
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil
	}
	return out
}

func (s *Service) failTarget(ctx context.Context, workspaceID string, run targetRun, target Target,
	stage, code, detail string) Target {
	finished := s.now()
	target.State = "failed"
	target.Detail = detail
	target.FinishedAt = &finished
	target.Error = &Failure{Stage: stage, Code: code, Message: detail, At: finished}
	s.saveTarget(ctx, workspaceID, target)
	s.emitTarget(ctx, workspaceID, run, target)
	return target
}

// markEffective writes the effective version and confirmed replica baseline after a target truly succeeds.
func (s *Service) markEffective(ctx context.Context, workspaceID string, run targetRun, target Target,
	snapshot Snapshot, replicas int) error {
	workload := target.Workload
	if workload == nil {
		workload = map[string]any{}
	}
	workload["observed_at"] = s.now().Format(time.RFC3339)
	if _, err := s.pool.Exec(ctx, `
		INSERT INTO deployment_targets (workspace_id, app_id, environment_id, cluster_id, state,
		                                workload, last_release_id, app_version_id, config_version, updated_at)
		VALUES ($1,$2,$3,$4,'succeeded',$5,$6::uuid,$7,$8,$9)
		ON CONFLICT (workspace_id, app_id, environment_id, cluster_id) DO UPDATE
		SET state = 'succeeded', workload = EXCLUDED.workload, last_release_id = EXCLUDED.last_release_id,
		    app_version_id = EXCLUDED.app_version_id, config_version = EXCLUDED.config_version,
		    updated_at = EXCLUDED.updated_at, exited_at = NULL`,
		workspaceID, snapshot.AppID, snapshot.EnvironmentID, target.ClusterID, marshaled(workload),
		run.ReleaseID, snapshot.AppVersionID, snapshot.ConfigVersion, s.now()); err != nil {
		return errUnavailable("")
	}
	if _, err := s.pool.Exec(ctx, `
		INSERT INTO app_env_replica_baselines (workspace_id, app_id, environment_id, cluster_id,
		                                       replicas, updated_by, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7)
		ON CONFLICT (workspace_id, app_id, environment_id, cluster_id) DO UPDATE
		SET replicas = EXCLUDED.replicas, updated_by = EXCLUDED.updated_by, updated_at = EXCLUDED.updated_at`,
		workspaceID, snapshot.AppID, snapshot.EnvironmentID, target.ClusterID, replicas,
		run.Actor.UserID, s.now()); err != nil {
		return errUnavailable("")
	}
	return nil
}

// finishRelease aggregates per-target results and finalizes the release: partial success is not success.
func (s *Service) finishRelease(ctx context.Context, workspaceID string, run targetRun, snapshot Snapshot,
	changeID string, reasons []Reason) {
	targets, err := s.loadTargets(ctx, workspaceID, run.ReleaseID)
	if err != nil {
		s.opts.Logger.Error("release_summary_failed", "error", err, "release_id", run.ReleaseID)
		s.finishChange(ctx, changeID, "failed", map[string]any{"reason": "unavailable"})
		return
	}
	succeeded, failed, exited := 0, 0, 0
	for _, target := range targets {
		switch target.State {
		case "succeeded":
			succeeded++
		case "exited":
			exited++
		default:
			failed++
		}
	}
	state := "failed"
	switch {
	case failed == 0 && len(targets) > 0:
		state = "succeeded"
	case succeeded+exited > 0:
		state = "partial"
	}
	if len(reasons) == 0 && state == "failed" {
		reasons = append(reasons, Reason{Code: "target_failed", Detail: "所有目标均未成功"})
	}
	now := s.now()
	if _, err := s.pool.Exec(ctx, `
		UPDATE releases SET state = $2, reasons = $3, finished_at = $4, updated_at = $4
		WHERE workspace_id = $1 AND id = $5`,
		workspaceID, state, marshaled(reasons), now, run.ReleaseID); err != nil {
		s.opts.Logger.Error("release_finish_failed", "error", err, "release_id", run.ReleaseID)
	}
	exitedIDs := make([]string, 0, exited)
	deployClusters := make([]string, 0, succeeded)
	for _, target := range targets {
		if target.State == "exited" {
			exitedIDs = append(exitedIDs, target.ID)
			continue
		}
		if !targetIsExitRow(target) {
			deployClusters = append(deployClusters, target.ClusterID)
		}
	}
	s.emit(ctx, v1.EventEnvelope{
		WorkspaceID: workspaceID, Type: v1.EventReleaseFinished,
		Subject:   v1.Subject{ReleaseID: run.ReleaseID, AppID: snapshot.AppID},
		Causality: v1.Causality{TraceID: traceOr(run.Meta.TraceID, run.Meta.RequestID), CorrelationID: run.ReleaseID},
		Payload: mustPayload(v1.ReleaseFinishedPayload{
			State: v1.ReleaseState(state), Exited: exitedIDs, Reasons: reasonCodes(reasons),
		}),
	})
	summary := map[string]any{
		"state": state, "targets_total": len(targets), "targets_succeeded": succeeded,
		"targets_exited": exited, "targets_failed": failed, "reasons": reasonCodes(reasons),
	}
	// Scope is adopted only when the whole release succeeds; partial success does not pretend the scope took effect.
	if state == "succeeded" {
		s.adoptScope(ctx, workspaceID, snapshot, run.ReleaseID, summary, deployClusters)
		s.markIntentReleased(ctx, workspaceID, snapshot, run.ReleaseID)
	}
	if succeeded > 0 && changeID != "" {
		summary["health_receipt"] = HealthReceipt{ID: changeID, Status: "observing", StartedAt: now, EndsAt: now.Add(s.opts.HealthWindow)}
		summary["health_pending"] = true
	}
	s.finishChange(ctx, changeID, state, summary)
	if summary["health_pending"] == true {
		s.enqueueHealth(changeID)
	}
	s.auditChange(ctx, workspaceID, "app.release.finished", "release", run.ReleaseID, run.Actor, run.Meta, summary)
}

// adoptScope promotes the pending scope to effective, but only when the pending set matches this release's
// targets, avoiding overwriting scope edits the user saved later with a stale snapshot.
func (s *Service) adoptScope(ctx context.Context, workspaceID string, snapshot Snapshot, releaseID string,
	summary map[string]any, deployClusters []string) {
	scope, err := s.infra.GetScope(ctx, workspaceID, snapshot.AppID, snapshot.EnvironmentID)
	if err != nil {
		summary["scope"] = map[string]any{"state": "unavailable", "detail": "读取部署范围失败"}
		return
	}
	if scope.Pending == nil {
		summary["scope"] = map[string]any{"state": "unchanged", "detail": "没有待生效范围"}
		return
	}
	pending := map[string]bool{}
	for _, clusterID := range scope.Pending.ClusterIDs {
		pending[clusterID] = true
	}
	// Adopt only when the pending set exactly matches the targets this release actually deployed;
	// otherwise the user saved a newer scope edit, so keep it pending instead of overwriting.
	if len(pending) != len(deployClusters) {
		summary["scope"] = map[string]any{
			"state":  "pending_newer_edit",
			"detail": "待生效范围与本次发布目标不一致（保存了更新的编辑），保留待生效，不覆盖用户编辑",
		}
		return
	}
	for _, clusterID := range deployClusters {
		if !pending[clusterID] {
			summary["scope"] = map[string]any{
				"state":  "pending_newer_edit",
				"detail": "待生效范围与本次发布目标不一致，保留待生效",
			}
			return
		}
	}
	if _, err := s.infra.ApplyScope(ctx, workspaceID, snapshot.AppID, snapshot.EnvironmentID, releaseID); err != nil {
		summary["scope"] = map[string]any{"state": "failed", "detail": apiReason(err, "unavailable")}
		return
	}
	summary["scope"] = map[string]any{"state": "applied", "detail": "部署范围已按本次发布目标生效"}
}

// markIntentReleased marks a save-and-deploy intent as consumed by a real release.
func (s *Service) markIntentReleased(ctx context.Context, workspaceID string, snapshot Snapshot, releaseID string) {
	if s.apps == nil {
		return
	}
	if err := s.apps.MarkDeployIntentReleased(ctx, workspaceID, snapshot.AppID, snapshot.EnvironmentID,
		snapshot.ConfigVersion, releaseID); err != nil {
		s.opts.Logger.Warn("release_intent_mark_failed", "error", err, "release_id", releaseID)
	}
}

// loadTargets reads a release's per-target rows.
func (s *Service) loadTargets(ctx context.Context, workspaceID, releaseID string) ([]Target, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT t.id::text, t.cluster_id::text, coalesce(c.name, ''), t.namespace, t.state,
		       t.health, t.ingress, t.detail, coalesce(t.config_version, 0), t.replicas,
		       t.workload, t.evidence, t.error, t.attempt, t.started_at, t.finished_at
		FROM release_targets t LEFT JOIN clusters c ON c.id = t.cluster_id
		WHERE t.workspace_id = $1 AND t.release_id = $2
		ORDER BY t.started_at NULLS LAST, t.id`, workspaceID, releaseID)
	if err != nil {
		return nil, errUnavailable("")
	}
	defer rows.Close()
	out := make([]Target, 0)
	for rows.Next() {
		var item Target
		var workload, evidence, failure []byte
		if err := rows.Scan(&item.ID, &item.ClusterID, &item.ClusterName, &item.Namespace, &item.State,
			&item.Health, &item.Ingress, &item.Detail, &item.ConfigVersion, &item.Replicas,
			&workload, &evidence, &failure, &item.Attempt, &item.StartedAt, &item.FinishedAt); err != nil {
			return nil, errUnavailable("")
		}
		item.Workload = unmarshaledMap(workload)
		item.Evidence = unmarshaledMap(evidence)
		if len(failure) > 0 && string(failure) != "null" {
			var parsed Failure
			if err := json.Unmarshal(failure, &parsed); err == nil {
				item.Error = &parsed
			}
		}
		item.StartedAt = utcPointer(item.StartedAt)
		item.FinishedAt = utcPointer(item.FinishedAt)
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, errUnavailable("")
	}
	return out, nil
}

// saveTarget persists target state and evidence.
func (s *Service) saveTarget(ctx context.Context, workspaceID string, target Target) {
	var failure any
	if target.Error != nil {
		failure = marshaled(target.Error)
	}
	if _, err := s.pool.Exec(ctx, `
		UPDATE release_targets
		SET namespace = $3, state = $4, health = $5, ingress = $6, detail = $7,
		    config_version = CASE WHEN $8 = 0 THEN NULL ELSE $8 END, replicas = $9,
		    workload = $10, evidence = $11, error = $12, started_at = $13, finished_at = $14,
		    updated_at = $15
		WHERE workspace_id = $1 AND id = $2`,
		workspaceID, target.ID, target.Namespace, target.State, target.Health, target.Ingress,
		target.Detail, target.ConfigVersion, target.Replicas, marshaled(target.Workload),
		marshaled(target.Evidence), failure, target.StartedAt, target.FinishedAt, s.now()); err != nil {
		s.opts.Logger.Error("release_target_save_failed", "error", err, "target_id", target.ID)
	}
}

func (s *Service) emitTarget(ctx context.Context, workspaceID string, run targetRun, target Target) {
	payload := v1.ReleaseTargetChangedPayload{
		TargetState:     v1.TargetState(target.State),
		Health:          target.Health,
		Ingress:         target.Ingress,
		EffectiveConfig: int64(target.ConfigVersion),
		RetryOfTarget:   target.Attempt > 1,
	}
	if target.Error != nil {
		payload.Code = v1.ErrorCode(target.Error.Code)
	}
	s.emit(ctx, v1.EventEnvelope{
		WorkspaceID: workspaceID, Type: v1.EventReleaseTargetChanged,
		Subject:   v1.Subject{ReleaseID: run.ReleaseID, TargetID: target.ID, AppID: run.AppID},
		Causality: v1.Causality{TraceID: traceOr(run.Meta.TraceID, run.Meta.RequestID), CorrelationID: target.ID},
		Payload:   mustPayload(payload),
	})
}

func (s *Service) emitStage(ctx context.Context, workspaceID string, run targetRun, stage string) {
	s.emit(ctx, v1.EventEnvelope{
		WorkspaceID: workspaceID, Type: v1.EventReleaseStageChanged,
		Subject:   v1.Subject{ReleaseID: run.ReleaseID, AppID: run.AppID},
		Causality: v1.Causality{TraceID: traceOr(run.Meta.TraceID, run.Meta.RequestID), CorrelationID: run.ReleaseID},
		Payload:   mustPayload(v1.ReleaseStageChangedPayload{Stage: stage}),
	})
}

func apiReason(err error, fallback string) string {
	var apiErr v1.APIError
	if errors.As(err, &apiErr) {
		if reason, ok := apiErr.Details["reason"].(string); ok && reason != "" {
			return reason
		}
		if apiErr.Code != "" {
			return string(apiErr.Code)
		}
	}
	return fallback
}

// closeUnresumableRelease finalizes a release the restart cannot resume, so it does not stay open and
// get picked up again on every boot.
func (s *Service) closeUnresumableRelease(ctx context.Context, workspaceID, releaseID, code, detail string) {
	if err := s.markReleaseFailed(ctx, workspaceID, releaseID, []Reason{{Code: code, Detail: detail}}); err != nil {
		s.opts.Logger.Error("release_recovery_finalize_failed", "error", err, "release_id", releaseID)
	}
}

// RecoverInFlight finalizes or completes in-flight releases and orphaned change locks left open when the control plane restarts.
func (s *Service) RecoverInFlight(ctx context.Context) {
	cutoff := s.now()
	rows, err := s.pool.Query(ctx, `
		SELECT r.id::text, r.workspace_id::text, r.app_id::text, r.environment_id::text,
		       r.intent, r.snapshot, r.actor_kind, r.actor_id::text,
		       coalesce(CASE WHEN r.actor_kind = 'user' THEN r.actor_id::text ELSE (SELECT owner_id::text FROM apps WHERE id = r.app_id) END, ''),
		       coalesce(r.agent_run_id::text, ''), r.trace_id
		FROM releases r
		WHERE r.state IN ('created', 'deploying')
		ORDER BY r.created_at`)
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			s.opts.Logger.Error("release_recovery_query_failed", "error", err)
		}
		return
	}
	type pendingRelease struct {
		releaseID     string
		workspaceID   string
		appID         string
		environmentID string
		intent        string
		snapshotRaw   []byte
		actor         Actor
		traceID       string
	}
	var items []pendingRelease
	for rows.Next() {
		var item pendingRelease
		if err := rows.Scan(&item.releaseID, &item.workspaceID, &item.appID, &item.environmentID,
			&item.intent, &item.snapshotRaw, &item.actor.Kind, &item.actor.ID, &item.actor.UserID, &item.actor.RunID, &item.traceID); err != nil {
			continue
		}
		items = append(items, item)
	}
	rows.Close()

	for _, item := range items {
		// The running change is read first: every path below must close it, or the app environment keeps
		// a running change and the unique running index blocks all later changes.
		var changeID string
		_ = s.pool.QueryRow(ctx, `
			SELECT id::text FROM app_env_changes
			WHERE workspace_id = $1 AND app_id = $2 AND environment_id = $3 AND state = 'running'
			ORDER BY started_at DESC LIMIT 1`,
			item.workspaceID, item.appID, item.environmentID).Scan(&changeID)

		var snapshot Snapshot
		if err := json.Unmarshal(item.snapshotRaw, &snapshot); err != nil {
			s.opts.Logger.Error("release_recovery_snapshot_invalid", "error", err, "release_id", item.releaseID)
			s.finishChange(ctx, changeID, "failed", map[string]any{"reason": "snapshot_invalid"})
			s.closeUnresumableRelease(ctx, item.workspaceID, item.releaseID, "snapshot_invalid",
				"发布快照无法读取，发布未完成")
			continue
		}
		if snapshot.Config.ServiceName == "" {
			snapshot.Config.ServiceName = s.appServiceName(ctx, item.workspaceID, snapshot.AppID)
		}

		run := targetRun{
			ReleaseID:     item.releaseID,
			AppID:         item.appID,
			EnvironmentID: item.environmentID,
			Intent:        item.intent,
			Actor:         item.actor,
			Meta:          RequestMeta{TraceID: item.traceID},
		}
		targets, err := s.loadTargets(ctx, item.workspaceID, item.releaseID)
		if err != nil {
			s.finishChange(ctx, changeID, "failed", map[string]any{"reason": "unavailable"})
			s.closeUnresumableRelease(ctx, item.workspaceID, item.releaseID, "targets_unavailable",
				"重启后无法读取发布目标，发布未完成")
			continue
		}
		replicas := replicasByCluster(snapshot.Targets)
		reasons := make([]Reason, 0)
		for _, target := range targets {
			switch target.State {
			case "succeeded", "exited":
				continue
			case "verifying":
				// Deployment was already applied before restart (such as self-deployment); confirm rollout and ingress health.
				client, err := s.infra.ClusterClientFor(ctx, item.workspaceID, target.ClusterID)
				if err != nil {
					res := s.failTarget(ctx, item.workspaceID, run, target, "verifying_health",
						apiReason(err, "controlplane_restarted"), "控制端重启后无法连接目标集群："+err.Error())
					reasons = append(reasons, Reason{Code: failureCode(res.Error, "controlplane_restarted"), Target: res.ClusterID, Detail: res.Detail})
					continue
				}
				desired := target.Replicas
				if desired < 0 {
					desired = replicas[target.ClusterID]
				}
				workload := workloadTarget{
					WorkspaceID: item.workspaceID, AppID: snapshot.AppID, EnvironmentID: snapshot.EnvironmentID,
					ClusterID: target.ClusterID, Namespace: target.Namespace, ReleaseID: run.ReleaseID,
					ConfigVersion: snapshot.ConfigVersion, Spec: snapshot.Config, Image: snapshot.ImageRef,
					Replicas: desired, Attempt: target.Attempt,
				}
				res := s.verifyAndFinishTarget(ctx, item.workspaceID, client, run, target, snapshot,
					workload.units(nil), desired)
				if res.State != "succeeded" {
					reasons = append(reasons, Reason{Code: failureCode(res.Error, "target_failed"), Target: res.ClusterID, Detail: res.Detail})
				}
			default:
				detail := strings.TrimSpace("控制端在发布执行期间重启，目标状态未确认：" + target.State)
				res := s.failTarget(ctx, item.workspaceID, run, target, "deploying", "controlplane_restarted", detail)
				reasons = append(reasons, Reason{Code: "controlplane_restarted", Target: res.ClusterID, Detail: res.Detail})
			}
		}
		s.finishRelease(ctx, item.workspaceID, run, snapshot, changeID, reasons)
	}

	// Reap orphaned running app_env_changes left by interrupted restarts/scales before this startup.
	now := s.now()
	if tag, execErr := s.pool.Exec(ctx, `
		UPDATE app_env_changes
		SET state = 'failed',
		    result = jsonb_build_object('reason', 'controlplane_restarted', 'detail', '控制端重启，在途变更已终止'),
		    finished_at = $1, updated_at = $1
		WHERE state = 'running' AND started_at <= $2`, now, cutoff); execErr != nil {
		s.opts.Logger.Error("release_recovery_changes_failed", "error", execErr)
	} else if tag.RowsAffected() > 0 {
		s.opts.Logger.Info("release_recovery_changes_reaped", "count", tag.RowsAffected())
	}
}
