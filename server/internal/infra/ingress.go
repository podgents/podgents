package infra

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
)

// StatusCheck is the result of one ingress layer check. Each layer is shown independently; one healthy layer does not mean the whole ingress is healthy.
type StatusCheck struct {
	State      string     `json:"state"`
	Detail     string     `json:"detail,omitempty"`
	Addresses  []string   `json:"addresses,omitempty"`
	HTTPStatus int        `json:"http_status,omitempty"`
	CheckedAt  *time.Time `json:"checked_at,omitempty"`
}

// IngressStatus holds the four ingress layers: DNS, certificate, gateway sync, connectivity.
type IngressStatus struct {
	State          string               `json:"state"`
	Detail         string               `json:"detail,omitempty"`
	DNS            StatusCheck          `json:"dns"`
	Certificate    StatusCheck          `json:"certificate"`
	Gateway        StatusCheck          `json:"gateway"`
	GatewayTargets []gatewayTargetState `json:"gateway_targets,omitempty"`
	Connectivity   StatusCheck          `json:"connectivity"`
	CheckedAt      *time.Time           `json:"checked_at,omitempty"`
}

// IngressRoute is one ingress of an application environment (host + path + service port).
type IngressRoute struct {
	ID            string         `json:"id"`
	AppID         string         `json:"app_id"`
	EnvironmentID string         `json:"environment_id"`
	Host          string         `json:"host"`
	Path          string         `json:"path"`
	PathType      string         `json:"path_type"`
	ServicePort   int            `json:"service_port"`
	Priority      int            `json:"priority"`
	TLS           bool           `json:"tls"`
	CertificateID *string        `json:"certificate_id,omitempty"`
	Certificate   *Certificate   `json:"certificate,omitempty"`
	Backend       map[string]any `json:"backend"`
	Address       string         `json:"address"`
	DNSGuidance   string         `json:"dns_guidance"`
	Status        IngressStatus  `json:"status"`
	CreatedAt     time.Time      `json:"created_at"`
	UpdatedAt     time.Time      `json:"updated_at"`
	Version       int            `json:"version"`
}

// IngressInput is the request to create or update an ingress.
//
// Backend is the application load target (Service name and port), written by deployment; without it the ingress can be saved
// but cannot be pushed to the gateway (the push fails explicitly and keeps a retryable record).
type IngressInput struct {
	AppID         string         `json:"app_id"`
	EnvironmentID string         `json:"environment_id"`
	Host          string         `json:"host"`
	Path          string         `json:"path"`
	PathType      string         `json:"path_type"`
	ServicePort   int            `json:"service_port"`
	Priority      *int           `json:"priority"`
	TLS           bool           `json:"tls"`
	CertificateID string         `json:"certificate_id"`
	Backend       map[string]any `json:"backend"`
}

// normalizeBackend validates the application load target: the Service name must be a valid DNS label and the port must be 1–65535.
func normalizeBackend(in map[string]any) (map[string]any, error) {
	if len(in) == 0 {
		return map[string]any{}, nil
	}
	name, _ := in["service_name"].(string)
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, errInvalid("backend.service_name", "required")
	}
	if len(name) > 63 || !dnsLabelPattern.MatchString(name) {
		return nil, errInvalid("backend.service_name", "must_be_dns1123_label")
	}
	out := map[string]any{"service_name": name}
	if raw, ok := in["service_port"]; ok {
		port, valid := toInt(raw)
		if !valid || port < 1 || port > 65535 {
			return nil, errInvalid("backend.service_port", "out_of_range")
		}
		out["service_port"] = port
	}
	return out, nil
}

var hostPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)*$`)

func normalizeHost(raw string) (string, error) {
	host := strings.ToLower(strings.TrimSpace(raw))
	if host == "" {
		return "", errInvalid("host", "required")
	}
	if strings.Contains(host, "://") || strings.ContainsAny(host, "/?#") {
		return "", errInvalid("host", "must_not_include_scheme_or_path")
	}
	if strings.Contains(host, ":") && net.ParseIP(host) == nil {
		return "", errInvalid("host", "must_not_include_port")
	}
	if net.ParseIP(host) != nil {
		return host, nil
	}
	if len(host) > 253 || !hostPattern.MatchString(host) {
		return "", errInvalid("host", "invalid_host")
	}
	return host, nil
}

func normalizePath(raw string, pathType string) (string, string, error) {
	path := strings.TrimSpace(raw)
	if path == "" {
		path = "/"
	}
	if !strings.HasPrefix(path, "/") {
		return "", "", errInvalid("path", "must_start_with_slash")
	}
	if strings.ContainsAny(path, " \t\r\n") || len(path) > 255 {
		return "", "", errInvalid("path", "invalid_path")
	}
	if path != "/" {
		path = strings.TrimRight(path, "/")
	}
	typeName := strings.TrimSpace(pathType)
	if typeName == "" {
		typeName = "prefix"
	}
	if typeName != "prefix" && typeName != "exact" {
		return "", "", errInvalid("path_type", "must_be_prefix_or_exact")
	}
	return path, typeName, nil
}

func isPathPrefix(parent, child string) bool {
	if parent == "/" {
		return true
	}
	return child == parent || strings.HasPrefix(child, parent+"/")
}

// ListIngresses returns ingresses in the workspace, optionally filtered by app or environment.
func (s *Service) ListIngresses(ctx context.Context, workspaceID, appID, environmentID string) ([]IngressRoute, error) {
	if appID != "" && !isUUID(appID) {
		return nil, errInvalid("app_id", "")
	}
	if environmentID != "" && !isUUID(environmentID) {
		return nil, errInvalid("environment_id", "")
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, app_id, environment_id, host, path, path_type, service_port, priority, tls,
		       certificate_id, backend, observations, created_at, updated_at, version
		FROM ingress_routes
		WHERE workspace_id = $1
		  AND ($2 = '' OR app_id = NULLIF($2,'')::uuid)
		  AND ($3 = '' OR environment_id = NULLIF($3,'')::uuid)
		ORDER BY created_at DESC`, workspaceID, appID, environmentID)
	if err != nil {
		return nil, errUnavailable("")
	}
	defer rows.Close()
	records := make([]ingressRecord, 0)
	for rows.Next() {
		var record ingressRecord
		var backend, observations []byte
		if err := rows.Scan(&record.ID, &record.AppID, &record.EnvironmentID, &record.Host, &record.Path,
			&record.PathType, &record.ServicePort, &record.Priority, &record.TLS, &record.CertificateID,
			&backend, &observations, &record.CreatedAt, &record.UpdatedAt, &record.Version); err != nil {
			return nil, errUnavailable("")
		}
		record.Backend = unmarshalMap(backend)
		record.Observations = unmarshalMap(observations)
		record.CreatedAt = record.CreatedAt.UTC()
		record.UpdatedAt = record.UpdatedAt.UTC()
		records = append(records, record)
	}
	if err := rows.Err(); err != nil {
		return nil, errUnavailable("")
	}
	return s.assembleRoutes(ctx, workspaceID, records)
}

type ingressRecord struct {
	ID            string
	AppID         string
	EnvironmentID string
	Host          string
	Path          string
	PathType      string
	ServicePort   int
	Priority      int
	TLS           bool
	CertificateID *string
	Backend       map[string]any
	Observations  map[string]any
	CreatedAt     time.Time
	UpdatedAt     time.Time
	Version       int
}

func (s *Service) assembleRoutes(ctx context.Context, workspaceID string, records []ingressRecord) ([]IngressRoute, error) {
	certificates := map[string]Certificate{}
	needed := map[string]bool{}
	for _, record := range records {
		if record.CertificateID != nil {
			needed[*record.CertificateID] = true
		}
	}
	if len(needed) > 0 {
		items, err := s.ListCertificates(ctx, workspaceID)
		if err != nil {
			return nil, err
		}
		for _, item := range items {
			if needed[item.ID] {
				certificates[item.ID] = item
			}
		}
	}
	out := make([]IngressRoute, 0, len(records))
	for _, record := range records {
		route := IngressRoute{
			ID: record.ID, AppID: record.AppID, EnvironmentID: record.EnvironmentID,
			Host: record.Host, Path: record.Path, PathType: record.PathType,
			ServicePort: record.ServicePort, Priority: record.Priority, TLS: record.TLS,
			CertificateID: record.CertificateID, Backend: record.Backend,
			CreatedAt: record.CreatedAt, UpdatedAt: record.UpdatedAt, Version: record.Version,
		}
		var certificate *Certificate
		if record.CertificateID != nil {
			if item, ok := certificates[*record.CertificateID]; ok {
				certificate = &item
			}
		}
		route.Certificate = certificate
		route.Address = ingressAddress(record.TLS, record.Host, record.Path)
		route.DNSGuidance = dnsGuidance(record.Host)
		route.Status = s.computeIngressStatus(record, certificate)
		out = append(out, route)
	}
	return out, nil
}

