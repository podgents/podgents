package release

import (
	"context"
	"fmt"
	"time"

	"github.com/podgents/podgents/server/internal/infra"
)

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

// podFailure maps container waiting reasons to stable failure codes with diagnostics.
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
			return &Failure{Stage: "verifying_health", Code: code, Message: message}
		}
	}
	return nil
}

// applyIngressForTarget updates the ingress backend, applies it to the cluster, and reads back gateway status.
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

// exitTarget removes this app environment's workload and ingress resources on an exited cluster and verifies removal.
func (s *Service) exitTarget(ctx context.Context, workspaceID string, run targetRun, target Target,
	snapshot Snapshot, namespaces map[string]string, prevWorkload map[string]any) Target {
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
