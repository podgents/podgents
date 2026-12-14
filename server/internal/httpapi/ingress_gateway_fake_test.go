package httpapi_test

import (
	"encoding/json"
	"net/http"
	"strings"
)

// fakeKubeIngress is an Ingress object in the fake cluster. observedGeneration indicates whether the controller accepted the latest configuration.
type fakeKubeIngress struct {
	Namespace          string
	Name               string
	Host               string
	Path               string
	PathType           string
	ServiceName        string
	ServicePort        int
	TLSSecret          string
	IngressClass       string
	Generation         int64
	ObservedGeneration int64
	Addresses          []string
	ResourceVersion    int
}

// handleGateway handles cluster API calls for ingress delivery and observation; returns false if no branch matches.
func (f *fakeKube) handleGateway(w http.ResponseWriter, r *http.Request) bool {
	path := r.URL.Path
	if r.Method == http.MethodGet && strings.HasPrefix(path, "/api/v1/namespaces/") &&
		!strings.Contains(strings.TrimPrefix(path, "/api/v1/namespaces/"), "/") {
		name := strings.TrimPrefix(path, "/api/v1/namespaces/")
		f.mu.Lock()
		exists := f.namespaces[name]
		f.mu.Unlock()
		if !exists {
			w.WriteHeader(http.StatusNotFound)
			return true
		}
		writeTestJSON(w, map[string]any{"kind": "Namespace", "metadata": map[string]any{"name": name}})
		return true
	}
	switch {
	case path == "/api/v1/namespaces" && r.Method == http.MethodPost:
		var body struct {
			Metadata struct {
				Name string `json:"name"`
			} `json:"metadata"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.namespaces[body.Metadata.Name] = true
		f.mu.Unlock()
		writeTestJSON(w, map[string]any{"kind": "Namespace", "metadata": map[string]any{"name": body.Metadata.Name}})
		return true
	case strings.HasPrefix(path, "/api/v1/namespaces/") && strings.HasSuffix(path, "/secrets"):
		namespace := strings.TrimSuffix(strings.TrimPrefix(path, "/api/v1/namespaces/"), "/secrets")
		var body struct {
			Metadata struct {
				Name            string `json:"name"`
				ResourceVersion string `json:"resourceVersion"`
			} `json:"metadata"`
			Data map[string]string `json:"data"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		// The API server rejects a create carrying a resourceVersion before it checks for name conflicts.
		if body.Metadata.ResourceVersion != "" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"kind":"Status","message":"resourceVersion should not be set on objects to be created"}`))
			return true
		}
		key := namespace + "/" + body.Metadata.Name
		f.mu.Lock()
		_, exists := f.secrets[key]
		if !exists {
			f.secrets[key] = body.Data
		}
		f.mu.Unlock()
		if exists {
			w.WriteHeader(http.StatusConflict)
			return true
		}
		writeTestJSON(w, map[string]any{"kind": "Secret"})
		return true
	case strings.Contains(path, "/secrets/"):
		parts := strings.Split(strings.TrimPrefix(path, "/api/v1/namespaces/"), "/")
		if len(parts) < 3 {
			return false
		}
		key := parts[0] + "/" + parts[2]
		switch r.Method {
		case http.MethodPut:
			var body struct {
				Data map[string]string `json:"data"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			f.mu.Lock()
			hook := f.onSecretPut
			f.mu.Unlock()
			if hook != nil {
				if override := hook(key); override != 0 {
					w.WriteHeader(override)
					return true
				}
			}
			f.mu.Lock()
			f.secrets[key] = body.Data
			f.secretWrites++
			f.mu.Unlock()
			writeTestJSON(w, map[string]any{"kind": "Secret"})
			return true
		case http.MethodDelete:
			f.mu.Lock()
			delete(f.secrets, key)
			f.mu.Unlock()
			writeTestJSON(w, map[string]any{"kind": "Status", "status": "Success"})
			return true
		}
		f.mu.Lock()
		getHook := f.onSecretGet
		f.mu.Unlock()
		if getHook != nil {
			getHook(key)
		}
		f.mu.Lock()
		data, ok := f.secrets[key]
		f.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return true
		}
		writeTestJSON(w, map[string]any{
			"metadata": map[string]any{"name": parts[2], "resourceVersion": "1"},
			"data":     data,
		})
		return true
	case strings.HasSuffix(path, "/ingresses") && r.Method == http.MethodPost:
		namespace := strings.TrimSuffix(strings.TrimPrefix(path, "/apis/networking.k8s.io/v1/namespaces/"), "/ingresses")
		var body fakeKubeIngressPayload
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.failIngressCreate {
			w.WriteHeader(http.StatusInternalServerError)
			return true
		}
		ingress := &fakeKubeIngress{
			Namespace: namespace, Name: body.Metadata.Name, Generation: 1,
			ObservedGeneration: 1, ResourceVersion: 1,
		}
		body.apply(ingress)
		f.ingresses[namespace+"/"+ingress.Name] = ingress
		writeTestJSON(w, map[string]any{"kind": "Ingress"})
		return true
	case strings.Contains(path, "/ingresses"):
		parts := strings.Split(strings.TrimPrefix(path, "/apis/networking.k8s.io/v1/namespaces/"), "/")
		if len(parts) < 3 {
			return false
		}
		key := parts[0] + "/" + parts[2]
		f.mu.Lock()
		defer f.mu.Unlock()
		ingress, ok := f.ingresses[key]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return true
		}
		switch r.Method {
		case http.MethodDelete:
			delete(f.ingresses, key)
			writeTestJSON(w, map[string]any{"kind": "Status", "status": "Success"})
			return true
		case http.MethodPut:
			var body fakeKubeIngressPayload
			_ = json.NewDecoder(r.Body).Decode(&body)
			ingress.Generation++
			ingress.ObservedGeneration = ingress.Generation
			ingress.ResourceVersion++
			body.apply(ingress)
			writeTestJSON(w, map[string]any{"kind": "Ingress"})
			return true
		}
		writeTestJSON(w, map[string]any{
			"metadata": map[string]any{"name": ingress.Name, "generation": ingress.Generation},
			"status": map[string]any{
				"observedGeneration": ingress.ObservedGeneration,
				"loadBalancer":       map[string]any{"ingress": loadBalancerEntries(ingress.Addresses)},
			},
		})
		return true
	case strings.Contains(path, "/services/") || strings.Contains(path, "/endpoints/"):
		parts := strings.Split(strings.TrimPrefix(path, "/api/v1/namespaces/"), "/")
		if len(parts) < 3 {
			return false
		}
		key := parts[0] + "/" + parts[2]
		f.mu.Lock()
		ready, ok := f.services[key]
		f.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return true
		}
		if strings.Contains(path, "/services/") {
			writeTestJSON(w, map[string]any{"kind": "Service"})
			return true
		}
		addresses := make([]any, 0, ready)
		for index := 0; index < ready; index++ {
			addresses = append(addresses, map[string]any{"ip": "10.42.0." + string(rune('1'+index))})
		}
		writeTestJSON(w, map[string]any{"subsets": []any{map[string]any{"addresses": addresses}}})
		return true
	}
	return false
}

