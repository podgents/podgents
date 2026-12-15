package topic

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestNormalizeBlocksAllTypes(t *testing.T) {
	blocks := []MessageBlock{
		{"type": "entity_card", "kind": "app", "target_id": "app-1", "size": "compact"},
		{
			"type": "card_grid", "title": "Affected services", "columns": 2,
			"items": []any{
				map[string]any{"kind": "app", "target_id": "app-1"},
				map[string]any{"kind": "cluster", "target_id": "cls-1"},
			},
		},
		{"type": "monitoring", "preset_id": "host-cpu-area", "size": "wide", "mode": "live"},
		{"type": "stats", "range": "7d", "size": "compact"},
		{
			"type": "form", "title": "Deploy config", "allow_cancel": true,
			"fields": []any{
				map[string]any{
					"name": "env", "label": "Environment", "type": "entity_select",
					"entity_kind": "environment", "required": true,
				},
				map[string]any{
					"name": "strategy", "label": "Strategy", "type": "option_cards", "required": true,
					"options": []any{
						map[string]any{"value": "canary", "label": "Canary", "description": "10% first", "recommended": true},
						map[string]any{"value": "rolling", "label": "Rolling"},
					},
				},
				map[string]any{
					"name": "replicas", "label": "Replicas", "type": "slider",
					"min": 1, "max": 10, "step": 1, "default": 3,
				},
				map[string]any{"name": "dry_run", "label": "Dry run", "type": "toggle"},
			},
		},
		{
			"type": "confirm", "title": "Publish to production", "severity": "danger",
			"confirm_text": "prod",
			"details":      []any{map[string]any{"label": "Version", "value": "v2.4.0", "mono": true}},
		},
		{
			"type": "actions",
			"items": []any{
				map[string]any{"label": "Merge PR", "kind": "reply", "style": "primary"},
				map[string]any{"label": "Open app", "kind": "link", "url": "#/apps/app-1"},
			},
		},
		{
			"type": "metrics", "title": "Benchmark",
			"items": []any{
				map[string]any{"label": "P99", "value": "42ms", "delta": "-18%", "tone": "ok", "sparkline": []any{60, 52, 45, 42}},
			},
		},
		{
			"type": "chart", "title": "Errors by route", "chart_type": "rank",
			"items": []any{map[string]any{"label": "/api/pay", "value": 42}},
		},
		{
			"type": "callout", "tone": "warn", "title": "Heads up", "body": "Migration adds a table.",
			"link": map[string]any{"label": "Docs", "url": "https://example.com/docs"},
		},
		{
			"type": "key_value", "title": "Trace",
			"items": []any{map[string]any{"label": "Trace ID", "value": "tr_123", "mono": true, "copyable": true}},
		},
		{
			"type": "checklist", "title": "Release gate", "interactive": true,
			"items": []any{
				map[string]any{"id": "c1", "label": "Migrations verified"},
				map[string]any{"id": "c2", "label": "Rollback tested"},
			},
		},
		{
			"type": "timeline", "title": "Incident",
			"items": []any{map[string]any{"time": "14:02", "title": "Spike detected", "tone": "err"}},
		},
		{
			"type": "diff", "title": "Config update",
			"files": []any{map[string]any{"path": "deploy.yaml", "added": 2, "removed": 1, "patch": "-replicas: 1\n+replicas: 3"}},
		},
		{"type": "collapsible", "title": "Full trace", "badge": "12 lines", "body": "stack trace"},
		{
			"type": "tabs",
			"items": []any{
				map[string]any{"label": "Go", "body": "```go\nfmt.Println(1)\n```"},
				map[string]any{"label": "TS", "body": "```ts\nconsole.log(1)\n```"},
			},
		},
	}

	got, err := NormalizeBlocks(blocks)
	if err != nil {
		t.Fatalf("NormalizeBlocks failed: %v", err)
	}
	if len(got) != len(blocks) {
		t.Fatalf("got %d blocks, want %d", len(got), len(blocks))
	}
	if got[0]["id"] != "blk_1" || got[15]["id"] != "blk_16" {
		t.Fatalf("unexpected generated block ids: %v, %v", got[0]["id"], got[15]["id"])
	}

	excerpt := SummarizeBlocksExcerpt(got)
	if !strings.Contains(excerpt, "[Card]") {
		t.Fatalf("unexpected excerpt: %q", excerpt)
	}

	raw, _ := json.Marshal(got)
	summary := SummarizeBlocksForPrompt(raw)
	if !strings.Contains(summary, "交互表单") || !strings.Contains(summary, "监控卡") {
		t.Fatalf("unexpected prompt summary:\n%s", summary)
	}
}

