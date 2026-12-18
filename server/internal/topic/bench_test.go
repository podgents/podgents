package topic

import (
	"testing"
	"time"
)

func BenchmarkCursorRoundTrip(b *testing.B) {
	ts := time.Date(2026, 11, 4, 2, 3, 4, 123456789, time.UTC)
	id := "0b8c5b3a-4e3c-4b5e-9f3a-2b1c0d9e8f7a"
	b.ReportAllocs()
	for b.Loop() {
		cur := encodeCursor(true, ts, id)
		if _, _, _, err := decodeCursor(cur); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkNormalizeBlocks(b *testing.B) {
	input := []MessageBlock{
		{
			"type":  "callout",
			"tone":  "warn",
			"title": "Deployment Notice",
			"body":  "Canary rollout reached 50% traffic with elevated p99 latency.",
		},
		{
			"type":  "metrics",
			"title": "Service Health",
			"items": []any{
				map[string]any{"label": "QPS", "value": "12.4k", "delta": "+8%", "tone": "ok", "sparkline": []any{10.0, 11.2, 11.8, 12.4}},
				map[string]any{"label": "P99", "value": "184ms", "delta": "+24ms", "tone": "warn"},
			},
		},
		{
			"type":       "form",
			"title":      "Rollout Action",
			"respondent": "owner",
			"fields": []any{
				map[string]any{
					"name":     "action",
					"label":    "Decision",
					"type":     "radio",
					"required": true,
					"options": []any{
						map[string]any{"value": "continue", "label": "Continue"},
						map[string]any{"value": "rollback", "label": "Rollback"},
					},
				},
				map[string]any{"name": "reason", "label": "Reason", "type": "text"},
			},
		},
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := NormalizeBlocks(input); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkMatchBodyMentions(b *testing.B) {
	participants := []Participant{
		{Kind: "agent", ID: "00000000-0000-0000-0000-000000000001", Name: "OpsBot"},
		{Kind: "agent", ID: "00000000-0000-0000-0000-000000000002", Name: "OpsBot Senior"},
		{Kind: "agent", ID: "00000000-0000-0000-0000-000000000003", Name: "Reviewer"},
		{Kind: "user", ID: "00000000-0000-0000-0000-000000000004", Name: "Alice Chen"},
		{Kind: "user", ID: "00000000-0000-0000-0000-000000000005", Name: "Bob"},
		{Kind: "agent", ID: "00000000-0000-0000-0000-000000000006", Name: "DeployHelper"},
		{Kind: "agent", ID: "00000000-0000-0000-0000-000000000007", Name: "MetricsWatcher"},
		{Kind: "user", ID: "00000000-0000-0000-0000-000000000008", Name: "Charlie"},
	}
	body := "Please check the canary logs @OpsBot Senior and @Alice Chen, then hand off to @Reviewer or @DeployHelper once @MetricsWatcher confirms."
	b.ReportAllocs()
	for b.Loop() {
		got := matchBodyMentions(body, participants)
		if len(got) != 5 {
			b.Fatalf("got %d mentions, want 5", len(got))
		}
	}
}
