package release

import (
	"context"
	"errors"
	"testing"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

func TestReceiptErrorWindow(t *testing.T) {
	start := time.Date(2026, 1, 1, 1, 2, 3, 0, time.UTC)
	line := func(offset time.Duration, text string) LogLine {
		return LogLine{Timestamp: start.Add(offset).Format(time.RFC3339Nano), Text: text}
	}
	page := LogPage{Pod: "checkout-0", Lines: []LogLine{
		line(-1, "ERROR old"), line(0, `{"level":"error"}`), line(time.Second, "panic: reset"),
		line(time.Second, `{"level":"info","message":"no error"}`), line(time.Second, "errorCount=0"), line(2*time.Second, "FATAL after"),
	}}
	var logs HealthLogs
	logs.add(page, start, start.Add(time.Second), 100)
	logs.add(page, start.Add(time.Second), start.Add(2*time.Second), 100)
	if logs.Errors != 2 || logs.Pod != page.Pod || logs.Incomplete {
		t.Fatalf("window: %+v", logs)
	}
	logs.add(LogPage{Lines: []LogLine{{Text: "ERROR missing time"}}}, start, start.Add(time.Second), 100)
	if !logs.Incomplete || logs.Errors != 2 {
		t.Fatalf("undated log: %+v", logs)
	}
}

func TestReceiptVerdicts(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct {
		name, want string
		change     func(*HealthReceipt)
	}{
		{"stable", "healthy", func(*HealthReceipt) {}},
		{"missing metrics", "inconclusive", func(h *HealthReceipt) { h.Metrics.Latest = nil }},
		{"truncated logs", "inconclusive", func(h *HealthReceipt) { h.Logs.Incomplete = true }},
		{"no replicas", "inconclusive", func(h *HealthReceipt) { h.Expected = 0 }},
		{"unreadable cluster", "inconclusive", func(h *HealthReceipt) { h.ReadinessGap = true }},
		{"lost readiness", "degraded", func(h *HealthReceipt) { h.UnreadyTarget = "checkout-0" }},
		{"new errors", "degraded", func(h *HealthReceipt) { h.Logs.Errors = 1; h.Metrics.Latest = nil }},
		{"cpu", "degraded", func(h *HealthReceipt) { h.Metrics.record(HealthUsage{CPUMilli: 500, At: now.Add(time.Minute)}) }},
		{"memory", "degraded", func(h *HealthReceipt) {
			h.Metrics.record(HealthUsage{MemoryBytes: 256 << 20, At: now.Add(time.Minute)})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := HealthReceipt{Samples: 2, Ready: 1, Expected: 1, Metrics: &HealthMetrics{}, Logs: &HealthLogs{}}
			h.Metrics.record(HealthUsage{At: now, CPUMilli: 2, MemoryBytes: 40 << 20})
			h.Metrics.record(HealthUsage{At: now, CPUMilli: 800})
			h.Metrics.record(HealthUsage{At: now.Add(time.Second), CPUMilli: 6, MemoryBytes: 90 << 20})
			tc.change(&h)
			h.conclude(false)
			if h.Status != tc.want {
				t.Fatalf("got %s, want %s", h.Status, tc.want)
			}
		})
	}
}

func TestReceiptReadinessStopsAtDeadline(t *testing.T) {
	end := time.Now()
	last := end.Add(-time.Second)
	h := HealthReceipt{EndsAt: end, Samples: 3, Ready: 2, Expected: 2, ObservedAt: &last}
	for _, at := range []time.Time{end, end.Add(time.Millisecond)} {
		if h.beginReadiness(at) || h.Samples != 3 || h.Ready != 2 || h.Expected != 2 || !h.ObservedAt.Equal(last) {
			t.Fatalf("backfilled readiness: %+v", h)
		}
	}
}

func TestHealthNoticeRetry(t *testing.T) {
	if retryHealthNotice(v1.NewAPIError(v1.ErrNotFound, nil)) || retryHealthNotice(v1.NewAPIError(v1.ErrForbidden, nil)) {
		t.Fatal("permanent failure must drain")
	}
	if !retryHealthNotice(v1.NewAPIError(v1.ErrUnavailable, nil)) || !retryHealthNotice(errors.New("temporary")) {
		t.Fatal("transient failure lost")
	}
}

func TestMissedWindowCannotClaimHealth(t *testing.T) {
	now := time.Now()
	job := healthJob{receipt: HealthReceipt{StartedAt: now.Add(-2 * time.Minute), EndsAt: now.Add(-time.Minute)}}
	new(Service).sampleHealth(context.Background(), &job, now)
	if job.receipt.Status != "inconclusive" || job.receipt.Samples != 0 {
		t.Fatalf("unexpected receipt: %+v", job.receipt)
	}
}
