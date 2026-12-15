package infra

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/podgents/podgents/server/internal/audit"
)

// ClusterClient is a minimal client for the control plane to access a single cluster API
// (HTTP + cluster credentials).
//
// Release uses it to create/update Deployments, Services and Secrets on the target cluster and
// to read back instances, logs and resource samples. Credentials are decrypted only server-side
// and never enter responses, events, audits or logs. It shares credential loading and TLS config
// with ingress delivery, so there is no second cluster access path.
type ClusterClient struct {
	endpoint kubeEndpoint
	timeout  time.Duration
}

// ClusterClientFor returns a client for one cluster. It fails explicitly when the cluster is
// missing, detached/destroyed, or has no credentials, instead of silently returning an empty client.
func (s *Service) ClusterClientFor(ctx context.Context, workspaceID, clusterID string) (*ClusterClient, error) {
	if !isUUID(clusterID) {
		return nil, errInvalid("cluster_id", "")
	}
	endpoint, err := s.kubeEndpointFor(ctx, workspaceID, clusterID)
	if err != nil {
		return nil, err
	}
	return &ClusterClient{endpoint: endpoint, timeout: s.opts.GatewayTimeout}, nil
}

// Timeout is the default timeout for a single cluster API call.
func (c *ClusterClient) Timeout() time.Duration {
	if c == nil || c.timeout <= 0 {
		return 20 * time.Second
	}
	return c.timeout
}

// Do performs one cluster API call. Non-2xx responses return only the status code; the caller
// interprets it by semantics (404/409/5xx differ).
func (c *ClusterClient) Do(ctx context.Context, method, path string, body, out any) (int, error) {
	if c == nil {
		return 0, errUnavailable("cluster_client_missing")
	}
	return c.endpoint.do(ctx, method, path, body, out)
}

// DoRaw performs a cluster API call with an explicit content type and response size cap, returning
// the raw response body even on non-2xx responses so callers can surface Kubernetes Status messages.
func (c *ClusterClient) DoRaw(ctx context.Context, method, path string, body []byte, contentType string, maxBytes int64) (int, []byte, error) {
	if c == nil {
		return 0, nil, errUnavailable("cluster_client_missing")
	}
	if maxBytes <= 0 {
		maxBytes = 16 << 20
	}
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	request, err := http.NewRequestWithContext(ctx, method, c.endpoint.base+path, reader)
	if err != nil {
		return 0, nil, err
	}
	request.Header.Set("Accept", "application/json")
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	} else if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if token := strings.TrimSpace(c.endpoint.token); token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := c.endpoint.client.Do(request)
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = response.Body.Close() }()
	payload, readErr := io.ReadAll(io.LimitReader(response.Body, maxBytes))
	if readErr != nil {
		return response.StatusCode, nil, readErr
	}
	return response.StatusCode, payload, nil
}

// kubeStatusMessage extracts the Kubernetes Status message field from a JSON error response.
func kubeStatusMessage(payload []byte) string {
	var status struct {
		Message string `json:"message"`
		Reason  string `json:"reason"`
	}
	if err := json.Unmarshal(payload, &status); err != nil {
		return ""
	}
	if msg := strings.TrimSpace(status.Message); msg != "" {
		return msg
	}
	return strings.TrimSpace(status.Reason)
}

// logAccept is the Accept header sent when reading pod logs.
//
// The kube-apiserver pod log subresource only accepts application/json, application/yaml and
// protobuf; a bare `Accept: text/plain` fails content negotiation with 406 (reproduced on real
// k3s v1.30.5): "only the following media types are accepted: application/json,
// application/yaml, ...". The response body is still raw text/plain log lines, so we prefer
// text/plain and allow fallback to any type, matching kubectl logs without an Accept header;
// logs are not disguised as application/json.
const logAccept = "text/plain, */*"

// Stream opens a streaming response from the cluster API (instance log follow). The caller must
// close the returned body. Non-2xx responses return a nil body and the upstream HTTP status.
func (c *ClusterClient) Stream(ctx context.Context, path string) (io.ReadCloser, int, error) {
	body, status, _, err := c.StreamWithErrorBody(ctx, path)
	return body, status, err
}

// StreamWithErrorBody opens a streaming response like Stream and also returns a bounded error body on non-2xx responses
// so callers can surface upstream Kubernetes Status diagnostics.
func (c *ClusterClient) StreamWithErrorBody(ctx context.Context, path string) (io.ReadCloser, int, []byte, error) {
	if c == nil {
		return nil, 0, nil, errUnavailable("cluster_client_missing")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, c.endpoint.base+path, nil)
	if err != nil {
		return nil, 0, nil, err
	}
	request.Header.Set("Accept", logAccept)
	if token := strings.TrimSpace(c.endpoint.token); token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	doer := c.endpoint.stream
	if doer == nil {
		doer = c.endpoint.client
	}
	response, err := doer.Do(request)
	if err != nil {
		return nil, 0, nil, err
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		errBody, _ := io.ReadAll(io.LimitReader(response.Body, 64<<10))
		_ = response.Body.Close()
		return nil, response.StatusCode, errBody, nil
	}
	return response.Body, response.StatusCode, nil, nil
}

// EnsureNamespace ensures the platform-named namespace exists; existing user labels are untouched.
func (c *ClusterClient) EnsureNamespace(ctx context.Context, namespace, workspaceID string) error {
	if c == nil {
		return errUnavailable("cluster_client_missing")
	}
	if err := validateNamespace(namespace); err != nil {
		return err
	}
	return ensureNamespace(ctx, c.endpoint, namespace, workspaceID)
}

// SetIngressBackend writes the application workload target on release: it points every ingress
// of an app environment at the real Service.
//
// Without a backend target an ingress can be saved but not delivered (delivery returns
// 412 backend_target_missing); after a successful release the backend is updated in place and
// gateway-layer observations are cleared, awaiting the next delivery/verification to write new evidence.
func (s *Service) SetIngressBackend(ctx context.Context, workspaceID, appID, environmentID string,
	serviceName string, servicePort int) ([]IngressRoute, error) {
	if !isUUID(appID) || !isUUID(environmentID) {
		return nil, errInvalid("app_id", "")
	}
	backend, err := normalizeBackend(map[string]any{
		"service_name": serviceName, "service_port": servicePort,
	})
	if err != nil {
		return nil, err
	}
	routes, err := s.ListIngresses(ctx, workspaceID, appID, environmentID)
	if err != nil {
		return nil, err
	}
	if len(routes) == 0 {
		return []IngressRoute{}, nil
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, errUnavailable("")
	}
	defer func() { _ = tx.Rollback(ctx) }()
	now := s.now()
	for _, route := range routes {
		if _, err := tx.Exec(ctx, `
			UPDATE ingress_routes
			SET backend = $4,
			    observations = observations - 'gateway' - 'gateway_targets',
			    updated_at = $5, version = version + 1
			WHERE workspace_id = $1 AND app_id = $2 AND environment_id = $3 AND id = $6`,
			workspaceID, appID, environmentID, marshaled(backend), now, route.ID); err != nil {
			return nil, errUnavailable("")
		}
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "system", ActorID: environmentID,
		Action: "infra.ingress.backend_bound", TargetKind: "app_environment",
		TargetID: appID + ":" + environmentID,
		Details: map[string]any{
			"service_name": serviceName, "service_port": servicePort, "routes": len(routes),
			"detail": "发布成功后把入口后端指向本应用环境的真实 Service",
		},
	}); err != nil {
		return nil, errUnavailable("")
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, errUnavailable("")
	}
	return s.ListIngresses(ctx, workspaceID, appID, environmentID)
}
