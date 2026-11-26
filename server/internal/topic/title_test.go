package topic

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"
)

type fakeTitleGenerator struct {
	enabled bool
	text    string
	err     error
	system  string
	source  string
	calls   int
}

func (f *fakeTitleGenerator) Enabled() bool { return f.enabled }

func (f *fakeTitleGenerator) GenerateText(_ context.Context, systemPrompt, userPrompt string) (string, error) {
	f.calls++
	f.system = systemPrompt
	f.source = userPrompt
	return f.text, f.err
}

func testTitleService(generator TextGenerator) *Service {
	return &Service{
		deps:         deps{log: slog.New(slog.NewTextHandler(io.Discard, nil))},
		titles:       generator,
		titleTimeout: time.Second,
	}
}

func TestDeriveTopicTitle(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{"first non-empty line", "\n  # 修复登录跳转  \n详情", "修复登录跳转"},
		{"markdown link keeps text", "查看 [发布检查](https://example.com) 结果", "查看 发布检查 结果"},
		{"empty body", " \n\t", fallbackTopicTitle},
		{"long body truncates", strings.Repeat("长", fallbackTitleLimit+5), strings.Repeat("长", fallbackTitleLimit-1) + "…"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := deriveTopicTitle(tc.body); got != tc.want {
				t.Fatalf("deriveTopicTitle(%q) = %q, want %q", tc.body, got, tc.want)
			}
		})
	}
}

func TestSanitizeTopicTitle(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"plain", "  修复登录跳转  ", "修复登录跳转"},
		{"label quotes and period", `"Title: 修复登录。"`, "修复登录"},
		{"nested wrappers", "「标题：修复登录问题」。", "修复登录问题"},
		{"trailing punctuation", "发布检查！？", "发布检查"},
		{"only punctuation", "。！？", ""},
		{"collapse whitespace", "发布\n检查\t结果", "发布 检查 结果"},
		{"length cap", strings.Repeat("长", autoTitleMaxRunes+10), strings.Repeat("长", autoTitleMaxRunes-1) + "…"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := sanitizeTopicTitle(tc.raw); got != tc.want {
				t.Fatalf("sanitizeTopicTitle(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

func TestGenerateTopicTitleFallsBackWhenDisabled(t *testing.T) {
	generator := &fakeTitleGenerator{enabled: false, text: "不应使用"}
	service := testTitleService(generator)
	if got := service.generateTopicTitle(context.Background(), "# 修复登录\n详情"); got != "修复登录" {
		t.Fatalf("title = %q, want fallback", got)
	}
	if generator.calls != 0 {
		t.Fatalf("disabled generator calls = %d, want 0", generator.calls)
	}
}

func TestGenerateTopicTitleUsesGeneratorAndSanitizes(t *testing.T) {
	generator := &fakeTitleGenerator{enabled: true, text: `"标题：发布检查。"`}
	service := testTitleService(generator)
	if got := service.generateTopicTitle(context.Background(), "请帮我看看发布前还要检查什么"); got != "发布检查" {
		t.Fatalf("title = %q, want 发布检查", got)
	}
	if generator.calls != 1 {
		t.Fatalf("generator calls = %d, want 1", generator.calls)
	}
	if !strings.Contains(generator.source, "发布前") {
		t.Fatalf("generator source = %q", generator.source)
	}
	if !strings.Contains(generator.system, "SAME language") {
		t.Fatalf("system prompt = %q", generator.system)
	}
}

func TestGenerateTopicTitleFallsBackOnErrorOrEmpty(t *testing.T) {
	cases := map[string]*fakeTitleGenerator{
		"error": {enabled: true, err: errors.New("upstream down")},
		"empty": {enabled: true, text: "  「」  "},
	}
	for name, generator := range cases {
		t.Run(name, func(t *testing.T) {
			service := testTitleService(generator)
			if got := service.generateTopicTitle(context.Background(), "# 修复登录"); got != "修复登录" {
				t.Fatalf("title = %q, want fallback", got)
			}
		})
	}
}

func TestGenerateTopicTitleSkipsEmptySource(t *testing.T) {
	generator := &fakeTitleGenerator{enabled: true, text: "不应使用"}
	service := testTitleService(generator)
	if got := service.generateTopicTitle(context.Background(), "  "); got != fallbackTopicTitle {
		t.Fatalf("title = %q, want %q", got, fallbackTopicTitle)
	}
	if generator.calls != 0 {
		t.Fatalf("generator calls = %d, want 0", generator.calls)
	}
}
