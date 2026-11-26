package topic

import "testing"

// Links are read from message text so the detail pane can list them beside files.
// Markdown links keep their text as the title, code blocks and image embeds are not links,
// and the same URL is listed once per message.
func TestExtractLinks(t *testing.T) {
	cases := []struct {
		name string
		body string
		want []linkRef
	}{
		{name: "no links", body: "这轮讨论没有外链。", want: []linkRef{}},
		{
			name: "markdown link keeps its text",
			body: "已合入 [修复登录跳转](https://github.com/podgents/podgents/pull/128)。",
			want: []linkRef{{URL: "https://github.com/podgents/podgents/pull/128", Title: "修复登录跳转"}},
		},
		{
			name: "bare url drops the full stop",
			body: "构建日志在 https://ci.example.dev/build/42.",
			want: []linkRef{{URL: "https://ci.example.dev/build/42"}},
		},
		{
			name: "autolink",
			body: "参考 <https://docs.example.dev/podgents>。",
			want: []linkRef{{URL: "https://docs.example.dev/podgents"}},
		},
		{
			name: "code blocks are not links",
			body: "示例：\n```\nGET https://example.dev/api\n```\n和 `https://inline.example.dev`。",
			want: []linkRef{},
		},
		{
			name: "image embeds are not links",
			body: "![截图](https://cdn.example.dev/a.png)",
			want: []linkRef{},
		},
		{
			name: "each url once per message",
			body: "[PR](https://github.com/podgents/podgents/pull/7) 和 https://github.com/podgents/podgents/pull/7",
			want: []linkRef{{URL: "https://github.com/podgents/podgents/pull/7", Title: "PR"}},
		},
		{
			name: "link text equal to the url carries no title",
			body: "[https://example.dev/docs](https://example.dev/docs)",
			want: []linkRef{{URL: "https://example.dev/docs"}},
		},
		{
			name: "reading order",
			body: "先看 https://example.dev/a，再看 https://example.dev/b。",
			want: []linkRef{{URL: "https://example.dev/a"}, {URL: "https://example.dev/b"}},
		},
		{
			name: "relative and mail links are ignored",
			body: "见 docs/ARCHITECTURE.md，或发信到 ops@example.dev。",
			want: []linkRef{},
		},
	}
	for _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			got := extractLinks(item.body)
			if len(got) != len(item.want) {
				t.Fatalf("extractLinks(%q) = %v, want %v", item.body, got, item.want)
			}
			for index := range item.want {
				if got[index] != item.want[index] {
					t.Fatalf("extractLinks(%q) = %v, want %v", item.body, got, item.want)
				}
			}
		})
	}
}