func TestNormalizeBlocksRejectsUnsafeURLAndBadInput(t *testing.T) {
	cases := []struct {
		name  string
		block MessageBlock
	}{
		{"unsupported type", MessageBlock{"type": "script"}},
		{"javascript link in action", MessageBlock{
			"type":  "actions",
			"items": []any{map[string]any{"label": "Click", "kind": "link", "url": "javascript:alert(1)"}},
		}},
		{"form without fields", MessageBlock{"type": "form", "title": "Empty", "fields": []any{}}},
		{"slider min > max", MessageBlock{
			"type": "form", "title": "Bad",
			"fields": []any{map[string]any{"name": "n", "label": "N", "type": "slider", "min": 10, "max": 5}},
		}},
		{"tabs need at least 2", MessageBlock{
			"type":  "tabs",
			"items": []any{map[string]any{"label": "Only one", "body": "hi"}},
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := NormalizeBlocks([]MessageBlock{tc.block}); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
}

func TestNormalizeMessageInputAllowsBlocksWithoutBody(t *testing.T) {
	in := MessageInput{
		Blocks: []MessageBlock{
			{"type": "entity_card", "kind": "app", "target_id": "app-1"},
		},
	}
	if err := normalizeMessageInput(&in); err != nil {
		t.Fatalf("expected blocks-only message to pass: %v", err)
	}
	if in.BodyFormat != "markdown" {
		t.Fatalf("body_format = %q, want markdown", in.BodyFormat)
	}
}

func TestValidateInteractionSubmissions(t *testing.T) {
	blocks, err := NormalizeBlocks([]MessageBlock{
		{
			"id": "f1", "type": "form", "title": "Deploy params", "allow_cancel": true,
			"fields": []any{
				map[string]any{
					"name": "strategy", "label": "Strategy", "type": "radio", "required": true,
					"options": []any{
						map[string]any{"value": "canary", "label": "Canary"},
						map[string]any{"value": "full", "label": "Full"},
					},
				},
				map[string]any{"name": "replicas", "label": "Replicas", "type": "number", "min": 1, "max": 10},
				map[string]any{"name": "notify", "label": "Notify", "type": "toggle"},
			},
		},
		{
			"id": "c1", "type": "confirm", "title": "Drop staging", "confirm_text": "staging",
		},
		{
			"id": "k1", "type": "checklist", "title": "Verify", "interactive": true,
			"items": []any{
				map[string]any{"id": "a", "label": "Unit tests"},
				map[string]any{"id": "b", "label": "Screenshots"},
			},
		},
	})
	if err != nil {
		t.Fatalf("setup normalize: %v", err)
	}

	// Missing required field fails.
	if _, _, err := validateInteractionPayload("form", blocks[0], map[string]any{"values": map[string]any{}}); err == nil {
		t.Fatal("expected missing required field error")
	}

	// Valid form submission succeeds.
	payload, body, err := validateInteractionPayload("form", blocks[0], map[string]any{
		"values": map[string]any{"strategy": "canary", "replicas": 3, "notify": true},
	})
	if err != nil {
		t.Fatalf("valid form submission failed: %v", err)
	}
	if !strings.Contains(body, "Canary") || !strings.Contains(body, "3") {
		t.Fatalf("unexpected form reply body: %q", body)
	}
	if vals, _ := mapVal(payload["values"]); vals["strategy"] != "canary" {
		t.Fatalf("unexpected normalized values: %v", payload)
	}

	// Confirm text mismatch fails.
	if _, _, err := validateInteractionPayload("confirm", blocks[1], map[string]any{
		"decision": "confirmed", "confirm_text": "wrong",
	}); err == nil {
		t.Fatal("expected confirm_text mismatch error")
	}
	// Confirm match succeeds.
	_, confirmBody, err := validateInteractionPayload("confirm", blocks[1], map[string]any{
		"decision": "confirmed", "confirm_text": "staging",
	})
	if err != nil || !strings.Contains(confirmBody, "已确认") {
		t.Fatalf("valid confirm failed: err=%v body=%q", err, confirmBody)
	}

	// Checklist submission succeeds.
	_, checkBody, err := validateInteractionPayload("checklist", blocks[2], map[string]any{
		"checked": []any{"a"},
	})
	if err != nil || !strings.Contains(checkBody, "1/2") {
		t.Fatalf("valid checklist failed: err=%v body=%q", err, checkBody)
	}
}
