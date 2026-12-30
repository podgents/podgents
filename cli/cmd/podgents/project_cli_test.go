package main

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/podgents/podgents/cli/internal/cli"
)

func TestProjectLeadAndTaskCLICommands(t *testing.T) {
	rec := &recorder{}
	rec.handler = func(req recordedRequest) (int, http.Header, string) {
		switch {
		case req.Path == "/api/v1/auth/session":
			return http.StatusOK, nil, `{"user":{"id":"u1"},"workspaces":[{"id":"ws-1","name":"w","role":"superadmin"}]}`
		case req.Method == http.MethodPost && req.Path == "/api/v1/workspaces/ws-1/projects":
			return http.StatusCreated, nil, `{"id":"p-1","key":"PAY","name":"Payments","status":"active","lead_agent_id":"a-lead","dispatch_mode":"review_before_dispatch","version":1}`
		case req.Method == http.MethodGet && req.Path == "/api/v1/workspaces/ws-1/projects/p-1":
			return http.StatusOK, nil, `{"id":"p-1","key":"PAY","name":"Payments","description":"Core","avatar":"","status":"active","version":1}`
		case req.Method == http.MethodPatch && req.Path == "/api/v1/workspaces/ws-1/projects/p-1":
			return http.StatusOK, nil, `{"id":"p-1","key":"PAY","name":"Payments","status":"paused","dispatch_mode":"autonomous","version":2}`
		case req.Method == http.MethodPost && req.Path == "/api/v1/workspaces/ws-1/projects/p-1/tasks":
			return http.StatusCreated, nil, `{"id":"t-1","key":"PAY-1","title":"Schema","status":"todo","priority":"high","version":1}`
		case req.Method == http.MethodGet && req.Path == "/api/v1/workspaces/ws-1/projects/p-1/tasks":
			return http.StatusOK, nil, `[{"id":"t-1","key":"PAY-1","title":"Schema","status":"todo","priority":"high","ready":true}]`
		case req.Method == http.MethodPatch && req.Path == "/api/v1/workspaces/ws-1/projects/p-1/tasks/t-1":
			return http.StatusOK, nil, `{"id":"t-1","key":"PAY-1","title":"Schema","status":"in_progress","version":2}`
		case req.Method == http.MethodPost && req.Path == "/api/v1/workspaces/ws-1/projects/p-1/tasks/t-1/dispatch":
			return http.StatusOK, nil, `{"id":"t-1","key":"PAY-1","status":"in_progress","topic_id":"top-1"}`
		case req.Method == http.MethodPost && req.Path == "/api/v1/workspaces/ws-1/projects/p-1/tasks/t-1/report":
			return http.StatusOK, nil, `{"id":"t-1","key":"PAY-1","status":"in_review","branch":"feat/schema"}`
		case req.Method == http.MethodPost && req.Path == "/api/v1/workspaces/ws-1/projects/p-1/tasks/dispatch-ready":
			return http.StatusOK, nil, `{"dispatched":[{"id":"t-1","key":"PAY-1"}],"skipped":[]}`
		default:
			return http.StatusNotFound, nil, `{"code":"not_found"}`
		}
	}
	srv := rec.serve(t)
	defer srv.Close()

	configPath := writeConfig(t, srv.URL, "ts_sess_test")
	dir := t.TempDir()
	briefFile := filepath.Join(dir, "brief.md")
	specFile := filepath.Join(dir, "spec.md")
	if err := os.WriteFile(briefFile, []byte("Keep migrations reversible."), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(specFile, []byte("Add invoices table."), 0o600); err != nil {
		t.Fatal(err)
	}

	runOK := func(args ...string) {
		t.Helper()
		full := append(args, "--config", configPath, "--output", "json")
		if _, stderr, code := runCapture(t, full); code != cli.ExitOK {
			t.Fatalf("%v failed (%d): %s", args, code, stderr)
		}
	}

	runOK("project", "create",
		"--name", "Payments", "--key", "PAY", "--lead", "a-lead",
		"--dispatch-mode", "review_before_dispatch", "--max-parallel", "4",
		"--brief-file", briefFile,
		"--repo", "https://github.com/acme/payments@main",
		"--repo", "git@gitlab.example.com:acme/ui.git@develop",
		"--member", "a-worker:worker", "--member", "a-rev:reviewer")

	runOK("project", "update", "p-1", "--status", "paused", "--dispatch-mode", "autonomous")

	runOK("project", "task", "create", "p-1",
		"--title", "Schema", "--spec-file", specFile, "--priority", "high",
		"--assignee", "agent:a-worker", "--reviewer", "agent:a-rev",
		"--depends-on", "t-0")

	runOK("project", "task", "list", "p-1", "--status", "todo", "--ready")
	runOK("project", "task", "update", "p-1", "t-1", "--status", "in_progress", "--branch", "feat/schema")
	runOK("project", "task", "dispatch", "p-1", "t-1", "--instruction", "Run unit tests")
	runOK("project", "task", "report", "p-1", "t-1", "--status", "in_review", "--branch", "feat/schema", "--pr-url", "https://github.com/acme/payments/pull/1", "--summary", "Done")
	runOK("project", "task", "dispatch-ready", "p-1")

	rec.mu.Lock()
	defer rec.mu.Unlock()
	var apiReqs []recordedRequest
	for _, r := range rec.requests {
		if r.Path != "/api/v1/auth/session" {
			apiReqs = append(apiReqs, r)
		}
	}
	if len(apiReqs) != 9 {
		t.Fatalf("recorded %d API requests, want 9", len(apiReqs))
	}

	createProj := apiReqs[0].Body
	if createProj["key"] != "PAY" || createProj["lead_agent_id"] != "a-lead" || createProj["brief"] != "Keep migrations reversible." {
		t.Fatalf("unexpected project create body: %#v", createProj)
	}
	repos, _ := createProj["repositories"].([]any)
	if len(repos) != 2 {
		t.Fatalf("expected 2 repos, got %#v", createProj["repositories"])
	}
	firstRepo, _ := repos[0].(map[string]any)
	secondRepo, _ := repos[1].(map[string]any)
	if firstRepo["url"] != "https://github.com/acme/payments" || firstRepo["default_branch"] != "main" {
		t.Fatalf("unexpected first repo: %#v", firstRepo)
	}
	if secondRepo["url"] != "git@gitlab.example.com:acme/ui.git" || secondRepo["default_branch"] != "develop" {
		t.Fatalf("unexpected second repo: %#v", secondRepo)
	}

	createTask := apiReqs[3].Body
	if createTask["assignee_kind"] != "agent" || createTask["assignee_id"] != "a-worker" || createTask["reviewer_id"] != "a-rev" {
		t.Fatalf("unexpected task create body: %#v", createTask)
	}

	reportBody := apiReqs[7].Body
	if reportBody["status"] != "in_review" || reportBody["result_summary"] != "Done" || reportBody["branch"] != "feat/schema" {
		t.Fatalf("unexpected report body: %#v", reportBody)
	}
}
