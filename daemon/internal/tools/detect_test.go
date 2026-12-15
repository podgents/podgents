package tools_test

import (
	"context"
	"os/exec"
	"testing"
	"time"

	"github.com/podgents/podgents/daemon/internal/tools"
)

func newFakeDetector(installed map[string]string, minVersions map[string]string) *tools.Detector {
	detector := tools.New(nil, minVersions, time.Second)
	detector.LookPath = func(binary string) (string, error) {
		if _, ok := installed[binary]; ok {
			return "/opt/fake/" + binary, nil
		}
		return "", exec.ErrNotFound
	}
	detector.Run = func(_ context.Context, binary string, _ ...string) (string, error) {
		for name, version := range installed {
			if binary == "/opt/fake/"+name {
				return name + " " + version + "\n", nil
			}
		}
		return "", exec.ErrNotFound
	}
	return detector
}

// TestDetectionReportsFactsAndUnsupported verifies that only facts are reported and capabilities stay unsupported when unconfirmed.
func TestDetectionReportsFactsAndUnsupported(t *testing.T) {
	detector := newFakeDetector(map[string]string{
		"claude": "1.9.2",
		"codex":  "0.4.0",
	}, map[string]string{"claude-code": "1.8.0", "codex": "0.9.0"})

	detections := detector.DetectAll(context.Background())
	byTool := map[tools.Tool]tools.Detection{}
	for _, detection := range detections {
		byTool[detection.Tool] = detection
		for _, capability := range detection.Capabilities {
			if capability.Status != tools.StatusUnsupported {
				t.Errorf("%s capability %s = %s, must stay unsupported until confirmed", detection.Tool, capability.Name, capability.Status)
			}
		}
	}
	claude := byTool[tools.ClaudeCode]
	if !claude.Installed || claude.Version != "1.9.2" {
		t.Fatalf("claude detection = %+v", claude)
	}
	if claude.VersionSupported == nil || !*claude.VersionSupported {
		t.Fatalf("claude 1.9.2 should satisfy minimum 1.8.0: %+v", claude.VersionSupported)
	}
	codex := byTool[tools.Codex]
	if codex.VersionSupported == nil || *codex.VersionSupported {
		t.Fatalf("codex 0.4.0 should be below minimum 0.9.0")
	}
	if codex.Reason != "version_unsupported" {
		t.Errorf("codex reason = %q", codex.Reason)
	}
	pi := byTool[tools.Pi]
	if pi.Installed || pi.Reason != "not_installed" {
		t.Fatalf("pi detection = %+v", pi)
	}
	if pi.VersionSupported != nil {
		t.Error("missing minimum version must stay unknown, not false")
	}
}

func TestVersionParsing(t *testing.T) {
	detector := newFakeDetector(map[string]string{"claude": "v2.0.0-beta.3 (build 77)"}, nil)
	detection := detector.Detect(context.Background(), tools.ClaudeCode)
	if detection.Version != "2.0.0-beta.3" {
		t.Errorf("version = %q", detection.Version)
	}
	if detection.VersionSupported != nil {
		t.Error("without a declared minimum the support status must stay unknown")
	}
}

func TestProbeFailureIsReported(t *testing.T) {
	detector := tools.New(nil, nil, time.Second)
	detector.LookPath = func(string) (string, error) { return "/opt/fake/claude", nil }
	detector.Run = func(context.Context, string, ...string) (string, error) {
		return "", exec.ErrNotFound
	}
	detection := detector.Detect(context.Background(), tools.ClaudeCode)
	if !detection.Installed || detection.Reason != "version_probe_failed" {
		t.Fatalf("detection = %+v", detection)
	}
}

func TestDetectAllHonoursOnly(t *testing.T) {
	detector := tools.New(map[tools.Tool]string{}, nil, time.Second)
	detector.LookPath = func(string) (string, error) { return "", exec.ErrNotFound }
	detector.Only = []tools.Tool{tools.Pi}

	detections := detector.DetectAll(context.Background())
	if len(detections) != 1 || detections[0].Tool != tools.Pi {
		t.Fatalf("detections = %+v, want only Pi", detections)
	}
}

