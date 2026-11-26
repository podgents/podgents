package httpapi_test

import (
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"testing"
)

// t24Precheck runs the product precheck flow, reports support from the machine, and returns the precheck operation ID.
func t24Precheck(t *testing.T, env *t11Env, token, workspaceID, machineID, machineToken string) string {
	t.Helper()
	precheck := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/clusters/prechecks", token, map[string]any{
		"machines":           []any{map[string]any{"machine_id": machineID, "role": "control_plane"}},
		"kubernetes_version": "1.30",
	})
	expectStatus(t, precheck, http.StatusAccepted, "create precheck")
	claim := env.request(http.MethodPost, "/api/v1/machines/infra-operations/claim", machineToken, nil)
	expectStatus(t, claim, http.StatusOK, "claim precheck")
	step, _ := claim.body["step"].(map[string]any)
	expectStatus(t, env.request(http.MethodPost, "/api/v1/machines/infra-operations/"+str(step, "step_id")+"/result",
		machineToken, map[string]any{
			"state": "succeeded", "detail": "预检通过",
			"result": map[string]any{"supported": true, "facts": map[string]any{"cpu_millicores": 4000}},
		}), http.StatusOK, "report precheck")
	return str(precheck.body["operation"].(map[string]any), "id")
}

// t24RunControlPlaneSteps simulates the machine executing install steps and reports the API address and CA.
func t24RunControlPlaneSteps(t *testing.T, env *t11Env, machineToken, apiServer, caPEM string, candidates []string) {
	t.Helper()
	for _, stage := range []string{"install_control_plane", "init_cluster", "install_ingress", "verify_cluster"} {
		claim := env.request(http.MethodPost, "/api/v1/machines/infra-operations/claim", machineToken, nil)
		expectStatus(t, claim, http.StatusOK, "claim "+stage)
		step, _ := claim.body["step"].(map[string]any)
		if str(step, "name") != stage {
			t.Fatalf("expected %s, got %s", stage, claim.raw)
		}
		body := map[string]any{"state": "succeeded", "detail": stage + " 完成"}
		switch stage {
		case "init_cluster":
			result := map[string]any{"api_server": apiServer, "node_name": "cp-1", "ca_cert_pem": caPEM,
				"api_server_source": "auto"}
			if len(candidates) > 0 {
				result["api_server_candidates"] = candidates
			}
			body["result"] = result
			body["secrets"] = map[string]any{"join_token": "join-token-value", "kube_token": "kube-token-value"}
		case "install_ingress":
			body["result"] = map[string]any{"ingress_class": "traefik", "ready": true, "attempts": 3, "waited_seconds": 150}
		case "verify_cluster":
			body["result"] = map[string]any{"nodes": []any{map[string]any{"name": "cp-1", "ready": true}}}
		}
		expectStatus(t, env.request(http.MethodPost, "/api/v1/machines/infra-operations/"+str(step, "step_id")+"/result",
			machineToken, body), http.StatusOK, "report "+stage)
	}
}

// TestCreatedClusterReachabilityFailureAndRetry verifies that a control-plane connectivity failure
// fails the operation and leaves a recoverable cluster reason; retry succeeds after recovery.
func TestCreatedClusterReachabilityFailureAndRetry(t *testing.T) {
	env := newT11Env(t)
	token, workspaceID := env.bootstrapWorkspace("infra-reachability")
	fake := newFakeKube(t)
	fake.allowAllRequired()
	tlsServer := httptest.NewTLSServer(http.HandlerFunc(fake.handle))
	t.Cleanup(tlsServer.Close)
	caPEM := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: tlsServer.Certificate().Raw}))
	apiServer := tlsServer.URL

	cpMachineID, cpToken := env.enrollMachine(workspaceID, token, "cp-1", "linux", "amd64")
	precheckID := t24Precheck(t, env, token, workspaceID, cpMachineID, cpToken)

	created := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/clusters", token, map[string]any{
		"source": "created", "name": "C-reach", "precheck_id": precheckID, "api_server": apiServer,
	})
	expectStatus(t, created, http.StatusCreated, "create cluster with explicit endpoint")
	clusterID := clusterIDOf(created)
	createdOperation, _ := created.body["operation"].(map[string]any)
	operationID := str(createdOperation, "id")

	// Cluster API temporarily returns an error: machine install succeeds, but control-plane connectivity check must fail.
	fake.authStatus = http.StatusServiceUnavailable
	t24RunControlPlaneSteps(t, env, cpToken, apiServer, caPEM, nil)

	operation := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/infra-operations/"+operationID, token, nil)
	expectStatus(t, operation, http.StatusOK, "operation detail")
	if str(operation.body, "state") != "failed" {
		t.Fatalf("reachability failure must fail the operation: %s", operation.raw)
	}
	var reachability map[string]any
	for _, raw := range operation.body["steps"].([]any) {
		entry, _ := raw.(map[string]any)
		if str(entry, "name") == "verify_reachability" {
			reachability = entry
		}
	}
	if reachability == nil || str(reachability, "state") != "failed" {
		t.Fatalf("verify_reachability step must record the failure: %s", operation.raw)
	}
	failure, _ := reachability["error"].(map[string]any)
	if str(failure, "code") != "api_server_not_ready" {
		t.Fatalf("verify_reachability failure = %s", operation.raw)
	}
	cluster := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/clusters/"+clusterID, token, nil)
	expectStatus(t, cluster, http.StatusOK, "cluster after failure")
	if str(cluster.body, "state") != "failed" {
		t.Fatalf("cluster state after not-ready endpoint = %s", cluster.raw)
	}
	if cluster.body["last_error"] == nil {
		t.Fatalf("failed verification must keep a recoverable reason: %s", cluster.raw)
	}

	// After recovery, retry re-runs only the control-plane verification step and marks the cluster ready.
	fake.authStatus = 0
	retried := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/infra-operations/"+operationID+"/retry", token, nil)
	expectStatus(t, retried, http.StatusOK, "retry operation")
	retriedOperation, _ := retried.body["operation"].(map[string]any)
	if retriedOperation == nil {
		retriedOperation = retried.body
	}
	if str(retriedOperation, "state") != "succeeded" {
		t.Fatalf("retry must re-run the reachability check: %s", retried.raw)
	}
	cluster = env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/clusters/"+clusterID, token, nil)
	expectStatus(t, cluster, http.StatusOK, "cluster after retry")
	if str(cluster.body, "state") != "ready" {
		t.Fatalf("cluster state after retry = %s", cluster.raw)
	}
	connectivity, _ := cluster.body["connectivity"].(map[string]any)
	if str(connectivity, "state") != "reachable" {
		t.Fatalf("cluster connectivity evidence = %s", cluster.raw)
	}
}

