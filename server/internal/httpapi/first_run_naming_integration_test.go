package httpapi_test

import (
	"net/http"
	"strings"
	"testing"
)

// The topic is named by its first run: only the first run is asked to name it,
// and later runs see the fixed title.
func TestFirstRunOnlyNamesTheTopic(t *testing.T) {
	env := newT05EnvWithSchema(t, "podgents_first_run_naming")
	token, _ := env.registerUser("lin@example.dev", "林澈")
	created := env.request(http.MethodPost, "/api/v1/workspaces", token, map[string]any{"name": "甲空间"})
	expectStatus(t, created, http.StatusCreated, "create workspace")
	workspaceID := str(created.body, "id")
	machineID, machineToken := env.enrollMachine(token, workspaceID, 2)
	agentID := env.createRunAgent(token, workspaceID, machineID, "甲智能体")

	// No title: the server generates one from the first message, so the first run must rename it.
	topic := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics", token, map[string]any{
		"visibility": "public", "mode": "directed",
		"participants": []map[string]any{{"kind": "agent", "id": agentID}},
		"first_message": map[string]any{
			"body_format": "markdown", "body": "1. 先给话题取个名字 2. 修掉首次运行固定报的错",
			"mentions": []string{agentID},
		},
	})
	expectStatus(t, topic, http.StatusCreated, "create topic")
	topicID := str(topic.body, "id")

	first := leaseOf(t, env.claim(machineToken), "first claim")
	dynamic := str(first, "dynamic_context")
	for _, want := range []string{"这是话题的第一次运行", "ID：" + topicID, "podgents topic update " + topicID + " --title"} {
		if !strings.Contains(dynamic, want) {
			t.Fatalf("first run must be asked to name the topic, missing %q:\n%s", want, dynamic)
		}
	}

	runID, attemptID := str(first, "run_id"), str(first, "attempt_id")
	started := env.startRun(machineToken, runID, attemptID, map[string]any{
		"session_reuse": "new", "dir_reuse": "new", "dir_ref": dirRef(workspaceID, topicID, agentID),
	})
	expectStatus(t, started, http.StatusOK, "start first run")
	result := env.reportResult(machineToken, runID, map[string]any{
		"attempt_id": attemptID, "daemon_instance": "daemon-test-1", "state": "succeeded",
		"outcome": "replied", "duration_ms": 300,
		"reply": map[string]any{"body_format": "markdown", "body": "名字取好了，开始改。"},
	})
	expectStatus(t, result, http.StatusOK, "report first run")

	env.postMention(token, workspaceID, topicID, agentID, "再看下另一个报错")

	second := str(leaseOf(t, env.claim(machineToken), "second claim"), "dynamic_context")
	if strings.Contains(second, "--title") || strings.Contains(second, "第一次运行") {
		t.Fatalf("only the first run names the topic:\n%s", second)
	}
}
