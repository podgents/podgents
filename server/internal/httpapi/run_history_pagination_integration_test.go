package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/google/uuid"
)

func TestRunHistoryPagination(t *testing.T) {
	env := newT05EnvWithSchema(t, "podgents_history_it")
	token, _ := env.registerUser("history@podgents.test", "Chen Peng")
	ws := env.request(http.MethodPost, "/api/v1/workspaces", token, map[string]any{"name": "运行历史"})
	expectStatus(t, ws, http.StatusCreated, "workspace")
	workspaceID := str(ws.body, "id")
	machineID, machineToken := env.enrollMachine(token, workspaceID, 1)
	agents := []string{env.createRunAgent(token, workspaceID, machineID, "开发"), env.createRunAgent(token, workspaceID, machineID, "测试")}
	created := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics", token, map[string]any{
		"title": "分页记录", "mode": "directed", "visibility": "private",
		"participants":  []map[string]any{{"kind": "agent", "id": agents[0]}, {"kind": "agent", "id": agents[1]}},
		"first_message": map[string]any{"body_format": "markdown", "body": "运行记录核对"},
	})
	expectStatus(t, created, http.StatusCreated, "topic")
	topicID := str(created.body, "id")
	var runIDs []string
	for i := 0; i < 5; i++ {
		env.postMention(token, workspaceID, topicID, agents[i%2], "执行检查")
		lease := leaseOf(t, env.claim(machineToken), "claim")
		id, attempt := str(lease, "run_id"), str(lease, "attempt_id")
		expectStatus(t, env.startRun(machineToken, id, attempt, map[string]any{"session_reuse": "new", "dir_reuse": "new", "context_gap": "测试执行器重建独立目录", "dir_ref": dirRef(workspaceID, topicID, agents[i%2])}), http.StatusOK, "start")
		result := map[string]any{"attempt_id": attempt, "daemon_instance": "daemon-test-1", "state": "succeeded", "outcome": "no_reply", "result_key": uuid.NewString()}
		if i == 0 || i == 4 {
			result["outcome"] = "replied"
			result["reply"] = map[string]any{"body_format": "markdown", "body": "消息排版已核对。\n\n" + strings.Repeat("长回复验证 ", 100)}
		}
		if i == 1 {
			result["state"] = "cancelled"
			delete(result, "outcome")
		}
		if i == 2 {
			result["state"], result["failure_stage"], result["failure_reason"] = "failed", "tool", "tool_error"
			delete(result, "outcome")
		}
		expectStatus(t, env.reportResult(machineToken, id, result), http.StatusOK, "result")
		runIDs = append(runIDs, id)
	}
	// Order ties by ID so pagination neither duplicates nor skips rows.
	if _, err := env.pool.Exec(context.Background(), "UPDATE runs SET created_at = '2026-11-09T08:00:00Z' WHERE topic_id = $1", topicID); err != nil {
		t.Fatal(err)
	}
	base := "/api/v1/workspaces/" + workspaceID + "/topics/" + topicID + "/runs"
	read := func(path string) []map[string]any {
		t.Helper()
		resp := env.request(http.MethodGet, path, token, nil)
		expectStatus(t, resp, http.StatusOK, "history")
		var rows []map[string]any
		if err := json.Unmarshal(resp.raw, &rows); err != nil {
			t.Fatal(err)
		}
		return rows
	}
	seen := map[string]bool{}
	states := map[string]bool{}
	before := ""
	for page := 0; page < 4; page++ {
		path := base + "?limit=2"
		if before != "" {
			path += "&before_id=" + before
		}
		rows := read(path)
		for _, row := range rows {
			id := str(row, "id")
			if seen[id] {
				t.Fatalf("duplicate run %s", id)
			}
			seen[id], states[str(row, "state")] = true, true
			preview := str(row, "result_preview")
			if id == runIDs[0] || id == runIDs[4] {
				if !strings.HasPrefix(preview, "消息排版已核对。 长回复验证") || strings.ContainsAny(preview, "\r\n\t") || utf8.RuneCountInString(preview) > 240 {
					t.Fatalf("invalid reply preview: %s", mustJSON(row))
				}
			} else if preview != "" {
				t.Fatalf("invented preview for no-reply or unsuccessful run: %s", mustJSON(row))
			}
			if len(row["attempts"].([]any)) != 1 {
				t.Fatalf("attempt missing: %s", mustJSON(row))
			}
			before = id
		}
		if len(rows) == 0 {
			break
		}
	}
	if len(seen) != len(runIDs) || !states["succeeded"] || !states["cancelled"] || !states["failed"] {
		t.Fatalf("incomplete history: seen=%v states=%v", seen, states)
	}
	expectStatus(t, env.request(http.MethodGet, base+"?before_id=bad", token, nil), http.StatusBadRequest, "invalid cursor")
	expectStatus(t, env.request(http.MethodGet, base+"?before_id="+uuid.NewString(), token, nil), http.StatusNotFound, "missing cursor")
	env.createMentionTopic(token, workspaceID, agents[0], "另一个话题", "执行")
	otherRun := leaseOf(t, env.claim(machineToken), "other claim")
	expectStatus(t, env.request(http.MethodGet, base+"?before_id="+str(otherRun, "run_id"), token, nil), http.StatusNotFound, "cross-topic cursor")
	outsider, _ := env.registerUser("viewer@podgents.test", "Observer")
	env.invite(token, workspaceID, "viewer@podgents.test", "member", outsider)
	expectStatus(t, env.request(http.MethodGet, base+"?before_id="+runIDs[0], outsider, nil), http.StatusNotFound, "private history hidden")
	// Cross-topic associations must not leak other message bodies even with inconsistent data.
	if _, err := env.pool.Exec(context.Background(), `UPDATE runs SET result_message_id =
		(SELECT trigger_message_id FROM topic_work_items WHERE id = (SELECT work_item_id FROM runs WHERE id = $2))
		WHERE id = $1`, runIDs[0], str(otherRun, "run_id")); err != nil {
		t.Fatal(err)
	}
	for _, row := range read(base + "?limit=100") {
		if str(row, "id") == runIDs[0] && str(row, "result_preview") != "" {
			t.Fatal("cross-topic preview leaked")
		}
	}
	// Older runs remain readable through the existing detail endpoint.
	detail := env.runDetail(token, workspaceID, runIDs[0])
	if str(detail, "id") != runIDs[0] {
		t.Fatal("historical detail unavailable")
	}
}
