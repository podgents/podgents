package infra

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

func (s *Service) beginControlPlaneOperation(ctx context.Context, workspaceID, clusterID, actorID, kind, nodeID string, target map[string]any, stepNames []string, meta RequestMeta) (string, Operation, error) {
	steps := make([]stepSpec, 0, len(stepNames))
	for _, name := range stepNames {
		steps = append(steps, stepSpec{Name: name})
	}
	operationID, err := sqlkit.WithTxValue(ctx, s.pool, func(tx pgx.Tx) (string, error) {
		return s.createOperation(ctx, tx, workspaceID, actorID, operationSpec{
			Kind:      kind,
			State:     v1.InfraOpRunning,
			ClusterID: clusterID,
			NodeID:    nodeID,
			Target:    target,
			Steps:     steps,
		}, meta)
	})
	if err != nil {
		return "", Operation{}, mapTxError(err)
	}
	operation, err := s.GetOperation(ctx, workspaceID, operationID)
	if err != nil {
		return "", Operation{}, err
	}
	return operationID, operation, nil
}

func (s *Service) finishControlPlaneStep(ctx context.Context, workspaceID, operationID, stepName, detail string, result map[string]any) {
	_ = sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		now := s.now()
		if _, err := tx.Exec(ctx, `
			UPDATE infra_operation_steps SET state = 'succeeded', result = $3, finished_at = $4, updated_at = $4,
			       started_at = coalesce(started_at, $4)
			WHERE operation_id = $1 AND name = $2 AND state = 'queued'`,
			operationID, stepName, marshaled(result), now); err != nil {
			return err
		}
		return s.appendLogTx(ctx, tx, operationID, "info", stepName, detail, map[string]any{"state": "succeeded"})
	})
}

// finishFailedControlPlane records a step/operation failure and syncs cluster/node state.
func (s *Service) finishFailedControlPlane(ctx context.Context, workspaceID, operationID, stepName, code, detail string, blockers ...map[string]any) (Operation, error) {
	if err := sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		now := s.now()
		failure := Failure{Stage: stepName, Code: code, Message: detail, At: now}
		result := map[string]any{}
		if len(blockers) > 0 {
			result["blockers"] = blockers
		}
		if _, err := tx.Exec(ctx, `
			UPDATE infra_operation_steps SET state = 'failed', error = $3, result = $4,
			       finished_at = $5, updated_at = $5
			WHERE operation_id = $1 AND name = $2`, operationID, stepName,
			marshaled(failure), marshaled(result), now); err != nil {
			return errUnavailable("")
		}
		if err := s.appendLogTx(ctx, tx, operationID, "error", stepName, detail, result); err != nil {
			return errUnavailable("")
		}
		if _, err := tx.Exec(ctx, `
			UPDATE infra_operation_steps SET state = 'skipped', finished_at = $2, updated_at = $2
			WHERE operation_id = $1 AND state = 'queued'`, operationID, now); err != nil {
			return errUnavailable("")
		}
		state, err := s.refreshOperation(ctx, tx, operationID)
		if err != nil {
			return errUnavailable("")
		}
		return s.applyOperationOutcome(ctx, tx, workspaceID, operationID, state)
	}); err != nil {
		return Operation{}, mapTxError(err)
	}
	return s.GetOperation(ctx, workspaceID, operationID)
}

func (s *Service) completeControlPlaneOperation(ctx context.Context, workspaceID, operationID string) (Operation, error) {
	if err := sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		state, err := s.refreshOperation(ctx, tx, operationID)
		if err != nil {
			return errUnavailable("")
		}
		return s.applyOperationOutcome(ctx, tx, workspaceID, operationID, state)
	}); err != nil {
		return Operation{}, mapTxError(err)
	}
	return s.GetOperation(ctx, workspaceID, operationID)
}

func (s *Service) appendLog(ctx context.Context, workspaceID, operationID, level, stage, message string, attributes map[string]any) error {
	return mapTxError(sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		return s.appendLogTx(ctx, tx, operationID, level, stage, message, attributes)
	}))
}

type kubeClient struct {
	base   string
	token  string
	client HTTPDoer
}

func (s *Service) kubeClient(ctx context.Context, workspaceID, clusterID string) (*kubeClient, error) {
	var apiServer, caPEM, secretID, state string
	err := s.pool.QueryRow(ctx, `
		SELECT api_server, coalesce(ca_cert_pem, ''), coalesce(credential_secret_id::text, ''), state
		FROM clusters WHERE workspace_id = $1 AND id = $2`, workspaceID, clusterID).Scan(&apiServer, &caPEM, &secretID, &state)
	if err != nil {
		if sqlkit.IsNotFound(err) {
			return nil, errNotFound()
		}
		return nil, errUnavailable("")
	}
	if v1.ClusterState(state) == v1.ClusterDetached || v1.ClusterState(state) == v1.ClusterDestroyed {
		return nil, errConflict("cluster_not_active", map[string]any{"state": state})
	}
	token, err := s.openSecret(ctx, workspaceID, secretID)
	if err != nil {
		return nil, err
	}
	prober := &kubeProber{client: s.opts.HTTPClient, timeout: s.opts.VerifyTimeout}
	client, err := prober.clientFor(caPEM)
	if err != nil {
		return nil, errConflict("cluster_ca_invalid", nil)
	}
	return &kubeClient{base: strings.TrimRight(apiServer, "/"), token: token, client: client}, nil
}

