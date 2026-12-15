package httpapi_test

import (
	"net/http"
	"testing"
	"time"
)

func TestHumanGateInteractionResumesAutomation(t *testing.T) {
	e := newT07Env(t)
	token, userID := e.registerUser("gate@example.dev", "Reviewer")
	other, _ := e.registerUser("observer@example.dev", "Observer")
	ws := e.createWorkspace(token, "Release")
	e.invite(token, ws, "observer@example.dev", "member", other)
	base := "/api/v1/workspaces/" + ws
	recipe := e.request(http.MethodPost, base+"/automations", token, map[string]any{"name": "Review", "steps": []any{
		map[string]any{"kind": "human_gate", "id": "check", "gate": map[string]any{"type": "form", "title": "Target", "fields": []any{map[string]any{"type": "text", "label": "Environment", "name": "env", "required": true}}}},
		map[string]any{"kind": "condition", "condition": "gate.values.env == staging", "false_steps": []any{map[string]any{"kind": "human_gate", "gate": map[string]any{"type": "confirm", "title": "Proceed?"}}}},
	}})
	expectStatus(t, recipe, http.StatusCreated, "create")
	runs := base + "/automations/" + str(recipe.body, "id") + "/runs"
	start := e.request(http.MethodPost, runs, token, map[string]any{})
	expectStatus(t, start, http.StatusAccepted, "run")
	path := runs + "/" + str(start.body, "id")
	wait := func(status string) map[string]any {
		t.Helper()
		var detail response
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
			detail = e.request(http.MethodGet, path, token, nil)
			expectStatus(t, detail, http.StatusOK, "trace")
			if str(detail.body, "status") == status {
				return detail.body
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("want %s, got %+v", status, detail.body)
		return nil
	}
	trace := wait("waiting")
	step := trace["steps"].([]any)[0].(map[string]any)
	if step["status"] != "waiting" || step["message_id"] == nil || step["block_id"] == nil {
		t.Fatal(step)
	}
	submit := base + "/topics/" + str(trace, "topic_id") + "/messages/" + str(step, "message_id") + "/interactions/" + str(step, "block_id") + "/submit"
	payload := map[string]any{"payload": map[string]any{"values": map[string]any{"env": "staging", "extra": "ignore"}}}
	if res := e.request(http.MethodPost, submit, other, payload); res.status == http.StatusOK {
		t.Fatal("private topic was accessible")
	}
	if res := e.request(http.MethodPost, submit, token, map[string]any{"payload": map[string]any{}}); res.status == http.StatusOK {
		t.Fatal("empty form accepted")
	}
	expectStatus(t, e.request(http.MethodPost, submit, token, payload), http.StatusOK, "submit")
	expectStatus(t, e.request(http.MethodPost, submit, token, payload), http.StatusConflict, "duplicate")
	steps := wait("succeeded")["steps"].([]any)
	result := steps[0].(map[string]any)["result"].(map[string]any)
	values := result["values"].(map[string]any)
	if result["actor_id"] != userID || result["decision"] != "submitted" || values["env"] != "staging" || len(values) != 1 || len(steps) != 2 || steps[1].(map[string]any)["output"] != "true" {
		t.Fatal(steps)
	}
	expectStatus(t, e.request(http.MethodGet, path, other, nil), http.StatusNotFound, "private trace")
}
