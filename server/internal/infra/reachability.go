package infra

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// runClusterControlPlaneSteps runs the control-plane steps of cluster.create / cluster.reconcile
// in order (those with an empty machine_id).
//
// Install steps are executed by the machine, but whether the control plane can actually reach
// the cluster can only be verified by the control plane itself: a successful install on the
// machine does not mean the platform is usable. This only advances when there are no pending
// machine steps, stops on failure, keeps successful steps, and retries from the first
// unsuccessful step.
func (s *Service) runClusterControlPlaneSteps(ctx context.Context, workspaceID, operationID string) error {
	var kind string
	err := s.pool.QueryRow(ctx, `
		SELECT kind FROM infra_operations WHERE workspace_id = $1 AND id = $2`,
		workspaceID, operationID).Scan(&kind)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return errUnavailable("")
	}
	if kind != "cluster.create" && kind != "cluster.reconcile" {
		return nil
	}
	for {
		step, err := s.beginControlPlaneStep(ctx, workspaceID, operationID)
		if err != nil {
			return err
		}
		if step == nil {
			return nil
		}
		result, failure := s.executeClusterStep(ctx, workspaceID, operationID, *step)
		state := "succeeded"
		if failure != nil {
			state = "failed"
		}
		if err := s.completeControlPlaneStep(ctx, workspaceID, operationID, step.ID, step.Name, state, result, failure); err != nil {
			return err
		}
		if state != "succeeded" {
			return nil
		}
	}
}

// executeClusterStep runs a single cluster control-plane step.
func (s *Service) executeClusterStep(ctx context.Context, workspaceID, operationID string, step OperationStep) (map[string]any, *Failure) {
	switch step.Name {
	case "verify_reachability":
		return s.verifyReachabilityStep(ctx, workspaceID, operationID, step)
	default:
		return nil, s.failure(step.Name, "unsupported_step", "控制端不支持该步骤："+step.Name, "invalid")
	}
}

// reachabilityTarget holds the cluster connection info needed for one control-plane check.
type reachabilityTarget struct {
	APIServer string
	CACertPEM string
	Token     string
}

// verifyReachabilityStep verifies reachability using the control plane's own network position
// and the cluster credentials.
//
// Candidate addresses reported by the install machine are tried in order; each uses the cluster
// CA for full TLS verification (certificate checks are never skipped). The first address that
// passes version, health, capability and node checks is written back to the cluster record. If
// all fail, the reason for each address is preserved.
func (s *Service) verifyReachabilityStep(ctx context.Context, workspaceID, operationID string,
	step OperationStep) (map[string]any, *Failure) {
	clusterID, _ := step.Params["cluster_id"].(string)
	if clusterID == "" {
		return nil, s.failure(step.Name, "cluster_id_missing", "步骤缺少目标集群", "invalid")
	}
	target, err := s.reachabilityTarget(ctx, workspaceID, clusterID)
	if err != nil {
		failure := gatewayFailureOf(s.now(), step.Name, err)
		failure.Category = "connect_failed"
		if failure.Code == "gateway_apply_failed" {
			failure.Code = "api_server_credentials_missing"
		}
		return nil, failure
	}
	if target.CACertPEM == "" {
		return nil, s.failure(step.Name, "cluster_ca_missing",
			"集群没有 CA 证书，控制端无法在不跳过证书校验的前提下核验可达性", "connect_failed")
	}
	candidates := append([]string{target.APIServer}, s.reachabilityCandidates(ctx, operationID)...)
	candidates = uniqueStrings(candidates)

	attempts := make([]map[string]any, 0, len(candidates))
	probeBudget := 4 * s.opts.VerifyTimeout
	probeCtx, cancel := context.WithTimeout(ctx, probeBudget)
	defer cancel()
	for _, candidate := range candidates {
		if probeCtx.Err() != nil {
			attempts = append(attempts, map[string]any{
				"api_server": candidate, "code": "not_attempted",
				"message": "核验时间预算已用完，未尝试该地址",
			})
			continue
		}
		attemptCtx, attemptCancel := context.WithTimeout(probeCtx, s.opts.VerifyTimeout)
		result := s.probe.probe(attemptCtx, probeInput{
			APIServer: candidate, CACertPEM: target.CACertPEM, Token: target.Token,
			MinMinor: s.opts.KubernetesMinMinor, MaxMinor: s.opts.KubernetesMaxMinor,
			Created: true,
		}, s.now())
		attemptCancel()
		if result.Failure == nil {
			return s.reachabilitySuccess(candidate, candidates, attempts, result), nil
		}
		attempts = append(attempts, map[string]any{
			"api_server": candidate, "code": result.Failure.Code,
			"category": result.Failure.Category, "message": result.Failure.Message,
			"http_status": result.Connectivity.HTTPStatus,
		})
	}
	code, category := reachabilityFailureCode(attempts)
	detail := reachabilityDetail(attempts)
	message := "控制端无法认证连通集群 API：" + detail +
		"；多网卡机器请在创建集群时显式指定控制端可达的 api_server（或修正网络后重试）"
	return map[string]any{
		"api_server_candidates": candidates, "attempts": attempts,
	}, s.failure(step.Name, code, message, category)
}

