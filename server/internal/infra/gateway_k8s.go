package infra

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

func ensureNamespace(ctx context.Context, endpoint kubeEndpoint, namespace, workspaceID string) error {
	status, err := endpoint.do(ctx, http.MethodGet, "/api/v1/namespaces/"+namespace, nil, nil)
	if err != nil {
		return fmt.Errorf("读取命名空间失败：%w", err)
	}
	if status == http.StatusOK {
		return nil
	}
	if status != http.StatusNotFound {
		return fmt.Errorf("读取命名空间返回 HTTP %d", status)
	}
	body := map[string]any{
		"apiVersion": "v1", "kind": "Namespace",
		"metadata": map[string]any{
			"name": namespace,
			"labels": map[string]string{
				gatewayManagedLabel:   gatewayManagedValue,
				gatewayWorkspaceLabel: workspaceID,
			},
		},
	}
	status, err = endpoint.do(ctx, http.MethodPost, "/api/v1/namespaces", body, nil)
	if err != nil {
		return fmt.Errorf("创建命名空间失败：%w", err)
	}
	if status == http.StatusConflict {
		return nil
	}
	if status < 200 || status >= 300 {
		return fmt.Errorf("创建命名空间返回 HTTP %d", status)
	}
	return nil
}

var (
	errStaleCertificateSync = errors.New("stale certificate sync")
	errStaleRouteBinding    = errors.New("stale route certificate binding")
)

func (s *Service) ensureTLSSecretChecked(ctx context.Context, endpoint kubeEndpoint, workspaceID, namespace, name, routeID, certificateID, host, expectedFingerprint string) error {
	if certificateID == "" {
		return fmt.Errorf("启用 HTTPS 但入口没有绑定证书")
	}
	for attempt := 0; attempt < 2; attempt++ {
		var existing struct {
			Metadata struct {
				ResourceVersion string `json:"resourceVersion"`
			} `json:"metadata"`
		}
		getStatus, err := endpoint.do(ctx, http.MethodGet, "/api/v1/namespaces/"+namespace+"/secrets/"+name, nil, &existing)
		if err != nil {
			return fmt.Errorf("读取 TLS Secret 失败：%w", err)
		}
		if getStatus != http.StatusOK && getStatus != http.StatusNotFound {
			return fmt.Errorf("读取 TLS Secret 返回 HTTP %d", getStatus)
		}

		if routeID != "" {
			var boundTLS bool
			var boundCertID *string
			if err := s.pool.QueryRow(ctx, `
				SELECT tls, certificate_id::text FROM ingress_routes
				WHERE workspace_id = $1 AND id = $2`,
				workspaceID, routeID).Scan(&boundTLS, &boundCertID); err != nil {
				if sqlkit.IsNotFound(err) {
					return errStaleRouteBinding
				}
				return fmt.Errorf("校验入口证书绑定失败")
			}
			if !boundTLS || boundCertID == nil || *boundCertID != certificateID {
				return errStaleRouteBinding
			}
		}

		certificate, err := s.GetCertificate(ctx, workspaceID, certificateID)
		if err != nil {
			return fmt.Errorf("读取证书失败：%s", apiReason(err))
		}
		if expectedFingerprint != "" && certificate.FingerprintSHA256 != expectedFingerprint {
			return errStaleCertificateSync
		}
		if !certificateCoversHost(certificate.Domains, host) {
			return fmt.Errorf("证书域名不覆盖入口主机 %s", host)
		}
		switch s.certificateState(certificate.NotBefore, certificate.NotAfter, certificate.RenewalStatus) {
		case "pending", "failed":
			return fmt.Errorf("证书尚未签发完成，不能下发到网关")
		case "not_yet_valid":
			return fmt.Errorf("证书尚未生效，不能下发到网关")
		case "expired":
			return fmt.Errorf("证书已过期，不能下发到网关")
		}
		var certificatePEM, fingerprint string
		var keySecretID *string
		if err := s.pool.QueryRow(ctx, `
			SELECT certificate_pem, key_secret_id::text, fingerprint_sha256 FROM certificates
			WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL`,
			workspaceID, certificateID).Scan(&certificatePEM, &keySecretID, &fingerprint); err != nil {
			if sqlkit.IsNotFound(err) {
				return fmt.Errorf("证书不存在")
			}
			return fmt.Errorf("读取证书失败")
		}
		if expectedFingerprint != "" && fingerprint != expectedFingerprint {
			return errStaleCertificateSync
		}
		if strings.TrimSpace(certificatePEM) == "" || keySecretID == nil || *keySecretID == "" {
			return fmt.Errorf("证书内容或私钥尚未就绪")
		}
		privateKey, err := s.openSecret(ctx, workspaceID, *keySecretID)
		if err != nil {
			return fmt.Errorf("证书私钥不可用")
		}
		body := map[string]any{
			"apiVersion": "v1", "kind": "Secret", "type": "kubernetes.io/tls",
			"metadata": map[string]any{
				"name": name, "namespace": namespace,
				"labels": map[string]string{
					gatewayManagedLabel:   gatewayManagedValue,
					gatewayWorkspaceLabel: workspaceID,
				},
			},
			"data": map[string]string{
				"tls.crt": base64.StdEncoding.EncodeToString([]byte(strings.TrimSpace(certificatePEM))),
				"tls.key": base64.StdEncoding.EncodeToString([]byte(strings.TrimSpace(privateKey))),
			},
		}

		switch getStatus {
		case http.StatusNotFound:
			delete(body["metadata"].(map[string]any), "resourceVersion")
			status, err := endpoint.do(ctx, http.MethodPost, "/api/v1/namespaces/"+namespace+"/secrets", body, nil)
			if err != nil {
				return fmt.Errorf("创建 TLS Secret 失败：%w", err)
			}
			if status == http.StatusConflict && attempt == 0 {
				continue
			}
			if status < 200 || status >= 300 {
				return fmt.Errorf("创建 TLS Secret 返回 HTTP %d", status)
			}
			return nil
		case http.StatusOK:
			metadata := body["metadata"].(map[string]any)
			metadata["resourceVersion"] = existing.Metadata.ResourceVersion
			status, err := endpoint.do(ctx, http.MethodPut, "/api/v1/namespaces/"+namespace+"/secrets/"+name, body, nil)
			if err != nil {
				return fmt.Errorf("更新 TLS Secret 失败：%w", err)
			}
			if status == http.StatusConflict && attempt == 0 {
				continue
			}
			if status < 200 || status >= 300 {
				return fmt.Errorf("更新 TLS Secret 返回 HTTP %d", status)
			}
			return nil
		}
	}
	return nil
}

