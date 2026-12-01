package agent

import (
	"errors"
	"strings"
	"testing"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/machine"
)

// TestDigestIsStableAcrossKeyOrder ensures identical logical params yield the same digest;
// otherwise repeated clicks or retries are treated as different operations and applied twice.
func TestDigestIsStableAcrossKeyOrder(t *testing.T) {
	first := map[string]any{"image": "demo:v2", "replicas": float64(3), "nested": map[string]any{"b": 2, "a": 1}}
	second := map[string]any{"nested": map[string]any{"a": 1, "b": 2}, "replicas": float64(3), "image": "demo:v2"}
	if Digest(first) != Digest(second) {
		t.Fatalf("digest must not depend on map iteration order: %s vs %s", Digest(first), Digest(second))
	}
	if Digest(nil) != Digest(map[string]any{}) {
		t.Fatal("nil and empty params must digest identically")
	}
	changed := map[string]any{"image": "demo:v2", "replicas": float64(4), "nested": map[string]any{"b": 2, "a": 1}}
	if Digest(first) == Digest(changed) {
		t.Fatal("parameter changes must change the digest")
	}
	if len(Digest(first)) != len("sha256:")+64 {
		t.Fatalf("digest = %q, want sha256 hex", Digest(first))
	}
}

func TestNormalizePermissionPoints(t *testing.T) {
	points, err := normalizePermissionPoints([]string{" app.release.deploy ", "app.release.deploy", "app.instance.restart"})
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	if len(points) != 2 || points[0] != "app.release.deploy" || points[1] != "app.instance.restart" {
		t.Fatalf("points = %v, want deduplicated order", points)
	}
	if _, err := normalizePermissionPoints([]string{"app.release.everything"}); err == nil {
		t.Fatal("unknown permission point must be rejected, not treated as full access")
	} else {
		assertReason(t, err, v1.ErrInvalidArgument, "unknown_permission_point")
	}
}

func TestValidateWorkDir(t *testing.T) {
	for _, ok := range []string{"", "apps/demo", "./workspace/app-1"} {
		if err := validateWorkDir(ok); err != nil {
			t.Fatalf("work_dir %q should be accepted: %v", ok, err)
		}
	}
	err := validateWorkDir("/etc")
	if err == nil {
		t.Fatal("absolute work_dir must be rejected")
	}
	assertReason(t, err, v1.ErrInvalidArgument, "")
	if details := errorDetails(t, err); details["field"] != "work_dir" {
		t.Fatalf("absolute work_dir must name the field: %v", details)
	}
	for _, bad := range []string{"../outside", "apps/../../etc", "a//../b"} {
		err := validateWorkDir(bad)
		if err == nil {
			t.Fatalf("work_dir %q must be rejected", bad)
		}
		assertReason(t, err, v1.ErrInvalidArgument, "path_traversal")
	}
}

func TestNormalizeLaunchArgs(t *testing.T) {
	args, err := normalizeLaunchArgs([]string{"--max-turns", "12", "--append-system-prompt=keep it short"})
	if err != nil {
		t.Fatalf("valid launch args must be accepted: %v", err)
	}
	// Keep arguments as-is: no re-tokenizing or trimming inner spaces; pass each item to the subprocess.
	if len(args) != 3 || args[2] != "--append-system-prompt=keep it short" {
		t.Fatalf("launch args = %#v", args)
	}
	if empty, err := normalizeLaunchArgs(nil); err != nil || len(empty) != 0 {
		t.Fatalf("empty launch args = %#v, %v", empty, err)
	}

	cases := []struct {
		name   string
		args   []string
		reason string
	}{
		{"empty item", []string{"--flag", ""}, "empty_argument"},
		{"nul byte", []string{"--flag\x00x"}, "invalid_character"},
		{"newline", []string{"--flag\n--other"}, "invalid_character"},
		{"too long item", []string{strings.Repeat("a", maxLaunchArgRunes+1)}, "argument_too_long"},
		{"too many items", make([]string, maxLaunchArgs+1), "too_many"},
	}
	for _, tc := range cases {
		_, err := normalizeLaunchArgs(tc.args)
		if err == nil {
			t.Fatalf("%s must be rejected", tc.name)
		}
		assertReason(t, err, v1.ErrInvalidArgument, tc.reason)
		if details := errorDetails(t, err); details["field"] != "launch_args" {
			t.Fatalf("%s must name launch_args: %v", tc.name, details)
		}
	}
}

