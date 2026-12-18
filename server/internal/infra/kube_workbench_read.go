package infra

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// ListKubeResources queries and normalizes one Kubernetes resource collection.
func (s *Service) ListKubeResources(ctx context.Context, workspaceID, clusterID, kind, namespace, labelSelector, fieldSelector string) (KubeResourceList, error) {
	spec, ok := kubeResourceSpecs[strings.ToLower(strings.TrimSpace(kind))]
	if !ok {
		return KubeResourceList{}, errInvalid("kind", "unsupported_resource_kind")
	}
	ns := strings.TrimSpace(namespace)
	if ns == "_all" {
		ns = ""
	}
	if ns != "" && validateNamespace(ns) != nil {
		return KubeResourceList{}, errInvalid("namespace", "invalid")
	}
	client, err := s.ClusterClientFor(ctx, workspaceID, clusterID)
	if err != nil {
		return KubeResourceList{}, err
	}
	callCtx, cancel := context.WithTimeout(ctx, client.Timeout())
	defer cancel()
	return s.listKubeResourcesWithClient(callCtx, client, spec, ns, strings.TrimSpace(labelSelector), strings.TrimSpace(fieldSelector))
}

func (s *Service) listKubeResourcesWithClient(ctx context.Context, client *ClusterClient, spec kubeResourceSpec, namespace, labelSelector, fieldSelector string) (KubeResourceList, error) {
	path := spec.listPath(namespace)
	params := url.Values{}
	if labelSelector != "" {
		params.Set("labelSelector", labelSelector)
	}
	if fieldSelector != "" {
		params.Set("fieldSelector", fieldSelector)
	}
	if encoded := params.Encode(); encoded != "" {
		path += "?" + encoded
	}

	var metricsMap map[string]KubeResourceTotals
	metricsAvailable := false
	var wg sync.WaitGroup
	if spec.Key == "pods" || spec.Key == "nodes" {
		wg.Add(1)
		go func() {
			defer wg.Done()
			metricsPath := "/apis/metrics.k8s.io/v1beta1/nodes"
			if spec.Key == "pods" {
				if namespace != "" {
					metricsPath = "/apis/metrics.k8s.io/v1beta1/namespaces/" + url.PathEscape(namespace) + "/pods"
				} else {
					metricsPath = "/apis/metrics.k8s.io/v1beta1/pods"
				}
			}
			st, data, err := client.DoRaw(ctx, http.MethodGet, metricsPath, nil, "", 8<<20)
			if err == nil && st >= 200 && st < 300 && len(data) > 0 {
				parsed := parseMetricsMap(spec.Key, data)
				if len(parsed) > 0 {
					metricsMap = parsed
					metricsAvailable = true
				}
			}
		}()
	}

	status, payload, err := client.DoRaw(ctx, http.MethodGet, path, nil, "", 16<<20)
	wg.Wait()
	if err != nil {
		return KubeResourceList{}, kubeTransportError(err)
	}
	if status < 200 || status >= 300 {
		return KubeResourceList{}, kubeHTTPError(status, payload, spec.Key)
	}

	if spec.Key == "events" {
		events := parseEventItems(payload)
		items := make([]map[string]any, 0, len(events))
		for _, event := range events {
			items = append(items, map[string]any{
				"name":               event.Name,
				"namespace":          event.Namespace,
				"type":               event.Type,
				"reason":             event.Reason,
				"message":            event.Message,
				"involved_kind":      event.InvolvedKind,
				"involved_name":      event.InvolvedName,
				"involved_namespace": event.InvolvedNS,
				"count":              event.Count,
				"source":             event.Source,
				"first_timestamp":    event.FirstTimestamp,
				"last_timestamp":     event.LastTimestamp,
			})
		}
		return KubeResourceList{Kind: spec.Key, Namespace: namespace, Items: items}, nil
	}

	var list rawObjectList
	if err := json.Unmarshal(payload, &list); err != nil {
		return KubeResourceList{}, v1.NewAPIError(v1.ErrUnavailable, map[string]any{
			"reason": "cluster_response_invalid",
			"detail": err.Error(),
		})
	}

	items := make([]map[string]any, 0, len(list.Items))
	for _, raw := range list.Items {
		items = append(items, summarizeResource(spec.Key, raw, metricsMap))
	}
	return KubeResourceList{
		Kind:             spec.Key,
		Namespace:        namespace,
		MetricsAvailable: metricsAvailable,
		Items:            items,
	}, nil
}

// GetKubeResource returns a single Kubernetes resource's clean YAML, structured object, and related events.
func (s *Service) GetKubeResource(ctx context.Context, workspaceID, clusterID, actorID, kind, namespace, name string, revealSecrets bool, meta RequestMeta) (KubeResourceDetail, error) {
	spec, ok := kubeResourceSpecs[strings.ToLower(strings.TrimSpace(kind))]
	if !ok {
		return KubeResourceDetail{}, errInvalid("kind", "unsupported_resource_kind")
	}
	ns := strings.TrimSpace(namespace)
	name = strings.TrimSpace(name)
	if !validateKubeIdentifier(name) {
		return KubeResourceDetail{}, errInvalid("name", "invalid")
	}
	if spec.Namespaced && validateNamespace(ns) != nil {
		return KubeResourceDetail{}, errInvalid("namespace", "invalid")
	}
	client, err := s.ClusterClientFor(ctx, workspaceID, clusterID)
	if err != nil {
		return KubeResourceDetail{}, err
	}
	callCtx, cancel := context.WithTimeout(ctx, client.Timeout())
	defer cancel()
	detail, err := s.getKubeResourceWithClient(callCtx, client, spec, ns, name, revealSecrets)
	if err != nil {
		return KubeResourceDetail{}, err
	}
	if spec.Key == "secrets" && revealSecrets {
		s.recordKubeAudit(ctx, workspaceID, actorID, "infra.k8s.secret_read", clusterID, map[string]any{
			"namespace": ns, "name": name,
		}, meta)
	}
	return detail, nil
}

