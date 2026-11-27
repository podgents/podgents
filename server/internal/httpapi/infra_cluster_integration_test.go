package httpapi_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

// TestAdoptExistingCluster verifies read-only adoption: no node reinstall or workload overwrite.
// Connect, auth, capability, and version failures are categorized and retryable.
func TestAdoptExistingCluster(t *testing.T) {
	env := newT11Env(t)
	token, workspaceID := env.bootstrapWorkspace("infra-adopt")

	fake := newFakeKube(t)
	fake.allowAllRequired()
	adopted := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/clusters", token, map[string]any{
		"source": "adopted", "name": "C1", "api_server": fake.server.URL, "credential": "cluster-token-secret",
	})
	expectStatus(t, adopted, http.StatusCreated, "adopt cluster")
	if strings.Contains(string(adopted.raw), "cluster-token-secret") {
		t.Fatalf("adoption response must not echo cluster credential: %s", adopted.raw)
	}
	cluster, _ := adopted.body["cluster"].(map[string]any)
	if cluster == nil {
		t.Fatalf("adoption response missing cluster: %s", adopted.raw)
	}
	clusterID := str(cluster, "id")
	if str(cluster, "state") != "ready" || cluster["credential_configured"] != true {
		t.Fatalf("adopted cluster = %s", adopted.raw)
	}
	if cluster["node_count"] != float64(2) || cluster["ready_node_count"] != float64(2) {
		t.Fatalf("adopted cluster node counts = %s", adopted.raw)
	}
	// Adoption must not mutate the cluster: no node reinstall or workload overwrite.
	for _, forbidden := range []string{"PATCH /api/v1/nodes/", "DELETE /api/v1/nodes/", "POST /api/v1/namespaces/"} {
		if fake.callCount(forbidden) > 0 {
			t.Fatalf("adoption must not mutate the cluster, saw %s", forbidden)
		}
	}

	detail := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/clusters/"+clusterID, token, nil)
	expectStatus(t, detail, http.StatusOK, "get cluster")
	nodes, _ := detail.body["nodes"].([]any)
	if len(nodes) != 2 {
		t.Fatalf("cluster detail nodes = %s", detail.raw)
	}
	first, _ := nodes[0].(map[string]any)
	if str(first, "role") != "control_plane" || first["ready"] != true || str(first, "machine_daemon_state") != "not_registered" {
		t.Fatalf("node observation must come from cluster API, daemon state separate: %s", detail.raw)
	}

	// Connect failure keeps the record and failed stage for retry.
	unreachable := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/clusters", token, map[string]any{
		"source": "adopted", "name": "C-down", "api_server": "http://127.0.0.1:1", "credential": "x",
	})
	expectStatus(t, unreachable, http.StatusCreated, "adopt unreachable cluster")
	down, _ := unreachable.body["cluster"].(map[string]any)
	if str(down, "state") != "unreachable" {
		t.Fatalf("unreachable cluster state = %s", unreachable.raw)
	}
	if connectivity, _ := down["connectivity"].(map[string]any); str(connectivity, "category") != "connect_failed" {
		t.Fatalf("connect failure category = %s", unreachable.raw)
	}

	// Auth and capability failures are categorized separately.
	authFail := newFakeKube(t)
	authFail.allowAllRequired()
	authFail.authStatus = http.StatusUnauthorized
	authAdopt := env.adoptCluster(token, workspaceID, "C-auth", authFail)
	expectStatus(t, authAdopt, http.StatusCreated, "adopt cluster with bad credential")
	authCluster, _ := authAdopt.body["cluster"].(map[string]any)
	if str(authCluster, "state") != "failed" {
		t.Fatalf("auth failure state = %s", authAdopt.raw)
	}
	if connectivity, _ := authCluster["connectivity"].(map[string]any); str(connectivity, "category") != "auth_failed" {
		t.Fatalf("auth failure category = %s", authAdopt.raw)
	}

	capability := newFakeKube(t)
	capability.allowed = map[string]bool{"namespaces": true}
	capabilityAdopt := env.adoptCluster(token, workspaceID, "C-caps", capability)
	expectStatus(t, capabilityAdopt, http.StatusCreated, "adopt cluster missing capabilities")
	capabilityCluster, _ := capabilityAdopt.body["cluster"].(map[string]any)
	if str(capabilityCluster, "state") != "failed" {
		t.Fatalf("capability failure state = %s", capabilityAdopt.raw)
	}
	failure, _ := capabilityCluster["last_error"].(map[string]any)
	if str(failure, "code") != "capability_missing" || str(failure, "stage") != "capabilities" {
		t.Fatalf("capability failure detail = %s", capabilityAdopt.raw)
	}

	// Unsupported version fails at precheck/adoption before later operations.
	version := newFakeKube(t)
	version.allowAllRequired()
	version.version = "v1.33.1"
	versionAdopt := env.adoptCluster(token, workspaceID, "C-version", version)
	expectStatus(t, versionAdopt, http.StatusCreated, "adopt unsupported version")
	versionCluster, _ := versionAdopt.body["cluster"].(map[string]any)
	versionFailure, _ := versionCluster["last_error"].(map[string]any)
	if str(versionFailure, "code") != "version_unsupported" {
		t.Fatalf("version failure = %s", versionAdopt.raw)
	}

	// Retry after fixing credentials returns to ready and rechecks capabilities and nodes.
	authFail.authStatus = 0
	retry := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/clusters/"+str(authCluster, "id")+"/connectivity-checks", token, nil)
	expectStatus(t, retry, http.StatusOK, "reconnect cluster")
	if str(retry.body, "state") != "ready" {
		t.Fatalf("reconnect state = %s", retry.raw)
	}

	// Regular members can read but cannot operate infrastructure.
	memberToken, memberID := env.registerSecondUser(workspaceID, token, "member-infra@example.dev")
	list := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/clusters", memberToken, nil)
	expectStatus(t, list, http.StatusOK, "member reads clusters")
	denied := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/clusters", memberToken, map[string]any{
		"source": "adopted", "name": "X", "api_server": "http://127.0.0.1:1", "credential": "x",
	})
	expectCode(t, denied, "role_required", "member cannot adopt cluster")
	_ = memberID
}

// registerSecondUser creates a member account via invitation.
func (e *t11Env) registerSecondUser(workspaceID, adminToken, email string) (string, string) {
	e.t.Helper()
	registered := e.request(http.MethodPost, "/api/v1/auth/register", "", authBody(email, "correct horse battery", "Member"))
	expectStatus(e.t, registered, http.StatusCreated, "register member")
	memberToken := str(registered.body, "token")
	invitation := e.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/invitations", adminToken,
		map[string]any{"email": email, "role": "member"})
	expectStatus(e.t, invitation, http.StatusCreated, "invite member")
	accepted := e.request(http.MethodPost, "/api/v1/auth/invitations/accept", memberToken,
		map[string]any{"token": str(invitation.body, "token")})
	expectStatus(e.t, accepted, http.StatusCreated, "accept invitation")
	return memberToken, ""
}

