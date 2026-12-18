package botstage

import (
	"context"
	"encoding/base64"
	"strings"
	"time"

	"github.com/google/uuid"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// CaptureScreenshot returns the latest cached frame when available (and !fresh), or requests
// an on-demand screenshot from the Daemon, waiting up to wait before cleaning up ephemeral state.
func (s *Service) CaptureScreenshot(ctx context.Context, target ViewerTarget, fresh bool, wait time.Duration) (Frame, error) {
	if wait <= 0 {
		wait = 8 * time.Second
	}
	now := s.opts.Now().UTC()
	key := sessionKey{
		workspaceID: target.WorkspaceID,
		agentID:     target.AgentID,
		sessionName: target.SessionName,
	}

	s.mu.Lock()
	ss, ok := s.byKey[key]
	if ok && ss.state != SessionClosed && !fresh && ss.latestFrame != nil && len(ss.latestFrame.Data) > 0 {
		frame := *ss.latestFrame
		s.mu.Unlock()
		return frame, nil
	}

	created := false
	if !ok || ss.state == SessionClosed {
		if s.openMachineSessionsLocked(target.MachineID) >= s.opts.MaxSessionsPerMachine {
			s.mu.Unlock()
			return Frame{}, v1.NewAPIError(v1.ErrConflict, map[string]any{
				"reason":     "machine_stage_limit",
				"limit":      s.opts.MaxSessionsPerMachine,
				"machine_id": target.MachineID,
			})
		}
		cfg := NormalizeStreamConfig(StreamConfig{MaxFPS: 1, MaxWidth: 1280, Quality: 82})
		ss = newStageSession(uuid.NewString(), key, target.MachineID, target.MachineName, cfg, true, now)
		s.byID[ss.id] = ss
		s.byKey[key] = ss
		created = true
	}
	waiter := make(chan Frame, 1)
	ss.screenshotWaiters[waiter] = struct{}{}
	ss.screenshotSeq++
	if created {
		s.notifyMachineLocked(target.MachineID)
	} else {
		ss.wakeDaemon()
	}
	sessionID := ss.id
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		cur, exists := s.byID[sessionID]
		if !exists {
			return
		}
		delete(cur.screenshotWaiters, waiter)
		if cur.state != SessionClosed && len(cur.viewers) == 0 && len(cur.screenshotWaiters) == 0 {
			released := s.closeSessionLocked(cur, "screenshot_done", "", "", s.opts.Now().UTC())
			if released != nil {
				go s.emitReleased(released)
			}
		}
	}()

	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case frame, ok := <-waiter:
		if !ok || len(frame.Data) == 0 {
			return Frame{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{"reason": "stage_frame_unavailable"})
		}
		return frame, nil
	case <-timer.C:
		return Frame{}, v1.NewAPIError(v1.ErrTimeout, map[string]any{"reason": "stage_screenshot_timeout"})
	case <-ctx.Done():
		return Frame{}, v1.NewAPIError(v1.ErrTimeout, map[string]any{"reason": "stage_screenshot_cancelled"})
	}
}

// Claim long-polls for one queued stage session assigned to machineID. Returns nil when wait expires.
func (s *Service) Claim(ctx context.Context, workspaceID, machineID string, wait time.Duration) (*DaemonClaim, error) {
	wait = clampWait(wait)
	deadline := time.Now().Add(wait)
	for {
		now := s.opts.Now().UTC()
		s.mu.Lock()
		var candidate *stageSession
		for _, ss := range s.byKey {
			if ss.state != SessionQueued || ss.machineID != machineID || ss.key.workspaceID != workspaceID {
				continue
			}
			if len(ss.viewers) == 0 && len(ss.screenshotWaiters) == 0 {
				s.closeSessionLocked(ss, "no_viewers", "", "", now)
				continue
			}
			if candidate == nil || ss.createdAt.Before(candidate.createdAt) {
				candidate = ss
			}
		}
		if candidate != nil {
			candidate.state = SessionActive
			candidate.streamState = StreamWaitingSession
			candidate.claimedAt = now
			candidate.daemonLastSeen = now
			claim := &DaemonClaim{
				ID:             candidate.id,
				AgentID:        candidate.key.agentID,
				SessionName:    candidate.key.sessionName,
				MaxFPS:         candidate.effCfg.MaxFPS,
				MaxWidth:       candidate.effCfg.MaxWidth,
				Quality:        candidate.effCfg.Quality,
				ScreenshotOnly: candidate.screenshotOnly,
				ScreenshotSeq:  candidate.screenshotSeq,
			}
			candidate.broadcastState()
			s.mu.Unlock()
			return claim, nil
		}
		sig := s.machineSignalLocked(machineID)
		s.mu.Unlock()

		remaining := time.Until(deadline)
		if remaining <= 0 {
			return nil, nil
		}
		timer := time.NewTimer(remaining)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, nil
		case <-sig:
			timer.Stop()
		case <-timer.C:
			return nil, nil
		}
	}
}

