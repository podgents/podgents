package main

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestBotLifecycleAndWakeupCLI verifies bot get/enable/disable/pause/resume/wake/wakeups
// map cleanly to the Bot HTTP endpoints and guard against conflicting flags.
func TestBotLifecycleAndWakeupCLI(t *testing.T) {
	rec := &recorder{handler: func(req recordedRequest) (int, http.Header, string) {
		switch {
		case req.Path == "/api/v1/auth/session":
			return http.StatusOK, nil, `{"user":{"id":"u1"},"workspaces":[{"id":"ws-1","name":"w","role":"admin"}]}`
		case req.Method == http.MethodGet && req.Path == "/api/v1/workspaces/ws-1/agents/a-1/bot":
			return http.StatusOK, nil, `{"agent_id":"a-1","enabled":false,"status":{"state":"disabled"}}`
		case req.Method == http.MethodPost && req.Path == "/api/v1/workspaces/ws-1/agents/a-1/bot/enable":
			return http.StatusOK, nil, `{"agent_id":"a-1","enabled":true,"version":1,"status":{"state":"sleeping"}}`
		case req.Method == http.MethodPatch && req.Path == "/api/v1/workspaces/ws-1/agents/a-1/bot":
			return http.StatusOK, nil, `{"agent_id":"a-1","enabled":true,"desktop_source":"pool","desktop_machine_id":"m-1","version":2,"status":{"state":"sleeping"}}`
		case req.Method == http.MethodPost && req.Path == "/api/v1/workspaces/ws-1/agents/a-1/bot/pause":
			return http.StatusOK, nil, `{"agent_id":"a-1","enabled":true,"autonomy_paused":true,"version":2}`
		case req.Method == http.MethodPost && req.Path == "/api/v1/workspaces/ws-1/agents/a-1/bot/resume":
			return http.StatusOK, nil, `{"agent_id":"a-1","enabled":true,"autonomy_paused":false,"version":3}`
		case req.Method == http.MethodPost && req.Path == "/api/v1/workspaces/ws-1/agents/a-1/bot/disable":
			return http.StatusOK, nil, `{"agent_id":"a-1","enabled":false,"version":4}`
		case req.Method == http.MethodPost && req.Path == "/api/v1/workspaces/ws-1/agents/a-1/bot/wake":
			return http.StatusAccepted, nil, `{"id":"wk-1","source":"manual_wake","status":"queued"}`
		case req.Method == http.MethodGet && req.Path == "/api/v1/workspaces/ws-1/agents/a-1/bot/wakeups":
			return http.StatusOK, nil, `[{"id":"wk-1","source":"followup","status":"silent"}]`
		}
		return http.StatusNotFound, nil, `{}`
	}}
	server := rec.serve(t)
	defer server.Close()
	configPath := writeConfig(t, server.URL, "token-1")
	base := []string{"--workspace", "ws-1", "--config", configPath, "--output", "json"}

	_, stderr, code := runCapture(t, append([]string{"bot", "get", "a-1"}, base...))
	if code != 0 {
		t.Fatalf("bot get exit=%d stderr=%s", code, stderr)
	}

	_, stderr, code = runCapture(t, append([]string{
		"bot", "enable", "a-1",
		"--slot", "cheap-slot",
		"--daily-wake-limit", "24",
		"--daily-token-budget", "500000",
		"--min-wake-interval", "120",
		"--quiet-enable", "--quiet-start", "23:00", "--quiet-end", "07:00", "--quiet-tz", "Asia/Shanghai",
		"--heartbeat-enable", "--heartbeat-interval", "30", "--heartbeat-prompt", "ping",
		"--desktop-preference", "virtual_only", "--desktop-source", "pool", "--desktop-machine", "m-1",
	}, base...))
	if code != 0 {
		t.Fatalf("bot enable exit=%d stderr=%s", code, stderr)
	}
	req := lastRequest(t, rec)
	if req.Method != http.MethodPost || req.Path != "/api/v1/workspaces/ws-1/agents/a-1/bot/enable" {
		t.Fatalf("enable req = %s %s", req.Method, req.Path)
	}
	if req.Body["wake_slot_id"] != "cheap-slot" || req.Body["daily_wake_limit"] != float64(24) ||
		req.Body["daily_token_budget"] != float64(500000) || req.Body["min_wake_interval_seconds"] != float64(120) ||
		req.Body["heartbeat_enabled"] != true || req.Body["heartbeat_interval_minutes"] != float64(30) ||
		req.Body["heartbeat_prompt"] != "ping" ||
		req.Body["desktop_preference"] != "virtual_only" || req.Body["desktop_source"] != "pool" ||
		req.Body["desktop_machine_id"] != "m-1" {
		t.Fatalf("unexpected enable body: %#v", req.Body)
	}

	// bot update sends PATCH with desktop host settings and allows clearing desktop_machine_id with "".
	_, stderr, code = runCapture(t, append([]string{
		"bot", "update", "a-1", "--desktop-source", "auto", "--desktop-machine", "", "--if-version", "1",
	}, base...))
	if code != 0 {
		t.Fatalf("bot update exit=%d stderr=%s", code, stderr)
	}
	updReq := lastRequest(t, rec)
	if updReq.Method != http.MethodPatch || updReq.Path != "/api/v1/workspaces/ws-1/agents/a-1/bot" ||
		updReq.Header.Get("If-Match") != "1" ||
		updReq.Body["desktop_source"] != "auto" || updReq.Body["desktop_machine_id"] != "" {
		t.Fatalf("unexpected update req: method=%s path=%s if-match=%q body=%#v", updReq.Method, updReq.Path, updReq.Header.Get("If-Match"), updReq.Body)
	}
	// bot update without any flag fails locally.
	if _, _, code = runCapture(t, append([]string{"bot", "update", "a-1"}, base...)); code == 0 {
		t.Fatal("expected bot update without flags to fail")
	}
	qh, _ := req.Body["quiet_hours"].(map[string]any)
	if qh["enabled"] != true || qh["start"] != "23:00" || qh["end"] != "07:00" || qh["timezone"] != "Asia/Shanghai" {
		t.Fatalf("unexpected quiet_hours: %#v", qh)
	}

	// Conflicting flags must fail locally before making a request.
	_, _, code = runCapture(t, append([]string{"bot", "enable", "a-1", "--quiet-enable", "--quiet-disable"}, base...))
	if code == 0 {
		t.Fatal("expected conflicting quiet flags to fail")
	}
	_, _, code = runCapture(t, append([]string{"bot", "enable", "a-1", "--daily-token-budget", "-5"}, base...))
	if code == 0 {
		t.Fatal("expected negative token budget to fail")
	}

	for _, action := range []string{"pause", "resume", "disable"} {
		_, stderr, code = runCapture(t, append([]string{"bot", action, "a-1", "--if-version", "2"}, base...))
		if code != 0 {
			t.Fatalf("bot %s exit=%d stderr=%s", action, code, stderr)
		}
		r := lastRequest(t, rec)
		if r.Header.Get("If-Match") != "2" {
			t.Fatalf("bot %s If-Match = %q, want %q", action, r.Header.Get("If-Match"), "2")
		}
	}

	_, stderr, code = runCapture(t, append([]string{"bot", "wake", "a-1", "--prompt", "check now", "--slot", "fast"}, base...))
	if code != 0 {
		t.Fatalf("bot wake exit=%d stderr=%s", code, stderr)
	}
	req = lastRequest(t, rec)
	if req.Body["prompt"] != "check now" || req.Body["slot_id"] != "fast" {
		t.Fatalf("wake body = %#v", req.Body)
	}

	_, stderr, code = runCapture(t, append([]string{"bot", "wakeups", "a-1", "--source", "followup", "--status", "silent"}, base...))
	if code != 0 {
		t.Fatalf("bot wakeups exit=%d stderr=%s", code, stderr)
	}
	req = lastRequest(t, rec)
	if req.Query != "source=followup&status=silent" {
		t.Fatalf("wakeups query = %q", req.Query)
	}
}