// TestEnvironmentIsolationAndMapping covers reusable environments and namespace isolation.
// Members lack management rights; adding clusters does not expand saved app scope.
func TestEnvironmentIsolationAndMapping(t *testing.T) {
	env := newT11Env(t)
	token, workspaceID := env.bootstrapWorkspace("infra-env")
	c1 := newFakeKube(t)
	c2 := newFakeKube(t)
	c1.allowAllRequired()
	c2.allowAllRequired()
	c1ID := clusterIDOf(env.adoptCluster(token, workspaceID, "C1", c1))
	c2ID := clusterIDOf(env.adoptCluster(token, workspaceID, "C2", c2))

	testEnv := env.createEnvironment(token, workspaceID, "测试", c1ID)
	expectStatus(t, testEnv, http.StatusCreated, "create test environment")
	preEnv := env.createEnvironment(token, workspaceID, "预发", c1ID)
	expectStatus(t, preEnv, http.StatusCreated, "create staging environment")
	namespaceTest := str(testEnv.body, "namespace")
	namespacePre := str(preEnv.body, "namespace")
	if namespaceTest == "" || namespacePre == "" || namespaceTest == namespacePre {
		t.Fatalf("environments on the same cluster must isolate namespaces: %s / %s", testEnv.raw, preEnv.raw)
	}

	memberToken, _ := env.registerSecondUser(workspaceID, token, "env-member@example.dev")
	denied := env.createEnvironment(memberToken, workspaceID, "成员的", c1ID)
	expectCode(t, denied, "role_required", "member cannot create environment")
	read := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/environments", memberToken, nil)
	expectStatus(t, read, http.StatusOK, "member reads environments")

	appID := "11111111-1111-4111-8111-111111111111"
	environmentID := str(testEnv.body, "id")
	saved := env.request(http.MethodPut, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+"/environments/"+environmentID+"/scope", token,
		map[string]any{"mode": "all"})
	expectStatus(t, saved, http.StatusOK, "save scope all")
	if strings.Join(anyStrings(saved.body["cluster_ids"]), ",") != c1ID {
		t.Fatalf("saved scope = %s", saved.raw)
	}

	// Adding C2 to the environment does not expand existing app scope.
	added := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/environments/"+environmentID+"/clusters", token,
		map[string]any{"cluster_id": c2ID})
	expectStatus(t, added, http.StatusCreated, "add cluster to environment")
	scope := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+"/environments/"+environmentID+"/scope", token, nil)
	expectStatus(t, scope, http.StatusOK, "read scope after adding cluster")
	if strings.Join(anyStrings(scope.body["cluster_ids"]), ",") != c1ID {
		t.Fatalf("new cluster must not expand saved scope automatically: %s", scope.raw)
	}
	deltas, _ := scope.body["deltas"].(map[string]any)
	for _, clusterID := range anyStrings(deltas["add"]) {
		if clusterID == c2ID {
			t.Fatalf("scope deltas must not include the newly added cluster: %s", scope.raw)
		}
	}

	// Removing a cluster still referenced by app scope must fail.
	blocked := env.request(http.MethodDelete, "/api/v1/workspaces/"+workspaceID+"/environments/"+environmentID+"/clusters/"+c1ID, token, nil)
	expectCode(t, blocked, "conflict", "remove referenced cluster mapping")
	deleteBlocked := env.request(http.MethodDelete, "/api/v1/workspaces/"+workspaceID+"/environments/"+environmentID, token, nil)
	expectCode(t, deleteBlocked, "conflict", "delete referenced environment")
	// Unreferenced C2 can be removed.
	removed := env.request(http.MethodDelete, "/api/v1/workspaces/"+workspaceID+"/environments/"+environmentID+"/clusters/"+c2ID, token, nil)
	expectStatus(t, removed, http.StatusOK, "remove unreferenced cluster mapping")
}

func anyStrings(value any) []string {
	items, _ := value.([]any)
	out := make([]string, 0, len(items))
	for _, item := range items {
		if text, ok := item.(string); ok {
			out = append(out, text)
		}
	}
	return out
}

// TestAppScopePendingAndExitDeltas covers pending saves and deployment-time deltas.
// Old effective scope still blocks detach before exit targets are applied.
func TestAppScopePendingAndExitDeltas(t *testing.T) {
	env := newT11Env(t)
	token, workspaceID := env.bootstrapWorkspace("infra-scope")
	c1 := newFakeKube(t)
	c2 := newFakeKube(t)
	c1.allowAllRequired()
	c2.allowAllRequired()
	c1ID := clusterIDOf(env.adoptCluster(token, workspaceID, "C1", c1))
	c2ID := clusterIDOf(env.adoptCluster(token, workspaceID, "C2", c2))
	testEnv := env.createEnvironment(token, workspaceID, "prod", c1ID, c2ID)
	expectStatus(t, testEnv, http.StatusCreated, "create environment")
	environmentID := str(testEnv.body, "id")
	appID := "22222222-2222-4222-8222-222222222222"
	base := "/api/v1/workspaces/" + workspaceID + "/apps/" + appID + "/environments/" + environmentID + "/scope"

	// First save sets pending, leaves effective empty, and changes no instances.
	first := env.request(http.MethodPut, base, token, map[string]any{"mode": "selected", "cluster_ids": []string{c1ID}})
	expectStatus(t, first, http.StatusOK, "save selected scope")
	if first.body["pending"] == nil || first.body["effective"] != nil {
		t.Fatalf("first save must be pending only: %s", first.raw)
	}
	if len(anyStrings(first.body["deltas"].(map[string]any)["add"])) != 1 {
		t.Fatalf("first save deltas = %s", first.raw)
	}

	// Effective scope applies only after the release module applies it.
	if _, err := env.infra.ApplyScope(context.Background(), workspaceID, appID, environmentID, ""); err != nil {
		t.Fatalf("apply scope: %v", err)
	}
	applied := env.request(http.MethodGet, base, token, nil)
	expectStatus(t, applied, http.StatusOK, "read applied scope")
	effective, _ := applied.body["effective"].(map[string]any)
	if effective == nil || len(anyStrings(effective["cluster_ids"])) != 1 {
		t.Fatalf("effective scope = %s", applied.raw)
	}

	// After saving all and applying, shrinking to C1 creates pending scope with C2 as exit target.
	allAgain := env.request(http.MethodPut, base, token, map[string]any{"mode": "all"})
	expectStatus(t, allAgain, http.StatusOK, "save scope all again")
	if _, err := env.infra.ApplyScope(context.Background(), workspaceID, appID, environmentID, ""); err != nil {
		t.Fatalf("apply full scope: %v", err)
	}
	shrink := env.request(http.MethodPut, base, token, map[string]any{"mode": "selected", "cluster_ids": []string{c1ID}})
	expectStatus(t, shrink, http.StatusOK, "shrink scope")
	deltas, _ := shrink.body["deltas"].(map[string]any)
	if len(anyStrings(deltas["exit"])) != 1 || len(anyStrings(deltas["add"])) != 0 {
		t.Fatalf("shrink deltas = %s", shrink.raw)
	}
	// Shrinking the scope deletes nothing on C2; effective scope still includes C2.
	effectiveAfter := shrink.body["effective"].(map[string]any)
	effectiveIDs := strings.Join(anyStrings(effectiveAfter["cluster_ids"]), ",")
	if !strings.Contains(effectiveIDs, c2ID) {
		t.Fatalf("saving shrink must not change effective scope: %s", shrink.raw)
	}

	// Detach is blocked while old effective scope still references C2, not just the latest config.
	detach := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/clusters/"+c2ID+"/detach", token, nil)
	expectCode(t, detach, "conflict", "detach cluster referenced by effective scope")

	// Invalid scope: cluster not in the environment.
	invalid := env.request(http.MethodPut, base, token, map[string]any{
		"mode": "selected", "cluster_ids": []string{"33333333-3333-4333-8333-333333333333"},
	})
	expectStatus(t, invalid, http.StatusPreconditionFailed, "scope with unknown cluster")
	empty := env.request(http.MethodPut, base, token, map[string]any{"mode": "selected"})
	expectCode(t, empty, "invalid_argument", "selected scope without clusters")
}

