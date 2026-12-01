package httpapi_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// t24R2Fixture builds a ready self-managed cluster through the product precheck/create flow;
// tweak adjusts the fake cluster's capabilities before install to construct missing-permission cases.
func t24R2Fixture(t *testing.T, name string, tweak func(*fakeKube)) (*t11Env, string, string, string, *fakeKube, string, string) {
	t.Helper()
	env := newT11Env(t)
	token, workspaceID := env.bootstrapWorkspace(name)
	fake := newFakeKube(t)
	fake.allowAllRequired()
	if tweak != nil {
		tweak(fake)
	}
	tlsServer := httptest.NewTLSServer(http.HandlerFunc(fake.handle))
	t.Cleanup(tlsServer.Close)
	caPEM := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: tlsServer.Certificate().Raw}))

	machineID, machineToken := env.enrollMachine(workspaceID, token, "cp-machine", "linux", "amd64")
	precheckID := t24Precheck(t, env, token, workspaceID, machineID, machineToken)
	created := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/clusters", token, map[string]any{
		"source": "created", "name": "C-" + name, "precheck_id": precheckID, "api_server": tlsServer.URL,
	})
	expectStatus(t, created, http.StatusCreated, "create cluster")
	clusterID := clusterIDOf(created)
	t24RunControlPlaneSteps(t, env, machineToken, tlsServer.URL, caPEM, nil)
	return env, token, workspaceID, clusterID, fake, machineToken, caPEM
}

func t24R2Operation(t *testing.T, env *t11Env, token, workspaceID, operationID string) map[string]any {
	t.Helper()
	operation := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/infra-operations/"+operationID, token, nil)
	expectStatus(t, operation, http.StatusOK, "operation detail")
	return operation.body
}

func t24R2Cluster(t *testing.T, env *t11Env, token, workspaceID, clusterID string) map[string]any {
	t.Helper()
	cluster := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/clusters/"+clusterID, token, nil)
	expectStatus(t, cluster, http.StatusOK, "cluster detail")
	return cluster.body
}

// t24R2Nodes returns the raw node list JSON for asserting names, states and machine links.
func t24R2Nodes(t *testing.T, env *t11Env, token, workspaceID, clusterID string) []any {
	t.Helper()
	nodes := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/clusters/"+clusterID+"/nodes", token, nil)
	expectStatus(t, nodes, http.StatusOK, "node list")
	var items []map[string]any
	if err := json.Unmarshal(nodes.raw, &items); err != nil {
		t.Fatalf("decode node list: %v (%s)", err, nodes.raw)
	}
	out := make([]any, 0, len(items))
	for _, item := range items {
		out = append(out, item)
	}
	return out
}

// TestCapabilityProbeMatchesRealOperations covers capability checks N1/N2/N3:
// missing pods/log, metrics.k8s.io or nodes delete fails created cluster creation and names the gaps;
// after restoring permissions the retry succeeds and capabilities are reported as granted.
func TestCapabilityProbeMatchesRealOperations(t *testing.T) {
	denied := []string{"|pods|log|get", "|pods|exec|create", "metrics.k8s.io|pods||list", "|nodes||delete", "apps|deployments||delete"}
	env, token, workspaceID, clusterID, fake, _, _ := t24R2Fixture(t, "capability", func(fake *fakeKube) {
		for _, key := range denied {
			fake.allowed[key] = false
		}
	})

	cluster := t24R2Cluster(t, env, token, workspaceID, clusterID)
	if str(cluster, "state") != "failed" {
		t.Fatalf("missing control-plane capabilities must fail the created cluster: %v", cluster)
	}
	lastError, _ := cluster["last_error"].(map[string]any)
	message := str(lastError, "message")
	for _, name := range []string{"pod_logs", "pod_exec", "pod_metrics", "node_removal", "workload_cleanup"} {
		if !strings.Contains(message, name) {
			t.Fatalf("capability failure must name %s, got %q", name, message)
		}
	}

	// Restore permissions and retry the same creation: only control-plane checks rerun and the cluster becomes ready.
	for _, key := range denied {
		fake.allowed[key] = true
	}
	createdOperationID := ""
	for _, raw := range t24R2Operations(t, env, token, workspaceID) {
		entry, _ := raw.(map[string]any)
		if str(entry, "cluster_id") == clusterID && str(entry, "kind") == "cluster.create" {
			createdOperationID = str(entry, "id")
		}
	}
	if createdOperationID == "" {
		t.Fatalf("cluster.create operation not found")
	}
	retried := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/infra-operations/"+createdOperationID+"/retry", token, nil)
	expectStatus(t, retried, http.StatusOK, "retry create")
	operation := t24R2Operation(t, env, token, workspaceID, createdOperationID)
	if str(operation, "state") != "succeeded" {
		t.Fatalf("retry must succeed after capabilities are granted: %v", operation)
	}
	cluster = t24R2Cluster(t, env, token, workspaceID, clusterID)
	if str(cluster, "state") != "ready" {
		t.Fatalf("cluster state after retry = %v", cluster)
	}
	capabilities, _ := cluster["capabilities"].(map[string]any)
	for _, name := range []string{"pod_logs", "pod_exec", "pod_metrics", "node_removal", "workload_cleanup"} {
		check, _ := capabilities[name].(map[string]any)
		if check == nil || str(check, "state") != "granted" || check["required"] != true {
			t.Fatalf("capability %s = %v, want granted/required", name, check)
		}
	}
}

