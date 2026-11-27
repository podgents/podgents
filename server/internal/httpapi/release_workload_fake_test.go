package httpapi_test

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Fake cluster extension for Deployment and Service writes, pod lists, pod logs, and
// metrics APIs. It models only the Kubernetes API protocol shape.

type fakeKubeDeployment struct {
	Namespace       string
	Name            string
	Replicas        int
	Image           string
	Env             []any
	Annotations     map[string]string
	ResourceVersion int
	Generation      int64
	ReadyReplicas   int
}

// handleWorkload handles release-related cluster APIs and returns false when no route matches.
func (f *fakeKube) handleWorkload(w http.ResponseWriter, r *http.Request) bool {
	path := r.URL.Path
	switch {
	case strings.HasPrefix(path, "/apis/batch/v1/namespaces/") && strings.Contains(path, "/jobs"):
		f.handleJobs(w, r)
		return true
	case strings.HasPrefix(path, "/apis/apps/v1/namespaces/") && strings.Contains(path, "/deployments"):
		f.handleDeployments(w, r)
		return true
	case strings.HasPrefix(path, "/apis/metrics.k8s.io/v1beta1/namespaces/"):
		f.handleMetrics(w, r)
		return true
	case strings.HasPrefix(path, "/api/v1/namespaces/") && strings.Contains(path, "/pods/") &&
		strings.HasSuffix(path, "/log"):
		f.handlePodLog(w, r)
		return true
	case strings.HasPrefix(path, "/api/v1/namespaces/") && strings.HasSuffix(path, "/pods") &&
		r.Method == http.MethodGet:
		f.handlePodList(w, r)
		return true
	case strings.HasPrefix(path, "/api/v1/namespaces/") && strings.HasSuffix(path, "/services") &&
		r.Method == http.MethodPost:
		f.handleServiceCreate(w, r)
		return true
	case strings.HasPrefix(path, "/api/v1/namespaces/") && strings.Contains(path, "/services/") &&
		(r.Method == http.MethodPut || r.Method == http.MethodDelete || r.Method == http.MethodGet):
		f.handleServiceObject(w, r)
		return true
	}
	return false
}