func formatURLHost(host string, port int) string {
	if port > 0 {
		return net.JoinHostPort(host, strconv.Itoa(port))
	}
	if strings.Contains(host, ":") && !strings.HasPrefix(host, "[") {
		return "[" + host + "]"
	}
	return host
}

func ingressAddress(tls bool, host, path string) string {
	scheme := "http"
	if tls {
		scheme = "https"
	}
	address := scheme + "://" + formatURLHost(host, 0)
	if path != "" && path != "/" {
		address += path
	}
	return address
}

func dnsGuidance(host string) string {
	if net.ParseIP(host) != nil {
		return "入口使用 IP 地址，可直接访问；不需要 DNS 解析"
	}
	return fmt.Sprintf("将 %s 的 A/AAAA 记录指向集群入口控制器地址；可使用手动导入或 ACME 自动签发证书", host)
}

// computeIngressStatus derives the overall state from the four layer checks: unknown or stale is not healthy, and an expired certificate must not show the ingress as healthy.
func (s *Service) computeIngressStatus(record ingressRecord, certificate *Certificate) IngressStatus {
	status := IngressStatus{
		DNS:          StatusCheck{State: "unknown", Detail: "尚未检查 DNS 解析"},
		Certificate:  StatusCheck{State: "unknown"},
		Gateway:      StatusCheck{State: "unknown", Detail: "入口控制器尚未回报同步状态"},
		Connectivity: StatusCheck{State: "unknown", Detail: "尚未检查连通性"},
	}
	if value, ok := record.Observations["dns"].(map[string]any); ok {
		status.DNS = decodeStatusCheck(value)
	}
	if value, ok := record.Observations["gateway"].(map[string]any); ok {
		status.Gateway = decodeStatusCheck(value)
	}
	if rawTargets, ok := record.Observations["gateway_targets"].([]any); ok && len(rawTargets) > 0 {
		status.GatewayTargets = decodeGatewayTargetStates(rawTargets)
	}
	if value, ok := record.Observations["connectivity"].(map[string]any); ok {
		status.Connectivity = decodeStatusCheck(value)
	}
	if value, ok := record.Observations["checked_at"].(string); ok {
		if parsed, err := time.Parse(time.RFC3339Nano, value); err == nil {
			utc := parsed.UTC()
			status.CheckedAt = &utc
		}
	}
	switch {
	case !record.TLS:
		status.Certificate = StatusCheck{State: "not_required", Detail: "未启用 HTTPS，不校验证书"}
	case certificate == nil:
		status.Certificate = StatusCheck{State: "missing", Detail: "已启用 HTTPS 但未绑定证书"}
	default:
		state := s.certificateState(certificate.NotBefore, certificate.NotAfter, certificate.RenewalStatus)
		detail := "证书有效"
		switch state {
		case "pending":
			detail = "证书正在签发中，完成后可下发生效"
		case "failed":
			detail = "证书签发失败，请检查 DNS 凭据并重试"
		case "not_yet_valid":
			detail = "证书尚未生效，入口不能视为正常"
		case "expired":
			detail = "证书已过期，入口不能视为正常"
		case "expiring":
			detail = "证书即将过期，请及时更新"
		}
		if !certificateCoversHost(certificate.Domains, record.Host) {
			state = "domain_mismatch"
			detail = "证书域名不覆盖入口主机"
		}
		status.Certificate = StatusCheck{State: state, Detail: detail}
	}
	// Stale observations are marked stale; old results are not treated as current state.
	now := s.now()
	for _, check := range []*StatusCheck{&status.DNS, &status.Gateway, &status.Connectivity} {
		if check.CheckedAt == nil {
			continue
		}
		if now.Sub(*check.CheckedAt) > s.opts.ObservationTTL && check.State != "unknown" {
			check.State = "stale"
			if check.Detail == "" {
				check.Detail = "观测结果已过期，需要重新检查"
			}
		}
	}
	blocking, unknown, stale := false, false, false
	summaries := make([]string, 0)
	consider := func(name string, check StatusCheck) {
		switch check.State {
		case "unresolved", "expired", "not_yet_valid", "missing", "domain_mismatch", "failed", "unreachable":
			blocking = true
			summaries = append(summaries, name+"："+check.State)
		case "stale":
			stale = true
			summaries = append(summaries, name+"：stale")
		case "unknown", "not_probed", "pending":
			unknown = true
			summaries = append(summaries, name+"："+check.State)
		}
	}
	consider("DNS", status.DNS)
	consider("证书", status.Certificate)
	consider("网关", status.Gateway)
	consider("连通性", status.Connectivity)
	if status.Connectivity.State == "reachable" && status.Connectivity.HTTPStatus >= 500 {
		blocking = true
		summaries = append(summaries, fmt.Sprintf("后端：HTTP %d", status.Connectivity.HTTPStatus))
	}
	switch {
	case blocking:
		status.State = "not_ready"
	case stale:
		status.State = "stale"
	case unknown:
		status.State = "pending"
	default:
		status.State = "ready"
	}
	if len(summaries) > 0 {
		status.Detail = strings.Join(summaries, "；")
	} else {
		status.Detail = "DNS、证书、网关与连通性均正常"
	}
	return status
}

