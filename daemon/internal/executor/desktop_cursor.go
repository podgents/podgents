package executor

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

//go:embed assets/cursor/arrow.png
var desktopCursorArrowPNG []byte

//go:embed assets/cursor/pointer.png
var desktopCursorPointerPNG []byte

const (
	// desktopCursorImageSize renders the 28x28 pt (56x56 @2x) cursor PNGs at OS pointer scale.
	desktopCursorImageSize = "1.0"
	// desktopCursorFallbackSize sizes the built-in vector arrow close to the OS pointer when
	// custom PNG assets cannot be staged on disk.
	desktopCursorFallbackSize   = "0.6"
	desktopCursorAccent         = "#24D1A0"
	desktopCursorFill           = "#24D1A0"
	desktopCursorRim            = "#FFFFFF"
	desktopCursorArrowHotspot   = "4,3"
	desktopCursorPointerHotspot = "6,6"
	desktopCursorTravelMS       = "85,260"
	desktopCursorBow            = "1.15"
	desktopCursorOvershoot      = "0.045"
	desktopCursorTremor         = "0.35"
)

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
	arrowPath, pointerPath := resolveDesktopCursorAssets()
	args := desktopCursorEnableArgs(session, arrowPath, pointerPath)
	// Best effort: the overlay is presentation only, and a failure must not stop the run.
	output, err := exec.CommandContext(ctx, binary, args...).Output()
	if err != nil {
		return false
	}
	return cursorDrawn(output)
}

// desktopCursorEnableArgs builds the `cursor-overlay enable` CLI flags for a session.
func desktopCursorEnableArgs(session, arrowPath, pointerPath string) []string {
	hasImages := arrowPath != "" && pointerPath != ""
	size := desktopCursorFallbackSize
	if hasImages {
		size = desktopCursorImageSize
	}
	args := []string{
		"cursor-overlay", "enable",
		"--session", session,
		"--size", size,
		"--accent", desktopCursorAccent,
		"--travel-ms", desktopCursorTravelMS,
		"--bow", desktopCursorBow,
		"--overshoot", desktopCursorOvershoot,
		"--tremor", desktopCursorTremor,
	}
	if hasImages {
		// agent-desktop rejects --fill/--rim when --image supplies the cursor artwork.
		args = append(args,
			"--image", arrowPath,
			"--hotspot", desktopCursorArrowHotspot,
			"--pointer-image", pointerPath,
			"--pointer-hotspot", desktopCursorPointerHotspot,
		)
	} else {
		args = append(args,
			"--fill", desktopCursorFill,
			"--rim", desktopCursorRim,
		)
	}
	return args
}

// resolveDesktopCursorAssets returns absolute regular PNG paths for the arrow and hover pointer.
// It prefers paths supplied by the desktop shell and otherwise materializes embedded PNGs into
// AGENT_DESKTOP_HOME/cursor so standalone daemon runs share the same appearance.
func resolveDesktopCursorAssets() (string, string) {
	arrowEnv := strings.TrimSpace(os.Getenv("PODGENTS_DESKTOP_CURSOR_IMAGE"))
	pointerEnv := strings.TrimSpace(os.Getenv("PODGENTS_DESKTOP_CURSOR_POINTER_IMAGE"))
	if isRegularPNG(arrowEnv) && isRegularPNG(pointerEnv) {
		return arrowEnv, pointerEnv
	}
	home := strings.TrimSpace(os.Getenv("AGENT_DESKTOP_HOME"))
	if home == "" {
		return "", ""
	}
	dir := filepath.Join(home, "cursor")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", ""
	}
	arrowPath := filepath.Join(dir, "arrow.png")
	pointerPath := filepath.Join(dir, "pointer.png")
	if err := ensureFileContent(arrowPath, desktopCursorArrowPNG); err != nil {
		return "", ""
	}
	if err := ensureFileContent(pointerPath, desktopCursorPointerPNG); err != nil {
		return "", ""
	}
	return arrowPath, pointerPath
}

func isRegularPNG(path string) bool {
	if path == "" || !filepath.IsAbs(path) || !strings.EqualFold(filepath.Ext(path), ".png") {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// ensureFileContent writes data only when the target is missing or differs, preserving mtime so
// agent-desktop keeps its decoded cursor image cache warm.
func ensureFileContent(path string, data []byte) error {
	if existing, err := os.ReadFile(path); err == nil && bytes.Equal(existing, data) {
		return nil
	}
	return os.WriteFile(path, data, 0o600)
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
