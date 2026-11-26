package httpapi_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/podgents/podgents/server/internal/logstore"
)

// TestAppRedesignIntegrationFlow verifies trunk_branch, versionless config save,
// unified deploy with merge conflict pause -> user resolution -> auto release,
// save-and-restart, and unified logstore queries end to end against PostgreSQL.
func TestAppRedesignIntegrationFlow(t *testing.T) {
	env := &t14Env{newAppEnv(t, "podgents_redesign_it")}

	token, workspaceID, _ := env.bootstrap("redesign")
	fake := newFakeKube(t)
	fake.allowAllRequired()
	clusterID := env.adoptCluster(token, workspaceID, "prod-c1", fake)
	environmentID := env.createEnvironment(token, workspaceID, "prod", clusterID)

	machineID, machineToken := env.enrollMachine(workspaceID, token, "builder-1")
	expectStatus(t, env.request(http.MethodPut, "/api/v1/workspaces/"+workspaceID+"/build-target", token, map[string]any{
		"strategy":    "auto",
		"machine_ids": []string{machineID},
	}), http.StatusOK, "set build target")

	// Create a Git app with explicit trunk_branch.
	appRes := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/apps", token, map[string]any{
		"name":         "checkout",
		"description":  "checkout service",
		"source":       "git",
		"trunk_branch": "main",
		"service_port": 8080,
		"git": map[string]any{
			"repository":       "https://github.com/example/checkout.git",
			"branch":           "main",
			"dockerfile_path":  "Dockerfile",
			"context_dir":      ".",
			"image_repository": "ghcr.io/example/checkout",
		},
	})
	expectStatus(t, appRes, http.StatusCreated, "create git app")
	appID := str(appRes.body, "id")
	if str(appRes.body, "trunk_branch") != "main" {
		t.Fatalf("expected trunk_branch=main, got %q", str(appRes.body, "trunk_branch"))
	}

	// Save environment config before any image version exists.
	cfgRes := env.saveConfig(token, workspaceID, appID, environmentID, map[string]any{
		"origin":   map[string]any{"config_version": 0},
		"replicas": 2,
		"env": []map[string]any{
			{"key": "LOG_LEVEL", "value_operation": "set", "value": "info"},
		},
	})
	expectStatus(t, cfgRes, http.StatusOK, "save config without app_version_id")

	// Trigger an integration deploy merging two branches into trunk.
	deployRes := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+"/deploys", token, map[string]any{
		"environment_id": environmentID,
		"mode":           "integration",
		"merge_branches": []string{"feat/a", "feat/b"},
	})
	expectStatus(t, deployRes, http.StatusAccepted, "create integration deploy")
	deployID := str(deployRes.body, "id")
	build1ID := str(deployRes.body, "build_id")
	if build1ID == "" {
		t.Fatal("expected build_id on deploy")
	}

	// Daemon claims first build and reports a merge conflict on feat/b.
	claim1 := env.request(http.MethodPost, "/api/v1/machines/app-builds/claim", machineToken, map[string]any{})
	expectStatus(t, claim1, http.StatusOK, "claim first build")
	conflictRes := env.request(http.MethodPost, "/api/v1/machines/app-builds/"+build1ID+"/result", machineToken, map[string]any{
		"state": "conflict",
		"stage": "conflict",
		"conflict": map[string]any{
			"branch":             "feat/b",
			"branch_sha":         "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
			"trunk_branch":       "main",
			"trunk_sha":          "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			"merged_branches":    []string{"feat/a"},
			"remaining_branches": []string{},
			"merge_heads": map[string]string{
				"feat/a": "1111111111111111111111111111111111111111",
				"feat/b": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
			},
			"files": []map[string]any{
				{
					"path":             "config.yaml",
					"ours":             "port: 9000\n",
					"theirs":           "port: 9090\n",
					"conflict_content": "<<<<<<< HEAD\nport: 9000\n=======\nport: 9090\n>>>>>>> feat/b\n",
				},
			},
		},
	})
	expectStatus(t, conflictRes, http.StatusOK, "report conflict result")

	// Deploy is now paused in conflict state awaiting user resolution.
	paused := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+"/deploys/"+deployID, token, nil)
	expectStatus(t, paused, http.StatusOK, "get paused deploy")
	if str(paused.body, "state") != "conflict" {
		t.Fatalf("expected deploy state=conflict, got %q", str(paused.body, "state"))
	}

	// Submitting unresolved conflict markers must be rejected.
	badResolve := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+"/deploys/"+deployID+"/resolve", token, map[string]any{
		"branch": "feat/b",
		"files":  map[string]string{"config.yaml": "<<<<<<< HEAD\nport: 9000\n=======\nport: 9090\n>>>>>>> feat/b\n"},
	})
	expectStatus(t, badResolve, http.StatusBadRequest, "reject conflict markers")

	// Submit clean resolution -> resumes deploy with a new build carrying conflict_resolutions.
	resolved := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+"/deploys/"+deployID+"/resolve", token, map[string]any{
		"branch": "feat/b",
		"files":  map[string]string{"config.yaml": "port: 9090\n"},
	})
	expectStatus(t, resolved, http.StatusAccepted, "resolve conflict and resume deploy")
	build2ID := str(resolved.body, "build_id")
	if build2ID == "" || build2ID == build1ID {
		t.Fatalf("expected a new build_id after resolution, got %q", build2ID)
	}

	// Daemon claims resumed build and reports build succeeded with commit metadata.
	claim2 := env.request(http.MethodPost, "/api/v1/machines/app-builds/claim", machineToken, map[string]any{})
	expectStatus(t, claim2, http.StatusOK, "claim resumed build")
	now := time.Now().UTC()
	doneRes := env.request(http.MethodPost, "/api/v1/machines/app-builds/"+build2ID+"/result", machineToken, map[string]any{
		"state":          "succeeded",
		"stage":          "succeeded",
		"commit_sha":     "cccccccccccccccccccccccccccccccccccccccc",
		"commit_message": "Merge branch 'feat/b' into main (resolved)",
		"commit_author":  "Alice",
		"commit_at":      now.Format(time.RFC3339),
		"image_digest":   t14Digest1,
		"architecture":   "amd64",
		"os":             "linux",
	})
	expectStatus(t, doneRes, http.StatusOK, "report resumed build succeeded")

	// Wait briefly for async release rollout to settle on fake kube.
	var finalState, releaseID string
	for i := 0; i < 40; i++ {
		check := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+"/deploys/"+deployID, token, nil)
		finalState = str(check.body, "state")
		releaseID = str(check.body, "release_id")
		if finalState == "succeeded" || finalState == "failed" {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if finalState != "succeeded" || releaseID == "" {
		t.Fatalf("expected deploy succeeded with release_id, got state=%q release_id=%q", finalState, releaseID)
	}

	// Verify Save-and-Restart updates env config and triggers a rolling release using the running version.
	restartRes := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+"/environments/"+environmentID+"/config/save-and-restart", token, map[string]any{
		"origin": map[string]any{"config_version": 1},
		"env": []map[string]any{
			{"key": "LOG_LEVEL", "value_operation": "set", "value": "debug"},
		},
	})
	expectStatus(t, restartRes, http.StatusOK, "save and restart config")

	// Verify unified logstore endpoint queries app logs stored in PostgreSQL partitions.
	if err := env.logStore.WriteBatch(context.Background(), []logstore.Entry{{
		WorkspaceID: workspaceID, TS: time.Now().UTC(), Source: "app", ResourceID: appID, EnvironmentID: environmentID,
		Scope: map[string]any{"pod": "checkout-abc", "container": "app"}, Level: "error", Message: "payment gateway rejected token",
	}}); err != nil {
		t.Fatalf("write app log: %v", err)
	}
	logsRes := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+"/environments/"+environmentID+"/logs?q=payment&level=error", token, nil)
	expectStatus(t, logsRes, http.StatusOK, "query app env logs")
	items, _ := logsRes.body["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("expected 1 matching log entry, got %d (%s)", len(items), logsRes.raw)
	}
}