func decodeGatewayTargetStates(rawTargets []any) []gatewayTargetState {
	out := make([]gatewayTargetState, 0, len(rawTargets))
	for _, raw := range rawTargets {
		entry, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		item := gatewayTargetState{
			ClusterID: stringParam(entry, "cluster_id"),
			Cluster:   stringParam(entry, "cluster"),
			Namespace: stringParam(entry, "namespace"),
			Name:      stringParam(entry, "ingress_name"),
			State:     stringParam(entry, "state"),
			Detail:    stringParam(entry, "detail"),
			Backend:   stringParam(entry, "backend_state"),
		}
		if addrs, ok := entry["addresses"].([]any); ok {
			for _, addr := range addrs {
				if s, ok := addr.(string); ok && s != "" {
					item.Addresses = append(item.Addresses, s)
				}
			}
		}
		if checkedAt, ok := entry["checked_at"].(string); ok {
			if parsed, err := time.Parse(time.RFC3339Nano, checkedAt); err == nil {
				utc := parsed.UTC()
				item.CheckedAt = &utc
			}
		}
		out = append(out, item)
	}
	return out
}

func decodeStatusCheck(value map[string]any) StatusCheck {
	check := StatusCheck{State: "unknown"}
	if state, ok := value["state"].(string); ok && state != "" {
		check.State = state
	}
	check.Detail, _ = value["detail"].(string)
	if addresses, ok := value["addresses"].([]any); ok {
		for _, item := range addresses {
			if address, ok := item.(string); ok {
				check.Addresses = append(check.Addresses, address)
			}
		}
	}
	if status, ok := value["http_status"].(float64); ok {
		check.HTTPStatus = int(status)
	}
	if checkedAt, ok := value["checked_at"].(string); ok {
		if parsed, err := time.Parse(time.RFC3339Nano, checkedAt); err == nil {
			utc := parsed.UTC()
			check.CheckedAt = &utc
		}
	}
	return check
}

// GetIngress returns a single ingress.
func (s *Service) GetIngress(ctx context.Context, workspaceID, ingressID string) (IngressRoute, error) {
	if !isUUID(ingressID) {
		return IngressRoute{}, errInvalid("ingress_id", "")
	}
	items, err := s.ListIngresses(ctx, workspaceID, "", "")
	if err != nil {
		return IngressRoute{}, err
	}
	for _, item := range items {
		if item.ID == ingressID {
			return item, nil
		}
	}
	return IngressRoute{}, errNotFound()
}

