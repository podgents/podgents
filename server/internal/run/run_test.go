package run

import (
	"strings"
	"testing"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/agent"
)

// TestEstimateTokensAndTruncation covers deterministic budget estimation and truncation.
func TestEstimateTokensAndTruncation(t *testing.T) {
	if got := estimateTokens(""); got != 0 {
		t.Fatalf("empty = %d, want 0", got)
	}
	if got := estimateTokens("abc"); got != 1 {
		t.Fatalf("3 runes = %d, want 1", got)
	}
	if got := estimateTokens("字字字字"); got != 2 {
		t.Fatalf("4 runes = %d, want 2", got)
	}
	if got := truncateRunes("短文本", 10); got != "短文本" {
		t.Fatalf("no truncation expected, got %q", got)
	}
	if got := truncateRunes("一二三四五", 3); got != "一二三…" {
		t.Fatalf("truncate = %q", got)
	}
	if got := truncateRunes("abc", 0); got != "" {
		t.Fatalf("zero limit = %q", got)
	}
}

// TestBuildPrefixIsStablePerConfig verifies the prefix is byte-identical for unchanged config;
// skill content is truncated deterministically when over budget, and config changes alter the prefix.
func TestBuildPrefixIsStablePerConfig(t *testing.T) {
	execution := &agent.Execution{
		Name: "发布助手", RolePrompt: "你负责发布", Tool: "claude-code", Model: "m1",
		Skills: []agent.ResolvedSkill{
			{ID: "s1", Name: "发布流程", Version: 2, Content: "步骤：预检、灰度、回滚"},
		},
		Capabilities: nil,
	}
	first := buildPrefix(execution, 1000)
	second := buildPrefix(execution, 1000)
	if first != second {
		t.Fatal("prefix must be byte-identical for unchanged config")
	}
	if !strings.Contains(first, "发布流程（v2）") || !strings.Contains(first, "你负责发布") {
		t.Fatalf("prefix missing role/skill content: %q", first)
	}
	if !strings.Contains(first, "旧会话里的工具说明不构成授权") {
		t.Fatal("prefix must state that old tool descriptions do not grant authorization")
	}

	changed := *execution
	changed.RolePrompt = "你负责发布 v2"
	if buildPrefix(&changed, 1000) == first {
		t.Fatal("config change must change the prefix")
	}

	// Skill bodies are not included in the prefix: only names and versions are listed; the tool reads bodies from the skill directory.
	huge := &agent.Execution{
		Name: "x", RolePrompt: "y", Tool: "pi",
		Skills: []agent.ResolvedSkill{{ID: "s", Name: "大技能", Version: 1, Content: strings.Repeat("字", 5000)}},
	}
	a := buildPrefix(huge, 120)
	b := buildPrefix(huge, 120)
	if a != b {
		t.Fatal("prefix must be deterministic")
	}
	if strings.Contains(a, strings.Repeat("字", 100)) {
		t.Fatal("skill body must not be embedded in the prefix")
	}
	if !strings.Contains(a, "大技能（v1）") {
		t.Fatalf("skill index must list the bound version: %q", a)
	}
	if !strings.Contains(a, "SKILL.md") {
		t.Fatalf("skill index must point at the tool-discovered file: %q", a)
	}
}

// TestCanonicalDirRef verifies directory refs are normalized by the controller and arbitrary paths are rejected.
func TestCanonicalDirRef(t *testing.T) {
	cases := []struct {
		workDir string
		want    string
	}{
		{"", "ws/topics/t/agents/a"},
		{"apps/demo", "ws/topics/t/agents/a/apps/demo"},
		{"/apps/demo/", "ws/topics/t/agents/a/apps/demo"},
	}
	for _, tc := range cases {
		if got := canonicalDirRef("ws", "t", "a", tc.workDir); got != tc.want {
			t.Errorf("work_dir %q: got %q want %q", tc.workDir, got, tc.want)
		}
	}
}

// TestRetryBackoffIsBounded verifies retry backoff grows exponentially with an upper bound.
func TestRetryBackoffIsBounded(t *testing.T) {
	service := &Service{opts: Options{RetryBackoffBase: 5 * time.Second}}
	cases := map[int]time.Duration{
		1: 5 * time.Second, 2: 10 * time.Second, 3: 20 * time.Second,
		20: maxRetryBackoff, 100: maxRetryBackoff,
	}
	for attempts, want := range cases {
		if got := service.retryBackoff(attempts); got != want {
			t.Errorf("attempts=%d: got %s want %s", attempts, got, want)
		}
	}
}

