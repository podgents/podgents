package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/podgents/podgents/cli/internal/cli"
)

// This file covers positional argument arity: a command never ignores arguments it
// does not consume, and the machine rename/update commands map onto their endpoints.

// errorEnvelope decodes the JSON error document written by --output json.
type errorEnvelope struct {
	Error struct {
		Code    string         `json:"code"`
		Reason  string         `json:"reason"`
		Details map[string]any `json:"details"`
	} `json:"error"`
}

// TestArgumentArityIsEnforced checks every command rejects arguments beyond its declared
// count before any request is sent, so a misplaced resource id cannot act on another target.
func TestArgumentArityIsEnforced(t *testing.T) {
	for _, spec := range commandTable() {
		if spec.Args < 0 {
			continue
		}
		args := append([]string{}, spec.Path...)
		for index := 0; index < spec.Args; index++ {
			args = append(args, "placeholder")
		}
		args = append(args, "stray")
		args = append(args, "--output", "json")
		stdout, _, code := runCapture(t, args)
		if code != cli.ExitUsage {
			t.Fatalf("%s: exit = %d, want %d", strings.Join(spec.Path, " "), code, cli.ExitUsage)
		}
		var envelope errorEnvelope
		if err := json.Unmarshal([]byte(stdout), &envelope); err != nil {
			t.Fatalf("%s: decode error: %v (%s)", strings.Join(spec.Path, " "), err, stdout)
		}
		if envelope.Error.Details["reason"] != "unexpected_argument" {
			t.Fatalf("%s: reason = %v, want unexpected_argument", strings.Join(spec.Path, " "), envelope.Error.Details["reason"])
		}
		if envelope.Error.Details["argument"] != "stray" {
			t.Fatalf("%s: argument = %v, want stray", strings.Join(spec.Path, " "), envelope.Error.Details["argument"])
		}
	}
}

// TestWorkspaceUpdateRejectsStrayID pins the case that renamed a workspace by accident:
// an id placed after the command path must not fall through to the current workspace.
func TestWorkspaceUpdateRejectsStrayID(t *testing.T) {
	rec := &recorder{handler: func(recordedRequest) (int, http.Header, string) {
		return http.StatusOK, nil, `{}`
	}}
	server := rec.serve(t)
	defer server.Close()
	configPath := writeConfig(t, server.URL, "ts_sess_test")

	stdout, _, code := runCapture(t, []string{"workspace", "update", "00000000-0000-4000-8000-000000000000",
		"--name", "renamed", "--workspace", "ws-1", "--config", configPath, "--output", "json"})
	if code != cli.ExitUsage {
		t.Fatalf("exit = %d, want %d (%s)", code, cli.ExitUsage, stdout)
	}
	if requests := rec.snapshot(); len(requests) != 0 {
		t.Fatalf("sent %d requests, want none", len(requests))
	}
}

// TestMachineRenameSendsDisplayName checks the display name is the only writable field.
func TestMachineRenameSendsDisplayName(t *testing.T) {
	rec := &recorder{handler: func(req recordedRequest) (int, http.Header, string) {
		return http.StatusOK, nil, `{"id":"m-1","name":"lab","hostname":"host-1"}`
	}}
	server := rec.serve(t)
	defer server.Close()
	configPath := writeConfig(t, server.URL, "ts_sess_test")

	stdout, stderr, code := runCapture(t, []string{"machine", "rename", "m-1", "--name", "lab",
		"--workspace", "ws-1", "--config", configPath, "--output", "json"})
	if code != cli.ExitOK {
		t.Fatalf("exit = %d stdout=%s stderr=%s", code, stdout, stderr)
	}
	request := lastRequest(t, rec)
	if request.Method != http.MethodPatch || request.Path != "/api/v1/workspaces/ws-1/machines/m-1" {
		t.Fatalf("request = %s %s", request.Method, request.Path)
	}
	if request.Body["name"] != "lab" {
		t.Fatalf("body = %v", request.Body)
	}
	if _, ok := request.Body["hostname"]; ok {
		t.Fatalf("hostname must stay read-only, body = %v", request.Body)
	}
}

