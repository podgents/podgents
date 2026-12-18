package sshgw

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/podgents/podgents/server/internal/shell"
)

type resizePayload struct {
	Cols int `json:"cols"`
	Rows int `json:"rows"`
}

// bridge streams terminal I/O until the remote process exits or the client disconnects.
func (s *Server) bridge(ctx context.Context, channel ssh.Channel, session shell.Session, request startRequest, resizes <-chan startRequest) {
	sessionCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	// Only a broken channel indicates disconnect; EOF is a half-close while output may continue.
	clientGone := make(chan struct{})
	go func() {
		buffer := make([]byte, 4096)
		for {
			count, err := channel.Read(buffer)
			if count > 0 {
				s.appendInput(sessionCtx, session.ID, shell.InputFrame{Stream: "stdin", Payload: append([]byte(nil), buffer[:count]...)})
			}
			if err != nil {
				if errors.Is(err, io.EOF) {
					s.appendInput(sessionCtx, session.ID, shell.InputFrame{Stream: "eof"})
				} else {
					close(clientGone)
				}
				return
			}
		}
	}()
	go func() {
		last := startRequest{cols: request.cols, rows: request.rows}
		for {
			select {
			case <-sessionCtx.Done():
				return
			case size := <-resizes:
				if size.cols == last.cols && size.rows == last.rows {
					continue
				}
				last = size
				payload, _ := json.Marshal(resizePayload{Cols: size.cols, Rows: size.rows})
				s.appendInput(sessionCtx, session.ID, shell.InputFrame{Stream: "resize", Payload: payload})
			}
		}
	}()

	exitCode := 0
	sessionEnded := false
	sessionDone := make(chan struct{})
	go func() {
		defer close(sessionDone)
		exitCode, sessionEnded = s.streamOutput(sessionCtx, channel, session.ID)
	}()

	select {
	case <-ctx.Done():
		_ = s.broker.Close(context.Background(), session.ID, "client_closed")
		return
	case <-clientGone:
		_ = s.broker.Close(context.Background(), session.ID, "client_closed")
		cancel()
		return
	case <-sessionDone:
	}
	if !sessionEnded {
		_ = s.broker.Close(context.Background(), session.ID, "client_closed")
	}
	sendExit(channel, exitCode)
	s.logger.Info("ssh_session_closed", "session_id", session.ID, "exit_code", exitCode)
}

// streamOutput writes frames to the channel until the session closes. It returns the process
// exit status, or 1 when the session ended without one.
func (s *Server) streamOutput(ctx context.Context, channel ssh.Channel, sessionID string) (int, bool) {
	var after int64
	var exitCode *int
	lastTouch := time.Time{}
	waiter, hasWaiter := s.broker.(OutputWaiter)
	for {
		if time.Since(lastTouch) >= 10*time.Second {
			_ = s.broker.TouchReader(ctx, sessionID)
			lastTouch = time.Now()
		}
		var (
			batch shell.OutputBatch
			err   error
		)
		if hasWaiter {
			batch, err = waiter.WaitOutput(ctx, sessionID, after, 10*time.Second)
		} else {
			batch, err = s.broker.ReadOutput(ctx, sessionID, after)
		}
		if err != nil {
			return 1, false
		}
		for _, frame := range batch.Frames {
			var target io.Writer = channel
			if frame.Stream == "stderr" {
				target = channel.Stderr()
			}
			if _, writeErr := target.Write(frame.Payload); writeErr != nil {
				return 1, false
			}
			after = frame.Seq
		}
		if len(batch.Frames) > 0 {
			_ = s.broker.AckOutput(ctx, sessionID, after)
		}
		if batch.State == "closed" {
			if batch.ExitCode != nil {
				exitCode = batch.ExitCode
			}
			if len(batch.Frames) == 0 {
				writeCloseReason(channel, batch, exitCode)
				if exitCode != nil {
					return *exitCode, true
				}
				return 1, true
			}
			continue
		}
		if hasWaiter {
			if ctx.Err() != nil {
				return 1, false
			}
			continue
		}
		pause := s.opts.OutputPollInterval
		if len(batch.Frames) > 0 {
			pause = time.Millisecond
		}
		timer := time.NewTimer(pause)
		select {
		case <-ctx.Done():
			timer.Stop()
			return 1, false
		case <-timer.C:
		}
	}
}

func writeCloseReason(channel ssh.Channel, batch shell.OutputBatch, exitCode *int) {
	reason := batch.ErrorCode
	if reason != "" && batch.ErrorDetail != "" {
		reason += ": " + batch.ErrorDetail
	}
	if reason == "" && exitCode == nil {
		reason = batch.CloseReason
	}
	if reason != "" {
		_, _ = fmt.Fprintf(channel.Stderr(), "podgents: %s\r\n", reason)
	}
}

// appendInput writes one frame, waiting for backlog instead of dropping terminal input.
func (s *Server) appendInput(ctx context.Context, sessionID string, frame shell.InputFrame) {
	var ticker *time.Ticker
	defer func() {
		if ticker != nil {
			ticker.Stop()
		}
	}()
	for {
		ack, err := s.broker.AppendInput(ctx, sessionID, []shell.InputFrame{frame})
		if err != nil || ack.Accepted || ack.State == "closed" {
			return
		}
		if ticker == nil {
			ticker = time.NewTicker(30 * time.Millisecond)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
