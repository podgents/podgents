package workflow

import (
	"testing"
	"time"
)

func TestCopyTriggerTurnsElapsedOneTimeScheduleIntoManual(t *testing.T) {
	now := time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)
	source := Trigger{Kind: TriggerSchedule, Mode: "at", At: "2026-11-18T11:00:00Z", Timezone: "UTC"}
	if got := copyTrigger(source, now); got.Kind != TriggerManual || got.Mode != "" || got.At != "" {
		t.Fatalf("elapsed one-time trigger must become manual, got %+v", got)
	}
}

func TestCopyTriggerKeepsFutureOneTimeSchedule(t *testing.T) {
	now := time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)
	source := Trigger{Kind: TriggerSchedule, Mode: "at", At: "2026-11-18T13:00:00Z", Timezone: "UTC"}
	if got := copyTrigger(source, now); got != source {
		t.Fatalf("future one-time trigger must be preserved, got %+v", got)
	}
}

func TestCopyTriggerLeavesOtherShapesAlone(t *testing.T) {
	now := time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)
	cron := Trigger{Kind: TriggerSchedule, Mode: "cron", Cron: "0 9 * * *", Timezone: "UTC"}
	if got := copyTrigger(cron, now); got != cron {
		t.Fatalf("cron trigger must be preserved, got %+v", got)
	}
	event := Trigger{Kind: TriggerEvent, Event: EventMessagePosted}
	if got := copyTrigger(event, now); got != event {
		t.Fatalf("event trigger must be preserved, got %+v", got)
	}
}