type gatewayIngressSpec struct {
	Namespace    string
	Name         string
	Host         string
	Path         string
	PathType     string
	ServiceName  string
	ServicePort  int
	TLS          bool
	TLSSecret    string
	IngressClass string
	Priority     int
	WorkspaceID  string
}

func (s *Service) upsertIngress(ctx context.Context, endpoint kubeEndpoint, spec gatewayIngressSpec) error {
	pathType := "Prefix"
	if strings.EqualFold(spec.PathType, "exact") {
		pathType = "Exact"
	}
	path := spec.Path
	if path == "" {
		path = "/"
	}
	metadata := map[string]any{
		"name": spec.Name, "namespace": spec.Namespace,
		"labels": map[string]string{
			gatewayManagedLabel:   gatewayManagedValue,
			gatewayWorkspaceLabel: spec.WorkspaceID,
			gatewayIngressLabel:   spec.Name,
		},
		"annotations": map[string]string{
			gatewayPriorityAnnotation: fmt.Sprintf("%d", spec.Priority),
		},
	}
	body := map[string]any{
		"apiVersion": "networking.k8s.io/v1",
		"kind":       "Ingress",
		"metadata":   metadata,
		"spec": map[string]any{
			"rules": []any{map[string]any{
				"host": spec.Host,
				"http": map[string]any{"paths": []any{map[string]any{
					"path":     path,
					"pathType": pathType,
					"backend": map[string]any{"service": map[string]any{
						"name": spec.ServiceName,
						"port": map[string]any{"number": spec.ServicePort},
					}},
				}}},
			}},
		},
	}
	specPayload := body["spec"].(map[string]any)
	if strings.TrimSpace(spec.IngressClass) != "" {
		specPayload["ingressClassName"] = spec.IngressClass
	}
	if spec.TLS && spec.TLSSecret != "" {
		specPayload["tls"] = []any{map[string]any{
			"hosts": []string{spec.Host}, "secretName": spec.TLSSecret,
		}}
	}
	var existing struct {
		Metadata struct {
			ResourceVersion string `json:"resourceVersion"`
		} `json:"metadata"`
	}
	status, err := endpoint.do(ctx, http.MethodGet, ingressPath(spec.Namespace, spec.Name), nil, &existing)
	if err != nil {
		return fmt.Errorf("读取入口对象失败：%w", err)
	}
	switch {
	case status == http.StatusNotFound:
		status, err = endpoint.do(ctx, http.MethodPost,
			"/apis/networking.k8s.io/v1/namespaces/"+spec.Namespace+"/ingresses", body, nil)
		if err != nil {
			return fmt.Errorf("创建入口对象失败：%w", err)
		}
		if status < 200 || status >= 300 {
			return fmt.Errorf("创建入口对象返回 HTTP %d", status)
		}
	case status == http.StatusOK:
		metadata["resourceVersion"] = existing.Metadata.ResourceVersion
		status, err = endpoint.do(ctx, http.MethodPut, ingressPath(spec.Namespace, spec.Name), body, nil)
		if err != nil {
			return fmt.Errorf("更新入口对象失败：%w", err)
		}
		if status < 200 || status >= 300 {
			return fmt.Errorf("更新入口对象返回 HTTP %d", status)
		}
	default:
		return fmt.Errorf("读取入口对象返回 HTTP %d", status)
	}
	return nil
}

