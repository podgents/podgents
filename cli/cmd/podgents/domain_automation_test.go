package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestAutomationCommandsMapRecipeJSON checks the automation commands keep the server contract:
// the recipe file is sent verbatim, and run/list target the existing automation endpoints.
func TestAutomationCommandsMapRecipeJSON(t *testing.T) {
	rec := &recorder{handler: func(req recordedRequest) (int, http.Header, string) {
		switch {
		case req.Path == "/api/v1/auth/session":
			return http.StatusOK, nil, `{"user":{"id":"u1"},"workspaces":[{"id":"ws-1","name":"w","role":"member"}]}`
		case req.Method == http.MethodPost && req.Path == "/api/v1/workspaces/ws-1/automations":
			return http.StatusCreated, nil, `{"id":"auto-1","name":"Runtime watch","version":1}`
		case req.Method == http.MethodGet && req.Path == "/api/v1/workspaces/ws-1/automations":
			return http.StatusOK, nil, `[{"id":"auto-1","name":"Runtime watch","enabled":true}]`
		case req.Method == http.MethodPost && req.Path == "/api/v1/workspaces/ws-1/automations/auto-1/runs":
			return http.StatusAccepted, nil, `{"id":"run-1","status":"queued"}`
		}
		return http.StatusNotFound, nil, `{}`
	}}
	server := rec.serve(t)
	defer server.Close()
	configPath := writeConfig(t, server.URL, "token-1")

	recipe := map[string]any{
		"name": "Runtime watch",
		"trigger": map[string]any{
			"kind": "schedule", "mode": "cron", "cron": "0 9 * * 1", "timezone": "Asia/Shanghai",
		},
		"steps": []any{
			map[string]any{"id": "check", "kind": "agent", "agent_id": "a-1", "instruction": "check the runtimes"},
		},
	}
	payload, err := json.Marshal(recipe)
	if err != nil {
		t.Fatal(err)
	}
	recipePath := filepath.Join(t.TempDir(), "recipe.json")
	if err := os.WriteFile(recipePath, payload, 0o600); err != nil {
		t.Fatal(err)
	}

	_, stderr, code := runCapture(t, []string{"automation", "create", "--file", recipePath,
		"--workspace", "ws-1", "--config", configPath, "--output", "json"})
	if code != 0 {
		t.Fatalf("create exit = %d stderr=%s", code, stderr)
	}
	request := lastRequest(t, rec)
	if request.Method != http.MethodPost || request.Path != "/api/v1/workspaces/ws-1/automations" {
		t.Fatalf("create request = %s %s", request.Method, request.Path)
	}
	if request.Body["name"] != "Runtime watch" {
		t.Fatalf("recipe body = %#v", request.Body)
	}
	steps, _ := request.Body["steps"].([]any)
	if len(steps) != 1 {
		t.Fatalf("steps = %#v", request.Body["steps"])
	}

	_, stderr, code = runCapture(t, []string{"automation", "run", "auto-1",
		"--workspace", "ws-1", "--config", configPath, "--output", "json"})
	if code != 0 {
		t.Fatalf("run exit = %d stderr=%s", code, stderr)
	}
	request = lastRequest(t, rec)
	if request.Method != http.MethodPost || request.Path != "/api/v1/workspaces/ws-1/automations/auto-1/runs" {
		t.Fatalf("run request = %s %s", request.Method, request.Path)
	}

	_, stderr, code = runCapture(t, []string{"automation", "list", "--group", "grp-1",
		"--workspace", "ws-1", "--config", configPath, "--output", "json"})
	if code != 0 {
		t.Fatalf("list exit = %d stderr=%s", code, stderr)
	}
	request = lastRequest(t, rec)
	if request.Query != "work_group_id=grp-1" {
		t.Fatalf("list query = %q", request.Query)
	}
}

