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
