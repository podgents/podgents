package botstage

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"golang.org/x/sync/errgroup"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/daemon/internal/controlplane"
	"github.com/podgents/podgents/daemon/internal/draingate"
)

// ControlPlane is the subset of the control-plane client used by the remote stage worker.
type ControlPlane interface {
	ClaimBotStage(ctx context.Context, wait time.Duration) (*controlplane.BotStageSession, error)
	BotStageCommands(ctx context.Context, sessionID string, after int64, fps, width, quality int, screenshotSeq int64, wait time.Duration) (controlplane.BotStageCommands, error)
	PostBotStageFrame(ctx context.Context, sessionID string, upload controlplane.BotStageFrameUpload) (controlplane.BotStageFrameAck, error)
	PostBotStageClose(ctx context.Context, sessionID, reason, errorCode, detail string) error
}

// Options tunes the Daemon-side remote stage relay worker.
type Options struct {
	DataDir            string
	WorkspaceID        string
	Logger             *slog.Logger
	Gate               *draingate.Gate
	MaxSessions        int
	ClaimWait          time.Duration
	CommandWait        time.Duration
	MaxFrameBytes      int
	DiscoveryInterval  time.Duration
	ScreenshotInterval time.Duration
	// BrowserRunDirs overrides discovery paths (primarily for tests).
	BrowserRunDirs []string
	// AgentBrowserPath overrides agent-browser CLI discovery for screenshot/input fallback.
	AgentBrowserPath string
	// AgentDesktopPath overrides agent-desktop CLI discovery for host desktop relay.
	AgentDesktopPath string
	// DiscoverHostDesktop overrides host desktop discovery for deterministic tests.
	DiscoverHostDesktop func() (DiscoveredSession, error)
	// IsPIDAlive overrides OS PID checks for deterministic unit tests.
	IsPIDAlive func(int) bool
	// CaptureFallback overrides invoking screenshot CLI commands when no .stream port exists.
	CaptureFallback func(ctx context.Context, session DiscoveredSession) ([]byte, bool, error)
	// InputFallback overrides invoking input CLI commands when no .stream port exists.
	InputFallback func(ctx context.Context, session DiscoveredSession, cmd controlplane.BotStageInput) error
	// Now overrides the clock in tests.
	Now func() time.Time
}

// Worker claims active remote stage subscriptions and relays frames/inputs only while viewers watch.
type Worker struct {
	client ControlPlane
	opts   Options
}

// New constructs a remote stage worker for one workspace registration.
func New(client ControlPlane, opts Options) *Worker {
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.MaxSessions <= 0 {
		opts.MaxSessions = 2
	}
	if opts.ClaimWait <= 0 {
		opts.ClaimWait = 20 * time.Second
	}
	if opts.CommandWait <= 0 {
		opts.CommandWait = 20 * time.Second
	}
	if opts.MaxFrameBytes <= 0 {
		opts.MaxFrameBytes = defaultMaxFrameBytes
	}
	if opts.DiscoveryInterval <= 0 {
		opts.DiscoveryInterval = 1500 * time.Millisecond
	}
	if opts.ScreenshotInterval <= 0 {
		opts.ScreenshotInterval = 1500 * time.Millisecond
	}
	if opts.IsPIDAlive == nil {
		opts.IsPIDAlive = defaultIsPIDAlive
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return &Worker{client: client, opts: opts}
}

// Run stops all claim loops on cancellation or a rejected machine credential.
func (w *Worker) Run(ctx context.Context) error {
	group, ctx := errgroup.WithContext(ctx)
	for range w.opts.MaxSessions {
		group.Go(func() error { return w.claimLoop(ctx) })
	}
	return group.Wait()
}

func (w *Worker) claimLoop(ctx context.Context) error {
	var lastErrLog time.Time
	for {
		if ctx.Err() != nil {
			return nil
		}
		if w.opts.Gate != nil && w.opts.Gate.Paused() {
			w.sleep(ctx, 500*time.Millisecond)
			continue
		}
		claim, err := w.client.ClaimBotStage(ctx, w.opts.ClaimWait)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			if controlplane.IsUnauthorized(err) {
				return err
			}
			now := w.opts.Now()
			if lastErrLog.IsZero() || now.Sub(lastErrLog) >= 30*time.Second {
				w.opts.Logger.Warn("bot_stage_claim_failed", "workspace_id", w.opts.WorkspaceID, "error", err.Error())
				lastErrLog = now
			}
			w.sleep(ctx, 2*time.Second)
			continue
		}
		lastErrLog = time.Time{}
		if claim == nil || claim.ID == "" {
			continue
		}
		if err := w.serveSession(ctx, *claim); err != nil {
			return err
		}
	}
}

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