// reachabilitySuccess builds the success result: the address written to the cluster record and
// traceable connectivity evidence.
func (s *Service) reachabilitySuccess(endpoint string, candidates []string,
	attempts []map[string]any, result probeResult) map[string]any {
	payload := map[string]any{
		"api_server": endpoint, "api_server_candidates": candidates,
		"http_status": result.Connectivity.HTTPStatus, "tls_verified": true,
		"kubernetes_version": result.Version, "distribution": result.Distribution,
		"degraded": result.Degraded, "connectivity": connectivityPayload(result.Connectivity),
		"capabilities": result.Capabilities,
	}
	if len(attempts) > 0 {
		payload["rejected_candidates"] = attempts
	}
	return payload
}

// reachabilityFailureCode maps candidate failure reasons to a stable step code.
func reachabilityFailureCode(attempts []map[string]any) (string, string) {
	code, category := "api_server_unreachable", "connect_failed"
	for _, attempt := range attempts {
		if attempt["category"] == "auth_failed" {
			return "api_server_auth_failed", "auth_failed"
		}
	}
	for _, attempt := range attempts {
		switch attempt["code"] {
		case "tls_san_mismatch", "tls_ca_mismatch", "tls_invalid":
			return "api_server_tls_invalid", "connect_failed"
		}
	}
	// Connected but the cluster itself is not ready (version/capability/health/node issues)
	// is not network unreachability.
	for _, attempt := range attempts {
		switch attempt["category"] {
		case "cluster_fault", "capability_missing", "version_unsupported", "health_unknown":
			return "api_server_not_ready", "cluster_fault"
		}
	}
	return code, category
}

// reachabilityDetail summarizes the failure reason for each candidate address for direct diagnosis.
func reachabilityDetail(attempts []map[string]any) string {
	parts := make([]string, 0, len(attempts))
	for index, attempt := range attempts {
		if index >= 4 {
			parts = append(parts, fmt.Sprintf("另有 %d 个地址未展开", len(attempts)-index))
			break
		}
		message, _ := attempt["message"].(string)
		if message == "" {
			message, _ = attempt["code"].(string)
		}
		parts = append(parts, fmt.Sprintf("%v（%s）", attempt["api_server"], message))
	}
	if len(parts) == 0 {
		return "没有可尝试的地址"
	}
	return strings.Join(parts, "；")
}

// reachabilityTarget loads the cluster API address, CA, and control-plane credentials.
// Credentials are used in memory only and never logged.
func (s *Service) reachabilityTarget(ctx context.Context, workspaceID, clusterID string) (reachabilityTarget, error) {
	var target reachabilityTarget
	var credentialID *string
	err := s.pool.QueryRow(ctx, `
		SELECT api_server, coalesce(ca_cert_pem, ''), credential_secret_id
		FROM clusters WHERE workspace_id = $1 AND id = $2 AND detached_at IS NULL AND destroyed_at IS NULL`,
		workspaceID, clusterID).Scan(&target.APIServer, &target.CACertPEM, &credentialID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return reachabilityTarget{}, errNotFound()
		}
		return reachabilityTarget{}, errUnavailable("")
	}
	if strings.TrimSpace(target.APIServer) == "" || credentialID == nil {
		return reachabilityTarget{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"reason": "cluster_credential_missing", "cluster_id": clusterID,
			"detail": "集群缺少 API 地址或控制端凭据，无法核验可达性",
		})
	}
	token, err := s.openSecret(ctx, workspaceID, *credentialID)
	if err != nil {
		return reachabilityTarget{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"reason": "cluster_credential_unavailable", "cluster_id": clusterID,
			"detail": "集群凭据不可用，无法核验可达性",
		})
	}
	target.Token = token
	return target, nil
}

// reachabilityCandidates loads the candidate addresses reported by the install machine
// (init_cluster result).
func (s *Service) reachabilityCandidates(ctx context.Context, operationID string) []string {
	var payload []byte
	err := s.pool.QueryRow(ctx, `
		SELECT coalesce(result->'api_server_candidates', '[]'::jsonb)
		FROM infra_operation_steps
		WHERE operation_id = $1 AND name = 'init_cluster' AND state = 'succeeded'
		ORDER BY seq LIMIT 1`, operationID).Scan(&payload)
	if err != nil || len(payload) == 0 {
		return nil
	}
	var candidates []string
	if err := json.Unmarshal(payload, &candidates); err != nil {
		return nil
	}
	return candidates
}

func uniqueStrings(values []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(values))
	for _, value := range values {
		trimmed := strings.TrimRight(strings.TrimSpace(value), "/")
		if trimmed == "" || seen[trimmed] {
			continue
		}
		seen[trimmed] = true
		out = append(out, trimmed)
	}
	return out
}
