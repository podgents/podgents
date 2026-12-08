package desktopgate

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestAnalyzeArgs(t *testing.T) {
	cases := []struct {
		name      string
		args      []string
		wantFG    bool
		wantCmd   string
		wantApp   string
		wantWinID string
	}{
		{
			name:    "headless snapshot",
			args:    []string{"--session", "s1", "snapshot", "--app", "Finder", "-i"},
			wantFG:  false,
			wantCmd: "snapshot",
			wantApp: "Finder",
		},
		{
			name:    "headless click",
			args:    []string{"click", "@s1:e2"},
			wantFG:  false,
			wantCmd: "click",
		},
		{
			name:    "help bypasses gate",
			args:    []string{"--headed", "focus-window", "--help"},
			wantFG:  false,
			wantCmd: "focus-window",
		},
		{
			name:    "headed click",
			args:    []string{"--session", "s1", "--headed", "click", "@s1:e2", "--app", "Notes"},
			wantFG:  true,
			wantCmd: "click",
			wantApp: "Notes",
		},
		{
			name:      "focus-window with window-id",
			args:      []string{"focus-window", "--window-id", "w-4521", "--app=Slack"},
			wantFG:    true,
			wantCmd:   "focus-window",
			wantApp:   "Slack",
			wantWinID: "w-4521",
		},
		{
			name:    "launch without activate stays background",
			args:    []string{"launch", "Notes"},
			wantFG:  false,
			wantCmd: "launch",
			wantApp: "Notes",
		},
		{
			name:    "launch with activate requires foreground",
			args:    []string{"launch", "Notes", "--activate"},
			wantFG:  true,
			wantCmd: "launch",
			wantApp: "Notes",
		},
		{
			name:    "physical double-click requires foreground",
			args:    []string{"double-click", "@s1:e5"},
			wantFG:  true,
			wantCmd: "double-click",
		},
		{
			name:    "batch containing focus-window requires foreground",
			args:    []string{"batch", `[{"command":"focus-window","app":"Mail"}]`},
			wantFG:  true,
			wantCmd: "batch",
			wantApp: "Mail",
		},
		{
			name:    "batch with only headless commands",
			args:    []string{"batch", `[{"command":"click","ref":"@s1:e1"}]`},
			wantFG:  false,
			wantCmd: "batch",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := AnalyzeArgs(tc.args)
			if got.RequiresForeground != tc.wantFG {
				t.Fatalf("RequiresForeground = %v, want %v (got %+v)", got.RequiresForeground, tc.wantFG, got)
			}
			if got.Command != tc.wantCmd {
				t.Fatalf("Command = %q, want %q", got.Command, tc.wantCmd)
			}
			if tc.wantApp != "" && got.AppName != tc.wantApp {
				t.Fatalf("AppName = %q, want %q", got.AppName, tc.wantApp)
			}
			if tc.wantWinID != "" && got.WindowID != tc.wantWinID {
				t.Fatalf("WindowID = %q, want %q", got.WindowID, tc.wantWinID)
			}
		})
	}
}

func TestClientFromEnvRejectsNonLoopback(t *testing.T) {
	_, err := ClientFromEnv(func(k string) string {
		if k == EnvURL {
			return "http://example.com:9000"
		}
		if k == EnvToken {
			return "secret"
		}
		return ""
	})
	if err == nil {
		t.Fatal("expected error for non-loopback bridge URL")
	}

	_, err = ClientFromEnv(func(k string) string {
		if k == EnvURL {
			return "https://127.0.0.1:9000"
		}
		if k == EnvToken {
			return "secret"
		}
		return ""
	})
	if err == nil {
		t.Fatal("expected error for non-http scheme")
	}
}

func TestClientLifecycleRoundTrip(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok-123" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/foreground/acquire":
			_ = json.NewEncoder(w).Encode(AcquireResponse{
				OK:          true,
				Status:      "approved",
				LeaseID:     "fgl-1",
				TargetApp:   "Notes",
				PreviousApp: "Code",
				Focused:     true,
			})
		case "/v1/foreground/check":
			_ = json.NewEncoder(w).Encode(CheckResponse{OK: true, Active: true, LeaseID: "fgl-1"})
		case "/v1/foreground/release":
			_ = json.NewEncoder(w).Encode(ReleaseResponse{OK: true, Status: "released", Restored: true, PreviousApp: "Code"})
		case "/v1/foreground/status":
			_ = json.NewEncoder(w).Encode(StatusResponse{OK: true, RequireApproval: true})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client, err := ClientFromEnv(func(k string) string {
		if k == EnvURL {
			return srv.URL
		}
		if k == EnvToken {
			return "tok-123"
		}
		return ""
	})
	if err != nil || client == nil {
		t.Fatalf("ClientFromEnv failed: %v", err)
	}

	ctx := context.Background()
	acq, err := client.Acquire(ctx, AcquireRequest{App: "Notes", OwnerID: "run-1"})
	if err != nil || !acq.OK || acq.LeaseID != "fgl-1" {
		t.Fatalf("Acquire = %+v, err = %v", acq, err)
	}
	chk, err := client.Check(ctx, "fgl-1", "run-1", "Notes", true)
	if err != nil || !chk.Active {
		t.Fatalf("Check = %+v, err = %v", chk, err)
	}
	rel, err := client.Release(ctx, ReleaseRequest{LeaseID: "fgl-1"})
	if err != nil || !rel.Restored {
		t.Fatalf("Release = %+v, err = %v", rel, err)
	}
	st, err := client.Status(ctx)
	if err != nil || !st.RequireApproval {
		t.Fatalf("Status = %+v, err = %v", st, err)
	}
}

func TestResolveRealBinarySkipsSelf(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveRealBinary(self, ""); err == nil {
		t.Fatal("expected recursion error when explicit path is self")
	}

	shimDir := t.TempDir()
	realDir := t.TempDir()
	if _, err := EnsureShim(shimDir, self); err != nil {
		t.Fatal(err)
	}
	realPath := filepath.Join(realDir, "agent-desktop")
	if err := os.WriteFile(realPath, []byte("#!/bin/sh\necho ok\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	resolved, err := ResolveRealBinary("", shimDir+string(os.PathListSeparator)+realDir)
	if err != nil {
		t.Fatalf("ResolveRealBinary failed: %v", err)
	}
	if resolved != realPath {
		t.Fatalf("resolved = %q, want %q", resolved, realPath)
	}
}
