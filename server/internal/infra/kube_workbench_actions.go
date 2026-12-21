package infra

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// ScaleKubeWorkload updates spec.replicas on a Deployment or StatefulSet.
func (s *Service) ScaleKubeWorkload(ctx context.Context, workspaceID, clusterID, actorID string, in KubeWorkloadScaleInput, meta RequestMeta) error {
	kind := strings.ToLower(strings.TrimSpace(in.Kind))
	if kind != "deployments" && kind != "statefulsets" {
		return errInvalid("kind", "must_be_deployments_or_statefulsets")
	}
	ns := strings.TrimSpace(in.Namespace)
	name := strings.TrimSpace(in.Name)
	if validateNamespace(ns) != nil {
		return errInvalid("namespace", "invalid")
	}
	if !validateKubeIdentifier(name) {
		return errInvalid("name", "invalid")
	}
	if in.Replicas < 0 || in.Replicas > 1000 {
		return errInvalid("replicas", "out_of_range")
	}
	client, err := s.ClusterClientFor(ctx, workspaceID, clusterID)
	if err != nil {
		return err
	}
	spec := kubeResourceSpecs[kind]
	body := fmt.Sprintf(`{"spec":{"replicas":%d}}`, in.Replicas)
	callCtx, cancel := context.WithTimeout(ctx, client.Timeout())
	defer cancel()
	status, payload, err := client.DoRaw(callCtx, http.MethodPatch, spec.itemPath(ns, name), []byte(body), "application/merge-patch+json", 1<<20)
	if err != nil {
		return kubeTransportError(err)
	}
	if status < 200 || status >= 300 {
		return kubeHTTPError(status, payload, kind)
	}
	s.recordKubeAudit(ctx, workspaceID, actorID, "infra.k8s.workload_scale", clusterID, map[string]any{
		"kind": kind, "namespace": ns, "name": name, "replicas": in.Replicas,
	}, meta)
	return nil
}

// RestartKubeWorkload triggers a rolling restart by patching the pod template restartedAt annotation.
func (s *Service) RestartKubeWorkload(ctx context.Context, workspaceID, clusterID, actorID string, in KubeWorkloadRestartInput, meta RequestMeta) error {
	kind := strings.ToLower(strings.TrimSpace(in.Kind))
	if kind != "deployments" && kind != "statefulsets" && kind != "daemonsets" {
		return errInvalid("kind", "unsupported_restart_kind")
	}
	ns := strings.TrimSpace(in.Namespace)
	name := strings.TrimSpace(in.Name)
	if validateNamespace(ns) != nil {
		return errInvalid("namespace", "invalid")
	}
	if !validateKubeIdentifier(name) {
		return errInvalid("name", "invalid")
	}
	client, err := s.ClusterClientFor(ctx, workspaceID, clusterID)
	if err != nil {
		return err
	}
	spec := kubeResourceSpecs[kind]
	restartedAt := s.now().UTC().Format(time.RFC3339)
	patch, _ := json.Marshal(map[string]any{
		"spec": map[string]any{
			"template": map[string]any{
				"metadata": map[string]any{
					"annotations": map[string]string{
						"kubectl.kubernetes.io/restartedAt": restartedAt,
					},
				},
			},
		},
	})
	callCtx, cancel := context.WithTimeout(ctx, client.Timeout())
	defer cancel()
	status, payload, err := client.DoRaw(callCtx, http.MethodPatch, spec.itemPath(ns, name), patch, "application/merge-patch+json", 1<<20)
	if err != nil {
		return kubeTransportError(err)
	}
	if status < 200 || status >= 300 {
		return kubeHTTPError(status, payload, kind)
	}
	s.recordKubeAudit(ctx, workspaceID, actorID, "infra.k8s.workload_restart", clusterID, map[string]any{
		"kind": kind, "namespace": ns, "name": name, "restarted_at": restartedAt,
	}, meta)
	return nil
}

// SetKubeNodeSchedulable cordons or uncordons a Kubernetes node and keeps the platform node record in sync.
func (s *Service) SetKubeNodeSchedulable(ctx context.Context, workspaceID, clusterID, actorID string, in KubeNodeCordonInput, meta RequestMeta) error {
	nodeName := strings.TrimSpace(in.NodeName)
	if !validateKubeIdentifier(nodeName) {
		return errInvalid("node_name", "invalid")
	}
	client, err := s.ClusterClientFor(ctx, workspaceID, clusterID)
	if err != nil {
		return err
	}
	body := fmt.Sprintf(`{"spec":{"unschedulable":%t}}`, in.Unschedulable)
	callCtx, cancel := context.WithTimeout(ctx, client.Timeout())
	defer cancel()
	status, payload, err := client.DoRaw(callCtx, http.MethodPatch, "/api/v1/nodes/"+url.PathEscape(nodeName), []byte(body), "application/merge-patch+json", 1<<20)
	if err != nil {
		return kubeTransportError(err)
	}
	if status < 200 || status >= 300 {
		return kubeHTTPError(status, payload, "nodes")
	}
	if s.pool != nil {
		_, _ = s.pool.Exec(ctx, `
			UPDATE cluster_nodes
			SET schedulable = $4,
			    state = CASE
			        WHEN $4 AND state = 'drained' THEN CASE WHEN ready THEN 'ready' ELSE 'not_ready' END
			        ELSE state
			    END,
			    drained_at = CASE WHEN $4 AND state = 'drained' THEN NULL ELSE drained_at END,
			    updated_at = $5, version = version + 1
			WHERE workspace_id = $1 AND cluster_id = $2 AND name = $3`,
			workspaceID, clusterID, nodeName, !in.Unschedulable, s.now())
	}
	action := "infra.k8s.node_uncordon"
	if in.Unschedulable {
		action = "infra.k8s.node_cordon"
	}
	s.recordKubeAudit(ctx, workspaceID, actorID, action, clusterID, map[string]any{
		"node_name": nodeName, "unschedulable": in.Unschedulable,
	}, meta)
	return nil
}

