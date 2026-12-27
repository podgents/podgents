package topic

import (
	"strings"
	"testing"
)

func TestRoutingContextExcludesWithdrawnMessages(t *testing.T) {
	f := newCollabFixture(t, "routing_withdrawal")
	id := f.parent(t, "public").ID
	actor := UserActor(f.userID)
	msg, err := f.svc.PostMessage(f.ctx, f.workspace, id, actor, MessageInput{
		BodyFormat: "markdown", Body: "withdraw this instruction", Mentions: []string{f.agentA},
	}, RequestMeta{})
	if err != nil {
		t.Fatal(err)
	}
	check := func(visible bool) {
		t.Helper()
		contextText, err := f.svc.routingContext(f.ctx, f.workspace, id, "handoff note")
		if err != nil || !strings.Contains(contextText, "parent task") || !strings.Contains(contextText, "handoff note") || strings.Contains(contextText, msg.Body) != visible {
			t.Fatalf("routing context = %q, err = %v, want message visible = %v", contextText, err, visible)
		}
	}
	check(true)
	if _, err := f.svc.WithdrawMessage(f.ctx, f.workspace, id, msg.ID, actor, RequestMeta{}); err != nil {
		t.Fatal(err)
	}
	check(false)
}
