package topic

import (
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestDeriveQuoteExcerpt(t *testing.T) {
	attID := uuid.NewString()
	raw := "## Heading\n\nCheck ![diagram](attachment:" + attID + ") and [spec.pdf](attachment:" + attID + ") with `snake_case_var`.\n\n```go\nfmt.Println(\"hidden\")\n```"
	got := deriveQuoteExcerpt(raw, "markdown", nil)
	if strings.Contains(got, "attachment:") {
		t.Fatalf("excerpt must not retain raw attachment ref: %q", got)
	}
	if !strings.Contains(got, "snake_case_var") {
		t.Fatalf("excerpt should preserve snake_case identifiers: %q", got)
	}
	if !strings.Contains(got, "spec.pdf") {
		t.Fatalf("excerpt should preserve attachment label: %q", got)
	}

	if got := deriveQuoteExcerpt("should be ignored", "attachment_only", nil); got != "" {
		t.Fatalf("attachment_only excerpt = %q, want empty", got)
	}

	blocks := []byte(`[{"id":"b1","type":"callout","title":"Release Gate","body":"Confirm rollout"}]`)
	if got := deriveQuoteExcerpt("", "markdown", blocks); got != "Release Gate" {
		t.Fatalf("blocks fallback excerpt = %q, want %q", got, "Release Gate")
	}

	long := strings.Repeat("测", maxQuoteExcerptRunes+20)
	trimmed := deriveQuoteExcerpt(long, "markdown", nil)
	if !strings.HasSuffix(trimmed, "…") {
		t.Fatalf("expected ellipsis suffix, got %q", trimmed)
	}
	if len([]rune(trimmed)) != maxQuoteExcerptRunes {
		t.Fatalf("rune length = %d, want %d", len([]rune(trimmed)), maxQuoteExcerptRunes)
	}
}

func TestExtractQuoteLocator(t *testing.T) {
	targetID := uuid.NewString()
	msg := Message{
		Meta: map[string]any{
			metaReplyToMessageID: targetID,
			metaReplyToSequence:  float64(7),
			"run_id":             "run-1",
		},
	}
	loc, ok := extractQuoteLocator(&msg)
	if !ok || loc.MessageID != targetID || loc.Sequence != 7 {
		t.Fatalf("got (%+v, %v), want id=%s seq=7", loc, ok, targetID)
	}
	if _, exists := msg.Meta[metaReplyToMessageID]; exists {
		t.Fatalf("internal quote id should be removed from meta")
	}
	if msg.Meta["run_id"] != "run-1" {
		t.Fatalf("unrelated meta keys should be preserved: %+v", msg.Meta)
	}

	onlyQuote := Message{
		Meta: map[string]any{
			metaReplyToMessageID: targetID,
			metaReplyToSequence:  int64(3),
		},
	}
	if _, ok := extractQuoteLocator(&onlyQuote); !ok {
		t.Fatal("expected locator")
	}
	if onlyQuote.Meta != nil {
		t.Fatalf("empty meta after extraction should become nil, got %+v", onlyQuote.Meta)
	}
}

func TestNormalizeMessageInputReplyToUUID(t *testing.T) {
	in := MessageInput{
		BodyFormat:       "markdown",
		Body:             "Following up",
		ReplyToMessageID: "not-a-uuid",
	}
	if err := normalizeMessageInput(&in); err == nil {
		t.Fatal("expected invalid_uuid error for malformed reply_to_message_id")
	}

	validID := uuid.NewString()
	in = MessageInput{
		BodyFormat:       "markdown",
		Body:             "Following up",
		ReplyToMessageID: "  " + validID + "  ",
	}
	if err := normalizeMessageInput(&in); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if in.ReplyToMessageID != validID {
		t.Fatalf("ReplyToMessageID = %q, want %q", in.ReplyToMessageID, validID)
	}
}