// CreateKubeNamespace creates a new namespace directly on the cluster.
func (s *Service) CreateKubeNamespace(ctx context.Context, workspaceID, clusterID, actorID string, in KubeNamespaceCreateInput, meta RequestMeta) (map[string]any, error) {
	name := strings.TrimSpace(in.Name)
	if err := validateNamespace(name); err != nil {
		return nil, err
	}
	client, err := s.ClusterClientFor(ctx, workspaceID, clusterID)
	if err != nil {
		return nil, err
	}
	metadata := map[string]any{"name": name}
	if len(in.Labels) > 0 {
		metadata["labels"] = in.Labels
	}
	body, _ := json.Marshal(map[string]any{
		"apiVersion": "v1",
		"kind":       "Namespace",
		"metadata":   metadata,
	})
	callCtx, cancel := context.WithTimeout(ctx, client.Timeout())
	defer cancel()
	status, payload, err := client.DoRaw(callCtx, http.MethodPost, "/api/v1/namespaces", body, "application/json", 1<<20)
	if err != nil {
		return nil, kubeTransportError(err)
	}
	if status < 200 || status >= 300 {
		return nil, kubeHTTPError(status, payload, "namespaces")
	}
	s.recordKubeAudit(ctx, workspaceID, actorID, "infra.k8s.namespace_create", clusterID, map[string]any{
		"name": name,
	}, meta)
	var created map[string]any
	_ = json.Unmarshal(payload, &created)
	return summarizeResource("namespaces", created, nil), nil
}

// TriggerKubeCronJob creates a one-off Job from a CronJob's jobTemplate.
func (s *Service) TriggerKubeCronJob(ctx context.Context, workspaceID, clusterID, actorID string, in KubeCronJobTriggerInput, meta RequestMeta) (map[string]any, error) {
	ns := strings.TrimSpace(in.Namespace)
	name := strings.TrimSpace(in.Name)
	if validateNamespace(ns) != nil {
		return nil, errInvalid("namespace", "invalid")
	}
	if !validateKubeIdentifier(name) {
		return nil, errInvalid("name", "invalid")
	}
	client, err := s.ClusterClientFor(ctx, workspaceID, clusterID)
	if err != nil {
		return nil, err
	}
	callCtx, cancel := context.WithTimeout(ctx, client.Timeout())
	defer cancel()
	status, payload, err := client.DoRaw(callCtx, http.MethodGet, kubeResourceSpecs["cronjobs"].itemPath(ns, name), nil, "", 2<<20)
	if err != nil {
		return nil, kubeTransportError(err)
	}
	if status < 200 || status >= 300 {
		return nil, kubeHTTPError(status, payload, "cronjobs")
	}
	var cronObj map[string]any
	if err := json.Unmarshal(payload, &cronObj); err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "cluster_response_invalid"})
	}
	jobTemplate, _ := nestedValue(cronObj, "spec", "jobTemplate").(map[string]any)
	jobSpec, _ := jobTemplate["spec"].(map[string]any)
	if jobSpec == nil {
		return nil, errConflict("cronjob_template_missing", nil)
	}
	suffix := fmt.Sprintf("-manual-%d", s.now().Unix())
	jobName := name
	if len(jobName)+len(suffix) > 63 {
		jobName = strings.TrimRight(jobName[:63-len(suffix)], "-.")
	}
	if jobName == "" {
		jobName = "job"
	}
	jobName += suffix
	jobMetadata := map[string]any{
		"name":      jobName,
		"namespace": ns,
	}
	templateMeta, _ := jobTemplate["metadata"].(map[string]any)
	if labels := stringMapFrom(templateMeta["labels"]); len(labels) > 0 {
		jobMetadata["labels"] = labels
	}
	annotations := stringMapFrom(templateMeta["annotations"])
	annotations["cronjob.kubernetes.io/instantiate"] = "manual"
	jobMetadata["annotations"] = annotations
	jobPayload, _ := json.Marshal(map[string]any{
		"apiVersion": "batch/v1",
		"kind":       "Job",
		"metadata":   jobMetadata,
		"spec":       jobSpec,
	})
	createStatus, createBody, createErr := client.DoRaw(callCtx, http.MethodPost, kubeResourceSpecs["jobs"].listPath(ns), jobPayload, "application/json", 2<<20)
	if createErr != nil {
		return nil, kubeTransportError(createErr)
	}
	if createStatus < 200 || createStatus >= 300 {
		return nil, kubeHTTPError(createStatus, createBody, "jobs")
	}
	s.recordKubeAudit(ctx, workspaceID, actorID, "infra.k8s.cronjob_trigger", clusterID, map[string]any{
		"namespace": ns, "cronjob": name, "job": jobName,
	}, meta)
	var created map[string]any
	_ = json.Unmarshal(createBody, &created)
	return summarizeResource("jobs", created, nil), nil
}