// TestClusterCreationPrecheckProtocol covers support matrix, prechecks, plans, and stage logs.
// Unsupported machines fail before install; join tokens are write-only and injected on claim.
func TestClusterCreationPrecheckProtocol(t *testing.T) {
	env := newT11Env(t)
	token, workspaceID := env.bootstrapWorkspace("infra-create")
	cpMachineID, cpToken := env.enrollMachine(workspaceID, token, "cp-linux", "linux", "amd64")
	workerMachineID, workerToken := env.enrollMachine(workspaceID, token, "worker-linux", "linux", "amd64")

	// Non-Linux machines fail precheck and never reach install.
	darwinMachineID, _ := env.enrollMachine(workspaceID, token, "mac", "darwin", "arm64")
	unsupported := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/clusters/prechecks", token, map[string]any{
		"machines": []any{
			map[string]any{"machine_id": cpMachineID, "role": "control_plane"},
			map[string]any{"machine_id": darwinMachineID, "role": "worker"},
		},
		"kubernetes_version": "1.29",
	})
	expectCode(t, unsupported, "precheck_failed", "non-linux machine precheck")
	if details, _ := unsupported.body["error"].(map[string]any)["details"].(map[string]any); str(details, "reason") != "machine_os_not_supported" {
		t.Fatalf("precheck failure reason = %s", unsupported.raw)
	}
	badVersion := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/clusters/prechecks", token, map[string]any{
		"machines":           []any{map[string]any{"machine_id": cpMachineID, "role": "control_plane"}},
		"kubernetes_version": "1.35",
	})
	expectCode(t, badVersion, "precheck_failed", "unsupported kubernetes version")

	precheck := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/clusters/prechecks", token, map[string]any{
		"machines": []any{
			map[string]any{"machine_id": cpMachineID, "role": "control_plane"},
			map[string]any{"machine_id": workerMachineID, "role": "worker"},
		},
		"kubernetes_version": "1.29", "pod_cidr": "10.42.0.0/16", "service_cidr": "10.43.0.0/16",
	})
	expectStatus(t, precheck, http.StatusAccepted, "create precheck")
	precheckOperation, _ := precheck.body["operation"].(map[string]any)
	precheckID := str(precheckOperation, "id")
	steps, _ := precheckOperation["steps"].([]any)
	if len(steps) != 2 || str(precheckOperation, "state") != "queued" {
		t.Fatalf("precheck operation = %s", precheck.raw)
	}
	if support, _ := precheck.body["support"].(map[string]any); support == nil {
		t.Fatalf("precheck must return support matrix: %s", precheck.raw)
	}

	// Agents claim precheck steps and report facts; this simulates the protocol, not a real Linux install.
	for _, machine := range []struct {
		token string
		id    string
	}{{cpToken, cpMachineID}, {workerToken, workerMachineID}} {
		claim := env.request(http.MethodPost, "/api/v1/machines/infra-operations/claim", machine.token, nil)
		expectStatus(t, claim, http.StatusOK, "claim precheck step")
		step, _ := claim.body["step"].(map[string]any)
		if step == nil {
			t.Fatalf("no step claimed for %s: %s", machine.id, claim.raw)
		}
		if str(step, "kind") != "cluster.precheck" {
			t.Fatalf("claimed step kind = %s", claim.raw)
		}
		result := env.request(http.MethodPost, "/api/v1/machines/infra-operations/"+str(step, "step_id")+"/result", machine.token, map[string]any{
			"state": "succeeded", "detail": "机器端预检通过",
			"result": map[string]any{
				"supported": true,
				"checks":    []any{map[string]any{"name": "ports", "state": "ok"}},
				"facts":     map[string]any{"cpu_millicores": 4000, "memory_bytes": 8 << 30},
			},
		})
		expectStatus(t, result, http.StatusOK, "report precheck result")
	}
	finalPrecheck := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/infra-operations/"+precheckID, token, nil)
	expectStatus(t, finalPrecheck, http.StatusOK, "read precheck operation")
	if str(finalPrecheck.body, "state") != "succeeded" || finalPrecheck.body["progress"] != float64(100) {
		t.Fatalf("precheck operation after reports = %s", finalPrecheck.raw)
	}

	created := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/clusters", token, map[string]any{
		"source": "created", "name": "C2", "precheck_id": precheckID,
	})
	expectStatus(t, created, http.StatusCreated, "create cluster from precheck")
	cluster, _ := created.body["cluster"].(map[string]any)
	operation, _ := created.body["operation"].(map[string]any)
	if str(cluster, "state") != "installing" || str(cluster, "origin") != "created" {
		t.Fatalf("created cluster = %s", created.raw)
	}
	if strings.Contains(string(created.raw), "K10secretjointoken") {
		t.Fatalf("cluster response must not contain join token: %s", created.raw)
	}
	createdSteps, _ := operation["steps"].([]any)
	if len(createdSteps) != 6 {
		t.Fatalf("create plan steps = %s", created.raw)
	}
	// The last step runs on the control side: machine install success does not prove reachability.
	lastStep, _ := createdSteps[len(createdSteps)-1].(map[string]any)
	if str(lastStep, "name") != "verify_reachability" || lastStep["machine_id"] != nil {
		t.Fatalf("create plan must end with the control-plane reachability check: %s", created.raw)
	}
	// A precheck cannot be consumed twice.
	again := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/clusters", token, map[string]any{
		"source": "created", "name": "C3", "precheck_id": precheckID,
	})
	expectCode(t, again, "conflict", "precheck reuse")

	// Control-plane and join steps are claimed in order; join tokens are injected at claim time.
	for _, stage := range []string{"install_control_plane", "init_cluster"} {
		claim := env.request(http.MethodPost, "/api/v1/machines/infra-operations/claim", cpToken, nil)
		expectStatus(t, claim, http.StatusOK, "claim control plane step")
		step, _ := claim.body["step"].(map[string]any)
		if str(step, "name") != stage {
			t.Fatalf("expected stage %s, got %s", stage, claim.raw)
		}
		body := map[string]any{"state": "succeeded", "detail": stage + " 完成"}
		if stage == "init_cluster" {
			body["secrets"] = map[string]any{"join_token": "K10secretjointoken"}
		}
		result := env.request(http.MethodPost, "/api/v1/machines/infra-operations/"+str(step, "step_id")+"/result", cpToken, body)
		expectStatus(t, result, http.StatusOK, "report control plane step")
		if strings.Contains(string(result.raw), "K10secretjointoken") {
			t.Fatalf("operation response must not echo secrets: %s", result.raw)
		}
	}
	workerClaim := env.request(http.MethodPost, "/api/v1/machines/infra-operations/claim", workerToken, nil)
	expectStatus(t, workerClaim, http.StatusOK, "claim worker join step")
	workerStep, _ := workerClaim.body["step"].(map[string]any)
	params, _ := workerStep["params"].(map[string]any)
	if str(params, "join_token") != "K10secretjointoken" {
		t.Fatalf("join token must be injected at claim time: %s", workerClaim.raw)
	}
	failed := env.request(http.MethodPost, "/api/v1/machines/infra-operations/"+str(workerStep, "step_id")+"/result", workerToken, map[string]any{
		"state": "failed", "detail": "加入失败", "error": map[string]any{"stage": "join_node", "code": "join_failed", "message": "网络不通"},
	})
	expectStatus(t, failed, http.StatusOK, "report failed join")
	if str(failed.body, "state") != "failed" {
		t.Fatalf("operation after join failure = %s", failed.raw)
	}
	retry := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/infra-operations/"+str(failed.body, "id")+"/retry", token, nil)
	expectStatus(t, retry, http.StatusOK, "retry failed operation")
	if str(retry.body, "state") != "queued" {
		t.Fatalf("retried operation = %s", retry.raw)
	}
	var retriedSteps []any
	retriedSteps, _ = retry.body["steps"].([]any)
	succeeded := 0
	for _, raw := range retriedSteps {
		step, _ := raw.(map[string]any)
		if str(step, "state") == "succeeded" {
			succeeded++
		}
	}
	if succeeded < 2 {
		t.Fatalf("retry must keep succeeded steps: %s", retry.raw)
	}
	// Retry skips succeeded control-plane steps; claiming resumes at the failed join step.
	reclaim := env.request(http.MethodPost, "/api/v1/machines/infra-operations/claim", cpToken, nil)
	expectStatus(t, reclaim, http.StatusOK, "claim after retry")
	if step, _ := reclaim.body["step"].(map[string]any); step != nil {
		t.Fatalf("control plane must not re-run succeeded steps, got %s", reclaim.raw)
	}
}

