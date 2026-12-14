package httpapi_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/auth"
	"github.com/podgents/podgents/server/internal/config"
	"github.com/podgents/podgents/server/internal/events"
	"github.com/podgents/podgents/server/internal/file"
	"github.com/podgents/podgents/server/internal/httpapi"
	"github.com/podgents/podgents/server/internal/idempotency"
	"github.com/podgents/podgents/server/internal/identity"
	"github.com/podgents/podgents/server/internal/infra"
	"github.com/podgents/podgents/server/internal/machine"
	"github.com/podgents/podgents/server/internal/pgtest"
	"github.com/podgents/podgents/server/internal/store"
	"github.com/podgents/podgents/server/internal/team"
	"github.com/podgents/podgents/server/internal/vault"
)

const t11Schema = "podgents_t11_it"

type t11Env struct {
	*t02Env
	machines *machine.Service
	infra    *infra.Service
	resolver *fakeResolver
}

type fakeResolver struct {
	mu      sync.Mutex
	answers map[string][]string
	fail    map[string]bool
}

func (r *fakeResolver) LookupHost(_ context.Context, host string) ([]string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.fail[host] {
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	if values, ok := r.answers[host]; ok {
		return values, nil
	}
	return []string{"203.0.113.10"}, nil
}

func (r *fakeResolver) set(host string, values []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.answers[host] = values
}

// switchTransport intercepts only ingress reachability probes and sends other requests over the real network.
type switchTransport struct {
	host    string
	handler http.Handler
}

func (t *switchTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if request.URL.Hostname() == t.host {
		recorder := httptest.NewRecorder()
		t.handler.ServeHTTP(recorder, request)
		response := recorder.Result()
		response.Request = request
		return response, nil
	}
	return http.DefaultTransport.RoundTrip(request)
}

func newT11Env(t *testing.T) *t11Env {
	t.Helper()
	dsn := pgtest.DSN(t, t11Schema)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)

	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect admin pool: %v", err)
	}
	if _, err := admin.Exec(ctx, "DROP SCHEMA IF EXISTS "+t11Schema+" CASCADE"); err != nil {
		t.Fatalf("drop test schema: %v", err)
	}
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+t11Schema); err != nil {
		t.Fatalf("create test schema: %v", err)
	}
	admin.Close()

	poolCfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("parse dsn: %v", err)
	}
	poolCfg.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		_, err := conn.Exec(ctx, "SET search_path TO "+t11Schema)
		return err
	}
	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		t.Fatalf("connect test pool: %v", err)
	}
	t.Cleanup(pool.Close)
	db := store.New(pool)
	if _, err := db.MigrateUp(ctx); err != nil {
		t.Fatalf("migrate test schema: %v", err)
	}

	cfg := config.Default()
	cfg.HTTP.PublicURL = "https://podgents.test"
	secretVault, err := vault.New(cfg.Secrets.EncryptionKey, cfg.Secrets.KeyVersion)
	if err != nil {
		t.Fatal(err)
	}
	filesDir := t.TempDir()
	fileService, err := file.New(pool, filesDir, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	identityService := identity.New(pool, cfg.Auth, cfg.I18N.Locales, cfg.I18N.DefaultLocale)
	machineService := machine.New(pool, machine.Options{
		Installer: testInstaller(t, cfg), ConnectTokenTTL: 30 * time.Minute,
		HeartbeatInterval: 30 * time.Second, OfflineAfter: 90 * time.Second,
	})

	resolver := &fakeResolver{answers: map[string][]string{}, fail: map[string]bool{}}
	ingressHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/broken") {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	infraService := infra.New(pool, secretVault, infra.Options{
		Resolver:   resolver,
		HTTPClient: &http.Client{Timeout: 2 * time.Second, Transport: &switchTransport{host: "ingress.test", handler: ingressHandler}},
	})

	reapers := team.NewRegistry(team.CoreReaper{}, machine.Reaper{}, infra.Reaper{})
	teamService := team.New(pool, time.Hour, reapers)
	teamService.SetBlobCleaner(fileService)

	logBuffer := &syncBuffer{}
	logger := slog.New(slog.NewTextHandler(logBuffer, &slog.HandlerOptions{Level: slog.LevelDebug}))
	server := httpapi.New(cfg, db, events.NewHub(), auth.Chain{identityService}, logger)
	server.Identity = identityService
	server.Team = teamService
	server.Files = fileService
	server.Machines = machineService
	server.Infra = infraService
	server.Idempotency = idempotency.New(pool, 24*time.Hour)
	httpServer := httptest.NewServer(server.Routes())
	t.Cleanup(httpServer.Close)

	return &t11Env{
		t02Env:   &t02Env{t: t, server: httpServer, pool: pool, store: db, identity: identityService, filesDir: filesDir, logs: logBuffer},
		machines: machineService,
		infra:    infraService,
		resolver: resolver,
	}
}

