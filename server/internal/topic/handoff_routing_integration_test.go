package topic

import (
	"strings"
	"testing"
	"time"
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
	now := time.Now().UTC().Truncate(time.Second).Add(123456789 * time.Nanosecond)
	f.svc.now = func() time.Time { return now }
	for range 2 {
		receipt, err := f.svc.WithdrawMessage(f.ctx, f.workspace, id, msg.ID, actor, RequestMeta{})
		if err != nil {
			t.Fatal(err)
		}
		if receipt.WithdrawnAt == nil || !receipt.WithdrawnAt.Equal(now.Truncate(time.Microsecond)) {
			t.Fatalf("unexpected withdrawal timestamp: %v", receipt.WithdrawnAt)
		}
	}
	check(false)
}
