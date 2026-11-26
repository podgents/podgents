package httpapi_test

import (
	"net/http"
	"testing"
)

// TestTopicListRunningFilter checks the list can narrow to topics with a claimed run and still reports its agents.
func TestTopicListRunningFilter(t *testing.T) {
	env := newT16Env(t)
	env.machineID = env.seedMachine("running-filter", env.now)
	agentID := env.seedAgent("Runner", "codex", env.machineID)

	env.seedTopic("idle", "public", "")
	runningTopic, roundID := env.seedTopic("running", "public", "")
	env.seedRun(seedRun{
		topicID: runningTopic, roundID: roundID, agentID: agentID, state: "running",
		createdAt: env.now, finishedAt: env.now,
		attempts: []seedAttempt{{
			tool: "codex", state: "running", startedAt: env.now, usage: map[string]any{"input_tokens": 1},
		}},
	})

	filtered := env.request(http.MethodGet, "/api/v1/workspaces/"+env.workspace+"/topics?running=true", env.ownerToken, nil)
	expectStatus(t, filtered, http.StatusOK, "list running topics")
	items, _ := filtered.body["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("running topics = %d, want 1 (body %s)", len(items), filtered.raw)
	}
	item, _ := items[0].(map[string]any)
	if got := str(item, "id"); got != runningTopic {
		t.Fatalf("running topic = %s, want %s", got, runningTopic)
	}
	if agents, _ := item["running_agents"].([]any); len(agents) != 1 || agents[0] != agentID {
		t.Fatalf("running_agents = %v, want [%s]", item["running_agents"], agentID)
	}

	all := env.request(http.MethodGet, "/api/v1/workspaces/"+env.workspace+"/topics", env.ownerToken, nil)
	expectStatus(t, all, http.StatusOK, "list all topics")
	if items, _ := all.body["items"].([]any); len(items) != 2 {
		t.Fatalf("all topics = %d, want 2 (body %s)", len(items), all.raw)
	}
}
