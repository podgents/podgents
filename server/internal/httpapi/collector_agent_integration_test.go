package httpapi_test

import (
	"net/http"
	"testing"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

func TestAgentCollectorPublicationRequiresGrant(t *testing.T) {
	e := newT05EnvWithSchema(t, "podgents_collector_agent_it")
	owner, _ := e.registerUser("collector-admin@example.dev", "Collector admin")
	space := e.request(http.MethodPost, "/api/v1/workspaces", owner, map[string]any{"name": "Agent collector lab"})
	expectStatus(t, space, http.StatusCreated, "create workspace")
	ws := str(space.body, "id")
	id, machineToken := e.enrollMachine(owner, ws, 2)
	base := "/api/v1/workspaces/" + ws
	agent := e.request(http.MethodPost, base+"/agents", owner, agentBody(id, "Collector agent", "public", "claude-code"))
	expectStatus(t, agent, http.StatusCreated, "create agent")
	agentID := str(agent.body, "id")
	e.createMentionTopic(owner, ws, agentID, "Collector settings", "Update interval")
	runToken := str(leaseOf(t, e.claim(machineToken), "claim"), "run_token")
	path := base + "/machines/" + id + "/collector"
	body := map[string]any{"enabled": true, "engine": "categraf", "interval_seconds": 20, "revision": 0}
	denied := e.request(http.MethodPut, path, runToken, body)
	expectCode(t, denied, string(v1.ErrElevationRequired), "missing personal grant")
	expectStatus(t, e.request(http.MethodPut, base+"/agents/"+agentID+"/permissions", owner, map[string]any{"permission_points": []string{string(v1.PermMachineCollector), string(v1.PermInfraRead)}}), http.StatusOK, "grant collector permissions")
	expectStatus(t, e.request(http.MethodPut, path, runToken, body), http.StatusOK, "publish with grant")
	expectStatus(t, e.request(http.MethodGet, path, runToken, nil), http.StatusOK, "read with grant")
}
