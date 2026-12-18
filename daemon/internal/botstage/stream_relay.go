package botstage

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/gorilla/websocket"
	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/daemon/internal/controlplane"
)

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