// TestCreatedClusterSelectsReachableCandidate verifies multi-NIC behavior:
// only the candidate address reachable from the control plane is selected and stored on the cluster.
func TestCreatedClusterSelectsReachableCandidate(t *testing.T) {
	env := newT11Env(t)
	token, workspaceID := env.bootstrapWorkspace("infra-multinic")
	fake := newFakeKube(t)
	fake.allowAllRequired()
	tlsServer := httptest.NewTLSServer(http.HandlerFunc(fake.handle))
	t.Cleanup(tlsServer.Close)
	caPEM := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: tlsServer.Certificate().Raw}))
	reachable := tlsServer.URL
	unreachable := "https://127.0.0.1:1"

	cpMachineID, cpToken := env.enrollMachine(workspaceID, token, "cp-1", "linux", "arm64")
	precheckID := t24Precheck(t, env, token, workspaceID, cpMachineID, cpToken)
	created := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/clusters", token, map[string]any{
		"source": "created", "name": "C-multinic", "precheck_id": precheckID,
	})
	expectStatus(t, created, http.StatusCreated, "create cluster")
	clusterID := clusterIDOf(created)

	t24RunControlPlaneSteps(t, env, cpToken, unreachable, caPEM, []string{unreachable, reachable})

	cluster := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/clusters/"+clusterID, token, nil)
	expectStatus(t, cluster, http.StatusOK, "cluster detail")
	if str(cluster.body, "state") != "ready" {
		t.Fatalf("cluster must use the reachable candidate: %s", cluster.raw)
	}
	if str(cluster.body, "api_server") != reachable {
		t.Fatalf("cluster api_server = %s, want %s", str(cluster.body, "api_server"), reachable)
	}

	// Step results keep the actual reason for each candidate address for diagnosis.
	operationID := str(created.body["operation"].(map[string]any), "id")
	operation := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/infra-operations/"+operationID, token, nil)
	expectStatus(t, operation, http.StatusOK, "operation detail")
	for _, raw := range operation.body["steps"].([]any) {
		entry, _ := raw.(map[string]any)
		if str(entry, "name") != "verify_reachability" {
			continue
		}
		result, _ := entry["result"].(map[string]any)
		rejected, _ := result["rejected_candidates"].([]any)
		if len(rejected) != 1 || str(rejected[0].(map[string]any), "api_server") != unreachable {
			t.Fatalf("unreachable candidate must be recorded with its reason: %s", operation.raw)
		}
	}
}

// TestCreateClusterRejectsInvalidEndpoint verifies the explicit endpoint contract: plaintext, credentials, and paths are rejected.
func TestCreateClusterRejectsInvalidEndpoint(t *testing.T) {
	env := newT11Env(t)
	token, workspaceID := env.bootstrapWorkspace("infra-endpoint")
	cpMachineID, cpToken := env.enrollMachine(workspaceID, token, "cp-1", "linux", "amd64")
	precheckID := t24Precheck(t, env, token, workspaceID, cpMachineID, cpToken)

	for _, endpoint := range []string{"http://kube.example.test", "https://user:pass@kube.example.test", "https://kube.example.test/api"} {
		created := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/clusters", token, map[string]any{
			"source": "created", "name": "C-bad", "precheck_id": precheckID, "api_server": endpoint,
		})
		expectStatus(t, created, http.StatusBadRequest, "reject invalid endpoint "+endpoint)
	}
}
