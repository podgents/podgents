package modelquota

import (
	"strings"
	"testing"
	"time"
)

// TestWindowForRollsBackToNow pins the rolling windows: a limit never resets at a local
// midnight, it ages out from the measured instant.
func TestWindowForRollsBackToNow(t *testing.T) {
	now := time.Date(2026, 11, 17, 10, 0, 0, 0, time.UTC)
	cases := map[string]time.Duration{
		PeriodDay:   24 * time.Hour,
		PeriodWeek:  7 * 24 * time.Hour,
		PeriodMonth: 30 * 24 * time.Hour,
	}
	for period, span := range cases {
		window, err := WindowFor(period, now)
		if err != nil {
			t.Fatalf("%s: %v", period, err)
		}
		if window.To != now || window.From != now.Add(-span) {
			t.Errorf("%s window = %v..%v, want %v..%v", period, window.From, window.To, now.Add(-span), now)
		}
	}
	if _, err := WindowFor("year", now); err == nil {
		t.Fatal("unsupported period must fail")
	}
}

// TestNormalizeDefaultsAndBounds keeps the stored policy predictable and rejects values the
// database or the runtime could not use.
func TestNormalizeDefaultsAndBounds(t *testing.T) {
	policy, err := normalize(Write{})
	if err != nil {
		t.Fatalf("defaults: %v", err)
	}
	if policy.Mode != ModePerMember || policy.Period != PeriodMonth || policy.TokenLimit != 0 || policy.Enabled {
		t.Errorf("unexpected defaults: %+v", policy)
	}

	for name, write := range map[string]Write{
		"mode":         {Mode: "team", Period: PeriodDay},
		"period":       {Mode: ModePerMember, Period: "year"},
		"negative":     {Mode: ModePerMember, Period: PeriodDay, TokenLimit: -1},
		"too_large":    {Mode: ModePerMember, Period: PeriodDay, TokenLimit: MaxTokenLimit + 1},
		"duplicate":    {Mode: ModePerMember, Period: PeriodDay, Overrides: []Override{{UserID: "u-1"}, {UserID: "u-1"}}},
		"missing_user": {Mode: ModePerMember, Period: PeriodDay, Overrides: []Override{{TokenLimit: 10}}},
	} {
		if _, err := normalize(write); err == nil {
			t.Errorf("%s: want invalid_argument", name)
		}
	}
}

// TestBuildViewKeepsLimitsAndFormerMembers checks the table contract: output is ordered by
// usage, overrides mark their row, shared mode has no member caps, and former members' usage
// still counts toward the totals.
func TestBuildViewKeepsLimitsAndFormerMembers(t *testing.T) {
	policy := Policy{
		Enabled: true, Mode: ModePerMember, Period: PeriodMonth, TokenLimit: 1000,
		Overrides: []Override{{UserID: "u-2", TokenLimit: 500}},
	}
	window := Window{From: time.Unix(0, 0).UTC(), To: time.Unix(3600, 0).UTC()}
	members := []MemberUsage{{UserID: "u-1", Name: "Ada"}, {UserID: "u-2", Name: "Bob"}}
	usage := map[string]userUsage{
		"u-1": {name: "Ada", input: 100, output: 50, attempts: 2, samples: 2},
		"u-2": {name: "Bob", input: 400, output: 200, attempts: 1, samples: 0},
		"u-3": {name: "Gone", input: 30, output: 20, attempts: 1, samples: 1},
	}
	view := buildView(policy, window, members, usage, nil)
	if view.Totals.TotalTokens != 800 || view.Totals.InputTokens != 530 || view.Totals.Attempts != 4 {
		t.Fatalf("totals = %+v", view.Totals)
	}
	if len(view.Members) != 3 || view.Members[0].UserID != "u-2" {
		t.Fatalf("members must be ordered by usage and include former members: %+v", view.Members)
	}
	if view.Members[0].TokenLimit != 500 || !view.Members[0].Override {
		t.Errorf("override row = %+v", view.Members[0])
	}
	if view.Members[1].TokenLimit != 1000 || view.Members[1].Override {
		t.Errorf("default row = %+v", view.Members[1])
	}

	shared := buildView(Policy{Enabled: true, Mode: ModeShared, Period: PeriodDay, TokenLimit: 5000},
		window, members, usage, nil)
	for _, row := range shared.Members {
		if row.TokenLimit != 0 {
			t.Errorf("shared mode must not expose member caps: %+v", row)
		}
	}
}

// TestDecisionDetail keeps the stored failure detail machine-readable and bounded.
func TestDecisionDetail(t *testing.T) {
	detail := Decision{
		Mode: ModeShared, Period: PeriodDay, Used: 1234, Limit: 1000,
		WindowFrom: time.Date(2026, 11, 16, 10, 0, 0, 0, time.UTC),
	}.Detail()
	for _, fragment := range []string{"used=1234", "limit=1000", "mode=shared", "period=day", "since=2026-11-16T10:00:00Z"} {
		if !strings.Contains(detail, fragment) {
			t.Errorf("detail %q missing %q", detail, fragment)
		}
	}
}
