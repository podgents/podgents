package httpapi_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// gatewayFixture prepares a managed cluster, environment, certificate, and backend ingress.
type gatewayFixture struct {
	token         string
	workspaceID   string
	clusterID     string
	environmentID string
	namespace     string
	ingressID     string
	fake          *fakeKube
}

func (f *gatewayFixture) url(path string) string {
	return "/api/v1/workspaces/" + f.workspaceID + path
}

// TestIngressApplyWritesGatewayConfig covers the apply flow:
// namespace and TLS Secret are created, Ingress targets the real backend, and the ingress becomes ready after synced is observed.
func TestIngressApplyWritesGatewayConfig(t *testing.T) {
	env := newT11Env(t)
	fixture := newGatewayFixtureWithEnv(t, env, "infra-gateway")
	fixture.fake.addService(fixture.namespace, "web", 2)

	applied := env.request(http.MethodPost, fixture.url("/ingresses/"+fixture.ingressID+"/apply"), fixture.token, nil)
	expectStatus(t, applied, http.StatusAccepted, "apply ingress")
	operation, _ := applied.body["operation"].(map[string]any)
	if str(operation, "kind") != "ingress.apply" || str(operation, "state") != "succeeded" {
		t.Fatalf("apply operation = %s", applied.raw)
	}
	steps, _ := operation["steps"].([]any)
	if len(steps) != 2 {
		t.Fatalf("apply must run apply_gateway + observe_gateway: %s", applied.raw)
	}

	// Writes to the cluster: one namespace, one TLS Secret, one Ingress.
	if fixture.fake.callCount("POST /api/v1/namespaces") != 1 {
		t.Fatalf("namespace must be created once: %v", fixture.fake.callsSnapshot())
	}
	secret := fixture.fake.secretData(fixture.namespace, "podgents-tls-"+shortID(fixture.ingressID))
	if secret["tls.crt"] == "" || secret["tls.key"] == "" {
		t.Fatalf("TLS secret must carry certificate and key: %v", secret)
	}
	if fixture.fake.ingressCount() != 1 {
		t.Fatalf("gateway must hold exactly one managed ingress: %d", fixture.fake.ingressCount())
	}

	ingress, _ := applied.body["ingress"].(map[string]any)
	status, _ := ingress["status"].(map[string]any)
	gateway, _ := status["gateway"].(map[string]any)
	if str(gateway, "state") != "synced" {
		t.Fatalf("gateway state after apply = %s", applied.raw)
	}
	dnsStatus, _ := status["dns"].(map[string]any)
	connStatus, _ := status["connectivity"].(map[string]any)
	if str(dnsStatus, "state") == "unknown" || str(connStatus, "state") == "unknown" {
		t.Fatalf("synced apply must auto-probe dns and connectivity: %s", applied.raw)
	}

	// Private key is write-only: the response only reports whether it is configured, never plaintext.
	if strings.Contains(string(applied.raw), "PRIVATE KEY") {
		t.Fatalf("apply response must not echo the private key")
	}

	// After the controller publishes an address, manual verification carries it into the gateway layer; the gateway layer comes from cluster state beyond DNS and connectivity.
	fixture.fake.setIngressAddresses(fixture.namespace, "podgents-ingress-"+shortID(fixture.ingressID), "203.0.113.10")
	env.resolver.set("ingress.test", []string{"203.0.113.10"})
	verified := env.request(http.MethodPost, fixture.url("/ingresses/"+fixture.ingressID+"/verify"), fixture.token, nil)
	expectStatus(t, verified, http.StatusOK, "verify ingress")
	verifyStatus, _ := verified.body["status"].(map[string]any)
	if str(verifyStatus, "state") != "ready" {
		t.Fatalf("ingress after gateway sync = %s", verified.raw)
	}
	verifiedGateway, _ := verifyStatus["gateway"].(map[string]any)
	if !strings.Contains(strings.Join(stringSlice(verifiedGateway["addresses"]), ","), "203.0.113.10") {
		t.Fatalf("gateway must report the controller address: %s", verified.raw)
	}

	// Deleting the ingress must remove the gateway object, not just the record.
	deleted := env.request(http.MethodDelete, fixture.url("/ingresses/"+fixture.ingressID), fixture.token, nil)
	expectStatus(t, deleted, http.StatusNoContent, "delete ingress")
	if fixture.fake.ingressCount() != 0 {
		t.Fatalf("deleting the route must remove the gateway object")
	}
}