// PollCommands acknowledges input commands <= after and long-polls for new inputs, config changes,
// screenshot requests, or session closure.
func (s *Service) PollCommands(ctx context.Context, workspaceID, machineID, sessionID string, after int64, lastConfigFPS, lastConfigWidth, lastConfigQuality int, lastScreenshotSeq int64, wait time.Duration) (DaemonCommands, error) {
	wait = clampWait(wait)
	deadline := time.Now().Add(wait)
	for {
		now := s.opts.Now().UTC()
		s.mu.Lock()
		ss, ok := s.byID[sessionID]
		if !ok || ss.key.workspaceID != workspaceID || ss.machineID != machineID {
			s.mu.Unlock()
			return DaemonCommands{}, v1.NewAPIError(v1.ErrNotFound, map[string]any{"resource": "stage_session"})
		}
		if ss.state == SessionActive {
			ss.daemonLastSeen = now
		}
		if after > 0 && len(ss.inputs) > 0 {
			kept := ss.inputs[:0]
			for _, cmd := range ss.inputs {
				if cmd.Seq > after {
					kept = append(kept, cmd)
				}
			}
			ss.inputs = kept
		}
		pending := make([]InputCommand, 0, len(ss.inputs))
		for _, cmd := range ss.inputs {
			if cmd.Seq > after {
				pending = append(pending, cmd)
			}
		}
		cfgChanged := (lastConfigFPS > 0 && ss.effCfg.MaxFPS != lastConfigFPS) ||
			(lastConfigWidth > 0 && ss.effCfg.MaxWidth != lastConfigWidth) ||
			(lastConfigQuality > 0 && ss.effCfg.Quality != lastConfigQuality)
		shotRequested := ss.screenshotSeq > lastScreenshotSeq

		if ss.state == SessionClosed || len(pending) > 0 || cfgChanged || shotRequested {
			res := daemonCommandsSnapshot(ss, pending)
			s.mu.Unlock()
			return res, nil
		}
		sig := ss.daemonSig
		s.mu.Unlock()

		remaining := time.Until(deadline)
		if remaining <= 0 {
			s.mu.Lock()
			res := daemonCommandsSnapshot(ss, []InputCommand{})
			s.mu.Unlock()
			return res, nil
		}
		timer := time.NewTimer(remaining)
		select {
		case <-ctx.Done():
			timer.Stop()
			return DaemonCommands{State: SessionActive, Inputs: []InputCommand{}}, nil
		case <-sig:
			timer.Stop()
		case <-timer.C:
		}
	}
}

func daemonCommandsSnapshot(ss *stageSession, inputs []InputCommand) DaemonCommands {
	return DaemonCommands{
		State:         ss.state,
		CloseReason:   ss.closeReason,
		MaxFPS:        ss.effCfg.MaxFPS,
		MaxWidth:      ss.effCfg.MaxWidth,
		Quality:       ss.effCfg.Quality,
		ScreenshotSeq: ss.screenshotSeq,
		Inputs:        inputs,
	}
}

func clampWait(wait time.Duration) time.Duration {
	if wait < 0 {
		return 0
	}
	if wait > 25*time.Second {
		return 25 * time.Second
	}
	return wait
}

