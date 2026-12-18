package infra

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

func parseEventItems(payload []byte) []KubeEventItem {
	var list rawObjectList
	if json.Unmarshal(payload, &list) != nil {
		return []KubeEventItem{}
	}
	events := make([]KubeEventItem, 0, len(list.Items))
	for _, raw := range list.Items {
		lastTS := stringFrom(raw["lastTimestamp"])
		if lastTS == "" {
			lastTS = stringFrom(raw["eventTime"])
		}
		if lastTS == "" {
			lastTS = nestedString(raw, "metadata", "creationTimestamp")
		}
		firstTS := stringFrom(raw["firstTimestamp"])
		if firstTS == "" {
			firstTS = lastTS
		}
		count := int(int64From(raw["count"], 1))
		if count <= 0 {
			count = 1
		}
		source := nestedString(raw, "source", "component")
		if source == "" {
			source = stringFrom(raw["reportingComponent"])
		}
		events = append(events, KubeEventItem{
			Name:           nestedString(raw, "metadata", "name"),
			Namespace:      nestedString(raw, "metadata", "namespace"),
			Type:           defaultString(stringFrom(raw["type"]), "Normal"),
			Reason:         stringFrom(raw["reason"]),
			Message:        stringFrom(raw["message"]),
			InvolvedKind:   nestedString(raw, "involvedObject", "kind"),
			InvolvedName:   nestedString(raw, "involvedObject", "name"),
			InvolvedNS:     nestedString(raw, "involvedObject", "namespace"),
			Count:          count,
			Source:         source,
			FirstTimestamp: firstTS,
			LastTimestamp:  lastTS,
		})
	}
	sort.Slice(events, func(i, j int) bool {
		ti, oki := parseEventTime(events[i].LastTimestamp)
		tj, okj := parseEventTime(events[j].LastTimestamp)
		if oki && okj && !ti.Equal(tj) {
			return ti.After(tj)
		}
		if oki != okj {
			return oki
		}
		return events[i].LastTimestamp > events[j].LastTimestamp
	})
	return events
}

func parseEventTime(raw string) (time.Time, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return time.Time{}, false
	}
	if parsed, err := time.Parse(time.RFC3339Nano, trimmed); err == nil {
		return parsed, true
	}
	if parsed, err := time.Parse(time.RFC3339, trimmed); err == nil {
		return parsed, true
	}
	return time.Time{}, false
}

func parseMetricsMap(kind string, payload []byte) map[string]KubeResourceTotals {
	out := map[string]KubeResourceTotals{}
	if kind == "nodes" {
		var list struct {
			Items []struct {
				Metadata struct {
					Name string `json:"name"`
				} `json:"metadata"`
				Usage map[string]string `json:"usage"`
			} `json:"items"`
		}
		if json.Unmarshal(payload, &list) == nil {
			for _, item := range list.Items {
				out[item.Metadata.Name] = KubeResourceTotals{
					CPUMillicores: parseCPUQuantity(item.Usage["cpu"]),
					MemoryBytes:   parseMemory(item.Usage["memory"]),
				}
			}
		}
		return out
	}
	var list struct {
		Items []struct {
			Metadata struct {
				Name      string `json:"name"`
				Namespace string `json:"namespace"`
			} `json:"metadata"`
			Containers []struct {
				Usage map[string]string `json:"usage"`
			} `json:"containers"`
		} `json:"items"`
	}
	if json.Unmarshal(payload, &list) == nil {
		for _, item := range list.Items {
			var cpu, mem int64
			for _, c := range item.Containers {
				cpu += parseCPUQuantity(c.Usage["cpu"])
				mem += parseMemory(c.Usage["memory"])
			}
			out[item.Metadata.Namespace+"/"+item.Metadata.Name] = KubeResourceTotals{
				CPUMillicores: cpu,
				MemoryBytes:   mem,
			}
		}
	}
	return out
}

func containerImagesFromTemplate(obj map[string]any) []string {
	images := []string{}
	for _, raw := range sliceFrom(nestedValue(obj, "spec", "template", "spec", "containers")) {
		c, _ := raw.(map[string]any)
		if img := stringFrom(c["image"]); img != "" {
			images = appendUnique(images, img)
		}
	}
	return images
}

func redactSecretObject(obj map[string]any) bool {
	redacted := false
	for _, field := range []string{"data", "stringData"} {
		if m, ok := obj[field].(map[string]any); ok && len(m) > 0 {
			for k := range m {
				m[k] = "<redacted>"
			}
			redacted = true
		}
	}
	if meta, ok := obj["metadata"].(map[string]any); ok {
		if annotations, ok := meta["annotations"].(map[string]any); ok {
			for k := range annotations {
				if strings.Contains(strings.ToLower(k), "last-applied-configuration") {
					annotations[k] = "<redacted>"
					redacted = true
				}
			}
		}
	}
	return redacted
}