// TestIngressApplyRequiresBackend rejects apply explicitly when no workload backend target exists, without faking success.
func TestIngressApplyRequiresBackend(t *testing.T) {
	env := newT11Env(t)
	token, workspaceID := env.bootstrapWorkspace("infra-gateway-nobackend")
	fake := newFakeKube(t)
	fake.allowAllRequired()
	clusterID := clusterIDOf(env.adoptCluster(token, workspaceID, "C1", fake))
	environment := env.createEnvironment(token, workspaceID, "prod", clusterID)
	expectStatus(t, environment, http.StatusCreated, "create environment")
	route := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/ingresses", token, map[string]any{
		"app_id": uuid.NewString(), "environment_id": str(environment.body, "id"),
		"host": "nobackend.test", "path": "/", "service_port": 8080,
	})
	expectStatus(t, route, http.StatusCreated, "create ingress without backend")

	applied := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/ingresses/"+str(route.body, "id")+"/apply", token, nil)
	expectStatus(t, applied, http.StatusPreconditionFailed, "apply without backend target")
	if !strings.Contains(string(applied.raw), "backend_target_missing") {
		t.Fatalf("apply without backend must explain the release dependency: %s", applied.raw)
	}
	if fake.ingressCount() != 0 {
		t.Fatalf("apply must not create gateway objects without a backend")
	}
}

// TestIngressApplyFailureAndRetry covers retaining failed steps and retrying.
func TestIngressApplyFailureAndRetry(t *testing.T) {
	env := newT11Env(t)
	fixture := newGatewayFixtureWithEnv(t, env, "infra-gateway-retry")
	fixture.fake.addService(fixture.namespace, "web", 1)
	fixture.fake.setIngressCreateFailure(true)

	failed := env.request(http.MethodPost, fixture.url("/ingresses/"+fixture.ingressID+"/apply"), fixture.token, nil)
	expectStatus(t, failed, http.StatusAccepted, "apply ingress with failing gateway")
	operation, _ := failed.body["operation"].(map[string]any)
	if str(operation, "state") != "failed" {
		t.Fatalf("failed apply operation = %s", failed.raw)
	}
	steps, _ := operation["steps"].([]any)
	if len(steps) < 1 {
		t.Fatalf("failed apply must keep its steps: %s", failed.raw)
	}
	first, _ := steps[0].(map[string]any)
	if str(first, "name") != "apply_gateway" || str(first, "state") != "failed" {
		t.Fatalf("first step must record the failure: %s", failed.raw)
	}
	if stepErr, _ := first["error"].(map[string]any); str(stepErr, "code") == "" {
		t.Fatalf("failed step must carry a stable code: %s", failed.raw)
	}
	ingress, _ := failed.body["ingress"].(map[string]any)
	status, _ := ingress["status"].(map[string]any)
	gateway, _ := status["gateway"].(map[string]any)
	if str(gateway, "state") != "failed" {
		t.Fatalf("gateway layer must show the failure: %s", failed.raw)
	}

	// Retry after fix: reruns only unsuccessful steps and eventually succeeds.
	fixture.fake.setIngressCreateFailure(false)
	operationID := str(operation, "id")
	retried := env.request(http.MethodPost, fixture.url("/infra-operations/"+operationID+"/retry"), fixture.token, nil)
	expectStatus(t, retried, http.StatusOK, "retry apply")
	if str(retried.body, "state") != "succeeded" {
		t.Fatalf("retried operation = %s", retried.raw)
	}
	if fixture.fake.ingressCount() != 1 {
		t.Fatalf("retry must create the gateway object")
	}
}

