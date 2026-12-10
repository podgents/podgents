package infra

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func newWorkbenchTestClient(handler func(req *http.Request) (*http.Response, error)) *ClusterClient {
	return &ClusterClient{
		endpoint: kubeEndpoint{
			client: httpDoerFunc(handler),
			stream: httpDoerFunc(handler),
			base:   "https://kube.test",
			token:  "tok",
		},
		timeout: 5 * time.Second,
	}
}

func jsonResponse(req *http.Request, status int, body any) *http.Response {
	raw, _ := json.Marshal(body)
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(string(raw))),
		Request:    req,
	}
}

func TestCollectKubeSummaryAndTopology(t *testing.T) {
	svc := &Service{now: func() time.Time { return time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC) }}
	client := newWorkbenchTestClient(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/api/v1/nodes":
			return jsonResponse(req, http.StatusOK, map[string]any{
				"items": []any{
					map[string]any{
						"metadata": map[string]any{
							"name":   "cp-1",
							"labels": map[string]any{"node-role.kubernetes.io/control-plane": ""},
						},
						"spec": map[string]any{"unschedulable": false},
						"status": map[string]any{
							"conditions":  []any{map[string]any{"type": "Ready", "status": "True"}},
							"addresses":   []any{map[string]any{"type": "InternalIP", "address": "10.0.0.1"}},
							"capacity":    map[string]any{"cpu": "4", "memory": "8Gi", "pods": "110"},
							"allocatable": map[string]any{"cpu": "3800m", "memory": "7Gi", "pods": "110"},
							"nodeInfo":    map[string]any{"kubeletVersion": "v1.30.5+k3s1", "osImage": "Ubuntu 24.04"},
						},
					},
				},
			}), nil
		case "/api/v1/namespaces":
			return jsonResponse(req, http.StatusOK, map[string]any{
				"items": []any{
					map[string]any{"metadata": map[string]any{"name": "default"}},
					map[string]any{"metadata": map[string]any{"name": "kube-system"}},
				},
			}), nil
		case "/api/v1/pods":
			return jsonResponse(req, http.StatusOK, map[string]any{
				"items": []any{
					map[string]any{
						"metadata": map[string]any{"name": "web-0", "namespace": "default"},
						"spec": map[string]any{
							"nodeName":   "cp-1",
							"containers": []any{map[string]any{"name": "web", "image": "nginx:1.27"}},
						},
						"status": map[string]any{
							"phase":             "Running",
							"podIP":             "10.42.0.5",
							"conditions":        []any{map[string]any{"type": "Ready", "status": "True"}},
							"containerStatuses": []any{map[string]any{"name": "web", "ready": true, "restartCount": 1, "state": map[string]any{"running": map[string]any{}}}},
						},
					},
					map[string]any{
						"metadata": map[string]any{"name": "broken-0", "namespace": "default"},
						"spec": map[string]any{
							"nodeName":   "cp-1",
							"containers": []any{map[string]any{"name": "app", "image": "app:bad"}},
						},
						"status": map[string]any{
							"phase": "Running",
							"containerStatuses": []any{map[string]any{
								"name": "app", "ready": false, "restartCount": 4,
								"state": map[string]any{"waiting": map[string]any{"reason": "CrashLoopBackOff"}},
							}},
						},
					},
				},
			}), nil
		case "/apis/apps/v1/deployments":
			return jsonResponse(req, http.StatusOK, map[string]any{
				"items": []any{
					map[string]any{
						"metadata": map[string]any{"name": "web", "namespace": "default"},
						"spec":     map[string]any{"replicas": 2},
						"status":   map[string]any{"readyReplicas": 2},
					},
				},
			}), nil
		case "/apis/apps/v1/statefulsets", "/apis/apps/v1/daemonsets":
			return jsonResponse(req, http.StatusOK, map[string]any{"items": []any{}}), nil
		case "/api/v1/events":
			return jsonResponse(req, http.StatusOK, map[string]any{
				"items": []any{
					map[string]any{
						"metadata":       map[string]any{"name": "ev-1", "namespace": "default"},
						"type":           "Warning",
						"reason":         "BackOff",
						"message":        "Back-off restarting failed container",
						"involvedObject": map[string]any{"kind": "Pod", "name": "broken-0", "namespace": "default"},
						"count":          3,
						"lastTimestamp":  "2026-11-26T09:59:00Z",
					},
				},
			}), nil
		case "/apis/metrics.k8s.io/v1beta1/nodes":
			return jsonResponse(req, http.StatusOK, map[string]any{
				"items": []any{
					map[string]any{
						"metadata": map[string]any{"name": "cp-1"},
						"usage":    map[string]any{"cpu": "500000000n", "memory": "2Gi"},
					},
				},
			}), nil
		default:
			return jsonResponse(req, http.StatusNotFound, map[string]any{"message": "not found"}), nil
		}
	})

	summary, err := svc.collectKubeSummary(context.Background(), client)
	if err != nil {
		t.Fatalf("collectKubeSummary failed: %v", err)
	}
	if !summary.MetricsAvailable {
		t.Fatal("expected metrics_available = true")
	}
	if summary.Counts.NodesReady != 1 || summary.Counts.NodesTotal != 1 {
		t.Fatalf("unexpected node counts: %+v", summary.Counts)
	}
	if summary.Counts.PodsRunning != 1 || summary.Counts.PodsFailed != 1 || summary.Counts.PodsTotal != 2 {
		t.Fatalf("unexpected pod counts: %+v", summary.Counts)
	}
	if summary.Counts.DeploymentsReady != 1 || summary.Counts.WarningEvents != 1 {
		t.Fatalf("unexpected workload/event counts: %+v", summary.Counts)
	}
	if summary.Usage == nil || summary.Usage.CPUMillicores != 500 {
		t.Fatalf("unexpected usage: %+v", summary.Usage)
	}
	if len(summary.Nodes) != 1 || len(summary.Nodes[0].Pods) != 2 {
		t.Fatalf("expected 1 node with 2 topology pods, got %+v", summary.Nodes)
	}
}

