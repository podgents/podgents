package httpapi_test

import (
	"net/http"
	"testing"
)

// TestSubtopicStartEndpoint keeps the HTTP contract aligned with the service: a new subtopic
// has no round or work, and POST /start opens the round and queues the first work.
func TestSubtopicStartEndpoint(t *testing.T) {
	env := newT07Env(t)
	token, userID := env.registerUser("subtopic-start@example.dev", "Subtopic Start")
	workspaceID := env.createWorkspace(token, "Subtopic Start")
	machineID := env.seedT07Machine(workspaceID)
	agentID := env.createAgent(token, workspaceID, machineID, "Worker", "private", nil)

	parent := env.createTopic(token, workspaceID, t07TopicBody("Parent", "private", "directed", []string{agentID}))
	expectStatus(t, parent, http.StatusCreated, "create parent")

	created := env.request(http.MethodPost,
		"/api/v1/workspaces/"+workspaceID+"/topics/"+str(parent.body, "id")+"/subtopics", token,
		map[string]any{
			"owner":        map[string]any{"kind": "agent", "id": agentID},
			"participants": []map[string]any{{"kind": "user", "id": userID}, {"kind": "agent", "id": agentID}},
			"mode":         "free",
			"first_message": map[string]any{
				"body_format": "markdown", "body": "prepare the work",
			},
		})
	expectStatus(t, created, http.StatusCreated, "create subtopic")
	subtopicID := str(created.body, "id")
	if created.body["started_at"] != nil {
		t.Fatalf("new subtopic started_at = %v, want absent", created.body["started_at"])
	}
	if created.body["round"] != nil {
		t.Fatalf("new subtopic round = %v, want absent", created.body["round"])
	}
	if items := env.workItems(token, workspaceID, subtopicID); len(items) != 0 {
		t.Fatalf("draft work items = %d, want 0", len(items))
	}

	started := env.request(http.MethodPost,
		"/api/v1/workspaces/"+workspaceID+"/topics/"+subtopicID+"/start", token, map[string]any{})
	expectStatus(t, started, http.StatusOK, "start subtopic")
	if started.body["started_at"] == nil {
		t.Fatal("started subtopic has no started_at")
	}
	round, _ := started.body["round"].(map[string]any)
	if round == nil || str(round, "state") != "open" {
		t.Fatalf("started round = %v", started.body["round"])
	}
	items := env.workItems(token, workspaceID, subtopicID)
	if len(items) != 1 || str(items[0], "agent_id") != agentID {
		t.Fatalf("start work = %+v", items)
	}

	again := env.request(http.MethodPost,
		"/api/v1/workspaces/"+workspaceID+"/topics/"+subtopicID+"/start", token, map[string]any{})
	expectStatus(t, again, http.StatusOK, "start subtopic again")
	if items := env.workItems(token, workspaceID, subtopicID); len(items) != 1 {
		t.Fatalf("repeated start work = %d, want 1", len(items))
	}
}
