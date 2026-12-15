package shell

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

const (
	kubeChannelStdin  byte = 0
	kubeChannelStdout byte = 1
	kubeChannelStderr byte = 2
	kubeChannelError  byte = 3
	kubeChannelResize byte = 4
	kubeChannelClose  byte = 255

	kubeProtoV5 = "v5.channel.k8s.io"
	kubeProtoV4 = "v4.channel.k8s.io"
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

// claimPodSessionOrExit marks the session claimed, closing it with a visible error when the
// claim cannot be recorded so the gateway does not wait for a runner that will never start.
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
	existing, err := s.Get(ctx, sessionID)
	if err != nil {
		return err
	}
	return s.exitSession(ctx, existing, exitCode, errorCode, detail)
}

func (s *Service) appendPodOutput(ctx context.Context, sessionID string, frames []InputFrame) (OutputAck, error) {
	session, err := s.Get(ctx, sessionID)
	if err != nil {
		return OutputAck{}, err
	}
	return s.appendOutputForSession(ctx, session, frames)
}

func (s *Service) readPodInput(ctx context.Context, sessionID string, after int64, wait time.Duration) (InputResult, error) {
	session, err := s.Get(ctx, sessionID)
	if err != nil {
		return InputResult{}, err
	}
	return s.pollInput(ctx, session, after, wait)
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
		resizePayload, _ := json.Marshal(struct {
			Width  int `json:"Width"`
			Height int `json:"Height"`
		}{Width: session.Cols, Height: session.Rows})
		if err := writeChannel(kubeChannelResize, resizePayload); err != nil {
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
					// A failed ping means the connection is half-open; closing it wakes the reader so
					// the session ends instead of looking alive through heartbeats.
					logger.Warn("pod_exec_ping_failed", "error", err.Error())
					_ = conn.Close()
					return
				}
				s.touchPodSession(sessionCtx, session.ID)
			}
		}
	}()

	exitCode, errCode, errDetail, readErr := readKubeExecOutput(conn, outputs)
	// Stop producing output, then let the writer store the frames still queued in the channel.
	// Cancelling first would drop the tail of a command that exits immediately after printing.
	close(outputs)
	<-writerDone
	cancel()
	select {
	case <-inputDone:
	case <-time.After(2 * time.Second):
	}

	if errCode == "" && errDetail == "" && readErr != nil {
		current, lookupErr := s.Get(context.Background(), session.ID)
		if lookupErr == nil && current.State == stateClosed {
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

func dialKubeExec(session Session, cred ExecCredential) (*websocket.Conn, error) {
	wsURL, err := buildKubeExecURL(cred.APIServer, session)
	if err != nil {
		return nil, err
	}
	var tlsConfig *tls.Config
	if strings.TrimSpace(cred.CAPEM) != "" {
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM([]byte(cred.CAPEM)) {
			return nil, errors.New("invalid cluster CA certificate")
		}
		tlsConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	}
	dialer := websocket.Dialer{
		TLSClientConfig:  tlsConfig,
		HandshakeTimeout: 15 * time.Second,
		Subprotocols:     []string{kubeProtoV5, kubeProtoV4},
	}
	headers := http.Header{}
	if strings.TrimSpace(cred.Token) != "" {
		headers.Set("Authorization", "Bearer "+strings.TrimSpace(cred.Token))
	}
	dialCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	conn, resp, err := dialer.DialContext(dialCtx, wsURL, headers)
	if err != nil {
		return nil, formatKubeDialError(err, resp)
	}
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	return conn, nil
}

func buildKubeExecURL(apiServer string, session Session) (string, error) {
	parsed, err := url.Parse(strings.TrimRight(strings.TrimSpace(apiServer), "/"))
	if err != nil || parsed.Host == "" {
		return "", errors.New("invalid cluster API server address")
	}
	switch parsed.Scheme {
	case "https":
		parsed.Scheme = "wss"
	case "http":
		parsed.Scheme = "ws"
	case "wss", "ws":
	default:
		return "", fmt.Errorf("unsupported cluster API server scheme %q", parsed.Scheme)
	}
	basePath := strings.TrimRight(parsed.Path, "/")
	parsed.Path = fmt.Sprintf("%s/api/v1/namespaces/%s/pods/%s/exec",
		basePath, url.PathEscape(session.Target.Namespace), url.PathEscape(session.Target.Pod))

	query := url.Values{}
	query.Set("stdin", "1")
	query.Set("stdout", "1")
	if session.TTY {
		query.Set("tty", "1")
	} else {
		query.Set("stderr", "1")
	}
	if session.Target.Container != "" {
		query.Set("container", session.Target.Container)
	}
	script := session.Command
	if strings.TrimSpace(script) == "" {
		script = "if command -v bash >/dev/null 2>&1; then exec bash; else exec sh; fi"
	}
	query.Add("command", "sh")
	query.Add("command", "-lc")
	query.Add("command", script)
	parsed.RawQuery = query.Encode()
	return parsed.String(), nil
}

func formatKubeDialError(dialErr error, resp *http.Response) error {
	if resp == nil {
		return dialErr
	}
	defer func() {
		if resp.Body != nil {
			_ = resp.Body.Close()
		}
	}()
	if resp.Body != nil {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		var status struct {
			Message string `json:"message"`
			Reason  string `json:"reason"`
		}
		if json.Unmarshal(body, &status) == nil {
			if msg := strings.TrimSpace(status.Message); msg != "" {
				return fmt.Errorf("cluster API %d: %s", resp.StatusCode, friendlyPodExecError(msg))
			}
			if reason := strings.TrimSpace(status.Reason); reason != "" {
				return fmt.Errorf("cluster API %d: %s", resp.StatusCode, friendlyPodExecError(reason))
			}
		}
	}
	return fmt.Errorf("cluster API %d: %v", resp.StatusCode, dialErr)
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
			select {
			case <-ctx.Done():
				return
			case <-time.After(500 * time.Millisecond):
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
					payload, _ := json.Marshal(struct {
						Width  int `json:"Width"`
						Height int `json:"Height"`
					}{Width: size.Cols, Height: size.Rows})
					if err := writeChannel(kubeChannelResize, payload); err != nil {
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
			select {
			case <-ctx.Done():
				return
			case <-time.After(delay):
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

func readKubeExecOutput(conn *websocket.Conn, outputs chan<- InputFrame) (int, string, string, error) {
	exitCode := 0
	errCode := ""
	errDetail := ""
	gotStatus := false
	for {
		msgType, payload, err := conn.ReadMessage()
		if err != nil {
			if gotStatus || websocket.IsCloseError(err, websocket.CloseNormalClosure, websocket.CloseGoingAway) {
				return exitCode, errCode, errDetail, nil
			}
			return exitCode, errCode, errDetail, err
		}
		if (msgType != websocket.BinaryMessage && msgType != websocket.TextMessage) || len(payload) == 0 {
			continue
		}
		channel := payload[0]
		body := payload[1:]
		switch channel {
		case kubeChannelStdout:
			emitChunkedFrames(streamStdout, body, outputs)
		case kubeChannelStderr:
			emitChunkedFrames(streamStderr, body, outputs)
		case kubeChannelError:
			gotStatus = true
			exitCode, errCode, errDetail = parseKubeExecStatus(body)
		}
	}
}

func emitChunkedFrames(stream string, body []byte, outputs chan<- InputFrame) {
	for len(body) > 0 {
		size := len(body)
		if size > maxFramePayload {
			size = maxFramePayload
		}
		chunk := make([]byte, size)
		copy(chunk, body[:size])
		outputs <- InputFrame{Stream: stream, Payload: chunk}
		body = body[size:]
	}
}

func parseKubeExecStatus(payload []byte) (int, string, string) {
	var status struct {
		Status  string `json:"status"`
		Message string `json:"message"`
		Reason  string `json:"reason"`
		Details *struct {
			Causes []struct {
				Reason  string `json:"reason"`
				Message string `json:"message"`
			} `json:"causes"`
		} `json:"details"`
	}
	if err := json.Unmarshal(payload, &status); err != nil {
		return 1, "pod_exec_failed", strings.TrimSpace(string(payload))
	}
	if strings.EqualFold(status.Status, "Success") {
		return 0, "", ""
	}
	if status.Reason == "NonZeroExitCode" && status.Details != nil {
		for _, cause := range status.Details.Causes {
			if cause.Reason == "ExitCode" {
				if code, err := strconv.Atoi(strings.TrimSpace(cause.Message)); err == nil {
					return code, "", ""
				}
			}
		}
	}
	detail := strings.TrimSpace(status.Message)
	if detail == "" {
		detail = strings.TrimSpace(status.Reason)
	}
	return 1, "pod_exec_failed", friendlyPodExecError(detail)
}

// friendlyPodExecError translates opaque container-runtime missing-shell failures into
// actionable guidance while preserving the original error detail.
func friendlyPodExecError(detail string) string {
	trimmed := strings.TrimSpace(detail)
	if trimmed == "" {
		return ""
	}
	lower := strings.ToLower(trimmed)
	missingShell := strings.Contains(lower, "executable file not found") ||
		((strings.Contains(lower, "no such file or directory") || strings.Contains(lower, "not found")) &&
			(strings.Contains(lower, `exec: "sh"`) || strings.Contains(lower, "/bin/sh") || strings.Contains(lower, "oci runtime exec failed")))
	if missingShell {
		return fmt.Sprintf("container image does not contain a POSIX shell (sh/bash); distroless or minimal containers do not support interactive shell sessions (%s)", trimmed)
	}
	return trimmed
}