func (w *Worker) serveSession(parent context.Context, claim controlplane.BotStageSession) error {
	if !IsValidSessionName(claim.SessionName) {
		closeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = w.client.PostBotStageClose(closeCtx, claim.ID, "invalid_session_name", "invalid_session_name", "invalid browser session name")
		cancel()
		return nil
	}

	w.opts.Logger.Info("bot_stage_session_started",
		"workspace_id", w.opts.WorkspaceID,
		"session_id", claim.ID,
		"session_name", claim.SessionName,
	)

	sessionCtx, cancel := context.WithCancel(parent)
	defer cancel()

	rt := newSessionRuntime(claim)
	closeReason := "daemon_stopped"
	var closeReasonMu sync.Mutex
	setCloseReason := func(reason string) {
		closeReasonMu.Lock()
		if closeReason == "daemon_stopped" && reason != "" {
			closeReason = reason
		}
		closeReasonMu.Unlock()
	}

	var remoteClosed sync.Once
	markRemoteClosed := func(reason string) {
		remoteClosed.Do(func() {
			setCloseReason(reason)
			cancel()
		})
	}

	// Poll controller input commands, stream parameter updates, screenshot requests, and stop signals.
	var commandErr error
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		var after int64
		for sessionCtx.Err() == nil {
			fps, width, quality, shotSeq := rt.params()
			cmds, err := w.client.BotStageCommands(sessionCtx, claim.ID, after, fps, width, quality, shotSeq, w.opts.CommandWait)
			if err != nil {
				if sessionCtx.Err() != nil {
					return
				}
				if controlplane.IsUnauthorized(err) {
					commandErr = err
					markRemoteClosed("machine_revoked")
					return
				}
				w.sleep(sessionCtx, 500*time.Millisecond)
				continue
			}
			if cmds.State == "closed" {
				markRemoteClosed("remote_closed")
				return
			}
			if changed, nextFPS, nextWidth, nextQuality := rt.applyParams(cmds.MaxFPS, cmds.MaxWidth, cmds.Quality, cmds.ScreenshotSeq); changed {
				_ = rt.sendWSJSON(map[string]any{
					"type":     "config",
					"maxFps":   nextFPS,
					"maxWidth": nextWidth,
					"quality":  nextQuality,
				})
			}
			for _, input := range cmds.Inputs {
				if input.Seq > after {
					after = input.Seq
				}
				w.dispatchInput(sessionCtx, rt, input)
			}
		}
	}()

	lastWaitingBeat := time.Time{}
	for sessionCtx.Err() == nil {
		disc, found, discErr := w.discoverSession(claim.SessionName)
		rt.setDiscovered(disc, found)
		if !found {
			if lastWaitingBeat.IsZero() || w.opts.Now().Sub(lastWaitingBeat) >= 3*time.Second {
				upload := controlplane.BotStageFrameUpload{Status: "waiting_session"}
				var relayErr *stageRelayError
				if errors.As(discErr, &relayErr) {
					upload = controlplane.BotStageFrameUpload{
						Status:      "error",
						ErrorCode:   relayErr.code,
						ErrorDetail: relayErr.detail,
					}
				}
				ack, err := w.client.PostBotStageFrame(sessionCtx, claim.ID, upload)
				if err == nil {
					lastWaitingBeat = w.opts.Now()
					if ack.State == "closed" {
						markRemoteClosed("remote_closed")
						break
					}
					rt.applyParams(ack.MaxFPS, ack.MaxWidth, ack.Quality, ack.ScreenshotSeq)
				}
			}
			w.sleep(sessionCtx, w.opts.DiscoveryInterval)
			continue
		}

		if disc.StreamPort > 0 {
			done := w.relayStreamWS(sessionCtx, claim, disc, rt, markRemoteClosed)
			if done {
				break
			}
			// Fall back briefly before re-discovering if the local stream socket bounced.
			w.sleep(sessionCtx, 500*time.Millisecond)
			continue
		}

		// No .stream port available: capture on-demand PNG/JPEG screenshots only while viewers are active.
		done := w.relayScreenshotFallback(sessionCtx, claim, disc, rt, markRemoteClosed)
		if done {
			break
		}
	}

	cancel()
	wg.Wait()

	closeReasonMu.Lock()
	reason := closeReason
	closeReasonMu.Unlock()
	w.opts.Logger.Info("bot_stage_session_ended",
		"workspace_id", w.opts.WorkspaceID,
		"session_id", claim.ID,
		"session_name", claim.SessionName,
		"reason", reason,
	)
	if reason != "remote_closed" {
		closeCtx, closeCancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = w.client.PostBotStageClose(closeCtx, claim.ID, reason, "", "")
		closeCancel()
	}
	return commandErr
}