// kubeEndpoint is the REST entry point for one cluster.
type kubeEndpoint struct {
	client HTTPDoer
	stream HTTPDoer
	base   string
	token  string
}

func (s *Service) kubeEndpointFor(ctx context.Context, workspaceID, clusterID string) (kubeEndpoint, error) {
	var apiServer, caPEM string
	var credentialID *string
	if err := s.pool.QueryRow(ctx, `
		SELECT api_server, coalesce(ca_cert_pem, ''), credential_secret_id
		FROM clusters WHERE workspace_id = $1 AND id = $2 AND detached_at IS NULL AND destroyed_at IS NULL`,
		workspaceID, clusterID).Scan(&apiServer, &caPEM, &credentialID); err != nil {
		if sqlkit.IsNotFound(err) {
			return kubeEndpoint{}, errNotFound()
		}
		return kubeEndpoint{}, errUnavailable("")
	}
	if strings.TrimSpace(apiServer) == "" || credentialID == nil {
		return kubeEndpoint{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"reason": "cluster_credential_missing", "cluster_id": clusterID,
			"detail": "集群缺少 API 地址或凭据，无法下发入口",
		})
	}
	token, err := s.openSecret(ctx, workspaceID, *credentialID)
	if err != nil {
		return kubeEndpoint{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"reason": "cluster_credential_unavailable", "cluster_id": clusterID,
			"detail": "集群凭据不可用，请重新提交凭据后重试",
		})
	}
	client, err := s.probe.clientFor(caPEM)
	if err != nil {
		return kubeEndpoint{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"reason": "cluster_ca_invalid", "cluster_id": clusterID,
			"detail": "集群 CA 证书无法解析",
		})
	}
	stream, err := s.probe.streamClientFor(caPEM)
	if err != nil {
		return kubeEndpoint{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"reason": "cluster_ca_invalid", "cluster_id": clusterID,
			"detail": "集群 CA 证书无法解析",
		})
	}
	return kubeEndpoint{client: client, stream: stream, base: strings.TrimRight(apiServer, "/"), token: token}, nil
}

func (k kubeEndpoint) do(ctx context.Context, method, path string, body any, out any) (int, error) {
	var reader io.Reader
	if body != nil {
		payload, err := json.Marshal(body)
		if err != nil {
			return 0, err
		}
		reader = bytes.NewReader(payload)
	}
	request, err := http.NewRequestWithContext(ctx, method, k.base+path, reader)
	if err != nil {
		return 0, err
	}
	request.Header.Set("Accept", "application/json")
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if k.token != "" {
		request.Header.Set("Authorization", "Bearer "+k.token)
	}
	response, err := k.client.Do(request)
	if err != nil {
		return 0, err
	}
	defer func() { _ = response.Body.Close() }()
	payload, readErr := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if readErr != nil {
		return response.StatusCode, readErr
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return response.StatusCode, nil
	}
	if out != nil && len(payload) > 0 {
		if err := json.Unmarshal(payload, out); err != nil {
			return response.StatusCode, err
		}
	}
	return response.StatusCode, nil
}
