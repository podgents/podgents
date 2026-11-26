package release

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// TestClassifyLogStreamError pins the four-state classification of log stream errors.
//
// Classification uses only the type and APIError details.reason, not free text, so this
// also covers cases where the error text mentions "line"/"deadline" but the error is a timeout or broken stream.
func TestClassifyLogStreamError(t *testing.T) {
	truncated := v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": LogReasonTruncated})
	forbidden := v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": LogReasonForbidden})
	notFound := errNotFound("pod_or_container_not_found")

	cases := []struct {
		name          string
		err           error
		wantReason    string
		wantCode      v1.ErrorCode
		wantRetryable bool
	}{
		{"timeout", context.DeadlineExceeded, LogReasonTimeout, v1.ErrTimeout, true},
		{"wrapped time out with line in text",
			fmt.Errorf("read tcp 10.0.0.1: i/o timeout on log line: %w", context.DeadlineExceeded),
			LogReasonTimeout, v1.ErrTimeout, true},
		{"canceled", context.Canceled, LogReasonCanceled, v1.ErrUnavailable, false},
		{"wrapped canceled", fmt.Errorf("follow log line: %w", context.Canceled),
			LogReasonCanceled, v1.ErrUnavailable, false},
		{"line limit", truncated, LogReasonTruncated, v1.ErrUnavailable, true},
		{"forbidden", forbidden, LogReasonForbidden, v1.ErrForbidden, false},
		{"not found", notFound, "pod_or_container_not_found", v1.ErrNotFound, false},
		{"plain read error mentions deadline and line",
			errors.New("context deadline exceeded while reading log line"), LogReasonBroken, v1.ErrUnavailable, true},
		{"plain upstream reset", errors.New("read tcp 10.0.0.1: connection reset by peer"),
			LogReasonBroken, v1.ErrUnavailable, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reason, code, retryable := ClassifyLogStreamError(tc.err)
			if reason != tc.wantReason {
				t.Fatalf("reason = %q, want %q", reason, tc.wantReason)
			}
			if code != tc.wantCode {
				t.Fatalf("code = %q, want %q", code, tc.wantCode)
			}
			if retryable != tc.wantRetryable {
				t.Fatalf("retryable = %v, want %v", retryable, tc.wantRetryable)
			}
		})
	}
}

// TestClassifyLogStreamErrorNeverTreatsDeadlineAsTruncated verifies deadlines are not classified as truncated.
func TestClassifyLogStreamErrorNeverTreatsDeadlineAsTruncated(t *testing.T) {
	for _, err := range []error{
		context.DeadlineExceeded,
		errors.New("context deadline exceeded"),
	} {
		if reason, _, _ := ClassifyLogStreamError(err); reason == LogReasonTruncated {
			t.Fatalf("%v must not classify as %s", err, LogReasonTruncated)
		}
	}
}

// TestLogStatusErrorSplitsPermissionFromUnavailable verifies permissions are separate from unavailable errors:
// 401/403 are non-retryable with distinct reasons, 404 means the target is missing, and 5xx/504 remain retryable.
func TestLogStatusErrorSplitsPermissionFromUnavailable(t *testing.T) {
	cases := []struct {
		status        int
		wantReason    string
		wantCode      v1.ErrorCode
		wantRetryable bool
	}{
		{http.StatusForbidden, LogReasonForbidden, v1.ErrForbidden, false},
		{http.StatusUnauthorized, LogReasonForbidden, v1.ErrForbidden, false},
		{http.StatusNotFound, "pod_or_container_not_found", v1.ErrNotFound, false},
		{http.StatusGatewayTimeout, LogReasonUnavailable, v1.ErrUnavailable, true},
		{http.StatusBadGateway, LogReasonUnavailable, v1.ErrUnavailable, true},
		{http.StatusInternalServerError, LogReasonUnavailable, v1.ErrUnavailable, true},
	}
	for _, tc := range cases {
		mapped := logStatusError(tc.status)
		reason, code, retryable := ClassifyLogStreamError(mapped)
		if reason != tc.wantReason || code != tc.wantCode || retryable != tc.wantRetryable {
			t.Fatalf("status %d -> reason=%q code=%q retryable=%v, want %q/%q/%v",
				tc.status, reason, code, retryable, tc.wantReason, tc.wantCode, tc.wantRetryable)
		}
	}
}

// TestLogOpenAndReadErrorsSeparateTimeoutFromBroken verifies open failures and mid-stream failures are distinguished.
func TestLogOpenAndReadErrorsSeparateTimeoutFromBroken(t *testing.T) {
	if reason, _, _ := ClassifyLogStreamError(logOpenError(context.DeadlineExceeded)); reason != LogReasonTimeout {
		t.Fatalf("open timeout reason = %q, want %q", reason, LogReasonTimeout)
	}
	if reason, _, _ := ClassifyLogStreamError(logOpenError(errors.New("dial tcp: no route to host"))); reason != LogReasonClusterUnreachable {
		t.Fatalf("dial failure reason = %q, want %q", reason, LogReasonClusterUnreachable)
	}
	if reason, _, retryable := ClassifyLogStreamError(logReadError(errors.New("unexpected EOF"))); reason != LogReasonBroken || !retryable {
		t.Fatalf("mid-stream failure reason = %q retryable=%v, want %q/true", reason, retryable, LogReasonBroken)
	}
	if reason, _, _ := ClassifyLogStreamError(logReadError(context.Canceled)); reason != LogReasonCanceled {
		t.Fatalf("mid-stream cancel reason = %q, want %q", reason, LogReasonCanceled)
	}
}

// bodyTimeoutError mirrors the error shape from http.Client.Timeout while reading a response body:
// it implements only Timeout() bool and does not satisfy errors.Is(context.DeadlineExceeded).
type bodyTimeoutError struct{}

func (bodyTimeoutError) Error() string {
	return "context deadline exceeded (Client.Timeout or context cancellation while reading body)"
}
func (bodyTimeoutError) Timeout() bool { return true }

// TestBodyTimeoutIsClassifiedAsTimeout verifies actual HTTP body timeouts are identified only by the Timeout() type, not by errors.Is or string matching.
func TestBodyTimeoutIsClassifiedAsTimeout(t *testing.T) {
	bodyTimeout := bodyTimeoutError{}
	if errors.Is(bodyTimeout, context.DeadlineExceeded) {
		t.Fatal("fixture must mirror the real http body timeout: not errors.Is(DeadlineExceeded)")
	}
	reason, code, retryable := ClassifyLogStreamError(bodyTimeout)
	if reason != LogReasonTimeout || code != v1.ErrTimeout || !retryable {
		t.Fatalf("body timeout -> reason=%q code=%q retryable=%v, want %q/%q/true",
			reason, code, retryable, LogReasonTimeout, v1.ErrTimeout)
	}
	// It must still be recognized after wrapping (*url.Error adds a layer).
	wrapped := fmt.Errorf("read log: %w", bodyTimeout)
	if reason, _, _ := ClassifyLogStreamError(wrapped); reason != LogReasonTimeout {
		t.Fatalf("wrapped body timeout reason = %q, want %q", reason, LogReasonTimeout)
	}
	// Broken/reset streams are still not timeouts.
	if isTimeoutError(errors.New("connection reset by peer")) {
		t.Fatal("connection reset must not be treated as timeout")
	}
}

