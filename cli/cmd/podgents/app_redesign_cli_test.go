package main

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/podgents/podgents/cli/internal/cli"
	v1 "github.com/podgents/podgents/contracts/go/v1"
)

func TestAppRedesignCLIAndPermissionPoints(t *testing.T) {
	// Verify every new command has its expected permission point in commandPoints.
	wantPoints := map[string]v1.PermissionPoint{
		"app git branches":            v1.PermAppRead,
		"app git commits":             v1.PermAppRead,
		"app git compare":             v1.PermAppRead,
		"app deploy list":             v1.PermAppRead,
		"app deploy get":              v1.PermAppRead,
		"app deploy create":           v1.PermAppRelease,
		"app deploy resolve":          v1.PermAppRelease,
		"app deploy retry":            v1.PermAppRelease,
		"app deploy cancel":           v1.PermAppRelease,
		"app config get":              v1.PermAppRead,
		"app config save-and-restart": v1.PermAppRelease,
		"app instances":               v1.PermAppRead,
		"app restart":                 v1.PermAppRestart,
		"app scale":                   v1.PermAppScale,
		"app logs":                    v1.PermAppLogs,
	}
	for cmd, want := range wantPoints {
		if got := commandPoints[cmd]; got != want {
			t.Fatalf("commandPoints[%q] = %q, want %q", cmd, got, want)
		}
	}

	rec := &recorder{handler: func(req recordedRequest) (int, http.Header, string) {
		switch {
		case req.Method == http.MethodPost && strings.HasSuffix(req.Path, "/deploys"):
			return http.StatusAccepted, nil, `{"id":"dep-1","mode":"integration","state":"building"}`
		case req.Method == http.MethodPost && strings.HasSuffix(req.Path, "/deploys/dep-1/resolve"):
			return http.StatusAccepted, nil, `{"id":"dep-1","mode":"integration","state":"building"}`
		case req.Method == http.MethodGet && strings.HasSuffix(req.Path, "/environments/env-1/logs"):
			return http.StatusOK, nil, `{"items":[{"id":1,"level":"error","message":"boom"}],"has_more":false,"retention_days":7}`
		default:
			return http.StatusOK, nil, `{}`
		}
	}}
	server := rec.serve(t)
	defer server.Close()
	configPath := writeConfig(t, server.URL, "ts_sess_test")

	// Integration deploy creation.
	_, stderr, code := runCapture(t, []string{
		"app", "deploy", "create",
		"--app", "app-1", "--env", "env-1", "--mode", "integration",
		"--merge-branch", "feat/a", "--merge-branch", "feat/b", "--yes",
		"--config", configPath, "--workspace", "ws-1", "--output", "json",
	})
	if code != cli.ExitOK {
		t.Fatalf("deploy create exit=%d stderr=%s", code, stderr)
	}
	req := lastRequest(t, rec)
	if req.Body["mode"] != "integration" {
		t.Fatalf("deploy mode = %v", req.Body["mode"])
	}
	branches, _ := req.Body["merge_branches"].([]any)
	if len(branches) != 2 || branches[0] != "feat/a" || branches[1] != "feat/b" {
		t.Fatalf("merge_branches = %v", req.Body["merge_branches"])
	}

	// Conflict resolution submission.
	resFile := filepath.Join(t.TempDir(), "resolutions.json")
	if err := os.WriteFile(resFile, []byte(`{"src/a.go":"package a\n"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	_, stderr, code = runCapture(t, []string{
		"app", "deploy", "resolve", "dep-1",
		"--app", "app-1", "--branch", "feat/b", "--file", resFile, "--yes",
		"--config", configPath, "--workspace", "ws-1", "--output", "json",
	})
	if code != cli.ExitOK {
		t.Fatalf("deploy resolve exit=%d stderr=%s", code, stderr)
	}
	req = lastRequest(t, rec)
	if req.Body["branch"] != "feat/b" {
		t.Fatalf("resolve branch = %v", req.Body["branch"])
	}

	// Unified PG logs query without --pod.
	stdout, stderr, code := runCapture(t, []string{
		"app", "logs",
		"--app", "app-1", "--env", "env-1", "--level", "error", "--keyword", "boom",
		"--config", configPath, "--workspace", "ws-1", "--output", "json",
	})
	if code != cli.ExitOK {
		t.Fatalf("unified app logs exit=%d stderr=%s", code, stderr)
	}
	if !strings.Contains(stdout, `"boom"`) {
		t.Fatalf("unexpected logs output: %s", stdout)
	}
}
