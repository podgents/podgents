package botstage

import (
	"encoding/json"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/podgents/podgents/daemon/internal/controlplane"
)

type sessionRuntime struct {
	mu            sync.Mutex
	maxFPS        int
	maxWidth      int
	quality       int
	screenshotSeq int64
	lastSentShot  int64
	lastDigest    [32]byte
	hasDigest     bool
	lastSentURL   string
	lastSentAt    time.Time
	lastErrorBeat time.Time
	activeWS      *websocket.Conn
	wsWriteMu     sync.Mutex
	activeDisc    DiscoveredSession
	hasDisc       bool
	shotSignal    chan struct{}
	originLoaded  bool
	origin        displayOrigin
}

func newSessionRuntime(claim controlplane.BotStageSession) *sessionRuntime {
	fps, width, quality := clampStreamParams(claim.MaxFPS, claim.MaxWidth, claim.Quality)
	return &sessionRuntime{
		maxFPS:        fps,
		maxWidth:      width,
		quality:       quality,
		screenshotSeq: claim.ScreenshotSeq,
		shotSignal:    make(chan struct{}, 1),
	}
}

func clampStreamParams(fps, width, quality int) (int, int, int) {
	if fps <= 0 {
		fps = 4
	}
	if fps > 15 {
		fps = 15
	}
	if width <= 0 {
		width = 800
	}
	if width < 320 {
		width = 320
	}
	if width > 1920 {
		width = 1920
	}
	if quality <= 0 {
		quality = 72
	}
	if quality < 40 {
		quality = 40
	}
	if quality > 90 {
		quality = 90
	}
	return fps, width, quality
}

func (sr *sessionRuntime) params() (int, int, int, int64) {
	sr.mu.Lock()
	defer sr.mu.Unlock()
	return sr.maxFPS, sr.maxWidth, sr.quality, sr.screenshotSeq
}

func (sr *sessionRuntime) applyParams(fps, width, quality int, shotSeq int64) (paramsChanged bool, newFPS, newWidth, newQuality int) {
	sr.mu.Lock()
	defer sr.mu.Unlock()
	nf, nw, nq := clampStreamParams(fps, width, quality)
	if nf != sr.maxFPS || nw != sr.maxWidth || nq != sr.quality {
		paramsChanged = true
	}
	sr.maxFPS, sr.maxWidth, sr.quality = nf, nw, nq
	if shotSeq > sr.screenshotSeq {
		sr.screenshotSeq = shotSeq
		select {
		case sr.shotSignal <- struct{}{}:
		default:
		}
	}
	return paramsChanged, nf, nw, nq
}

func (sr *sessionRuntime) setWS(conn *websocket.Conn) {
	sr.mu.Lock()
	sr.activeWS = conn
	sr.mu.Unlock()
}

func (sr *sessionRuntime) sendWSJSON(payload any) bool {
	sr.mu.Lock()
	conn := sr.activeWS
	sr.mu.Unlock()
	if conn == nil {
		return false
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return false
	}
	sr.wsWriteMu.Lock()
	defer sr.wsWriteMu.Unlock()
	_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	return conn.WriteMessage(websocket.TextMessage, data) == nil
}

func (sr *sessionRuntime) setDiscovered(disc DiscoveredSession, ok bool) {
	sr.mu.Lock()
	sr.activeDisc = disc
	sr.hasDisc = ok
	sr.mu.Unlock()
}

func (sr *sessionRuntime) discovered() (DiscoveredSession, bool) {
	sr.mu.Lock()
	defer sr.mu.Unlock()
	return sr.activeDisc, sr.hasDisc
}

func (sr *sessionRuntime) requestFreshFrame() {
	select {
	case sr.shotSignal <- struct{}{}:
	default:
	}
}
