package botstage

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/daemon/internal/controlplane"
)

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
