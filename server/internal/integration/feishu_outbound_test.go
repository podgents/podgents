package integration

import "testing"

func TestSanitizeFeishuOutboundMarkdown(t *testing.T) {
	input := "Here is the screenshot:\n\n![dashboard.png](attachment:550e8400-e29b-41d4-a716-446655440000)\n\nSee [report.pdf](attachment:550e8400-e29b-41d4-a716-446655440001) and ask [@Alice](mention:user-1).\n\n:::block summary-1\n\nAll done."
	got := sanitizeFeishuOutboundMarkdown(input)
	want := "Here is the screenshot:\n\nSee `report.pdf` and ask @Alice.\n\nAll done."
	if got != want {
		t.Fatalf("sanitizeFeishuOutboundMarkdown() =\n%q\nwant:\n%q", got, want)
	}

	onlyImg := "![shot.png](attachment:550e8400-e29b-41d4-a716-446655440000)"
	if got := sanitizeFeishuOutboundMarkdown(onlyImg); got != "" {
		t.Fatalf("expected image-only body to sanitize to empty string, got %q", got)
	}
}

func TestResolveDeepLinkNormalizesHashPrefixes(t *testing.T) {
	svc := &Service{publicURL: "https://podgents.test"}
	cases := map[string]string{
		"topics/123":              "https://podgents.test/#/topics/123",
		"/topics/123":             "https://podgents.test/#/topics/123",
		"#/topics/123":            "https://podgents.test/#/topics/123",
		"/#/topics/123":           "https://podgents.test/#/topics/123",
		"https://ext.example/doc": "https://ext.example/doc",
		"":                        "",
	}
	for in, want := range cases {
		if got := svc.resolveDeepLink(in); got != want {
			t.Fatalf("resolveDeepLink(%q) = %q, want %q", in, got, want)
		}
	}
}