func (c *kubeClient) do(ctx context.Context, method, path string, body []byte, contentType string) (*http.Response, error) {
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	request, err := http.NewRequestWithContext(ctx, method, c.base+path, reader)
	if err != nil {
		return nil, err
	}
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}
	if c.token != "" {
		request.Header.Set("Authorization", "Bearer "+c.token)
	}
	return c.client.Do(request)
}

func (c *kubeClient) patchUnschedulable(ctx context.Context, nodeName string, unschedulable bool) error {
	payload := fmt.Sprintf(`{"spec":{"unschedulable":%t}}`, unschedulable)
	response, err := c.do(ctx, http.MethodPatch, "/api/v1/nodes/"+url.PathEscape(nodeName), []byte(payload), "application/merge-patch+json")
	if err != nil {
		return err
	}
	defer func() { _ = response.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return fmt.Errorf("patch node returned %d", response.StatusCode)
	}
	return nil
}

func (c *kubeClient) deleteNode(ctx context.Context, nodeName string) error {
	response, err := c.do(ctx, http.MethodDelete, "/api/v1/nodes/"+url.PathEscape(nodeName), nil, "")
	if err != nil {
		return err
	}
	defer func() { _ = response.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
	if response.StatusCode == http.StatusNotFound {
		return nil
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return &kubeStatusError{Operation: "delete node", Status: response.StatusCode}
	}
	return nil
}

// kubeStatusError preserves the real HTTP status returned by the Kubernetes API server.
type kubeStatusError struct {
	Operation string
	Status    int
}

func (e *kubeStatusError) Error() string {
	return fmt.Sprintf("%s returned %d", e.Operation, e.Status)
}

type podOnNode struct {
	Namespace   string
	Name        string
	DaemonSet   bool
	Static      bool
	Terminal    bool
	Terminating bool
}

// isDrainExempt reports whether a pod should be skipped during drain eviction and live workload checks.
func (p podOnNode) isDrainExempt() bool {
	return p.DaemonSet || p.Static || p.Terminal
}

func (c *kubeClient) listPodsOnNode(ctx context.Context, nodeName string) ([]podOnNode, error) {
	path := "/api/v1/pods?fieldSelector=" + url.QueryEscape("spec.nodeName="+nodeName)
	response, err := c.do(ctx, http.MethodGet, path, nil, "")
	if err != nil {
		return nil, err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
		return nil, &kubeStatusError{Operation: "list pods", Status: response.StatusCode}
	}
	var decoded struct {
		Items []struct {
			Metadata struct {
				Name              string            `json:"name"`
				Namespace         string            `json:"namespace"`
				DeletionTimestamp *string           `json:"deletionTimestamp"`
				Annotations       map[string]string `json:"annotations"`
				OwnerReferences   []struct {
					Kind string `json:"kind"`
				} `json:"ownerReferences"`
			} `json:"metadata"`
			Status struct {
				Phase string `json:"phase"`
			} `json:"status"`
		} `json:"items"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 8<<20)).Decode(&decoded); err != nil {
		return nil, err
	}
	pods := make([]podOnNode, 0, len(decoded.Items))
	for _, item := range decoded.Items {
		pod := podOnNode{
			Namespace:   item.Metadata.Namespace,
			Name:        item.Metadata.Name,
			Static:      strings.TrimSpace(item.Metadata.Annotations["kubernetes.io/config.mirror"]) != "",
			Terminal:    item.Status.Phase == "Succeeded" || item.Status.Phase == "Failed",
			Terminating: item.Metadata.DeletionTimestamp != nil,
		}
		for _, owner := range item.Metadata.OwnerReferences {
			if owner.Kind == "DaemonSet" {
				pod.DaemonSet = true
			}
		}
		pods = append(pods, pod)
	}
	return pods, nil
}

// evictPod evicts a pod through the Eviction API; 429 indicates a PDB rejection.
func (c *kubeClient) evictPod(ctx context.Context, namespace, name string) (int, error) {
	payload, err := json.Marshal(map[string]any{
		"apiVersion": "policy/v1",
		"kind":       "Eviction",
		"metadata":   map[string]any{"name": name, "namespace": namespace},
	})
	if err != nil {
		return 0, err
	}
	response, err := c.do(ctx, http.MethodPost,
		"/api/v1/namespaces/"+url.PathEscape(namespace)+"/pods/"+url.PathEscape(name)+"/eviction",
		payload, "application/json")
	if err != nil {
		return 0, err
	}
	defer func() { _ = response.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
	return response.StatusCode, nil
}
