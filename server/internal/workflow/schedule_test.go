package workflow

import (
	"testing"
	"time"
)

func TestCronNextRunUsesTimezone(t *testing.T) {
	location, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	from := time.Date(2026, 3, 1, 8, 30, 0, 0, location)
	next, err := NextRun(Trigger{Kind: "schedule", Mode: "cron", Cron: "0 9 * * *", Timezone: "Asia/Shanghai"}, from)
	if err != nil {
		t.Fatal(err)
	}
	want := time.Date(2026, 3, 1, 9, 0, 0, 0, location).UTC()
	if next == nil || !next.Equal(want) {
		t.Fatalf("next = %v, want %v", next, want)
	}
}

func TestCronWeekdayAndDayOfMonthUseOrSemantics(t *testing.T) {
	// The 1st of the month or any Monday, whichever comes first.
	spec, err := parseCron("0 9 1 * 1")
	if err != nil {
		t.Fatal(err)
	}
	if !spec.dayRestricted || !spec.weekdayRestricted {
		t.Fatal("both day fields should be restricted")
	}
	monday := time.Date(2026, 3, 2, 9, 0, 0, 0, time.UTC)
	if !spec.matches(monday) {
		t.Fatal("Monday should match")
	}
	first := time.Date(2026, 4, 1, 9, 0, 0, 0, time.UTC)
	if !spec.matches(first) {
		t.Fatal("first of month should match")
	}
}

func TestNextRunIntervalAndOneShot(t *testing.T) {
	from := time.Date(2026, 3, 1, 8, 0, 0, 0, time.UTC)
	next, err := NextRun(Trigger{Kind: "schedule", Mode: "interval", IntervalMinutes: 90}, from)
	if err != nil {
		t.Fatal(err)
	}
	if next == nil || !next.Equal(from.Add(90*time.Minute)) {
		t.Fatalf("interval next = %v", next)
	}

	at := from.Add(time.Hour).Format(time.RFC3339)
	next, err = NextRun(Trigger{Kind: "schedule", Mode: "at", At: at}, from)
	if err != nil {
		t.Fatal(err)
	}
	if next == nil || !next.Equal(from.Add(time.Hour)) {
		t.Fatalf("at next = %v", next)
	}
	// A one-shot occurrence in the past is exhausted, not an error.
	next, err = NextRun(Trigger{Kind: "schedule", Mode: "at", At: at}, from.Add(2*time.Hour))
	if err != nil || next != nil {
		t.Fatalf("exhausted at = %v, %v", next, err)
	}
}

func TestParseCronRejectsMalformedExpressions(t *testing.T) {
	for _, expression := range []string{"", "* * * *", "60 * * * *", "*/0 * * * *", "* * * * 8"} {
		if _, err := parseCron(expression); err == nil {
			t.Errorf("parseCron(%q) should fail", expression)
		}
	}
}