// CreateIngress binds a host, path and service port to an app environment and validates conflicts and priority.
func (s *Service) CreateIngress(ctx context.Context, workspaceID, actorID string, in IngressInput, meta RequestMeta) (IngressRoute, error) {
	if !isUUID(in.AppID) {
		return IngressRoute{}, errInvalid("app_id", "")
	}
	if !isUUID(in.EnvironmentID) {
		return IngressRoute{}, errInvalid("environment_id", "")
	}
	if err := s.requireApp(ctx, workspaceID, in.AppID); err != nil {
		return IngressRoute{}, err
	}
	host, err := normalizeHost(in.Host)
	if err != nil {
		return IngressRoute{}, err
	}
	path, pathType, err := normalizePath(in.Path, in.PathType)
	if err != nil {
		return IngressRoute{}, err
	}
	if in.ServicePort < 1 || in.ServicePort > 65535 {
		return IngressRoute{}, errInvalid("service_port", "out_of_range")
	}
	priority := 100
	if in.Priority != nil {
		priority = *in.Priority
	}
	if priority < 0 || priority > 1000 {
		return IngressRoute{}, errInvalid("priority", "out_of_range")
	}
	environment, err := s.GetEnvironment(ctx, workspaceID, in.EnvironmentID)
	if err != nil {
		return IngressRoute{}, err
	}
	if len(environment.ClusterIDs) == 0 {
		return IngressRoute{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"reason": "environment_has_no_cluster",
			"detail": "环境尚未映射集群，无法确定入口后端位置",
		})
	}
	certificateID, err := s.resolveRouteCertificate(ctx, workspaceID, in.TLS, host, in.CertificateID)
	if err != nil {
		return IngressRoute{}, err
	}
	backend, err := normalizeBackend(in.Backend)
	if err != nil {
		return IngressRoute{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return IngressRoute{}, errUnavailable("")
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := s.validateRouteConflicts(ctx, tx, workspaceID, host, path, pathType, priority, ""); err != nil {
		return IngressRoute{}, err
	}
	now := s.now()
	var ingressID string
	err = tx.QueryRow(ctx, `
		INSERT INTO ingress_routes (
			workspace_id, app_id, environment_id, host, path, path_type, service_port, priority,
			tls, certificate_id, backend, created_by, updated_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,NULLIF($10,'')::uuid,$11,$12,$13) RETURNING id`,
		workspaceID, in.AppID, in.EnvironmentID, host, path, pathType, in.ServicePort, priority,
		in.TLS, certificateID, marshaled(backend), actorID, now).Scan(&ingressID)
	if err != nil {
		return IngressRoute{}, errUnavailable("")
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
		Action: "infra.ingress.create", TargetKind: "ingress_route", TargetID: ingressID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{
			"app_id": in.AppID, "environment_id": in.EnvironmentID, "host": host,
			"path": path, "service_port": in.ServicePort, "priority": priority, "tls": in.TLS,
		},
	}); err != nil {
		return IngressRoute{}, errUnavailable("")
	}
	if err := tx.Commit(ctx); err != nil {
		return IngressRoute{}, errUnavailable("")
	}
	return s.GetIngress(ctx, workspaceID, ingressID)
}

func (s *Service) resolveRouteCertificate(ctx context.Context, workspaceID string, tlsEnabled bool, host, certificateID string) (string, error) {
	if !tlsEnabled {
		if strings.TrimSpace(certificateID) != "" {
			return "", errInvalid("certificate_id", "certificate_requires_tls")
		}
		return "", nil
	}
	if strings.TrimSpace(certificateID) == "" {
		return "", v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"reason": "certificate_required_for_tls",
			"detail": "启用 HTTPS 需要绑定已签发或导入的证书",
		})
	}
	if !isUUID(certificateID) {
		return "", errInvalid("certificate_id", "")
	}
	certificate, err := s.GetCertificate(ctx, workspaceID, certificateID)
	if err != nil {
		return "", err
	}
	if certificate.NotAfter == nil {
		return "", v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"reason": "certificate_not_issued",
			"detail": "证书尚未签发完成，暂不可绑定到入口",
		})
	}
	if !certificateCoversHost(certificate.Domains, host) {
		return "", v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"reason": "certificate_domain_mismatch", "host": host, "domains": certificate.Domains,
			"detail": "证书域名不覆盖该入口主机",
		})
	}
	return certificate.ID, nil
}

// validateRouteConflicts checks path conflicts on the same host. The same path, or overlapping prefixes with the same priority, counts as a conflict.
func (s *Service) validateRouteConflicts(ctx context.Context, tx pgx.Tx, workspaceID, host, path, pathType string, priority int, excludeID string) error {
	// Serialize writes on the same host to avoid concurrent creation of conflicting ingresses.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, workspaceID+"|"+host); err != nil {
		return errUnavailable("")
	}
	rows, err := tx.Query(ctx, `
		SELECT id, path, path_type, priority, app_id, environment_id
		FROM ingress_routes
		WHERE workspace_id = $1 AND host = $2 AND ($3 = '' OR id <> NULLIF($3,'')::uuid)`,
		workspaceID, host, excludeID)
	if err != nil {
		return errUnavailable("")
	}
	defer rows.Close()
	conflicts := make([]map[string]any, 0)
	for rows.Next() {
		var id, otherPath, otherType, appID, environmentID string
		var otherPriority int
		if err := rows.Scan(&id, &otherPath, &otherType, &otherPriority, &appID, &environmentID); err != nil {
			return errUnavailable("")
		}
		conflict := false
		reason := ""
		if otherPath == path && otherType == pathType {
			conflict, reason = true, "same_path"
		} else if otherType == "prefix" && pathType == "prefix" &&
			(isPathPrefix(otherPath, path) || isPathPrefix(path, otherPath)) && otherPriority == priority {
			conflict, reason = true, "overlapping_prefix_same_priority"
		}
		if conflict {
			conflicts = append(conflicts, map[string]any{
				"ingress_id": id, "app_id": appID, "environment_id": environmentID,
				"path": otherPath, "path_type": otherType, "priority": otherPriority, "reason": reason,
			})
		}
	}
	if err := rows.Err(); err != nil {
		return errUnavailable("")
	}
	if len(conflicts) > 0 {
		return v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason": "ingress_conflict", "host": host, "conflicts": conflicts,
			"detail": "同一主机上存在冲突的域名路径；可调整路径或提高优先级",
		})
	}
	return nil
}