// TestMachineUpdateRequiresConfirmation checks nothing is sent before --yes.
func TestMachineUpdateRequiresConfirmation(t *testing.T) {
	rec := &recorder{handler: func(recordedRequest) (int, http.Header, string) {
		return http.StatusOK, nil, `{}`
	}}
	server := rec.serve(t)
	defer server.Close()
	configPath := writeConfig(t, server.URL, "ts_sess_test")

	_, _, code := runCapture(t, []string{"machine", "update", "m-1", "--workspace", "ws-1",
		"--config", configPath, "--output", "json"})
	if code != cli.ExitUsage {
		t.Fatalf("exit = %d, want %d", code, cli.ExitUsage)
	}
	if requests := rec.snapshot(); len(requests) != 0 {
		t.Fatalf("sent %d requests, want none", len(requests))
	}
}

// TestMachineUpdateSendsTargets checks explicit targets, version and force reach the request.
func TestMachineUpdateSendsTargets(t *testing.T) {
	rec := &recorder{handler: func(req recordedRequest) (int, http.Header, string) {
		return http.StatusOK, nil, `{"operation":{"id":"op-1","state":"queued"},"targets":[]}`
	}}
	server := rec.serve(t)
	defer server.Close()
	configPath := writeConfig(t, server.URL, "ts_sess_test")

	_, stderr, code := runCapture(t, []string{"machine", "update", "m-1", "m-2", "--version", "0.1.12",
		"--force", "--yes", "--workspace", "ws-1", "--config", configPath, "--output", "json"})
	if code != cli.ExitOK {
		t.Fatalf("exit = %d stderr=%s", code, stderr)
	}
	request := lastRequest(t, rec)
	if request.Method != http.MethodPost || request.Path != "/api/v1/workspaces/ws-1/machines/updates" {
		t.Fatalf("request = %s %s", request.Method, request.Path)
	}
	ids, _ := request.Body["machine_ids"].([]any)
	if len(ids) != 2 || ids[0] != "m-1" || ids[1] != "m-2" {
		t.Fatalf("machine_ids = %v", request.Body["machine_ids"])
	}
	if request.Body["target_version"] != "0.1.12" || request.Body["force"] != true || request.Body["all"] != false {
		t.Fatalf("body = %v", request.Body)
	}
}

// TestMachineUpdateStatusAndCancel checks the operation id reaches both endpoints and cancel needs --yes.
func TestMachineUpdateStatusAndCancel(t *testing.T) {
	rec := &recorder{handler: func(req recordedRequest) (int, http.Header, string) {
		return http.StatusOK, nil, `{"id":"op-1","state":"queued"}`
	}}
	server := rec.serve(t)
	defer server.Close()
	configPath := writeConfig(t, server.URL, "ts_sess_test")

	_, stderr, code := runCapture(t, []string{"machine", "update", "status", "op-1", "--workspace", "ws-1",
		"--config", configPath, "--output", "json"})
	if code != cli.ExitOK {
		t.Fatalf("status exit = %d stderr=%s", code, stderr)
	}
	request := lastRequest(t, rec)
	if request.Method != http.MethodGet || request.Path != "/api/v1/workspaces/ws-1/machines/updates/op-1" {
		t.Fatalf("status request = %s %s", request.Method, request.Path)
	}

	before := len(rec.snapshot())
	if _, _, code := runCapture(t, []string{"machine", "update", "cancel", "op-1", "--workspace", "ws-1",
		"--config", configPath, "--output", "json"}); code != cli.ExitUsage {
		t.Fatalf("cancel without --yes exit = %d, want %d", code, cli.ExitUsage)
	}
	if after := len(rec.snapshot()); after != before {
		t.Fatalf("cancel without --yes sent %d requests", after-before)
	}

	if _, stderr, code := runCapture(t, []string{"machine", "update", "cancel", "op-1", "--yes",
		"--workspace", "ws-1", "--config", configPath, "--output", "json"}); code != cli.ExitOK {
		t.Fatalf("cancel exit = %d stderr=%s", code, stderr)
	}
	request = lastRequest(t, rec)
	if request.Method != http.MethodPost || request.Path != "/api/v1/workspaces/ws-1/machines/updates/op-1/cancel" {
		t.Fatalf("cancel request = %s %s", request.Method, request.Path)
	}
}
