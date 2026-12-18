package shell

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// startPodSession launches the control-plane Kubernetes WebSocket exec runner for a pod session.
func (s *Service) startPodSession(session Session, cred ExecCredential) {
	go s.runPodSession(session, cred)
}

func (s *Service) runPodSession(session Session, cred ExecCredential) {
	if s.opts.PodExec != nil {
		if !s.claimPodSessionOrExit(session.ID) {
			return
		}
		code, errCode, errDetail := s.opts.PodExec(context.Background(), session, cred)
		_ = s.exitPodSession(context.Background(), session.ID, code, errCode, errDetail)
		return
	}
	s.runKubePodExec(session, cred)
}

// claimPodSessionOrExit marks the session claimed, closing it with a visible error on failure.
func (s *Service) claimPodSessionOrExit(sessionID string) bool {
	claimed, err := s.claimPodSession(context.Background(), sessionID)
	if err != nil {
		s.opts.Logger.Warn("pod_exec_claim_failed", "session_id", sessionID, "error", err.Error())
		_ = s.exitPodSession(context.Background(), sessionID, 1, "pod_exec_failed", err.Error())
		return false
	}
	return claimed
}

func (s *Service) claimPodSession(ctx context.Context, sessionID string) (bool, error) {
	now := s.now()
	tag, err := s.pool.Exec(ctx, `
		UPDATE shell_sessions
		SET state = 'claimed', claimed_at = $2, last_seen_at = $2, version = version + 1
		WHERE id = $1 AND state = 'queued' AND expires_at > $2`, sessionID, now)
	if err != nil {
		return false, errUnavailable()
	}
	if tag.RowsAffected() == 0 {
		return false, nil
	}
	s.publishBoth(sessionID)
	return true, nil
}

func (s *Service) touchPodSession(ctx context.Context, sessionID string) {
	_, _ = s.pool.Exec(ctx, `
		UPDATE shell_sessions SET last_seen_at = $2 WHERE id = $1 AND state = 'claimed'`, sessionID, s.now())
}

func (s *Service) exitPodSession(ctx context.Context, sessionID string, exitCode int, errorCode, detail string) error {
	return s.exitSession(ctx, "", sessionID, exitCode, errorCode, detail)
}

func (s *Service) appendPodOutput(ctx context.Context, sessionID string, frames []InputFrame) (OutputAck, error) {
	state, _, err := s.sessionState(ctx, sessionID)
	if err != nil {
		return OutputAck{}, err
	}
	return s.appendOutputForSession(ctx, sessionID, state, frames)
}

func (s *Service) readPodInput(ctx context.Context, sessionID string, after int64, wait time.Duration) (InputResult, error) {
	state, closeReason, err := s.sessionState(ctx, sessionID)
	if err != nil {
		return InputResult{}, err
	}
	return s.pollInput(ctx, sessionID, state, closeReason, after, wait)
}

// runKubePodExec connects directly to the cluster API pods/exec WebSocket and relays terminal
// streams between shell_frames and the container process.
func (s *Service) runKubePodExec(session Session, cred ExecCredential) {
	logger := s.opts.Logger.With("session_id", session.ID, "cluster_id", session.Target.ClusterID,
		"namespace", session.Target.Namespace, "pod", session.Target.Pod)

	conn, err := dialKubeExec(session, cred)
	if err != nil {
		logger.Warn("pod_exec_dial_failed", "error", err.Error())
		_ = s.exitPodSession(context.Background(), session.ID, 1, "pod_exec_failed", err.Error())
		return
	}
	defer func() { _ = conn.Close() }()

	if !s.claimPodSessionOrExit(session.ID) {
		return
	}

	sessionCtx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var writeMu sync.Mutex
	writeChannel := func(channel byte, payload []byte) error {
		frame := make([]byte, 1+len(payload))
		frame[0] = channel
		copy(frame[1:], payload)
		writeMu.Lock()
		defer writeMu.Unlock()
		return conn.WriteMessage(websocket.BinaryMessage, frame)
	}

	if session.TTY && session.Cols > 0 && session.Rows > 0 {
		if err := writeChannel(kubeChannelResize, marshalKubeResize(session.Cols, session.Rows)); err != nil {
			logger.Warn("pod_exec_initial_resize_failed", "error", err.Error())
			_ = s.exitPodSession(context.Background(), session.ID, 1, "pod_exec_failed", err.Error())
			return
		}
	}

	outputs := make(chan InputFrame, 64)
	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		s.postPodOutput(sessionCtx, session.ID, outputs, logger)
	}()

	inputDone := make(chan struct{})
	go func() {
		defer close(inputDone)
		s.pumpPodInput(sessionCtx, session, conn, writeChannel, logger)
	}()

	go func() {
		ticker := time.NewTicker(20 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-sessionCtx.Done():
				return
			case <-ticker.C:
				writeMu.Lock()
				err := conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(5*time.Second))
				writeMu.Unlock()
				if err != nil {
					logger.Warn("pod_exec_ping_failed", "error", err.Error())
					_ = conn.Close()
					return
				}
				s.touchPodSession(sessionCtx, session.ID)
			}
		}
	}()

	exitCode, errCode, errDetail, readErr := readKubeExecOutput(conn, outputs)
	// Drain queued output frames before cancelling sessionCtx so trailing output is preserved.
	close(outputs)
	<-writerDone
	cancel()
	timer := time.NewTimer(2 * time.Second)
	select {
	case <-inputDone:
		timer.Stop()
	case <-timer.C:
	}

	if errCode == "" && errDetail == "" && readErr != nil {
		state, _, lookupErr := s.sessionState(context.Background(), session.ID)
		if lookupErr == nil && state == stateClosed {
			return
		}
		exitCode = 1
		errCode = "pod_exec_failed"
		errDetail = readErr.Error()
	}
	if err := s.exitPodSession(context.Background(), session.ID, exitCode, errCode, errDetail); err != nil {
		logger.Warn("pod_exec_exit_failed", "error", err.Error())
	}
}

