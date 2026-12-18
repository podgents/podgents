package botstage

import "time"

type viewer struct {
	id       string
	userID   string
	userName string
	cfg      StreamConfig
	stateCh  chan StateSnapshot
	frameCh  chan Frame
	done     chan struct{}
	closed   bool
}

// sendLatest pushes val without blocking, evicting one stale buffered entry if full.
func sendLatest[T any](ch chan T, val T) {
	select {
	case ch <- val:
	default:
		select {
		case <-ch:
		default:
		}
		select {
		case ch <- val:
		default:
		}
	}
}

func (v *viewer) sendState(snap StateSnapshot) {
	if v.closed {
		return
	}
	snap.YouAreController = snap.Controller != nil && snap.Controller.ViewerID == v.id
	sendLatest(v.stateCh, snap)
}

func (v *viewer) sendFrame(frame Frame) {
	if v.closed {
		return
	}
	sendLatest(v.frameCh, frame)
}

func (v *viewer) close() {
	if v.closed {
		return
	}
	v.closed = true
	close(v.done)
}

type controllerLease struct {
	userID      string
	userName    string
	viewerID    string
	takeoverID  string
	acquiredAt  time.Time
	lastInputAt time.Time
	inputCount  int64
}

func (c *controllerLease) info() *ControllerInfo {
	if c == nil {
		return nil
	}
	return &ControllerInfo{
		UserID:     c.userID,
		UserName:   c.userName,
		ViewerID:   c.viewerID,
		TakeoverID: c.takeoverID,
		AcquiredAt: c.acquiredAt,
	}
}

type sessionKey struct {
	workspaceID string
	agentID     string
	sessionName string
}

type stageSession struct {
	id             string
	key            sessionKey
	machineID      string
	machineName    string
	state          string // queued | active | closed
	streamState    string // waiting_daemon | waiting_session | live | stopped | error
	closeReason    string
	errorCode      string
	errorDetail    string
	screenshotOnly bool

	createdAt      time.Time
	claimedAt      time.Time
	daemonLastSeen time.Time
	closedAt       time.Time

	effCfg        StreamConfig
	configVersion int64
	screenshotSeq int64
	frameSeq      int64
	latestFrame   *Frame

	viewers           map[string]*viewer
	screenshotWaiters map[chan Frame]struct{}
	controller        *controllerLease

	nextInputSeq int64
	inputs       []InputCommand

	daemonSig chan struct{}
}

func newStageSession(id string, key sessionKey, machineID, machineName string, cfg StreamConfig, screenshotOnly bool, now time.Time) *stageSession {
	return &stageSession{
		id:                id,
		key:               key,
		machineID:         machineID,
		machineName:       machineName,
		state:             SessionQueued,
		streamState:       StreamWaitingDaemon,
		screenshotOnly:    screenshotOnly,
		createdAt:         now,
		effCfg:            cfg,
		configVersion:     1,
		viewers:           make(map[string]*viewer),
		screenshotWaiters: make(map[chan Frame]struct{}),
		daemonSig:         make(chan struct{}),
	}
}

func (ss *stageSession) wakeDaemon() {
	close(ss.daemonSig)
	ss.daemonSig = make(chan struct{})
}

func (ss *stageSession) recomputeConfig() bool {
	if len(ss.viewers) == 0 {
		return false
	}
	var maxFPS, maxWidth, quality int
	for _, v := range ss.viewers {
		maxFPS = max(maxFPS, v.cfg.MaxFPS)
		maxWidth = max(maxWidth, v.cfg.MaxWidth)
		quality = max(quality, v.cfg.Quality)
	}
	next := NormalizeStreamConfig(StreamConfig{MaxFPS: maxFPS, MaxWidth: maxWidth, Quality: quality})
	if next != ss.effCfg {
		ss.effCfg = next
		ss.configVersion++
		return true
	}
	return false
}

func (ss *stageSession) snapshot() StateSnapshot {
	snap := StateSnapshot{
		SessionID:   ss.id,
		StreamState: ss.streamState,
		SessionName: ss.key.sessionName,
		MachineID:   ss.machineID,
		MachineName: ss.machineName,
		ViewerCount: len(ss.viewers),
		Controller:  ss.controller.info(),
		ErrorCode:   ss.errorCode,
		ErrorDetail: ss.errorDetail,
	}
	if ss.latestFrame != nil {
		snap.URL = ss.latestFrame.URL
		snap.Title = ss.latestFrame.Title
		snap.Width = ss.latestFrame.Width
		snap.Height = ss.latestFrame.Height
	}
	return snap
}

func (ss *stageSession) broadcastState() {
	snap := ss.snapshot()
	for _, v := range ss.viewers {
		v.sendState(snap)
	}
}

func (ss *stageSession) releaseController(reason string, now time.Time) *ControlReleaseInfo {
	if ss.controller == nil {
		return nil
	}
	c := ss.controller
	ss.controller = nil
	return &ControlReleaseInfo{
		WorkspaceID: ss.key.workspaceID,
		AgentID:     ss.key.agentID,
		SessionID:   ss.id,
		SessionName: ss.key.sessionName,
		TakeoverID:  c.takeoverID,
		UserID:      c.userID,
		UserName:    c.userName,
		ViewerID:    c.viewerID,
		Reason:      reason,
		InputCount:  c.inputCount,
		Duration:    max(0, now.Sub(c.acquiredAt)),
	}
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes])
}
