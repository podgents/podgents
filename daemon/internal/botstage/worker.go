package botstage

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"sync"
	"time"

	"github.com/podgents/podgents/daemon/internal/controlplane"
	"github.com/podgents/podgents/daemon/internal/draingate"
	"golang.org/x/sync/errgroup"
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