func parseCPUQuantity(value string) int64 {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return 0
	}
	if strings.HasSuffix(trimmed, "n") {
		if nanos, err := strconv.ParseInt(strings.TrimSuffix(trimmed, "n"), 10, 64); err == nil {
			return nanos / 1_000_000
		}
		return 0
	}
	if strings.HasSuffix(trimmed, "u") {
		if micros, err := strconv.ParseInt(strings.TrimSuffix(trimmed, "u"), 10, 64); err == nil {
			return micros / 1_000
		}
		return 0
	}
	return int64(parseCPU(trimmed))
}

func marshalCleanYAML(obj map[string]any) ([]byte, error) {
	var buf bytes.Buffer
	encoder := yaml.NewEncoder(&buf)
	encoder.SetIndent(2)
	if err := encoder.Encode(obj); err != nil {
		return nil, err
	}
	if err := encoder.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func parseYAMLObject(raw []byte) (map[string]any, error) {
	var decoded any
	if err := yaml.Unmarshal(raw, &decoded); err != nil {
		return nil, err
	}
	converted := normalizeYAMLValue(decoded)
	obj, ok := converted.(map[string]any)
	if !ok || obj == nil {
		return nil, errors.New("expected YAML mapping")
	}
	return obj, nil
}

func parseMultiYAMLObjects(raw []byte) ([]map[string]any, error) {
	decoder := yaml.NewDecoder(bytes.NewReader(raw))
	docs := []map[string]any{}
	for {
		var decoded any
		err := decoder.Decode(&decoded)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		if decoded == nil {
			continue
		}
		converted := normalizeYAMLValue(decoded)
		obj, ok := converted.(map[string]any)
		if !ok {
			return nil, errors.New("each YAML document must be a mapping")
		}
		docs = append(docs, obj)
	}
	return docs, nil
}

func normalizeYAMLValue(v any) any {
	switch typed := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(typed))
		for k, val := range typed {
			out[k] = normalizeYAMLValue(val)
		}
		return out
	case map[any]any:
		out := make(map[string]any, len(typed))
		for k, val := range typed {
			out[fmt.Sprint(k)] = normalizeYAMLValue(val)
		}
		return out
	case []any:
		out := make([]any, len(typed))
		for i, val := range typed {
			out[i] = normalizeYAMLValue(val)
		}
		return out
	default:
		return v
	}
}

func validateKubeIdentifier(value string) bool {
	if value == "" || len(value) > 253 {
		return false
	}
	return kubeNamePattern.MatchString(value)
}

func kubeTransportError(err error) error {
	return v1.NewAPIError(v1.ErrClusterUnreachable, map[string]any{
		"reason": "cluster_unreachable",
		"detail": err.Error(),
	})
}

func kubeHTTPError(status int, payload []byte, resource string) error {
	msg := kubeStatusMessage(payload)
	details := map[string]any{"resource": resource, "http_status": status}
	if msg != "" {
		details["detail"] = msg
	}
	switch status {
	case http.StatusUnauthorized:
		details["reason"] = "cluster_unauthorized"
		return v1.NewAPIError(v1.ErrForbidden, details)
	case http.StatusForbidden:
		details["reason"] = "cluster_rbac_forbidden"
		return v1.NewAPIError(v1.ErrForbidden, details)
	case http.StatusNotFound:
		details["reason"] = "k8s_resource_not_found"
		return v1.NewAPIError(v1.ErrNotFound, details)
	case http.StatusConflict:
		details["reason"] = "k8s_resource_conflict"
		return v1.NewAPIError(v1.ErrConflict, details)
	case http.StatusUnprocessableEntity, http.StatusBadRequest:
		details["reason"] = "k8s_invalid_manifest"
		return v1.NewAPIError(v1.ErrInvalidArgument, details)
	default:
		details["reason"] = "k8s_api_error"
		return v1.NewAPIError(v1.ErrUnavailable, details)
	}
}

func nestedValue(obj map[string]any, keys ...string) any {
	var cur any = obj
	for _, key := range keys {
		m, ok := cur.(map[string]any)
		if !ok || m == nil {
			return nil
		}
		cur = m[key]
	}
	return cur
}

func nestedString(obj map[string]any, keys ...string) string {
	return stringFrom(nestedValue(obj, keys...))
}

func stringFrom(v any) string {
	s, _ := v.(string)
	return s
}

func defaultString(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}

func boolFrom(v any) bool {
	b, _ := v.(bool)
	return b
}

func sliceFrom(v any) []any {
	s, _ := v.([]any)
	return s
}

func stringMapFrom(v any) map[string]string {
	m, ok := v.(map[string]any)
	if !ok || len(m) == 0 {
		return map[string]string{}
	}
	out := make(map[string]string, len(m))
	for k, val := range m {
		if s, ok := val.(string); ok {
			out[k] = s
		}
	}
	return out
}

func int64From(v any, fallback int64) int64 {
	switch typed := v.(type) {
	case int:
		return int64(typed)
	case int32:
		return int64(typed)
	case int64:
		return typed
	case float64:
		return int64(typed)
	case json.Number:
		if n, err := typed.Int64(); err == nil {
			return n
		}
	}
	return fallback
}

func int64FromString(value string) int64 {
	n, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
	if err != nil {
		return 0
	}
	return n
}