func (f *fakeKube) handleDeployments(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/apis/apps/v1/namespaces/")
	parts := strings.Split(rest, "/")
	namespace := parts[0]
	switch {
	case len(parts) == 2 && parts[1] == "deployments" && r.Method == http.MethodPost,
		len(parts) >= 3 && r.Method == http.MethodPost:
		var body struct {
			Metadata struct {
				Name string `json:"name"`
			} `json:"metadata"`
			Spec struct {
				Replicas int `json:"replicas"`
				Template struct {
					Metadata struct {
						Annotations map[string]string `json:"annotations"`
					} `json:"metadata"`
					Spec struct {
						Containers []struct {
							Image string `json:"image"`
							Env   []any  `json:"env"`
						} `json:"containers"`
					} `json:"spec"`
				} `json:"template"`
			} `json:"spec"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		// Cancellation gate: signal that the Deployment write started, then block until the test releases it.
		if f.deploymentStarted != nil {
			select {
			case f.deploymentStarted <- struct{}{}:
			default:
			}
		}
		if f.deploymentGate != nil {
			<-f.deploymentGate
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.failDeployment {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		deployment := &fakeKubeDeployment{
			Namespace: namespace, Name: body.Metadata.Name, Replicas: body.Spec.Replicas,
			Annotations: map[string]string{}, ResourceVersion: 1, Generation: 1,
		}
		applyFakeDeploymentPayload(deployment, body.Spec.Replicas, body.Spec.Template.Metadata.Annotations,
			body.Spec.Template.Spec.Containers)
		f.settleDeployment(deployment)
		f.deployments[namespace+"/"+deployment.Name] = deployment
		f.deploymentWrites++
		writeTestJSON(w, deploymentObject(deployment))
		return
	case strings.Contains(r.URL.Path, "/deployments/") && r.Method == http.MethodGet:
		name := parts[len(parts)-1]
		f.mu.Lock()
		deployment, ok := f.deployments[namespace+"/"+name]
		f.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		writeTestJSON(w, deploymentObject(deployment))
		return
	case strings.Contains(r.URL.Path, "/deployments/") && r.Method == http.MethodPut:
		name := parts[len(parts)-1]
		var body struct {
			Metadata struct {
				ResourceVersion string `json:"resourceVersion"`
			} `json:"metadata"`
			Spec struct {
				Replicas int `json:"replicas"`
				Template struct {
					Metadata struct {
						Annotations map[string]string `json:"annotations"`
					} `json:"metadata"`
					Spec struct {
						Containers []struct {
							Image string `json:"image"`
							Env   []any  `json:"env"`
						} `json:"containers"`
					} `json:"spec"`
				} `json:"template"`
			} `json:"spec"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		defer f.mu.Unlock()
		deployment, ok := f.deployments[namespace+"/"+name]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if f.failDeployment {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		deployment.Generation++
		deployment.ResourceVersion++
		applyFakeDeploymentPayload(deployment, body.Spec.Replicas, body.Spec.Template.Metadata.Annotations,
			body.Spec.Template.Spec.Containers)
		f.settleDeployment(deployment)
		f.deploymentWrites++
		writeTestJSON(w, deploymentObject(deployment))
		return
	case strings.Contains(r.URL.Path, "/deployments/") && r.Method == http.MethodDelete:
		name := parts[len(parts)-1]
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.failDeploymentDelete {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		if _, ok := f.deployments[namespace+"/"+name]; !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		delete(f.deployments, namespace+"/"+name)
		delete(f.services, namespace+"/"+name)
		writeTestJSON(w, map[string]any{"kind": "Status", "status": "Success"})
		return
	}
	w.WriteHeader(http.StatusNotFound)
}

func applyFakeDeploymentPayload(deployment *fakeKubeDeployment, replicas int, annotations map[string]string,
	containers []struct {
		Image string `json:"image"`
		Env   []any  `json:"env"`
	}) {
	deployment.Replicas = replicas
	if annotations != nil {
		deployment.Annotations = annotations
	}
	if len(containers) > 0 {
		deployment.Image = containers[0].Image
		deployment.Env = containers[0].Env
	}
}

// settleDeployment converges the fake rollout immediately; failRollout simulates an image pull failure.
func (f *fakeKube) settleDeployment(deployment *fakeKubeDeployment) {
	if f.failRollout && deployment.Replicas > 0 {
		deployment.ReadyReplicas = 0
		return
	}
	deployment.ReadyReplicas = deployment.Replicas
	if deployment.Replicas > 0 {
		f.services[deployment.Namespace+"/"+deployment.Name] = deployment.Replicas
	} else {
		f.services[deployment.Namespace+"/"+deployment.Name] = 0
	}
}

func deploymentObject(deployment *fakeKubeDeployment) map[string]any {
	return map[string]any{
		"metadata": map[string]any{
			"name": deployment.Name, "namespace": deployment.Namespace,
			"generation":      deployment.Generation,
			"resourceVersion": strconv.Itoa(deployment.ResourceVersion),
		},
		"spec": map[string]any{"replicas": deployment.Replicas},
		"status": map[string]any{
			"observedGeneration": deployment.Generation,
			"replicas":           deployment.ReadyReplicas,
			"readyReplicas":      deployment.ReadyReplicas,
			"availableReplicas":  deployment.ReadyReplicas,
			"updatedReplicas":    deployment.ReadyReplicas,
		},
	}
}

func (f *fakeKube) handleServiceCreate(w http.ResponseWriter, r *http.Request) {
	namespace := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/v1/namespaces/"), "/services")
	var body struct {
		Metadata struct {
			Name string `json:"name"`
		} `json:"metadata"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.services[namespace+"/"+body.Metadata.Name] = 0
	writeTestJSON(w, map[string]any{"kind": "Service", "metadata": map[string]any{"name": body.Metadata.Name}})
}

func (f *fakeKube) handleServiceObject(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/v1/namespaces/"), "/")
	if len(parts) < 3 {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	key := parts[0] + "/" + parts[2]
	f.mu.Lock()
	_, ok := f.services[key]
	f.mu.Unlock()
	switch r.Method {
	case http.MethodDelete:
		f.mu.Lock()
		delete(f.services, key)
		f.mu.Unlock()
		writeTestJSON(w, map[string]any{"kind": "Status", "status": "Success"})
	case http.MethodPut:
		writeTestJSON(w, map[string]any{"kind": "Service"})
	default:
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		writeTestJSON(w, map[string]any{
			"metadata": map[string]any{"name": parts[2], "resourceVersion": "1"},
			"spec":     map[string]any{"clusterIP": "10.43.0.10"},
		})
	}
}

// handlePodList derives pods from Deployments and filters by labelSelector.
func (f *fakeKube) handlePodList(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/v1/namespaces/")
	parts := strings.Split(rest, "/")
	if len(parts) < 2 || parts[1] != "pods" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	namespace := parts[0]
	selector := r.URL.Query().Get("labelSelector")
	name := ""
	for _, item := range strings.Split(selector, ",") {
		if strings.HasPrefix(item, "app.kubernetes.io/name=") {
			name = strings.TrimPrefix(item, "app.kubernetes.io/name=")
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	items := []any{}
	for _, deployment := range f.deployments {
		if deployment.Namespace != namespace {
			continue
		}
		if name != "" && deployment.Name != name {
			continue
		}
		for index := 0; index < deployment.Replicas; index++ {
			podName := deployment.Name + "-" + strconv.Itoa(index)
			ready := index < deployment.ReadyReplicas
			containerStatus := map[string]any{
				"name": "app", "ready": ready, "restartCount": 0,
				"state": map[string]any{"running": map[string]any{
					"startedAt": time.Now().UTC().Add(-time.Minute).Format(time.RFC3339),
				}},
			}
			phase := "Running"
			if !ready {
				phase = "Pending"
				containerStatus["state"] = map[string]any{"waiting": map[string]any{
					"reason": "ImagePullBackOff", "message": "pull access denied",
				}}
			}
			items = append(items, map[string]any{
				"metadata": map[string]any{"name": podName, "namespace": namespace,
					"labels": map[string]any{"app.kubernetes.io/name": deployment.Name}},
				"spec": map[string]any{"nodeName": "worker-1"},
				"status": map[string]any{
					"phase": phase, "containerStatuses": []any{containerStatus},
				},
			})
		}
	}
	writeTestJSON(w, map[string]any{"items": items})
}

func (f *fakeKube) handlePodLog(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/v1/namespaces/")
	parts := strings.Split(rest, "/")
	if len(parts) < 4 {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	key := parts[0] + "/" + parts[2]
	f.mu.Lock()
	forced := f.podLogStatus
	logs, ok := f.podLogs[key]
	lineDelay := f.podLogLineDelay
	idleHold := f.podLogIdleHold
	f.mu.Unlock()
	if forced != 0 {
		w.WriteHeader(forced)
		return
	}
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if logs == "" && idleHold == 0 {
		// No container output: return 200 with an empty body.
		w.Header().Set("Content-Type", "text/plain")
		w.WriteHeader(http.StatusOK)
		return
	}
	lines := []string{}
	if logs != "" {
		lines = strings.Split(strings.TrimRight(logs, "\n"), "\n")
	}
	tail := len(lines)
	if raw := r.URL.Query().Get("tailLines"); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 && parsed < tail {
			tail = parsed
			lines = lines[len(lines)-tail:]
		}
	}
	since := r.URL.Query().Get("sinceTime")
	w.Header().Set("Content-Type", "text/plain")
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)
	if flusher != nil {
		flusher.Flush()
	}
	for _, line := range lines {
		if lineDelay > 0 {
			// Slow output: emit logs at long intervals without timing out the whole request.
			select {
			case <-r.Context().Done():
				return
			case <-time.After(lineDelay):
			}
		}
		if since != "" && strings.HasPrefix(line, "20") {
			if timestamp := strings.SplitN(line, " ", 2)[0]; timestamp <= since {
				continue
			}
		}
		if _, err := w.Write([]byte(line + "\n")); err != nil {
			return
		}
		if flusher != nil {
			flusher.Flush()
		}
	}
	if idleHold > 0 {
		// Idle follow: keep the connection open with no new lines until the client cancels or the simulated window ends.
		select {
		case <-r.Context().Done():
		case <-time.After(idleHold):
		}
	}
}

func (f *fakeKube) handleMetrics(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	disabled := f.metricsDisabled
	deployments := make([]*fakeKubeDeployment, 0, len(f.deployments))
	for _, deployment := range f.deployments {
		deployments = append(deployments, deployment)
	}
	f.mu.Unlock()
	if disabled {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	namespace := strings.Split(strings.TrimPrefix(r.URL.Path, "/apis/metrics.k8s.io/v1beta1/namespaces/"), "/")[0]
	now := time.Now().UTC().Format(time.RFC3339)
	items := []any{}
	for _, deployment := range deployments {
		if deployment.Namespace != namespace {
			continue
		}
		for index := 0; index < deployment.Replicas; index++ {
			items = append(items, map[string]any{
				"metadata":  map[string]any{"name": deployment.Name + "-" + strconv.Itoa(index)},
				"timestamp": now,
				"containers": []any{map[string]any{
					"name": "app", "usage": map[string]any{"cpu": "25m", "memory": "64Mi"},
				}},
			})
		}
	}
	writeTestJSON(w, map[string]any{"kind": "PodMetricsList", "items": items})
}

func (f *fakeKube) handleJobs(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/apis/batch/v1/namespaces/")
	parts := strings.Split(rest, "/")
	namespace := parts[0]
	f.mu.Lock()
	if f.jobs == nil {
		f.jobs = map[string]bool{}
	}
	failJob := f.failPreDeployJob
	f.mu.Unlock()
	if len(parts) == 2 && parts[1] == "jobs" && r.Method == http.MethodPost {
		var body struct {
			Metadata struct {
				Name string `json:"name"`
			} `json:"metadata"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.jobs[namespace+"/"+body.Metadata.Name] = true
		f.mu.Unlock()
		writeTestJSON(w, map[string]any{"kind": "Job", "metadata": map[string]any{"name": body.Metadata.Name}})
		return
	}
	if len(parts) >= 3 {
		key := namespace + "/" + parts[2]
		switch r.Method {
		case http.MethodDelete:
			f.mu.Lock()
			delete(f.jobs, key)
			f.mu.Unlock()
			writeTestJSON(w, map[string]any{"kind": "Status", "status": "Success"})
		default:
			f.mu.Lock()
			exists := f.jobs[key]
			f.mu.Unlock()
			if !exists {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			status := map[string]any{"succeeded": 1}
			if failJob {
				status = map[string]any{"failed": 1}
			}
			writeTestJSON(w, map[string]any{
				"kind":     "Job",
				"metadata": map[string]any{"name": parts[2]},
				"status":   status,
			})
		}
	}
}
