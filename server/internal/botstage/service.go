package botstage

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// Service owns ephemeral in-memory stage relay sessions, viewer fan-out, and controller locks.
type Service struct {
	opts Options

	mu         sync.Mutex
	byID       map[string]*stageSession
	byKey      map[sessionKey]*stageSession
	machineSig map[string]chan struct{}
}

// New constructs a remote stage relay service.
func New(opts Options) *Service {
	if opts.Now == nil {
		opts.Now = func() time.Time { return time.Now().UTC() }
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.MaxSessionsPerMachine <= 0 {
		opts.MaxSessionsPerMachine = 16
	}
	if opts.MaxViewersPerSession <= 0 {
		opts.MaxViewersPerSession = 16
	}
	if opts.DaemonSilence <= 0 {
		opts.DaemonSilence = 30 * time.Second
	}
	if opts.ClaimTimeout <= 0 {
		opts.ClaimTimeout = 45 * time.Second
	}
	if opts.SessionTTL <= 0 {
		opts.SessionTTL = 2 * time.Hour
	}
	if opts.ControlIdleTimeout <= 0 {
		opts.ControlIdleTimeout = 15 * time.Minute
	}
	return &Service{
		opts:       opts,
		byID:       make(map[string]*stageSession),
		byKey:      make(map[sessionKey]*stageSession),
		machineSig: make(map[string]chan struct{}),
	}
}

func (s *Service) notifyMachineLocked(machineID string) {
	if ch, ok := s.machineSig[machineID]; ok {
		close(ch)
		delete(s.machineSig, machineID)
	}
}

func (s *Service) machineSignalLocked(machineID string) <-chan struct{} {
	ch, ok := s.machineSig[machineID]
	if !ok {
		ch = make(chan struct{})
		s.machineSig[machineID] = ch
	}
	return ch
}

func (s *Service) openMachineSessionsLocked(machineID string) int {
	count := 0
	for _, ss := range s.byKey {
		if ss.machineID == machineID && ss.state != SessionClosed {
			count++
		}
	}
	return count
}

func (s *Service) emitReleased(info *ControlReleaseInfo) {
	if info == nil || s.opts.OnControlReleased == nil {
		return
	}
	s.opts.OnControlReleased(*info)
}

// Status returns the current relay snapshot for a Bot session without opening a stream.
func (s *Service) Status(workspaceID, agentID, sessionName string) StatusSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := sessionKey{workspaceID: workspaceID, agentID: agentID, sessionName: sessionName}
	ss, ok := s.byKey[key]
	if !ok || ss.state == SessionClosed {
		return StatusSnapshot{
			SessionName: sessionName,
			StreamState: StreamStopped,
			Streaming:   false,
		}
	}
	out := StatusSnapshot{
		SessionID:   ss.id,
		SessionName: sessionName,
		StreamState: ss.streamState,
		Streaming:   len(ss.viewers) > 0 && ss.state != SessionClosed,
		ViewerCount: len(ss.viewers),
		Controller:  ss.controller.info(),
	}
	if ss.latestFrame != nil && len(ss.latestFrame.Data) > 0 {
		ts := ss.latestFrame.CapturedAt
		out.HasFrame = true
		out.FrameURL = ss.latestFrame.URL
		out.FrameTitle = ss.latestFrame.Title
		out.FrameWidth = ss.latestFrame.Width
		out.FrameHeight = ss.latestFrame.Height
		out.FrameAt = &ts
	}
	return out
}

