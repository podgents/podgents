package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/podgents/podgents/cli/internal/cli"
	"github.com/podgents/podgents/daemon/desktopgate"
)

func TestDesktopForegroundCommands(t *testing.T) {
	var lastAcquire desktopgate.AcquireRequest
	var lastRelease desktopgate.ReleaseRequest
	denyNext := false

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/foreground/acquire":
			_ = json.NewDecoder(r.Body).Decode(&lastAcquire)
			if denyNext {
				w.WriteHeader(http.StatusForbidden)
				_ = json.NewEncoder(w).Encode(desktopgate.AcquireResponse{
					OK:      false,
					Status:  "denied",
					Code:    "FOREGROUND_DENIED",
					Message: "declined",
				})
				return
			}
			_ = json.NewEncoder(w).Encode(desktopgate.AcquireResponse{
				OK:          true,
				Status:      "approved",
				LeaseID:     "fgl-99",
				TargetApp:   lastAcquire.App,
				PreviousApp: "Code",
				Focused:     true,
			})
		case "/v1/foreground/release":
			_ = json.NewDecoder(r.Body).Decode(&lastRelease)
			_ = json.NewEncoder(w).Encode(desktopgate.ReleaseResponse{
				OK:          true,
				Status:      "released",
				Restored:    true,
				PreviousApp: "Code",
			})
		case "/v1/foreground/status":
			_ = json.NewEncoder(w).Encode(desktopgate.StatusResponse{
				OK:              true,
				RequireApproval: true,
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	envMap := map[string]string{
		desktopgate.EnvURL:        srv.URL,
		desktopgate.EnvToken:      "test-token",
		desktopgate.EnvOwner:      "run-abc",
		desktopgate.EnvAgentID:    "agent-1",
		desktopgate.EnvAgentName:  "OpsBot",
		desktopgate.EnvTopicID:    "topic-1",
		desktopgate.EnvTopicTitle: "Deploy check",
	}
	runWithEnv := func(args []string) (string, string, int) {
		t.Helper()
		var stdout, stderr bytes.Buffer
		code := runWithIO(args, strings.NewReader(""), &stdout, &stderr, func(k string) string { return envMap[k] })
		return stdout.String(), stderr.String(), code
	}

	stdout, stderr, code := runWithEnv([]string{
		"desktop", "foreground", "request", "--app", "Notes", "--reason", "Export PDF", "--output", "json",
	})
	if code != cli.ExitOK {
		t.Fatalf("request exit=%d stdout=%s stderr=%s", code, stdout, stderr)
	}
	if lastAcquire.App != "Notes" || lastAcquire.Reason != "Export PDF" || lastAcquire.OwnerID != "run-abc" ||
		lastAcquire.AgentID != "agent-1" || lastAcquire.AgentName != "OpsBot" ||
		lastAcquire.TopicID != "topic-1" || lastAcquire.TopicTitle != "Deploy check" {
		t.Fatalf("unexpected acquire payload: %+v", lastAcquire)
	}

	denyNext = true
	stdout, _, code = runWithEnv([]string{
		"desktop", "foreground", "request", "--app", "Mail", "--output", "json",
	})
	if code != cli.ExitRejected {
		t.Fatalf("denied exit=%d, want %d (stdout=%s)", code, cli.ExitRejected, stdout)
	}

	stdout, stderr, code = runWithEnv([]string{
		"desktop", "foreground", "release", "--lease", "fgl-99", "--output", "json",
	})
	if code != cli.ExitOK {
		t.Fatalf("release exit=%d stdout=%s stderr=%s", code, stdout, stderr)
	}
	if lastRelease.LeaseID != "fgl-99" || lastRelease.Restore == nil || !*lastRelease.Restore {
		t.Fatalf("unexpected release payload: %+v", lastRelease)
	}

	stdout, stderr, code = runWithEnv([]string{"desktop", "foreground", "status", "--output", "json"})
	if code != cli.ExitOK {
		t.Fatalf("status exit=%d stdout=%s stderr=%s", code, stdout, stderr)
	}
}
