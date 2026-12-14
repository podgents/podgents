package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/podgents/podgents/server/internal/workflow"
)

func TestShadowRunIsScopedAndReadOnly(t *testing.T) {
	env := newT07Env(t)
	token, _ := env.registerUser("preview@example.dev", "Preview")
	workspace := env.createWorkspace(token, "Shadow")
	member, _ := env.registerUser("shadow-member@example.dev", "Viewer")
	env.invite(token, workspace, "shadow-member@example.dev", "member", member)
	base := "/api/v1/workspaces/" + workspace + "/automations"
	create := func() string {
		resp := env.request(http.MethodPost, base, token, map[string]any{"name": uuid.NewString(), "trigger": map[string]any{"kind": "manual"}, "steps": []workflow.Step{{ID: "gate", Kind: "condition", Condition: "empty"}}})
		expectStatus(t, resp, http.StatusCreated, "create automation")
		return str(resp.body, "id")
	}
	id, other, runID := create(), create(), uuid.NewString()
	ctx := context.Background()
	if _, err := env.pool.Exec(ctx, `INSERT INTO workflow_runs (id, workspace_id, workflow_id, status, trigger, definition_version, definition)
		SELECT $1, workspace_id, id, 'succeeded', 'manual', version, jsonb_build_object('steps',steps) FROM workflows WHERE id=$2`, runID, id); err != nil {
		t.Fatal(err)
	}
	if _, err := env.pool.Exec(ctx, `INSERT INTO workflow_run_steps (workspace_id,run_id,step_id,kind,status,input,output)
		VALUES ($1,$2,'gate','condition','succeeded','empty','true')`, workspace, runID); err != nil {
		t.Fatal(err)
	}
	if _, err := env.pool.Exec(ctx, `UPDATE workflows SET version=2, steps='[{"kind":"condition","id":"gate","condition":"not empty"}]' WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	counts := func() [7]int {
		var n [7]int
		for i, table := range []string{"workflow_runs", "workflow_run_steps", "topics", "topic_messages", "topic_work_items", "runs", "topic_routing_decisions"} {
			if err := env.pool.QueryRow(ctx, "SELECT count(*) FROM "+table).Scan(&n[i]); err != nil {
				t.Fatal(err)
			}
		}
		return n
	}
	before := counts()
	suffix := "/runs/" + runID + "/shadow"
	path := base + "/" + id + suffix
	expectStatus(t, env.request(http.MethodPost, path, member, map[string]any{}), http.StatusForbidden, "not manager")
	resp := env.request(http.MethodPost, path, token, map[string]any{})
	expectStatus(t, resp, http.StatusOK, "compare saved definition")
	var result workflow.ShadowResult
	if err := json.Unmarshal(resp.raw, &result); err != nil || result.FirstDivergence != 1 || result.DefinitionVersion != 1 || result.CurrentVersion != 2 || *result.After[0].Decision {
		t.Fatalf("saved comparison: %s", resp.raw)
	}
	draft := workflow.ShadowRequest{Draft: &workflow.ShadowDraft{Steps: []workflow.Step{{ID: "new", Kind: "agent", AgentID: uuid.NewString(), Instruction: "check"}}}}
	resp = env.request(http.MethodPost, path, token, draft)
	expectStatus(t, resp, http.StatusOK, "preview new task")
	if str(resp.body, "stopped") != "missing_sample" {
		t.Fatal(string(resp.raw))
	}
	draft.Draft.Steps[0].Kind = "break"
	expectStatus(t, env.request(http.MethodPost, path, token, draft), http.StatusBadRequest, "invalid draft")
	expectStatus(t, env.request(http.MethodPost, base+"/"+other+suffix, token, map[string]any{}), http.StatusNotFound, "wrong workflow")
	if after := counts(); after != before {
		t.Fatalf("shadow run changed rows: %v -> %v", before, after)
	}
	var version int
	if err := env.pool.QueryRow(ctx, "SELECT version FROM workflows WHERE id=$1", id).Scan(&version); err != nil || version != 2 {
		t.Fatal(version, err)
	}
	if _, err := env.pool.Exec(ctx, `UPDATE workflow_runs SET status='running' WHERE id=$1`, runID); err != nil {
		t.Fatal(err)
	}
	expectStatus(t, env.request(http.MethodPost, path, token, map[string]any{}), http.StatusConflict, "active run")
}