// TestAdoptedClusterReportsOptionalCapabilityWithoutBlocking covers adopted clusters:
// missing log/exec/metrics/node-delete permissions are reported as denied (required=false) and still allow adoption;
// missing required platform permissions (e.g. nodes patch) still fail.
func TestAdoptedClusterReportsOptionalCapabilityWithoutBlocking(t *testing.T) {
	env := newT11Env(t)
	token, workspaceID := env.bootstrapWorkspace("adopted-capability")
	fake := newFakeKube(t)
	fake.allowAllRequired()
	fake.allowed["|pods|log|get"] = false
	fake.allowed["|pods|exec|create"] = false
	fake.allowed["metrics.k8s.io|pods||list"] = false
	fake.allowed["|nodes||delete"] = false
	fake.allowed["apps|deployments||delete"] = false
	fake.allowed["|services||delete"] = false
	fake.allowed["|secrets||delete"] = false
	tlsServer := httptest.NewTLSServer(http.HandlerFunc(fake.handle))
	t.Cleanup(tlsServer.Close)
	caPEM := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: tlsServer.Certificate().Raw}))

	adopted := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/clusters", token, map[string]any{
		"source": "adopted", "name": "C-adopted", "api_server": tlsServer.URL,
		"ca_cert_pem": caPEM, "credential": "adopted-token",
	})
	expectStatus(t, adopted, http.StatusCreated, "adopt cluster")
	clusterID := clusterIDOf(adopted)
	cluster := t24R2Cluster(t, env, token, workspaceID, clusterID)
	if str(cluster, "state") != "ready" {
		t.Fatalf("adopted cluster with optional capabilities missing must stay usable: %v", cluster)
	}
	capabilities, _ := cluster["capabilities"].(map[string]any)
	for _, name := range []string{"pod_logs", "pod_exec", "pod_metrics", "node_removal", "workload_cleanup"} {
		check, _ := capabilities[name].(map[string]any)
		if check == nil || str(check, "state") != "denied" || check["required"] != false {
			t.Fatalf("adopted capability %s = %v, want denied/optional", name, check)
		}
	}
}

