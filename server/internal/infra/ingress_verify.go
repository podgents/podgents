package infra

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// VerifyIngress checks DNS, gateway, and connectivity and recomputes the certificate state.
func (s *Service) VerifyIngress(ctx context.Context, workspaceID, ingressID, actorID string, meta RequestMeta) (IngressRoute, error) {
	route, err := s.GetIngress(ctx, workspaceID, ingressID)
	if err != nil {
		return IngressRoute{}, err
	}
	if _, _, err := s.verifyAndPersistIngress(ctx, workspaceID, route, true, actorID, meta); err != nil {
		return IngressRoute{}, err
	}
	return s.GetIngress(ctx, workspaceID, ingressID)
}

func (s *Service) verifyAndPersistIngress(ctx context.Context, workspaceID string, route IngressRoute, writeAudit bool, actorID string, meta RequestMeta) (StatusCheck, StatusCheck, error) {
	now := s.now()
	observations := map[string]any{}
	dns, connectivity := s.probeIngressConnectivity(ctx, workspaceID, route, now)
	observations["dns"] = statusCheckPayload(dns)
	previous := route.Status.Gateway
	if previous.CheckedAt != nil {
		observations["gateway"] = statusCheckPayload(previous)
	}
	gatewayCheck, gatewayTargets, observeErr := s.refreshGatewayLive(ctx, workspaceID, route)
	if observeErr != nil {
		return dns, connectivity, observeErr
	}
	if gatewayTargets != nil {
		observations["gateway"] = statusCheckPayload(gatewayCheck)
		observations["gateway_targets"] = gatewayTargets
	}
	observations["connectivity"] = statusCheckPayload(connectivity)
	observations["checked_at"] = now.Format(time.RFC3339Nano)

	if err := sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
			UPDATE ingress_routes SET observations = $3, updated_at = $4, version = version + 1
			WHERE workspace_id = $1 AND id = $2`, workspaceID, route.ID, marshaled(observations), now); err != nil {
			return errUnavailable("")
		}
		if writeAudit {
			if err := audit.Write(ctx, tx, audit.Entry{
				WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
				Action: "infra.ingress.verify", TargetKind: "ingress_route", TargetID: route.ID,
				RequestID: meta.RequestID, TraceID: meta.TraceID,
				Details: map[string]any{"dns": dns.State, "connectivity": connectivity.State, "http_status": connectivity.HTTPStatus},
			}); err != nil {
				return errUnavailable("")
			}
		}
		return nil
	}); err != nil {
		return dns, connectivity, mapTxError(err)
	}
	return dns, connectivity, nil
}

// VerifyActiveIngresses refreshes observations for applied or previously verified ingress routes across workspaces.
func (s *Service) VerifyActiveIngresses(ctx context.Context) {
	if s.pool == nil {
		return
	}
	type routeRef struct {
		workspaceID string
		ingressID   string
	}
	refs, err := sqlkit.QueryAll(ctx, s.pool, `
		SELECT workspace_id::text, id::text
		FROM ingress_routes
		WHERE jsonb_array_length(deployed_targets) > 0 OR observations <> '{}'::jsonb`,
		func(sc sqlkit.Scanner) (routeRef, error) {
			var ref routeRef
			err := sc.Scan(&ref.workspaceID, &ref.ingressID)
			return ref, err
		})
	if err != nil {
		return
	}
	for _, ref := range refs {
		if ctx.Err() != nil {
			return
		}
		probeCtx, cancel := context.WithTimeout(ctx, s.opts.VerifyTimeout*3)
		if route, err := s.GetIngress(probeCtx, ref.workspaceID, ref.ingressID); err == nil {
			_, _, _ = s.verifyAndPersistIngress(probeCtx, ref.workspaceID, route, false, "", RequestMeta{})
		}
		cancel()
	}
}

// StartIngressVerifier periodically refreshes active ingress observations before they become stale.
func (s *Service) StartIngressVerifier(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = 90 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.VerifyActiveIngresses(ctx)
		}
	}
}

type clusterIngressProbeConfig struct {
	ClusterID string
	Mode      string
	HTTPPort  int
	HTTPSPort int
}

// resolveSharedProbePort returns the common NodePort when every targeted cluster uses shared ingress mode.
func resolveSharedProbePort(clusters []clusterIngressProbeConfig, allowed map[string]bool, tls bool) int {
	port := 0
	count := 0
	for _, c := range clusters {
		if allowed != nil && !allowed[c.ClusterID] {
			continue
		}
		count++
		if c.Mode != "shared" {
			return 0
		}
		candidate := c.HTTPPort
		if tls {
			candidate = c.HTTPSPort
		}
		if candidate <= 0 {
			return 0
		}
		if port == 0 {
			port = candidate
		} else if port != candidate {
			return 0
		}
	}
	if count == 0 {
		return 0
	}
	return port
}

// sharedProbePort returns the NodePort to probe when all target clusters serving the route use shared ingress mode.
func (s *Service) sharedProbePort(ctx context.Context, workspaceID string, route IngressRoute) int {
	if s.pool == nil || !isUUID(route.EnvironmentID) {
		return 0
	}
	var allowed map[string]bool
	if isUUID(route.ID) {
		if deployedRaw, err := sqlkit.QueryScalar[[]byte](ctx, s.pool, `
			SELECT deployed_targets FROM ingress_routes WHERE workspace_id = $1 AND id = $2`,
			workspaceID, route.ID); err == nil {
			if targets := decodeDeployedTargets(deployedRaw); len(targets) > 0 {
				allowed = make(map[string]bool, len(targets))
				for _, target := range targets {
					if target.ClusterID != "" {
						allowed[target.ClusterID] = true
					}
				}
			}
		}
	}
	if allowed == nil && isUUID(route.AppID) {
		var scopeClusters []string
		var effectiveRaw []byte
		if err := s.pool.QueryRow(ctx, `
			SELECT cluster_ids, effective FROM app_environment_scopes
			WHERE workspace_id = $1 AND app_id = $2 AND environment_id = $3`,
			workspaceID, route.AppID, route.EnvironmentID).Scan(&scopeClusters, &effectiveRaw); err == nil {
			selected := scopeClusters
			if snap := decodeSnapshot(effectiveRaw); snap != nil && len(snap.ClusterIDs) > 0 {
				selected = snap.ClusterIDs
			}
			if len(selected) > 0 {
				allowed = make(map[string]bool, len(selected))
				for _, id := range selected {
					allowed[id] = true
				}
			}
		}
	}
	configs, err := sqlkit.QueryAll(ctx, s.pool, `
		SELECT ec.cluster_id::text, coalesce(c.ingress_mode, ''), coalesce(c.ingress_http_port, 0), coalesce(c.ingress_https_port, 0)
		FROM environment_clusters ec
		JOIN clusters c ON c.id = ec.cluster_id
		WHERE ec.workspace_id = $1 AND ec.environment_id = $2 AND ec.state = 'active'
		  AND c.detached_at IS NULL AND c.destroyed_at IS NULL`,
		func(sc sqlkit.Scanner) (clusterIngressProbeConfig, error) {
			var cfg clusterIngressProbeConfig
			err := sc.Scan(&cfg.ClusterID, &cfg.Mode, &cfg.HTTPPort, &cfg.HTTPSPort)
			return cfg, err
		}, workspaceID, route.EnvironmentID)
	if err != nil {
		return 0
	}
	return resolveSharedProbePort(configs, allowed, route.TLS)
}

func (s *Service) probeIngressConnectivity(ctx context.Context, workspaceID string, route IngressRoute, now time.Time) (StatusCheck, StatusCheck) {
	dns := StatusCheck{State: "unknown", CheckedAt: &now}
	blockedReason := ""
	if ip := net.ParseIP(route.Host); ip != nil {
		dns = StatusCheck{State: "not_required", Addresses: []string{route.Host}, CheckedAt: &now,
			Detail: "入口使用 IP 地址，不需要 DNS 解析"}
		if isBlockedProbeIP(ip) {
			blockedReason = "目标 IP 属于回环、内网或保留地址，已拒绝探测（SSRF 防护）"
		}
	} else {
		lookupCtx, cancel := context.WithTimeout(ctx, s.opts.VerifyTimeout)
		addresses, lookupErr := s.opts.Resolver.LookupHost(lookupCtx, route.Host)
		cancel()
		if lookupErr != nil {
			dns = StatusCheck{State: "unresolved", Detail: "域名未解析到任何地址：" + lookupErr.Error(), CheckedAt: &now}
		} else if len(addresses) == 0 {
			dns = StatusCheck{State: "unresolved", Detail: "域名没有解析结果", CheckedAt: &now}
		} else {
			dns = StatusCheck{State: "resolved", Addresses: addresses, CheckedAt: &now}
			for _, addr := range addresses {
				if isBlockedProbeIP(net.ParseIP(addr)) {
					blockedReason = "目标域名解析到回环、内网或保留地址，已拒绝探测（SSRF 防护）"
					break
				}
			}
		}
	}
	if blockedReason != "" {
		return dns, StatusCheck{State: "unreachable", Detail: blockedReason, CheckedAt: &now}
	}
	if dns.State == "unresolved" {
		return dns, StatusCheck{State: "unreachable", Detail: "域名未解析，跳过连通性探测", CheckedAt: &now}
	}
	scheme := "http"
	if route.TLS {
		scheme = "https"
	}
	probePort := s.sharedProbePort(ctx, workspaceID, route)
	target := scheme + "://" + formatURLHost(route.Host, probePort)
	if route.Path != "" && route.Path != "/" {
		target += route.Path
	}
	connectivity := StatusCheck{State: "unknown", CheckedAt: &now}
	requestCtx, cancelRequest := context.WithTimeout(ctx, s.opts.VerifyTimeout)
	request, requestErr := http.NewRequestWithContext(requestCtx, http.MethodGet, target, nil)
	if requestErr == nil {
		doer := s.probeHTTPClient
		if doer == nil {
			doer = s.opts.HTTPClient
		}
		response, doErr := doer.Do(request)
		if doErr != nil {
			connectivity = StatusCheck{State: "unreachable", Detail: "请求入口失败：" + doErr.Error(), CheckedAt: &now}
		} else {
			_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
			_ = response.Body.Close()
			connectivity = StatusCheck{
				State: "reachable", HTTPStatus: response.StatusCode, CheckedAt: &now,
				Detail: fmt.Sprintf("入口返回 HTTP %d", response.StatusCode),
			}
		}
	} else {
		connectivity = StatusCheck{State: "unknown", Detail: "无法构造入口请求", CheckedAt: &now}
	}
	cancelRequest()
	return dns, connectivity
}

func statusCheckPayload(check StatusCheck) map[string]any {
	payload := map[string]any{"state": check.State}
	if check.Detail != "" {
		payload["detail"] = check.Detail
	}
	if len(check.Addresses) > 0 {
		payload["addresses"] = check.Addresses
	}
	if check.HTTPStatus != 0 {
		payload["http_status"] = check.HTTPStatus
	}
	if check.CheckedAt != nil {
		payload["checked_at"] = check.CheckedAt.Format(time.RFC3339Nano)
	}
	return payload
}

// IngressObservationInput is the gateway sync state reported by the ingress controller.
type IngressObservationInput struct {
	GatewayState string `json:"gateway_state"`
	Detail       string `json:"detail"`
}

// ReportIngressObservation reports the ingress gateway sync state from the executor.
func (s *Service) ReportIngressObservation(ctx context.Context, workspaceID, ingressID string, in IngressObservationInput) (IngressRoute, error) {
	if !isUUID(ingressID) {
		return IngressRoute{}, errInvalid("ingress_id", "")
	}
	state := strings.TrimSpace(in.GatewayState)
	if state != "synced" && state != "pending" && state != "failed" {
		return IngressRoute{}, errInvalid("gateway_state", "must_be_synced_pending_or_failed")
	}
	now := s.now()
	if err := sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		observations, err := sqlkit.QueryScalar[[]byte](ctx, tx, `
			SELECT observations FROM ingress_routes
			WHERE workspace_id = $1 AND id = $2 FOR UPDATE`, workspaceID, ingressID)
		if err != nil {
			if sqlkit.IsNotFound(err) {
				return errNotFound()
			}
			return errUnavailable("")
		}
		payload := unmarshalMap(observations)
		payload["gateway"] = statusCheckPayload(StatusCheck{State: state, Detail: in.Detail, CheckedAt: &now})
		if _, err := tx.Exec(ctx, `
			UPDATE ingress_routes SET observations = $3, updated_at = $4, version = version + 1
			WHERE workspace_id = $1 AND id = $2`, workspaceID, ingressID, marshaled(payload), now); err != nil {
			return errUnavailable("")
		}
		return nil
	}); err != nil {
		return IngressRoute{}, mapTxError(err)
	}
	return s.GetIngress(ctx, workspaceID, ingressID)
}