// TestAutomationReadWriteSurface checks the remaining recipe commands map to the existing endpoints:
// single recipe read, whole replacement with an If-Match version, deletion and run history.
func TestAutomationReadWriteSurface(t *testing.T) {
	rec := &recorder{handler: func(req recordedRequest) (int, http.Header, string) {
		switch {
		case req.Path == "/api/v1/auth/session":
			return http.StatusOK, nil, `{"user":{"id":"u1"},"workspaces":[{"id":"ws-1","name":"w","role":"member"}]}`
		case req.Method == http.MethodGet && req.Path == "/api/v1/workspaces/ws-1/automations/auto-1":
			return http.StatusOK, nil, `{"id":"auto-1","name":"Runtime watch","version":1}`
		case req.Method == http.MethodPut && req.Path == "/api/v1/workspaces/ws-1/automations/auto-1":
			return http.StatusOK, nil, `{"id":"auto-1","name":"Runtime watch v2","version":2}`
		case req.Method == http.MethodDelete && req.Path == "/api/v1/workspaces/ws-1/automations/auto-1":
			return http.StatusNoContent, nil, ``
		case req.Method == http.MethodGet && req.Path == "/api/v1/workspaces/ws-1/automations/auto-1/runs":
			return http.StatusOK, nil, `[{"id":"run-1","status":"succeeded","trigger":"schedule"}]`
		}
		return http.StatusNotFound, nil, `{}`
	}}
	server := rec.serve(t)
	defer server.Close()
	configPath := writeConfig(t, server.URL, "token-1")

	recipePath := filepath.Join(t.TempDir(), "recipe.json")
	if err := os.WriteFile(recipePath, []byte(`{"name":"Runtime watch v2","trigger":{"kind":"manual"},"steps":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}

	_, stderr, code := runCapture(t, []string{"automation", "get", "auto-1",
		"--workspace", "ws-1", "--config", configPath, "--output", "json"})
	if code != 0 {
		t.Fatalf("get exit = %d stderr=%s", code, stderr)
	}
	if request := lastRequest(t, rec); request.Method != http.MethodGet ||
		request.Path != "/api/v1/workspaces/ws-1/automations/auto-1" {
		t.Fatalf("get request = %s %s", request.Method, request.Path)
	}

	_, stderr, code = runCapture(t, []string{"automation", "update", "auto-1", "--file", recipePath,
		"--if-version", "1", "--workspace", "ws-1", "--config", configPath, "--output", "json"})
	if code != 0 {
		t.Fatalf("update exit = %d stderr=%s", code, stderr)
	}
	request := lastRequest(t, rec)
	if request.Method != http.MethodPut || request.Path != "/api/v1/workspaces/ws-1/automations/auto-1" {
		t.Fatalf("update request = %s %s", request.Method, request.Path)
	}
	if request.Header.Get("If-Match") != "1" {
		t.Fatalf("update If-Match = %q", request.Header.Get("If-Match"))
	}
	if request.Body["name"] != "Runtime watch v2" {
		t.Fatalf("update body = %#v", request.Body)
	}

	_, _, code = runCapture(t, []string{"automation", "delete", "auto-1",
		"--workspace", "ws-1", "--config", configPath, "--output", "json"})
	if code == 0 {
		t.Fatal("delete without --yes must fail")
	}
	_, stderr, code = runCapture(t, []string{"automation", "delete", "auto-1", "--yes",
		"--workspace", "ws-1", "--config", configPath, "--output", "json"})
	if code != 0 {
		t.Fatalf("delete exit = %d stderr=%s", code, stderr)
	}
	if request := lastRequest(t, rec); request.Method != http.MethodDelete ||
		request.Path != "/api/v1/workspaces/ws-1/automations/auto-1" {
		t.Fatalf("delete request = %s %s", request.Method, request.Path)
	}

	_, stderr, code = runCapture(t, []string{"automation", "runs", "auto-1",
		"--workspace", "ws-1", "--config", configPath, "--output", "json"})
	if code != 0 {
		t.Fatalf("runs exit = %d stderr=%s", code, stderr)
	}
	if request := lastRequest(t, rec); request.Method != http.MethodGet ||
		request.Path != "/api/v1/workspaces/ws-1/automations/auto-1/runs" {
		t.Fatalf("runs request = %s %s", request.Method, request.Path)
	}
}

// recipeServer answers one automation read and accepts any replacement, recording every request.
func recipeServer(t *testing.T, recipe string) (*recorder, string) {
	t.Helper()
	rec := &recorder{handler: func(req recordedRequest) (int, http.Header, string) {
		switch {
		case req.Path == "/api/v1/auth/session":
			return http.StatusOK, nil, `{"user":{"id":"u1"},"workspaces":[{"id":"ws-1","name":"w","role":"member"}]}`
		case req.Method == http.MethodGet && req.Path == "/api/v1/workspaces/ws-1/automations/auto-1":
			return http.StatusOK, nil, recipe
		case req.Method == http.MethodPut && req.Path == "/api/v1/workspaces/ws-1/automations/auto-1":
			return http.StatusOK, nil, `{"id":"auto-1","version":4}`
		case req.Method == http.MethodPost && req.Path == "/api/v1/workspaces/ws-1/automations":
			return http.StatusCreated, nil, `{"id":"auto-1","version":1}`
		}
		return http.StatusNotFound, nil, `{}`
	}}
	server := rec.serve(t)
	t.Cleanup(server.Close)
	return rec, writeConfig(t, server.URL, "token-1")
}

const storedRecipe = `{"id":"auto-1","name":"Runtime watch","description":"weekly","icon":"compass",
"color":"sky","enabled":true,"hide_topic":false,"version":3,
"trigger":{"kind":"schedule","mode":"cron","cron":"0 9 * * 1","timezone":"Asia/Shanghai"},
"steps":[{"id":"check","kind":"agent","agent_id":"a-1","instruction":"check the runtimes"}]}`

// TestAutomationFieldUpdateKeepsUnmentionedFields checks a field-level update reads the stored
// recipe first and sends the changed fields with everything else intact.
func TestAutomationFieldUpdateKeepsUnmentionedFields(t *testing.T) {
	rec, configPath := recipeServer(t, storedRecipe)

	_, stderr, code := runCapture(t, []string{"automation", "update", "auto-1",
		"--name", "Runtime watch v2", "--disable", "--description", "nightly",
		"--workspace", "ws-1", "--config", configPath, "--output", "json"})
	if code != 0 {
		t.Fatalf("update exit = %d stderr=%s", code, stderr)
	}
	requests := rec.snapshot()
	read := requests[len(requests)-2]
	if read.Method != http.MethodGet || read.Path != "/api/v1/workspaces/ws-1/automations/auto-1" {
		t.Fatalf("update must read the current recipe first, got %s %s", read.Method, read.Path)
	}
	body := lastRequest(t, rec).Body
	if lastRequest(t, rec).Header.Get("If-Match") != "3" {
		t.Fatalf("merge must send the version it read: %q", lastRequest(t, rec).Header.Get("If-Match"))
	}
	if body["name"] != "Runtime watch v2" || body["description"] != "nightly" {
		t.Fatalf("changed fields missing: %#v", body)
	}
	if body["enabled"] != false {
		t.Fatalf("--disable must pause the recipe: %#v", body["enabled"])
	}
	if body["icon"] != "compass" || body["color"] != "sky" || body["hide_topic"] != false {
		t.Fatalf("appearance and topic setting must be kept: %#v", body)
	}
	trigger, _ := body["trigger"].(map[string]any)
	if trigger["kind"] != "schedule" || trigger["mode"] != "cron" || trigger["cron"] != "0 9 * * 1" {
		t.Fatalf("trigger must be kept: %#v", body["trigger"])
	}
	steps, _ := body["steps"].([]any)
	if len(steps) != 1 {
		t.Fatalf("steps must be kept: %#v", body["steps"])
	}
}

func TestAutomationHumanGateStepsFile(t *testing.T) {
	rec, config := recipeServer(t, storedRecipe)
	path := filepath.Join(t.TempDir(), "steps.json")
	data := []byte(`[{"kind":"human_gate","gate":{"type":"confirm","title":"Ship?","respondent":"owner"}},{"kind":"condition","condition":"gate.approved"}]`)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	_, stderr, code := runCapture(t, []string{"automation", "update", "auto-1", "--steps-file", path, "--workspace", "ws-1", "--config", config, "--output", "json"})
	if code != 0 {
		t.Fatal(stderr)
	}
	steps := lastRequest(t, rec).Body["steps"].([]any)
	gate := steps[0].(map[string]any)
	if gate["kind"] != "human_gate" || gate["gate"].(map[string]any)["respondent"] != "owner" || steps[1].(map[string]any)["condition"] != "gate.approved" {
		t.Fatal(steps)
	}
}

// TestAutomationFieldUpdateChangesTriggerAndSteps checks the schedule flags switch the trigger mode
// and that a step file replaces only the step tree.
func TestAutomationFieldUpdateChangesTriggerAndSteps(t *testing.T) {
	rec, configPath := recipeServer(t, storedRecipe)
	stepsPath := filepath.Join(t.TempDir(), "steps.json")
	if err := os.WriteFile(stepsPath, []byte(`[{"id":"digest","kind":"agent","agent_id":"a-2","instruction":"summarize"}]`), 0o600); err != nil {
		t.Fatal(err)
	}

	_, stderr, code := runCapture(t, []string{"automation", "update", "auto-1",
		"--interval-minutes", "30", "--steps-file", stepsPath,
		"--workspace", "ws-1", "--config", configPath, "--output", "json"})
	if code != 0 {
		t.Fatalf("update exit = %d stderr=%s", code, stderr)
	}
	body := lastRequest(t, rec).Body
	trigger, _ := body["trigger"].(map[string]any)
	if trigger["kind"] != "schedule" || trigger["mode"] != "interval" || trigger["interval_minutes"] != float64(30) {
		t.Fatalf("interval flag must switch the trigger mode: %#v", body["trigger"])
	}
	if trigger["timezone"] != "Asia/Shanghai" {
		t.Fatalf("timezone must be kept: %#v", body["trigger"])
	}
	steps, _ := body["steps"].([]any)
	if len(steps) != 1 {
		t.Fatalf("steps = %#v", body["steps"])
	}
	step, _ := steps[0].(map[string]any)
	if step["id"] != "digest" || step["agent_id"] != "a-2" {
		t.Fatalf("step file must replace the tree: %#v", steps)
	}
	if body["name"] != "Runtime watch" {
		t.Fatalf("name must be kept: %#v", body["name"])
	}
}

// TestAutomationUpdateRejectsAmbiguousFlags checks conflicting or empty updates fail before any write.
func TestAutomationUpdateRejectsAmbiguousFlags(t *testing.T) {
	cases := map[string][]string{
		"file and field":     {"--file", "recipe.json", "--name", "x"},
		"enable and disable": {"--enable", "--disable"},
		"hide and show":      {"--hide-topic", "--show-topic"},
		"nothing to change":  {},
	}
	for name, flags := range cases {
		t.Run(name, func(t *testing.T) {
			rec, configPath := recipeServer(t, storedRecipe)
			args := append([]string{"automation", "update", "auto-1"}, flags...)
			args = append(args, "--workspace", "ws-1", "--config", configPath, "--output", "json")
			_, _, code := runCapture(t, args)
			if code == 0 {
				t.Fatal("ambiguous update must fail")
			}
			for _, request := range rec.snapshot() {
				if request.Method == http.MethodPut {
					t.Fatalf("no replacement may be sent: %#v", request)
				}
			}
		})
	}
}

// TestAutomationFieldUpdateKeepsExplicitVersion checks an explicit --if-version wins over the version
// the merge read.
func TestAutomationFieldUpdateKeepsExplicitVersion(t *testing.T) {
	rec, configPath := recipeServer(t, storedRecipe)
	_, stderr, code := runCapture(t, []string{"automation", "update", "auto-1", "--name", "Renamed",
		"--if-version", "9", "--workspace", "ws-1", "--config", configPath, "--output", "json"})
	if code != 0 {
		t.Fatalf("update exit = %d stderr=%s", code, stderr)
	}
	if got := lastRequest(t, rec).Header.Get("If-Match"); got != "9" {
		t.Fatalf("If-Match = %q, want the explicit version", got)
	}
}

// TestAutomationUpdateRejectsExpiredOneOffTrigger checks a merge that leaves an already passed
// one-off schedule alone fails locally with a hint instead of a trigger error from the server.
func TestAutomationUpdateRejectsExpiredOneOffTrigger(t *testing.T) {
	recipe := `{"id":"auto-1","name":"One shot","icon":"sparkles","color":"terra","enabled":true,
"hide_topic":false,"version":5,"trigger":{"kind":"schedule","mode":"at","at":"2020-01-01T00:00:00Z","timezone":"UTC"},
"steps":[{"id":"check","kind":"agent","agent_id":"a-1","instruction":"check"}]}`
	rec, configPath := recipeServer(t, recipe)

	stdout, stderr, code := runCapture(t, []string{"automation", "update", "auto-1", "--name", "Renamed",
		"--workspace", "ws-1", "--config", configPath, "--output", "json"})
	if code == 0 {
		t.Fatal("expired one-off trigger must not be merged silently")
	}
	if !strings.Contains(stdout+stderr, "pass --at with a future time") {
		t.Fatalf("output = %s%s, want the --at hint", stdout, stderr)
	}
	for _, request := range rec.snapshot() {
		if request.Method == http.MethodPut {
			t.Fatalf("no replacement may be sent: %#v", request)
		}
	}

	// Supplying a new time is the documented way out.
	_, stderr, code = runCapture(t, []string{"automation", "update", "auto-1",
		"--at", "2099-01-01T00:00:00Z", "--workspace", "ws-1", "--config", configPath, "--output", "json"})
	if code != 0 {
		t.Fatalf("update with a future time exit = %d stderr=%s", code, stderr)
	}
	trigger, _ := lastRequest(t, rec).Body["trigger"].(map[string]any)
	if trigger["mode"] != "at" || trigger["at"] != "2099-01-01T00:00:00Z" {
		t.Fatalf("trigger = %#v", trigger)
	}
}

// TestAutomationCreateFromFlags checks a draft built from flags gets the server defaults and is sent
// to the create endpoint; a missing name fails before any request.
func TestAutomationCreateFromFlags(t *testing.T) {
	rec, configPath := recipeServer(t, storedRecipe)
	stepsPath := filepath.Join(t.TempDir(), "steps.json")
	if err := os.WriteFile(stepsPath, []byte(`[{"id":"check","kind":"agent","agent_id":"a-1","instruction":"check"}]`), 0o600); err != nil {
		t.Fatal(err)
	}

	stdout, stderr, code := runCapture(t, []string{"automation", "create", "--name", "Runtime watch",
		"--cron", "0 9 * * 1", "--steps-file", stepsPath,
		"--workspace", "ws-1", "--config", configPath, "--output", "json"})
	if code != 0 {
		t.Fatalf("create exit = %d stderr=%s", code, stderr)
	}
	request := lastRequest(t, rec)
	if request.Method != http.MethodPost {
		t.Fatalf("create request = %s %s", request.Method, request.Path)
	}
	body := request.Body
	if body["name"] != "Runtime watch" || body["icon"] != "sparkles" || body["color"] != "terra" {
		t.Fatalf("name and defaults = %#v", body)
	}
	if body["enabled"] != true || body["hide_topic"] != false || body["work_group_id"] != "" {
		t.Fatalf("draft defaults = %#v", body)
	}
	trigger, _ := body["trigger"].(map[string]any)
	if trigger["kind"] != "schedule" || trigger["mode"] != "cron" || trigger["cron"] != "0 9 * * 1" {
		t.Fatalf("trigger = %#v", trigger)
	}
	if steps, _ := body["steps"].([]any); len(steps) != 1 {
		t.Fatalf("steps = %#v", body["steps"])
	}

	stdout, stderr, code = runCapture(t, []string{"automation", "create", "--description", "no name",
		"--workspace", "ws-1", "--config", configPath, "--output", "json"})
	if code == 0 {
		t.Fatal("create without --file or --name must fail")
	}
	if !strings.Contains(stdout+stderr, `"--file/--name"`) && !strings.Contains(stdout+stderr, "--file/--name") {
		t.Fatalf("output = %s%s", stdout, stderr)
	}
}