// TestIngressCertificateAndStatus covers host/path conflicts, write-only certs, and expiry.
// It checks layered DNS, certificate, gateway, and connectivity status.
func TestIngressCertificateAndStatus(t *testing.T) {
	env := newT11Env(t)
	token, workspaceID := env.bootstrapWorkspace("infra-ingress")
	fake := newFakeKube(t)
	fake.allowAllRequired()
	c1ID := clusterIDOf(env.adoptCluster(token, workspaceID, "C1", fake))
	testEnv := env.createEnvironment(token, workspaceID, "prod", c1ID)
	expectStatus(t, testEnv, http.StatusCreated, "create environment")
	environmentID := str(testEnv.body, "id")
	appID := "44444444-4444-4444-8444-444444444444"

	now := time.Now().UTC()
	certPEM, keyPEM := selfSignedCertificate(t, []string{"ingress.test"}, now.Add(-time.Hour), now.Add(90*24*time.Hour))
	imported := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/certificates", token, map[string]any{
		"name": "ingress-cert", "certificate_pem": certPEM, "private_key_pem": keyPEM,
	})
	expectStatus(t, imported, http.StatusCreated, "import certificate")
	certificateID := str(imported.body, "id")
	if strings.Contains(string(imported.raw), "PRIVATE KEY") || strings.Contains(string(imported.raw), keyPEM) {
		t.Fatalf("certificate response must not expose private key: %s", imported.raw)
	}
	if imported.body["private_key_configured"] != true || str(imported.body, "state") != "valid" {
		t.Fatalf("imported certificate = %s", imported.raw)
	}
	// Stored private keys must be ciphertext.
	var stored []byte
	if err := env.pool.QueryRow(context.Background(), `
		SELECT s.ciphertext FROM secrets s
		JOIN certificates c ON c.key_secret_id = s.id
		WHERE c.id = $1`, certificateID).Scan(&stored); err != nil {
		t.Fatalf("read stored certificate key: %v", err)
	}
	if strings.Contains(string(stored), "PRIVATE KEY") {
		t.Fatal("private key must be stored encrypted")
	}

	// A mismatched private key and certificate must be rejected.
	_, otherKey := selfSignedCertificate(t, []string{"ingress.test"}, now, now.Add(24*time.Hour))
	mismatch := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/certificates", token, map[string]any{
		"name": "bad-pair", "certificate_pem": certPEM, "private_key_pem": otherKey,
	})
	expectCode(t, mismatch, "invalid_argument", "mismatched key pair")

	routeBody := map[string]any{
		"app_id": appID, "environment_id": environmentID, "host": "ingress.test",
		"path": "/", "service_port": 8080, "tls": true, "certificate_id": certificateID,
	}
	route := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/ingresses", token, routeBody)
	expectStatus(t, route, http.StatusCreated, "create ingress")
	routeID := str(route.body, "id")
	if str(route.body, "address") != "https://ingress.test" || !strings.Contains(str(route.body, "dns_guidance"), "A/AAAA") {
		t.Fatalf("ingress address/guidance = %s", route.raw)
	}
	status, _ := route.body["status"].(map[string]any)
	if str(status, "state") != "pending" {
		t.Fatalf("ingress must not claim ready before checks: %s", route.raw)
	}

	// Duplicate host/path conflicts and invalid ports.
	conflict := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/ingresses", token, routeBody)
	expectCode(t, conflict, "conflict", "duplicate ingress")
	badPort := map[string]any{
		"app_id": appID, "environment_id": environmentID, "host": "ingress.test",
		"path": "/other", "service_port": 70000, "tls": true, "certificate_id": certificateID,
	}
	expectCode(t, env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/ingresses", token, badPort),
		"invalid_argument", "invalid service port")
	tlsWithoutCert := map[string]any{
		"app_id": appID, "environment_id": environmentID, "host": "no-cert.test",
		"path": "/", "service_port": 8080, "tls": true,
	}
	expectStatus(t, env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/ingresses", token, tlsWithoutCert),
		http.StatusPreconditionFailed, "tls without certificate")
	overlap := map[string]any{
		"app_id": appID, "environment_id": environmentID, "host": "ingress.test",
		"path": "/api", "service_port": 8080, "tls": true, "certificate_id": certificateID,
	}
	expectCode(t, env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/ingresses", token, overlap),
		"conflict", "overlapping prefix with same priority")
	overlap["priority"] = 200
	expectStatus(t, env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/ingresses", token, overlap),
		http.StatusCreated, "overlapping prefix with higher priority")

	// DNS is resolved and connectivity reachable, but gateway has not reported, so ingress stays pending.
	env.resolver.set("ingress.test", []string{"203.0.113.10"})
	verified := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/ingresses/"+routeID+"/verify", token, nil)
	expectStatus(t, verified, http.StatusOK, "verify ingress")
	verifyStatus, _ := verified.body["status"].(map[string]any)
	dns, _ := verifyStatus["dns"].(map[string]any)
	connectivity, _ := verifyStatus["connectivity"].(map[string]any)
	gateway, _ := verifyStatus["gateway"].(map[string]any)
	if str(dns, "state") != "resolved" || str(connectivity, "state") != "reachable" || str(gateway, "state") != "unknown" {
		t.Fatalf("ingress check layers = %s", verified.raw)
	}
	if str(verifyStatus, "state") != "pending" {
		t.Fatalf("gateway unknown must keep ingress pending: %s", verified.raw)
	}

	// Ingress becomes ready only after the gateway reports synced and all four layers are present.
	machineID, machineToken := env.enrollMachine(workspaceID, token, "gateway-agent", "linux", "amd64")
	_ = machineID
	observation := env.request(http.MethodPost, "/api/v1/machines/ingress-observations", machineToken, map[string]any{
		"ingress_id": routeID, "gateway_state": "synced", "detail": "路由已下发",
	})
	expectStatus(t, observation, http.StatusOK, "report gateway sync")
	reverified := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/ingresses/"+routeID+"/verify", token, nil)
	expectStatus(t, reverified, http.StatusOK, "verify ingress after gateway sync")
	readyStatus, _ := reverified.body["status"].(map[string]any)
	if str(readyStatus, "state") != "ready" {
		t.Fatalf("ingress after gateway sync = %s", reverified.raw)
	}

	// Expired certificates must never make an ingress look ready.
	expiredPEM, expiredKey := selfSignedCertificate(t, []string{"expired.test"}, now.Add(-48*time.Hour), now.Add(-time.Hour))
	expiredCert := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/certificates", token, map[string]any{
		"name": "expired-cert", "certificate_pem": expiredPEM, "private_key_pem": expiredKey,
	})
	expectStatus(t, expiredCert, http.StatusCreated, "import expired certificate")
	if str(expiredCert.body, "state") != "expired" {
		t.Fatalf("expired certificate state = %s", expiredCert.raw)
	}
	expiredRoute := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/ingresses", token, map[string]any{
		"app_id": appID, "environment_id": environmentID, "host": "expired.test",
		"path": "/", "service_port": 8080, "tls": true, "certificate_id": str(expiredCert.body, "id"),
	})
	expectStatus(t, expiredRoute, http.StatusCreated, "create ingress with expired certificate")
	expiredStatus, _ := expiredRoute.body["status"].(map[string]any)
	if str(expiredStatus, "state") != "not_ready" {
		t.Fatalf("expired certificate must never look ready: %s", expiredRoute.raw)
	}
	// Binding must fail when the certificate does not cover the host.
	mismatchHost := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/ingresses", token, map[string]any{
		"app_id": appID, "environment_id": environmentID, "host": "other.test",
		"path": "/", "service_port": 8080, "tls": true, "certificate_id": certificateID,
	})
	expectCode(t, mismatchHost, "cert_expired", "certificate domain mismatch")

	// A referenced certificate cannot be deleted; after unbinding it can be deleted with its key.
	expectCode(t, env.request(http.MethodDelete, "/api/v1/workspaces/"+workspaceID+"/certificates/"+certificateID, token, nil),
		"conflict", "delete bound certificate")
	expectStatus(t, env.request(http.MethodDelete, "/api/v1/workspaces/"+workspaceID+"/ingresses/"+routeID, token, nil),
		http.StatusNoContent, "delete ingress")
}