// AttachViewer attaches an authenticated browser viewer, starting an on-demand Daemon claim
// when this is the first viewer for the Bot's session.
func (s *Service) AttachViewer(target ViewerTarget) (*ViewerHandle, error) {
	now := s.opts.Now().UTC()
	cfg := NormalizeStreamConfig(target.Config)
	key := sessionKey{
		workspaceID: target.WorkspaceID,
		agentID:     target.AgentID,
		sessionName: target.SessionName,
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	ss, ok := s.byKey[key]
	if ok && ss.state != SessionClosed && ss.machineID != target.MachineID {
		// Machine routing changed (e.g. active run failed over to another slot); rotate cleanly.
		released := s.closeSessionLocked(ss, "machine_changed", "", "", now)
		if released != nil {
			go s.emitReleased(released)
		}
		ok = false
	}
	created := false
	if !ok || ss.state == SessionClosed {
		if s.openMachineSessionsLocked(target.MachineID) >= s.opts.MaxSessionsPerMachine {
			return nil, v1.NewAPIError(v1.ErrConflict, map[string]any{
				"reason":     "machine_stage_limit",
				"limit":      s.opts.MaxSessionsPerMachine,
				"machine_id": target.MachineID,
			})
		}
		ss = newStageSession(uuid.NewString(), key, target.MachineID, target.MachineName, cfg, false, now)
		s.byID[ss.id] = ss
		s.byKey[key] = ss
		created = true
	} else {
		// Upgrade an ephemeral screenshot-only session into a live viewer stream.
		ss.screenshotOnly = false
	}

	if len(ss.viewers) >= s.opts.MaxViewersPerSession {
		return nil, v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason": "stage_viewer_limit",
			"limit":  s.opts.MaxViewersPerSession,
		})
	}

	v := &viewer{
		id:       uuid.NewString(),
		userID:   target.UserID,
		userName: target.UserName,
		cfg:      cfg,
		stateCh:  make(chan StateSnapshot, 4),
		frameCh:  make(chan Frame, 1),
		done:     make(chan struct{}),
	}
	ss.viewers[v.id] = v
	cfgChanged := ss.recomputeConfig()
	if created {
		s.notifyMachineLocked(target.MachineID)
	} else if cfgChanged {
		ss.wakeDaemon()
	}

	ss.broadcastState()
	if ss.latestFrame != nil && len(ss.latestFrame.Data) > 0 {
		v.sendFrame(*ss.latestFrame)
	}

	return &ViewerHandle{
		SessionID:   ss.id,
		ViewerID:    v.id,
		SessionName: target.SessionName,
		StateCh:     v.stateCh,
		FrameCh:     v.frameCh,
		Done:        v.done,
	}, nil
}

// DetachViewer removes a viewer, releases its controller lock if held, and immediately stops
// streaming when no viewers or screenshot waiters remain.
func (s *Service) DetachViewer(sessionID, viewerID string) *ControlReleaseInfo {
	now := s.opts.Now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()

	ss, ok := s.byID[sessionID]
	if !ok {
		return nil
	}
	if v, exists := ss.viewers[viewerID]; exists {
		delete(ss.viewers, viewerID)
		v.close()
	}
	var released *ControlReleaseInfo
	if ss.controller != nil && ss.controller.viewerID == viewerID {
		released = ss.releaseController("client_disconnected", now)
	}
	if ss.state == SessionClosed {
		return released
	}
	if len(ss.viewers) == 0 && len(ss.screenshotWaiters) == 0 {
		if r := s.closeSessionLocked(ss, "no_viewers", "", "", now); r != nil && released == nil {
			released = r
		}
		return released
	}
	if ss.recomputeConfig() {
		ss.wakeDaemon()
	}
	ss.broadcastState()
	return released
}

// UpdateViewerConfig updates one viewer's desired fps/width/quality and wakes the Daemon if effective settings changed.
func (s *Service) UpdateViewerConfig(sessionID, viewerID string, cfg StreamConfig) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ss, ok := s.byID[sessionID]
	if !ok || ss.state == SessionClosed {
		return
	}
	v, ok := ss.viewers[viewerID]
	if !ok {
		return
	}
	v.cfg = NormalizeStreamConfig(cfg)
	if ss.recomputeConfig() {
		ss.wakeDaemon()
	}
}

// TriggerScreenshot signals the Daemon on an active session to push an immediate fresh frame.
func (s *Service) TriggerScreenshot(sessionID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ss, ok := s.byID[sessionID]
	if !ok || ss.state == SessionClosed {
		return
	}
	ss.screenshotSeq++
	ss.wakeDaemon()
}