// fakeKube is a Kubernetes API protocol double that validates control-plane requests and state handling.
type fakeKube struct {
	mu           sync.Mutex
	server       *httptest.Server
	version      string
	readyZ       int
	authStatus   int
	allowed      map[string]bool
	nodes        []fakeKubeNode
	pods         []fakeKubePod
	pdbBlocked   map[string]bool
	failEviction bool
	calls        []string
	evictions    []string
	nodePatch    []string
	nodeDelete   []string
	// nodeDeleteStatus overrides the node deletion status (0 means success).
	nodeDeleteStatus int
	// Gateway objects: namespaces, TLS Secrets, Ingresses, and backend endpoints.
	namespaces map[string]bool
	secrets    map[string]map[string]string
	// secretWrites counts Secret updates so tests can prove a repeat release rewrote it in place.
	secretWrites      int
	onSecretGet       func(key string)
	onSecretPut       func(key string) int
	ingresses         map[string]*fakeKubeIngress
	services          map[string]int
	serviceLabels     map[string]map[string]string
	failIngressCreate bool
	// Deployment workloads, pod logs, and resource metrics.
	deployments     map[string]*fakeKubeDeployment
	statefulsets    map[string]*fakeKubeDeployment
	networkPolicies map[string]map[string]any
	pdbs            map[string]map[string]any
	hpas            map[string]map[string]any
	podLogs         map[string]string
	// podLogStatus overrides the pod log status (0 uses podLogs).
	podLogStatus int
	// podLogLineDelay and podLogIdleHold simulate slow output and idle log following.
	podLogLineDelay time.Duration
	podLogIdleHold  time.Duration
	metricsDisabled bool
	failDeployment  bool
	failRollout     bool
	// deploymentGate and deploymentStarted coordinate a deployment write interrupted by a client disconnect.
	deploymentStarted    chan struct{}
	deploymentGate       chan struct{}
	failDeploymentDelete bool
	deploymentWrites     int
	jobs                 map[string]bool
	jobSpecs             map[string]map[string]any
	failPreDeployJob     bool
}

type fakeKubeNode struct {
	Name           string
	Role           string
	Ready          bool
	Unschedulable  bool
	KubeletVersion string
	CPU            string
	Memory         string
}

type fakeKubePod struct {
	Namespace string
	Name      string
	NodeName  string
	DaemonSet bool
}

func newFakeKube(t *testing.T) *fakeKube {
	t.Helper()
	fake := &fakeKube{
		version:         "v1.29.3+k3s1",
		readyZ:          http.StatusOK,
		allowed:         map[string]bool{},
		pdbBlocked:      map[string]bool{},
		namespaces:      map[string]bool{},
		secrets:         map[string]map[string]string{},
		ingresses:       map[string]*fakeKubeIngress{},
		services:        map[string]int{},
		serviceLabels:   map[string]map[string]string{},
		deployments:     map[string]*fakeKubeDeployment{},
		statefulsets:    map[string]*fakeKubeDeployment{},
		networkPolicies: map[string]map[string]any{},
		pdbs:            map[string]map[string]any{},
		hpas:            map[string]map[string]any{},
		podLogs:         map[string]string{},
		nodes: []fakeKubeNode{{
			Name: "cp-1", Role: "control_plane", Ready: true, KubeletVersion: "v1.29.3+k3s1",
			CPU: "4", Memory: "8Gi",
		}, {
			Name: "worker-1", Role: "worker", Ready: true, KubeletVersion: "v1.29.3+k3s1",
			CPU: "2000m", Memory: "4Gi",
		}},
	}
	fake.server = httptest.NewServer(http.HandlerFunc(fake.handle))
	t.Cleanup(fake.server.Close)
	return fake
}

func (f *fakeKube) record(call string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, call)
}

func (f *fakeKube) callCount(call string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	count := 0
	for _, item := range f.calls {
		if item == call {
			count++
		}
	}
	return count
}