// TestIngressObservationDetectsBackendGap covers layered observation: the gateway accepts but the backend has no ready endpoints, so it is not synced.
func TestIngressObservationDetectsBackendGap(t *testing.T) {
	env := newT11Env(t)
	fixture := newGatewayFixtureWithEnv(t, env, "infra-gateway-backend")
	fixture.fake.addService(fixture.namespace, "web", 0)

	applied := env.request(http.MethodPost, fixture.url("/ingresses/"+fixture.ingressID+"/apply"), fixture.token, nil)
	expectStatus(t, applied, http.StatusAccepted, "apply ingress with empty backend")
	operation, _ := applied.body["operation"].(map[string]any)
	steps, _ := operation["steps"].([]any)
	observed := map[string]any{}
	for _, raw := range steps {
		step, _ := raw.(map[string]any)
		if str(step, "name") == "observe_gateway" {
			observed, _ = step["result"].(map[string]any)
		}
	}
	if str(observed, "state") != "pending" {
		t.Fatalf("backend without ready endpoints must not be synced: %s", applied.raw)
	}
	if !strings.Contains(str(observed, "detail"), "端点") {
		t.Fatalf("observation must explain the backend gap: %s", applied.raw)
	}

	// Verify again after the backend is ready: the gateway layer becomes synced.
	fixture.fake.addService(fixture.namespace, "web", 3)
	env.resolver.set("ingress.test", []string{"203.0.113.10"})
	verified := env.request(http.MethodPost, fixture.url("/ingresses/"+fixture.ingressID+"/verify"), fixture.token, nil)
	expectStatus(t, verified, http.StatusOK, "verify after backend ready")
	status, _ := verified.body["status"].(map[string]any)
	gateway, _ := status["gateway"].(map[string]any)
	if str(gateway, "state") != "synced" {
		t.Fatalf("gateway must follow the real cluster state: %s", verified.raw)
	}
}

// TestIngressObservationDetectsDrift covers drift: a removed gateway object must not remain synced.
func TestIngressObservationDetectsDrift(t *testing.T) {
	env := newT11Env(t)
	fixture := newGatewayFixtureWithEnv(t, env, "infra-gateway-drift")
	fixture.fake.addService(fixture.namespace, "web", 1)
	applied := env.request(http.MethodPost, fixture.url("/ingresses/"+fixture.ingressID+"/apply"), fixture.token, nil)
	expectStatus(t, applied, http.StatusAccepted, "apply ingress")

	fixture.fake.dropIngress(fixture.namespace, "podgents-ingress-"+shortID(fixture.ingressID))
	verified := env.request(http.MethodPost, fixture.url("/ingresses/"+fixture.ingressID+"/verify"), fixture.token, nil)
	expectStatus(t, verified, http.StatusOK, "verify after drift")
	status, _ := verified.body["status"].(map[string]any)
	gateway, _ := status["gateway"].(map[string]any)
	if str(gateway, "state") != "pending" {
		t.Fatalf("missing gateway object must not stay synced: %s", verified.raw)
	}
}

// newGatewayFixtureWithEnv prepares a gateway scenario reusing the same test environment (same database schema).
func newGatewayFixtureWithEnv(t *testing.T, env *t11Env, name string) *gatewayFixture {
	t.Helper()
	token, workspaceID := env.bootstrapWorkspace(name)
	fake := newFakeKube(t)
	fake.allowAllRequired()
	adopted := env.adoptCluster(token, workspaceID, "C1", fake)
	expectStatus(t, adopted, http.StatusCreated, "adopt cluster")
	clusterID := clusterIDOf(adopted)
	environment := env.createEnvironment(token, workspaceID, "prod", clusterID)
	expectStatus(t, environment, http.StatusCreated, "create environment")
	environmentID := str(environment.body, "id")
	namespace := ""
	clusters, _ := environment.body["clusters"].([]any)
	if len(clusters) > 0 {
		first, _ := clusters[0].(map[string]any)
		namespace = str(first, "namespace")
	}
	if namespace == "" {
		t.Fatalf("environment must carry a namespace: %s", environment.raw)
	}
	now := time.Now().UTC()
	certPEM, keyPEM := selfSignedCertificate(t, []string{"ingress.test"}, now.Add(-time.Hour), now.Add(30*24*time.Hour))
	certificate := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/certificates", token, map[string]any{
		"name": "app-cert", "certificate_pem": certPEM, "private_key_pem": keyPEM,
	})
	expectStatus(t, certificate, http.StatusCreated, "import certificate")
	route := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/ingresses", token, map[string]any{
		"app_id": uuid.NewString(), "environment_id": environmentID, "host": "ingress.test", "path": "/",
		"service_port": 8080, "tls": true, "certificate_id": str(certificate.body, "id"),
		"backend": map[string]any{"service_name": "web", "service_port": 8080},
	})
	expectStatus(t, route, http.StatusCreated, "create ingress")
	return &gatewayFixture{
		token: token, workspaceID: workspaceID, clusterID: clusterID,
		environmentID: environmentID, namespace: namespace, ingressID: str(route.body, "id"), fake: fake,
	}
}