func TestSecretListOmitsValuesAndDetailRedactsWhenUnauthorized(t *testing.T) {
	svc := &Service{now: func() time.Time { return time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC) }}
	client := newWorkbenchTestClient(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/api/v1/namespaces/prod/secrets":
			return jsonResponse(req, http.StatusOK, map[string]any{
				"items": []any{
					map[string]any{
						"metadata": map[string]any{"name": "db-pass", "namespace": "prod"},
						"type":     "Opaque",
						"data":     map[string]any{"password": "c2VjcmV0", "user": "cm9vdA=="},
					},
				},
			}), nil
		case "/api/v1/namespaces/prod/secrets/db-pass":
			return jsonResponse(req, http.StatusOK, map[string]any{
				"apiVersion": "v1",
				"kind":       "Secret",
				"metadata": map[string]any{
					"name":          "db-pass",
					"namespace":     "prod",
					"managedFields": []any{map[string]any{"manager": "kubectl"}},
					"annotations": map[string]any{
						"kubectl.kubernetes.io/last-applied-configuration": `{"data":{"password":"c2VjcmV0"}}`,
					},
				},
				"type": "Opaque",
				"data": map[string]any{"password": "c2VjcmV0"},
			}), nil
		case "/api/v1/namespaces/prod/events":
			return jsonResponse(req, http.StatusOK, map[string]any{"items": []any{}}), nil
		default:
			return jsonResponse(req, http.StatusNotFound, map[string]any{}), nil
		}
	})

	list, err := svc.listKubeResourcesWithClient(context.Background(), client, kubeResourceSpecs["secrets"], "prod", "", "")
	if err != nil {
		t.Fatalf("list secrets failed: %v", err)
	}
	if len(list.Items) != 1 {
		t.Fatalf("got %d secrets, want 1", len(list.Items))
	}
	if _, hasData := list.Items[0]["data"]; hasData {
		t.Fatal("secret list must never return raw data values")
	}
	keys, _ := list.Items[0]["keys"].([]string)
	if len(keys) != 2 || keys[0] != "password" || keys[1] != "user" {
		t.Fatalf("unexpected keys: %+v", keys)
	}

	detail, err := svc.getKubeResourceWithClient(context.Background(), client, kubeResourceSpecs["secrets"], "prod", "db-pass", false)
	if err != nil {
		t.Fatalf("get secret detail failed: %v", err)
	}
	if !detail.SecretRedacted {
		t.Fatal("expected secret_redacted = true when revealSecrets is false")
	}
	if strings.Contains(detail.YAML, "c2VjcmV0") || !strings.Contains(detail.YAML, "<redacted>") {
		t.Fatalf("expected redacted YAML, got:\n%s", detail.YAML)
	}
	if meta, ok := detail.Object["metadata"].(map[string]any); ok {
		annotations, _ := meta["annotations"].(map[string]any)
		if got := annotations["kubectl.kubernetes.io/last-applied-configuration"]; got != "<redacted>" {
			t.Fatalf("last-applied-configuration annotation = %v, want <redacted>", got)
		}
	} else {
		t.Fatalf("expected metadata map in secret detail object")
	}
	if strings.Contains(detail.YAML, "managedFields") {
		t.Fatalf("expected managedFields to be stripped from YAML:\n%s", detail.YAML)
	}
}