func (s *Service) pumpPodInput(ctx context.Context, session Session, conn *websocket.Conn,
	writeChannel func(byte, []byte) error, logger interface{ Warn(string, ...any) }) {
	var after int64
	supportsV5Close := conn.Subprotocol() == kubeProtoV5
	for {
		result, err := s.readPodInput(ctx, session.ID, after, 20*time.Second)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			logger.Warn("pod_exec_input_failed", "error", err.Error())
			timer := time.NewTimer(500 * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
			continue
		}
		for _, frame := range result.Frames {
			after = frame.Seq
			switch frame.Stream {
			case streamStdin:
				if err := writeChannel(kubeChannelStdin, frame.Payload); err != nil {
					return
				}
			case streamResize:
				if !session.TTY {
					continue
				}
				var size struct {
					Cols int `json:"cols"`
					Rows int `json:"rows"`
				}
				if json.Unmarshal(frame.Payload, &size) == nil && size.Cols > 0 && size.Rows > 0 {
					if err := writeChannel(kubeChannelResize, marshalKubeResize(size.Cols, size.Rows)); err != nil {
						return
					}
				}
			case streamEOF:
				if supportsV5Close {
					if err := writeChannel(kubeChannelClose, []byte{kubeChannelStdin}); err != nil {
						return
					}
				} else if session.TTY {
					if err := writeChannel(kubeChannelStdin, []byte{4}); err != nil {
						return
					}
				}
			}
		}
		if result.State == stateClosed {
			_ = conn.Close()
			return
		}
	}
}

func (s *Service) postPodOutput(ctx context.Context, sessionID string, frames <-chan InputFrame, logger interface{ Warn(string, ...any) }) {
	batch := make([]InputFrame, 0, maxFramesPerCall)
	totalBytes := 0
	flush := func() {
		if len(batch) == 0 {
			return
		}
		attempts := 0
		for {
			ack, err := s.appendPodOutput(context.Background(), sessionID, batch)
			if err == nil && (ack.Accepted || ack.State == stateClosed) {
				batch = batch[:0]
				totalBytes = 0
				return
			}
			if ctx.Err() != nil {
				return
			}
			attempts++
			if attempts >= 10 {
				logger.Warn("pod_exec_output_dropped", "frames", len(batch))
				batch = batch[:0]
				totalBytes = 0
				return
			}
			delay := ack.RetryAfter
			if delay <= 0 {
				delay = 50 * time.Millisecond
			}
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
		}
	}
	timer := time.NewTimer(16 * time.Millisecond)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			flush()
			return
		case frame, ok := <-frames:
			if !ok {
				flush()
				return
			}
			batch = append(batch, frame)
			totalBytes += len(frame.Payload)
			if totalBytes >= 32<<10 || len(batch) >= maxFramesPerCall {
				flush()
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
				timer.Reset(16 * time.Millisecond)
			}
		case <-timer.C:
			flush()
			timer.Reset(16 * time.Millisecond)
		}
	}
}