func (f *fakeKube) handle(w http.ResponseWriter, r *http.Request) {
	f.record(r.Method + " " + r.URL.Path)
	if f.handleWorkload(w, r) {
		return
	}
	if f.handleGateway(w, r) {
		return
	}
	switch {
	case r.URL.Path == "/version":
		if f.authStatus != 0 {
			w.WriteHeader(f.authStatus)
			return
		}
		writeTestJSON(w, map[string]any{"gitVersion": f.version})
	case r.URL.Path == "/readyz":
		w.WriteHeader(f.readyZ)
		_, _ = w.Write([]byte("ok"))
	case r.URL.Path == "/api/v1/namespaces/kube-system/serviceaccounts/podgents-shell/token" && r.Method == http.MethodPost:
		w.WriteHeader(http.StatusCreated)
		writeTestJSON(w, map[string]any{"status": map[string]any{"token": "shell-token"}})
	case r.URL.Path == "/apis/authorization.k8s.io/v1/selfsubjectaccessreviews":
		var body struct {
			Spec struct {
				ResourceAttributes struct {
					Group       string `json:"group"`
					Resource    string `json:"resource"`
					Subresource string `json:"subresource"`
					Verb        string `json:"verb"`
				} `json:"resourceAttributes"`
			} `json:"spec"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		attributes := body.Spec.ResourceAttributes
		// Match exactly by group|resource|subresource|verb.
		key := attributes.Group + "|" + attributes.Resource + "|" + attributes.Subresource + "|" + attributes.Verb
		writeTestJSON(w, map[string]any{"status": map[string]any{"allowed": f.allowed[key]}})
	case r.URL.Path == "/api/v1/nodes" && r.Method == http.MethodGet:
		items := make([]any, 0, len(f.nodes))
		for _, node := range f.nodes {
			labels := map[string]string{}
			if node.Role == "control_plane" {
				labels["node-role.kubernetes.io/control-plane"] = ""
			}
			items = append(items, map[string]any{
				"metadata": map[string]any{"name": node.Name, "labels": labels},
				"spec":     map[string]any{"unschedulable": node.Unschedulable},
				"status": map[string]any{
					"conditions": []any{map[string]any{"type": "Ready", "status": map[bool]string{true: "True", false: "False"}[node.Ready]}},
					"capacity":   map[string]string{"cpu": node.CPU, "memory": node.Memory},
					"nodeInfo":   map[string]any{"kubeletVersion": node.KubeletVersion},
				},
			})
		}
		writeTestJSON(w, map[string]any{"items": items})
	case r.URL.Path == "/api/v1/pods" && r.Method == http.MethodGet:
		selector := r.URL.Query().Get("fieldSelector")
		items := make([]any, 0)
		for _, pod := range f.pods {
			if !strings.Contains(selector, pod.NodeName) {
				continue
			}
			owners := []any{}
			if pod.DaemonSet {
				owners = append(owners, map[string]any{"kind": "DaemonSet"})
			}
			items = append(items, map[string]any{
				"metadata": map[string]any{
					"name": pod.Name, "namespace": pod.Namespace, "ownerReferences": owners,
				},
			})
		}
		writeTestJSON(w, map[string]any{"items": items})
	case strings.HasPrefix(r.URL.Path, "/api/v1/namespaces/") && strings.HasSuffix(r.URL.Path, "/eviction"):
		parts := strings.Split(r.URL.Path, "/")
		podName := parts[len(parts)-2]
		f.mu.Lock()
		f.evictions = append(f.evictions, podName)
		fail := f.failEviction
		blocked := f.pdbBlocked[podName]
		if !blocked && !fail {
			remaining := make([]fakeKubePod, 0, len(f.pods))
			for _, pod := range f.pods {
				if pod.Name != podName {
					remaining = append(remaining, pod)
				}
			}
			f.pods = remaining
		}
		f.mu.Unlock()
		if fail {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if blocked {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.WriteHeader(http.StatusCreated)
		writeTestJSON(w, map[string]any{"kind": "Status", "status": "Success"})
	case strings.HasPrefix(r.URL.Path, "/api/v1/nodes/") && r.Method == http.MethodPatch:
		name := strings.TrimPrefix(r.URL.Path, "/api/v1/nodes/")
		f.mu.Lock()
		f.nodePatch = append(f.nodePatch, name)
		for index := range f.nodes {
			if f.nodes[index].Name == name {
				f.nodes[index].Unschedulable = true
			}
		}
		f.mu.Unlock()
		writeTestJSON(w, map[string]any{"kind": "Node"})
	case strings.HasPrefix(r.URL.Path, "/api/v1/nodes/") && r.Method == http.MethodDelete:
		name := strings.TrimPrefix(r.URL.Path, "/api/v1/nodes/")
		f.mu.Lock()
		status := f.nodeDeleteStatus
		if status == 0 {
			f.nodeDelete = append(f.nodeDelete, name)
		}
		f.mu.Unlock()
		if status != 0 {
			w.WriteHeader(status)
			return
		}
		writeTestJSON(w, map[string]any{"kind": "Status", "status": "Success"})
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func writeTestJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(value)
}

func (f *fakeKube) allowAllRequired() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.allowed = map[string]bool{
		"|namespaces||create":                          true,
		"apps|deployments||create":                     true,
		"networking.k8s.io|ingresses||create":          true,
		"|nodes||patch":                                true,
		"|nodes||delete":                               true,
		"|pods|eviction|create":                        true,
		"|pods|log|get":                                true,
		"|pods|exec|create":                            true,
		"|services||delete":                            true,
		"|secrets||delete":                             true,
		"apps|deployments||delete":                     true,
		"apps|statefulsets||delete":                    true,
		"networking.k8s.io|networkpolicies||delete":    true,
		"policy|poddisruptionbudgets||delete":          true,
		"autoscaling|horizontalpodautoscalers||delete": true,
		"apps|statefulsets||create":                    true,
		"|persistentvolumeclaims||update":              true,
		"networking.k8s.io|networkpolicies||create":    true,
		"policy|poddisruptionbudgets||create":          true,
		"autoscaling|horizontalpodautoscalers||create": true,
		"metrics.k8s.io|pods||list":                    true,
	}
}

func (f *fakeKube) reset() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = nil
	f.evictions = nil
	f.nodePatch = nil
	f.nodeDelete = nil
}

// selfSignedCertificate generates a test certificate and private key.
func selfSignedCertificate(t *testing.T, domains []string, notBefore, notAfter time.Time) (string, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	serial, err := rand.Int(rand.Reader, big.NewInt(1<<62))
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: domains[0]},
		DNSNames:              domains,
		NotBefore:             notBefore,
		NotAfter:              notAfter,
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	return string(certPEM), string(keyPEM)
}

// bootstrapWorkspace registers an owner, creates a workspace, and returns its token and ID.
func (e *t11Env) bootstrapWorkspace(name string) (string, string) {
	e.t.Helper()
	registered := e.request(http.MethodPost, "/api/v1/auth/register", "", authBody("owner"+name+"@example.dev", "correct horse battery", "Owner"))
	expectStatus(e.t, registered, http.StatusCreated, "register owner")
	token := str(registered.body, "token")
	workspace := e.request(http.MethodPost, "/api/v1/workspaces", token, map[string]any{"name": name})
	expectStatus(e.t, workspace, http.StatusCreated, "create workspace")
	return token, str(workspace.body, "id")
}

// enrollMachine runs the real enrollment flow and returns the machine ID and credential.
func (e *t11Env) enrollMachine(workspaceID, userToken, name, osName, arch string) (string, string) {
	e.t.Helper()
	connect := e.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/machines/connect-tokens", userToken, nil)
	expectStatus(e.t, connect, http.StatusCreated, "create connect token")
	enrolled := e.request(http.MethodPost, "/api/v1/machines/enroll", "", map[string]any{
		"token": str(connect.body, "token"), "name": name, "os": osName, "arch": arch,
		"daemon_version": "0.1.0", "capacity": 1,
	})
	expectStatus(e.t, enrolled, http.StatusCreated, "enroll machine")
	heartbeat := e.request(http.MethodPost, "/api/v1/machines/heartbeat", str(enrolled.body, "machine_token"), map[string]any{
		"daemon_version": "0.1.0", "daemon_state": "online", "capacity": 1, "tools": []any{},
	})
	expectStatus(e.t, heartbeat, http.StatusOK, "machine heartbeat")
	return str(enrolled.body, "machine_id"), str(enrolled.body, "machine_token")
}

func (e *t11Env) adoptCluster(token, workspaceID, name string, fake *fakeKube) response {
	e.t.Helper()
	return e.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/clusters", token, map[string]any{
		"source": "adopted", "name": name, "api_server": fake.server.URL, "credential": "test-cluster-token",
	})
}

func (e *t11Env) createEnvironment(token, workspaceID, name string, clusterIDs ...string) response {
	e.t.Helper()
	clusters := make([]any, 0, len(clusterIDs))
	for _, clusterID := range clusterIDs {
		clusters = append(clusters, map[string]any{"cluster_id": clusterID})
	}
	return e.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/environments", token, map[string]any{
		"name": name, "description": "test environment", "clusters": clusters,
	})
}

func clusterIDOf(resp response) string {
	cluster, _ := resp.body["cluster"].(map[string]any)
	if cluster == nil {
		return str(resp.body, "id")
	}
	return str(cluster, "id")
}

var _ = fmt.Sprintf
var _ = v1.PermClusterAdopt