// TestDetachDoesNotDestroy verifies detach removes only the platform binding, not the cluster.
func TestDetachDoesNotDestroy(t *testing.T) {
	env := newT11Env(t)
	token, workspaceID := env.bootstrapWorkspace("infra-detach")
	fake := newFakeKube(t)
	fake.allowAllRequired()
	clusterID := clusterIDOf(env.adoptCluster(token, workspaceID, "C1", fake))
	fake.reset()

	detached := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/clusters/"+clusterID+"/detach", token, nil)
	expectStatus(t, detached, http.StatusOK, "detach cluster")
	cluster, _ := detached.body["cluster"].(map[string]any)
	if str(cluster, "state") != "detached" || cluster["detached_at"] == nil {
		t.Fatalf("detached cluster = %s", detached.raw)
	}
	if cluster["credential_configured"] != false {
		t.Fatalf("detach must clear cluster credential: %s", detached.raw)
	}
	for _, forbidden := range []string{"DELETE /api/v1/nodes/", "PATCH /api/v1/nodes/"} {
		if fake.callCount(forbidden) > 0 {
			t.Fatalf("detach must not touch the real cluster, saw %s", forbidden)
		}
	}
	expectCode(t, env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/clusters/"+clusterID+"/detach", token, nil),
		"conflict", "detach twice")

	// Detach is blocked while queued or in-flight operations remain.
	queuedCluster := newFakeKube(t)
	queuedCluster.allowAllRequired()
	queuedID := clusterIDOf(env.adoptCluster(token, workspaceID, "C3", queuedCluster))
	machineID, _ := env.enrollMachine(workspaceID, token, "join-target", "linux", "amd64")
	joined := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/clusters/"+queuedID+"/nodes", token, map[string]any{
		"machine_id": machineID, "role": "worker", "join_token": "K10token",
	})
	expectStatus(t, joined, http.StatusAccepted, "queue node join")
	blockedDetach := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/clusters/"+queuedID+"/detach", token, nil)
	expectCode(t, blockedDetach, "conflict", "detach with in-flight operation")
	details, _ := blockedDetach.body["error"].(map[string]any)["details"].(map[string]any)
	checks, _ := details["checks"].([]any)
	foundOperation := false
	for _, raw := range checks {
		check, _ := raw.(map[string]any)
		if str(check, "name") == "infra_operations" && str(check, "state") == "blocked" {
			foundOperation = true
		}
	}
	if !foundOperation {
		t.Fatalf("detach must report in-flight operation dependency: %s", blockedDetach.raw)
	}

	// Adopted clusters cannot be destroyed.
	fake2 := newFakeKube(t)
	fake2.allowAllRequired()
	adopted2 := clusterIDOf(env.adoptCluster(token, workspaceID, "C2", fake2))
	expectStatus(t, env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/clusters/"+adopted2+"/destroy", token, map[string]any{
		"confirm_name": "C2", "acknowledge_downtime": true, "target_node_ids": []string{},
	}), http.StatusPreconditionFailed, "destroy adopted cluster")
}