// relayStreamWS attaches to agent-browser's loopback .stream WebSocket, rate-limits and compresses
// frames, and exits immediately when ctx is canceled or the control plane reports closed.
func (w *Worker) relayStreamWS(
	ctx context.Context,
	claim controlplane.BotStageSession,
	disc DiscoveredSession,
	rt *sessionRuntime,
	markRemoteClosed func(string),
) bool {
	fps, maxWidth, quality, _ := rt.params()
	endpoint := fmt.Sprintf("ws://127.0.0.1:%d/?pacing=ack&maxFps=%d&maxWidth=%d&quality=%d", disc.StreamPort, fps, maxWidth, quality)
	dialer := websocket.Dialer{HandshakeTimeout: 4 * time.Second}
	var headers http.Header
	if disc.StreamToken != "" {
		headers = http.Header{"Authorization": []string{"Bearer " + disc.StreamToken}}
	}
	conn, _, err := dialer.DialContext(ctx, endpoint, headers)
	if err != nil {
		w.opts.Logger.Warn("bot_stage_stream_dial_failed",
			"workspace_id", w.opts.WorkspaceID,
			"session_id", claim.ID,
			"session_name", disc.SessionName,
			"port", disc.StreamPort,
			"error", err.Error(),
		)
		// If the session refuses .stream connections, try a single screenshot fallback before retrying discovery.
		if pushed, viewerCount := w.pushSingleFallbackScreenshot(ctx, claim, disc, rt, markRemoteClosed); pushed && claim.ScreenshotOnly && viewerCount == 0 {
			return true
		}
		return false
	}
	conn.SetReadLimit(16 << 20)
	rt.setWS(conn)

	// Close the local WebSocket as soon as ctx is canceled so ReadMessage unblocks immediately.
	stopClose := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.Close()
		case <-stopClose:
		}
	}()
	defer func() {
		close(stopClose)
		rt.setWS(nil)
		_ = conn.Close()
	}()

	liveURL := disc.URL
	var lastDecodeErrLog time.Time
	for ctx.Err() == nil {
		msgType, data, err := conn.ReadMessage()
		if err != nil {
			return ctx.Err() != nil
		}
		if msgType != websocket.TextMessage {
			continue
		}
		var msg struct {
			Type string `json:"type"`
			Seq  *int64 `json:"seq,omitempty"`
			Data string `json:"data,omitempty"`
			URL  string `json:"url,omitempty"`
			Tabs []struct {
				Active bool   `json:"active"`
				URL    string `json:"url,omitempty"`
			} `json:"tabs,omitempty"`
			Metadata *struct {
				// CDP screencast metadata serializes viewport dimensions as JSON floats (e.g. 1280.0).
				DeviceWidth  float64 `json:"deviceWidth"`
				DeviceHeight float64 `json:"deviceHeight"`
			} `json:"metadata,omitempty"`
		}
		if err := json.Unmarshal(data, &msg); err != nil {
			now := w.opts.Now()
			if lastDecodeErrLog.IsZero() || now.Sub(lastDecodeErrLog) >= 30*time.Second {
				w.opts.Logger.Warn("bot_stage_stream_decode_failed",
					"workspace_id", w.opts.WorkspaceID,
					"session_id", claim.ID,
					"session_name", disc.SessionName,
					"error", err.Error(),
				)
				lastDecodeErrLog = now
			}
			continue
		}
		switch msg.Type {
		case "url":
			if strings.TrimSpace(msg.URL) != "" {
				liveURL = strings.TrimSpace(msg.URL)
			}
		case "tabs":
			for _, tab := range msg.Tabs {
				if tab.Active && strings.TrimSpace(tab.URL) != "" {
					liveURL = strings.TrimSpace(tab.URL)
					break
				}
			}
		case "frame":
			if msg.Data == "" {
				if msg.Seq != nil {
					_ = rt.sendWSJSON(map[string]any{"type": "ack", "seq": *msg.Seq})
				}
				continue
			}
			curFPS, maxWidth, quality, shotSeq := rt.params()
			now := w.opts.Now()
			minInterval := time.Second / time.Duration(max(1, curFPS))

			rt.mu.Lock()
			forceShot := shotSeq > rt.lastSentShot
			tooSoon := !forceShot && !rt.lastSentAt.IsZero() && now.Sub(rt.lastSentAt) < minInterval
			rt.mu.Unlock()
			if tooSoon {
				if msg.Seq != nil {
					_ = rt.sendWSJSON(map[string]any{"type": "ack", "seq": *msg.Seq})
				}
				continue
			}

			rawJPEG, decErr := base64.StdEncoding.DecodeString(msg.Data)
			if decErr != nil || len(rawJPEG) == 0 {
				if msg.Seq != nil {
					_ = rt.sendWSJSON(map[string]any{"type": "ack", "seq": *msg.Seq})
				}
				continue
			}
			encoded, compErr := CompressFrame(rawJPEG, true, maxWidth, quality, w.opts.MaxFrameBytes)
			if compErr != nil {
				if msg.Seq != nil {
					_ = rt.sendWSJSON(map[string]any{"type": "ack", "seq": *msg.Seq})
				}
				continue
			}
			frameW, frameH := encoded.Width, encoded.Height
			if msg.Metadata != nil {
				devW := roundedPositiveInt(msg.Metadata.DeviceWidth)
				devH := roundedPositiveInt(msg.Metadata.DeviceHeight)
				if devW > 0 && devH > 0 {
					// Preserve logical device viewport coordinates for accurate mouse mapping.
					frameW = devW
					frameH = devH
				}
			}
			digest := sha256.Sum256(encoded.Data)
			rt.mu.Lock()
			unchanged := !forceShot && rt.hasDigest && rt.lastDigest == digest && rt.lastSentURL == liveURL && now.Sub(rt.lastSentAt) < 10*time.Second
			rt.mu.Unlock()
			if unchanged {
				if msg.Seq != nil {
					_ = rt.sendWSJSON(map[string]any{"type": "ack", "seq": *msg.Seq})
				}
				continue
			}

			title := disc.Title
			if liveURL != "" {
				title = FormatBrowserTitle(liveURL, disc.SessionName)
			} else if title == "" {
				title = disc.SessionName
			}
			ack, postErr := w.client.PostBotStageFrame(ctx, claim.ID, controlplane.BotStageFrameUpload{
				Status:      "live",
				ContentType: "image/jpeg",
				DataBase64:  base64.StdEncoding.EncodeToString(encoded.Data),
				Width:       frameW,
				Height:      frameH,
				URL:         liveURL,
				Title:       title,
				Source:      "stream",
			})
			if msg.Seq != nil {
				_ = rt.sendWSJSON(map[string]any{"type": "ack", "seq": *msg.Seq})
			}
			if postErr != nil {
				if ctx.Err() != nil {
					return true
				}
				continue
			}
			rt.mu.Lock()
			rt.lastDigest = digest
			rt.hasDigest = true
			rt.lastSentURL = liveURL
			rt.lastSentAt = now
			if shotSeq > rt.lastSentShot {
				rt.lastSentShot = shotSeq
			}
			rt.mu.Unlock()

			if ack.State == "closed" {
				markRemoteClosed("remote_closed")
				return true
			}
			if claim.ScreenshotOnly && ack.ViewerCount == 0 {
				return true
			}
			if changed, nextFPS, nextWidth, nextQuality := rt.applyParams(ack.MaxFPS, ack.MaxWidth, ack.Quality, ack.ScreenshotSeq); changed {
				_ = rt.sendWSJSON(map[string]any{
					"type":     "config",
					"maxFps":   nextFPS,
					"maxWidth": nextWidth,
					"quality":  nextQuality,
				})
			}
		}
	}
	return true
}

