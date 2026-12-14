package release

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/app"
	"github.com/podgents/podgents/server/internal/infra"
)

// This file implements basic operations: restart, per-cluster replicas, instance listing,
// log/resource sampling and change history, all read from real clusters with honest gaps.

// Context and sampling bounds: max environment clusters per instance query and max bytes per log read.
const (
	maxLogBytes   = 1 << 20
	maxPodsPerApp = 500
)

var (
	dnsLabelPattern     = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)
	dnsSubdomainPattern = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$`)
)

// RestartInput is a restart request. An empty ClusterIDs means all current effective targets.
type RestartInput struct {
	ClusterIDs []string `json:"cluster_ids"`
}

// ScaleInput is a per-cluster replica change request. Replicas is the count for each selected cluster.
type ScaleInput struct {
	Replicas   int      `json:"replicas"`
	ClusterIDs []string `json:"cluster_ids"`
	Component  string   `json:"component,omitempty"`
}

// InstanceFilter holds instance query filters.
type InstanceFilter struct {
	ClusterID string
	// State filter: ready / not_ready / unknown (empty means all).
	State string
	Query string
}

// ResourceSample is one resource sample. Missing samples are not zero-filled; reason and time are given.
//
// cpu_millicores / memory_bytes use pointers to express presence: present means a measured value
// (possibly 0), absent means not sampled with missing_reason; 0 would mistake real idle for missing.
type ResourceSample struct {
	CPURequestedMillicores *int64     `json:"cpu_millicores,omitempty"`
	MemoryBytes            *int64     `json:"memory_bytes,omitempty"`
	SampledAt              *time.Time `json:"sampled_at,omitempty"`
	Source                 string     `json:"source"`
	MissingReason          string     `json:"missing_reason,omitempty"`
	Stale                  bool       `json:"stale"`
}

// ContainerState is a container's readiness and waiting reason.
type ContainerState struct {
	Name     string `json:"name"`
	Ready    bool   `json:"ready"`
	Restarts int    `json:"restarts"`
	Reason   string `json:"waiting_reason,omitempty"`
}

// Instance is the verifiable state of an instance (Pod).
type Instance struct {
	Name       string           `json:"name"`
	ClusterID  string           `json:"cluster_id"`
	Cluster    string           `json:"cluster"`
	Namespace  string           `json:"namespace"`
	Phase      string           `json:"phase"`
	Ready      bool             `json:"ready"`
	Restarts   int              `json:"restarts"`
	Node       string           `json:"node,omitempty"`
	StartedAt  string           `json:"started_at,omitempty"`
	Deleting   bool             `json:"deleting,omitempty"`
	Containers []ContainerState `json:"containers"`
	CPUMemory  *ResourceSample  `json:"metrics,omitempty"`
}

// InstanceCluster is one cluster's instance read result; failures keep the reason instead of appearing empty.
type InstanceCluster struct {
	ClusterID  string     `json:"cluster_id"`
	Cluster    string     `json:"cluster"`
	Namespace  string     `json:"namespace"`
	Error      string     `json:"error,omitempty"`
	Pods       []Instance `json:"pods"`
	ObservedAt time.Time  `json:"observed_at"`
}

// InstanceReport is the instance overview for an app environment.
type InstanceReport struct {
	AppID         string            `json:"app_id"`
	EnvironmentID string            `json:"environment_id"`
	ObservedAt    time.Time         `json:"observed_at"`
	Clusters      []InstanceCluster `json:"clusters"`
	// Completeness: complete / partial / missing; missing samples are not treated as zero.
	Completeness string   `json:"completeness"`
	Detail       string   `json:"detail,omitempty"`
	MetricsNote  string   `json:"metrics_note"`
	Retention    string   `json:"log_retention_note"`
	Warnings     []string `json:"warnings,omitempty"`
}

// MetricsForbiddenNote is the metrics note code when the caller lacks app.metrics.read.
// It differs from metrics_unavailable: the cluster is readable, this call just has no metrics permission.
const MetricsForbiddenNote = "metrics_forbidden"

// StripMetrics removes resource samples from instances and records why.
// Instance state (app.read) and samples (app.metrics.read) are separate permissions; with only
// the former, verifiable state stays, no values are returned, and "no permission" is not "unreadable".
func StripMetrics(report *InstanceReport) {
	if report == nil {
		return
	}
	for clusterIndex := range report.Clusters {
		pods := report.Clusters[clusterIndex].Pods
		for podIndex := range pods {
			pods[podIndex].CPUMemory = nil
		}
		report.Clusters[clusterIndex].Pods = pods
	}
	report.MetricsNote = MetricsForbiddenNote
}

// ChangeFilter holds change history query conditions.
type ChangeFilter struct {
	EnvironmentID string
	Limit         int
}

// Restart performs a rolling restart of app instances on the selected targets by adding a time
// annotation to the Pod template; results are per cluster, and unreachable or empty targets fail explicitly.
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
	changeID, err := s.beginChange(ctx, workspaceID, appID, environmentID, "restart", "", actor,
		map[string]any{"cluster_ids": clusterIDsOfSelected(targets), "preview": preview}, meta)
	if err != nil {
		return Change{}, err
	}
	// Detach from client cancellation after taking the change lock so a client disconnect cannot
	// leave the (app, environment) slot permanently stuck in running.
	opCtx := context.WithoutCancel(ctx)
	finished := false
	defer func() {
		if !finished {
			s.finishChange(opCtx, changeID, "failed", map[string]any{"reason": "interrupted"})
		}
	}()
	results := make([]map[string]any, 0, len(targets))
	failed := 0
	for _, target := range targets {
		result := s.restartTarget(opCtx, workspaceID, appID, environmentID, target, actor)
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
	summary := map[string]any{"state": state, "targets": results, "target_count": len(targets)}
	s.finishChange(opCtx, changeID, state, summary)
	finished = true
	s.auditChange(opCtx, workspaceID, "app.instance.restart", "app_environment",
		appID+":"+environmentID, actor, meta, map[string]any{
			"app_id": appID, "environment_id": environmentID,
			"cluster_ids": clusterIDsOfSelected(targets), "state": state,
		})
	return s.loadChange(opCtx, workspaceID, appID, changeID)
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

// restartTarget triggers a rolling restart across primary and component workloads on one cluster and waits for readiness.
func (s *Service) restartTarget(ctx context.Context, workspaceID, appID, environmentID string,
	target selectedTarget, actor Actor) map[string]any {
	names := namesForApp(appID)
	result := map[string]any{
		"cluster_id": target.ClusterID, "cluster": target.Cluster, "namespace": target.Namespace,
	}
	client, err := s.infra.ClusterClientFor(ctx, workspaceID, target.ClusterID)
	if err != nil {
		result["state"] = "failed"
		result["detail"] = "无法连接目标集群：" + apiReason(err, "cluster_credential_missing")
		result["error"] = map[string]any{"code": apiReason(err, "cluster_credential_missing"), "stage": "preparing"}
		return result
	}
	unitNames := s.targetUnitWorkloadNames(ctx, workspaceID, appID, environmentID, target.ClusterID)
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
			stage, code, msg := "preparing", "cluster_unreachable", "读取工作负载失败："+mutErr.Error()
			if found {
				stage, code, msg = "deploying", "deployment_apply_failed", "提交滚动重启失败："+mutErr.Error()
			}
			result["state"] = "failed"
			result["detail"] = msg
			result["error"] = map[string]any{"code": code, "stage": stage}
			return result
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
			result["state"] = "failed"
			result["detail"] = fmt.Sprintf("提交滚动重启返回 HTTP %d", status)
			result["error"] = map[string]any{"code": "deployment_apply_failed", "stage": "deploying"}
			return result
		}
		restartedUnits = append(restartedUnits, workloadUnit{
			WorkspaceID: workspaceID, AppID: appID, EnvironmentID: environmentID,
			ClusterID: target.ClusterID, Namespace: target.Namespace,
			WorkloadName: wkName, WorkloadKind: wkKind, Replicas: desired,
		})
	}
	if !foundAny {
		result["state"] = "failed"
		result["detail"] = "该集群上没有该应用的负载，无法重启"
		result["error"] = map[string]any{"code": "workload_not_found", "stage": "preparing"}
		return result
	}
	if len(restartedUnits) == 0 {
		result["state"] = "failed"
		result["detail"] = "副本数为 0（已停服），没有实例可重启；请先调整副本"
		result["error"] = map[string]any{"code": "no_running_instances", "stage": "preparing"}
		return result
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
		result["state"] = "failed"
		result["detail"] = rollout.Detail
		result["error"] = map[string]any{"code": "unknown", "stage": "verifying_health"}
		return result
	}
	result["state"] = "failed"
	result["detail"] = rollout.Detail
	result["error"] = map[string]any{
		"code": failureCode(rollout.Failure, "instances_not_ready"), "stage": "verifying_health",
	}
	return result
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

// Scale adjusts replicas per cluster and updates the confirmed replica baseline.
// Replicas is the count for each selected cluster; 0 means stopped (no instances, no ready backends),
// negative or over-limit values are rejected. Pending deploy edits are left untouched.
func (s *Service) Scale(ctx context.Context, workspaceID, appID, environmentID string, in ScaleInput,
	actor Actor, meta RequestMeta) (Change, error) {
	if in.Replicas < 0 {
		return Change{}, errInvalid("replicas", "out_of_range")
	}
	if in.Replicas > 10000 {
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
	changeID, err := s.beginChange(ctx, workspaceID, appID, environmentID, "scale", "", actor, map[string]any{
		"cluster_ids": clusterIDsOfSelected(targets), "replicas": in.Replicas, "component": strings.TrimSpace(in.Component), "preview": preview,
	}, meta)
	if err != nil {
		return Change{}, err
	}
	// Detach from client cancellation after taking the change lock so a client disconnect cannot
	// leave the (app, environment) slot permanently stuck in running.
	opCtx := context.WithoutCancel(ctx)
	finished := false
	defer func() {
		if !finished {
			s.finishChange(opCtx, changeID, "failed", map[string]any{"reason": "interrupted"})
		}
	}()
	results := make([]map[string]any, 0, len(targets))
	failed := 0
	for _, target := range targets {
		result := s.scaleTarget(opCtx, workspaceID, appID, environmentID, target, in.Replicas, strings.TrimSpace(in.Component), actor)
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
	summary := map[string]any{
		"state": state, "replicas": in.Replicas, "targets": results,
		"target_count": len(targets), "warnings": warnings,
	}
	s.finishChange(opCtx, changeID, state, summary)
	finished = true
	s.auditChange(opCtx, workspaceID, "app.instance.scale", "app_environment", appID+":"+environmentID,
		actor, meta, map[string]any{
			"app_id": appID, "environment_id": environmentID, "replicas": in.Replicas,
			"cluster_ids": clusterIDsOfSelected(targets), "state": state,
		})
	return s.loadChange(opCtx, workspaceID, appID, changeID)
}

// scaleTarget adjusts replicas on one cluster across primary and component workloads with 409 conflict retries,
// waits for convergence, and updates the confirmed replica baseline on success.
func (s *Service) scaleTarget(ctx context.Context, workspaceID, appID, environmentID string,
	target selectedTarget, replicas int, component string, actor Actor) map[string]any {
	names := namesForApp(appID)
	result := map[string]any{
		"cluster_id": target.ClusterID, "cluster": target.Cluster, "namespace": target.Namespace,
		"replicas": replicas,
	}
	client, err := s.infra.ClusterClientFor(ctx, workspaceID, target.ClusterID)
	if err != nil {
		result["state"] = "failed"
		result["detail"] = "无法连接目标集群：" + apiReason(err, "cluster_credential_missing")
		result["error"] = map[string]any{"code": apiReason(err, "cluster_credential_missing"), "stage": "preparing"}
		return result
	}

	type scalePlan struct {
		workloadName string
		replicas     int
		onlyIfZero   bool
		isPrimary    bool
	}
	plans := make([]scalePlan, 0, 4)
	storedWorkload := s.loadTargetWorkload(ctx, workspaceID, appID, environmentID, target.ClusterID)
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
			stage, code, msg := "preparing", "cluster_unreachable", "读取工作负载失败："+mutErr.Error()
			if found {
				stage, code, msg = "deploying", "deployment_apply_failed", "提交副本变更失败："+mutErr.Error()
			}
			result["state"] = "failed"
			result["detail"] = msg
			result["error"] = map[string]any{"code": code, "stage": stage}
			return result
		}
		if !found {
			if plan.isPrimary || component != "" {
				continue
			}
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
			result["state"] = "failed"
			result["detail"] = fmt.Sprintf("提交副本变更返回 HTTP %d", status)
			result["error"] = map[string]any{"code": "deployment_apply_failed", "stage": "deploying"}
			return result
		}
		scaledUnits = append(scaledUnits, workloadUnit{
			WorkspaceID: workspaceID, AppID: appID, EnvironmentID: environmentID,
			ClusterID: target.ClusterID, Namespace: target.Namespace,
			WorkloadName: plan.workloadName, WorkloadKind: wkKind, Replicas: desired,
		})
	}
	if !foundPrimaryOrTarget {
		result["state"] = "failed"
		result["detail"] = "该集群上没有该应用的负载，无法调整副本"
		result["error"] = map[string]any{"code": "workload_not_found", "stage": "preparing"}
		return result
	}
	rollout := s.waitUnitsRollout(ctx, client, scaledUnits)
	result["health"] = rollout.Health
	result["stopped"] = rollout.Stopped
	result["observed_at"] = s.now().Format(time.RFC3339)
	result["evidence"] = rollout.Evidence
	if rollout.Stopped {
		// Stopped is an explicit outcome: recorded as success but no healthy instances are shown.
		result["state"] = "succeeded"
		result["detail"] = "已调整为 0 副本：应用停服，没有可接流量的实例"
	} else if rollout.Health == "ready" {
		result["state"] = "succeeded"
		result["detail"] = fmt.Sprintf("每集群副本已调整为 %d，实例全部就绪", replicas)
	} else if rollout.Health == "unknown" {
		result["state"] = "failed"
		result["detail"] = rollout.Detail
		result["error"] = map[string]any{"code": "unknown", "stage": "verifying_health"}
	} else {
		result["state"] = "failed"
		result["detail"] = rollout.Detail
		result["error"] = map[string]any{
			"code": failureCode(rollout.Failure, "scale_not_converged"), "stage": "verifying_health",
		}
	}
	if state, _ := result["state"].(string); state != "succeeded" || component != "" {
		return result
	}
	if _, err := s.pool.Exec(ctx, `
		INSERT INTO app_env_replica_baselines (workspace_id, app_id, environment_id, cluster_id,
		                                       replicas, updated_by, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7)
		ON CONFLICT (workspace_id, app_id, environment_id, cluster_id) DO UPDATE
		SET replicas = EXCLUDED.replicas, updated_by = EXCLUDED.updated_by, updated_at = EXCLUDED.updated_at`,
		workspaceID, appID, environmentID, target.ClusterID, replicas, actor.UserID, s.now()); err != nil {
		result["state"] = "failed"
		result["detail"] = "副本已调整但已确认基线写入失败，后续发布需要重新确认"
		result["error"] = map[string]any{"code": "unavailable", "stage": "verifying_health"}
		return result
	}
	return result
}

// ListChanges returns the change history for an app environment (release/rollback/retry/restart/scale).
func (s *Service) ListChanges(ctx context.Context, workspaceID, appID string, filter ChangeFilter) ([]Change, error) {
	if !isUUID(appID) {
		return nil, errInvalid("app_id", "")
	}
	limit := filter.Limit
	// Pagination window: callers may request offset+limit+1 to detect "more", so keep only
	// a technical cap against unbounded memory instead of clamping back to the default 50.
	if limit <= 0 {
		limit = 50
	}
	if limit > listWindowMax {
		limit = listWindowMax
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id::text, app_id::text, environment_id::text, kind, state,
		       coalesce(release_id::text, ''), actor_kind, actor_id::text,
		       coalesce(agent_run_id::text, ''), target, result, trace_id, started_at, finished_at
		FROM app_env_changes
		WHERE workspace_id = $1 AND app_id = $2
		  AND ($3 = '' OR environment_id = NULLIF($3,'')::uuid)
		ORDER BY started_at DESC LIMIT $4`, workspaceID, appID, filter.EnvironmentID, limit)
	if err != nil {
		return nil, errUnavailable("")
	}
	defer rows.Close()
	out := make([]Change, 0, limit)
	for rows.Next() {
		item, err := scanChange(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, errUnavailable("")
	}
	return out, nil
}

