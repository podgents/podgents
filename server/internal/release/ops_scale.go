package release

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// ScaleInput is a per-cluster replica change request.
type ScaleInput struct {
	Replicas   int      `json:"replicas"`
	ClusterIDs []string `json:"cluster_ids"`
	Component  string   `json:"component,omitempty"`
}

// Scale adjusts replicas per cluster and updates the confirmed replica baseline on success.
func (s *Service) Scale(ctx context.Context, workspaceID, appID, environmentID string, in ScaleInput,
	actor Actor, meta RequestMeta) (Change, error) {
	if in.Replicas < 0 || in.Replicas > 10000 {
		return Change{}, errInvalid("replicas", "out_of_range")
	}
	actor, err := s.ResolveActor(ctx, workspaceID, actor)
	if err != nil {
		return Change{}, err
	}
	targets, err := s.selectTargets(ctx, workspaceID, appID, environmentID, in.ClusterIDs)
	if err != nil {
		return Change{}, err
	}
	currentBaseline, err := s.replicaBaselines(ctx, workspaceID, appID, environmentID)
	if err != nil {
		return Change{}, err
	}
	preview := make([]map[string]any, 0, len(targets))
	for _, target := range targets {
		preview = append(preview, map[string]any{
			"cluster_id": target.ClusterID, "cluster": target.Cluster,
			"namespace": target.Namespace, "replicas": in.Replicas,
			"previous_replicas": currentBaseline[target.ClusterID],
			"detail":            "把该集群的副本数调整为 " + strconv.Itoa(in.Replicas),
		})
	}
	warnings := []string{}
	if in.Replicas == 0 {
		warnings = append(warnings, "副本数为 0 表示停服：不会保留实例，入口没有就绪后端")
	}
	component := strings.TrimSpace(in.Component)
	clusterIDs := clusterIDsOfSelected(targets)
	changeID, err := s.beginChange(ctx, workspaceID, appID, environmentID, "scale", "", actor, map[string]any{
		"cluster_ids": clusterIDs, "replicas": in.Replicas, "component": component, "preview": preview,
	}, meta)
	if err != nil {
		return Change{}, err
	}
	opCtx := context.WithoutCancel(ctx)
	finished := false
	defer func() {
		if !finished {
			s.finishChange(opCtx, changeID, "failed", map[string]any{"reason": "interrupted"})
		}
	}()
	workloads := s.loadTargetWorkloads(opCtx, workspaceID, appID, environmentID, clusterIDs)
	results, state := runTargetOps(targets, func(target selectedTarget) map[string]any {
		return s.scaleTarget(opCtx, workspaceID, appID, environmentID, target, workloads[target.ClusterID], in.Replicas, component, actor)
	})
	summary := map[string]any{
		"state": state, "replicas": in.Replicas, "targets": results,
		"target_count": len(targets), "warnings": warnings,
	}
	s.finishChange(opCtx, changeID, state, summary)
	finished = true
	s.auditChange(opCtx, workspaceID, "app.instance.scale", "app_environment", appID+":"+environmentID,
		actor, meta, map[string]any{
			"app_id": appID, "environment_id": environmentID, "replicas": in.Replicas,
			"cluster_ids": clusterIDs, "state": state,
		})
	return s.loadChange(opCtx, workspaceID, appID, changeID)
}

