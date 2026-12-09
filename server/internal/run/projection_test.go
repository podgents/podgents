package run

import (
	"errors"
	"strings"
	"testing"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// A topic page reads the run list on every open; the tool call trace is per-call evidence that grows to
// thousands of bytes per attempt, so the list projection must not select it. The count stays available so
// progress badges remain accurate without shipping the trace.
func TestAttemptSummaryProjectionOmitsToolCalls(t *testing.T) {
	if !strings.Contains(attemptColumns, "tool_calls") {
		t.Fatal("run detail must still select the tool call trace")
	}
	if strings.Contains(attemptSummaryColumns, "tool_calls,") {
		t.Fatalf("list projection selects the tool call trace: %s", attemptSummaryColumns)
	}
	if !strings.Contains(attemptSummaryColumns, "jsonb_array_length(tool_calls)") {
		t.Fatalf("list projection must report the tool call count: %s", attemptSummaryColumns)
	}
	// One destination per column: both scans are written positionally, so a drifting projection would
	// silently shift every field after it.
	if got, want := columnCount(attemptColumns), 35; got != want {
		t.Fatalf("detail projection has %d columns, want %d", got, want)
	}
	if got, want := columnCount(attemptSummaryColumns), 35; got != want {
		t.Fatalf("list projection has %d columns, want %d", got, want)
	}
}

// The list projection must land the count in ToolCallCount and leave the trace empty.
func TestScanAttemptSummaryReadsToolCallCount(t *testing.T) {
	attempt, err := scanAttemptSummary(fakeRow{values: attemptSummaryValues(7)})
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if attempt.ToolCallCount != 7 {
		t.Fatalf("tool call count = %d, want 7", attempt.ToolCallCount)
	}
	if len(attempt.ToolCalls) != 0 {
		t.Fatalf("list projection must not carry tool calls, got %d", len(attempt.ToolCalls))
	}
	if attempt.DurationMS != 1500 {
		t.Fatalf("duration = %d, want 1500", attempt.DurationMS)
	}
}

// Run detail reads the trace itself; the count is derived from it so a client can read one field.
func TestScanAttemptReportsToolCallCount(t *testing.T) {
	values := attemptSummaryValues(0)
	// Detail projection: the count column is replaced by the trace JSON.
	values[27] = []byte(`[{"name":"bash"},{"name":"read"}]`)

	attempt, err := scanAttempt(fakeRow{values: values})
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if len(attempt.ToolCalls) != 2 {
		t.Fatalf("tool calls = %d, want 2", len(attempt.ToolCalls))
	}
	if attempt.ToolCallCount != 2 {
		t.Fatalf("tool call count = %d, want 2", attempt.ToolCallCount)
	}
}

// columnCount counts the top-level entries of a SQL projection, ignoring commas inside calls.
func columnCount(projection string) int {
	depth := 0
	count := 1
	for _, char := range projection {
		switch char {
		case '(':
			depth++
		case ')':
			depth--
		case ',':
			if depth == 0 {
				count++
			}
		}
	}
	return count
}

var (
	projectionStarted  = time.Date(2026, 11, 20, 3, 0, 0, 0, time.UTC)
	projectionFinished = projectionStarted.Add(1500 * time.Millisecond)
)

// attemptSummaryValues builds one row in attemptSummaryColumns order.
func attemptSummaryValues(count int) []any {
	return []any{
		"attempt-id",       // id
		"run-id",           // run_id
		1,                  // attempt_no
		"succeeded",        // state
		"daemon",           // daemon_instance
		"machine-id",       // machine_id
		"primary",          // slot_id
		"pi",               // tool
		"0.1.2.1",          // tool_version
		"model",            // model
		3,                  // config_version
		"session",          // session_ref
		1,                  // session_epoch
		"new",              // session_reuse
		"dir",              // dir_ref
		"new",              // dir_reuse
		"",                 // context_gap
		"hash",             // prefix_hash
		"topic-hash",       // topic_state_hash
		int64(0),           // bootstrap_tokens
		int64(0),           // delta_tokens
		"",                 // failure_stage
		"",                 // failure_reason
		"",                 // failure_detail
		false,              // retryable
		"",                 // continue_key
		[]byte(nil),        // usage
		count,              // tool call count (or trace for detail)
		[]byte(`{}`),       // result
		0,                  // late_reports
		nil,                // lease_expires_at
		nil,                // last_heartbeat_at
		projectionStarted,  // started_at
		projectionFinished, // finished_at
		projectionStarted,  // created_at
	}
}

// fakeRow assigns positional values to the scan destinations the projection declares.
type fakeRow struct {
	values []any
	index  int
}

func (r fakeRow) Scan(dest ...any) error {
	if len(dest) != len(r.values) {
		return errors.New("scan destination count does not match the projection")
	}
	for index, target := range dest {
		if err := assignProjectionValue(target, r.values[index]); err != nil {
			return err
		}
	}
	return nil
}

func assignProjectionValue(target, value any) error {
	switch typed := target.(type) {
	case *string:
		text, ok := value.(string)
		if !ok {
			return errors.New("expected string column")
		}
		*typed = text
	case *int:
		number, ok := value.(int)
		if !ok {
			return errors.New("expected int column")
		}
		*typed = number
	case *int64:
		number, ok := value.(int64)
		if !ok {
			return errors.New("expected int64 column")
		}
		*typed = number
	case *bool:
		flag, ok := value.(bool)
		if !ok {
			return errors.New("expected bool column")
		}
		*typed = flag
	case *[]byte:
		body, ok := value.([]byte)
		if !ok {
			return errors.New("expected jsonb column")
		}
		*typed = body
	case *time.Time:
		moment, ok := value.(time.Time)
		if !ok {
			return errors.New("expected timestamp column")
		}
		*typed = moment
	case **time.Time:
		if value == nil {
			*typed = nil
			return nil
		}
		moment, ok := value.(time.Time)
		if !ok {
			return errors.New("expected nullable timestamp column")
		}
		*typed = &moment
	case **v1.Usage:
		// Usage stays nil: this test only exercises the projection, not jsonb decoding.
		*typed = nil
	default:
		return errors.New("unexpected scan destination")
	}
	return nil
}