func (s *Service) loadChange(ctx context.Context, workspaceID, appID, changeID string) (Change, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id::text, app_id::text, environment_id::text, kind, state,
		       coalesce(release_id::text, ''), actor_kind, actor_id::text,
		       coalesce(agent_run_id::text, ''), target, result, trace_id, started_at, finished_at
		FROM app_env_changes WHERE workspace_id = $1 AND app_id = $2 AND id = $3`,
		workspaceID, appID, changeID)
	if err != nil {
		return Change{}, errUnavailable("")
	}
	defer rows.Close()
	if !rows.Next() {
		return Change{}, errNotFound("change_not_found")
	}
	item, err := scanChange(rows)
	if err != nil {
		return Change{}, err
	}
	return item, nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanChange(row rowScanner) (Change, error) {
	var item Change
	var target, result []byte
	if err := row.Scan(&item.ID, &item.AppID, &item.EnvironmentID, &item.Kind, &item.State,
		&item.ReleaseID, &item.Actor.Kind, &item.Actor.ID, &item.Actor.RunID,
		&target, &result, &item.TraceID, &item.StartedAt, &item.FinishedAt); err != nil {
		return Change{}, errUnavailable("")
	}
	item.Target = unmarshaledMap(target)
	item.Result = unmarshaledMap(result)
	// Receipt signals are available only through the permission-filtered release view.
	delete(item.Result, "health_receipt")
	delete(item.Result, "health_pending")
	delete(item.Result, "health_retry")
	item.StartedAt = item.StartedAt.UTC()
	item.FinishedAt = utcPointer(item.FinishedAt)
	return item, nil
}

// selectedTarget is a target cluster for an ops action.
type selectedTarget struct {
	ClusterID string
	Cluster   string
	Namespace string
}

// selectTargets computes the target set for an ops action: must be within current effective targets; defaults to all.
func (s *Service) selectTargets(ctx context.Context, workspaceID, appID, environmentID string,
	clusterIDs []string) ([]selectedTarget, error) {
	if !isUUID(appID) {
		return nil, errInvalid("app_id", "")
	}
	if !isUUID(environmentID) {
		return nil, errInvalid("environment_id", "")
	}
	environment, err := s.infra.GetEnvironment(ctx, workspaceID, environmentID)
	if err != nil {
		return nil, err
	}
	namespaces := map[string]string{}
	names := map[string]string{}
	for _, item := range environment.Clusters {
		namespaces[item.ClusterID] = item.Namespace
		names[item.ClusterID] = item.ClusterName
	}
	effective, err := s.effectiveTargets(ctx, workspaceID, appID, environmentID)
	if err != nil {
		return nil, err
	}
	wanted := map[string]bool{}
	for _, clusterID := range clusterIDs {
		if !isUUID(clusterID) {
			return nil, errInvalid("cluster_ids", "invalid_uuid")
		}
		if !effective[clusterID] {
			return nil, errConflict("cluster_not_a_target", map[string]any{
				"cluster_id": clusterID, "detail": "该集群不是本应用环境当前生效的部署目标",
			})
		}
		wanted[clusterID] = true
	}
	ids := make([]string, 0, len(effective))
	for clusterID := range effective {
		ids = append(ids, clusterID)
	}
	sort.Strings(ids)
	out := make([]selectedTarget, 0, len(ids))
	for _, clusterID := range ids {
		if len(wanted) > 0 && !wanted[clusterID] {
			continue
		}
		namespace := namespaces[clusterID]
		if namespace == "" {
			return nil, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
				"reason": "namespace_missing", "cluster_id": clusterID,
				"detail": "环境映射中没有该集群的命名空间",
			})
		}
		out = append(out, selectedTarget{ClusterID: clusterID, Cluster: names[clusterID], Namespace: namespace})
	}
	if len(out) == 0 {
		return nil, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"reason": "no_effective_target",
			"detail": "该应用环境还没有生效的部署目标；先完成一次发布",
		})
	}
	return out, nil
}

func clusterIDsOfSelected(targets []selectedTarget) []string {
	out := make([]string, 0, len(targets))
	for _, target := range targets {
		out = append(out, target.ClusterID)
	}
	return out
}

// Instances returns the instance list and resource samples for an app environment; missing samples and read failures are marked honestly.
func (s *Service) Instances(ctx context.Context, workspaceID, appID, environmentID string,
	filter InstanceFilter) (InstanceReport, error) {
	if !isUUID(appID) || !isUUID(environmentID) {
		return InstanceReport{}, errInvalid("app_id", "")
	}
	targets, err := s.selectTargets(ctx, workspaceID, appID, environmentID, nil)
	if err != nil {
		return InstanceReport{}, err
	}
	if filter.ClusterID != "" {
		filtered := make([]selectedTarget, 0, len(targets))
		for _, target := range targets {
			if target.ClusterID == filter.ClusterID {
				filtered = append(filtered, target)
			}
		}
		if len(filtered) == 0 {
			return InstanceReport{}, errNotFound("cluster_not_a_target")
		}
		targets = filtered
	}
	now := s.now()
	report := InstanceReport{
		AppID: appID, EnvironmentID: environmentID, ObservedAt: now,
		Clusters: make([]InstanceCluster, 0, len(targets)),
		MetricsNote: "资源采样来自集群 metrics API（metrics.k8s.io），采样时间随行给出；" +
			"缺失或过期不填零",
		Retention: s.opts.LogRetentionNote,
	}
	okClusters := 0
	for _, target := range targets {
		cluster := InstanceCluster{
			ClusterID: target.ClusterID, Cluster: target.Cluster, Namespace: target.Namespace,
			ObservedAt: now, Pods: []Instance{},
		}
		client, err := s.infra.ClusterClientFor(ctx, workspaceID, target.ClusterID)
		if err != nil {
			cluster.Error = "无法连接目标集群：" + apiReason(err, "cluster_credential_missing")
			report.Warnings = append(report.Warnings, cluster.Error)
			report.Clusters = append(report.Clusters, cluster)
			continue
		}
		unitNames := s.targetUnitWorkloadNames(ctx, workspaceID, appID, environmentID, target.ClusterID)
		pods := make([]podSummary, 0)
		var listErr error
		for _, wkName := range unitNames {
			callCtx, cancel := context.WithTimeout(ctx, client.Timeout())
			unitPods, uErr := listPodsForUnit(callCtx, client, target.Namespace, wkName)
			cancel()
			if uErr != nil {
				listErr = uErr
				break
			}
			pods = append(pods, unitPods...)
		}
		if listErr != nil {
			cluster.Error = "读取实例失败：" + listErr.Error()
			report.Warnings = append(report.Warnings, cluster.Error)
			report.Clusters = append(report.Clusters, cluster)
			continue
		}
		containers, podErr := s.podDetailsForUnits(ctx, client, target.Namespace, unitNames)
		samples, metricsErr := s.podMetrics(ctx, client, target.Namespace, appID, now)
		if podErr != nil && metricsErr != nil {
			cluster.Error = "读取实例详情与采样均失败：" + podErr.Error()
		}
		for _, pod := range pods {
			instance := Instance{
				Name: pod.Name, ClusterID: target.ClusterID, Cluster: target.Cluster,
				Namespace: target.Namespace, Phase: pod.Phase, Ready: pod.Ready,
				Restarts: pod.Restarts, Node: pod.NodeName, StartedAt: pod.StartedAt,
				Deleting: pod.Deleting, Containers: containers[pod.Name],
			}
			if instance.Containers == nil {
				instance.Containers = []ContainerState{}
			}
			if sample, ok := samples[pod.Name]; ok {
				instance.CPUMemory = sample
			} else {
				instance.CPUMemory = &ResourceSample{
					Source: "metrics.k8s.io",
					MissingReason: func() string {
						if metricsErr != nil {
							return "metrics_unavailable"
						}
						return "sample_missing"
					}(),
				}
			}
			if !matchesInstanceFilter(instance, filter) {
				continue
			}
			cluster.Pods = append(cluster.Pods, instance)
		}
		okClusters++
		report.Clusters = append(report.Clusters, cluster)
	}
	switch {
	case okClusters == len(targets) && len(targets) > 0:
		report.Completeness = "complete"
	case okClusters > 0:
		report.Completeness = "partial"
		report.Detail = "部分集群未取得实例状态，缺失部分不填零"
	default:
		report.Completeness = "missing"
		report.Detail = "没有集群返回实例状态；请检查集群连通性与凭据"
	}
	return report, nil
}

func matchesInstanceFilter(instance Instance, filter InstanceFilter) bool {
	if filter.Query != "" && !strings.Contains(strings.ToLower(instance.Name), strings.ToLower(filter.Query)) {
		return false
	}
	switch filter.State {
	case "":
		return true
	case "ready":
		return instance.Ready
	case "not_ready":
		return !instance.Ready
	case "unknown":
		return instance.Phase == "" || instance.Phase == "Unknown"
	default:
		return true
	}
}

// getActiveWorkload resolves an existing Deployment or StatefulSet object by name.
func getActiveWorkload(ctx context.Context, client *infra.ClusterClient, namespace, name string) (map[string]any, string, string, bool, error) {
	depPath := deploymentPath(namespace, name)
	callCtx, cancel := context.WithTimeout(ctx, client.Timeout())
	obj, found, err := getObject(callCtx, client, depPath)
	cancel()
	if err != nil {
		return nil, "", "", false, err
	}
	if found {
		return obj, app.WorkloadKindDeployment, depPath, true, nil
	}
	stsPath := statefulsetPath(namespace, name)
	callCtx, cancel = context.WithTimeout(ctx, client.Timeout())
	obj, found, err = getObject(callCtx, client, stsPath)
	cancel()
	if err != nil {
		return nil, "", "", false, err
	}
	if found {
		return obj, app.WorkloadKindStatefulSet, stsPath, true, nil
	}
	return nil, "", "", false, nil
}

func (s *Service) targetUnitWorkloadNames(ctx context.Context, workspaceID, appID, environmentID, clusterID string) []string {
	primary := namesForApp(appID).Deployment
	names := []string{primary}
	workload := s.loadTargetWorkload(ctx, workspaceID, appID, environmentID, clusterID)
	rawComps, _ := workload["components"].([]any)
	for _, raw := range rawComps {
		comp, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if wkName, _ := comp["workload_name"].(string); wkName != "" && wkName != primary {
			names = append(names, wkName)
		}
	}
	return names
}

func (s *Service) podDetailsForUnits(ctx context.Context, client *infra.ClusterClient, namespace string, workloadNames []string) (map[string][]ContainerState, error) {
	out := map[string][]ContainerState{}
	for _, wkName := range workloadNames {
		selector := unitPodSelector(wkName)
		part, err := s.podDetailsWithSelector(ctx, client, namespace, selector)
		if err != nil {
			return nil, err
		}
		for k, v := range part {
			out[k] = v
		}
	}
	return out, nil
}

func (s *Service) podDetailsWithSelector(ctx context.Context, client *infra.ClusterClient, namespace, selector string) (map[string][]ContainerState, error) {
	var list struct {
		Items []map[string]any `json:"items"`
	}
	query := url.Values{}
	query.Set("labelSelector", selector)
	callCtx, cancel := context.WithTimeout(ctx, client.Timeout())
	defer cancel()
	status, err := client.Do(callCtx, http.MethodGet,
		"/api/v1/namespaces/"+namespace+"/pods?"+query.Encode(), nil, &list)
	if err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 {
		return nil, fmt.Errorf("读取实例返回 HTTP %d", status)
	}
	out := map[string][]ContainerState{}
	for _, item := range list.Items {
		name := metadataString(item, "name")
		status, _ := item["status"].(map[string]any)
		raw, _ := status["containerStatuses"].([]any)
		containers := make([]ContainerState, 0, len(raw))
		for _, entry := range raw {
			container, ok := entry.(map[string]any)
			if !ok {
				continue
			}
			state := ContainerState{}
			state.Name, _ = container["name"].(string)
			state.Ready, _ = container["ready"].(bool)
			if restarts, ok := container["restartCount"].(float64); ok {
				state.Restarts = int(restarts)
			}
			if rawState, ok := container["state"].(map[string]any); ok {
				if waiting, ok := rawState["waiting"].(map[string]any); ok {
					state.Reason, _ = waiting["reason"].(string)
				}
			}
			containers = append(containers, state)
		}
		out[name] = containers
	}
	return out, nil
}

// podMetrics reads one resource sample; an empty map means no sample (not treated as 0).
func (s *Service) podMetrics(ctx context.Context, client *infra.ClusterClient, namespace, appID string,
	now time.Time) (map[string]*ResourceSample, error) {
	var list struct {
		Items []struct {
			Metadata struct {
				Name      string `json:"name"`
				Timestamp string `json:"timestamp"`
			} `json:"metadata"`
			Timestamp  string `json:"timestamp"`
			Containers []struct {
				Usage struct {
					CPU    string `json:"cpu"`
					Memory string `json:"memory"`
				} `json:"usage"`
			} `json:"containers"`
		} `json:"items"`
	}
	query := url.Values{}
	// Sample every unit of the app (primary and components) through the platform labels.
	query.Set("labelSelector", managedByLabel+"="+managedByValue+","+appIDLabel+"="+appID+","+componentLabel+"!=pre-deploy")
	callCtx, cancel := context.WithTimeout(ctx, client.Timeout())
	defer cancel()
	status, err := client.Do(callCtx, http.MethodGet,
		"/apis/metrics.k8s.io/v1beta1/namespaces/"+namespace+"/pods?"+query.Encode(), nil, &list)
	if err != nil {
		return nil, err
	}
	switch {
	case status == http.StatusNotFound || status == http.StatusForbidden || status >= 500:
		return nil, fmt.Errorf("metrics API 不可用（HTTP %d）", status)
	case status < 200 || status >= 300:
		return nil, fmt.Errorf("metrics API 返回 HTTP %d", status)
	}
	out := make(map[string]*ResourceSample, len(list.Items))
	for _, item := range list.Items {
		sample := &ResourceSample{Source: "metrics.k8s.io"}
		timestamp := item.Timestamp
		if timestamp == "" {
			timestamp = item.Metadata.Timestamp
		}
		if timestamp != "" {
			if parsed, err := time.Parse(time.RFC3339, timestamp); err == nil {
				utc := parsed.UTC()
				sample.SampledAt = &utc
				sample.Stale = now.Sub(utc) > s.opts.MetricsSampleTTL
			}
		}
		valid := true
		var cpuTotal, memoryTotal int64
		for _, container := range item.Containers {
			cpu, cpuOK := parseQuantity(container.Usage.CPU, false)
			memory, memoryOK := parseQuantity(container.Usage.Memory, true)
			if !cpuOK || !memoryOK {
				valid = false
				break
			}
			cpuTotal += cpu
			memoryTotal += memory
		}
		if !valid || sample.SampledAt == nil {
			// Unparsable means no usable sample: do not zero-fill; keep the reason for the UI to handle by code.
			sample.MissingReason = "sample_unparsable"
		} else {
			sample.CPURequestedMillicores = &cpuTotal
			sample.MemoryBytes = &memoryTotal
		}
		out[item.Metadata.Name] = sample
	}
	return out, nil
}

// LogQuery is an instance log query. When Follow is true the caller streams the response.
type LogQuery struct {
	ClusterID string
	Pod       string
	Container string
	Tail      int
	Since     string
	Keyword   string
	Follow    bool
}

// LogLine is one log line: the timestamp comes from kubelet timestamps=true; the text is not translated or rewritten.
type LogLine struct {
	Timestamp string `json:"timestamp,omitempty"`
	Text      string `json:"text"`
}

// LogPage is one log query result. truncated means a line/byte limit was reached, not that logs are complete.
type LogPage struct {
	Pod           string    `json:"pod"`
	ClusterID     string    `json:"cluster_id"`
	Namespace     string    `json:"namespace"`
	Container     string    `json:"container"`
	Lines         []LogLine `json:"lines"`
	Returned      int       `json:"returned"`
	Truncated     bool      `json:"truncated"`
	NextSince     string    `json:"next_since,omitempty"`
	RetentionNote string    `json:"retention_note"`
	ObservedAt    time.Time `json:"observed_at"`
}

// resolveLogTarget validates the log query target (cluster, namespace, pod name) to prevent path injection.
func (s *Service) resolveLogTarget(ctx context.Context, workspaceID, appID, environmentID string,
	q LogQuery) (selectedTarget, string, error) {
	if !dnsSubdomainPattern.MatchString(q.Pod) || len(q.Pod) > 253 {
		return selectedTarget{}, "", errInvalid("pod", "must_be_dns1123_subdomain")
	}
	container := q.Container
	if container == "" {
		container = "app"
	}
	if !dnsLabelPattern.MatchString(container) || len(container) > 63 {
		return selectedTarget{}, "", errInvalid("container", "must_be_dns1123_label")
	}
	targets, err := s.selectTargets(ctx, workspaceID, appID, environmentID, nil)
	if err != nil {
		return selectedTarget{}, "", err
	}
	if q.ClusterID != "" {
		for _, target := range targets {
			if target.ClusterID == q.ClusterID {
				return target, container, nil
			}
		}
		return selectedTarget{}, "", errNotFound("cluster_not_a_target")
	}
	if len(targets) != 1 {
		return selectedTarget{}, "", v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"reason":  "cluster_id_required",
			"detail":  "该应用环境有多个部署目标，查询实例日志必须指定 cluster_id",
			"targets": clusterIDsOfSelected(targets),
		})
	}
	return targets[0], container, nil
}

// logPath builds the kubelet Pod log request; follow and catch-up share the same path and parameters.
func logPath(namespace, pod, container string, q LogQuery, tail int) string {
	query := url.Values{}
	query.Set("container", container)
	query.Set("timestamps", "true")
	if tail > 0 {
		query.Set("tailLines", strconv.Itoa(tail))
	}
	if q.Since != "" {
		query.Set("sinceTime", q.Since)
	}
	if q.Follow {
		query.Set("follow", "true")
	}
	return "/api/v1/namespaces/" + namespace + "/pods/" + pod + "/log?" + query.Encode()
}

// Stable reason codes for instance logs (machine codes; the UI localizes by code, never parses free text).
//
// Classification uses only the error type and registered APIError details.reason: timeout, cancel,
// forbidden, line limit and broken stream each get their own code, never substring guessing.
const (
	// LogReasonForbidden: the cluster refused to read instance logs (insufficient RBAC/credentials). Not retryable; needs admin grant.
	LogReasonForbidden = "log_forbidden"
	// LogReasonTimeout: reading/following timed out within the window. Retryable.
	LogReasonTimeout = "log_stream_timeout"
	// LogReasonCanceled: the caller canceled (including closing the follow).
	LogReasonCanceled = "log_stream_canceled"
	// LogReasonTruncated: follow hit the line limit; narrow the time window or keyword and follow again.
	LogReasonTruncated = "log_stream_truncated"
	// LogReasonBroken: upstream stream broke/read error (not timeout, cancel, forbidden or line limit).
	LogReasonBroken = "log_stream_broken"
	// LogReasonUnavailable: the cluster returned another non-2xx (including 5xx). Retryable.
	LogReasonUnavailable = "log_unavailable"
	// LogReasonClusterUnreachable: cannot reach the cluster (network or credentials unavailable). Retryable.
	LogReasonClusterUnreachable = "cluster_unreachable"
)

// logTimeoutOrCanceled preserves timeout/cancel as their own types and reason codes.
// ok=false means neither, and the caller handles it as "broken/unreachable".
func logTimeoutOrCanceled(err error) (error, bool) {
	switch {
	case errors.Is(err, context.Canceled):
		return v1.NewAPIError(v1.ErrUnavailable, map[string]any{
			"reason": LogReasonCanceled, "detail": "日志读取已被调用方取消",
		}), true
	case isTimeoutError(err):
		return v1.NewAPIError(v1.ErrTimeout, map[string]any{
			"reason": LogReasonTimeout, "detail": "读取实例日志超时，请稍后重试",
		}), true
	}
	return nil, false
}

// isTimeoutError detects timeouts, including actual HTTP body timeouts.
//
// The `*http.httpError` returned by `http.Client.Timeout` while reading the body only implements
// `Timeout() bool` and does not satisfy `errors.Is(context.DeadlineExceeded)`; errors.Is alone would
// classify it as "broken". This uses the type interface, not error text.
func isTimeoutError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded) {
		return true
	}
	var timeout interface{ Timeout() bool }
	return errors.As(err, &timeout) && timeout.Timeout()
}

// logOpenError separates "cluster unreachable" from timeout/cancel; only the latter has retry semantics.
func logOpenError(err error) error {
	if mapped, ok := logTimeoutOrCanceled(err); ok {
		return mapped
	}
	return v1.NewAPIError(v1.ErrUnavailable, map[string]any{
		"reason": LogReasonClusterUnreachable, "detail": "读取实例日志失败",
	})
}

// logReadError maps mid-follow read errors to broken stream; timeout/cancel keep their own reasons.
func logReadError(err error) error {
	if mapped, ok := logTimeoutOrCanceled(err); ok {
		return mapped
	}
	return v1.NewAPIError(v1.ErrUnavailable, map[string]any{
		"reason": LogReasonBroken, "detail": "日志跟随已断开，请重新连接",
	})
}

// logStatusError maps non-2xx cluster responses to stable reasons:
// 401/403 are permission issues (not retryable), 404 means the target is missing, the rest (incl. 5xx/504) are retryable.
func logStatusError(status int) error {
	switch {
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return v1.NewAPIError(v1.ErrForbidden, map[string]any{
			"reason":      LogReasonForbidden,
			"detail":      fmt.Sprintf("集群拒绝读取实例日志（HTTP %d）；请确认集群 RBAC 允许 pods/log", status),
			"http_status": status,
		})
	case status == http.StatusNotFound:
		return errNotFound("pod_or_container_not_found")
	default:
		return v1.NewAPIError(v1.ErrUnavailable, map[string]any{
			"reason":      LogReasonUnavailable,
			"detail":      fmt.Sprintf("读取实例日志返回 HTTP %d", status),
			"http_status": status,
		})
	}
}

// ClassifyLogStreamError classifies a log stream interruption as (stable reason, error code, retryable).
//
// Only types and registered APIError details.reason are inspected, never free text:
//   - APIError (e.g. line limit log_stream_truncated, forbidden log_forbidden, not found) → pass through reason and code;
//   - timeout (context deadline or the Timeout() type of an actual HTTP body timeout) → log_stream_timeout;
//   - context.Canceled → log_stream_canceled (caller canceled; do not suggest retry);
//   - anything else → log_stream_broken (upstream stream broke).
func ClassifyLogStreamError(err error) (string, v1.ErrorCode, bool) {
	if err == nil {
		return "", v1.ErrUnavailable, false
	}
	var apiErr v1.APIError
	if errors.As(err, &apiErr) {
		code := apiErr.Code
		if code == "" {
			code = v1.ErrUnavailable
		}
		if reason, ok := apiErr.Details["reason"].(string); ok && reason != "" {
			return reason, code, v1.Retryable(code)
		}
		return string(code), code, v1.Retryable(code)
	}
	switch {
	case errors.Is(err, context.Canceled):
		return LogReasonCanceled, v1.ErrUnavailable, false
	case isTimeoutError(err):
		return LogReasonTimeout, v1.ErrTimeout, v1.Retryable(v1.ErrTimeout)
	}
	return LogReasonBroken, v1.ErrUnavailable, v1.Retryable(v1.ErrUnavailable)
}

// Logs reads logs once (no follow), filters by keyword, and includes retention and truncation notes.
func (s *Service) Logs(ctx context.Context, workspaceID, appID, environmentID string, q LogQuery) (LogPage, error) {
	target, container, err := s.resolveLogTarget(ctx, workspaceID, appID, environmentID, q)
	if err != nil {
		return LogPage{}, err
	}
	client, err := s.infra.ClusterClientFor(ctx, workspaceID, target.ClusterID)
	if err != nil {
		return LogPage{}, err
	}
	tail := q.Tail
	if tail <= 0 || tail > s.opts.MaxLogLines {
		tail = s.opts.MaxLogLines
	}
	callCtx, cancel := context.WithTimeout(ctx, client.Timeout())
	defer cancel()
	body, status, err := client.Stream(callCtx, logPath(target.Namespace, q.Pod, container, q, tail))
	if err != nil {
		return LogPage{}, logOpenError(err)
	}
	defer func() {
		if body != nil {
			_ = body.Close()
		}
	}()
	if status < 200 || status >= 300 {
		return LogPage{}, logStatusError(status)
	}
	page := LogPage{
		Pod: q.Pod, ClusterID: target.ClusterID, Namespace: target.Namespace, Container: container,
		RetentionNote: s.opts.LogRetentionNote, ObservedAt: s.now(),
	}
	lines, truncated, err := readLogLines(body, s.opts.MaxLogLines, q.Keyword)
	if err != nil {
		if mapped, ok := logTimeoutOrCanceled(err); ok {
			return LogPage{}, mapped
		}
		return LogPage{}, v1.NewAPIError(v1.ErrUnavailable, map[string]any{
			"reason": LogReasonBroken, "detail": "日志读取中断，已返回部分内容",
			"returned": len(lines),
		})
	}
	page.Lines = lines
	page.Returned = len(lines)
	page.Truncated = truncated
	if len(lines) > 0 {
		page.NextSince = lines[len(lines)-1].Timestamp
	}
	return page, nil
}

// readLogLines parses kubelet timestamps output (RFC3339Nano + space + text).
func readLogLines(reader io.Reader, maxLines int, keyword string) ([]LogLine, bool, error) {
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 64*1024), maxLogBytes)
	lines := make([]LogLine, 0, 64)
	lowerKeyword := strings.ToLower(keyword)
	truncated := false
	for scanner.Scan() {
		line := scanner.Text()
		parsed := parseLogLine(line)
		if keyword != "" && !strings.Contains(strings.ToLower(parsed.Text), lowerKeyword) {
			continue
		}
		if len(lines) >= maxLines {
			truncated = true
			continue
		}
		lines = append(lines, parsed)
	}
	if err := scanner.Err(); err != nil {
		return lines, truncated, err
	}
	return lines, truncated, nil
}

func parseLogLine(line string) LogLine {
	index := strings.IndexByte(line, ' ')
	if index <= 0 {
		return LogLine{Text: line}
	}
	candidate := line[:index]
	if _, err := time.Parse(time.RFC3339Nano, candidate); err != nil {
		return LogLine{Text: line}
	}
	return LogLine{Timestamp: candidate, Text: line[index+1:]}
}

// StreamLogs follows instance logs: emits line by line, and the caller closes a broken stream with a stable reason.
// Reconnects use the last line timestamp as since, avoiding duplicates without losing intermediate content.
func (s *Service) StreamLogs(ctx context.Context, workspaceID, appID, environmentID string, q LogQuery,
	emit func(LogLine) error) error {
	target, container, err := s.resolveLogTarget(ctx, workspaceID, appID, environmentID, q)
	if err != nil {
		return err
	}
	client, err := s.infra.ClusterClientFor(ctx, workspaceID, target.ClusterID)
	if err != nil {
		return err
	}
	body, status, err := client.Stream(ctx, logPath(target.Namespace, q.Pod, container, q, 200))
	if err != nil {
		return logOpenError(err)
	}
	defer func() {
		if body != nil {
			_ = body.Close()
		}
	}()
	if status < 200 || status >= 300 {
		return logStatusError(status)
	}
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 64*1024), maxLogBytes)
	count := 0
	lowerKeyword := strings.ToLower(q.Keyword)
	for scanner.Scan() {
		parsed := parseLogLine(scanner.Text())
		if q.Keyword != "" && !strings.Contains(strings.ToLower(parsed.Text), lowerKeyword) {
			continue
		}
		count++
		if count > s.opts.MaxLogLines {
			return v1.NewAPIError(v1.ErrUnavailable, map[string]any{
				"reason": LogReasonTruncated,
				"detail": fmt.Sprintf("跟随日志超过 %d 行上限；请缩小时间窗或关键词后重新跟随", s.opts.MaxLogLines),
			})
		}
		if err := emit(parsed); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			// Timeout/cancel is an end caused by the caller or the time window, not a broken stream.
			return logReadError(err)
		}
	}
	if err := scanner.Err(); err != nil {
		return logReadError(err)
	}
	if err := ctx.Err(); err != nil {
		return logReadError(err)
	}
	// A normal upstream end (or no logs at all) is not an error: the caller closes with an eof frame.
	return nil
}

// InFlight implements the DeployTargets interface: returns queued/in-flight releases and ops changes
// that reference the target clusters. ok=false means it cannot be verified (query failed) and must be treated as unverifiable.
func (s *Service) InFlight(ctx context.Context, req infra.InFlightRequest) ([]infra.Dependency, bool, error) {
	if s.pool == nil {
		return nil, false, nil
	}
	rows, err := s.pool.Query(ctx, `
		SELECT DISTINCT r.id::text, r.state, r.app_id::text
		FROM releases r JOIN release_targets t ON t.release_id = r.id
		WHERE r.workspace_id = $1 AND r.state IN ('created', 'deploying')
		  AND ($2 = '' OR r.environment_id = NULLIF($2,'')::uuid)
		  AND (coalesce(cardinality($3::uuid[]), 0) = 0 OR t.cluster_id = ANY($3::uuid[]))`,
		req.WorkspaceID, req.EnvironmentID, req.ClusterIDs)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	out := make([]infra.Dependency, 0)
	for rows.Next() {
		var id, state, appID string
		if err := rows.Scan(&id, &state, &appID); err != nil {
			return nil, false, err
		}
		out = append(out, infra.Dependency{
			Kind: "release", ID: id, Name: appID, State: state,
			Detail: "在途发布引用目标集群，需等待其结束后再解除/销毁",
		})
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	rows.Close()
	changeRows, err := s.pool.Query(ctx, `
		SELECT id::text, kind, state, app_id::text
		FROM app_env_changes
		WHERE workspace_id = $1 AND state = 'running'
		  AND ($2 = '' OR environment_id = NULLIF($2,'')::uuid)`,
		req.WorkspaceID, req.EnvironmentID)
	if err != nil {
		return nil, false, err
	}
	defer changeRows.Close()
	for changeRows.Next() {
		var id, kind, state, appID string
		if err := changeRows.Scan(&id, &kind, &state, &appID); err != nil {
			return nil, false, err
		}
		out = append(out, infra.Dependency{
			Kind: "change", ID: id, Name: appID, State: state,
			Detail: "在途应用环境变更（" + kind + "），需等待其结束",
		})
	}
	if err := changeRows.Err(); err != nil {
		return nil, false, err
	}
	return out, true, nil
}

// RetentionNote describes the log retention bound (from instance-local rotation, not managed by the platform).
func (s *Service) RetentionNote() string { return s.opts.LogRetentionNote }