func (s *Service) scaleTarget(ctx context.Context, workspaceID, appID, environmentID string,
	target selectedTarget, storedWorkload map[string]any, replicas int, component string, actor Actor) map[string]any {
	names := namesForApp(appID)
	result := map[string]any{
		"cluster_id": target.ClusterID, "cluster": target.Cluster, "namespace": target.Namespace,
		"replicas": replicas,
	}
	client, err := s.infra.ClusterClientFor(ctx, workspaceID, target.ClusterID)
	if err != nil {
		code := apiReason(err, "cluster_credential_missing")
		return setTargetOpFailure(result, "preparing", code, "无法连接目标集群："+code)
	}

	type scalePlan struct {
		workloadName string
		replicas     int
		onlyIfZero   bool
		isPrimary    bool
	}
	plans := make([]scalePlan, 0, 4)
	rawComps, _ := storedWorkload["components"].([]any)
	if component != "" {
		matchedName := componentWorkloadName(appID, component)
		for _, raw := range rawComps {
			comp, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			if name, _ := comp["component"].(string); name == component {
				if wkName, _ := comp["workload_name"].(string); wkName != "" {
					matchedName = wkName
				}
				break
			}
		}
		plans = append(plans, scalePlan{workloadName: matchedName, replicas: replicas})
	} else {
		plans = append(plans, scalePlan{workloadName: names.Deployment, replicas: replicas, isPrimary: true})
		for _, raw := range rawComps {
			comp, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			wkName, _ := comp["workload_name"].(string)
			if wkName == "" || wkName == names.Deployment {
				continue
			}
			if replicas == 0 {
				plans = append(plans, scalePlan{workloadName: wkName, replicas: 0})
			} else {
				compReplicas := intFromMap(comp, "replicas")
				if compReplicas <= 0 {
					compReplicas = 1
				}
				plans = append(plans, scalePlan{workloadName: wkName, replicas: compReplicas, onlyIfZero: true})
			}
		}
	}

	scaledUnits := make([]workloadUnit, 0, len(plans))
	foundPrimaryOrTarget := false
	for _, plan := range plans {
		wkKind, prev, desired, found, skipped, status, mutErr := mutateWorkloadWithRetry(ctx, client, target.Namespace, plan.workloadName,
			func(object map[string]any) (int, bool) {
				current := intFromAny(object, "spec", "replicas")
				if plan.onlyIfZero && current > 0 {
					return current, true
				}
				spec, _ := object["spec"].(map[string]any)
				if spec == nil {
					spec = map[string]any{}
					object["spec"] = spec
				}
				spec["replicas"] = plan.replicas
				return plan.replicas, false
			})
		if mutErr != nil {
			if found {
				return setTargetOpFailure(result, "deploying", "deployment_apply_failed", "提交副本变更失败："+mutErr.Error())
			}
			return setTargetOpFailure(result, "preparing", "cluster_unreachable", "读取工作负载失败："+mutErr.Error())
		}
		if !found {
			continue
		}
		if plan.isPrimary || component != "" {
			foundPrimaryOrTarget = true
			result["previous_replicas"] = prev
		}
		if skipped {
			continue
		}
		if status < 200 || status >= 300 {
			return setTargetOpFailure(result, "deploying", "deployment_apply_failed", fmt.Sprintf("提交副本变更返回 HTTP %d", status))
		}
		scaledUnits = append(scaledUnits, workloadUnit{
			WorkspaceID: workspaceID, AppID: appID, EnvironmentID: environmentID,
			ClusterID: target.ClusterID, Namespace: target.Namespace,
			WorkloadName: plan.workloadName, WorkloadKind: wkKind, Replicas: desired,
		})
	}
	if !foundPrimaryOrTarget {
		return setTargetOpFailure(result, "preparing", "workload_not_found", "该集群上没有该应用的负载，无法调整副本")
	}
	rollout := s.waitUnitsRollout(ctx, client, scaledUnits)
	result["health"] = rollout.Health
	result["stopped"] = rollout.Stopped
	result["observed_at"] = s.now().Format(time.RFC3339)
	result["evidence"] = rollout.Evidence
	switch {
	case rollout.Stopped:
		result["state"] = "succeeded"
		result["detail"] = "已调整为 0 副本：应用停服，没有可接流量的实例"
	case rollout.Health == "ready":
		result["state"] = "succeeded"
		result["detail"] = fmt.Sprintf("每集群副本已调整为 %d，实例全部就绪", replicas)
	case rollout.Health == "unknown":
		return setTargetOpFailure(result, "verifying_health", "unknown", rollout.Detail)
	default:
		return setTargetOpFailure(result, "verifying_health", failureCode(rollout.Failure, "scale_not_converged"), rollout.Detail)
	}
	if component != "" {
		return result
	}
	if _, err := s.pool.Exec(ctx, `
		INSERT INTO app_env_replica_baselines (workspace_id, app_id, environment_id, cluster_id,
		                                       replicas, updated_by, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7)
		ON CONFLICT (workspace_id, app_id, environment_id, cluster_id) DO UPDATE
		SET replicas = EXCLUDED.replicas, updated_by = EXCLUDED.updated_by, updated_at = EXCLUDED.updated_at`,
		workspaceID, appID, environmentID, target.ClusterID, replicas, actor.UserID, s.now()); err != nil {
		return setTargetOpFailure(result, "verifying_health", "unavailable", "副本已调整但已确认基线写入失败，后续发布需要重新确认")
	}
	return result
}