func (w *Worker) relayScreenshotFallback(
	ctx context.Context,
	claim controlplane.BotStageSession,
	disc DiscoveredSession,
	rt *sessionRuntime,
	markRemoteClosed func(string),
) bool {
	for {
		if ctx.Err() != nil {
			return true
		}
		// Re-discover on each cycle so sessions that gain a .stream port upgrade cleanly.
		refreshed, ok, _ := w.discoverSession(claim.SessionName)
		if !ok {
			return false
		}
		if refreshed.StreamPort > 0 {
			return false
		}
		disc = refreshed
		rt.setDiscovered(disc, true)

		pushed, viewerCount := w.pushSingleFallbackScreenshot(ctx, claim, disc, rt, markRemoteClosed)
		if ctx.Err() != nil {
			return true
		}
		if pushed && claim.ScreenshotOnly && viewerCount == 0 {
			return true
		}
		fps, _, _, _ := rt.params()
		wait := w.fallbackPollInterval(claim.SessionName, fps)
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return true
		case <-rt.shotSignal:
			timer.Stop()
		case <-timer.C:
		}
	}
}

func (w *Worker) fallbackPollInterval(sessionName string, fps int) time.Duration {
	base := w.opts.ScreenshotInterval
	if !v1.IsHostDesktopStageSession(sessionName) || base < 1500*time.Millisecond {
		return base
	}
	target := time.Second / time.Duration(max(1, fps))
	if target < 350*time.Millisecond {
		return 350 * time.Millisecond
	}
	if target > 1000*time.Millisecond {
		return 1000 * time.Millisecond
	}
	return target
}

