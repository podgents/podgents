package bot

import (
	"testing"
	"time"

	"github.com/podgents/podgents/server/internal/agent"
)

// TestDeriveStatePrecedence checks every pair along the priority order:
// disabled > offline > working > queued > needs_you > budget_reached > paused > sleeping.
func TestDeriveStatePrecedence(t *testing.T) {
	allActive := StateFacts{
		AgentEnabled:     true,
		AgentArchived:    false,
		BotEnabled:       true,
		Offline:          true,
		Working:          true,
		Queued:           true,
		PendingApprovals: 2,
		DailyWakeLimit:   10,
		TodayWakeCount:   10,
		DailyTokenBudget: 1000,
		TodayTokenUsage:  1500,
		AutonomyPaused:   true,
	}

	cases := []struct {
		name   string
		mutate func(*StateFacts)
		want   string
	}{
		{
			name:   "agent disabled wins over all",
			mutate: func(f *StateFacts) { f.AgentEnabled = false },
			want:   StateDisabled,
		},
		{
			name:   "agent archived wins over all",
			mutate: func(f *StateFacts) { f.AgentArchived = true },
			want:   StateDisabled,
		},
		{
			name:   "bot disabled wins over all",
			mutate: func(f *StateFacts) { f.BotEnabled = false },
			want:   StateDisabled,
		},
		{
			name:   "offline wins over working and below",
			mutate: func(*StateFacts) {},
			want:   StateOffline,
		},
		{
			name:   "working wins over queued and below",
			mutate: func(f *StateFacts) { f.Offline = false },
			want:   StateWorking,
		},
		{
			name:   "queued wins over needs_you and below",
			mutate: func(f *StateFacts) { f.Offline = false; f.Working = false },
			want:   StateQueued,
		},
		{
			name:   "needs_you wins over budget_reached and below",
			mutate: func(f *StateFacts) { f.Offline = false; f.Working = false; f.Queued = false },
			want:   StateNeedsYou,
		},
		{
			name: "budget_reached by wake count wins over paused",
			mutate: func(f *StateFacts) {
				f.Offline = false
				f.Working = false
				f.Queued = false
				f.PendingApprovals = 0
				f.DailyTokenBudget = 0
			},
			want: StateBudgetReached,
		},
		{
			name: "budget_reached by token usage wins over paused",
			mutate: func(f *StateFacts) {
				f.Offline = false
				f.Working = false
				f.Queued = false
				f.PendingApprovals = 0
				f.TodayWakeCount = 0
			},
			want: StateBudgetReached,
		},
		{
			name: "paused wins over sleeping",
			mutate: func(f *StateFacts) {
				f.Offline = false
				f.Working = false
				f.Queued = false
				f.PendingApprovals = 0
				f.TodayWakeCount = 3
				f.TodayTokenUsage = 100
			},
			want: StatePaused,
		},
		{
			name: "sleeping when nothing else active",
			mutate: func(f *StateFacts) {
				f.Offline = false
				f.Working = false
				f.Queued = false
				f.PendingApprovals = 0
				f.TodayWakeCount = 3
				f.TodayTokenUsage = 100
				f.AutonomyPaused = false
			},
			want: StateSleeping,
		},
		{
			name: "zero limits mean unlimited",
			mutate: func(f *StateFacts) {
				f.Offline = false
				f.Working = false
				f.Queued = false
				f.PendingApprovals = 0
				f.DailyWakeLimit = 0
				f.DailyTokenBudget = 0
				f.TodayWakeCount = 999
				f.TodayTokenUsage = 999999
				f.AutonomyPaused = false
			},
			want: StateSleeping,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			facts := allActive
			tc.mutate(&facts)
			if got := DeriveState(facts); got != tc.want {
				t.Fatalf("DeriveState() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestNormalizeQuietHours(t *testing.T) {
	got, err := NormalizeQuietHours(QuietHours{})
	if err != nil {
		t.Fatalf("defaults failed: %v", err)
	}
	if got.Start != DefaultQuietStart || got.End != DefaultQuietEnd || got.Timezone != DefaultQuietTimezone || got.Enabled {
		t.Fatalf("unexpected defaults: %+v", got)
	}

	if _, err := NormalizeQuietHours(QuietHours{Enabled: true, Start: "25:00", End: "08:00", Timezone: "UTC"}); err == nil {
		t.Fatal("expected error for invalid start HH:MM")
	}
	if _, err := NormalizeQuietHours(QuietHours{Enabled: true, Start: "22:00", End: "08:60", Timezone: "UTC"}); err == nil {
		t.Fatal("expected error for invalid end HH:MM")
	}
	if _, err := NormalizeQuietHours(QuietHours{Enabled: true, Start: "22:00", End: "08:00", Timezone: "Mars/Olympus"}); err == nil {
		t.Fatal("expected error for invalid timezone")
	}
	if _, err := NormalizeQuietHours(QuietHours{Enabled: true, Start: "22:00", End: "22:00", Timezone: "UTC"}); err == nil {
		t.Fatal("expected error for empty enabled window")
	}
	// Disabled window allows identical start and end.
	if _, err := NormalizeQuietHours(QuietHours{Enabled: false, Start: "22:00", End: "22:00", Timezone: "UTC"}); err != nil {
		t.Fatalf("disabled identical window should be allowed: %v", err)
	}
}

func TestIsInQuietHours(t *testing.T) {
	shanghai, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatalf("load Asia/Shanghai: %v", err)
	}
	overnight := QuietHours{Enabled: true, Start: "22:00", End: "08:00", Timezone: "Asia/Shanghai"}

	// 23:30 local -> inside, ends next morning 08:00 local.
	lateNight := time.Date(2026, 5, 1, 23, 30, 0, 0, shanghai).UTC()
	in, end := IsInQuietHours(overnight, lateNight)
	if !in {
		t.Fatal("expected 23:30 local to be in overnight quiet hours")
	}
	wantEnd := time.Date(2026, 5, 2, 8, 0, 0, 0, shanghai).UTC()
	if !end.Equal(wantEnd) {
		t.Fatalf("end = %s, want %s", end, wantEnd)
	}

	// 07:59 local -> inside, ends same day 08:00 local.
	earlyMorning := time.Date(2026, 5, 2, 7, 59, 0, 0, shanghai).UTC()
	in, end = IsInQuietHours(overnight, earlyMorning)
	if !in || !end.Equal(wantEnd) {
		t.Fatalf("07:59 local: in=%v end=%s, want true %s", in, end, wantEnd)
	}

	// 08:00 local -> half-open boundary, outside.
	boundaryEnd := time.Date(2026, 5, 2, 8, 0, 0, 0, shanghai).UTC()
	if in, _ := IsInQuietHours(overnight, boundaryEnd); in {
		t.Fatal("08:00 local must be outside [22:00, 08:00)")
	}

	// 12:00 local -> outside.
	noon := time.Date(2026, 5, 2, 12, 0, 0, 0, shanghai).UTC()
	if in, _ := IsInQuietHours(overnight, noon); in {
		t.Fatal("12:00 local must be outside overnight quiet hours")
	}

	// Same-day window [13:00, 15:00).
	sameDay := QuietHours{Enabled: true, Start: "13:00", End: "15:00", Timezone: "UTC"}
	if in, end := IsInQuietHours(sameDay, time.Date(2026, 5, 2, 13, 0, 0, 0, time.UTC)); !in || end.Hour() != 15 {
		t.Fatalf("13:00 UTC: in=%v end=%s", in, end)
	}
	if in, _ := IsInQuietHours(sameDay, time.Date(2026, 5, 2, 15, 0, 0, 0, time.UTC)); in {
		t.Fatal("15:00 UTC must be outside [13:00, 15:00)")
	}

	// Disabled window is always outside.
	disabled := overnight
	disabled.Enabled = false
	if in, _ := IsInQuietHours(disabled, lateNight); in {
		t.Fatal("disabled quiet hours must never match")
	}
}

func TestDayWindowAndBrowserSessionName(t *testing.T) {
	// 2026-05-01 16:30 UTC is 2026-05-02 00:30 Asia/Shanghai.
	now := time.Date(2026, 5, 1, 16, 30, 0, 0, time.UTC)
	start, end := DayWindow("Asia/Shanghai", now)
	wantStart := time.Date(2026, 5, 1, 16, 0, 0, 0, time.UTC)
	wantEnd := time.Date(2026, 5, 2, 16, 0, 0, 0, time.UTC)
	if !start.Equal(wantStart) || !end.Equal(wantEnd) {
		t.Fatalf("DayWindow = [%s, %s), want [%s, %s)", start, end, wantStart, wantEnd)
	}

	if got := BrowserSessionName("A9EBA0C2-08F3-443A-AED5-EAF671EFE03B"); got != "bot-a9eba0c208f3" {
		t.Fatalf("BrowserSessionName = %q, want bot-a9eba0c208f3", got)
	}
	if got := BrowserSessionName("  "); got != "bot" {
		t.Fatalf("empty BrowserSessionName = %q, want bot", got)
	}
}

func TestIsAgentOffline(t *testing.T) {
	if !IsAgentOffline(agent.Agent{}) {
		t.Fatal("agent without runtime must be offline")
	}
	if IsAgentOffline(agent.Agent{Runtime: &agent.RuntimeSummary{MachineState: "online"}}) {
		t.Fatal("online unblocked agent must not be offline")
	}
	if !IsAgentOffline(agent.Agent{Runtime: &agent.RuntimeSummary{MachineState: "online", Blockers: []agent.RuntimeBlocker{{Field: "tool", Reason: "auth_missing"}}}}) {
		t.Fatal("blocked agent must be offline")
	}
	// Pool with one disabled online slot and one offline enabled slot -> offline.
	poolOffline := agent.Agent{
		RuntimePool: agent.RuntimePool{
			Slots: []agent.RuntimeSlot{
				{ID: "s1", Enabled: false, Runtime: &agent.RuntimeSummary{MachineState: "online"}},
				{ID: "s2", Enabled: true, Runtime: &agent.RuntimeSummary{MachineState: "offline"}},
			},
		},
	}
	if !IsAgentOffline(poolOffline) {
		t.Fatal("pool with no enabled online slot must be offline")
	}
	// Pool with at least one enabled online unblocked slot -> online.
	poolOnline := agent.Agent{
		RuntimePool: agent.RuntimePool{
			Slots: []agent.RuntimeSlot{
				{ID: "s1", Enabled: true, Runtime: &agent.RuntimeSummary{MachineState: "offline"}},
				{ID: "s2", Enabled: true, Runtime: &agent.RuntimeSummary{MachineState: "online"}},
			},
		},
	}
	if IsAgentOffline(poolOnline) {
		t.Fatal("pool with an enabled online unblocked slot must be online")
	}
}

func TestDeriveStateWithPendingTakeoversAndSessionValidation(t *testing.T) {
	base := StateFacts{AgentEnabled: true, BotEnabled: true}
	if got := DeriveState(StateFacts{AgentEnabled: true, BotEnabled: true, PendingTakeovers: 1}); got != StateNeedsYou {
		t.Fatalf("DeriveState with pending takeover = %q, want %q", got, StateNeedsYou)
	}
	// Working and queued retain higher precedence than needs_you; needs_you outranks budget_reached and paused.
	if got := DeriveState(StateFacts{AgentEnabled: true, BotEnabled: true, Working: true, PendingTakeovers: 1}); got != StateWorking {
		t.Fatalf("working + takeover = %q, want %q", got, StateWorking)
	}
	if got := DeriveState(StateFacts{AgentEnabled: true, BotEnabled: true, Queued: true, PendingTakeovers: 1}); got != StateQueued {
		t.Fatalf("queued + takeover = %q, want %q", got, StateQueued)
	}
	if got := DeriveState(StateFacts{AgentEnabled: true, BotEnabled: true, PendingTakeovers: 1, AutonomyPaused: true, DailyWakeLimit: 1, TodayWakeCount: 1}); got != StateNeedsYou {
		t.Fatalf("takeover + paused + budget = %q, want %q", got, StateNeedsYou)
	}
	if got := DeriveState(base); got != StateSleeping {
		t.Fatalf("idle = %q, want %q", got, StateSleeping)
	}

	for _, valid := range []string{"bot-a9eba0c208f3", "login_1.prod", "A"} {
		if !ValidateBrowserSessionName(valid) {
			t.Fatalf("expected valid session name %q", valid)
		}
	}
	for _, bad := range []string{"", "../etc", "a/b", ".hidden", "-dash", "has space", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"} {
		if ValidateBrowserSessionName(bad) {
			t.Fatalf("expected invalid session name %q", bad)
		}
	}
}
