package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
)

// TestReleaseExecutionSurvivesClientCancellation verifies that release
// execution is not bound to the request context. Cancelling the client request
// must not leave the release deploying or targets verifying/running. The test
// blocks a Deployment write in the fake cluster, cancels the request, then lets
// server execution finish. It asserts the release succeeds and target health is
// ready.
//
// The execution itself succeeds; failure paths are covered by existing tests.
func TestReleaseExecutionSurvivesClientCancellation(t *testing.T) {
	env := newT14Env(t)
	token, workspaceID, _ := env.bootstrap("release-cancel")
	fake := newFakeKube(t)
	fake.allowAllRequired()
	fake.deploymentStarted = make(chan struct{}, 1)
	fake.deploymentGate = make(chan struct{})
	clusterID := env.adoptCluster(token, workspaceID, "c1", fake)
	environmentID := env.createEnvironment(token, workspaceID, "test", clusterID)
	appID := env.createImageApp(token, workspaceID, "checkout-api")
	versionID := env.seedVersion(workspaceID, appID, t14Digest1)
	// A release requires a saved config version with the image version; save it without deploying.
	saved := env.saveConfig(token, workspaceID, appID, environmentID, map[string]any{
		"origin": map[string]any{"config_version": 0}, "app_version_id": versionID,
		"replicas": 1, "cluster_ids": []string{clusterID}, "scope_mode": "selected",
	})
	expectStatus(t, saved, http.StatusOK, "save config")

	body, err := json.Marshal(map[string]any{
		"environment_id": environmentID, "app_version_id": versionID,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	request, err := http.NewRequestWithContext(ctx, http.MethodPost,
		env.server.URL+"/api/v1/workspaces/"+workspaceID+"/apps/"+appID+"/releases",
		bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Idempotency-Key", uuid.NewString())

	// Cancel the client request when the server starts writing the Deployment, then allow server execution to continue.
	released := make(chan struct{})
	go func() {
		defer close(released)
		select {
		case <-fake.deploymentStarted:
		case <-time.After(5 * time.Second):
			close(fake.deploymentGate)
			return
		}
		cancel()
		// Let the server observe cancellation before allowing the deployment write.
		time.Sleep(100 * time.Millisecond)
		close(fake.deploymentGate)
	}()

	if _, err := http.DefaultClient.Do(request); err == nil {
		t.Fatal("client request should fail after cancellation")
	}
	<-released

	// Execution is independent of request cancellation: the release must reach a terminal state, not stay deploying/created.
	deadline := time.Now().Add(10 * time.Second)
	state := ""
	for time.Now().Before(deadline) {
		listed := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+
			"/releases", token, nil)
		expectStatus(t, listed, http.StatusOK, "list releases")
		var items []map[string]any
		if err := json.Unmarshal(listed.raw, &items); err != nil {
			t.Fatalf("decode releases: %v", err)
		}
		if len(items) == 1 {
			state, _ = items[0]["state"].(string)
			if state == "succeeded" || state == "failed" || state == "partial" {
				break
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	if state != "succeeded" {
		t.Fatalf("release state after client cancellation = %q, want succeeded", state)
	}

	// The list is a summary without target details; read the detail by ID to verify target terminal state.
	listed := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+
		"/releases", token, nil)
	var items []map[string]any
	if err := json.Unmarshal(listed.raw, &items); err != nil || len(items) != 1 {
		t.Fatalf("releases = %d err=%v", len(items), err)
	}
	releaseID, _ := items[0]["id"].(string)
	detail := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+
		"/releases/"+releaseID, token, nil)
	expectStatus(t, detail, http.StatusOK, "release detail")
	target, ok := detail.body["targets"].([]any)
	if !ok || len(target) != 1 {
		t.Fatalf("release targets = %v", detail.body["targets"])
	}
	targetMap, _ := target[0].(map[string]any)
	if targetMap["state"] != "succeeded" || targetMap["health"] != "ready" {
		t.Fatalf("target = %v, want succeeded/ready", targetMap)
	}
}