// TestBotMemoryTodoAndFollowupCLI verifies memory, todo, and followup subcommands,
// including --yes confirmation checks, --if-version forwarding, and --in/--at validation.
func TestBotMemoryTodoAndFollowupCLI(t *testing.T) {
	rec := &recorder{handler: func(req recordedRequest) (int, http.Header, string) {
		switch {
		case req.Path == "/api/v1/auth/session":
			return http.StatusOK, nil, `{"user":{"id":"u1"},"workspaces":[{"id":"ws-1","name":"w","role":"member"}]}`
		case req.Method == http.MethodGet && req.Path == "/api/v1/workspaces/ws-1/agents/a-1/bot/memory":
			return http.StatusOK, nil, `{"content":"notes","size_bytes":5,"max_bytes":32768,"version":1}`
		case req.Method == http.MethodPut && req.Path == "/api/v1/workspaces/ws-1/agents/a-1/bot/memory":
			return http.StatusOK, nil, `{"content":"replaced","size_bytes":8,"max_bytes":32768,"version":2}`
		case req.Method == http.MethodPost && req.Path == "/api/v1/workspaces/ws-1/agents/a-1/bot/memory/append":
			return http.StatusOK, nil, `{"content":"replaced\nmore","size_bytes":13,"max_bytes":32768,"version":3}`
		case req.Method == http.MethodDelete && req.Path == "/api/v1/workspaces/ws-1/agents/a-1/bot/memory":
			return http.StatusOK, nil, `{"content":"","size_bytes":0,"max_bytes":32768,"version":4}`
		case req.Method == http.MethodGet && req.Path == "/api/v1/workspaces/ws-1/agents/a-1/bot/memory/entries":
			return http.StatusOK, nil, `[{"id":"m-1","kind":"semantic","status":"active","importance":4,"pinned":true,"retention":1,"recall_count":2,"summary":"Thursday release window"}]`
		case req.Method == http.MethodPost && req.Path == "/api/v1/workspaces/ws-1/agents/a-1/bot/memory/entries":
			return http.StatusCreated, nil, `{"id":"m-2","kind":"procedural","status":"active","importance":5,"pinned":true,"retention":1,"recall_count":0,"summary":"Check Redis slowlog"}`
		case req.Method == http.MethodPost && req.Path == "/api/v1/workspaces/ws-1/agents/a-1/bot/memory/recall":
			return http.StatusOK, nil, `{"query":"release","mode":"lexical","candidate_count":1,"items":[{"entry":{"id":"m-1","kind":"semantic","summary":"Thursday release window"},"score":0.88,"relevance":0.9,"retention":1,"salience":0.8}]}`
		case req.Method == http.MethodPatch && req.Path == "/api/v1/workspaces/ws-1/agents/a-1/bot/memory/entries/m-1":
			return http.StatusOK, nil, `{"id":"m-1","kind":"semantic","status":"archived","importance":4,"pinned":false,"version":2}`
		case req.Method == http.MethodDelete && req.Path == "/api/v1/workspaces/ws-1/agents/a-1/bot/memory/entries/m-1":
			return http.StatusNoContent, nil, ``
		case req.Method == http.MethodPost && req.Path == "/api/v1/workspaces/ws-1/agents/a-1/bot/memory/consolidate":
			return http.StatusOK, nil, `{"archived_count":2,"superseded_count":1,"distilled_count":0}`
		case req.Method == http.MethodGet && req.Path == "/api/v1/workspaces/ws-1/agents/a-1/bot/todos":
			return http.StatusOK, nil, `[{"id":"t-1","status":"open","title":"watch deploy"}]`
		case req.Method == http.MethodPost && req.Path == "/api/v1/workspaces/ws-1/agents/a-1/bot/todos":
			return http.StatusCreated, nil, `{"id":"t-1","status":"open","title":"watch deploy","version":1}`
		case req.Method == http.MethodPatch && req.Path == "/api/v1/workspaces/ws-1/agents/a-1/bot/todos/t-1":
			return http.StatusOK, nil, `{"id":"t-1","status":"done","title":"watch deploy","version":2}`
		case req.Method == http.MethodDelete && req.Path == "/api/v1/workspaces/ws-1/agents/a-1/bot/todos/t-1":
			return http.StatusNoContent, nil, ``
		case req.Method == http.MethodGet && req.Path == "/api/v1/workspaces/ws-1/agents/a-1/bot/followups":
			return http.StatusOK, nil, `[{"id":"f-1","status":"scheduled","prompt":"recheck"}]`
		case req.Method == http.MethodPost && req.Path == "/api/v1/workspaces/ws-1/agents/a-1/bot/followups":
			return http.StatusCreated, nil, `{"id":"f-1","status":"scheduled","prompt":"recheck"}`
		case req.Method == http.MethodDelete && req.Path == "/api/v1/workspaces/ws-1/agents/a-1/bot/followups/f-1":
			return http.StatusOK, nil, `{"id":"f-1","status":"cancelled"}`
		}
		return http.StatusNotFound, nil, `{}`
	}}
	server := rec.serve(t)
	defer server.Close()
	configPath := writeConfig(t, server.URL, "token-1")
	base := []string{"--workspace", "ws-1", "--config", configPath, "--output", "json"}

	// Memory get/set(file)/append/clear.
	memFile := filepath.Join(t.TempDir(), "mem.md")
	if err := os.WriteFile(memFile, []byte("from-file"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, stderr, code := runCapture(t, append([]string{"bot", "memory", "get", "a-1"}, base...)); code != 0 {
		t.Fatalf("memory get exit=%d stderr=%s", code, stderr)
	}
	if _, stderr, code := runCapture(t, append([]string{"bot", "memory", "set", "a-1", "--file", memFile, "--if-version", "1"}, base...)); code != 0 {
		t.Fatalf("memory set exit=%d stderr=%s", code, stderr)
	}
	req := lastRequest(t, rec)
	if req.Body["content"] != "from-file" || req.Header.Get("If-Match") != "1" {
		t.Fatalf("memory set req body=%#v if-match=%q", req.Body, req.Header.Get("If-Match"))
	}
	if _, stderr, code := runCapture(t, append([]string{"bot", "memory", "append", "a-1", "--content", "more"}, base...)); code != 0 {
		t.Fatalf("memory append exit=%d stderr=%s", code, stderr)
	}
	if _, _, code := runCapture(t, append([]string{"bot", "memory", "clear", "a-1"}, base...)); code == 0 {
		t.Fatal("memory clear without --yes must fail")
	}
	if _, stderr, code := runCapture(t, append([]string{"bot", "memory", "clear", "a-1", "--yes", "--if-version", "3"}, base...)); code != 0 {
		t.Fatalf("memory clear exit=%d stderr=%s", code, stderr)
	}

	// Long-term memory list/remember/recall/update/forget/consolidate.
	if _, stderr, code := runCapture(t, append([]string{"bot", "memory", "list", "a-1", "--kind", "semantic", "--pinned"}, base...)); code != 0 {
		t.Fatalf("memory list exit=%d stderr=%s", code, stderr)
	}
	if q := lastRequest(t, rec).Query; !strings.Contains(q, "kind=semantic") || !strings.Contains(q, "pinned=true") {
		t.Fatalf("memory list query = %q", q)
	}
	if _, stderr, code := runCapture(t, append([]string{
		"bot", "memory", "remember", "a-1",
		"--kind", "procedural", "--summary", "Check Redis slowlog",
		"--content", "Inspect slowlog first", "--importance", "5",
		"--tag", "redis", "--tag", "oncall", "--pin",
	}, base...)); code != 0 {
		t.Fatalf("memory remember exit=%d stderr=%s", code, stderr)
	}
	remReq := lastRequest(t, rec)
	if remReq.Body["kind"] != "procedural" || remReq.Body["pinned"] != true || int(remReq.Body["importance"].(float64)) != 5 {
		t.Fatalf("memory remember body = %#v", remReq.Body)
	}
	if _, stderr, code := runCapture(t, append([]string{
		"bot", "memory", "recall", "a-1", "--query", "release", "--limit", "5", "--no-reinforce",
	}, base...)); code != 0 {
		t.Fatalf("memory recall exit=%d stderr=%s", code, stderr)
	}
	recReq := lastRequest(t, rec)
	if recReq.Body["query"] != "release" || recReq.Body["reinforce"] != false {
		t.Fatalf("memory recall body = %#v", recReq.Body)
	}
	if _, stderr, code := runCapture(t, append([]string{
		"bot", "memory", "update", "a-1", "m-1", "--unpin", "--archive", "--if-version", "1",
	}, base...)); code != 0 {
		t.Fatalf("memory update exit=%d stderr=%s", code, stderr)
	}
	updReq := lastRequest(t, rec)
	if updReq.Body["pinned"] != false || updReq.Body["status"] != "archived" || updReq.Header.Get("If-Match") != "1" {
		t.Fatalf("memory update req body=%#v if-match=%q", updReq.Body, updReq.Header.Get("If-Match"))
	}
	if _, _, code := runCapture(t, append([]string{"bot", "memory", "forget", "a-1", "m-1"}, base...)); code == 0 {
		t.Fatal("memory forget without --yes must fail")
	}
	if _, stderr, code := runCapture(t, append([]string{"bot", "memory", "forget", "a-1", "m-1", "--yes"}, base...)); code != 0 {
		t.Fatalf("memory forget exit=%d stderr=%s", code, stderr)
	}
	if _, stderr, code := runCapture(t, append([]string{"bot", "memory", "consolidate", "a-1", "--distill"}, base...)); code != 0 {
		t.Fatalf("memory consolidate exit=%d stderr=%s", code, stderr)
	}
	if lastRequest(t, rec).Body["distill"] != true {
		t.Fatalf("memory consolidate body = %#v", lastRequest(t, rec).Body)
	}

	// Todos list/add/done/remove.
	if _, stderr, code := runCapture(t, append([]string{"bot", "todo", "list", "a-1", "--status", "open"}, base...)); code != 0 {
		t.Fatalf("todo list exit=%d stderr=%s", code, stderr)
	}
	if lastRequest(t, rec).Query != "status=open" {
		t.Fatalf("todo list query = %q", lastRequest(t, rec).Query)
	}
	if _, stderr, code := runCapture(t, append([]string{
		"bot", "todo", "add", "a-1", "--title", "watch deploy", "--note", "after CI",
		"--due-at", "2026-06-01T08:00:00Z",
	}, base...)); code != 0 {
		t.Fatalf("todo add exit=%d stderr=%s", code, stderr)
	}
	if req := lastRequest(t, rec); req.Body["title"] != "watch deploy" || req.Body["note"] != "after CI" || req.Body["due_at"] != "2026-06-01T08:00:00Z" {
		t.Fatalf("todo add body = %#v", req.Body)
	}
	if _, stderr, code := runCapture(t, append([]string{"bot", "todo", "done", "a-1", "t-1", "--if-version", "1"}, base...)); code != 0 {
		t.Fatalf("todo done exit=%d stderr=%s", code, stderr)
	}
	if req := lastRequest(t, rec); req.Body["status"] != "done" || req.Header.Get("If-Match") != "1" {
		t.Fatalf("todo done body=%#v if-match=%q", req.Body, req.Header.Get("If-Match"))
	}
	if _, _, code := runCapture(t, append([]string{"bot", "todo", "remove", "a-1", "t-1"}, base...)); code == 0 {
		t.Fatal("todo remove without --yes must fail")
	}
	if _, stderr, code := runCapture(t, append([]string{"bot", "todo", "remove", "a-1", "t-1", "--yes"}, base...)); code != 0 {
		t.Fatalf("todo remove exit=%d stderr=%s", code, stderr)
	}

	// Followups list/add(--in, --at, conflicts)/cancel.
	if _, stderr, code := runCapture(t, append([]string{"bot", "followup", "list", "a-1", "--status", "scheduled"}, base...)); code != 0 {
		t.Fatalf("followup list exit=%d stderr=%s", code, stderr)
	}
	if _, _, code := runCapture(t, append([]string{"bot", "followup", "add", "a-1", "--prompt", "x", "--in", "5m", "--at", "2026-06-01T08:00:00Z"}, base...)); code == 0 {
		t.Fatal("expected --in and --at conflict to fail")
	}
	if _, _, code := runCapture(t, append([]string{"bot", "followup", "add", "a-1", "--prompt", "x"}, base...)); code == 0 {
		t.Fatal("expected missing --in/--at to fail")
	}
	if _, stderr, code := runCapture(t, append([]string{"bot", "followup", "add", "a-1", "--prompt", "recheck", "--in", "15m", "--todo", "t-1", "--slot", "cheap"}, base...)); code != 0 {
		t.Fatalf("followup add --in exit=%d stderr=%s", code, stderr)
	}
	if req := lastRequest(t, rec); req.Body["in_seconds"] != float64(900) || req.Body["todo_id"] != "t-1" || req.Body["slot_id"] != "cheap" {
		t.Fatalf("followup add --in body = %#v", req.Body)
	}
	if _, stderr, code := runCapture(t, append([]string{"bot", "followup", "add", "a-1", "--prompt", "recheck", "--at", "2026-06-01T09:00:00Z"}, base...)); code != 0 {
		t.Fatalf("followup add --at exit=%d stderr=%s", code, stderr)
	}
	if req := lastRequest(t, rec); req.Body["scheduled_at"] != "2026-06-01T09:00:00Z" {
		t.Fatalf("followup add --at body = %#v", req.Body)
	}
	if _, stderr, code := runCapture(t, append([]string{"bot", "followup", "cancel", "a-1", "f-1"}, base...)); code != 0 {
		t.Fatalf("followup cancel exit=%d stderr=%s", code, stderr)
	}
}

// TestAutomationBotFlagsAndTopicKindFilter checks the new bot routine flags on automation
// commands (including preservation during partial update) and --kind on topic list.
func TestAutomationBotFlagsAndTopicKindFilter(t *testing.T) {
	rec := &recorder{handler: func(req recordedRequest) (int, http.Header, string) {
		switch {
		case req.Path == "/api/v1/auth/session":
			return http.StatusOK, nil, `{"user":{"id":"u1"},"workspaces":[{"id":"ws-1","name":"w","role":"member"}]}`
		case req.Method == http.MethodPost && req.Path == "/api/v1/workspaces/ws-1/automations":
			return http.StatusCreated, nil, `{"id":"auto-1","name":"Morning check","version":1}`
		case req.Method == http.MethodGet && req.Path == "/api/v1/workspaces/ws-1/automations":
			return http.StatusOK, nil, `[{"id":"auto-1","name":"Morning check","bot_agent_id":"a-1"}]`
		case req.Method == http.MethodGet && req.Path == "/api/v1/workspaces/ws-1/automations/auto-1":
			return http.StatusOK, nil, `{"id":"auto-1","name":"Morning check","version":1,"enabled":true,"bot_agent_id":"a-1","target_topic_id":"top-home","slot_id":"cheap","silent_on_no_reply":true,"trigger":{"kind":"manual"},"steps":[{"id":"s1","kind":"agent","agent_id":"a-1","instruction":"check"}]}`
		case req.Method == http.MethodPut && req.Path == "/api/v1/workspaces/ws-1/automations/auto-1":
			return http.StatusOK, nil, `{"id":"auto-1","name":"Morning check v2","version":2}`
		case req.Method == http.MethodGet && req.Path == "/api/v1/workspaces/ws-1/topics":
			return http.StatusOK, nil, `{"items":[{"id":"top-home","kind":"bot_home","title":"Bot Home"}],"has_more":false}`
		}
		return http.StatusNotFound, nil, `{}`
	}}
	server := rec.serve(t)
	defer server.Close()
	configPath := writeConfig(t, server.URL, "token-1")
	base := []string{"--workspace", "ws-1", "--config", configPath, "--output", "json"}

	stepsFile := filepath.Join(t.TempDir(), "steps.json")
	if err := os.WriteFile(stepsFile, []byte(`[{"id":"s1","kind":"agent","instruction":"check"}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	_, stderr, code := runCapture(t, append([]string{
		"automation", "create",
		"--name", "Morning check",
		"--trigger", "manual",
		"--bot", "a-1",
		"--slot", "cheap",
		"--silent-on-no-reply",
		"--steps-file", stepsFile,
	}, base...))
	if code != 0 {
		t.Fatalf("automation create exit=%d stderr=%s", code, stderr)
	}
	req := lastRequest(t, rec)
	if req.Body["bot_agent_id"] != "a-1" || req.Body["slot_id"] != "cheap" || req.Body["silent_on_no_reply"] != true {
		t.Fatalf("automation create body = %#v", req.Body)
	}

	// Partial update changing only name must preserve bot fields.
	_, stderr, code = runCapture(t, append([]string{
		"automation", "update", "auto-1", "--name", "Morning check v2",
	}, base...))
	if code != 0 {
		t.Fatalf("automation update exit=%d stderr=%s", code, stderr)
	}
	req = lastRequest(t, rec)
	if req.Body["bot_agent_id"] != "a-1" || req.Body["target_topic_id"] != "top-home" ||
		req.Body["slot_id"] != "cheap" || req.Body["silent_on_no_reply"] != true {
		t.Fatalf("automation update dropped bot fields: %#v", req.Body)
	}

	// Toggling silent-on-no-reply off sends false.
	_, stderr, code = runCapture(t, append([]string{
		"automation", "update", "auto-1", "--no-silent-on-no-reply",
	}, base...))
	if code != 0 {
		t.Fatalf("automation update --no-silent-on-no-reply exit=%d stderr=%s", code, stderr)
	}
	if req := lastRequest(t, rec); req.Body["silent_on_no_reply"] != false {
		t.Fatalf("expected silent_on_no_reply=false, got %#v", req.Body["silent_on_no_reply"])
	}

	_, stderr, code = runCapture(t, append([]string{"automation", "list", "--bot", "a-1"}, base...))
	if code != 0 {
		t.Fatalf("automation list --bot exit=%d stderr=%s", code, stderr)
	}
	if q := lastRequest(t, rec).Query; q != "bot_agent_id=a-1" {
		t.Fatalf("automation list query = %q, want bot_agent_id=a-1", q)
	}

	_, stderr, code = runCapture(t, append([]string{"topic", "list", "--kind", "bot_home"}, base...))
	if code != 0 {
		t.Fatalf("topic list --kind exit=%d stderr=%s", code, stderr)
	}
	if q := lastRequest(t, rec).Query; q != "kind=bot_home" {
		t.Fatalf("topic list query = %q, want kind=bot_home", q)
	}
}

func TestBotWatcherAndWebhookCommands(t *testing.T) {
	rec := &recorder{handler: func(req recordedRequest) (int, http.Header, string) {
		switch {
		case req.Path == "/api/v1/auth/session":
			return http.StatusOK, nil, `{"user":{"id":"u1"},"workspaces":[{"id":"ws-1","name":"w","role":"admin"}]}`
		case req.Method == http.MethodGet && strings.HasSuffix(req.Path, "/bot/watchers"):
			return http.StatusOK, nil, `[{"id":"wt-1","name":"Releases","kind":"http","interval_minutes":15,"enabled":true,"skip_unchanged_count":4,"skip_filtered_count":1,"trigger_count":2}]`
		case req.Method == http.MethodPost && strings.HasSuffix(req.Path, "/bot/watchers"):
			return http.StatusCreated, nil, `{"id":"wt-1","name":"Releases","kind":"http","enabled":true,"version":1}`
		case req.Method == http.MethodPatch && strings.HasSuffix(req.Path, "/bot/watchers/wt-1"):
			return http.StatusOK, nil, `{"id":"wt-1","name":"Releases v2","kind":"http","enabled":false,"version":2}`
		case req.Method == http.MethodPost && strings.HasSuffix(req.Path, "/bot/watchers/wt-1/run"):
			return http.StatusOK, nil, `{"status":"skipped_unchanged","changed":false}`
		case req.Method == http.MethodDelete && strings.HasSuffix(req.Path, "/bot/watchers/wt-1"):
			return http.StatusNoContent, nil, ``
		case req.Method == http.MethodGet && strings.HasSuffix(req.Path, "/bot/webhooks"):
			return http.StatusOK, nil, `[{"id":"wh-1","name":"GitHub","enabled":true,"secret_version":1,"skip_filtered_count":7,"trigger_count":3}]`
		case req.Method == http.MethodPost && strings.HasSuffix(req.Path, "/bot/webhooks"):
			return http.StatusCreated, nil, `{"id":"wh-1","name":"GitHub","enabled":true,"secret_version":1,"secret":"whsec_test"}`
		case req.Method == http.MethodPatch && strings.HasSuffix(req.Path, "/bot/webhooks/wh-1"):
			return http.StatusOK, nil, `{"id":"wh-1","name":"GitHub prod","enabled":true,"version":2}`
		case req.Method == http.MethodPost && strings.HasSuffix(req.Path, "/bot/webhooks/wh-1/rotate-secret"):
			return http.StatusOK, nil, `{"id":"wh-1","secret_version":2,"secret":"whsec_rotated"}`
		case req.Method == http.MethodPost && strings.HasSuffix(req.Path, "/bot/webhooks/wh-1/test"):
			return http.StatusAccepted, nil, `{"status":"queued","signature_verified":true}`
		case req.Method == http.MethodDelete && strings.HasSuffix(req.Path, "/bot/webhooks/wh-1"):
			return http.StatusNoContent, nil, ``
		}
		return http.StatusNotFound, nil, `{}`
	}}
	srv := rec.serve(t)
	defer srv.Close()

	configPath := writeConfig(t, srv.URL, "token-1")
	base := []string{"--workspace", "ws-1", "--config", configPath, "--output", "json"}

	// Watcher list / create / update / run / delete.
	if _, stderr, code := runCapture(t, append([]string{"bot", "watcher", "list", "a-1"}, base...)); code != 0 {
		t.Fatalf("watcher list exit=%d stderr=%s", code, stderr)
	}
	if _, stderr, code := runCapture(t, append([]string{
		"bot", "watcher", "create", "a-1",
		"--name", "Releases", "--kind", "http", "--target", "https://example.com/releases.json",
		"--interval", "30", "--slot", "cheap", "--method", "GET",
		"--header", "Accept: application/json", "--header", "X-Env: prod",
		"--keyword", "critical", "--keyword", "security",
		"--field", "status=failed", "--field", "message~=timeout",
		"--prompt", "Summarize changes",
	}, base...)); code != 0 {
		t.Fatalf("watcher create exit=%d stderr=%s", code, stderr)
	}
	req := lastRequest(t, rec)
	if req.Method != http.MethodPost || req.Path != "/api/v1/workspaces/ws-1/agents/a-1/bot/watchers" {
		t.Fatalf("watcher create req = %s %s", req.Method, req.Path)
	}
	if req.Body["interval_minutes"] != float64(30) || req.Body["slot_id"] != "cheap" {
		t.Fatalf("watcher create body = %#v", req.Body)
	}
	filter, _ := req.Body["filter"].(map[string]any)
	fields, _ := filter["field_filters"].([]any)
	if len(fields) != 2 {
		t.Fatalf("expected 2 field_filters, got %#v", filter)
	}

	if _, stderr, code := runCapture(t, append([]string{
		"bot", "watcher", "update", "a-1", "wt-1", "--name", "Releases v2", "--disable", "--clear-keywords", "--if-version", "1",
	}, base...)); code != 0 {
		t.Fatalf("watcher update exit=%d stderr=%s", code, stderr)
	}
	req = lastRequest(t, rec)
	if req.Header.Get("If-Match") != "1" || req.Body["enabled"] != false {
		t.Fatalf("watcher update body=%#v if-match=%q", req.Body, req.Header.Get("If-Match"))
	}

	if _, _, code := runCapture(t, append([]string{"bot", "watcher", "update", "a-1", "wt-1", "--enable", "--disable"}, base...)); code == 0 {
		t.Fatal("expected conflicting --enable/--disable error")
	}
	if _, stderr, code := runCapture(t, append([]string{"bot", "watcher", "run", "a-1", "wt-1"}, base...)); code != 0 {
		t.Fatalf("watcher run exit=%d stderr=%s", code, stderr)
	}
	if _, _, code := runCapture(t, append([]string{"bot", "watcher", "delete", "a-1", "wt-1"}, base...)); code == 0 {
		t.Fatal("expected watcher delete without --yes to fail")
	}
	if _, stderr, code := runCapture(t, append([]string{"bot", "watcher", "delete", "a-1", "wt-1", "--yes"}, base...)); code != 0 {
		t.Fatalf("watcher delete exit=%d stderr=%s", code, stderr)
	}

	// Webhook list / create / update / rotate-secret / test / delete.
	if _, stderr, code := runCapture(t, append([]string{"bot", "webhook", "list", "a-1"}, base...)); code != 0 {
		t.Fatalf("webhook list exit=%d stderr=%s", code, stderr)
	}
	if _, stderr, code := runCapture(t, append([]string{
		"bot", "webhook", "create", "a-1",
		"--name", "GitHub", "--event", "release", "--event", "push",
		"--keyword", "hotfix", "--field", "action=published", "--field", "repo~=podgents",
		"--prompt", "Inspect webhook",
	}, base...)); code != 0 {
		t.Fatalf("webhook create exit=%d stderr=%s", code, stderr)
	}
	req = lastRequest(t, rec)
	if req.Method != http.MethodPost || req.Path != "/api/v1/workspaces/ws-1/agents/a-1/bot/webhooks" {
		t.Fatalf("webhook create req = %s %s", req.Method, req.Path)
	}
	if _, stderr, code := runCapture(t, append([]string{
		"bot", "webhook", "update", "a-1", "wh-1", "--name", "GitHub prod", "--clear-events", "--if-version", "1",
	}, base...)); code != 0 {
		t.Fatalf("webhook update exit=%d stderr=%s", code, stderr)
	}
	if _, _, code := runCapture(t, append([]string{"bot", "webhook", "rotate-secret", "a-1", "wh-1"}, base...)); code == 0 {
		t.Fatal("expected rotate-secret without --yes to fail")
	}
	if _, stderr, code := runCapture(t, append([]string{"bot", "webhook", "rotate-secret", "a-1", "wh-1", "--yes"}, base...)); code != 0 {
		t.Fatalf("webhook rotate-secret exit=%d stderr=%s", code, stderr)
	}
	if _, stderr, code := runCapture(t, append([]string{
		"bot", "webhook", "test", "a-1", "wh-1", "--event", "release", "--payload", `{"action":"published"}`,
	}, base...)); code != 0 {
		t.Fatalf("webhook test exit=%d stderr=%s", code, stderr)
	}
	if _, _, code := runCapture(t, append([]string{"bot", "webhook", "delete", "a-1", "wh-1"}, base...)); code == 0 {
		t.Fatal("expected webhook delete without --yes to fail")
	}
	if _, stderr, code := runCapture(t, append([]string{"bot", "webhook", "delete", "a-1", "wh-1", "--yes"}, base...)); code != 0 {
		t.Fatalf("webhook delete exit=%d stderr=%s", code, stderr)
	}
}

func TestBotTakeoverCommands(t *testing.T) {
	rec := &recorder{handler: func(req recordedRequest) (int, http.Header, string) {
		switch {
		case req.Method == http.MethodPost && strings.HasSuffix(req.Path, "/bot/takeovers"):
			return http.StatusCreated, nil, `{"id":"tk-1","status":"pending","reason":"2FA required","session_name":"bot-a1"}`
		case req.Method == http.MethodGet && strings.HasSuffix(req.Path, "/bot/takeovers"):
			return http.StatusOK, nil, `[{"id":"tk-1","status":"pending","reason":"2FA required","session_name":"bot-a1"}]`
		case req.Method == http.MethodPost && strings.Contains(req.Path, "/bot/takeovers/tk-1/"):
			return http.StatusOK, nil, `{"id":"tk-1","status":"completed"}`
		}
		return http.StatusNotFound, nil, `{}`
	}}
	server := rec.serve(t)
	defer server.Close()
	configPath := writeConfig(t, server.URL, "token-1")
	base := []string{"--workspace", "ws-1", "--config", configPath, "--output", "json"}

	// Omitting agent targets `self` for bot run tokens.
	if _, stderr, code := runCapture(t, append([]string{
		"bot", "takeover", "request", "--reason", "Complete SSO login", "--url", "https://sso.example.com", "--session", "bot-sso", "--expires-in", "30m",
	}, base...)); code != 0 {
		t.Fatalf("takeover request (self) exit=%d stderr=%s", code, stderr)
	}
	req := lastRequest(t, rec)
	if req.Path != "/api/v1/workspaces/ws-1/agents/self/bot/takeovers" {
		t.Fatalf("path = %s, want self takeover path", req.Path)
	}
	if req.Body["reason"] != "Complete SSO login" || req.Body["target_url"] != "https://sso.example.com" || req.Body["session_name"] != "bot-sso" || req.Body["expires_in_seconds"] != float64(1800) {
		t.Fatalf("body = %#v", req.Body)
	}

	// Explicit positional agent id works too.
	if _, stderr, code := runCapture(t, append([]string{
		"bot", "takeover", "request", "a-1", "--reason", "Solve CAPTCHA",
	}, base...)); code != 0 {
		t.Fatalf("takeover request (explicit) exit=%d stderr=%s", code, stderr)
	}
	if req := lastRequest(t, rec); req.Path != "/api/v1/workspaces/ws-1/agents/a-1/bot/takeovers" {
		t.Fatalf("explicit path = %s", req.Path)
	}

	// Missing --reason fails usage check.
	if _, _, code := runCapture(t, append([]string{"bot", "takeover", "request", "a-1"}, base...)); code == 0 {
		t.Fatal("expected missing --reason to fail")
	}

	if _, stderr, code := runCapture(t, append([]string{"bot", "takeover", "list", "a-1", "--status", "active"}, base...)); code != 0 {
		t.Fatalf("takeover list exit=%d stderr=%s", code, stderr)
	}
	if _, stderr, code := runCapture(t, append([]string{"bot", "takeover", "start", "a-1", "tk-1"}, base...)); code != 0 {
		t.Fatalf("takeover start exit=%d stderr=%s", code, stderr)
	}
	if _, stderr, code := runCapture(t, append([]string{"bot", "takeover", "release", "a-1", "tk-1"}, base...)); code != 0 {
		t.Fatalf("takeover release exit=%d stderr=%s", code, stderr)
	}
	if _, stderr, code := runCapture(t, append([]string{"bot", "takeover", "complete", "a-1", "tk-1", "--note", "Signed in"}, base...)); code != 0 {
		t.Fatalf("takeover complete exit=%d stderr=%s", code, stderr)
	}
	if req := lastRequest(t, rec); req.Body["note"] != "Signed in" || !strings.HasSuffix(req.Path, "/complete") {
		t.Fatalf("complete req = %s %#v", req.Path, req.Body)
	}
	if _, stderr, code := runCapture(t, append([]string{"bot", "takeover", "skip", "a-1", "tk-1", "--note", "Try API"}, base...)); code != 0 {
		t.Fatalf("takeover skip exit=%d stderr=%s", code, stderr)
	}
	if req := lastRequest(t, rec); req.Body["note"] != "Try API" || !strings.HasSuffix(req.Path, "/skip") {
		t.Fatalf("skip req = %s %#v", req.Path, req.Body)
	}
	if _, stderr, code := runCapture(t, append([]string{"bot", "takeover", "cancel", "tk-1"}, base...)); code != 0 {
		t.Fatalf("takeover cancel (self) exit=%d stderr=%s", code, stderr)
	}
	if req := lastRequest(t, rec); req.Path != "/api/v1/workspaces/ws-1/agents/self/bot/takeovers/tk-1/cancel" {
		t.Fatalf("cancel self path = %s", req.Path)
	}
}