func shortID(id string) string {
	trimmed := strings.ReplaceAll(id, "-", "")
	if len(trimmed) > 8 {
		return trimmed[:8]
	}
	return trimmed
}

func stringSlice(value any) []string {
	items, ok := value.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		if text, ok := item.(string); ok {
			out = append(out, text)
		}
	}
	return out
}

// TestCreatedClusterEndToEndGateway covers the full path from machine-side execution to ingress apply for a created cluster:
// precheck → install → init (produces API address and control-plane credentials) → join → ingress controller → verify → ingress apply.
//
// The executor is still a protocol stand-in (this machine has no real Linux or k3s); the test verifies how the control plane consumes execution results
// and whether ingress apply really uses credentials produced by the created cluster.
func TestCreatedClusterEndToEndGateway(t *testing.T) {
	env := newT11Env(t)
	token, workspaceID := env.bootstrapWorkspace("infra-created-gateway")
	fake := newFakeKube(t)
	fake.allowAllRequired()
	cpMachineID, cpToken := env.enrollMachine(workspaceID, token, "cp-1", "linux", "amd64")
	workerMachineID, workerToken := env.enrollMachine(workspaceID, token, "worker-1", "linux", "amd64")

	precheck := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/clusters/prechecks", token, map[string]any{
		"machines": []any{
			map[string]any{"machine_id": cpMachineID, "role": "control_plane"},
			map[string]any{"machine_id": workerMachineID, "role": "worker"},
		},
		"kubernetes_version": "1.30",
	})
	expectStatus(t, precheck, http.StatusAccepted, "create precheck")
	precheckID := str(precheck.body["operation"].(map[string]any), "id")
	for _, machineToken := range []string{cpToken, workerToken} {
		claim := env.request(http.MethodPost, "/api/v1/machines/infra-operations/claim", machineToken, nil)
		expectStatus(t, claim, http.StatusOK, "claim precheck")
		step, _ := claim.body["step"].(map[string]any)
		env.request(http.MethodPost, "/api/v1/machines/infra-operations/"+str(step, "step_id")+"/result", machineToken, map[string]any{
			"state": "succeeded", "detail": "预检通过",
			"result": map[string]any{"supported": true, "facts": map[string]any{"cpu_millicores": 4000}},
		})
	}

	created := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/clusters", token, map[string]any{
		"source": "created", "name": "C-created", "precheck_id": precheckID,
	})
	expectStatus(t, created, http.StatusCreated, "create cluster")
	clusterID := clusterIDOf(created)

	// Control plane: install → init (backfills API address, CA, and control-plane credentials).
	now := time.Now().UTC()
	caPEM, _ := selfSignedCertificate(t, []string{"cp-1"}, now.Add(-time.Hour), now.Add(24*time.Hour))
	for _, stage := range []string{"install_control_plane", "init_cluster"} {
		claim := env.request(http.MethodPost, "/api/v1/machines/infra-operations/claim", cpToken, nil)
		expectStatus(t, claim, http.StatusOK, "claim "+stage)
		step, _ := claim.body["step"].(map[string]any)
		if str(step, "name") != stage {
			t.Fatalf("expected %s, got %s", stage, claim.raw)
		}
		body := map[string]any{"state": "succeeded", "detail": stage + " 完成"}
		if stage == "init_cluster" {
			body["result"] = map[string]any{"api_server": fake.server.URL, "node_name": "cp-1", "ca_cert_pem": caPEM}
			body["secrets"] = map[string]any{"join_token": "join-token-value", "kube_token": "kube-token-value"}
		}
		expectStatus(t, env.request(http.MethodPost, "/api/v1/machines/infra-operations/"+str(step, "step_id")+"/result", cpToken, body),
			http.StatusOK, "report "+stage)
	}

	// Worker: joins, then the control plane verifies readiness.
	workerClaim := env.request(http.MethodPost, "/api/v1/machines/infra-operations/claim", workerToken, nil)
	expectStatus(t, workerClaim, http.StatusOK, "claim join_node")
	workerStep, _ := workerClaim.body["step"].(map[string]any)
	if str(workerStep, "name") != "join_node" {
		t.Fatalf("expected join_node, got %s", workerClaim.raw)
	}
	workerParams, _ := workerStep["params"].(map[string]any)
	if str(workerParams, "api_server") != fake.server.URL || str(workerParams, "join_token") != "join-token-value" {
		t.Fatalf("join step must carry the API server and the injected token: %s", workerClaim.raw)
	}
	expectStatus(t, env.request(http.MethodPost, "/api/v1/machines/infra-operations/"+str(workerStep, "step_id")+"/result", workerToken, map[string]any{
		"state": "succeeded", "detail": "已加入", "result": map[string]any{"node_name": "worker-1", "ready": false},
	}), http.StatusOK, "report join_node")

	for _, stage := range []string{"install_ingress", "verify_cluster"} {
		claim := env.request(http.MethodPost, "/api/v1/machines/infra-operations/claim", cpToken, nil)
		expectStatus(t, claim, http.StatusOK, "claim "+stage)
		step, _ := claim.body["step"].(map[string]any)
		if str(step, "name") != stage {
			t.Fatalf("expected %s, got %s", stage, claim.raw)
		}
		body := map[string]any{"state": "succeeded", "detail": stage + " 完成"}
		if stage == "install_ingress" {
			body["result"] = map[string]any{"ingress_class": "traefik", "ready": true}
		} else {
			body["result"] = map[string]any{"nodes": []any{
				map[string]any{"name": "cp-1", "ready": true},
				map[string]any{"name": "worker-1", "ready": true},
			}}
		}
		expectStatus(t, env.request(http.MethodPost, "/api/v1/machines/infra-operations/"+str(step, "step_id")+"/result", cpToken, body),
			http.StatusOK, "report "+stage)
	}

	detail := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/clusters/"+clusterID, token, nil)
	expectStatus(t, detail, http.StatusOK, "cluster detail")
	cluster, _ := detail.body["cluster"].(map[string]any)
	if cluster == nil {
		cluster = detail.body
	}
	if str(cluster, "state") != "ready" {
		t.Fatalf("created cluster state = %s", detail.raw)
	}
	if str(cluster, "api_server") != fake.server.URL || cluster["credential_configured"] != true {
		t.Fatalf("executor results must backfill API server and credential: %s", detail.raw)
	}
	if str(cluster, "ingress_class") != "traefik" {
		t.Fatalf("ingress class from install_ingress = %s", detail.raw)
	}

	// Created clusters can also serve ingress apply: uses credentials produced by init_cluster.
	environment := env.createEnvironment(token, workspaceID, "prod", clusterID)
	expectStatus(t, environment, http.StatusCreated, "create environment")
	environmentID := str(environment.body, "id")
	namespace := ""
	if clusters, _ := environment.body["clusters"].([]any); len(clusters) > 0 {
		first, _ := clusters[0].(map[string]any)
		namespace = str(first, "namespace")
	}
	fake.addService(namespace, "web", 2)
	certPEM, keyPEM := selfSignedCertificate(t, []string{"ingress.test"}, now.Add(-time.Hour), now.Add(30*24*time.Hour))
	certificate := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/certificates", token, map[string]any{
		"name": "app-cert", "certificate_pem": certPEM, "private_key_pem": keyPEM,
	})
	expectStatus(t, certificate, http.StatusCreated, "import certificate")
	route := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/ingresses", token, map[string]any{
		"app_id": uuid.NewString(), "environment_id": environmentID, "host": "ingress.test", "path": "/",
		"service_port": 8080, "tls": true, "certificate_id": str(certificate.body, "id"),
		"backend": map[string]any{"service_name": "web"},
	})
	expectStatus(t, route, http.StatusCreated, "create ingress on created cluster")
	applied := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/ingresses/"+str(route.body, "id")+"/apply", token, nil)
	expectStatus(t, applied, http.StatusAccepted, "apply ingress on created cluster")
	operation, _ := applied.body["operation"].(map[string]any)
	if str(operation, "state") != "succeeded" {
		t.Fatalf("apply on created cluster = %s", applied.raw)
	}
	if fake.ingressCount() != 1 {
		t.Fatalf("created cluster must receive the gateway object")
	}
	ingress, _ := applied.body["ingress"].(map[string]any)
	status, _ := ingress["status"].(map[string]any)
	gateway, _ := status["gateway"].(map[string]any)
	if str(gateway, "state") != "synced" {
		t.Fatalf("gateway state on created cluster = %s", applied.raw)
	}
}
