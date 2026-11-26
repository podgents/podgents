package machine

import (
	"context"
	"strings"
	"testing"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

func TestDeriveState(t *testing.T) {
	now := time.Date(2026, 11, 4, 9, 0, 0, 0, time.UTC)
	recent := now.Add(-30 * time.Second)
	stale := now.Add(-10 * time.Minute)
	if got := deriveState(nil, now, 90*time.Second); got != "unknown" {
		t.Fatalf("never seen should be unknown, got %q", got)
	}
	if got := deriveState(&recent, now, 90*time.Second); got != "online" {
		t.Fatalf("recent contact should be online, got %q", got)
	}
	if got := deriveState(&stale, now, 90*time.Second); got != "offline" {
		t.Fatalf("stale contact should be offline, got %q", got)
	}
}

func TestNormalizeToolsRejectsUnknownEntries(t *testing.T) {
	authenticated := true
	valid := []Tool{{
		Tool:          "claude-code",
		Installed:     true,
		Version:       "2.1.270",
		Authenticated: &authenticated,
		Capabilities:  []Capability{{Name: "append_input", Status: "supported"}},
	}}
	tools, err := normalizeTools(valid)
	if err != nil {
		t.Fatalf("valid tools rejected: %v", err)
	}
	if len(tools) != 1 || tools[0].Tool != "claude-code" || tools[0].Authenticated == nil || !*tools[0].Authenticated {
		t.Fatalf("unexpected normalized tools: %+v", tools)
	}

	cases := map[string][]Tool{
		"unknown tool":   {{Tool: "other"}},
		"unknown cap":    {{Tool: "pi", Capabilities: []Capability{{Name: "teleport", Status: "supported"}}}},
		"unknown status": {{Tool: "pi", Capabilities: []Capability{{Name: "skills", Status: "maybe"}}}},
	}
	for label, input := range cases {
		if _, err := normalizeTools(input); err == nil {
			t.Fatalf("%s should be rejected", label)
		} else if apiErr, ok := err.(v1.APIError); !ok || apiErr.Code != v1.ErrInvalidArgument {
			t.Fatalf("%s should map to invalid_argument, got %v", label, err)
		}
	}
}

func TestHashTokenIsStableAndDoesNotLeakPlaintext(t *testing.T) {
	token := "connect-token-example"
	first := hashToken(token)
	second := hashToken(token)
	if len(first) != 32 {
		t.Fatalf("hash length = %d, want 32", len(first))
	}
	if string(first) != string(second) {
		t.Fatal("hash must be deterministic")
	}
	if strings.Contains(string(first), token) {
		t.Fatal("hash must not contain the plaintext token")
	}
	if strings.Contains(string(hashToken("other-token")), token) {
		t.Fatal("different tokens must hash differently")
	}
}

// fakeInstaller provides the minimal distribution metadata for connect instructions; the real implementation is in server/internal/install.
type fakeInstaller struct{ configured bool }

func (f fakeInstaller) Configured() bool    { return f.configured }
func (f fakeInstaller) Version() string     { return "0.1.3" }
func (f fakeInstaller) Platforms() []string { return []string{"linux/amd64"} }
func (f fakeInstaller) ManifestURL() string {
	return "https://podgents.example.com/api/v1/install/manifest"
}
func (f fakeInstaller) InstallerURL() string { return "https://podgents.example.com/install.sh" }

func (f fakeInstaller) InstallCommand(workspaceID, token string) (string, error) {
	return "curl -fsSL https://podgents.example.com/install.sh | sh -s -- --server https://podgents.example.com" +
		" --workspace " + workspaceID + " --token " + token, nil
}

// TestCreateConnectTokenFailsClosedWithoutArtifacts covers fail-closed behavior: without a pinned version/artifact source,
// it generates no connect instructions (which would fail for the installer) and writes nothing to storage.
func TestCreateConnectTokenFailsClosedWithoutArtifacts(t *testing.T) {
	for name, options := range map[string]Options{
		"no installer":       {},
		"installer disabled": {Installer: fakeInstaller{}},
	} {
		service := New(nil, options)
		if _, err := service.CreateConnectToken(context.Background(), "ws-1", "user-1", RequestMeta{}); err == nil {
			t.Fatalf("%s: creating a connect token without artifacts must fail closed", name)
		}
	}
}

func TestDefaultOptionsAreBounded(t *testing.T) {
	service := New(nil, Options{})
	options := service.Options()
	if options.ConnectTokenTTL != 30*time.Minute {
		t.Fatalf("connect token TTL = %s, want 30m", options.ConnectTokenTTL)
	}
	if options.HeartbeatInterval != 30*time.Second {
		t.Fatalf("heartbeat = %s, want 30s", options.HeartbeatInterval)
	}
	if options.OfflineAfter != 90*time.Second {
		t.Fatalf("offline after = %s, want 90s", options.OfflineAfter)
	}
}

// TestNormalizeToolsKeepsReportedModels verifies model catalogs are preserved as reported with heartbeats and out-of-range reports are rejected.
func TestNormalizeToolsKeepsReportedModels(t *testing.T) {
	tools, err := normalizeTools([]Tool{{
		Tool: "codex", Installed: true,
		Models: []ModelOption{{
			ID: "gpt-5.6-sol", Label: "GPT-5.6 Sol",
			ThinkingLevels: []string{"low", "medium"}, DefaultThinkingLevel: "medium",
			FastTier: "priority",
		}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if len(tools) != 1 || len(tools[0].Models) != 1 {
		t.Fatalf("models = %+v", tools)
	}
	model := tools[0].Models[0]
	if model.ID != "gpt-5.6-sol" || model.FastTier != "priority" ||
		len(model.ThinkingLevels) != 2 || model.DefaultThinkingLevel != "medium" {
		t.Fatalf("model = %+v", model)
	}

	for _, bad := range [][]ModelOption{
		{{ID: ""}},
		{{ID: "dup"}, {ID: "dup"}},
		{{ID: "m", ThinkingLevels: []string{""}}},
	} {
		if _, err := normalizeTools([]Tool{{Tool: "codex", Installed: true, Models: bad}}); err == nil {
			t.Fatalf("expected rejection for %+v", bad)
		}
	}
}