// TestReconcileRepairsAssociationAndCapabilities covers the existing-cluster loop for N1/N2/N3:
// reapply control-plane permissions, repair legacy placeholder rows using machine-reported node names, and write back capabilities.
func TestReconcileRepairsAssociationAndCapabilities(t *testing.T) {
	env, token, workspaceID, clusterID, _, machineToken, caPEM := t24R2Fixture(t, "reconcile", nil)

	nodes := t24R2Nodes(t, env, token, workspaceID, clusterID)
	if len(nodes) != 1 {
		t.Fatalf("created cluster must keep exactly one node row: %v", nodes)
	}
	createdNode, _ := nodes[0].(map[string]any)
	if str(createdNode, "name") != "cp-1" {
		t.Fatalf("placeholder must use the machine-reported node name: %v", createdNode)
	}
	machineID := str(createdNode, "machine_id")
	if machineID == "" {
		t.Fatalf("node row must carry the machine identity: %v", createdNode)
	}

	// Recreate the pre-repair shape: the real node row has no machine link, plus a same-named placeholder machine row.
	ctx := context.Background()
	if _, err := env.pool.Exec(ctx, `UPDATE cluster_nodes SET machine_id = NULL, ready = false, state = 'not_ready'
		WHERE workspace_id = $1 AND cluster_id = $2 AND name = 'cp-1'`, workspaceID, clusterID); err != nil {
		t.Fatalf("seed legacy observed row: %v", err)
	}
	if _, err := env.pool.Exec(ctx, `INSERT INTO cluster_nodes (workspace_id, cluster_id, machine_id, name, role, state, updated_at)
		VALUES ($1,$2,$3,'legacy-machine-name','control_plane','not_ready', now())`, workspaceID, clusterID, machineID); err != nil {
		t.Fatalf("seed legacy placeholder: %v", err)
	}

	reconciled := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/clusters/"+clusterID+"/reconcile", token, nil)
	expectStatus(t, reconciled, http.StatusAccepted, "reconcile cluster")
	operationID := str(reconciled.body, "id")
	if operationID == "" {
		operation, _ := reconciled.body["operation"].(map[string]any)
		operationID = str(operation, "id")
	}

	for _, stage := range []string{"apply_control_plane_rbac", "verify_cluster"} {
		claim := env.request(http.MethodPost, "/api/v1/machines/infra-operations/claim", machineToken, nil)
		expectStatus(t, claim, http.StatusOK, "claim "+stage)
		step, _ := claim.body["step"].(map[string]any)
		if str(step, "name") != stage {
			t.Fatalf("expected step %s, got %v", stage, claim.body)
		}
		body := map[string]any{"state": "succeeded", "detail": stage + " 完成"}
		switch stage {
		case "apply_control_plane_rbac":
			body["result"] = map[string]any{"applied": true, "rbac_version": "2026-11-05.1"}
		case "verify_cluster":
			body["result"] = map[string]any{"nodes": []any{map[string]any{"name": "cp-1", "ready": true}}}
		}
		report := env.request(http.MethodPost, "/api/v1/machines/infra-operations/"+
			str(step, "step_id")+"/result", machineToken, body)
		expectStatus(t, report, http.StatusOK, "report "+stage)
	}

	operation := t24R2Operation(t, env, token, workspaceID, operationID)
	if str(operation, "state") != "succeeded" {
		t.Fatalf("reconcile operation must succeed: %v", operation)
	}
	cluster := t24R2Cluster(t, env, token, workspaceID, clusterID)
	if str(cluster, "state") != "ready" {
		t.Fatalf("cluster after reconcile = %v", cluster)
	}
	nodes = t24R2Nodes(t, env, token, workspaceID, clusterID)
	states := map[string]map[string]any{}
	for _, raw := range nodes {
		entry, _ := raw.(map[string]any)
		states[str(entry, "name")] = entry
	}
	observed, _ := states["cp-1"]
	if observed == nil || str(observed, "machine_id") != machineID || str(observed, "state") != "ready" {
		t.Fatalf("real node must be linked to the machine and ready: %v", nodes)
	}
	placeholder, _ := states["legacy-machine-name"]
	if placeholder == nil || str(placeholder, "state") != "removed" {
		t.Fatalf("legacy placeholder must be closed by the product path: %v", nodes)
	}
	capabilities, _ := cluster["capabilities"].(map[string]any)
	for _, name := range []string{"pod_logs", "pod_exec", "pod_metrics", "node_removal", "workload_cleanup"} {
		check, _ := capabilities[name].(map[string]any)
		if check == nil || str(check, "state") != "granted" {
			t.Fatalf("capability %s after reconcile = %v", name, check)
		}
	}

	// Adopted clusters reject reconcile: the platform does not write identities into user-owned clusters.
	adopted := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/clusters", token, map[string]any{
		"source": "adopted", "name": "C-adopted-reconcile", "api_server": lastAPIServer(t, env, token, workspaceID, clusterID),
		"ca_cert_pem": caPEM, "credential": "adopted-token",
	})
	expectStatus(t, adopted, http.StatusCreated, "adopt for reconcile negative")
	adoptedID := clusterIDOf(adopted)
	rejected := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/clusters/"+adoptedID+"/reconcile", token, nil)
	expectStatus(t, rejected, http.StatusConflict, "reconcile adopted cluster")
	details, _ := rejected.body["error"].(map[string]any)["details"].(map[string]any)
	if str(details, "reason") != "cluster_origin_not_reconcilable" {
		t.Fatalf("reconcile adopted reason = %v", rejected.body)
	}
}

