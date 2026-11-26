package topic

import (
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// TestMessageInputValidation covers message boundaries: empty body, attachment-only mode, oversized body, and invalid format.
func TestMessageInputValidation(t *testing.T) {
	cases := []struct {
		name  string
		input MessageInput
		ok    bool
		field string
	}{
		{"markdown body", MessageInput{BodyFormat: "markdown", Body: "hello"}, true, ""},
		{"default format", MessageInput{Body: "hello"}, true, ""},
		{"empty body", MessageInput{BodyFormat: "markdown"}, false, "body"},
		{"attachment only without attachment", MessageInput{BodyFormat: "attachment_only"}, false, "body_format"},
		{"attachment only with attachment", MessageInput{BodyFormat: "attachment_only", AttachmentIDs: []string{"f"}}, true, ""},
		{"invalid format", MessageInput{BodyFormat: "html", Body: "x"}, false, "body_format"},
		{"too long", MessageInput{BodyFormat: "markdown", Body: strings.Repeat("字", maxBodyRunes+1)}, false, "body"},
	}
	for _, tc := range cases {
		in := tc.input
		err := normalizeMessageInput(&in)
		if tc.ok {
			if err != nil {
				t.Errorf("%s: unexpected error %v", tc.name, err)
			}
			if in.BodyFormat == "" {
				t.Errorf("%s: default body format not applied", tc.name)
			}
			continue
		}
		if err == nil {
			t.Errorf("%s: expected error", tc.name)
			continue
		}
		var apiErr v1.APIError
		if !errors.As(err, &apiErr) || apiErr.Code != v1.ErrInvalidArgument {
			t.Errorf("%s: expected invalid_argument, got %v", tc.name, err)
		}
		if tc.field != "" {
			if got, _ := apiErr.Details["field"].(string); got != tc.field {
				t.Errorf("%s: field = %q, want %q", tc.name, got, tc.field)
			}
		}
	}
}

// TestExplicitTriggerClassification verifies ending a round cancels only unstarted free responses, while work with any explicit trigger is kept even if pending.
func TestExplicitTriggerClassification(t *testing.T) {
	cases := []struct {
		triggers []string
		explicit bool
	}{
		{[]string{TriggerFree}, false},
		{[]string{TriggerFree, TriggerFree}, false},
		{[]string{TriggerMention}, true},
		{[]string{TriggerGroupFirst}, true},
		{[]string{TriggerGroupHandoff}, true},
		{[]string{TriggerAutomation}, true},
		{[]string{TriggerStart}, true},
		{[]string{"direct"}, true},
		{[]string{TriggerFree, TriggerMention}, true},
		{[]string{TriggerFree, TriggerGroupHandoff}, true},
	}
	for _, tc := range cases {
		if got := hasExplicitTrigger(tc.triggers); got != tc.explicit {
			t.Errorf("%v: explicit = %v, want %v", tc.triggers, got, tc.explicit)
		}
	}
}

// TestTopicCursorRoundTrip covers pagination cursors: invalid cursors are rejected and valid ones round-trip.
func TestTopicCursorRoundTrip(t *testing.T) {
	createdAt := mustTime(t, "2026-11-04T02:03:04.123456789Z")
	id := "0b8c5b3a-4e3c-4b5e-9f3a-2b1c0d9e8f7a"
	cursor := encodeCursor(false, createdAt, id)
	gotPinned, gotTime, gotID, err := decodeCursor(cursor)
	if err != nil {
		t.Fatalf("decode cursor: %v", err)
	}
	if gotPinned || gotID != id || !gotTime.Equal(createdAt) {
		t.Fatalf("cursor round trip = %v %v %s", gotPinned, gotTime, gotID)
	}
	// Pinned cursors must round-trip; otherwise paging can skip between pinned and unpinned segments.
	pinnedCursor := encodeCursor(true, createdAt, id)
	if pinned, _, _, err := decodeCursor(pinnedCursor); err != nil || !pinned {
		t.Fatalf("pinned cursor round trip = %v %v", pinned, err)
	}
	// Legacy two-part cursors (created_at|id) remain readable and are treated as unpinned.
	legacy := base64.RawURLEncoding.EncodeToString([]byte(createdAt.Format(time.RFC3339Nano) + "|" + id))
	if pinned, gotTime, gotID, err := decodeCursor(legacy); err != nil || pinned || gotID != id || !gotTime.Equal(createdAt) {
		t.Fatalf("legacy cursor = %v %v %s %v", pinned, gotTime, gotID, err)
	}
	for _, bad := range []string{"", "not-base64", "bm90LWEtY3Vyc29y", "x|" + createdAt.Format(time.RFC3339Nano) + "|" + id} {
		if _, _, _, err := decodeCursor(bad); err == nil {
			t.Errorf("cursor %q must be rejected", bad)
		}
	}
}

// TestGroupWriteAllowsOptionalHandler ensures empty routing rules and empty first handlers are valid, not invalid Agent IDs.
func mustTime(t *testing.T, value string) time.Time {
	t.Helper()
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		t.Fatalf("parse time: %v", err)
	}
	return parsed
}

