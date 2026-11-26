package run

import "testing"

// With no content, the prompt tells the agent to output only NO_REPLY; this line must not be treated as a chat message.
// Silence applies only when the entire reply is this token; messages with actual content are unaffected.
func TestIsNoReplyToken(t *testing.T) {
	cases := map[string]bool{
		"NO_REPLY":     true,
		" no_reply\n":  true,
		"\tNo_Reply  ": true,
		"":             false,
		"回滚方案按你说的走。":   false,
		"NO_REPLY 只在我没有补充时用。":  false,
		"我同意回复 NO_REPLY 这个约定。": false,
	}
	for body, want := range cases {
		if got := isNoReplyToken(body); got != want {
			t.Fatalf("isNoReplyToken(%q) = %v, want %v", body, got, want)
		}
	}
}

