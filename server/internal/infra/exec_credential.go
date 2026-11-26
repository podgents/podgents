package infra

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// PodExecCredential is the cluster endpoint and credential handed to a Daemon for one pod
// terminal. The token is short-lived when the cluster is platform-created.
type PodExecCredential struct {
	APIServer string
	CAPEM     string
	Token     string
}

// shellServiceAccount is the exec identity created by the platform install step. It can create
// pods/exec and get pods (kubectl exec reads the target pod first; get cannot be name-scoped),
// so a terminal never needs the control plane's broader credential.
const (
	shellServiceAccount     = "podgents-shell"
	shellServiceAccountNS   = "kube-system"
	shellTokenTTLSeconds    = 8 * 60 * 60
	shellServiceAccountPath = "/api/v1/namespaces/" + shellServiceAccountNS + "/serviceaccounts/" + shellServiceAccount + "/token"
)

// PodExecCredential returns credentials the claiming Daemon can use with kubectl exec.
//
// Platform-created clusters mint a fresh token for the exec service account, so the
// Daemon never receives the control plane's credential. Adopted clusters use the stored
// credential as-is: the platform does not create or escalate identities in user-managed
// clusters, and the stored credential must already allow pods/exec and get pods.
func (s *Service) PodExecCredential(ctx context.Context, workspaceID, clusterID string) (PodExecCredential, error) {
	if !isUUID(clusterID) {
		return PodExecCredential{}, errInvalid("cluster_id", "")
	}
	var origin, caPEM string
	err := s.pool.QueryRow(ctx, `
		SELECT origin, coalesce(ca_cert_pem, '') FROM clusters
		WHERE workspace_id = $1 AND id = $2 AND detached_at IS NULL AND destroyed_at IS NULL`,
		workspaceID, clusterID).Scan(&origin, &caPEM)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return PodExecCredential{}, errNotFound()
		}
		return PodExecCredential{}, errUnavailable("")
	}
	endpoint, err := s.kubeEndpointFor(ctx, workspaceID, clusterID)
	if err != nil {
		return PodExecCredential{}, err
	}
	credential := PodExecCredential{APIServer: endpoint.base, CAPEM: caPEM}
	if origin != "created" {
		credential.Token = endpoint.token
		return credential, nil
	}
	token, err := s.requestExecToken(ctx, endpoint)
	if err != nil {
		return PodExecCredential{}, err
	}
	credential.Token = token
	return credential, nil
}

// requestExecToken mints a token for the exec service account through the cluster API.
func (s *Service) requestExecToken(ctx context.Context, endpoint kubeEndpoint) (string, error) {
	body := map[string]any{
		"apiVersion": "authentication.k8s.io/v1",
		"kind":       "TokenRequest",
		"spec":       map[string]any{"expirationSeconds": shellTokenTTLSeconds},
	}
	var response struct {
		Status struct {
			Token string `json:"token"`
		} `json:"status"`
	}
	status, err := endpoint.do(ctx, http.MethodPost, shellServiceAccountPath, body, &response)
	if err != nil {
		return "", v1.NewAPIError(v1.ErrUnavailable, map[string]any{
			"reason": "pod_exec_credential_unavailable",
			"detail": "requesting an exec token from the cluster failed: " + err.Error(),
		})
	}
	if status < 200 || status >= 300 || strings.TrimSpace(response.Status.Token) == "" {
		return "", v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"reason": "pod_exec_credential_unavailable", "http_status": status,
			"detail": "the cluster did not issue a token for the exec service account; reconcile the cluster to install its RBAC",
		})
	}
	return response.Status.Token, nil
}