func TestApplyMultiDocYAMLUsesServerSideApply(t *testing.T) {
	svc := &Service{now: func() time.Time { return time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC) }}
	created := 0
	updated := 0
	client := newWorkbenchTestClient(func(req *http.Request) (*http.Response, error) {
		switch {
		case req.Method == http.MethodGet && req.URL.Path == "/api/v1/namespaces/staging/configmaps/cfg-new":
			return jsonResponse(req, http.StatusNotFound, map[string]any{"message": "not found"}), nil
		case req.Method == http.MethodPatch && req.URL.Path == "/api/v1/namespaces/staging/configmaps/cfg-new":
			if req.Header.Get("Content-Type") != "application/apply-patch+yaml" {
				t.Errorf("expected application/apply-patch+yaml, got %q", req.Header.Get("Content-Type"))
			}
			if req.URL.Query().Get("fieldManager") != "podgents-workbench" {
				t.Errorf("expected fieldManager=podgents-workbench, got %q", req.URL.RawQuery)
			}
			created++
			return jsonResponse(req, http.StatusOK, map[string]any{"metadata": map[string]any{"name": "cfg-new"}}), nil
		case req.Method == http.MethodGet && req.URL.Path == "/api/v1/namespaces/staging/services/svc-existing":
			return jsonResponse(req, http.StatusOK, map[string]any{"metadata": map[string]any{"name": "svc-existing", "resourceVersion": "42"}}), nil
		case req.Method == http.MethodPatch && req.URL.Path == "/api/v1/namespaces/staging/services/svc-existing":
			if req.Header.Get("Content-Type") != "application/apply-patch+yaml" {
				t.Errorf("expected application/apply-patch+yaml, got %q", req.Header.Get("Content-Type"))
			}
			updated++
			return jsonResponse(req, http.StatusOK, map[string]any{"metadata": map[string]any{"name": "svc-existing"}}), nil
		default:
			return jsonResponse(req, http.StatusBadRequest, map[string]any{"message": "unexpected " + req.Method + " " + req.URL.Path}), nil
		}
	})

	manifest := `apiVersion: v1
kind: ConfigMap
metadata:
  name: cfg-new
data:
  MODE: prod
---
apiVersion: v1
kind: Service
metadata:
  name: svc-existing
spec:
  ports:
    - port: 80
---
apiVersion: custom.io/v1
kind: UnknownCRD
metadata:
  name: bad
`
	docs, err := parseMultiYAMLObjects([]byte(manifest))
	if err != nil {
		t.Fatalf("parseMultiYAMLObjects failed: %v", err)
	}
	results := svc.applyKubeDocsWithClient(context.Background(), client, docs, "staging", false)
	if len(results) != 3 {
		t.Fatalf("got %d results, want 3", len(results))
	}
	if results[0].Action != "created" || results[0].Namespace != "staging" {
		t.Fatalf("doc 0 = %+v", results[0])
	}
	if results[1].Action != "updated" || results[1].Namespace != "staging" {
		t.Fatalf("doc 1 = %+v", results[1])
	}
	if results[2].Action != "error" {
		t.Fatalf("doc 2 expected error for unsupported kind, got %+v", results[2])
	}
	if created != 1 || updated != 1 {
		t.Fatalf("created=%d updated=%d, want 1/1", created, updated)
	}

	hasSecret, err := YAMLContainsSecret(manifest)
	if err != nil || hasSecret {
		t.Fatalf("expected hasSecret=false, got (%v, %v)", hasSecret, err)
	}
	hasSecret, err = YAMLContainsSecret(manifest + "\n---\napiVersion: v1\nkind: Secret\nmetadata:\n  name: s1\n")
	if err != nil || !hasSecret {
		t.Fatalf("expected hasSecret=true, got (%v, %v)", hasSecret, err)
	}
}