// TestNodeDrainAndRemove covers drain acknowledgement, PDB/eviction failure, and removal.
// Removal requires a successful drain; node and daemon states stay separate.
func TestNodeDrainAndRemove(t *testing.T) {
	env := newT11Env(t)
	token, workspaceID := env.bootstrapWorkspace("infra-node")
	fake := newFakeKube(t)
	fake.allowAllRequired()
	fake.pods = []fakeKubePod{
		{Namespace: "default", Name: "app-1", NodeName: "worker-1"},
		{Namespace: "kube-system", Name: "svc-agent", NodeName: "worker-1", DaemonSet: true},
	}
	fake.pdbBlocked["app-1"] = true
	clusterID := clusterIDOf(env.adoptCluster(token, workspaceID, "C1", fake))

	nodes := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/clusters/"+clusterID+"/nodes", token, nil)
	expectStatus(t, nodes, http.StatusOK, "list nodes")
	var listed []map[string]any
	if err := json.Unmarshal(nodes.raw, &listed); err != nil {
		t.Fatalf("decode nodes: %v (%s)", err, nodes.raw)
	}
	workerID := ""
	for _, node := range listed {
		if str(node, "name") == "worker-1" {
			workerID = str(node, "id")
			if node["ready"] != true || str(node, "machine_daemon_state") != "not_registered" {
				t.Fatalf("node state must separate cluster readiness from daemon state: %s", nodes.raw)
			}
		}
	}
	if workerID == "" {
		t.Fatalf("worker node not found: %s", nodes.raw)
	}

	base := "/api/v1/workspaces/" + workspaceID + "/clusters/" + clusterID + "/nodes/" + workerID
	noAck := env.request(http.MethodPost, base+"/drain", token, map[string]any{"acknowledge_workloads": false})
	expectCode(t, noAck, "precondition_failed", "drain without workload acknowledgement")

	blocked := env.request(http.MethodPost, base+"/drain", token, map[string]any{"acknowledge_workloads": true, "timeout_seconds": 5})
	expectStatus(t, blocked, http.StatusOK, "drain blocked by PDB")
	if str(blocked.body, "state") != "failed" {
		t.Fatalf("drain blocked by PDB must fail the operation: %s", blocked.raw)
	}
	blockedSteps, _ := blocked.body["steps"].([]any)
	blockedStep, _ := blockedSteps[1].(map[string]any)
	blockedResult, _ := blockedStep["result"].(map[string]any)
	if values, _ := blockedResult["blockers"].([]any); len(values) == 0 {
		t.Fatalf("drain failure must report workload blockers: %s", blocked.raw)
	}
	// Injected eviction failure makes drain fail with a stage error and leaves the node in place.
	fake.mu.Lock()
	fake.pdbBlocked = map[string]bool{}
	fake.failEviction = true
	fake.mu.Unlock()
	evictFailure := env.request(http.MethodPost, base+"/drain", token, map[string]any{"acknowledge_workloads": true, "timeout_seconds": 5})
	expectStatus(t, evictFailure, http.StatusOK, "drain with eviction failure")
	if str(evictFailure.body, "state") != "failed" {
		t.Fatalf("eviction failure must fail the drain: %s", evictFailure.raw)
	}
	failureError, _ := evictFailure.body["error"].(map[string]any)
	if str(failureError, "code") != "eviction_failed" || str(failureError, "stage") != "evict_pods" {
		t.Fatalf("drain failure must locate the stage: %s", evictFailure.raw)
	}
	fake.mu.Lock()
	fake.failEviction = false
	fake.mu.Unlock()

	// A node cannot be removed before a successful drain.
	removeBlocked := env.request(http.MethodPost, base+"/remove", token, nil)
	expectCode(t, removeBlocked, "precondition_failed", "remove node before drain")
	if fake.callCount("DELETE /api/v1/nodes/worker-1") != 0 {
		t.Fatal("node object must not be deleted before a successful drain")
	}

	// After clearing PDB blocking, drain skips DaemonSet pods and evicts regular pods.
	fake.mu.Lock()
	fake.pdbBlocked = map[string]bool{}
	fake.failEviction = false
	fake.mu.Unlock()
	drained := env.request(http.MethodPost, base+"/drain", token, map[string]any{"acknowledge_workloads": true, "timeout_seconds": 5})
	expectStatus(t, drained, http.StatusOK, "drain node")
	if str(drained.body, "state") != "succeeded" {
		t.Fatalf("drain result = %s", drained.raw)
	}
	if fake.callCount("POST /api/v1/namespaces/kube-system/pods/svc-agent/eviction") != 0 {
		t.Fatal("DaemonSet pods must not be evicted")
	}

	removed := env.request(http.MethodPost, base+"/remove", token, nil)
	expectStatus(t, removed, http.StatusOK, "remove node")
	node, _ := removed.body["node"].(map[string]any)
	if str(node, "state") != "removed" || removed.body["external_removed"] != true {
		t.Fatalf("removed node = %s", removed.raw)
	}
	if fake.callCount("DELETE /api/v1/nodes/worker-1") != 1 {
		t.Fatalf("node object must be deleted exactly once, calls: %v", fake.calls)
	}
}

