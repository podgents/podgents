package executor

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// desktopCursorSize scales the overlay cursor to half of the system pointer, so it marks where an
// action lands instead of covering the target.
const desktopCursorSize = "0.5"

// desktopCursorTimeout bounds the handshake with the overlay, so a stuck helper cannot hold up a run.
const desktopCursorTimeout = 3 * time.Second

// desktopCursorOverlayEnabled reports whether the shell requested the system-wide cursor overlay.
// A live preference file in AGENT_DESKTOP_HOME overrides the inherited environment variable so the
// desktop app can toggle the overlay without restarting the daemon or interrupting running tasks.
func desktopCursorOverlayEnabled() bool {
	if home := strings.TrimSpace(os.Getenv("AGENT_DESKTOP_HOME")); home != "" {
		if data, err := os.ReadFile(filepath.Join(home, ".podgents-cursor-overlay")); err == nil {
			raw := strings.TrimSpace(strings.ToLower(string(data)))
			return raw != "0" && raw != "false" && raw != "off"
		}
	}
	raw := strings.TrimSpace(strings.ToLower(os.Getenv("PODGENTS_DESKTOP_CURSOR_OVERLAY")))
	return raw != "0" && raw != "false" && raw != "off"
}

// prepareDesktopCursor asks the bundled agent-desktop CLI to draw an agent cursor for the session
// the desktop shell started at launch. It respects live toggle changes without daemon restarts.
func (e *Executor) prepareDesktopCursor(ctx context.Context) {
	e.desktopCursorMu.Lock()
	defer e.desktopCursorMu.Unlock()
	if !desktopCursorOverlayEnabled() {
		e.desktopCursorOn = false
		return
	}
	if e.desktopCursorOn {
		return
	}
	e.desktopCursorOn = enableDesktopCursor(ctx)
}

// enableDesktopCursor draws the overlay for the session in AGENT_DESKTOP_SESSION and reports whether
// the CLI put a cursor on screen. A host without a session, without a display platform, with the
// global overlay disabled, or without the CLI keeps running tools that draw nothing.
func enableDesktopCursor(ctx context.Context) bool {
	if !desktopCursorOverlayEnabled() {
		return false
	}
	session := os.Getenv("AGENT_DESKTOP_SESSION")
	if session == "" || (runtime.GOOS != "darwin" && runtime.GOOS != "windows") {
		return false
	}
	binary, err := exec.LookPath("agent-desktop")
	if err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, desktopCursorTimeout)
	defer cancel()
	// Best effort: the overlay is presentation only, and a failure must not stop the run.
	output, err := exec.CommandContext(ctx, binary,
		"cursor-overlay", "enable", "--session", session, "--size", desktopCursorSize,
	).Output()
	if err != nil {
		return false
	}
	return cursorDrawn(output)
}

// cursorDrawn reads data.rendered from one CLI envelope. A missing field means the CLI did not
// report a failed draw, so the overlay counts as shown.
func cursorDrawn(output []byte) bool {
	var envelope struct {
		Data struct {
			Rendered *bool `json:"rendered"`
		} `json:"data"`
	}
	if err := json.Unmarshal(output, &envelope); err != nil {
		return true
	}
	if envelope.Data.Rendered == nil {
		return true
	}
	return *envelope.Data.Rendered
}