func (s *Service) getKubeResourceWithClient(ctx context.Context, client *ClusterClient, spec kubeResourceSpec, namespace, name string, revealSecrets bool) (KubeResourceDetail, error) {
	status, payload, err := client.DoRaw(ctx, http.MethodGet, spec.itemPath(namespace, name), nil, "", 4<<20)
	if err != nil {
		return KubeResourceDetail{}, kubeTransportError(err)
	}
	if status < 200 || status >= 300 {
		return KubeResourceDetail{}, kubeHTTPError(status, payload, spec.Key)
	}
	var obj map[string]any
	if err := json.Unmarshal(payload, &obj); err != nil {
		return KubeResourceDetail{}, v1.NewAPIError(v1.ErrUnavailable, map[string]any{
			"reason": "cluster_response_invalid",
			"detail": err.Error(),
		})
	}
	if meta, ok := obj["metadata"].(map[string]any); ok {
		delete(meta, "managedFields")
	}
	redacted := false
	if spec.Key == "secrets" && !revealSecrets {
		redacted = redactSecretObject(obj)
	}
	yamlBytes, err := marshalCleanYAML(obj)
	if err != nil {
		return KubeResourceDetail{}, v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "yaml_encode_failed"})
	}

	relatedEvents := []KubeEventItem{}
	if spec.Key != "events" {
		evPath := "/api/v1/events"
		if spec.Namespaced && namespace != "" {
			evPath = "/api/v1/namespaces/" + url.PathEscape(namespace) + "/events"
		}
		evPath += "?fieldSelector=" + url.QueryEscape("involvedObject.name="+name+",involvedObject.kind="+spec.Kind)
		if evStatus, evPayload, evErr := client.DoRaw(ctx, http.MethodGet, evPath, nil, "", 2<<20); evErr == nil && evStatus >= 200 && evStatus < 300 {
			relatedEvents = parseEventItems(evPayload)
			if len(relatedEvents) > 30 {
				relatedEvents = relatedEvents[:30]
			}
		}
	}

	return KubeResourceDetail{
		Kind:           spec.Key,
		Namespace:      namespace,
		Name:           name,
		YAML:           string(yamlBytes),
		Object:         obj,
		Events:         relatedEvents,
		SecretRedacted: redacted,
	}, nil
}

// OpenKubePodLogs opens a snapshot or follow log stream for any pod in the cluster.
func (s *Service) OpenKubePodLogs(ctx context.Context, workspaceID, clusterID, namespace, pod, container string, tail int, previous, timestamps, follow bool) (io.ReadCloser, error) {
	ns := strings.TrimSpace(namespace)
	pod = strings.TrimSpace(pod)
	container = strings.TrimSpace(container)
	if validateNamespace(ns) != nil {
		return nil, errInvalid("namespace", "invalid")
	}
	if !validateKubeIdentifier(pod) {
		return nil, errInvalid("pod", "invalid")
	}
	if container != "" && !dnsLabelPattern.MatchString(container) {
		return nil, errInvalid("container", "invalid")
	}
	tail = sqlkit.ClampLimit(tail, 200, 5000)
	client, err := s.ClusterClientFor(ctx, workspaceID, clusterID)
	if err != nil {
		return nil, err
	}
	params := url.Values{}
	params.Set("tailLines", strconv.Itoa(tail))
	if container != "" {
		params.Set("container", container)
	}
	if previous {
		params.Set("previous", "true")
	}
	if timestamps {
		params.Set("timestamps", "true")
	}
	if follow {
		params.Set("follow", "true")
	}
	path := "/api/v1/namespaces/" + url.PathEscape(ns) + "/pods/" + url.PathEscape(pod) + "/log?" + params.Encode()
	body, status, errBody, err := client.StreamWithErrorBody(ctx, path)
	if err != nil {
		return nil, kubeTransportError(err)
	}
	if status < 200 || status >= 300 || body == nil {
		return nil, kubeHTTPError(status, errBody, "pods/log")
	}
	return body, nil
}

func (s *Service) recordKubeAudit(ctx context.Context, workspaceID, actorID, action, clusterID string, details map[string]any, meta RequestMeta) {
	if s.pool == nil {
		return
	}
	if err := sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		return audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
			Action: action, TargetKind: "cluster", TargetID: clusterID,
			RequestID: meta.RequestID, TraceID: meta.TraceID, Details: details,
		})
	}); err != nil {
		slog.Default().Warn("kube_audit_failed", "action", action, "cluster_id", clusterID, "error", err)
	}
}
