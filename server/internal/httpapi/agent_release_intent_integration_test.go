package httpapi_test

import (
	"net/http"
	"testing"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// TestAgentReleaseIntentPoint covers the only place where the point is switched by request body between the allowlist and the handler:
// POST /apps/{app_id}/releases declares only app.release.deploy in the allowlist, while rollback needs app.release.rollback.
// An agent holding only the deploy point must not roll back through the same route.
func TestAgentReleaseIntentPoint(t *testing.T) {
	env := newT14Env(t)
	adminToken, workspaceID, _ := env.bootstrap("intent")
	machineID, machineToken := env.enrollMachine(workspaceID, adminToken, "release-host")

	yes := true
	tools := env.request(http.MethodPost, "/api/v1/machines/heartbeat", machineToken, map[string]any{
		"daemon_version": "0.1.0", "daemon_state": "online", "capacity": 1,
		"tools": []any{map[string]any{
			"tool": "claude-code", "installed": true, "version": "2.1.0",
			"authenticated": yes, "version_supported": yes,
			"capabilities": []any{
				map[string]any{"name": "append_input", "status": "supported"},
				map[string]any{"name": "resume_session", "status": "supported"},
				map[string]any{"name": "tool_events", "status": "supported"},
				map[string]any{"name": "usage_report", "status": "supported"},
				map[string]any{"name": "model_select", "status": "supported"},
				map[string]any{"name": "mcp", "status": "supported"},
				map[string]any{"name": "skills", "status": "supported"},
			},
		}},
	})
	expectStatus(t, tools, http.StatusOK, "report machine tools")

	created := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/agents", adminToken,
		agentBody(machineID, "发布助手", "public", "claude-code"))
	expectStatus(t, created, http.StatusCreated, "create agent")
	agentID := str(created.body, "id")
	// Grant only the rollback point: deploy and rollback share one route and switch points by intent,
	// so the two directions below show which point the route actually uses.
	granted := env.request(http.MethodPut,
		"/api/v1/workspaces/"+workspaceID+"/agents/"+agentID+"/permissions", adminToken,
		map[string]any{"permission_points": []string{string(v1.PermAppRollback)}})
	expectStatus(t, granted, http.StatusOK, "grant rollback point")
	appID := env.createImageApp(adminToken, workspaceID, "checkout")

	mention := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics", adminToken,
		map[string]any{
			"title": "回滚检查", "visibility": "public", "mode": "directed",
			"participants": []any{map[string]any{"kind": "agent", "id": agentID}},
			"first_message": map[string]any{
				"body_format": "markdown", "body": "按需发布", "mentions": []string{agentID},
			},
		})
	expectStatus(t, mention, http.StatusCreated, "create mention topic")
	claim := env.request(http.MethodPost, "/api/v1/machines/runs/claim", machineToken,
		map[string]any{"daemon_instance": "daemon-test-1"})
	expectStatus(t, claim, http.StatusOK, "claim run")
	runToken := str(leaseOf(t, claim.body, "claim"), "run_token")
	if runToken == "" {
		t.Fatal("claim must hand out a run token")
	}

	releasesPath := "/api/v1/workspaces/" + workspaceID + "/apps/" + appID + "/releases"
	rollback := env.request(http.MethodPost, releasesPath, runToken, map[string]any{
		"intent": "rollback", "rollback_of_release_id": "3f1c2d4e-0000-4000-8000-000000000001",
	})
	// Rollback passes on the rollback point: the route does switch intent=rollback to that point.
	if rollback.status == http.StatusForbidden || errorDetail(rollback, "reason") == "permission point is not granted to this user for the agent" {
		t.Fatalf("rollback intent must use the rollback point (body: %s)", rollback.raw)
	}

	// A deploy intent from the same agent needs the deploy point: it asks for approval without it
	// and is not passed on the rollback grant.
	deploy := env.request(http.MethodPost, releasesPath, runToken, map[string]any{
		"intent": "deploy", "environment_id": "3f1c2d4e-0000-4000-8000-000000000002",
	})
	expectCode(t, deploy, string(v1.ErrElevationRequired), "deploy without release point")
	if operationID := errorDetail(deploy, "operation_id"); operationID == "" {
		t.Fatalf("deploy must create an elevation request (body: %s)", deploy.raw)
	}
}
