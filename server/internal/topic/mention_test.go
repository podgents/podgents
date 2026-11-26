package topic

import "testing"

// An agent's final reply is body-only; an @name in the body is its only way to ask a member to respond.
// Parsing matches the UI input: writing @name counts as a mention, with no other syntax inferred.
func TestMatchBodyMentions(t *testing.T) {
	participants := []Participant{
		{Kind: "user", ID: "user-chen", Name: "陈晨"},
		{Kind: "agent", ID: "agent-dev", Name: "后端开发"},
		{Kind: "agent", ID: "agent-short", Name: "开发"},
		{Kind: "agent", ID: "agent-review", Name: "Static Reviewer"},
	}
	cases := []struct {
		name string
		body string
		want []string
	}{
		{name: "no at sign", body: "迁移顺序没问题。", want: nil},
		{name: "single mention", body: "@陈晨 今晚发 v2.3，看看风险。", want: []string{"user-chen"}},
		{
			name: "longest name wins",
			body: "@后端开发 这条按你的方案走。",
			want: []string{"agent-dev"},
		},
		{
			name: "mention at end of line",
			body: "回滚方案呢？@Static Reviewer",
			want: []string{"agent-review"},
		},
		{
			name: "each member once",
			body: "@陈晨 @陈晨 请确认；@后端开发 你跟进。",
			want: []string{"user-chen", "agent-dev"},
		},
		{
			name: "mention of a non participant is ignored",
			body: "@运维助手 帮忙看一下。",
			want: nil,
		},
		{
			name: "plain at sign does not mention anyone",
			body: "邮箱是 ops@example.dev。",
			want: nil,
		},
	}
	for _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			got := matchBodyMentions(item.body, participants)
			if len(got) != len(item.want) {
				t.Fatalf("matchBodyMentions(%q) = %v, want %v", item.body, got, item.want)
			}
			for index := range item.want {
				if got[index] != item.want[index] {
					t.Fatalf("matchBodyMentions(%q) = %v, want %v", item.body, got, item.want)
				}
			}
		})
	}
}

// No matching is done for no participants or an empty body, and it does not panic.
func TestMatchBodyMentionsDegenerateInput(t *testing.T) {
	if got := matchBodyMentions("", []Participant{{Kind: "user", ID: "u1", Name: "陈晨"}}); got != nil {
		t.Fatalf("empty body = %v", got)
	}
	if got := matchBodyMentions("@陈晨", nil); got != nil {
		t.Fatalf("no participants = %v", got)
	}
	// Members with blank names must not match @ mentions (otherwise anything after "@" would match).
	if got := matchBodyMentions("@ 随便", []Participant{{Kind: "user", ID: "u1", Name: "  "}}); got != nil {
		t.Fatalf("blank name = %v", got)
	}
}

