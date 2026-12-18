package infra

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// refreshGatewayObservation rolls per-cluster observations from the latest apply operation into the gateway state.
func (s *Service) refreshGatewayObservation(ctx context.Context, workspaceID string, operation Operation) error {
	if operation.Kind != "ingress.apply" {
		return nil
	}
	ingressID, _ := operation.Target["ingress_id"].(string)
	if ingressID == "" {
		return nil
	}
	applySteps := map[string]OperationStep{}
	for _, step := range operation.Steps {
		if step.Name == "apply_gateway" {
			applySteps[stringParam(step.Params, "cluster_id")] = step
		}
	}
	targets := make([]gatewayTargetState, 0)
	appliedNow := make([]deployedGatewayTarget, 0)
	failed, synced := 0, 0
	addresses := make([]string, 0)
	for _, step := range operation.Steps {
		if step.Name != "observe_gateway" {
			continue
		}
		clusterID := stringParam(step.Params, "cluster_id")
		applyStep, hasApply := applySteps[clusterID]
		state, _ := step.Result["state"].(string)
		detail := stringParam(step.Result, "detail")
		if state == "" {
			switch {
			case step.State == "failed" || step.State == "blocked":
				state = "failed"
			case hasApply && (applyStep.State == "failed" || applyStep.State == "blocked"):
				state = "failed"
				if detail == "" && applyStep.Error != nil {
					detail = applyStep.Error.Message
				}
			default:
				state = "pending"
				if detail == "" {
					detail = "前序集群未完成，本集群尚未执行下发"
				}
			}
		}
		if hasApply && applyStep.State == "succeeded" {
			tlsEnabled, _ := step.Params["tls"].(bool)
			appliedNow = append(appliedNow, deployedGatewayTarget{
				ClusterID: clusterID,
				Cluster:   stringParam(step.Params, "cluster"),
				Namespace: stringParam(step.Params, "namespace"),
				Name:      stringParam(step.Params, "ingress_name"),
				TLS:       tlsEnabled,
			})
		}
		entry := gatewayTargetState{
			ClusterID: clusterID,
			Cluster:   stringParam(step.Params, "cluster"),
			Namespace: stringParam(step.Params, "namespace"),
			Name:      stringParam(step.Params, "ingress_name"),
			State:     state,
			Detail:    detail,
			CheckedAt: step.FinishedAt,
		}
		if list, ok := step.Result["addresses"].([]any); ok {
			for _, item := range list {
				if value, ok := item.(string); ok {
					entry.Addresses = append(entry.Addresses, value)
					addresses = appendUnique(addresses, value)
				}
			}
		}
		if entry.Detail == "" && step.Error != nil {
			entry.Detail = step.Error.Message
		}
		switch state {
		case "synced":
			synced++
		case "failed":
			failed++
		}
		targets = append(targets, entry)
	}
	if len(targets) == 0 {
		return nil
	}
	now := s.now()
	check := StatusCheck{State: "pending", CheckedAt: &now, Addresses: addresses}
	switch {
	case failed > 0:
		check.State = "failed"
	case synced == len(targets):
		check.State = "synced"
	}
	parts := make([]string, 0, len(targets))
	for _, target := range targets {
		parts = append(parts, fmt.Sprintf("%s: %s", target.Cluster, target.State))
	}
	check.Detail = strings.Join(parts, "；")

	var dnsCheck, connCheck *StatusCheck
	if check.State == "synced" {
		if route, err := s.GetIngress(ctx, workspaceID, ingressID); err == nil {
			dns, conn := s.probeIngressConnectivity(ctx, workspaceID, route, now)
			dnsCheck = &dns
			connCheck = &conn
		}
	}

	return mapTxError(sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		var observations, deployedRaw []byte
		if err := tx.QueryRow(ctx, `
			SELECT observations, deployed_targets FROM ingress_routes
			WHERE workspace_id = $1 AND id = $2 FOR UPDATE`, workspaceID, ingressID).Scan(&observations, &deployedRaw); err != nil {
			if sqlkit.IsNotFound(err) {
				return nil
			}
			return errUnavailable("")
		}
		deployed := mergeDeployedTargets(decodeDeployedTargets(deployedRaw), appliedNow)
		payload := unmarshalMap(observations)
		payload["gateway"] = statusCheckPayload(check)
		payload["gateway_targets"] = targets
		if dnsCheck != nil {
			payload["dns"] = statusCheckPayload(*dnsCheck)
		}
		if connCheck != nil {
			payload["connectivity"] = statusCheckPayload(*connCheck)
		}
		if dnsCheck != nil || connCheck != nil {
			payload["checked_at"] = now.Format(time.RFC3339Nano)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE ingress_routes SET observations = $3, deployed_targets = $4, updated_at = $5, version = version + 1
			WHERE workspace_id = $1 AND id = $2`, workspaceID, ingressID, marshaled(payload), marshaled(deployed), now); err != nil {
			return errUnavailable("")
		}
		return nil
	}))
}

// refreshGatewayLive re-observes a previously applied ingress on manual or background verification.
func (s *Service) refreshGatewayLive(ctx context.Context, workspaceID string, route IngressRoute) (StatusCheck, []gatewayTargetState, error) {
	deployed, err := s.loadDeployedTargets(ctx, workspaceID, route.ID)
	if err != nil {
		return StatusCheck{}, nil, err
	}
	if len(deployed) == 0 {
		return StatusCheck{}, nil, nil
	}
	now := s.now()
	targets := make([]gatewayTargetState, 0, len(deployed))
	addresses := make([]string, 0)
	failed, synced := 0, 0
	for _, item := range deployed {
		target := gatewayTargetState{
			ClusterID: item.ClusterID, Cluster: item.Cluster,
			Namespace: item.Namespace, Name: item.Name,
		}
		endpoint, err := s.kubeEndpointFor(ctx, workspaceID, target.ClusterID)
		if err != nil {
			target.State = "failed"
			target.Detail = "无法连接集群：" + apiReason(err)
			target.CheckedAt = &now
		} else {
			observeCtx, cancel := context.WithTimeout(ctx, s.opts.GatewayTimeout)
			check := s.observeGatewayTarget(observeCtx, endpoint, target.Namespace, target.Name,
				gatewayBackendName(route), route.TLS)
			cancel()
			target.State = check.State
			target.Detail = check.Detail
			target.Addresses = check.Addresses
			target.CheckedAt = check.CheckedAt
		}
		switch target.State {
		case "synced":
			synced++
		case "failed":
			failed++
		}
		for _, address := range target.Addresses {
			addresses = appendUnique(addresses, address)
		}
		targets = append(targets, target)
	}
	check := StatusCheck{State: "pending", Addresses: addresses, CheckedAt: &now}
	switch {
	case failed > 0:
		check.State = "failed"
	case synced == len(targets):
		check.State = "synced"
	}
	parts := make([]string, 0, len(targets))
	for _, target := range targets {
		parts = append(parts, fmt.Sprintf("%s: %s", target.Cluster, target.State))
	}
	check.Detail = strings.Join(parts, "；")
	return check, targets, nil
}

// gatewayCleanup deletes all Ingress and dedicated TLS Secret objects applied for this route.
func (s *Service) gatewayCleanup(ctx context.Context, workspaceID string, route IngressRoute) error {
	targets, err := s.loadDeployedTargets(ctx, workspaceID, route.ID)
	if err != nil {
		return err
	}
	return s.gatewayCleanupTargets(ctx, workspaceID, targets)
}

func (s *Service) gatewayCleanupTargets(ctx context.Context, workspaceID string, targets []deployedGatewayTarget) error {
	if len(targets) == 0 {
		return nil
	}
	failures := make([]map[string]any, 0)
	for _, target := range targets {
		if target.ClusterID == "" || target.Namespace == "" || target.Name == "" {
			continue
		}
		endpoint, err := s.kubeEndpointFor(ctx, workspaceID, target.ClusterID)
		if err != nil {
			failures = append(failures, map[string]any{"cluster_id": target.ClusterID, "reason": apiReason(err)})
			continue
		}
		cleanupCtx, cancel := context.WithTimeout(ctx, s.opts.GatewayTimeout)
		status, err := endpoint.do(cleanupCtx, http.MethodDelete, ingressPath(target.Namespace, target.Name), nil, nil)
		cancel()
		if err != nil {
			failures = append(failures, map[string]any{
				"cluster_id": target.ClusterID, "reason": "gateway_cleanup_failed", "detail": err.Error(),
			})
			continue
		}
		if status != http.StatusNotFound && (status < 200 || status >= 300) {
			failures = append(failures, map[string]any{
				"cluster_id": target.ClusterID, "reason": "gateway_cleanup_failed",
				"detail": fmt.Sprintf("删除入口对象返回 HTTP %d", status),
			})
			continue
		}
		secretCtx, cancelSecret := context.WithTimeout(ctx, s.opts.GatewayTimeout)
		secretStatus, secretErr := endpoint.do(secretCtx, http.MethodDelete,
			"/api/v1/namespaces/"+target.Namespace+"/secrets/"+gatewayTLSSecretName(target.Name), nil, nil)
		cancelSecret()
		if secretErr != nil {
			failures = append(failures, map[string]any{
				"cluster_id": target.ClusterID, "reason": "gateway_cleanup_failed",
				"detail": "删除 TLS Secret 失败：" + secretErr.Error(),
			})
		} else if secretStatus != http.StatusNotFound && (secretStatus < 200 || secretStatus >= 300) {
			failures = append(failures, map[string]any{
				"cluster_id": target.ClusterID, "reason": "gateway_cleanup_failed",
				"detail": fmt.Sprintf("删除 TLS Secret 返回 HTTP %d", secretStatus),
			})
		}
	}
	if len(failures) > 0 {
		return v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason": "gateway_cleanup_failed", "clusters": failures,
			"detail": "入口对象或 TLS Secret 未能从集群移除；删除记录会留下无人管理的路由或私钥，因此拒绝。请先恢复集群连通性后重试",
		})
	}
	return nil
}

// gatewayCleanupTLSSecrets removes only the dedicated TLS Secret for each deployed target when HTTPS is turned off.
func (s *Service) gatewayCleanupTLSSecrets(ctx context.Context, workspaceID string, targets []deployedGatewayTarget) error {
	if len(targets) == 0 {
		return nil
	}
	failures := make([]map[string]any, 0)
	for _, target := range targets {
		if target.ClusterID == "" || target.Namespace == "" || target.Name == "" {
			continue
		}
		endpoint, err := s.kubeEndpointFor(ctx, workspaceID, target.ClusterID)
		if err != nil {
			failures = append(failures, map[string]any{"cluster_id": target.ClusterID, "reason": apiReason(err)})
			continue
		}
		secretCtx, cancelSecret := context.WithTimeout(ctx, s.opts.GatewayTimeout)
		status, err := endpoint.do(secretCtx, http.MethodDelete,
			"/api/v1/namespaces/"+target.Namespace+"/secrets/"+gatewayTLSSecretName(target.Name), nil, nil)
		cancelSecret()
		if err != nil {
			failures = append(failures, map[string]any{
				"cluster_id": target.ClusterID, "reason": "gateway_cleanup_failed", "detail": err.Error(),
			})
		} else if status != http.StatusNotFound && (status < 200 || status >= 300) {
			failures = append(failures, map[string]any{
				"cluster_id": target.ClusterID, "reason": "gateway_cleanup_failed",
				"detail": fmt.Sprintf("删除 TLS Secret 返回 HTTP %d", status),
			})
		}
	}
	if len(failures) > 0 {
		return v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason": "gateway_cleanup_failed", "clusters": failures,
			"detail": "关闭 HTTPS 时未能移除集群中的 TLS Secret，请先恢复集群连通性后重试",
		})
	}
	return nil
}