// UpdateIngress updates an ingress. TLS and port changes reset observations so old state cannot pass for the new ingress.
func (s *Service) UpdateIngress(ctx context.Context, workspaceID, ingressID, actorID string, in IngressInput, meta RequestMeta) (IngressRoute, error) {
	if !isUUID(ingressID) {
		return IngressRoute{}, errInvalid("ingress_id", "")
	}
	current, err := s.GetIngress(ctx, workspaceID, ingressID)
	if err != nil {
		return IngressRoute{}, err
	}
	appID := strings.TrimSpace(in.AppID)
	if appID == "" {
		appID = current.AppID
	}
	environmentID := strings.TrimSpace(in.EnvironmentID)
	if environmentID == "" {
		environmentID = current.EnvironmentID
	}
	if !isUUID(appID) || !isUUID(environmentID) {
		return IngressRoute{}, errInvalid("app_id", "")
	}
	if err := s.requireApp(ctx, workspaceID, appID); err != nil {
		return IngressRoute{}, err
	}
	host, err := normalizeHost(in.Host)
	if err != nil {
		return IngressRoute{}, err
	}
	path, pathType, err := normalizePath(in.Path, in.PathType)
	if err != nil {
		return IngressRoute{}, err
	}
	if in.ServicePort < 1 || in.ServicePort > 65535 {
		return IngressRoute{}, errInvalid("service_port", "out_of_range")
	}
	priority := current.Priority
	if in.Priority != nil {
		priority = *in.Priority
	}
	if priority < 0 || priority > 1000 {
		return IngressRoute{}, errInvalid("priority", "out_of_range")
	}
	if _, err := s.GetEnvironment(ctx, workspaceID, environmentID); err != nil {
		return IngressRoute{}, err
	}
	certificateID, err := s.resolveRouteCertificate(ctx, workspaceID, in.TLS, host, in.CertificateID)
	if err != nil {
		return IngressRoute{}, err
	}
	backend := current.Backend
	if len(in.Backend) > 0 {
		backend, err = normalizeBackend(in.Backend)
		if err != nil {
			return IngressRoute{}, err
		}
	}
	// Clean up previously pushed K8s resources before migrating environments or disabling TLS so nothing is leaked.
	clearDeployedTargets := false
	if current.EnvironmentID != environmentID {
		if err := s.gatewayCleanup(ctx, workspaceID, current); err != nil {
			return IngressRoute{}, err
		}
		clearDeployedTargets = true
	} else if current.TLS && !in.TLS {
		targets, loadErr := s.loadDeployedTargets(ctx, workspaceID, current.ID)
		if loadErr != nil {
			return IngressRoute{}, loadErr
		}
		if err := s.gatewayCleanupTLSSecrets(ctx, workspaceID, targets); err != nil {
			return IngressRoute{}, err
		}
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return IngressRoute{}, errUnavailable("")
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := s.validateRouteConflicts(ctx, tx, workspaceID, host, path, pathType, priority, ingressID); err != nil {
		return IngressRoute{}, err
	}
	now := s.now()
	// Ephemeral observations reset on config change while deployed_targets stays intact unless migrated and cleaned above.
	tag, err := tx.Exec(ctx, `
		UPDATE ingress_routes
		SET app_id = $3, environment_id = $4, host = $5, path = $6, path_type = $7,
		    service_port = $8, priority = $9, tls = $10, certificate_id = NULLIF($11,'')::uuid,
		    backend = $12, observations = '{}'::jsonb,
		    deployed_targets = CASE WHEN $14 THEN '[]'::jsonb ELSE deployed_targets END,
		    updated_at = $13, version = version + 1
		WHERE workspace_id = $1 AND id = $2`,
		workspaceID, ingressID, appID, environmentID, host, path, pathType,
		in.ServicePort, priority, in.TLS, certificateID, marshaled(backend), now, clearDeployedTargets)
	if err != nil {
		return IngressRoute{}, errUnavailable("")
	}
	if tag.RowsAffected() == 0 {
		return IngressRoute{}, errNotFound()
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
		Action: "infra.ingress.update", TargetKind: "ingress_route", TargetID: ingressID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"host": host, "path": path, "service_port": in.ServicePort, "tls": in.TLS},
	}); err != nil {
		return IngressRoute{}, errUnavailable("")
	}
	if err := tx.Commit(ctx); err != nil {
		return IngressRoute{}, errUnavailable("")
	}
	return s.GetIngress(ctx, workspaceID, ingressID)
}

