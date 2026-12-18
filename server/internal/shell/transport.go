package shell

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/podgents/podgents/server/internal/sqlkit"
)

// Claim claims the oldest queued session for the machine, waiting up to wait for one.
// A nil claim means the wait expired without work.
func (s *Service) Claim(ctx context.Context, machineID, workspaceID string, wait time.Duration) (*Claim, error) {
	if s == nil || s.pool == nil {
		return nil, errUnavailable()
	}
	if wait <= 0 {
		wait = 15 * time.Second
	}
	if wait > 25*time.Second {
		wait = 25 * time.Second
	}
	deadline := time.Now().Add(wait)
	// Subscribe before querying so a concurrent commit cannot fall between the query and wait.
	signal, stop := s.hub.subscribe(claimSignalKey(workspaceID, machineID))
	defer stop()
	for {
		now := s.now()
		session, err := sqlkit.QueryOne(ctx, s.pool, `
			UPDATE shell_sessions s
			SET state = 'claimed', claimed_at = $3, last_seen_at = $3, version = s.version + 1
			FROM (
				SELECT id FROM shell_sessions
				WHERE workspace_id = $1 AND machine_id = $2 AND state = 'queued' AND expires_at > $3
				ORDER BY created_at
				LIMIT 1
				FOR UPDATE SKIP LOCKED
			) queued
			WHERE s.id = queued.id
			RETURNING `+sessionColumnsAliased, scanSession, workspaceID, machineID, now)
		if err == nil {
			claim := &Claim{Session: session}
			if session.Target.Kind == KindPod {
				credential, credentialErr := s.execCredential(ctx, workspaceID, session.Target.ClusterID)
				if credentialErr != nil {
					_ = s.Close(ctx, session.ID, "credential_unavailable")
					return nil, credentialErr
				}
				claim.Credential = &credential
			}
			s.publishBoth(session.ID)
			return claim, nil
		}
		if !sqlkit.IsNotFound(err) {
			if ctx.Err() != nil {
				return nil, nil
			}
			s.opts.Logger.Warn("shell_claim_failed", "error", err.Error())
			return nil, errUnavailable()
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return nil, nil
		}
		// Periodically recheck for sessions created on another control-plane instance.
		timer := time.NewTimer(min(remaining, 2*time.Second))
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, nil
		case <-signal:
			timer.Stop()
		case <-timer.C:
		}
	}
}

// Input returns gateway frames after the given sequence and acknowledges everything before it.
func (s *Service) Input(ctx context.Context, machineID, sessionID string, after int64, wait time.Duration) (InputResult, error) {
	state, closeReason, err := s.sessionStateForMachine(ctx, machineID, sessionID)
	if err != nil {
		return InputResult{}, err
	}
	return s.pollInput(ctx, sessionID, state, closeReason, after, wait)
}

func (s *Service) pollInput(ctx context.Context, sessionID, state, closeReason string, after int64, wait time.Duration) (InputResult, error) {
	if wait <= 0 {
		wait = 20 * time.Second
	}
	if wait > 25*time.Second {
		wait = 25 * time.Second
	}
	if state == stateClaimed {
		_, _ = s.pool.Exec(ctx, `UPDATE shell_sessions SET last_seen_at = $2 WHERE id = $1`, sessionID, s.now())
	}
	if after > 0 {
		if _, err := s.pool.Exec(ctx, `
			DELETE FROM shell_frames
			WHERE session_id = $1 AND direction = 'in' AND seq <= $2`, sessionID, after); err != nil {
			return InputResult{}, errUnavailable()
		}
	}
	deadline := time.Now().Add(wait)
	signalKey := inputSignalKey(sessionID)
	signal, stop := s.hub.subscribe(signalKey)
	defer func() { stop() }()
	for {
		frames, err := s.readFrames(ctx, sessionID, "in", after, maxFramesPerCall)
		if err != nil {
			return InputResult{}, err
		}
		if len(frames) > 0 {
			_, _ = s.pool.Exec(ctx, `UPDATE shell_sessions SET last_seen_at = $2 WHERE id = $1`, sessionID, s.now())
			return InputResult{Frames: frames, State: state, CloseReason: closeReason}, nil
		}
		state, closeReason, err = s.sessionState(ctx, sessionID)
		if err != nil {
			return InputResult{}, err
		}
		if state == stateClosed {
			return InputResult{State: state, CloseReason: closeReason}, nil
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return InputResult{State: state, CloseReason: closeReason}, nil
		}
		timer := time.NewTimer(min(remaining, 250*time.Millisecond))
		select {
		case <-ctx.Done():
			timer.Stop()
			return InputResult{State: state, CloseReason: closeReason}, nil
		case <-signal:
			timer.Stop()
			signal, stop = s.resubscribe(signalKey, stop)
		case <-timer.C:
		}
	}
}

