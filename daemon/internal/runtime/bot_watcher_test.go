package runtime

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/podgents/podgents/daemon/internal/controlplane"
	"github.com/podgents/podgents/daemon/internal/registration"
)

func TestClaimAndReportBotWatcher(t *testing.T) {
	dir := t.TempDir()
	filePath := filepath.Join(dir, "watch.txt")
	if err := os.WriteFile(filePath, []byte("status=degraded\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	var reports []controlplane.BotWatcherReport
	assigned := true
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/machines/bot-watchers/claim":
			w.Header().Set("Content-Type", "application/json")
			if assigned {
				assigned = false
				_ = json.NewEncoder(w).Encode(map[string]any{
					"assigned": true,
					"watcher": map[string]any{
						"id":              "w-1",
						"agent_id":        "a-1",
						"name":            "Local status",
						"kind":            "file",
						"target":          filePath,
						"last_digest":     strings.Repeat("0", 64),
						"last_snapshot":   "status=ok\n",
						"max_bytes":       4096,
						"timeout_seconds": 10,
					},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"assigned": false})
		case "/api/v1/machines/bot-watchers/w-1/report":
			var rep controlplane.BotWatcherReport
			if err := json.NewDecoder(r.Body).Decode(&rep); err != nil {
				t.Errorf("decode report: %v", err)
			}
			reports = append(reports, rep)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"queued"}`))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	defer server.Close()

	manager := &Manager{Config: testConfig(), Version: "test"}
	reg := registration.Registration{
		WorkspaceID:     "ws-1",
		ControlPlaneURL: server.URL,
		MachineToken:    "tok-1",
	}
	if err := manager.claimAndReportBotWatcher(context.Background(), reg); err != nil {
		t.Fatalf("first claim/report: %v", err)
	}
	if err := manager.claimAndReportBotWatcher(context.Background(), reg); err != nil {
		t.Fatalf("idle claim: %v", err)
	}
	if len(reports) != 1 {
		t.Fatalf("expected 1 report, got %d", len(reports))
	}
	rep := reports[0]
	if rep.Error != "" || len(rep.Digest) != 64 {
		t.Fatalf("unexpected report: %+v", rep)
	}
	if !strings.Contains(rep.Diff, "- status=ok") || !strings.Contains(rep.Diff, "+ status=degraded") {
		t.Fatalf("expected diff in report, got %q", rep.Diff)
	}
}