// DeleteIngress deletes an ingress.
//
// An Ingress object already pushed to the cluster must really be removed first; otherwise deleting the record leaves an unmanaged route behind.
// If the cluster is unreachable, refuse the deletion and keep the record so the user can retry after restoring connectivity.
func (s *Service) DeleteIngress(ctx context.Context, workspaceID, ingressID, actorID string, meta RequestMeta) error {
	if !isUUID(ingressID) {
		return errInvalid("ingress_id", "")
	}
	route, err := s.GetIngress(ctx, workspaceID, ingressID)
	if err != nil {
		return err
	}
	if err := s.gatewayCleanup(ctx, workspaceID, route); err != nil {
		return err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return errUnavailable("")
	}
	defer func() { _ = tx.Rollback(ctx) }()
	tag, err := tx.Exec(ctx, `DELETE FROM ingress_routes WHERE workspace_id = $1 AND id = $2`, workspaceID, ingressID)
	if err != nil {
		return errUnavailable("")
	}
	if tag.RowsAffected() == 0 {
		return errNotFound()
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
		Action: "infra.ingress.delete", TargetKind: "ingress_route", TargetID: ingressID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"detail": "已移除平台下发的入口对象并解除平台侧绑定"},
	}); err != nil {
		return errUnavailable("")
	}
	return tx.Commit(ctx)
}

// VerifyIngress checks DNS and connectivity and recomputes the certificate state.
//
// The gateway sync state comes from the ingress controller's report; without a report it stays unknown rather than pretending to be synced.
func (s *Service) VerifyIngress(ctx context.Context, workspaceID, ingressID, actorID string, meta RequestMeta) (IngressRoute, error) {
	route, err := s.GetIngress(ctx, workspaceID, ingressID)
	if err != nil {
		return IngressRoute{}, err
	}
	dns, connectivity, err := s.verifyAndPersistIngress(ctx, workspaceID, route, true, actorID, meta)
	if err != nil {
		return IngressRoute{}, err
	}
	_ = dns
	_ = connectivity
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

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return dns, connectivity, errUnavailable("")
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `
		UPDATE ingress_routes SET observations = $3, updated_at = $4, version = version + 1
		WHERE workspace_id = $1 AND id = $2`, workspaceID, route.ID, marshaled(observations), now); err != nil {
		return dns, connectivity, errUnavailable("")
	}
	if writeAudit {
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
			Action: "infra.ingress.verify", TargetKind: "ingress_route", TargetID: route.ID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{"dns": dns.State, "connectivity": connectivity.State, "http_status": connectivity.HTTPStatus},
		}); err != nil {
			return dns, connectivity, errUnavailable("")
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return dns, connectivity, errUnavailable("")
	}
	return dns, connectivity, nil
}

// VerifyActiveIngresses refreshes observations for applied or previously verified ingress routes across workspaces.
func (s *Service) VerifyActiveIngresses(ctx context.Context) {
	if s.pool == nil {
		return
	}
	rows, err := s.pool.Query(ctx, `
		SELECT workspace_id::text, id::text
		FROM ingress_routes
		WHERE jsonb_array_length(deployed_targets) > 0 OR observations <> '{}'::jsonb`)
	if err != nil {
		return
	}
	type routeRef struct {
		workspaceID string
		ingressID   string
	}
	refs := make([]routeRef, 0)
	for rows.Next() {
		var ref routeRef
		if rows.Scan(&ref.workspaceID, &ref.ingressID) == nil {
			refs = append(refs, ref)
		}
	}
	rows.Close()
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

// isBlockedProbeIP rejects loopback, private, link-local, CGNAT, multicast, and unspecified addresses to prevent SSRF.
func isBlockedProbeIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if v4 := ip.To4(); v4 != nil {
		ip = v4
		// RFC 6598 Carrier-Grade NAT (100.64.0.0/10)
		if ip[0] == 100 && ip[1] >= 64 && ip[1] <= 127 {
			return true
		}
	}
	return ip.IsLoopback() ||
		ip.IsPrivate() ||
		ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() ||
		ip.IsMulticast() ||
		ip.IsUnspecified()
}