func (w *Worker) pushSingleFallbackScreenshot(
	ctx context.Context,
	claim controlplane.BotStageSession,
	disc DiscoveredSession,
	rt *sessionRuntime,
	markRemoteClosed func(string),
) (bool, int) {
	captured, err := w.captureScreenshot(ctx, disc)
	if err != nil {
		var relayErr *stageRelayError
		var errCode, errDetail string
		if errors.As(err, &relayErr) {
			errCode = relayErr.code
			errDetail = relayErr.detail
		} else if v1.IsHostDesktopStageSession(disc.SessionName) {
			errCode = "desktop_capture_failed"
			errDetail = err.Error()
		}
		if errCode != "" {
			now := w.opts.Now()
			rt.mu.Lock()
			shouldSend := rt.lastErrorBeat.IsZero() || now.Sub(rt.lastErrorBeat) >= 3*time.Second
			rt.mu.Unlock()
			if shouldSend {
				ack, postErr := w.client.PostBotStageFrame(ctx, claim.ID, controlplane.BotStageFrameUpload{
					Status:      "error",
					ErrorCode:   errCode,
					ErrorDetail: errDetail,
				})
				if postErr == nil {
					rt.mu.Lock()
					rt.lastErrorBeat = now
					rt.mu.Unlock()
					if ack.State == "closed" {
						markRemoteClosed("remote_closed")
					}
				}
			}
		}
		return false, 0
	}
	if len(captured.Data) == 0 {
		return false, 0
	}
	_, maxWidth, quality, shotSeq := rt.params()
	encoded, err := CompressFrame(captured.Data, captured.IsJPEG, maxWidth, quality, w.opts.MaxFrameBytes)
	if err != nil {
		return false, 0
	}
	frameW, frameH := encoded.Width, encoded.Height
	if captured.DeviceWidth > 0 && captured.DeviceHeight > 0 {
		frameW = captured.DeviceWidth
		frameH = captured.DeviceHeight
	}
	now := w.opts.Now()
	digest := sha256.Sum256(encoded.Data)
	rt.mu.Lock()
	forceShot := shotSeq > rt.lastSentShot
	unchanged := !forceShot && rt.hasDigest && rt.lastDigest == digest && rt.lastSentURL == disc.URL && now.Sub(rt.lastSentAt) < 10*time.Second
	rt.mu.Unlock()
	if unchanged {
		return false, 0
	}

	title := captured.Title
	if title == "" {
		title = disc.Title
	}
	if title == "" {
		title = FormatBrowserTitle(disc.URL, disc.SessionName)
	}
	ack, err := w.client.PostBotStageFrame(ctx, claim.ID, controlplane.BotStageFrameUpload{
		Status:      "live",
		ContentType: "image/jpeg",
		DataBase64:  base64.StdEncoding.EncodeToString(encoded.Data),
		Width:       frameW,
		Height:      frameH,
		URL:         disc.URL,
		Title:       title,
		Source:      "screenshot",
	})
	if err != nil {
		return false, 0
	}
	rt.mu.Lock()
	rt.lastDigest = digest
	rt.hasDigest = true
	rt.lastSentURL = disc.URL
	rt.lastSentAt = now
	rt.lastErrorBeat = time.Time{}
	if shotSeq > rt.lastSentShot {
		rt.lastSentShot = shotSeq
	}
	rt.mu.Unlock()

	if ack.State == "closed" {
		markRemoteClosed("remote_closed")
		return true, 0
	}
	rt.applyParams(ack.MaxFPS, ack.MaxWidth, ack.Quality, ack.ScreenshotSeq)
	return true, ack.ViewerCount
}