// AppendOutput stores output frames unless the unread backlog would exceed the cap.
func (s *Service) AppendOutput(ctx context.Context, machineID, sessionID string, frames []InputFrame) (OutputAck, error) {
	state, _, err := s.sessionStateForMachine(ctx, machineID, sessionID)
	if err != nil {
		return OutputAck{}, err
	}
	return s.appendOutputForSession(ctx, sessionID, state, frames)
}

func (s *Service) appendOutputForSession(ctx context.Context, sessionID, state string, frames []InputFrame) (OutputAck, error) {
	if state == stateClosed {
		return OutputAck{State: state}, nil
	}
	total := 0
	for _, frame := range frames {
		if frame.Stream != streamStdout && frame.Stream != streamStderr {
			return OutputAck{}, errTargetInvalid("frame_stream_invalid", "")
		}
		if len(frame.Payload) > maxFramePayload {
			return OutputAck{}, errTargetInvalid("frame_too_large", "")
		}
		total += len(frame.Payload)
	}
	if len(frames) > maxFramesPerCall || total > maxCallBytes {
		return OutputAck{}, errTargetInvalid("frame_batch_too_large", "")
	}
	if len(frames) == 0 {
		return OutputAck{Accepted: true, State: state}, nil
	}
	ack, err := s.storeFrames(ctx, sessionID, "out", state, frames, total, s.opts.OutputBacklogBytes, 50*time.Millisecond)
	if err != nil || !ack.Accepted {
		return ack, err
	}
	s.hub.publish(outputSignalKey(sessionID))
	_, _ = s.pool.Exec(ctx, `UPDATE shell_sessions SET last_seen_at = $2 WHERE id = $1`, sessionID, s.now())
	return ack, nil
}

