package release

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/podgents/podgents/server/internal/infra"
)

// RestartInput is a restart request. Empty ClusterIDs targets all current effective clusters.
type RestartInput struct {
	ClusterIDs []string `json:"cluster_ids"`
}

// Restart performs a rolling restart of app instances on the selected targets via pod template annotation.
func (s *Service) Restart(ctx context.Context, workspaceID, appID, environmentID string, in RestartInput,
	actor Actor, meta RequestMeta) (Change, error) {
	actor, err := s.ResolveActor(ctx, workspaceID, actor)
	if err != nil {
		return Change{}, err
	}
	targets, err := s.selectTargets(ctx, workspaceID, appID, environmentID, in.ClusterIDs)
	if err != nil {
		return Change{}, err
	}
	preview := make([]map[string]any, 0, len(targets))
	for _, target := range targets {
		preview = append(preview, map[string]any{
			"cluster_id": target.ClusterID, "cluster": target.Cluster,
			"namespace": target.Namespace, "detail": "滚动重启该集群上的应用实例",
		})
	}
	clusterIDs := clusterIDsOfSelected(targets)
	changeID, err := s.beginChange(ctx, workspaceID, appID, environmentID, "restart", "", actor,
		map[string]any{"cluster_ids": clusterIDs, "preview": preview}, meta)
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
		return s.restartTarget(opCtx, workspaceID, appID, environmentID, target, workloads[target.ClusterID])
	})
	summary := map[string]any{"state": state, "targets": results, "target_count": len(targets)}
	s.finishChange(opCtx, changeID, state, summary)
	finished = true
	s.auditChange(opCtx, workspaceID, "app.instance.restart", "app_environment",
		appID+":"+environmentID, actor, meta, map[string]any{
			"app_id": appID, "environment_id": environmentID,
			"cluster_ids": clusterIDs, "state": state,
		})
	return s.loadChange(opCtx, workspaceID, appID, changeID)
}

func runTargetOps(targets []selectedTarget, fn func(selectedTarget) map[string]any) ([]map[string]any, string) {
	results := make([]map[string]any, 0, len(targets))
	failed := 0
	for _, target := range targets {
		result := fn(target)
		results = append(results, result)
		if state, _ := result["state"].(string); state != "succeeded" {
			failed++
		}
	}
	state := "succeeded"
	if failed == len(targets) {
		state = "failed"
	} else if failed > 0 {
		state = "partial"
	}
	return results, state
}

func setTargetOpFailure(result map[string]any, stage, code, detail string) map[string]any {
	result["state"] = "failed"
	result["detail"] = detail
	result["error"] = map[string]any{"code": code, "stage": stage}
	return result
}

// mutateWorkloadWithRetry reads an active workload, applies mutate, and PUTs with 409 conflict retries.
func mutateWorkloadWithRetry(ctx context.Context, client *infra.ClusterClient, namespace, wkName string,
	mutate func(object map[string]any) (desired int, skip bool)) (wkKind string, prevReplicas int, desired int, found bool, skipped bool, status int, err error) {
	for attempt := 0; attempt < 3; attempt++ {
		object, kind, wkPath, ok, getErr := getActiveWorkload(ctx, client, namespace, wkName)
		if getErr != nil {
			return "", 0, 0, false, false, 0, getErr
		}
		if !ok {
			return "", 0, 0, false, false, 0, nil
		}
		prev := intFromAny(object, "spec", "replicas")
		nextDesired, skipUnit := mutate(object)
		if skipUnit {
			return kind, prev, nextDesired, true, true, http.StatusOK, nil
		}
		callCtx, cancel := context.WithTimeout(ctx, client.Timeout())
		code, putErr := client.Do(callCtx, http.MethodPut, wkPath, object, nil)
		cancel()
		if putErr != nil {
			return kind, prev, nextDesired, true, false, 0, putErr
		}
		if code == http.StatusConflict && attempt < 2 {
			continue
		}
		return kind, prev, nextDesired, true, false, code, nil
	}
	return "", 0, 0, false, false, http.StatusConflict, nil
}