func (s *Service) closeSessionLocked(ss *stageSession, reason, errCode, errDetail string, now time.Time) *ControlReleaseInfo {
	if ss.state == SessionClosed {
		return nil
	}
	ss.state = SessionClosed
	ss.closeReason = truncateRunes(strings.TrimSpace(reason), 64)
	ss.errorCode = truncateRunes(strings.TrimSpace(errCode), 64)
	ss.errorDetail = truncateRunes(strings.TrimSpace(errDetail), 300)
	if ss.errorCode != "" {
		ss.streamState = StreamError
	} else {
		ss.streamState = StreamStopped
	}
	ss.closedAt = now
	released := ss.releaseController(ss.closeReason, now)
	ss.broadcastState()
	for _, v := range ss.viewers {
		v.close()
	}
	for ch := range ss.screenshotWaiters {
		close(ch)
		delete(ss.screenshotWaiters, ch)
	}
	ss.inputs = nil
	ss.latestFrame = nil
	clear(ss.viewers)
	if cur, ok := s.byKey[ss.key]; ok && cur.id == ss.id {
		delete(s.byKey, ss.key)
	}
	ss.wakeDaemon()
	return released
}

// StartReaper periodically closes stale/expired sessions, drops idle controller locks,
// and prunes old closed session records from memory.
func (s *Service) StartReaper(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = 10 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.ReapOnce()
		}
	}
}

// ReapOnce performs one synchronous reaper pass (also called directly in tests).
func (s *Service) ReapOnce() {
	now := s.opts.Now().UTC()
	var releases []ControlReleaseInfo

	s.mu.Lock()
	for id, ss := range s.byID {
		if ss.state == SessionClosed {
			if now.Sub(ss.closedAt) > 2*time.Minute {
				delete(s.byID, id)
			}
			continue
		}
		if len(ss.viewers) == 0 && len(ss.screenshotWaiters) == 0 {
			if r := s.closeSessionLocked(ss, "no_viewers", "", "", now); r != nil {
				releases = append(releases, *r)
			}
			continue
		}
		if ss.controller != nil && now.Sub(ss.controller.lastInputAt) >= s.opts.ControlIdleTimeout {
			if r := ss.releaseController("idle_timeout", now); r != nil {
				releases = append(releases, *r)
			}
			ss.broadcastState()
		}
		if now.Sub(ss.createdAt) >= s.opts.SessionTTL {
			if r := s.closeSessionLocked(ss, "session_expired", "session_expired", "stage session exceeded maximum lifetime", now); r != nil {
				releases = append(releases, *r)
			}
			continue
		}
		if ss.state == SessionQueued && now.Sub(ss.createdAt) >= s.opts.ClaimTimeout {
			if r := s.closeSessionLocked(ss, "daemon_unresponsive", "daemon_unresponsive", "machine daemon did not accept the stage stream in time", now); r != nil {
				releases = append(releases, *r)
			}
			continue
		}
		if ss.state == SessionActive && now.Sub(ss.daemonLastSeen) >= s.opts.DaemonSilence {
			if r := s.closeSessionLocked(ss, "daemon_lost", "daemon_lost", "machine daemon stopped sending heartbeats", now); r != nil {
				releases = append(releases, *r)
			}
			continue
		}
	}
	s.mu.Unlock()

	for i := range releases {
		s.emitReleased(&releases[i])
	}
}

// CloseAll closes every active stage session during server shutdown.
func (s *Service) CloseAll() {
	now := s.opts.Now().UTC()
	var releases []ControlReleaseInfo
	s.mu.Lock()
	for _, ss := range s.byID {
		if ss.state != SessionClosed {
			if r := s.closeSessionLocked(ss, "server_shutdown", "", "", now); r != nil {
				releases = append(releases, *r)
			}
		}
	}
	s.mu.Unlock()
	for i := range releases {
		s.emitReleased(&releases[i])
	}
}
