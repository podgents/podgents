package run

import (
	"context"
	"encoding/json"
	"path"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// maxFailureDetailRunes caps failure diagnostic text; it is supplementary human-readable info, not used for decisions.
const maxFailureDetailRunes = 500

func attemptStateFor(state string) string {
	switch state {
	case v1.AttemptResultSucceeded:
		return "succeeded"
	case v1.AttemptResultCancelled:
		return "cancelled"
	case v1.AttemptResultUnknown:
		return "unknown"
	default:
		return "failed"
	}
}

func failureStage(req v1.RunResultRequest) string {
	if req.Failure != nil && strings.TrimSpace(req.Failure.Stage) != "" {
		return req.Failure.Stage
	}
	return ""
}

func failureRetryable(req v1.RunResultRequest) bool {
	return req.Failure != nil && req.Failure.Retryable
}

// autoRetryable reports whether a failed attempt should be re-queued automatically.
// Idle timeouts settle as failed so a human decides whether to rerun a possibly hung command.
func autoRetryable(req v1.RunResultRequest) bool {
	return failureRetryable(req) && failureReason(req) != "tool_idle_timeout"
}

func failureContinueKey(req v1.RunResultRequest) string {
	if req.Failure == nil {
		return ""
	}
	return strings.TrimSpace(req.Failure.ContinueKey)
}

// failureReason is a stable machine reason code; empty means no recognizable reason was given.
func failureReason(req v1.RunResultRequest) string {
	if req.Failure == nil {
		return ""
	}
	return strings.TrimSpace(req.Failure.Reason)
}

// failureDetail caps daemon-redacted diagnostic text without rewriting it.
func failureDetail(req v1.RunResultRequest) string {
	if req.Failure == nil {
		return ""
	}
	return truncateRunes(strings.TrimSpace(req.Failure.Detail), maxFailureDetailRunes)
}

func failureCode(req v1.RunResultRequest) v1.ErrorCode {
	if req.Failure != nil && req.Failure.Code != "" {
		return req.Failure.Code
	}
	return v1.ErrInternal
}

// Server-side bounds for file change stats matching daemon limits.
const (
	maxFileChangeItems   = 200
	maxFileChangesBytes  = 64 << 10
	maxFileChangePathLen = 1024
)

// encodeFileChanges validates and serializes file_changes; nil means "no usable data".
// A false second return means the data was rejected (the caller logs it and saves the result anyway).
func encodeFileChanges(changes *v1.FileChanges) ([]byte, bool) {
	if changes == nil {
		return nil, true
	}
	if len(changes.Items) > maxFileChangeItems {
		return nil, false
	}
	if changes.TotalAdded < 0 || changes.TotalRemoved < 0 || changes.SampledFiles < 0 {
		return nil, false
	}
	for _, item := range changes.Items {
		if !validFileChangePath(item.Path) || (item.FromPath != "" && !validFileChangePath(item.FromPath)) {
			return nil, false
		}
		if item.Added < 0 || item.Removed < 0 {
			return nil, false
		}
	}
	payload, err := json.Marshal(map[string]any{"file_changes": changes})
	if err != nil || len(payload) > maxFileChangesBytes {
		return nil, false
	}
	return payload, true
}

// validFileChangePath accepts only workspace-relative paths without traversal or control chars.
func validFileChangePath(name string) bool {
	if name == "" || len(name) > maxFileChangePathLen {
		return false
	}
	if strings.HasPrefix(name, "/") || strings.Contains(name, "\\") {
		return false
	}
	if path.Clean(name) != name || strings.HasPrefix(name, "..") {
		return false
	}
	for _, char := range name {
		if char < 0x20 || char == 0x7f {
			return false
		}
	}
	return true
}

// isNoReplyToken reports whether a reply body is the silent NO_REPLY marker.
func isNoReplyToken(body string) bool {
	return strings.EqualFold(strings.TrimSpace(body), v1.NoReplyToken)
}

// finishAttemptFailedTx closes the attempt and run as failed (non-retryable); reused by the reconcile path.
func (s *Service) finishAttemptFailedTx(ctx context.Context, tx pgx.Tx, run Run, attempt Attempt,
	stage string, retryable bool, continueKey string) error {
	now := s.now()
	if _, err := tx.Exec(ctx, `
		UPDATE run_attempts SET state = 'failed', failure_stage = $3, retryable = $4,
		       continue_key = $5, lease_expires_at = NULL, finished_at = $6, updated_at = $6
		WHERE workspace_id = $1 AND id = $2`,
		run.WorkspaceID, attempt.ID, stage, retryable, continueKey, now); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE runs SET state = 'failed', failure_stage = $3, retryable = $4, continue_key = $5,
		       current_attempt_id = NULL, updated_at = $6
		WHERE workspace_id = $1 AND id = $2`,
		run.WorkspaceID, run.ID, stage, retryable, continueKey, now); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := s.topics.FailWorkTx(ctx, tx, run.WorkspaceID, run.WorkItemID, false); err != nil {
		return err
	}
	return s.requeueInputsTx(ctx, tx, run)
}

// requeueInputsTx marks unconsumed inputs as requeued so a later run picks them up.
func (s *Service) requeueInputsTx(ctx context.Context, tx pgx.Tx, run Run) error {
	if _, err := tx.Exec(ctx, `
		UPDATE run_inputs SET state = 'requeued'
		WHERE workspace_id = $1 AND run_id = $2 AND state = 'delivered'`,
		run.WorkspaceID, run.ID); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	return nil
}

func (s *Service) retryBackoff(attempts int) time.Duration {
	backoff := s.opts.RetryBackoffBase
	for index := 1; index < attempts; index++ {
		backoff *= 2
		if backoff >= maxRetryBackoff {
			return maxRetryBackoff
		}
	}
	if backoff > maxRetryBackoff {
		backoff = maxRetryBackoff
	}
	return backoff
}
