package infra

import (
	"context"
	"fmt"
	"net"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/podgents/podgents/server/internal/sqlkit"
)

// StatusCheck is the result of one ingress layer check.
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

const ingressSelectColumns = `
	SELECT id, app_id, environment_id, host, path, path_type, service_port, priority, tls,
	       certificate_id, backend, observations, created_at, updated_at, version
	FROM ingress_routes`

func scanIngressRecord(sc sqlkit.Scanner) (ingressRecord, error) {
	var record ingressRecord
	var backend, observations []byte
	if err := sc.Scan(&record.ID, &record.AppID, &record.EnvironmentID, &record.Host, &record.Path,
		&record.PathType, &record.ServicePort, &record.Priority, &record.TLS, &record.CertificateID,
		&backend, &observations, &record.CreatedAt, &record.UpdatedAt, &record.Version); err != nil {
		return ingressRecord{}, err
	}
	record.Backend = unmarshalMap(backend)
	record.Observations = unmarshalMap(observations)
	record.CreatedAt = record.CreatedAt.UTC()
	record.UpdatedAt = record.UpdatedAt.UTC()
	return record, nil
}

// normalizeBackend validates the application load target Service name and optional port.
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
	records, err := sqlkit.QueryAll(ctx, s.pool, ingressSelectColumns+`
		WHERE workspace_id = $1
		  AND ($2 = '' OR app_id = NULLIF($2,'')::uuid)
		  AND ($3 = '' OR environment_id = NULLIF($3,'')::uuid)
		ORDER BY created_at DESC`, scanIngressRecord, workspaceID, appID, environmentID)
	if err != nil {
		return nil, errUnavailable("")
	}
	return s.assembleRoutes(ctx, workspaceID, records)
}

// GetIngress returns a single ingress by direct primary-key lookup.
func (s *Service) GetIngress(ctx context.Context, workspaceID, ingressID string) (IngressRoute, error) {
	if !isUUID(ingressID) {
		return IngressRoute{}, errInvalid("ingress_id", "")
	}
	record, err := sqlkit.QueryOneOrNotFound(ctx, s.pool, errNotFound(), ingressSelectColumns+`
		WHERE workspace_id = $1 AND id = $2`, scanIngressRecord, workspaceID, ingressID)
	if err != nil {
		return IngressRoute{}, mapTxError(err)
	}
	routes, err := s.assembleRoutes(ctx, workspaceID, []ingressRecord{record})
	if err != nil {
		return IngressRoute{}, err
	}
	if len(routes) == 0 {
		return IngressRoute{}, errNotFound()
	}
	return routes[0], nil
}

func (s *Service) assembleRoutes(ctx context.Context, workspaceID string, records []ingressRecord) ([]IngressRoute, error) {
	neededIDs := make([]string, 0)
	for _, record := range records {
		if record.CertificateID != nil && *record.CertificateID != "" {
			neededIDs = append(neededIDs, *record.CertificateID)
		}
	}
	certificates, err := s.certificatesByIDs(ctx, workspaceID, neededIDs)
	if err != nil {
		return nil, err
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

// computeIngressStatus derives the overall state from DNS, certificate, gateway, and connectivity checks.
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