type fakeKubeIngressPayload struct {
	Metadata struct {
		Name string `json:"name"`
	} `json:"metadata"`
	Spec struct {
		IngressClassName string `json:"ingressClassName"`
		Rules            []struct {
			Host string `json:"host"`
			HTTP struct {
				Paths []struct {
					Path     string `json:"path"`
					PathType string `json:"pathType"`
					Backend  struct {
						Service struct {
							Name string `json:"name"`
							Port struct {
								Number int `json:"number"`
							} `json:"port"`
						} `json:"service"`
					} `json:"backend"`
				} `json:"paths"`
			} `json:"http"`
		} `json:"rules"`
		TLS []struct {
			SecretName string `json:"secretName"`
		} `json:"tls"`
	} `json:"spec"`
}

func (p fakeKubeIngressPayload) apply(ingress *fakeKubeIngress) {
	ingress.IngressClass = p.Spec.IngressClassName
	if len(p.Spec.Rules) > 0 {
		ingress.Host = p.Spec.Rules[0].Host
		if len(p.Spec.Rules[0].HTTP.Paths) > 0 {
			ingress.Path = p.Spec.Rules[0].HTTP.Paths[0].Path
			ingress.PathType = p.Spec.Rules[0].HTTP.Paths[0].PathType
			ingress.ServiceName = p.Spec.Rules[0].HTTP.Paths[0].Backend.Service.Name
			ingress.ServicePort = p.Spec.Rules[0].HTTP.Paths[0].Backend.Service.Port.Number
		}
	}
	if len(p.Spec.TLS) > 0 {
		ingress.TLSSecret = p.Spec.TLS[0].SecretName
	}
}

func loadBalancerEntries(addresses []string) []any {
	out := make([]any, 0, len(addresses))
	for _, address := range addresses {
		out = append(out, map[string]any{"ip": address})
	}
	return out
}

// addService registers a backend service and ready endpoint count in the fake cluster.
func (f *fakeKube) addService(namespace, name string, readyEndpoints int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.services[namespace+"/"+name] = readyEndpoints
}

// setIngressAddresses makes the fake controller publish external addresses.
func (f *fakeKube) setIngressAddresses(namespace, name string, addresses ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if ingress, ok := f.ingresses[namespace+"/"+name]; ok {
		ingress.Addresses = addresses
	}
}

// setIngressCreateFailure makes Ingress creation fail in the fake cluster for failure and retry paths.
func (f *fakeKube) setIngressCreateFailure(fail bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failIngressCreate = fail
}

// callsSnapshot returns a copy of the received request list.
func (f *fakeKube) callsSnapshot() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string{}, f.calls...)
}

func (f *fakeKube) ingressCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.ingresses)
}

func (f *fakeKube) secretData(namespace, name string) map[string]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.secrets[namespace+"/"+name]
}

func (f *fakeKube) dropIngress(namespace, name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.ingresses, namespace+"/"+name)
}