// TestNodeRemovalSeparatesForbiddenAndAbsent covers N3 error semantics:
// 403 is a permission problem (not retryable), while a missing node object (404) is treated as already closed.
func TestNodeRemovalSeparatesForbiddenAndAbsent(t *testing.T) {
	env, token, workspaceID, clusterID, fake, _, _ := t24R2Fixture(t, "node-remove", nil)
	nodes := t24R2Nodes(t, env, token, workspaceID, clusterID)
	if len(nodes) != 1 {
		t.Fatalf("fixture must have one node row: %v", nodes)
	}
	nodeID := str(nodes[0].(map[string]any), "id")

	fake.nodeDeleteStatus = http.StatusForbidden
	forbidden := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/clusters/"+clusterID+
		"/nodes/"+nodeID+"/remove", token, nil)
	expectStatus(t, forbidden, http.StatusForbidden, "remove node without nodes delete")
	details, _ := forbidden.body["error"].(map[string]any)["details"].(map[string]any)
	if str(details, "reason") != "node_delete_forbidden" {
		t.Fatalf("403 reason = %v", forbidden.body)
	}
	if envelope, _ := forbidden.body["error"].(map[string]any); envelope["retryable"] == true {
		t.Fatalf("403 must not be advertised as retryable: %v", forbidden.body)
	}
	nodes = t24R2Nodes(t, env, token, workspaceID, clusterID)
	if len(nodes) != 1 || str(nodes[0].(map[string]any), "state") == "removed" {
		t.Fatalf("failed removal must leave the node row untouched: %v", nodes)
	}

	// The node object is already gone (legacy placeholder): treat as closed without touching the real machine or workloads.
	fake.nodeDeleteStatus = http.StatusNotFound
	removed := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/clusters/"+clusterID+
		"/nodes/"+nodeID+"/remove", token, nil)
	expectStatus(t, removed, http.StatusOK, "remove absent node object")
	nodes = t24R2Nodes(t, env, token, workspaceID, clusterID)
	if len(nodes) != 1 || str(nodes[0].(map[string]any), "state") != "removed" {
		t.Fatalf("absent node object must be closed as removed: %v", nodes)
	}
	cluster := t24R2Cluster(t, env, token, workspaceID, clusterID)
	if cluster["node_count"] != float64(0) {
		t.Fatalf("removed rows must not count as nodes: %v", cluster["node_count"])
	}
}

// t24R2SwapServer is a TLS API stand-in whose certificate can change at runtime, simulating a CA change after reinstall.
type t24R2SwapServer struct {
	certA, certB *tls.Certificate
	current      atomic.Pointer[tls.Certificate]
}

