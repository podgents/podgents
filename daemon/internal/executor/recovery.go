package executor

import (
	"context"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/daemon/internal/controlplane"
)

// recoverLocalAttempts reconciles the local ledger at startup: finished but unsubmitted results
// are resubmitted; other incomplete attempts lost observability and are reported as unknown,
// neither faked as success nor rerun in parallel.
func (e *Executor) recoverLocalAttempts(ctx context.Context) {
	for _, record := range e.store.RunningAttempts() {
		if e.workspaceID != "" && record.WorkspaceID != "" && record.WorkspaceID != e.workspaceID {
			continue
		}
		if record.Finished && record.Result != nil {
			continue
		}
		if pid := record.PID; pid > 0 && processAlive(pid) {
			// Child output is unreadable after restart; keeping the process alive only produces
			// side effects that can never be finalized, so terminate it and report honestly.
			// Only terminate the process this executor started: an old PID may be reused, so on a
			// mismatched start token leave an orphan rather than kill an unrelated process group.
			if canTerminateRecordedAttempt(record) {
				_ = terminateProcessWithToken(pid, record.PIDToken)
			} else {
				e.logger().Warn("orphan_pid_unverified", "run_id", record.RunID,
					"attempt_id", record.AttemptID, "pid", pid,
					"detail", "历史 PID 的启动标识不匹配或不可读，未结束进程；按结果不明回报")
			}
		}
		response, err := e.client.ReconcileRun(ctx, record.RunID, v1.RunReconcileRequest{
			AttemptID: record.AttemptID, DaemonInstance: e.opts.DaemonInstance,
			ProcessState: "exited", LocalResult: false, FailureStage: "report",
		})
		if err != nil {
			e.logger().Warn("reconcile_failed", "error", err.Error(), "run_id", record.RunID)
			continue
		}
		switch response.Action {
		case v1.ReconcileSuperseded:
			if err := e.store.DropAttempt(record.AttemptID); err != nil {
				e.logger().Warn("drop_attempt_failed", "error", err.Error())
			}
		case v1.ReconcileSubmitResult:
			// The server believes a local result exists but there is none: report unknown, never fake success.
			e.queueResult(record, unknownResult("daemon_restarted_result_lost"))
		case v1.ReconcileFail:
			// The server already closed the attempt as failed; the local record can be dropped.
			if err := e.store.DropAttempt(record.AttemptID); err != nil {
				e.logger().Warn("drop_attempt_failed", "error", err.Error())
			}
		default:
			e.queueResult(record, unknownResult("daemon_restarted_result_lost"))
		}
	}
}

func unknownResult(continueKey string) v1.RunResultRequest {
	return v1.RunResultRequest{
		State: v1.AttemptResultUnknown,
		Failure: &v1.RunFailure{
			Stage: "report", Retryable: false, ContinueKey: continueKey,
		},
	}
}

// queueResult writes the result to the local ledger for the background resubmit loop.
func (e *Executor) queueResult(record AttemptRecord, result v1.RunResultRequest) {
	result.AttemptID = record.AttemptID
	result.DaemonInstance = e.opts.DaemonInstance
	if err := e.store.FinishAttempt(record.AttemptID, result); err != nil {
		e.logger().Error("persist_result_failed", "error", err.Error(), "run_id", record.RunID)
		return
	}
	e.submitPending(context.Background())
}

// submitPending resubmits every produced but unconfirmed result. Duplicates are made
// idempotent by the control plane via attempt_id.
//
// Two cadences:
//   - Each result has its own retry time (NextSubmitAt), so one loop pass cannot hot-loop it.
//   - A deterministic rejection (4xx, not retryable) does not drop the result immediately:
//     rejections are counted and only abandoned after the window, so a single version or
//     validation mismatch does not permanently lose a real run result.
func (e *Executor) submitPending(ctx context.Context) {
	now := time.Now().UTC()
	for _, record := range e.store.PendingAttempts() {
		if e.workspaceID != "" && record.WorkspaceID != "" && record.WorkspaceID != e.workspaceID {
			continue
		}
		if record.Result == nil || record.Submitted {
			continue
		}
		if !record.NextSubmitAt.IsZero() && record.NextSubmitAt.After(now) {
			continue
		}
		if submittedAt(record).Add(e.opts.ResultRetryWindow).Before(now) {
			// Past the retention window: keep the local record, stop auto-retry, leave diagnosis to a human.
			e.logger().Error("result_submit_retention_exceeded", "run_id", record.RunID,
				"attempt_id", record.AttemptID)
			continue
		}
		_, err := e.client.ReportRunResult(ctx, record.RunID, *record.Result)
		if err == nil {
			e.store.MarkSessionFromResult(record)
			if err := e.store.MarkSubmitted(record.AttemptID); err != nil {
				e.logger().Warn("mark_submitted_failed", "error", err.Error())
			}
			continue
		}
		if controlplane.ErrAttemptSuperseded(err) {
			// The new attempt already produced a result: drop the late local report, never overwrite it.
			e.logger().Warn("result_superseded", "run_id", record.RunID, "attempt_id", record.AttemptID)
			_ = e.store.DropAttempt(record.AttemptID)
			continue
		}
		if controlplane.IsRejected(err) {
			drop, rejections := e.store.MarkRejected(record.AttemptID)
			if drop {
				e.logger().Error("result_rejected_give_up", "run_id", record.RunID,
					"attempt_id", record.AttemptID, "rejections", rejections, "error", err.Error())
				continue
			}
			e.logger().Warn("result_rejected", "run_id", record.RunID,
				"attempt_id", record.AttemptID, "rejections", rejections, "error", err.Error())
			continue
		}
		e.store.MarkSubmitFailure(record.AttemptID, err)
		e.logger().Warn("result_submit_failed", "run_id", record.RunID,
			"attempt_id", record.AttemptID, "error", err.Error())
	}
}

// submittedAt returns the start of the resubmit window: result time, falling back to update time.
func submittedAt(record AttemptRecord) time.Time {
	if !record.ResultAt.IsZero() {
		return record.ResultAt
	}
	return record.UpdatedAt
}

// retryDelay returns an exponential backoff (base×2^failures, capped at max).
// The shift is clamped first so the result is never non-positive.
func retryDelay(base time.Duration, failures int, max time.Duration) time.Duration {
	if base <= 0 {
		base = time.Second
	}
	if failures < 1 {
		failures = 1
	}
	shift := failures
	if shift > 8 {
		shift = 8
	}
	delay := base * time.Duration(1<<shift)
	if max > 0 && (delay <= 0 || delay > max) {
		delay = max
	}
	return delay
}

// MarkSessionFromResult updates the session/dir resume point once a result is confirmed.
func (s *Store) MarkSessionFromResult(record AttemptRecord) {
	if record.Result == nil {
		return
	}
	_ = s.SaveSession(record.WorkspaceID, record.TopicID, record.AgentID, record.Tool,
		record.Result.SessionRef, record.Result.DirRef)
}