func TestMaskedSecretDetection(t *testing.T) {
	for _, masked := range []string{"••••••", "******", "······"} {
		if !isMaskedValue(masked) {
			t.Fatalf("%q should be treated as a masked value", masked)
		}
	}
	for _, real := range []string{"sk-live-123", "abc*def", ""} {
		if isMaskedValue(real) {
			t.Fatalf("%q should not be treated as a masked value", real)
		}
	}
}

// TestRequireCapabilityFailsClosed ensures missing tool capabilities fail saving instead of being silently ignored.
func TestRequireCapabilityFailsClosed(t *testing.T) {
	tool := machine.Tool{
		Tool: "codex", Installed: true,
		Capabilities: []machine.Capability{
			{Name: "skills", Status: "unsupported", Note: "旧版本 Codex 没有原生技能机制"},
			{Name: "mcp", Status: "unsupported", Note: "不支持 MCP"},
			{Name: "model_select", Status: "supported"},
		},
	}
	if err := requireCapability(tool, "model_select", "model"); err != nil {
		t.Fatalf("supported capability must pass: %v", err)
	}
	err := requireCapability(tool, "skills", "skills")
	assertReason(t, err, v1.ErrUnsupported, "tool_capability_unsupported")
	if details := errorDetails(t, err); details["capability"] != "skills" || details["status"] != "unsupported" {
		t.Fatalf("unsupported details must name capability and status: %v", details)
	}
	err = requireCapability(tool, "mcp", "mcp_servers")
	assertReason(t, err, v1.ErrUnsupported, "tool_capability_unsupported")
	err = requireCapability(tool, "usage_report", "usage")
	assertReason(t, err, v1.ErrUnsupported, "tool_capability_unsupported")
}

func TestDecisionHelpers(t *testing.T) {
	points := toPermissionPoints([]string{"app.release.deploy"})
	if len(points) != 1 || points[0] != v1.PermAppRelease {
		t.Fatalf("toPermissionPoints = %v", points)
	}
	if !containsPoint([]string{"app.release.deploy"}, v1.PermAppRelease) {
		t.Fatal("containsPoint must match")
	}
	if containsPoint(nil, v1.PermAppRelease) {
		t.Fatal("empty capabilities must not match")
	}
	if now := time.Now().UTC(); now.IsZero() {
		t.Fatal("unexpected zero time")
	}
}

func assertReason(t *testing.T, err error, code v1.ErrorCode, reason string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error %s, got nil", code)
	}
	var apiErr v1.APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("expected APIError, got %T (%v)", err, err)
	}
	if apiErr.Code != code {
		t.Fatalf("code = %s, want %s (details %v)", apiErr.Code, code, apiErr.Details)
	}
	if got, _ := apiErr.Details["reason"].(string); got != reason {
		t.Fatalf("reason = %q, want %q (details %v)", got, reason, apiErr.Details)
	}
}

func errorDetails(t *testing.T, err error) map[string]any {
	t.Helper()
	var apiErr v1.APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("expected APIError, got %T (%v)", err, err)
	}
	return apiErr.Details
}

// Descriptions go into topic prompt member lists: flatten to one line,
// allow empty, and reject over-long input instead of truncating.
func TestNormalizeDescription(t *testing.T) {
	got, err := normalizeDescription("  负责服务端\n  与发布流程 ")
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	if got != "负责服务端 与发布流程" {
		t.Fatalf("description = %q, want one trimmed line", got)
	}
	if empty, err := normalizeDescription("   "); err != nil || empty != "" {
		t.Fatalf("blank description = %q, %v; want empty without error", empty, err)
	}
	if _, err := normalizeDescription(strings.Repeat("长", maxDescriptionRunes+1)); err == nil {
		t.Fatal("over-long description must be rejected")
	}
}