func TestGroupWriteAllowsOptionalHandler(t *testing.T) {
	in := GroupWrite{Name: "研发群", Members: []string{"0b8c5b3a-4e3c-4b5e-9f3a-2b1c0d9e8f7a"}}
	if err := normalizeGroupWrite(&in); err != nil {
		t.Fatalf("group without first handler must be valid: %v", err)
	}
	in.FirstHandlerAgentID = ""
	in.RoutingRules = nil
	if err := normalizeGroupWrite(&in); err != nil {
		t.Fatalf("group without routing rules must be valid: %v", err)
	}
	if len(in.RoutingRules) != 1 || in.RoutingRules[0].Then.Action != "choose" {
		t.Fatalf("empty rules must become an open choose rule: %+v", in.RoutingRules)
	}
	bad := GroupWrite{Name: "坏群", Members: []string{"not-a-uuid"}}
	if err := normalizeGroupWrite(&bad); err == nil {
		t.Fatal("invalid agent id must be rejected")
	}
	if err := normalizeGroupWrite(&GroupWrite{Name: "空群"}); err == nil {
		t.Fatal("group without members must be rejected")
	}
}

// TestBodyAttachmentRefs covers body attachment references: image and file links are both recognized; only valid file IDs are kept, deduplicated in order of appearance, and other attachment: text is ignored.
func TestBodyAttachmentRefs(t *testing.T) {
	const first = "3f2b9127-5808-70c9-07c9-3f2b91275808"
	const second = "af476bb4-90f0-4760-b9b6-da07ee35e14a"

	cases := []struct {
		name string
		body string
		want []string
	}{
		{"image ref", "看这张\n\n![截图](" + attachmentScheme + first + ")", []string{first}},
		{"file link", "[清单](" + attachmentScheme + second + ")", []string{second}},
		{"both, ordered and deduped",
			"![a](" + attachmentScheme + second + ") [b](" + attachmentScheme + first + ") ![](attachment:" + strings.ToUpper(second) + ")",
			[]string{second, first}},
		{"no ref", "只有正文与 @某人", nil},
		{"broken id ignored", "![x](" + attachmentScheme + "not-a-file-id)", nil},
	}
	for _, tc := range cases {
		got := bodyAttachmentRefs(tc.body)
		if len(got) != len(tc.want) {
			t.Fatalf("%s: refs = %v, want %v", tc.name, got, tc.want)
		}
		for index := range got {
			if got[index] != tc.want[index] {
				t.Fatalf("%s: refs = %v, want %v", tc.name, got, tc.want)
			}
		}
	}
}

// TestMessageInputBodyRefsBecomeAttachments covers merging references into attachments: files referenced in the body join the attachment set like explicit attachment_ids, and attachment_only is valid with only a reference.
func TestMessageInputBodyRefsBecomeAttachments(t *testing.T) {
	const fileID = "3f2b9127-5808-70c9-07c9-3f2b91275808"

	in := MessageInput{Body: "看图：![截图](" + attachmentScheme + fileID + ")"}
	if err := normalizeMessageInput(&in); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(in.AttachmentIDs) != 1 || in.AttachmentIDs[0] != fileID {
		t.Fatalf("attachment ids = %v, want [%s]", in.AttachmentIDs, fileID)
	}
	if len(in.BodyRefs) != 1 || in.BodyRefs[0] != fileID {
		t.Fatalf("body refs = %v, want [%s]", in.BodyRefs, fileID)
	}

	// A duplicate between explicit IDs and references is kept only once.
	again := MessageInput{Body: "![](attachment:" + fileID + ")", AttachmentIDs: []string{fileID}}
	if err := normalizeMessageInput(&again); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(again.AttachmentIDs) != 1 {
		t.Fatalf("dedupe failed: %v", again.AttachmentIDs)
	}

	// attachment_only with only a reference is also a valid message.
	onlyRef := MessageInput{BodyFormat: "attachment_only", Body: "![](attachment:" + fileID + ")"}
	if err := normalizeMessageInput(&onlyRef); err != nil {
		t.Fatalf("attachment_only with body ref: %v", err)
	}

	// References also count toward the attachment limit.
	over := MessageInput{Body: "![](attachment:" + fileID + ")"}
	for index := 0; index <= maxAttachments; index++ {
		over.AttachmentIDs = append(over.AttachmentIDs, uuid.NewString())
	}
	if err := normalizeMessageInput(&over); err == nil {
		t.Fatal("expected too_many_attachments")
	}
}