// TestWorkspaceDeletionOnlyDetaches verifies workspace deletion only detaches clusters.
func TestWorkspaceDeletionOnlyDetaches(t *testing.T) {
	env := newT11Env(t)
	token, workspaceID := env.bootstrapWorkspace("infra-delete")
	fake := newFakeKube(t)
	fake.allowAllRequired()
	clusterID := clusterIDOf(env.adoptCluster(token, workspaceID, "C1", fake))
	fake.reset()

	deletion := env.request(http.MethodDelete, "/api/v1/workspaces/"+workspaceID, token, map[string]any{"confirm_name": "infra-delete"})
	expectStatus(t, deletion, http.StatusAccepted, "delete workspace")
	results, _ := deletion.body["results"].([]any)
	detached := false
	for _, raw := range results {
		item, _ := raw.(map[string]any)
		if str(item, "resource") == "clusters" && str(item, "state") == "detached" {
			detached = true
		}
	}
	if !detached {
		t.Fatalf("workspace deletion must detach clusters: %s", deletion.raw)
	}
	var state string
	if err := env.pool.QueryRow(context.Background(), `SELECT state FROM clusters WHERE id = $1`, clusterID).Scan(&state); err != nil {
		t.Fatalf("read cluster state: %v", err)
	}
	if state != "detached" {
		t.Fatalf("cluster state after workspace deletion = %s", state)
	}
	if fake.callCount("DELETE /api/v1/nodes/") != 0 || fake.callCount("PATCH /api/v1/nodes/") != 0 {
		t.Fatalf("workspace deletion must not touch the real cluster: %v", fake.calls)
	}
}

// TestMultiControlPlaneRKE2AndAdoptIngress covers multi-control-plane HA creation,
// RKE2 distribution selection, ingress_class passthrough on adoption, and non-k3s join rejection.
func TestMultiControlPlaneRKE2AndAdoptIngress(t *testing.T) {
	env := newT11Env(t)
	token, workspaceID := env.bootstrapWorkspace("infra-distro-ha")
	cp1ID, cp1Token := env.enrollMachine(workspaceID, token, "cp-1", "linux", "amd64")
	cp2ID, cp2Token := env.enrollMachine(workspaceID, token, "cp-2", "linux", "amd64")
	w1ID, w1Token := env.enrollMachine(workspaceID, token, "worker-1", "linux", "amd64")

	// Adopted cluster preserves ingress_class and blocks node join on unsupported distributions.
	fakeEKS := newFakeKube(t)
	fakeEKS.allowAllRequired()
	fakeEKS.version = "v1.30.1-eks-1"
	adopted := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/clusters", token, map[string]any{
		"source": "adopted", "name": "EKS-1", "api_server": fakeEKS.server.URL,
		"credential": "eks-secret", "ingress_class": "alb",
	})
	expectStatus(t, adopted, http.StatusCreated, "adopt eks cluster with ingress_class")
	eksCluster, _ := adopted.body["cluster"].(map[string]any)
	if str(eksCluster, "ingress_class") != "alb" || str(eksCluster, "distribution") != "eks" {
		t.Fatalf("adopted cluster = %s", adopted.raw)
	}
	joinRejected := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/clusters/"+str(eksCluster, "id")+"/nodes", token, map[string]any{
		"machine_id": w1ID, "role": "worker", "join_token": "tok",
	})
	expectStatus(t, joinRejected, http.StatusPreconditionFailed, "join node on eks cluster must fail")

	// Empty distribution before connectivity verification must also reject node join.
	unverified := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/clusters", token, map[string]any{
		"source": "adopted", "name": "Unverified-1", "api_server": "http://127.0.0.1:1", "credential": "tok",
	})
	expectStatus(t, unverified, http.StatusCreated, "adopt unreachable cluster")
	unverifiedCluster, _ := unverified.body["cluster"].(map[string]any)
	emptyDistroRejected := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/clusters/"+str(unverifiedCluster, "id")+"/nodes", token, map[string]any{
		"machine_id": w1ID, "role": "worker", "join_token": "tok",
	})
	expectStatus(t, emptyDistroRejected, http.StatusPreconditionFailed, "join node on empty distribution must fail")

	// RKE2 multi-control-plane precheck and cluster creation.
	badDistro := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/clusters/prechecks", token, map[string]any{
		"machines":     []any{map[string]any{"machine_id": cp1ID, "role": "control_plane"}},
		"distribution": "minikube", "kubernetes_version": "1.30",
	})
	expectCode(t, badDistro, "invalid_argument", "unsupported distribution")

	precheck := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/clusters/prechecks", token, map[string]any{
		"machines": []any{
			map[string]any{"machine_id": cp1ID, "role": "control_plane"},
			map[string]any{"machine_id": cp2ID, "role": "control_plane"},
			map[string]any{"machine_id": w1ID, "role": "worker"},
		},
		"distribution": "rke2", "kubernetes_version": "1.31", "mirror": "cn",
	})
	expectStatus(t, precheck, http.StatusAccepted, "rke2 HA precheck")
	preOp, _ := precheck.body["operation"].(map[string]any)
	precheckID := str(preOp, "id")
	for _, machineToken := range []string{cp1Token, cp2Token, w1Token} {
		claim := env.request(http.MethodPost, "/api/v1/machines/infra-operations/claim", machineToken, nil)
		expectStatus(t, claim, http.StatusOK, "claim precheck")
		step, _ := claim.body["step"].(map[string]any)
		res := env.request(http.MethodPost, "/api/v1/machines/infra-operations/"+str(step, "step_id")+"/result", machineToken, map[string]any{
			"state": "succeeded", "result": map[string]any{"supported": true},
		})
		expectStatus(t, res, http.StatusOK, "report precheck")
	}

	created := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/clusters", token, map[string]any{
		"source": "created", "name": "RKE2-HA", "precheck_id": precheckID,
	})
	expectStatus(t, created, http.StatusCreated, "create rke2 HA cluster")
	cluster, _ := created.body["cluster"].(map[string]any)
	operation, _ := created.body["operation"].(map[string]any)
	if str(cluster, "distribution") != "rke2" || str(cluster, "kubernetes_version") != "1.31" {
		t.Fatalf("created HA cluster = %s", created.raw)
	}
	steps, _ := operation["steps"].([]any)
	if len(steps) != 7 {
		t.Fatalf("expected 7 steps for 2-CP + 1-worker HA cluster, got %d: %s", len(steps), created.raw)
	}
	installStep, _ := steps[0].(map[string]any)
	installParams, _ := installStep["params"].(map[string]any)
	if installParams["cluster_init"] != true || str(installParams, "distribution") != "rke2" || str(installParams, "mirror") != "cn" {
		t.Fatalf("install_control_plane params = %+v", installParams)
	}
	cp2JoinStep, _ := steps[2].(map[string]any)
	cp2JoinParams, _ := cp2JoinStep["params"].(map[string]any)
	if str(cp2JoinStep, "name") != "join_node" || str(cp2JoinParams, "role") != "control_plane" || str(cp2JoinParams, "distribution") != "rke2" {
		t.Fatalf("secondary control_plane join step = %+v", cp2JoinStep)
	}
	workerJoinStep, _ := steps[3].(map[string]any)
	workerJoinParams, _ := workerJoinStep["params"].(map[string]any)
	if str(workerJoinStep, "name") != "join_node" || str(workerJoinParams, "role") != "worker" {
		t.Fatalf("worker join step = %+v", workerJoinStep)
	}
	ingressStep, _ := steps[4].(map[string]any)
	ingressParams, _ := ingressStep["params"].(map[string]any)
	if str(ingressParams, "ingress_class") != "nginx" {
		t.Fatalf("rke2 ingress_class = %+v", ingressParams)
	}
}