func TestDetectAllIsolatesPerToolTimeouts(t *testing.T) {
	slowTools := []tools.Tool{
		tools.ClaudeCode, tools.Codex, tools.Pi, tools.Gemini, tools.Qoder, tools.Cursor,
	}
	detector := tools.New(nil, map[string]string{"antigravity": "1.0.0"}, 120*time.Millisecond)
	detector.Only = append(append([]tools.Tool(nil), slowTools...), tools.Antigravity)
	detector.LookPath = func(binary string) (string, error) {
		return "/opt/fake/" + binary, nil
	}
	detector.Run = func(ctx context.Context, binary string, args ...string) (string, error) {
		if binary == "/opt/fake/agy" {
			select {
			case <-time.After(20 * time.Millisecond):
			case <-ctx.Done():
				return "", ctx.Err()
			}
			if len(args) > 0 && args[0] == "--version" {
				return "agy 1.2.3\n", nil
			}
			if len(args) > 0 && args[0] == "models" {
				return "MODEL\tDISPLAY NAME\ngemini-2.5-pro\tGemini 2.5 Pro\n", nil
			}
			return "Usage: agy [options] acp --help\n" + "                                        ", nil
		}
		// Simulate six slow tools saturating the concurrency semaphore until their own timeout fires.
		<-ctx.Done()
		return "", ctx.Err()
	}

	detections := detector.DetectAll(context.Background())
	if len(detections) != len(detector.Only) {
		t.Fatalf("len(detections) = %d, want %d", len(detections), len(detector.Only))
	}
	byTool := make(map[tools.Tool]tools.Detection, len(detections))
	for _, det := range detections {
		byTool[det.Tool] = det
	}
	for _, slow := range slowTools {
		det := byTool[slow]
		if det.Reason != "version_probe_failed" {
			t.Errorf("slow tool %s reason = %q, want version_probe_failed", slow, det.Reason)
		}
	}
	agy := byTool[tools.Antigravity]
	if !agy.Installed || agy.Version != "1.2.3" || agy.Reason != "" {
		t.Fatalf("antigravity should not be starved by slow peers: %+v", agy)
	}
	if agy.VersionSupported == nil || !*agy.VersionSupported {
		t.Fatalf("antigravity VersionSupported = %v, want true", agy.VersionSupported)
	}
	if agy.Authenticated == nil || !*agy.Authenticated {
		t.Fatalf("antigravity Authenticated = %v (note=%q), want true", agy.Authenticated, agy.AuthNote)
	}
	if len(agy.Models) == 0 {
		t.Fatalf("antigravity Models should be populated")
	}
	if agy.ProbeDuration <= 0 {
		t.Fatalf("antigravity ProbeDuration = %s, want > 0", agy.ProbeDuration)
	}
}

func TestDiscoverModelsHonorsPerCommandTimeout(t *testing.T) {
	detector := tools.New(nil, nil, 80*time.Millisecond)
	detector.LookPath = func(binary string) (string, error) {
		return "/opt/fake/" + binary, nil
	}
	detector.Run = func(ctx context.Context, _ string, args ...string) (string, error) {
		if len(args) >= 2 && args[0] == "debug" && args[1] == "models" {
			<-ctx.Done()
			return "", ctx.Err()
		}
		if len(args) > 0 && args[0] == "--version" {
			return "codex 1.0.0\n", nil
		}
		if len(args) >= 2 && args[0] == "login" && args[1] == "status" {
			return "logged in\n", nil
		}
		if len(args) > 0 && args[0] == "app-server" {
			return "", exec.ErrNotFound
		}
		return "codex --help --json --model app-server resume mcp                        \n", nil
	}

	started := time.Now()
	det := detector.Detect(context.Background(), tools.Codex)
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("Detect blocked for %s, expected bounded per-command timeout", elapsed)
	}
	if !det.Installed || det.Version != "1.0.0" {
		t.Fatalf("unexpected codex detection: %+v", det)
	}
}