// TouchReader records that the gateway is still reading this session.
func (s *Service) TouchReader(ctx context.Context, sessionID string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE shell_sessions SET reader_seen_at = $2 WHERE id = $1 AND state = 'claimed'`, sessionID, s.now())
	if err != nil {
		return errUnavailable()
	}
	return nil
}

// ReadOutput returns the next output frames for the gateway.
func (s *Service) ReadOutput(ctx context.Context, sessionID string, after int64) (OutputBatch, error) {
	var batch OutputBatch
	err := s.pool.QueryRow(ctx, `
		SELECT state, coalesce(close_reason, ''), exit_code, coalesce(error_code, ''), coalesce(error_detail, '')
		FROM shell_sessions WHERE id = $1`, sessionID).Scan(
		&batch.State, &batch.CloseReason, &batch.ExitCode, &batch.ErrorCode, &batch.ErrorDetail)
	if err != nil {
		if sqlkit.IsNotFound(err) {
			return OutputBatch{}, errNotFound("shell_session_not_found")
		}
		return OutputBatch{}, errUnavailable()
	}
	frames, err := s.readFrames(ctx, sessionID, "out", after, maxFramesPerCall)
	if err != nil {
		return OutputBatch{}, err
	}
	batch.Frames = frames
	return batch, nil
}

// WaitOutput returns pending output frames or waits up to wait for new output or session close.
func (s *Service) WaitOutput(ctx context.Context, sessionID string, after int64, wait time.Duration) (OutputBatch, error) {
	if wait <= 0 {
		wait = 5 * time.Second
	}
	if wait > 15*time.Second {
		wait = 15 * time.Second
	}
	deadline := time.Now().Add(wait)
	signalKey := outputSignalKey(sessionID)
	signal, stop := s.hub.subscribe(signalKey)
	defer func() { stop() }()
	for {
		batch, err := s.ReadOutput(ctx, sessionID, after)
		if err != nil {
			return OutputBatch{}, err
		}
		if len(batch.Frames) > 0 || batch.State == stateClosed {
			return batch, nil
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return batch, nil
		}
		timer := time.NewTimer(min(remaining, time.Second))
		select {
		case <-ctx.Done():
			timer.Stop()
			return OutputBatch{}, ctx.Err()
		case <-signal:
			timer.Stop()
			signal, stop = s.resubscribe(signalKey, stop)
		case <-timer.C:
		}
	}
}

// AckOutput drops output frames the gateway has written to the SSH client.
func (s *Service) AckOutput(ctx context.Context, sessionID string, upto int64) error {
	if upto <= 0 {
		return nil
	}
	if _, err := s.pool.Exec(ctx, `
		DELETE FROM shell_frames
		WHERE session_id = $1 AND direction = 'out' AND seq <= $2`, sessionID, upto); err != nil {
		return errUnavailable()
	}
	return nil
}

// AppendInput stores gateway frames for the Daemon. Accepted=false asks the caller to wait and retry.
func (s *Service) AppendInput(ctx context.Context, sessionID string, frames []InputFrame) (OutputAck, error) {
	state, _, err := s.sessionState(ctx, sessionID)
	if err != nil {
		return OutputAck{}, err
	}
	if state == stateClosed {
		return OutputAck{State: state}, nil
	}
	if state != stateClaimed {
		return OutputAck{State: state, RetryAfter: 30 * time.Millisecond}, nil
	}
	total := 0
	for _, frame := range frames {
		switch frame.Stream {
		case streamStdin, streamResize, streamEOF:
		default:
			return OutputAck{}, errTargetInvalid("frame_stream_invalid", "")
		}
		if len(frame.Payload) > maxFramePayload {
			return OutputAck{}, errTargetInvalid("frame_too_large", "")
		}
		if frame.Stream == streamResize && len(frame.Payload) == 0 {
			return OutputAck{}, errTargetInvalid("resize_payload_missing", "")
		}
		total += len(frame.Payload)
	}
	if len(frames) > maxFramesPerCall || total > maxCallBytes {
		return OutputAck{}, errTargetInvalid("frame_batch_too_large", "")
	}
	if len(frames) == 0 {
		return OutputAck{Accepted: true, State: state}, nil
	}
	ack, err := s.storeFrames(ctx, sessionID, "in", state, frames, total, s.opts.InputBacklogBytes, 30*time.Millisecond)
	if err != nil || !ack.Accepted {
		return ack, err
	}
	s.hub.publish(inputSignalKey(sessionID))
	return ack, nil
}

func (s *Service) storeFrames(ctx context.Context, sessionID, direction, state string, frames []InputFrame,
	total, capBytes int, retryAfter time.Duration) (OutputAck, error) {
	pending, err := sqlkit.QueryScalar[int](ctx, s.pool, `
		SELECT coalesce(sum(length(payload)), 0)
		FROM shell_frames
		WHERE session_id = $1 AND direction = $2`, sessionID, direction)
	if err != nil {
		return OutputAck{}, errUnavailable()
	}
	if pending+total > capBytes {
		return OutputAck{PendingBytes: pending, RetryAfter: retryAfter, State: state}, nil
	}
	if err := s.insertFrames(ctx, sessionID, direction, frames); err != nil {
		return OutputAck{}, err
	}
	return OutputAck{Accepted: true, PendingBytes: pending + total, State: state}, nil
}

func (s *Service) sessionState(ctx context.Context, sessionID string) (string, string, error) {
	return s.loadSessionState(ctx, `SELECT state, coalesce(close_reason, '') FROM shell_sessions WHERE id = $1`, sessionID)
}

func (s *Service) sessionStateForMachine(ctx context.Context, machineID, sessionID string) (string, string, error) {
	return s.loadSessionState(ctx, `SELECT state, coalesce(close_reason, '') FROM shell_sessions WHERE id = $1 AND machine_id = $2`, sessionID, machineID)
}

func (s *Service) loadSessionState(ctx context.Context, query string, args ...any) (string, string, error) {
	var state, closeReason string
	if err := s.pool.QueryRow(ctx, query, args...).Scan(&state, &closeReason); err != nil {
		if sqlkit.IsNotFound(err) {
			return "", "", errNotFound("shell_session_not_found")
		}
		return "", "", errUnavailable()
	}
	return state, closeReason, nil
}

func (s *Service) readFrames(ctx context.Context, sessionID, direction string, after int64, limit int) ([]Frame, error) {
	frames, err := sqlkit.QueryAllCap(ctx, s.pool, limit, `
		SELECT seq, stream, payload
		FROM shell_frames
		WHERE session_id = $1 AND direction = $2 AND seq > $3
		ORDER BY seq
		LIMIT $4`, func(row sqlkit.Scanner) (Frame, error) {
		var frame Frame
		err := row.Scan(&frame.Seq, &frame.Stream, &frame.Payload)
		return frame, err
	}, sessionID, direction, after, limit)
	if err != nil {
		return nil, errUnavailable()
	}
	return frames, nil
}

func (s *Service) insertFrames(ctx context.Context, sessionID, direction string, frames []InputFrame) error {
	if len(frames) == 0 {
		return nil
	}
	values := make([]string, 0, len(frames))
	args := make([]any, 0, 2+len(frames)*2)
	args = append(args, sessionID, direction)
	for index, frame := range frames {
		values = append(values, fmt.Sprintf("($1,$2,$%d,$%d)", 3+index*2, 4+index*2))
		args = append(args, frame.Stream, frame.Payload)
	}
	if _, err := s.pool.Exec(ctx, `
		INSERT INTO shell_frames (session_id, direction, stream, payload)
		VALUES `+strings.Join(values, ","), args...); err != nil {
		return errUnavailable()
	}
	return nil
}
