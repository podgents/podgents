package workflow

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// cronSpec is a parsed five-field cron expression. Month and weekday names are intentionally
// not supported: the editor offers numeric presets and a plain expression field, so accepting
// more syntax than the UI can round-trip would create values the user cannot edit.
type cronSpec struct {
	minutes  map[int]bool
	hours    map[int]bool
	days     map[int]bool
	months   map[int]bool
	weekdays map[int]bool
	// Restricted fields decide whether day-of-month and day-of-week use OR semantics (Vixie cron).
	dayRestricted     bool
	weekdayRestricted bool
}

func parseCron(expr string) (*cronSpec, error) {
	fields := strings.Fields(expr)
	if len(fields) != 5 {
		return nil, fmt.Errorf("cron: expected 5 fields, got %d", len(fields))
	}
	minutes, _, err := parseCronField(fields[0], 0, 59)
	if err != nil {
		return nil, fmt.Errorf("cron minute: %w", err)
	}
	hours, _, err := parseCronField(fields[1], 0, 23)
	if err != nil {
		return nil, fmt.Errorf("cron hour: %w", err)
	}
	days, dayRestricted, err := parseCronField(fields[2], 1, 31)
	if err != nil {
		return nil, fmt.Errorf("cron day: %w", err)
	}
	months, _, err := parseCronField(fields[3], 1, 12)
	if err != nil {
		return nil, fmt.Errorf("cron month: %w", err)
	}
	weekdays, weekdayRestricted, err := parseCronField(fields[4], 0, 7)
	if err != nil {
		return nil, fmt.Errorf("cron weekday: %w", err)
	}
	if weekdays[7] {
		weekdays[0] = true
		delete(weekdays, 7)
	}
	return &cronSpec{
		minutes: minutes, hours: hours, days: days, months: months, weekdays: weekdays,
		dayRestricted: dayRestricted, weekdayRestricted: weekdayRestricted,
	}, nil
}

// parseCronField expands `*`, `*/n`, `a-b`, `a-b/n` and comma lists into a set.
func parseCronField(field string, min, max int) (map[int]bool, bool, error) {
	field = strings.TrimSpace(field)
	if field == "" {
		return nil, false, fmt.Errorf("empty field")
	}
	out := map[int]bool{}
	restricted := field != "*" && !strings.HasPrefix(field, "*/")
	for _, part := range strings.Split(field, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			return nil, false, fmt.Errorf("empty list item")
		}
		base := part
		step := 1
		if slash := strings.Index(part, "/"); slash >= 0 {
			base = part[:slash]
			parsed, err := strconv.Atoi(part[slash+1:])
			if err != nil || parsed < 1 {
				return nil, false, fmt.Errorf("invalid step %q", part)
			}
			step = parsed
		}
		start, end := min, max
		switch {
		case base == "*":
		case strings.Contains(base, "-"):
			bounds := strings.SplitN(base, "-", 2)
			from, err := strconv.Atoi(bounds[0])
			if err != nil {
				return nil, false, fmt.Errorf("invalid range %q", part)
			}
			to, err := strconv.Atoi(bounds[1])
			if err != nil {
				return nil, false, fmt.Errorf("invalid range %q", part)
			}
			start, end = from, to
		default:
			value, err := strconv.Atoi(base)
			if err != nil {
				return nil, false, fmt.Errorf("invalid value %q", part)
			}
			start, end = value, value
		}
		if start < min || end > max || start > end {
			return nil, false, fmt.Errorf("value out of range %q", part)
		}
		for value := start; value <= end; value += step {
			out[value] = true
		}
	}
	if len(out) == 0 {
		return nil, false, fmt.Errorf("empty field")
	}
	return out, restricted, nil
}

func (spec *cronSpec) matches(at time.Time) bool {
	if !spec.minutes[at.Minute()] || !spec.hours[at.Hour()] || !spec.months[int(at.Month())] {
		return false
	}
	dayMatch := spec.days[at.Day()]
	weekdayMatch := spec.weekdays[int(at.Weekday())]
	if spec.dayRestricted && spec.weekdayRestricted {
		return dayMatch || weekdayMatch
	}
	return dayMatch && weekdayMatch
}

// NextRun computes the first occurrence strictly after from. Manual triggers and exhausted
// one-shot triggers return nil; callers treat nil as "nothing scheduled".
func NextRun(trigger Trigger, from time.Time) (*time.Time, error) {
	if trigger.Kind != "schedule" {
		return nil, nil
	}
	location, err := time.LoadLocation(trigger.Timezone)
	if err != nil {
		return nil, fmt.Errorf("workflow: invalid timezone %q", trigger.Timezone)
	}
	local := from.In(location)
	switch trigger.Mode {
	case "interval":
		if trigger.IntervalMinutes < 1 {
			return nil, fmt.Errorf("workflow: invalid interval")
		}
		next := local.Add(time.Duration(trigger.IntervalMinutes) * time.Minute).UTC()
		return &next, nil
	case "at":
		at, err := time.Parse(time.RFC3339, trigger.At)
		if err != nil {
			return nil, fmt.Errorf("workflow: invalid time")
		}
		if !at.After(from) {
			return nil, nil
		}
		utc := at.UTC()
		return &utc, nil
	case "cron":
		spec, err := parseCron(trigger.Cron)
		if err != nil {
			return nil, err
		}
		candidate := local.Truncate(time.Minute).Add(time.Minute)
		// A year of minutes is enough for every valid five-field expression; refusing to scan
		// forever keeps a bad expression from stalling the scheduler.
		for index := 0; index < 527040; index++ {
			if spec.matches(candidate) {
				utc := candidate.UTC()
				return &utc, nil
			}
			candidate = candidate.Add(time.Minute)
		}
		return nil, fmt.Errorf("workflow: no cron occurrence within a year")
	default:
		return nil, fmt.Errorf("workflow: unknown schedule mode %q", trigger.Mode)
	}
}