func makeTestJWT(exp time.Time) string {
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`))
	payload := base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf(`{"exp":%d}`, exp.Unix())))
	return header + "." + payload + ".sig"
}

func TestClusterSharedIngressModeAndCredentialExpiry(t *testing.T) {
	env := newT11Env(t)
	token, workspaceID := env.bootstrapWorkspace("infra-shared-expiry")
	cpID, cpToken := env.enrollMachine(workspaceID, token, "shared-cp", "linux", "amd64")

	// Precheck and create a shared NodePort cluster.
	precheck := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/clusters/prechecks", token, map[string]any{
		"machines":           []any{map[string]any{"machine_id": cpID, "role": "control_plane"}},
		"distribution":       "k3s",
		"kubernetes_version": "1.30",
		"ingress_mode":       "shared",
		"ingress_http_port":  30080,
		"ingress_https_port": 30443,
	})
	expectStatus(t, precheck, http.StatusAccepted, "shared precheck")
	preOp, _ := precheck.body["operation"].(map[string]any)
	precheckID := str(preOp, "id")
	claim := env.request(http.MethodPost, "/api/v1/machines/infra-operations/claim", cpToken, nil)
	expectStatus(t, claim, http.StatusOK, "claim precheck")
	step, _ := claim.body["step"].(map[string]any)
	expectStatus(t, env.request(http.MethodPost, "/api/v1/machines/infra-operations/"+str(step, "step_id")+"/result", cpToken, map[string]any{
		"state": "succeeded", "result": map[string]any{"supported": true},
	}), http.StatusOK, "report precheck")

	created := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/clusters", token, map[string]any{
		"source": "created", "name": "shared-k3s", "precheck_id": precheckID,
	})
	expectStatus(t, created, http.StatusCreated, "create shared cluster")
	cluster, _ := created.body["cluster"].(map[string]any)
	clusterID := str(cluster, "id")
	if str(cluster, "ingress_mode") != "shared" {
		t.Fatalf("cluster ingress_mode = %s", created.raw)
	}

	fake := newFakeKube(t)
	fake.allowAllRequired()
	validExp := time.Now().UTC().Add(365 * 24 * time.Hour)
	for _, expected := range []string{"install_control_plane", "init_cluster", "install_ingress", "verify_cluster"} {
		claim := env.request(http.MethodPost, "/api/v1/machines/infra-operations/claim", cpToken, nil)
		expectStatus(t, claim, http.StatusOK, "claim "+expected)
		step, _ := claim.body["step"].(map[string]any)
		if str(step, "name") != expected {
			t.Fatalf("expected step %s, got %s", expected, str(step, "name"))
		}
		body := map[string]any{"state": "succeeded", "detail": expected + " ok"}
		switch expected {
		case "init_cluster":
			body["result"] = map[string]any{"api_server": fake.server.URL, "kube_token_expires_at": validExp.Format(time.RFC3339)}
			body["secrets"] = map[string]any{"ca_cert_pem": "ca", "kube_token": makeTestJWT(validExp), "join_token": "jt"}
		case "install_ingress":
			body["result"] = map[string]any{"ingress_class": "traefik", "ready": true, "upstream_addresses": []string{"127.0.0.1:30080", "127.0.0.1:30443"}}
		case "verify_cluster":
			body["result"] = map[string]any{"nodes": []any{map[string]any{"name": "cp-1", "ready": true}}}
		}
		expectStatus(t, env.request(http.MethodPost, "/api/v1/machines/infra-operations/"+str(step, "step_id")+"/result", cpToken, body),
			http.StatusOK, "report "+expected)
	}

	detail := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/clusters/"+clusterID, token, nil)
	expectStatus(t, detail, http.StatusOK, "cluster detail")
	got := detail.body
	if str(got, "credential_state") != "valid" || str(got, "credential_expires_at") == "" {
		t.Fatalf("credential expiry metadata missing: %s", detail.raw)
	}
	upstreams, _ := got["ingress_upstreams"].([]any)
	if len(upstreams) != 2 {
		t.Fatalf("ingress_upstreams = %s", detail.raw)
	}

	// Adopting and rotating credentials on an adopted cluster parses JWT expiry and marks expiring/expired.
	expiringAdopt := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/clusters", token, map[string]any{
		"source":     "adopted",
		"name":       "adopted-jwt",
		"api_server": fake.server.URL,
		"credential": makeTestJWT(time.Now().UTC().Add(2 * 24 * time.Hour)),
	})
	expectStatus(t, expiringAdopt, http.StatusCreated, "adopt expiring jwt cluster")
	adoptedCluster, _ := expiringAdopt.body["cluster"].(map[string]any)
	if str(adoptedCluster, "credential_state") != "expiring" {
		t.Fatalf("adopted expiring credential state = %s", expiringAdopt.raw)
	}
	rotatedExpired := env.request(http.MethodPut, "/api/v1/workspaces/"+workspaceID+"/clusters/"+str(adoptedCluster, "id")+"/credential", token, map[string]any{
		"credential": makeTestJWT(time.Now().UTC().Add(-time.Hour)),
	})
	expectStatus(t, rotatedExpired, http.StatusOK, "rotate expired jwt")
	if str(rotatedExpired.body, "credential_state") != "expired" {
		t.Fatalf("expired credential state = %s", rotatedExpired.raw)
	}
}
