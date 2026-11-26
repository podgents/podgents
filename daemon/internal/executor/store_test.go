package executor

import (
	"testing"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

func resultRequest() v1.RunResultRequest {
	return v1.RunResultRequest{AttemptID: "a1", DaemonInstance: "test", State: v1.AttemptResultSucceeded}
}

// TestMarkRejectedKeepsResultUntilPersistent verifies that one 4xx does not drop the result:
// giving up requires multiple rejections over a long enough span, so a single rejection
// during deploy or param validation cannot permanently discard a real result and cause a rerun.
func TestMarkRejectedKeepsResultUntilPersistent(t *testing.T) {
	dir := t.TempDir()
	store, err := NewStore(dir)
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	record := AttemptRecord{AttemptID: "a1", RunID: "r1"}
	if err := store.SaveAttempt(record); err != nil {
		t.Fatalf("save: %v", err)
	}
	if err := store.FinishAttempt("a1", resultRequest()); err != nil {
		t.Fatalf("finish: %v", err)
	}

	drop, rejections := store.MarkRejected("a1")
	if drop || rejections != 1 {
		t.Fatalf("first rejection: drop=%v rejections=%d, want kept/1", drop, rejections)
	}
	drop, rejections = store.MarkRejected("a1")
	if drop || rejections != 2 {
		t.Fatalf("second rejection: drop=%v rejections=%d, want kept/2", drop, rejections)
	}
	// The rule also requires a time span: three rejections within ten seconds must not give up.
	drop, _ = store.MarkRejected("a1")
	if drop {
		t.Fatal("third rejection inside the age window must not give up")
	}
	// Move the first rejection time outside the window so the next round counts as persistent.
	saved, _ := store.Attempt("a1")
	saved.FirstRejectedAt = time.Now().UTC().Add(-2 * rejectionGiveUpAge)
	store.mu.Lock()
	store.data.Attempts["a1"] = saved
	store.mu.Unlock()
	drop, rejections = store.MarkRejected("a1")
	if !drop {
		t.Fatalf("persistent rejection must give up, rejections=%d", rejections)
	}
	if pending := store.PendingAttempts(); len(pending) != 0 {
		t.Fatalf("result must leave the pending queue after give-up, got %d", len(pending))
	}
}

// TestMarkSubmitFailureSchedulesBackoff verifies resubmit pacing: after a failure, submits
// use exponential backoff instead of retrying every loop.
func TestMarkSubmitFailureSchedulesBackoff(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	if err := store.SaveAttempt(AttemptRecord{AttemptID: "a1", RunID: "r1"}); err != nil {
		t.Fatalf("save: %v", err)
	}
	if err := store.FinishAttempt("a1", resultRequest()); err != nil {
		t.Fatalf("finish: %v", err)
	}
	before := time.Now().UTC()
	store.MarkSubmitFailure("a1", nil)
	record, _ := store.Attempt("a1")
	if !record.NextSubmitAt.After(before) {
		t.Fatalf("next submit at %s should be in the future", record.NextSubmitAt)
	}
	first := record.NextSubmitAt.Sub(before)
	store.MarkSubmitFailure("a1", nil)
	record, _ = store.Attempt("a1")
	second := record.NextSubmitAt.Sub(before)
	if second <= first {
		t.Fatalf("backoff did not grow: %s then %s", first, second)
	}
	// The cap must apply: unbounded growth means never resubmitting again.
	for i := 0; i < 20; i++ {
		store.MarkSubmitFailure("a1", nil)
	}
	record, _ = store.Attempt("a1")
	if delay := record.NextSubmitAt.Sub(time.Now().UTC()); delay > maxResultSubmitBackoff+time.Second {
		t.Fatalf("backoff %s exceeds cap %s", delay, maxResultSubmitBackoff)
	}
}