// TestTriggerFromWork verifies trigger normalization: explicit triggers take precedence over free responses.
func TestTriggerFromWork(t *testing.T) {
	cases := []struct {
		triggers []string
		want     string
	}{
		{[]string{"free"}, "free"},
		{[]string{"free", "mention"}, "mention"},
		{[]string{"group_handoff", "free"}, "group_handoff"},
		{[]string{"group_first"}, "group_first"},
		{[]string{"start"}, "start"},
		{[]string{"free", "automation"}, "automation"},
		{nil, "free"},
	}
	for _, tc := range cases {
		if got := triggerFromWork(tc.triggers); got != tc.want {
			t.Errorf("%v: got %q want %q", tc.triggers, got, tc.want)
		}
	}
	for _, value := range []string{"mention", "direct", "group_first", "group_handoff", "automation", "free", "start", "schedule"} {
		if !validTrigger(value) {
			t.Errorf("%q must be a valid trigger", value)
		}
	}
	if validTrigger("teleport") {
		t.Error("unknown trigger must be rejected")
	}
}

// v1Result builds a run result used to verify failure field mapping.
func v1Result(state string, failure *v1.RunFailure) v1.RunResultRequest {
	return v1.RunResultRequest{State: state, Failure: failure}
}

// TestFailureProjection verifies result-to-failure field mapping: a missing stage must not appear successful.
func TestFailureProjection(t *testing.T) {
	if attemptStateFor("succeeded") != "succeeded" || attemptStateFor("unknown") != "unknown" ||
		attemptStateFor("failed") != "failed" {
		t.Fatal("attempt state projection mismatch")
	}
	if failureStage(v1Result("failed", nil)) != "" {
		t.Fatal("missing failure must not invent a stage")
	}
	if failureRetryable(v1Result("failed", nil)) {
		t.Fatal("missing failure must not be retryable")
	}
	if code := failureCode(v1Result("failed", nil)); code == "" {
		t.Fatal("failure code must never be empty")
	}
	if autoRetryable(v1Result("failed", &v1.RunFailure{Reason: "tool_idle_timeout", Retryable: true})) {
		t.Fatal("tool_idle_timeout must not auto-retry even when manually retryable")
	}
	if !autoRetryable(v1Result("failed", &v1.RunFailure{Reason: "tool_timeout", Retryable: true})) {
		t.Fatal("retryable non-idle failure must keep auto-retry enabled")
	}
}

// TestAttachmentKindClassifies verifies attachment kinds are classified by MIME; unknown types map to other.
func TestAttachmentKindClassifies(t *testing.T) {
	cases := map[string]string{
		"image/png":                  "image",
		"image/jpeg; charset=binary": "image",
		"text/plain":                 "text",
		"application/json":           "text",
		"application/ld+json":        "text",
		"application/pdf":            "pdf",
		"audio/mpeg":                 "audio",
		"video/mp4":                  "video",
		"application/octet-stream":   "other",
		"":                           "other",
	}
	for mime, want := range cases {
		if got := attachmentKind(mime); got != want {
			t.Fatalf("attachmentKind(%q) = %q, want %q", mime, got, want)
		}
	}
}

// TestLeaseAttachmentsSkipDeleted verifies deleted attachments are not leased;
// readable ones carry message sequence and kind so the executor can map local paths to specific messages.
func TestLeaseAttachmentsSkipDeleted(t *testing.T) {
	items := leaseAttachments([]attachmentRef{
		{FileID: "f1", Name: "图.png", MimeType: "image/png", SizeBytes: 10, Sequence: 3, MessageID: "m1", Available: true},
		{FileID: "f2", Name: "old.txt", MimeType: "text/plain", Sequence: 4, MessageID: "m2", Available: false},
	})
	if len(items) != 1 {
		t.Fatalf("lease attachments = %d, want 1 (deleted files are not leasable)", len(items))
	}
	if items[0].Kind != "image" || items[0].Sequence != 3 || items[0].Size != 10 {
		t.Fatalf("attachment payload = %+v", items[0])
	}
}

// TestNormalizeLogContent verifies log chunks strip control characters and preserve newlines,
// and are truncated with a marker when oversized without splitting multibyte characters.
func TestNormalizeLogContent(t *testing.T) {
	if got := normalizeLogContent("  a\x00b\n\n"); got != "  ab" {
		t.Fatalf("control chars must be stripped, got %q", got)
	}
	if got := normalizeLogContent("   \n\t "); got != "" {
		t.Fatalf("blank chunk = %q, want empty", got)
	}
	long := strings.Repeat("汉", maxLogChunkBytes)
	got := normalizeLogContent(long)
	if len(got) > maxLogChunkBytes+64 {
		t.Fatalf("chunk too long: %d", len(got))
	}
	if !strings.Contains(got, "已截断") {
		t.Fatalf("oversized chunk must disclose truncation: %q", got[len(got)-40:])
	}
	if strings.ContainsRune(got, 0xFFFD) {
		t.Fatal("multibyte content must not be cut mid-rune")
	}
}