func newT24R2SelfSigned(t *testing.T, serial int64) (*tls.Certificate, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(serial),
		Subject:               pkix.Name{CommonName: "cluster-ca"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	return &tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, string(certPEM)
}

// TestCredentialRotationWithCAIsAtomic covers N4:
// a CA change after reinstall is not trusted automatically; a new CA takes effect atomically only after explicit submission and successful authentication,
// and failed submissions keep the old credential and CA.
func TestCredentialRotationWithCAIsAtomic(t *testing.T) {
	env := newT11Env(t)
	token, workspaceID := env.bootstrapWorkspace("ca-recovery")
	fake := newFakeKube(t)
	fake.allowAllRequired()

	certA, caA := newT24R2SelfSigned(t, 1)
	certB, caB := newT24R2SelfSigned(t, 2)
	swap := &t24R2SwapServer{certA: certA, certB: certB}
	swap.current.Store(certA)
	server := httptest.NewUnstartedServer(http.HandlerFunc(fake.handle))
	server.TLS = &tls.Config{GetConfigForClient: func(*tls.ClientHelloInfo) (*tls.Config, error) {
		return &tls.Config{Certificates: []tls.Certificate{*swap.current.Load()}}, nil
	}}
	server.StartTLS()
	t.Cleanup(server.Close)

	adopted := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/clusters", token, map[string]any{
		"source": "adopted", "name": "C-ca", "api_server": server.URL,
		"ca_cert_pem": caA, "credential": "token-a",
	})
	expectStatus(t, adopted, http.StatusCreated, "adopt cluster")
	clusterID := clusterIDOf(adopted)
	if cluster := t24R2Cluster(t, env, token, workspaceID, clusterID); str(cluster, "state") != "ready" {
		t.Fatalf("cluster must be ready with CA A: %v", cluster)
	}

	// After reinstall the cluster switches to a new CA: re-verification must fail honestly and must not auto-trust the new certificate.
	swap.current.Store(certB)
	check := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/clusters/"+clusterID+"/connectivity-checks", token, nil)
	expectStatus(t, check, http.StatusOK, "connectivity check after reinstall")
	if str(check.body, "state") != "unreachable" {
		t.Fatalf("cluster must be unreachable while trust material is stale: %v", check.body)
	}
	lastError, _ := check.body["last_error"].(map[string]any)
	if str(lastError, "code") != "tls_ca_mismatch" {
		t.Fatalf("expected tls_ca_mismatch, got %v", check.body)
	}

	// Submit wrong trust material: authentication fails and neither credential nor CA is persisted.
	bad := env.request(http.MethodPut, "/api/v1/workspaces/"+workspaceID+"/clusters/"+clusterID+"/credential", token, map[string]any{
		"credential": "token-b", "ca_cert_pem": caA,
	})
	expectStatus(t, bad, http.StatusPreconditionFailed, "rotate credential with stale CA")
	badDetails, _ := bad.body["error"].(map[string]any)["details"].(map[string]any)
	if str(badDetails, "reason") != "credential_not_verified" {
		t.Fatalf("failed rotation reason = %v", bad.body)
	}
	cluster := t24R2Cluster(t, env, token, workspaceID, clusterID)
	if !strings.Contains(str(cluster, "ca_cert_pem"), strings.TrimSpace(caA)) {
		t.Fatalf("failed rotation must keep the old CA: %v", cluster)
	}

	// The old credential is still valid: switching back to CA A recovers directly, proving the failed submission did not overwrite it.
	swap.current.Store(certA)
	check = env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/clusters/"+clusterID+"/connectivity-checks", token, nil)
	expectStatus(t, check, http.StatusOK, "connectivity check back on CA A")
	if str(check.body, "state") != "ready" {
		t.Fatalf("old credential must remain usable after a failed rotation: %v", check.body)
	}

	// Explicitly submit the new CA and token: takes effect atomically after authentication succeeds.
	swap.current.Store(certB)
	rotated := env.request(http.MethodPut, "/api/v1/workspaces/"+workspaceID+"/clusters/"+clusterID+"/credential", token, map[string]any{
		"credential": "token-b", "ca_cert_pem": caB,
	})
	expectStatus(t, rotated, http.StatusOK, "rotate credential with new CA")
	if str(rotated.body, "state") != "ready" {
		t.Fatalf("rotation with valid CA must restore the cluster: %v", rotated.body)
	}
	if !strings.Contains(str(rotated.body, "ca_cert_pem"), strings.TrimSpace(caB)) {
		t.Fatalf("CA must be updated after verified rotation: %v", rotated.body)
	}

	// Invalid PEM is rejected before writing and leaves the existing credential untouched.
	invalid := env.request(http.MethodPut, "/api/v1/workspaces/"+workspaceID+"/clusters/"+clusterID+"/credential", token, map[string]any{
		"credential": "token-c", "ca_cert_pem": "not-a-certificate",
	})
	expectStatus(t, invalid, http.StatusBadRequest, "rotate credential with invalid CA")
}

// lastAPIServer reads the cluster's recorded address so adoption negative cases reuse the same TLS stand-in.
func lastAPIServer(t *testing.T, env *t11Env, token, workspaceID, clusterID string) string {
	t.Helper()
	return str(t24R2Cluster(t, env, token, workspaceID, clusterID), "api_server")
}

func t24R2Operations(t *testing.T, env *t11Env, token, workspaceID string) []any {
	t.Helper()
	operations := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/infra-operations", token, nil)
	expectStatus(t, operations, http.StatusOK, "operation list")
	var items []map[string]any
	if err := json.Unmarshal(operations.raw, &items); err != nil {
		t.Fatalf("decode operation list: %v (%s)", err, operations.raw)
	}
	out := make([]any, 0, len(items))
	for _, item := range items {
		out = append(out, item)
	}
	return out
}