func (w *Worker) discoverSession(sessionName string) (DiscoveredSession, bool, error) {
	if v1.IsVirtualDesktopStageSession(sessionName) {
		disc, ok := DiscoverVirtualDesktopSession(w.opts.DataDir, w.opts.WorkspaceID, sessionName)
		return disc, ok, nil
	}
	if v1.IsHostDesktopStageSession(sessionName) {
		if w.opts.DiscoverHostDesktop != nil {
			disc, err := w.opts.DiscoverHostDesktop()
			return disc, err == nil, err
		}
		disc, err := DiscoverHostDesktop(w.opts.DataDir, w.opts.AgentDesktopPath)
		return disc, err == nil, err
	}
	disc, ok := DiscoverSession(sessionName, w.opts.BrowserRunDirs, w.opts.IsPIDAlive)
	return disc, ok, nil
}

func (w *Worker) captureScreenshot(ctx context.Context, disc DiscoveredSession) (capturedFrame, error) {
	if w.opts.CaptureFallback != nil {
		raw, isJPEG, err := w.opts.CaptureFallback(ctx, disc)
		return capturedFrame{Data: raw, IsJPEG: isJPEG}, err
	}
	if v1.IsVirtualDesktopStageSession(disc.SessionName) {
		raw, isJPEG, err := fetchVirtualDesktopScreenshot(ctx, disc)
		return capturedFrame{Data: raw, IsJPEG: isJPEG}, err
	}
	if v1.IsHostDesktopStageSession(disc.SessionName) {
		return captureHostDesktopFrame(ctx, w.opts.DataDir, w.opts.AgentDesktopPath)
	}
	binary := w.resolveAgentBrowser()
	if binary == "" {
		return capturedFrame{}, fmt.Errorf("agent-browser not found")
	}
	tmpDir, err := os.MkdirTemp("", "podgents-stage-*")
	if err != nil {
		return capturedFrame{}, err
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()
	outPath := filepath.Join(tmpDir, "frame.png")

	shotCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(shotCtx, binary, "--session", disc.SessionName, "screenshot", outPath)
	cmd.Env = sessionCommandEnv(disc)
	if err := cmd.Run(); err != nil {
		return capturedFrame{}, err
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		return capturedFrame{}, err
	}
	return capturedFrame{Data: data, IsJPEG: false}, nil
}

func (w *Worker) dispatchInput(ctx context.Context, rt *sessionRuntime, input controlplane.BotStageInput) {
	switch input.Type {
	case "input_mouse":
		payload := map[string]any{
			"type":      "input_mouse",
			"eventType": input.EventType,
			"x":         input.X,
			"y":         input.Y,
			"modifiers": input.Modifiers,
		}
		if input.Button != "" {
			payload["button"] = input.Button
		}
		if input.ClickCount > 0 {
			payload["clickCount"] = input.ClickCount
		}
		if input.EventType == "mouseWheel" {
			payload["deltaX"] = input.DeltaX
			payload["deltaY"] = input.DeltaY
		}
		if rt.sendWSJSON(payload) {
			return
		}
	case "input_keyboard":
		payload := map[string]any{
			"type":      "input_keyboard",
			"eventType": input.EventType,
			"modifiers": input.Modifiers,
		}
		if input.Key != "" {
			payload["key"] = input.Key
		}
		if input.Code != "" {
			payload["code"] = input.Code
		}
		if input.Text != "" {
			payload["text"] = input.Text
		}
		if rt.sendWSJSON(payload) {
			return
		}
	default:
		return
	}

	disc, ok := rt.discovered()
	if !ok {
		return
	}
	if w.opts.InputFallback != nil {
		_ = w.opts.InputFallback(ctx, disc, input)
		rt.requestFreshFrame()
		return
	}
	if v1.IsVirtualDesktopStageSession(disc.SessionName) {
		return
	}
	if v1.IsHostDesktopStageSession(disc.SessionName) {
		binary := resolveAgentDesktopBinary(w.opts.DataDir, w.opts.AgentDesktopPath)
		if binary == "" {
			return
		}
		rt.mu.Lock()
		loaded := rt.originLoaded
		origin := rt.origin
		rt.mu.Unlock()
		if !loaded {
			origin = probePrimaryDisplayOrigin(ctx, binary, w.opts.DataDir)
			rt.mu.Lock()
			rt.origin = origin
			rt.originLoaded = true
			rt.mu.Unlock()
		}
		if runHostDesktopInputCLI(ctx, binary, w.opts.DataDir, origin, input) == nil {
			rt.requestFreshFrame()
		}
		return
	}
	w.runInputCLI(ctx, disc, input)
	rt.requestFreshFrame()
}

func (w *Worker) runInputCLI(ctx context.Context, disc DiscoveredSession, input controlplane.BotStageInput) {
	binary := w.resolveAgentBrowser()
	if binary == "" {
		return
	}
	runArgs := func(args ...string) {
		full := append([]string{"--session", disc.SessionName}, args...)
		cmdCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		cmd := exec.CommandContext(cmdCtx, binary, full...)
		cmd.Env = sessionCommandEnv(disc)
		_ = cmd.Run()
	}
	switch input.Type {
	case "input_mouse":
		switch input.EventType {
		case "mousePressed":
			btn := input.Button
			if btn == "" {
				btn = "left"
			}
			runArgs("mouse", "move", strconv.Itoa(input.X), strconv.Itoa(input.Y))
			runArgs("mouse", "down", btn)
		case "mouseReleased":
			btn := input.Button
			if btn == "" {
				btn = "left"
			}
			runArgs("mouse", "up", btn)
		case "mouseWheel":
			runArgs("mouse", "move", strconv.Itoa(input.X), strconv.Itoa(input.Y))
			runArgs("mouse", "wheel", strconv.Itoa(input.DeltaY), strconv.Itoa(input.DeltaX))
		}
	case "input_keyboard":
		switch input.EventType {
		case "char":
			if input.Text != "" {
				runArgs("keyboard", "inserttext", input.Text)
			}
		case "keyDown":
			if input.Text != "" && input.Modifiers&^8 == 0 {
				runArgs("keyboard", "type", input.Text)
			} else if input.Key != "" {
				runArgs("press", formatChord(input.Key, input.Modifiers))
			}
		}
	}
}

func formatChord(key string, modifiers int) string {
	var parts []string
	if modifiers&2 != 0 {
		parts = append(parts, "Control")
	}
	if modifiers&1 != 0 {
		parts = append(parts, "Alt")
	}
	if modifiers&4 != 0 {
		parts = append(parts, "Meta")
	}
	if modifiers&8 != 0 && len(key) > 1 {
		parts = append(parts, "Shift")
	}
	parts = append(parts, key)
	return strings.Join(parts, "+")
}

func sessionCommandEnv(disc DiscoveredSession) []string {
	env := os.Environ()
	if disc.Namespace != "" {
		env = append(env, "AGENT_BROWSER_NAMESPACE="+disc.Namespace)
	}
	return env
}

func (w *Worker) resolveAgentBrowser() string {
	if strings.TrimSpace(w.opts.AgentBrowserPath) != "" {
		if fileExists(w.opts.AgentBrowserPath) {
			return w.opts.AgentBrowserPath
		}
		return ""
	}
	if w.opts.DataDir != "" {
		candidate := filepath.Join(w.opts.DataDir, "tools", "bin", "agent-browser")
		if fileExists(candidate) {
			return candidate
		}
		if fileExists(candidate + ".exe") {
			return candidate + ".exe"
		}
	}
	found, err := exec.LookPath("agent-browser")
	if err != nil {
		return ""
	}
	return found
}

// roundedPositiveInt converts a positive finite float64 pixel dimension to the nearest int.
func roundedPositiveInt(v float64) int {
	if math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 || v > 1<<20 {
		return 0
	}
	return int(math.Round(v))
}

func (w *Worker) sleep(ctx context.Context, d time.Duration) {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}
