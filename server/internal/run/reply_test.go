package run

import (
	"strings"
	"testing"
)

// A normal closing message is published verbatim; the guard only reacts to stream-sized output.
func TestFallbackReplyBodyKeepsNormalReplies(t *testing.T) {
	body := "改完了，三处风险都已核对。\n\n- 迁移顺序没问题\n- 回滚脚本已补"
	if got := fallbackReplyBody(body); got != body {
		t.Fatalf("normal reply must pass through: %q", got)
	}
	border := strings.Repeat("字", maxFallbackReplyRunes)
	if got := fallbackReplyBody(border); got != border {
		t.Fatalf("a body at the limit must pass through, got %d runes", len([]rune(got)))
	}
}

// An oversized body is not published even partially: its head is process narration, so the whole
// body is replaced by a notice that points at the run output.
func TestFallbackReplyBodyReplacesOversizedOutput(t *testing.T) {
	dump := strings.Repeat("tool call: read /tmp/file\n", 600)
	got := fallbackReplyBody(dump)
	if strings.Contains(got, "tool call") {
		t.Fatalf("raw stream output must not survive the guard:\n%s", got)
	}
	if !strings.Contains(got, "没有原样发布") || !strings.Contains(got, "输出日志") {
		t.Fatalf("notice must say why and where to look:\n%s", got)
	}
}
