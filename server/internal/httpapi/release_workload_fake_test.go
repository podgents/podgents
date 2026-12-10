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
	Namespace            string
	Name                 string
	Replicas             int
	Image                string
	Env                  []any
	ReadinessProbe       map[string]any
	ImagePullSecrets     []any
	Annotations          map[string]string
	ServiceName          string
	VolumeClaimTemplates []any
	Affinity             map[string]any
	ResourceVersion      int
	Generation           int64
	ReadyReplicas        int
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
	case strings.HasPrefix(path, "/apis/apps/v1/namespaces/") && strings.Contains(path, "/statefulsets"):
		f.handleStatefulSets(w, r)
		return true
	case strings.HasPrefix(path, "/apis/networking.k8s.io/v1/namespaces/") && strings.Contains(path, "/networkpolicies"):
		f.handleGenericObject(w, r, "/apis/networking.k8s.io/v1/namespaces/", "networkpolicies", "NetworkPolicy", f.networkPolicies)
		return true
	case strings.HasPrefix(path, "/apis/policy/v1/namespaces/") && strings.Contains(path, "/poddisruptionbudgets"):
		f.handleGenericObject(w, r, "/apis/policy/v1/namespaces/", "poddisruptionbudgets", "PodDisruptionBudget", f.pdbs)
		return true
	case strings.HasPrefix(path, "/apis/autoscaling/v2/namespaces/") && strings.Contains(path, "/horizontalpodautoscalers"):
		f.handleGenericObject(w, r, "/apis/autoscaling/v2/namespaces/", "horizontalpodautoscalers", "HorizontalPodAutoscaler", f.hpas)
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
						ImagePullSecrets []any `json:"imagePullSecrets"`
						Containers       []struct {
							Image          string         `json:"image"`
							Env            []any          `json:"env"`
							ReadinessProbe map[string]any `json:"readinessProbe"`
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
			body.Spec.Template.Spec.ImagePullSecrets, body.Spec.Template.Spec.Containers)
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
						ImagePullSecrets []any `json:"imagePullSecrets"`
						Containers       []struct {
							Image          string         `json:"image"`
							Env            []any          `json:"env"`
							ReadinessProbe map[string]any `json:"readinessProbe"`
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
			body.Spec.Template.Spec.ImagePullSecrets, body.Spec.Template.Spec.Containers)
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
	pullSecrets []any, containers []struct {
		Image          string         `json:"image"`
		Env            []any          `json:"env"`
		ReadinessProbe map[string]any `json:"readinessProbe"`
	}) {
	deployment.Replicas = replicas
	if annotations != nil {
		deployment.Annotations = annotations
	}
	deployment.ImagePullSecrets = pullSecrets
	if len(containers) > 0 {
		deployment.Image = containers[0].Image
		deployment.Env = containers[0].Env
		deployment.ReadinessProbe = containers[0].ReadinessProbe
	}
}

