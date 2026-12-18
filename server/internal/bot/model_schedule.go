package bot

import (
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/podgents/podgents/server/internal/agent"
)

var (
	hhmmPattern        = regexp.MustCompile(`^([01][0-9]|2[0-3]):([0-5][0-9])$`)
	browserSessionExpr = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)
)

// QuietHours defines a daily recurring window during which autonomous wakeups are skipped.
type QuietHours struct {
	Enabled  bool   `json:"enabled"`
	Start    string `json:"start"`
	End      string `json:"end"`
	Timezone string `json:"timezone"`
}

// DefaultQuietHours returns the default disabled quiet-hours configuration.
func DefaultQuietHours() QuietHours {
	return QuietHours{
		Enabled:  false,
		Start:    DefaultQuietStart,
		End:      DefaultQuietEnd,
		Timezone: DefaultQuietTimezone,
	}
}

// NormalizeQuietHours validates HH:MM bounds and IANA timezone name.
func NormalizeQuietHours(in QuietHours) (QuietHours, error) {
	out := QuietHours{
		Enabled:  in.Enabled,
		Start:    strings.TrimSpace(in.Start),
		End:      strings.TrimSpace(in.End),
		Timezone: strings.TrimSpace(in.Timezone),
	}
	if out.Start == "" {
		out.Start = DefaultQuietStart
	}
	if out.End == "" {
		out.End = DefaultQuietEnd
	}
	if out.Timezone == "" {
		out.Timezone = DefaultQuietTimezone
	}
	if !hhmmPattern.MatchString(out.Start) {
		return QuietHours{}, invalid("quiet_hours.start", "invalid_hhmm")
	}
	if !hhmmPattern.MatchString(out.End) {
		return QuietHours{}, invalid("quiet_hours.end", "invalid_hhmm")
	}
	if _, err := time.LoadLocation(out.Timezone); err != nil {
		return QuietHours{}, invalid("quiet_hours.timezone", "invalid_timezone")
	}
	if out.Enabled && out.Start == out.End {
		return QuietHours{}, invalid("quiet_hours", "empty_window")
	}
	return out, nil
}

func parseMinutesOfDay(hhmm string) (int, bool) {
	parts := hhmmPattern.FindStringSubmatch(strings.TrimSpace(hhmm))
	if len(parts) != 3 {
		return 0, false
	}
	h, _ := strconv.Atoi(parts[1])
	m, _ := strconv.Atoi(parts[2])
	return h*60 + m, true
}

// IsInQuietHours reports whether now falls inside the configured quiet-hours window, and when
// true returns the UTC timestamp at which the current window ends.
func IsInQuietHours(qh QuietHours, now time.Time) (bool, time.Time) {
	if !qh.Enabled {
		return false, time.Time{}
	}
	startMin, okStart := parseMinutesOfDay(qh.Start)
	endMin, okEnd := parseMinutesOfDay(qh.End)
	if !okStart || !okEnd || startMin == endMin {
		return false, time.Time{}
	}
	loc := loadLocationOrUTC(qh.Timezone)
	local := now.In(loc)
	curMin := local.Hour()*60 + local.Minute()
	year, month, day := local.Date()
	endHour, endMinute := endMin/60, endMin%60

	if startMin < endMin {
		if curMin >= startMin && curMin < endMin {
			end := time.Date(year, month, day, endHour, endMinute, 0, 0, loc).UTC()
			return true, end
		}
		return false, time.Time{}
	}
	if curMin >= startMin {
		end := time.Date(year, month, day+1, endHour, endMinute, 0, 0, loc).UTC()
		return true, end
	}
	if curMin < endMin {
		end := time.Date(year, month, day, endHour, endMinute, 0, 0, loc).UTC()
		return true, end
	}
	return false, time.Time{}
}

// DayWindow returns the [start, end) UTC bounds of the current calendar day in timezone.
func DayWindow(timezone string, now time.Time) (time.Time, time.Time) {
	loc := loadLocationOrUTC(timezone)
	local := now.In(loc)
	year, month, day := local.Date()
	start := time.Date(year, month, day, 0, 0, 0, 0, loc).UTC()
	end := time.Date(year, month, day+1, 0, 0, 0, 0, loc).UTC()
	return start, end
}

func loadLocationOrUTC(timezone string) *time.Location {
	tz := strings.TrimSpace(timezone)
	if tz == "" {
		return time.UTC
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return time.UTC
	}
	return loc
}

// BrowserSessionName returns the deterministic agent-browser session identifier for a bot.
func BrowserSessionName(agentID string) string {
	compact := strings.ReplaceAll(strings.TrimSpace(strings.ToLower(agentID)), "-", "")
	if len(compact) > 12 {
		compact = compact[:12]
	}
	if compact == "" {
		return "bot"
	}
	return "bot-" + compact
}

// ValidateBrowserSessionName checks that a session name is safe for agent-browser socket/stream filenames.
func ValidateBrowserSessionName(name string) bool {
	return len(name) > 0 && len(name) <= MaxBrowserSessionNameLength && browserSessionExpr.MatchString(name)
}

// StateFacts holds the raw runtime facts used to derive a bot's current state without guesswork.
type StateFacts struct {
	AgentEnabled     bool
	AgentArchived    bool
	BotEnabled       bool
	Offline          bool
	Working          bool
	Queued           bool
	PendingApprovals int
	PendingTakeovers int
	DailyWakeLimit   int
	TodayWakeCount   int
	DailyTokenBudget int64
	TodayTokenUsage  int64
	AutonomyPaused   bool
}

// DeriveState maps observed facts to the single highest-priority bot state:
// disabled > offline > working > queued > needs_you > budget_reached > paused > sleeping.
func DeriveState(f StateFacts) string {
	if !f.AgentEnabled || f.AgentArchived || !f.BotEnabled {
		return StateDisabled
	}
	if f.Offline {
		return StateOffline
	}
	if f.Working {
		return StateWorking
	}
	if f.Queued {
		return StateQueued
	}
	if f.PendingApprovals > 0 || f.PendingTakeovers > 0 {
		return StateNeedsYou
	}
	if (f.DailyWakeLimit > 0 && f.TodayWakeCount >= f.DailyWakeLimit) ||
		(f.DailyTokenBudget > 0 && f.TodayTokenUsage >= f.DailyTokenBudget) {
		return StateBudgetReached
	}
	if f.AutonomyPaused {
		return StatePaused
	}
	return StateSleeping
}

// IsAgentOffline reports whether an agent has no online, unblocked execution slot available.
func IsAgentOffline(a agent.Agent) bool {
	if len(a.RuntimePool.Slots) > 0 {
		for _, slot := range a.RuntimePool.Slots {
			if !slot.Enabled {
				continue
			}
			if slot.Runtime != nil && slot.Runtime.MachineState == "online" && len(slot.Runtime.Blockers) == 0 {
				return false
			}
		}
		return true
	}
	if a.Runtime == nil {
		return true
	}
	return a.Runtime.MachineState != "online" || len(a.Runtime.Blockers) > 0
}