func (s *Service) restartTarget(ctx context.Context, workspaceID, appID, environmentID string,
	target selectedTarget, storedWorkload map[string]any) map[string]any {
	names := namesForApp(appID)
	result := map[string]any{
		"cluster_id": target.ClusterID, "cluster": target.Cluster, "namespace": target.Namespace,
	}
	client, err := s.infra.ClusterClientFor(ctx, workspaceID, target.ClusterID)
	if err != nil {
		code := apiReason(err, "cluster_credential_missing")
		return setTargetOpFailure(result, "preparing", code, "无法连接目标集群："+code)
	}
	unitNames := workloadNamesFromRecord(appID, storedWorkload)
	restartedAt := s.now().Format(time.RFC3339)
	restartedUnits := make([]workloadUnit, 0, len(unitNames))
	foundAny := false
	for _, wkName := range unitNames {
		wkKind, prev, desired, found, skipped, status, mutErr := mutateWorkloadWithRetry(ctx, client, target.Namespace, wkName,
			func(object map[string]any) (int, bool) {
				replicas := intFromAny(object, "spec", "replicas")
				if replicas == 0 {
					return 0, true
				}
				applyRestartAnnotation(object, restartedAt)
				return replicas, false
			})
		if mutErr != nil {
			if found {
				return setTargetOpFailure(result, "deploying", "deployment_apply_failed", "提交滚动重启失败："+mutErr.Error())
			}
			return setTargetOpFailure(result, "preparing", "cluster_unreachable", "读取工作负载失败："+mutErr.Error())
		}
		if !found {
			continue
		}
		foundAny = true
		if wkName == names.Deployment {
			result["replicas"] = prev
		}
		if skipped {
			continue
		}
		if status < 200 || status >= 300 {
			return setTargetOpFailure(result, "deploying", "deployment_apply_failed", fmt.Sprintf("提交滚动重启返回 HTTP %d", status))
		}
		restartedUnits = append(restartedUnits, workloadUnit{
			WorkspaceID: workspaceID, AppID: appID, EnvironmentID: environmentID,
			ClusterID: target.ClusterID, Namespace: target.Namespace,
			WorkloadName: wkName, WorkloadKind: wkKind, Replicas: desired,
		})
	}
	if !foundAny {
		return setTargetOpFailure(result, "preparing", "workload_not_found", "该集群上没有该应用的负载，无法重启")
	}
	if len(restartedUnits) == 0 {
		return setTargetOpFailure(result, "preparing", "no_running_instances", "副本数为 0（已停服），没有实例可重启；请先调整副本")
	}
	rollout := s.waitUnitsRollout(ctx, client, restartedUnits)
	result["health"] = rollout.Health
	result["observed_at"] = s.now().Format(time.RFC3339)
	result["evidence"] = rollout.Evidence
	if rollout.Health == "ready" {
		result["state"] = "succeeded"
		result["detail"] = "滚动重启完成，实例全部就绪"
		return result
	}
	if rollout.Health == "unknown" {
		return setTargetOpFailure(result, "verifying_health", "unknown", rollout.Detail)
	}
	return setTargetOpFailure(result, "verifying_health", failureCode(rollout.Failure, "instances_not_ready"), rollout.Detail)
}

func applyRestartAnnotation(deployment map[string]any, at string) {
	spec, _ := deployment["spec"].(map[string]any)
	if spec == nil {
		spec = map[string]any{}
		deployment["spec"] = spec
	}
	template, _ := spec["template"].(map[string]any)
	if template == nil {
		template = map[string]any{}
		spec["template"] = template
	}
	metadata, _ := template["metadata"].(map[string]any)
	if metadata == nil {
		metadata = map[string]any{}
		template["metadata"] = metadata
	}
	annotations, _ := metadata["annotations"].(map[string]any)
	if annotations == nil {
		annotations = map[string]any{}
		metadata["annotations"] = annotations
	}
	annotations[restartedAnno] = at
}