// settleDeployment converges the fake rollout immediately; failRollout simulates an image pull failure.
func (f *fakeKube) settleDeployment(deployment *fakeKubeDeployment) {
	if f.failRollout && deployment.Replicas > 0 {
		deployment.ReadyReplicas = 0
		return
	}
	deployment.ReadyReplicas = deployment.Replicas
	ready := 0
	if deployment.Replicas > 0 {
		ready = deployment.Replicas
	}
	f.services[deployment.Namespace+"/"+deployment.Name] = ready
	prefix := deployment.Namespace + "/"
	for key, labels := range f.serviceLabels {
		if strings.HasPrefix(key, prefix) && labels["app.kubernetes.io/name"] == deployment.Name {
			f.services[key] = ready
		}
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

func (f *fakeKube) setServiceLabelsLocked(key string, labels map[string]string) {
	if len(labels) == 0 {
		return
	}
	copied := make(map[string]string, len(labels))
	for k, v := range labels {
		copied[k] = v
	}
	f.serviceLabels[key] = copied
}

func (f *fakeKube) handleServiceCreate(w http.ResponseWriter, r *http.Request) {
	namespace := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/v1/namespaces/"), "/services")
	var body struct {
		Metadata struct {
			Name   string            `json:"name"`
			Labels map[string]string `json:"labels"`
		} `json:"metadata"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	key := namespace + "/" + body.Metadata.Name
	f.mu.Lock()
	defer f.mu.Unlock()
	ready := 0
	if targetName := body.Metadata.Labels["app.kubernetes.io/name"]; targetName != "" {
		if dep, ok := f.deployments[namespace+"/"+targetName]; ok && dep.ReadyReplicas > 0 {
			ready = dep.ReadyReplicas
		} else if sts, ok := f.statefulsets[namespace+"/"+targetName]; ok && sts.ReadyReplicas > 0 {
			ready = sts.ReadyReplicas
		}
	}
	f.services[key] = ready
	f.setServiceLabelsLocked(key, body.Metadata.Labels)
	writeTestJSON(w, map[string]any{"kind": "Service", "metadata": map[string]any{"name": body.Metadata.Name, "labels": f.serviceLabels[key]}})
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
	labels := f.serviceLabels[key]
	f.mu.Unlock()
	switch r.Method {
	case http.MethodDelete:
		f.mu.Lock()
		delete(f.services, key)
		delete(f.serviceLabels, key)
		f.mu.Unlock()
		writeTestJSON(w, map[string]any{"kind": "Status", "status": "Success"})
	case http.MethodPut:
		var body struct {
			Metadata struct {
				Labels map[string]string `json:"labels"`
			} `json:"metadata"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.setServiceLabelsLocked(key, body.Metadata.Labels)
		updatedLabels := f.serviceLabels[key]
		f.mu.Unlock()
		writeTestJSON(w, map[string]any{"kind": "Service", "metadata": map[string]any{"name": parts[2], "labels": updatedLabels}})
	default:
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		meta := map[string]any{"name": parts[2], "resourceVersion": "1"}
		if len(labels) > 0 {
			meta["labels"] = labels
		}
		writeTestJSON(w, map[string]any{
			"metadata": meta,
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
	for _, list := range []map[string]*fakeKubeDeployment{f.deployments, f.statefulsets} {
		for _, deployment := range list {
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
	deployments := make([]*fakeKubeDeployment, 0, len(f.deployments)+len(f.statefulsets))
	for _, deployment := range f.deployments {
		deployments = append(deployments, deployment)
	}
	for _, sts := range f.statefulsets {
		deployments = append(deployments, sts)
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

func (f *fakeKube) handleStatefulSets(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/apis/apps/v1/namespaces/")
	parts := strings.Split(rest, "/")
	namespace := parts[0]
	switch {
	case len(parts) == 2 && parts[1] == "statefulsets" && r.Method == http.MethodPost:
		var body struct {
			Metadata struct {
				Name string `json:"name"`
			} `json:"metadata"`
			Spec struct {
				Replicas             int    `json:"replicas"`
				ServiceName          string `json:"serviceName"`
				VolumeClaimTemplates []any  `json:"volumeClaimTemplates"`
				Template             struct {
					Metadata struct {
						Annotations map[string]string `json:"annotations"`
					} `json:"metadata"`
					Spec struct {
						Affinity         map[string]any `json:"affinity"`
						ImagePullSecrets []any          `json:"imagePullSecrets"`
						Containers       []struct {
							Image          string         `json:"image"`
							Env            []any          `json:"env"`
							ReadinessProbe map[string]any `json:"readinessProbe"`
						} `json:"containers"`
					} `json:"spec"`
				} `json:"template"`
			} `json:"spec"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		defer f.mu.Unlock()
		sts := &fakeKubeDeployment{
			Namespace: namespace, Name: body.Metadata.Name, Replicas: body.Spec.Replicas,
			ServiceName: body.Spec.ServiceName, VolumeClaimTemplates: body.Spec.VolumeClaimTemplates,
			Affinity:    body.Spec.Template.Spec.Affinity,
			Annotations: map[string]string{}, ResourceVersion: 1, Generation: 1,
		}
		applyFakeDeploymentPayload(sts, body.Spec.Replicas, body.Spec.Template.Metadata.Annotations,
			body.Spec.Template.Spec.ImagePullSecrets, body.Spec.Template.Spec.Containers)
		f.settleDeployment(sts)
		f.statefulsets[namespace+"/"+sts.Name] = sts
		writeTestJSON(w, statefulsetObject(sts))
	case strings.Contains(r.URL.Path, "/statefulsets/") && r.Method == http.MethodGet:
		name := parts[len(parts)-1]
		f.mu.Lock()
		sts, ok := f.statefulsets[namespace+"/"+name]
		f.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		writeTestJSON(w, statefulsetObject(sts))
	case strings.Contains(r.URL.Path, "/statefulsets/") && r.Method == http.MethodPut:
		name := parts[len(parts)-1]
		var body struct {
			Spec struct {
				Replicas             int    `json:"replicas"`
				ServiceName          string `json:"serviceName"`
				VolumeClaimTemplates []any  `json:"volumeClaimTemplates"`
				Template             struct {
					Metadata struct {
						Annotations map[string]string `json:"annotations"`
					} `json:"metadata"`
					Spec struct {
						Affinity         map[string]any `json:"affinity"`
						ImagePullSecrets []any          `json:"imagePullSecrets"`
						Containers       []struct {
							Image          string         `json:"image"`
							Env            []any          `json:"env"`
							ReadinessProbe map[string]any `json:"readinessProbe"`
						} `json:"containers"`
					} `json:"spec"`
				} `json:"template"`
			} `json:"spec"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		defer f.mu.Unlock()
		sts, ok := f.statefulsets[namespace+"/"+name]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		sts.Generation++
		sts.ResourceVersion++
		if body.Spec.ServiceName != "" {
			sts.ServiceName = body.Spec.ServiceName
		}
		if body.Spec.VolumeClaimTemplates != nil {
			sts.VolumeClaimTemplates = body.Spec.VolumeClaimTemplates
		}
		if body.Spec.Template.Spec.Affinity != nil {
			sts.Affinity = body.Spec.Template.Spec.Affinity
		}
		applyFakeDeploymentPayload(sts, body.Spec.Replicas, body.Spec.Template.Metadata.Annotations,
			body.Spec.Template.Spec.ImagePullSecrets, body.Spec.Template.Spec.Containers)
		f.settleDeployment(sts)
		writeTestJSON(w, statefulsetObject(sts))
	case strings.Contains(r.URL.Path, "/statefulsets/") && r.Method == http.MethodDelete:
		name := parts[len(parts)-1]
		f.mu.Lock()
		defer f.mu.Unlock()
		if _, ok := f.statefulsets[namespace+"/"+name]; !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		delete(f.statefulsets, namespace+"/"+name)
		writeTestJSON(w, map[string]any{"kind": "Status", "status": "Success"})
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func statefulsetObject(sts *fakeKubeDeployment) map[string]any {
	return map[string]any{
		"metadata": map[string]any{
			"name": sts.Name, "namespace": sts.Namespace,
			"generation":      sts.Generation,
			"resourceVersion": strconv.Itoa(sts.ResourceVersion),
		},
		"spec": map[string]any{"replicas": sts.Replicas, "serviceName": sts.ServiceName},
		"status": map[string]any{
			"observedGeneration": sts.Generation,
			"replicas":           sts.ReadyReplicas,
			"readyReplicas":      sts.ReadyReplicas,
			"currentReplicas":    sts.ReadyReplicas,
			"updatedReplicas":    sts.ReadyReplicas,
		},
	}
}

func (f *fakeKube) handleGenericObject(w http.ResponseWriter, r *http.Request, prefix, resource, kind string,
	store map[string]map[string]any) {
	rest := strings.TrimPrefix(r.URL.Path, prefix)
	parts := strings.Split(rest, "/")
	if len(parts) < 2 || parts[1] != resource {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	namespace := parts[0]
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(parts) == 2 && r.Method == http.MethodPost {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		meta, _ := body["metadata"].(map[string]any)
		name, _ := meta["name"].(string)
		if meta == nil {
			meta = map[string]any{}
			body["metadata"] = meta
		}
		meta["resourceVersion"] = "1"
		store[namespace+"/"+name] = body
		writeTestJSON(w, body)
		return
	}
	if len(parts) >= 3 {
		key := namespace + "/" + parts[2]
		switch r.Method {
		case http.MethodGet:
			obj, ok := store[key]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			writeTestJSON(w, obj)
			return
		case http.MethodPut:
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			meta, _ := body["metadata"].(map[string]any)
			if meta == nil {
				meta = map[string]any{}
				body["metadata"] = meta
			}
			meta["resourceVersion"] = "2"
			store[key] = body
			writeTestJSON(w, body)
			return
		case http.MethodDelete:
			if _, ok := store[key]; !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			delete(store, key)
			writeTestJSON(w, map[string]any{"kind": "Status", "status": "Success", "kindRemoved": kind})
			return
		}
	}
	w.WriteHeader(http.StatusNotFound)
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
	if len(parts) == 2 && parts[1] == "jobs" && r.Method == http.MethodGet {
		f.mu.Lock()
		items := make([]map[string]any, 0)
		prefix := namespace + "/"
		for key := range f.jobs {
			if strings.HasPrefix(key, prefix) {
				items = append(items, map[string]any{
					"metadata": map[string]any{"name": strings.TrimPrefix(key, prefix)},
				})
			}
		}
		f.mu.Unlock()
		writeTestJSON(w, map[string]any{"kind": "JobList", "items": items})
		return
	}
	if len(parts) == 2 && parts[1] == "jobs" && r.Method == http.MethodPost {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		meta, _ := body["metadata"].(map[string]any)
		jobName, _ := meta["name"].(string)
		f.mu.Lock()
		f.jobs[namespace+"/"+jobName] = true
		if f.jobSpecs == nil {
			f.jobSpecs = map[string]map[string]any{}
		}
		f.jobSpecs[namespace+"/"+jobName] = body
		f.mu.Unlock()
		writeTestJSON(w, map[string]any{"kind": "Job", "metadata": map[string]any{"name": jobName}})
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
