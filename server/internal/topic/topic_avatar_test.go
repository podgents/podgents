package topic

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRenderTopicRowCopiesParticipantAvatars(t *testing.T) {
	svc := &Service{}
	row := topicRow{
		ID:          "t1",
		WorkspaceID: "w1",
		Title:       "Avatar check",
		Visibility:  "public",
		Mode:        "free",
		Status:      "in_progress",
		OwnerKind:   "agent",
		OwnerID:     "a1",
		CreatorKind: "user",
		CreatorID:   "u1",
	}
	participants := []Participant{
		{Kind: "agent", ID: "a1", Name: "NeonX", Avatar: "set:agent:agent-16-heart-amber", Role: "owner"},
		{Kind: "user", ID: "u1", Name: "Alice", Avatar: "", Role: "member"},
	}

	got := svc.renderTopicRow(row, participants)
	if got.Owner.Avatar != "set:agent:agent-16-heart-amber" {
		t.Fatalf("owner avatar = %q, want set:agent:agent-16-heart-amber", got.Owner.Avatar)
	}
	if got.Creator.Avatar != "" {
		t.Fatalf("creator avatar = %q, want empty", got.Creator.Avatar)
	}

	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("marshal topic: %v", err)
	}
	if !strings.Contains(string(raw), `"avatar":"set:agent:agent-16-heart-amber"`) {
		t.Fatalf("expected agent avatar in json: %s", raw)
	}
	if strings.Contains(string(raw), `"avatar":""`) {
		t.Fatalf("empty avatar should be omitted from json: %s", raw)
	}
}