// PushFrame accepts one compressed JPEG frame (or status heartbeat) from the owning machine Daemon
// and broadcasts it to all active viewers without blocking on slow receivers.
func (s *Service) PushFrame(workspaceID, machineID, sessionID string, in FrameUpload) (FrameAck, error) {
	raw, b64, contentType, frameURL, frameTitle, source, err := decodeFrameUpload(in)
	if err != nil {
		return FrameAck{}, err
	}

	now := s.opts.Now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()

	ss, ok := s.byID[sessionID]
	if !ok || ss.key.workspaceID != workspaceID || ss.machineID != machineID {
		return FrameAck{}, v1.NewAPIError(v1.ErrNotFound, map[string]any{"resource": "stage_session"})
	}
	if ss.state == SessionClosed {
		return FrameAck{State: SessionClosed, CloseReason: ss.closeReason}, nil
	}
	ss.daemonLastSeen = now

	prevState := ss.streamState
	var prevURL, prevTitle string
	if ss.latestFrame != nil {
		prevURL = ss.latestFrame.URL
		prevTitle = ss.latestFrame.Title
	}

	if len(raw) > 0 {
		ss.frameSeq++
		frame := Frame{
			Seq:         ss.frameSeq,
			Data:        raw,
			DataBase64:  b64,
			ContentType: contentType,
			Width:       max(0, in.Width),
			Height:      max(0, in.Height),
			URL:         frameURL,
			Title:       frameTitle,
			Source:      source,
			CapturedAt:  now,
		}
		ss.latestFrame = &frame
		ss.streamState = StreamLive
		ss.errorCode = ""
		ss.errorDetail = ""
		for _, v := range ss.viewers {
			v.sendFrame(frame)
		}
		for ch := range ss.screenshotWaiters {
			select {
			case ch <- frame:
			default:
			}
			delete(ss.screenshotWaiters, ch)
		}
	} else {
		switch strings.TrimSpace(in.Status) {
		case StreamWaitingSession:
			ss.streamState = StreamWaitingSession
			ss.errorCode = ""
			ss.errorDetail = ""
		case StreamError:
			ss.streamState = StreamError
			ss.errorCode = truncateRunes(strings.TrimSpace(in.ErrorCode), 64)
			ss.errorDetail = truncateRunes(strings.TrimSpace(in.ErrorDetail), 300)
		case StreamLive:
			ss.streamState = StreamLive
		}
	}

	if ss.streamState != prevState || (ss.latestFrame != nil && (ss.latestFrame.URL != prevURL || ss.latestFrame.Title != prevTitle)) {
		ss.broadcastState()
	}

	if len(ss.viewers) == 0 && len(ss.screenshotWaiters) == 0 {
		if released := s.closeSessionLocked(ss, "no_viewers", "", "", now); released != nil {
			go s.emitReleased(released)
		}
	}

	return FrameAck{
		State:         ss.state,
		CloseReason:   ss.closeReason,
		ViewerCount:   len(ss.viewers),
		MaxFPS:        ss.effCfg.MaxFPS,
		MaxWidth:      ss.effCfg.MaxWidth,
		Quality:       ss.effCfg.Quality,
		ScreenshotSeq: ss.screenshotSeq,
	}, nil
}

func decodeFrameUpload(in FrameUpload) (raw []byte, b64, contentType, frameURL, frameTitle, source string, err error) {
	raw = in.Data
	b64 = strings.TrimSpace(in.DataBase64)
	if len(raw) == 0 && b64 != "" {
		if base64.StdEncoding.DecodedLen(len(b64)) > MaxFrameBytes+64 {
			return nil, "", "", "", "", "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "stage_frame_too_large"})
		}
		decoded, decErr := base64.StdEncoding.DecodeString(b64)
		if decErr != nil {
			return nil, "", "", "", "", "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "stage_frame_invalid_base64"})
		}
		raw = decoded
	} else if len(raw) > 0 && b64 == "" {
		b64 = base64.StdEncoding.EncodeToString(raw)
	}
	if len(raw) > MaxFrameBytes {
		return nil, "", "", "", "", "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "stage_frame_too_large"})
	}
	contentType = strings.TrimSpace(in.ContentType)
	if contentType == "" {
		contentType = "image/jpeg"
	}
	if contentType != "image/jpeg" && contentType != "image/png" && contentType != "image/webp" {
		return nil, "", "", "", "", "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "stage_frame_invalid_content_type"})
	}
	frameURL = strings.TrimSpace(in.URL)
	if len(frameURL) > maxURLBytes {
		frameURL = frameURL[:maxURLBytes]
	}
	frameTitle = truncateRunes(strings.TrimSpace(in.Title), maxTitleRunes)
	source = strings.TrimSpace(in.Source)
	if source != "stream" && source != "screenshot" {
		source = "stream"
	}
	return raw, b64, contentType, frameURL, frameTitle, source, nil
}

// CloseByDaemon closes a session initiated by the owning machine Daemon.
func (s *Service) CloseByDaemon(workspaceID, machineID, sessionID, reason, errCode, errDetail string) error {
	now := s.opts.Now().UTC()
	s.mu.Lock()
	ss, ok := s.byID[sessionID]
	if !ok || ss.key.workspaceID != workspaceID || ss.machineID != machineID {
		s.mu.Unlock()
		return v1.NewAPIError(v1.ErrNotFound, map[string]any{"resource": "stage_session"})
	}
	if reason == "" {
		reason = "daemon_closed"
	}
	released := s.closeSessionLocked(ss, reason, errCode, errDetail, now)
	s.mu.Unlock()
	s.emitReleased(released)
	return nil
}
