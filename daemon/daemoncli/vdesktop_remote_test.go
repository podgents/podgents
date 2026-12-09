package daemoncli

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunRemoteVDesktopEndToEnd(t *testing.T) {
	var stored []byte
	var released bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok-test" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		prefix := "/api/v1/workspaces/ws-1/agents/ag-1/bot/virtual-desktop"
		switch {
		case r.Method == http.MethodGet && r.URL.Path == prefix:
			_ = json.NewEncoder(w).Encode(map[string]any{"available": true, "mode": "remote", "pool_ready": true})
		case r.Method == http.MethodPost && r.URL.Path == prefix+"/exec":
			var body struct {
				Argv        []string `json:"argv"`
				StdinBase64 string   `json:"stdin_base64"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			inBytes, _ := base64.StdEncoding.DecodeString(body.StdinBase64)
			out := strings.Join(body.Argv, "|") + ":" + string(inBytes)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":            true,
				"exit_code":     7,
				"stdout_base64": base64.StdEncoding.EncodeToString([]byte(out)),
				"stderr_base64": base64.StdEncoding.EncodeToString([]byte("warn\n")),
			})
		case r.Method == http.MethodPost && r.URL.Path == prefix+"/copy-in":
			raw, _ := io.ReadAll(r.Body)
			stored = raw
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "size_bytes": len(raw)})
		case r.Method == http.MethodGet && r.URL.Path == prefix+"/copy-out":
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(stored)
		case r.Method == http.MethodPost && r.URL.Path == prefix+"/release":
			released = true
			_ = json.NewEncoder(w).Encode(map[string]any{"available": true, "mode": "remote"})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	var stdout, stderr bytes.Buffer
	baseCfg := remoteVDesktopConfig{
		ServerURL:   srv.URL,
		Token:       "tok-test",
		WorkspaceID: "ws-1",
		AgentID:     "ag-1",
		HTTPClient:  srv.Client(),
		Stdout:      &stdout,
		Stderr:      &stderr,
	}

	// Missing credentials fail closed.
	if code, err := runRemoteVDesktop(context.Background(), remoteVDesktopConfig{}, "status", nil); err == nil || code == 0 {
		t.Fatalf("expected error on missing remote credentials, got code=%d err=%v", code, err)
	}

	// Status query returns JSON summary.
	code, err := runRemoteVDesktop(context.Background(), baseCfg, "status", nil)
	if err != nil || code != 0 || !strings.Contains(stdout.String(), `"remote"`) {
		t.Fatalf("status failed: code=%d err=%v out=%q", code, err, stdout.String())
	}

	// Exec forwards argv, stdin, stdout, stderr, and exit code.
	stdout.Reset()
	stderr.Reset()
	execCfg := baseCfg
	execCfg.Stdin = strings.NewReader("payload")
	code, err = runRemoteVDesktop(context.Background(), execCfg, "desktop", []string{"snapshot", "-i"})
	if err != nil || code != 7 {
		t.Fatalf("exec failed: code=%d err=%v", code, err)
	}
	if stdout.String() != "agent-desktop|snapshot|-i:payload" || stderr.String() != "warn\n" {
		t.Fatalf("unexpected stdio: out=%q err=%q", stdout.String(), stderr.String())
	}

	// CopyIn / CopyOut round-trip file bytes.
	tmp := t.TempDir()
	src := filepath.Join(tmp, "in.txt")
	dst := filepath.Join(tmp, "out.txt")
	_ = os.WriteFile(src, []byte("remote-file-data"), 0o600)
	stdout.Reset()
	if code, err := runRemoteVDesktop(context.Background(), baseCfg, "copy-in", []string{src, "/home/podgents/in.txt"}); err != nil || code != 0 {
		t.Fatalf("copy-in failed: code=%d err=%v", code, err)
	}
	stdout.Reset()
	if code, err := runRemoteVDesktop(context.Background(), baseCfg, "copy-out", []string{"/home/podgents/in.txt", dst}); err != nil || code != 0 {
		t.Fatalf("copy-out failed: code=%d err=%v", code, err)
	}
	got, _ := os.ReadFile(dst)
	if string(got) != "remote-file-data" {
		t.Fatalf("copy-out bytes = %q", string(got))
	}

	// Release calls /release endpoint.
	stdout.Reset()
	if code, err := runRemoteVDesktop(context.Background(), baseCfg, "release", nil); err != nil || code != 0 || !released {
		t.Fatalf("release failed: code=%d err=%v released=%v", code, err, released)
	}
}
