package release

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/podgents/podgents/server/internal/infra"
)

func buildSecretObject(namespace, name, secretType, resourceVersion string, labels map[string]string, rawData map[string][]byte) map[string]any {
	data := map[string]any{}
	for key, value := range rawData {
		data[key] = base64.StdEncoding.EncodeToString(value)
	}
	metadata := map[string]any{
		"name": name, "namespace": namespace, "labels": anyMap(labels),
	}
	if resourceVersion != "" {
		metadata["resourceVersion"] = resourceVersion
	}
	return map[string]any{
		"apiVersion": "v1", "kind": "Secret", "metadata": metadata,
		"type": secretType, "data": data,
	}
}

func (w workloadTarget) secretObject(resourceVersion string) map[string]any {
	names := namesForApp(w.AppID)
	rawData := make(map[string][]byte, len(w.SecretData))
	for key, value := range w.SecretData {
		rawData[key] = []byte(value)
	}
	return buildSecretObject(w.Namespace, names.Secret, "Opaque", resourceVersion, w.labels(), rawData)
}

func dockerConfigServer(host, imageRef string) string {
	trimmed := strings.TrimSpace(host)
	if trimmed != "" {
		if strings.Contains(trimmed, "://") {
			if parsed, err := url.Parse(trimmed); err == nil && parsed.Host != "" {
				trimmed = parsed.Host
			}
		} else if idx := strings.Index(trimmed, "/"); idx > 0 {
			trimmed = trimmed[:idx]
		}
	}
	if trimmed == "" {
		trimmed = registryHostFromImage(imageRef)
	}
	lower := strings.ToLower(trimmed)
	if lower == "docker.io" || lower == "index.docker.io" || lower == "registry-1.docker.io" {
		return "https://index.docker.io/v1/"
	}
	return trimmed
}

func registryHostFromImage(image string) string {
	image = strings.TrimSpace(image)
	if at := strings.Index(image, "@"); at >= 0 {
		image = image[:at]
	}
	slash := strings.Index(image, "/")
	if slash < 0 {
		return "docker.io"
	}
	first := image[:slash]
	if strings.Contains(first, ".") || strings.Contains(first, ":") || first == "localhost" {
		return first
	}
	return "docker.io"
}

func buildDockerConfigJSON(server, username, password string) ([]byte, error) {
	authToken := base64.StdEncoding.EncodeToString([]byte(username + ":" + password))
	payload := map[string]any{
		"auths": map[string]any{
			server: map[string]any{
				"username": username,
				"password": password,
				"auth":     authToken,
			},
		},
	}
	return json.Marshal(payload)
}

func applyNamedSecret(ctx context.Context, client *infra.ClusterClient, namespace, workspaceID, secretName, secretType string,
	labels map[string]string, rawData map[string][]byte) (map[string]any, error) {
	if err := client.EnsureNamespace(ctx, namespace, workspaceID); err != nil {
		return nil, err
	}
	if len(rawData) == 0 {
		status, err := client.Do(ctx, http.MethodDelete, secretPath(namespace, secretName), nil, nil)
		if err != nil {
			return nil, err
		}
		return map[string]any{"secret": secretName, "removed": status == http.StatusOK || status == http.StatusNotFound}, nil
	}
	existing, found, err := getObject(ctx, client, secretPath(namespace, secretName))
	if err != nil {
		return nil, err
	}
	var out map[string]any
	status := 0
	if !found {
		body := buildSecretObject(namespace, secretName, secretType, "", labels, rawData)
		status, err = client.Do(ctx, http.MethodPost, secretsPath(namespace), body, &out)
		if err != nil {
			return nil, err
		}
		if status == http.StatusConflict {
			existing, found, err = getObject(ctx, client, secretPath(namespace, secretName))
			if err != nil {
				return nil, err
			}
		}
	}
	if found {
		body := buildSecretObject(namespace, secretName, secretType, metadataString(existing, "resourceVersion"), labels, rawData)
		status, err = client.Do(ctx, http.MethodPut, secretPath(namespace, secretName), body, &out)
		if err != nil {
			return nil, err
		}
	}
	if status < 200 || status >= 300 {
		return nil, fmt.Errorf("写入应用 Secret 返回 HTTP %d", status)
	}
	return map[string]any{"secret": secretName}, nil
}

// applySecret writes the snapshot's secrets into a cluster Secret, deleting any stale Secret when empty.
func applySecret(ctx context.Context, client *infra.ClusterClient, target workloadTarget) (map[string]any, error) {
	names := namesForApp(target.AppID)
	rawData := make(map[string][]byte, len(target.SecretData))
	if len(target.SecretKeys) > 0 {
		for key, value := range target.SecretData {
			rawData[key] = []byte(value)
		}
	}
	meta, err := applyNamedSecret(ctx, client, target.Namespace, target.WorkspaceID, names.Secret, "Opaque", target.labels(), rawData)
	if err != nil {
		return nil, err
	}
	if len(target.SecretKeys) > 0 {
		meta["keys"] = target.SecretKeys
	}
	return meta, nil
}

func applyComponentSecret(ctx context.Context, client *infra.ClusterClient, namespace, workspaceID, secretName string,
	labels map[string]string, secretData map[string]string) error {
	rawData := make(map[string][]byte, len(secretData))
	for key, value := range secretData {
		rawData[key] = []byte(value)
	}
	_, err := applyNamedSecret(ctx, client, namespace, workspaceID, secretName, "Opaque", labels, rawData)
	return err
}

func applyPullSecret(ctx context.Context, client *infra.ClusterClient, namespace, workspaceID, secretName string,
	labels map[string]string, server, username, password string) (bool, error) {
	if username == "" && password == "" {
		_, err := applyNamedSecret(ctx, client, namespace, workspaceID, secretName, "kubernetes.io/dockerconfigjson", labels, nil)
		return false, err
	}
	cfg, err := buildDockerConfigJSON(server, username, password)
	if err != nil {
		return false, err
	}
	_, err = applyNamedSecret(ctx, client, namespace, workspaceID, secretName, "kubernetes.io/dockerconfigjson", labels,
		map[string][]byte{".dockerconfigjson": cfg})
	if err != nil {
		return false, err
	}
	return true, nil
}
