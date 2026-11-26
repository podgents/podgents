package config

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// normalizeUpdate normalizes the update policy: env overrides the file, and invalid
// values are not silently defaulted. Invalid values are left for ValidateUpdate to reject.
func normalizeUpdate(update Update, getenv func(string) string) Update {
	mode := strings.ToLower(strings.TrimSpace(update.Mode))
	if value := strings.ToLower(strings.TrimSpace(getenv("PODGENTS_DAEMON_UPDATE_MODE"))); value != "" {
		mode = value
	}
	switch mode {
	case "", UpdateModeNotify:
		update.Mode = UpdateModeNotify
	case UpdateModeAuto, UpdateModeOff:
		update.Mode = mode
	default:
		update.Mode = "invalid:" + mode
	}
	if value := strings.TrimSpace(getenv("PODGENTS_DAEMON_UPDATE_WINDOW")); value != "" {
		update.Window = value
	}
	if update.MaxDefer <= 0 {
		update.MaxDefer = 24 * time.Hour
	}
	if update.KeepVersions <= 0 {
		update.KeepVersions = 3
	}
	if update.KeepVersions > 20 {
		update.KeepVersions = 20
	}
	return update
}

// ValidateUpdate validates the update policy; run right after loading.
func (c Config) ValidateUpdate() error {
	switch c.Update.Mode {
	case UpdateModeAuto, UpdateModeNotify, UpdateModeOff:
	default:
		return fmt.Errorf("invalid daemon config: update.mode %q (expected auto, notify or off)", c.Update.Mode)
	}
	if c.Update.Window != "" {
		if _, _, ok := ParseUpdateWindow(c.Update.Window); !ok {
			return fmt.Errorf("invalid daemon config: update.window %q (expected HH:MM-HH:MM)", c.Update.Window)
		}
	}
	if c.Update.MaxDefer < 0 {
		return errors.New("invalid daemon config: update.max_defer must not be negative")
	}
	return nil
}

// ParseUpdateWindow parses an "HH:MM-HH:MM" maintenance window, supporting midnight wrap (22:00-06:00).
func ParseUpdateWindow(raw string) (start, end time.Duration, ok bool) {
	parts := strings.Split(strings.TrimSpace(raw), "-")
	if len(parts) != 2 {
		return 0, 0, false
	}
	parse := func(value string) (time.Duration, bool) {
		pieces := strings.Split(strings.TrimSpace(value), ":")
		if len(pieces) != 2 {
			return 0, false
		}
		hour, err := strconv.Atoi(pieces[0])
		if err != nil || hour < 0 || hour > 23 {
			return 0, false
		}
		minute, err := strconv.Atoi(pieces[1])
		if err != nil || minute < 0 || minute > 59 {
			return 0, false
		}
		return time.Duration(hour)*time.Hour + time.Duration(minute)*time.Minute, true
	}
	from, okFrom := parse(parts[0])
	to, okTo := parse(parts[1])
	if !okFrom || !okTo || from == to {
		return 0, 0, false
	}
	return from, to, true
}

// WithinUpdateWindow reports whether now falls in the maintenance window; true when the window is empty.
func (u Update) WithinUpdateWindow(now time.Time) bool {
	if strings.TrimSpace(u.Window) == "" {
		return true
	}
	start, end, ok := ParseUpdateWindow(u.Window)
	if !ok {
		return true
	}
	offset := time.Duration(now.Hour())*time.Hour + time.Duration(now.Minute())*time.Minute
	if start < end {
		return offset >= start && offset < end
	}
	// Midnight wrap: 22:00-06:00 means [22:00, 24:00) ∪ [00:00, 06:00).
	return offset >= start || offset < end
}