// newSafeProbeHTTPClient builds an HTTP client that blocks connections and redirects to private/loopback/link-local IPs.
func newSafeProbeHTTPClient(timeout time.Duration, resolver HostResolver) *http.Client {
	dialer := &net.Dialer{Timeout: timeout}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(address)
			if err != nil {
				return nil, err
			}
			if ip := net.ParseIP(host); ip != nil {
				if isBlockedProbeIP(ip) {
					return nil, errors.New("probe target address is blocked (private or loopback)")
				}
				return dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
			}
			addrs, err := resolver.LookupHost(ctx, host)
			if err != nil || len(addrs) == 0 {
				if err != nil {
					return nil, err
				}
				return nil, errors.New("probe target host did not resolve")
			}
			var safeIPs []string
			for _, addr := range addrs {
				parsed := net.ParseIP(addr)
				if isBlockedProbeIP(parsed) {
					return nil, errors.New("probe target resolved to blocked private or loopback address")
				}
				safeIPs = append(safeIPs, parsed.String())
			}
			return dialer.DialContext(ctx, network, net.JoinHostPort(safeIPs[0], port))
		},
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			host := req.URL.Hostname()
			if ip := net.ParseIP(host); ip != nil && isBlockedProbeIP(ip) {
				return errors.New("redirect to private or loopback address blocked")
			}
			return nil
		},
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
	// Prefer deployed_targets when persisted so probes align with clusters actually serving the route.
	if isUUID(route.ID) {
		var deployedRaw []byte
		if err := s.pool.QueryRow(ctx, `
			SELECT deployed_targets FROM ingress_routes WHERE workspace_id = $1 AND id = $2`,
			workspaceID, route.ID).Scan(&deployedRaw); err == nil {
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
	// Fall back to app_environment_scopes when the route has not been applied yet.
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
	rows, err := s.pool.Query(ctx, `
		SELECT ec.cluster_id::text, coalesce(c.ingress_mode, ''), coalesce(c.ingress_http_port, 0), coalesce(c.ingress_https_port, 0)
		FROM environment_clusters ec
		JOIN clusters c ON c.id = ec.cluster_id
		WHERE ec.workspace_id = $1 AND ec.environment_id = $2 AND ec.state = 'active'
		  AND c.detached_at IS NULL AND c.destroyed_at IS NULL`,
		workspaceID, route.EnvironmentID)
	if err != nil {
		return 0
	}
	defer rows.Close()
	configs := make([]clusterIngressProbeConfig, 0)
	for rows.Next() {
		var cfg clusterIngressProbeConfig
		if err := rows.Scan(&cfg.ClusterID, &cfg.Mode, &cfg.HTTPPort, &cfg.HTTPSPort); err != nil {
			return 0
		}
		configs = append(configs, cfg)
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

// ReportIngressObservation reports the ingress gateway sync state from the executor (machine credential).
func (s *Service) ReportIngressObservation(ctx context.Context, workspaceID, ingressID string, in IngressObservationInput) (IngressRoute, error) {
	if !isUUID(ingressID) {
		return IngressRoute{}, errInvalid("ingress_id", "")
	}
	state := strings.TrimSpace(in.GatewayState)
	if state != "synced" && state != "pending" && state != "failed" {
		return IngressRoute{}, errInvalid("gateway_state", "must_be_synced_pending_or_failed")
	}
	now := s.now()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return IngressRoute{}, errUnavailable("")
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var observations []byte
	if err := tx.QueryRow(ctx, `
		SELECT observations FROM ingress_routes
		WHERE workspace_id = $1 AND id = $2 FOR UPDATE`, workspaceID, ingressID).Scan(&observations); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return IngressRoute{}, errNotFound()
		}
		return IngressRoute{}, errUnavailable("")
	}
	payload := unmarshalMap(observations)
	payload["gateway"] = statusCheckPayload(StatusCheck{State: state, Detail: in.Detail, CheckedAt: &now})
	if _, err := tx.Exec(ctx, `
		UPDATE ingress_routes SET observations = $3, updated_at = $4, version = version + 1
		WHERE workspace_id = $1 AND id = $2`, workspaceID, ingressID, marshaled(payload), now); err != nil {
		return IngressRoute{}, errUnavailable("")
	}
	if err := tx.Commit(ctx); err != nil {
		return IngressRoute{}, errUnavailable("")
	}
	return s.GetIngress(ctx, workspaceID, ingressID)
}
