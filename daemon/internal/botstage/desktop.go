package botstage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/daemon/desktopgate"
	"github.com/podgents/podgents/daemon/internal/controlplane"
)

// stageRelayError carries a structured error code reported to viewers when capture cannot proceed.
type stageRelayError struct {
	code   string
	detail string
}

func (e *stageRelayError) Error() string {
	if e.detail != "" {
		return e.code + ": " + e.detail
	}
	return e.code
}

// capturedFrame wraps raw screenshot bytes together with optional logical viewport coordinates.
type capturedFrame struct {
	Data         []byte
	IsJPEG       bool
	DeviceWidth  int
	DeviceHeight int
	Title        string
}

type displayOrigin struct {
	x int
	y int
}

// DiscoverHostDesktop checks whether this machine can capture and relay its host desktop.
func DiscoverHostDesktop(dataDir, explicitBinary string) (DiscoveredSession, error) {
	if runtime.GOOS == "linux" &&
		strings.TrimSpace(os.Getenv("DISPLAY")) == "" &&
		strings.TrimSpace(os.Getenv("WAYLAND_DISPLAY")) == "" {
		return DiscoveredSession{}, &stageRelayError{
			code:   "desktop_unavailable",
			detail: "no active Linux display server",
		}
	}

	if binary := resolveAgentDesktopBinary(dataDir, explicitBinary); binary != "" {
		return DiscoveredSession{
			SessionName: v1.HostDesktopStageSession,
			Title:       hostDesktopTitle(),
			Engine:      "agent-desktop",
		}, nil
	}

	if runtime.GOOS == "darwin" {
		if _, err := exec.LookPath("screencapture"); err == nil {
			return DiscoveredSession{
				SessionName: v1.HostDesktopStageSession,
				Title:       hostDesktopTitle(),
				Engine:      "screencapture",
			}, nil
		}
	}

	return DiscoveredSession{}, &stageRelayError{
		code:   "desktop_unavailable",
		detail: "agent-desktop binary unavailable",
	}
}

func hostDesktopTitle() string {
	if host, err := os.Hostname(); err == nil {
		trimmed := strings.TrimSpace(host)
		if trimmed != "" {
			return trimmed
		}
	}
	return "Desktop"
}

func resolveAgentDesktopBinary(dataDir, explicit string) string {
	if trimmed := strings.TrimSpace(explicit); trimmed != "" {
		if fileExists(trimmed) {
			return trimmed
		}
		return ""
	}
	if bin, err := desktopgate.ResolveRealBinary(os.Getenv("PODGENTS_REAL_AGENT_DESKTOP"), os.Getenv("PATH")); err == nil && bin != "" {
		return bin
	}
	if strings.TrimSpace(dataDir) != "" {
		candidate := filepath.Join(dataDir, "tools", "bin", "agent-desktop")
		if runtime.GOOS == "windows" {
			if fileExists(candidate + ".exe") {
				return candidate + ".exe"
			}
		}
		if fileExists(candidate) {
			return candidate
		}
		if fileExists(candidate + ".exe") {
			return candidate + ".exe"
		}
	}
	return ""
}

// hostDesktopCommandEnv builds a sanitized environment for host desktop relay commands so
// viewer captures and authorized human inputs do not pollute agent traces or re-enter the foreground gate.
func hostDesktopCommandEnv(dataDir string) []string {
	raw := os.Environ()
	env := make([]string, 0, len(raw)+1)
	hasHome := false
	for _, entry := range raw {
		key, _, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		switch key {
		case "AGENT_DESKTOP_SESSION", "PODGENTS_FOREGROUND_URL", "PODGENTS_FOREGROUND_TOKEN":
			continue
		case "AGENT_DESKTOP_HOME":
			if strings.TrimSpace(entry[len(key)+1:]) != "" {
				hasHome = true
				env = append(env, entry)
			}
			continue
		}
		env = append(env, entry)
	}
	if !hasHome && strings.TrimSpace(dataDir) != "" {
		env = append(env, "AGENT_DESKTOP_HOME="+filepath.Join(dataDir, "agent-desktop"))
	}
	return env
}

func captureHostDesktopFrame(ctx context.Context, dataDir, explicitBinary string) (capturedFrame, error) {
	if binary := resolveAgentDesktopBinary(dataDir, explicitBinary); binary != "" {
		return captureHostDesktopViaAgentDesktop(ctx, binary, dataDir)
	}
	if runtime.GOOS == "darwin" {
		if screencaptureBin, err := exec.LookPath("screencapture"); err == nil {
			return captureHostDesktopViaMacScreencapture(ctx, screencaptureBin)
		}
	}
	return capturedFrame{}, &stageRelayError{
		code:   "desktop_unavailable",
		detail: "host desktop capture unavailable",
	}
}

func captureHostDesktopViaAgentDesktop(ctx context.Context, binary, dataDir string) (capturedFrame, error) {
	tmpDir, err := os.MkdirTemp("", "podgents-desktop-stage-*")
	if err != nil {
		return capturedFrame{}, err
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()
	outPath := filepath.Join(tmpDir, "screen.png")

	shotCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(shotCtx, binary, "screenshot", "--screen", "0", outPath)
	cmd.Env = hostDesktopCommandEnv(dataDir)
	stdout, runErr := cmd.Output()

	var envelope struct {
		OK   bool `json:"ok"`
		Data struct {
			Width       int     `json:"width"`
			Height      int     `json:"height"`
			ScaleFactor float64 `json:"scale_factor"`
		} `json:"data"`
		Error *struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	parsed := json.Unmarshal(bytes.TrimSpace(stdout), &envelope) == nil

	if parsed && !envelope.OK {
		return capturedFrame{}, classifyAgentDesktopError(envelope.Error)
	}
	if runErr != nil {
		if parsed && envelope.Error != nil {
			return capturedFrame{}, classifyAgentDesktopError(envelope.Error)
		}
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) && len(exitErr.Stderr) > 0 {
			if json.Unmarshal(bytes.TrimSpace(exitErr.Stderr), &envelope) == nil && envelope.Error != nil {
				return capturedFrame{}, classifyAgentDesktopError(envelope.Error)
			}
			msg := strings.TrimSpace(string(exitErr.Stderr))
			if isScreenRecordingErrorText(msg) {
				return capturedFrame{}, &stageRelayError{code: "screen_recording_required", detail: msg}
			}
		}
		return capturedFrame{}, runErr
	}

	data, err := os.ReadFile(outPath)
	if err != nil {
		return capturedFrame{}, err
	}
	logicalW, logicalH := logicalDisplayDimensions(envelope.Data.Width, envelope.Data.Height, envelope.Data.ScaleFactor)
	return capturedFrame{
		Data:         data,
		IsJPEG:       false,
		DeviceWidth:  logicalW,
		DeviceHeight: logicalH,
	}, nil
}

func captureHostDesktopViaMacScreencapture(ctx context.Context, binary string) (capturedFrame, error) {
	tmpDir, err := os.MkdirTemp("", "podgents-desktop-stage-*")
	if err != nil {
		return capturedFrame{}, err
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()
	outPath := filepath.Join(tmpDir, "screen.png")

	shotCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(shotCtx, binary, "-x", "-t", "png", outPath)
	if output, err := cmd.CombinedOutput(); err != nil {
		msg := strings.TrimSpace(string(output))
		if isScreenRecordingErrorText(msg) {
			return capturedFrame{}, &stageRelayError{code: "screen_recording_required", detail: msg}
		}
		return capturedFrame{}, fmt.Errorf("screencapture failed: %w", err)
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		return capturedFrame{}, err
	}
	return capturedFrame{Data: data, IsJPEG: false}, nil
}

func logicalDisplayDimensions(pixelW, pixelH int, scale float64) (int, int) {
	if pixelW <= 0 || pixelH <= 0 {
		return 0, 0
	}
	if scale <= 0 || math.IsNaN(scale) || math.IsInf(scale, 0) {
		return pixelW, pixelH
	}
	w := int(math.Round(float64(pixelW) / scale))
	h := int(math.Round(float64(pixelH) / scale))
	if w <= 0 || h <= 0 {
		return pixelW, pixelH
	}
	return w, h
}

func classifyAgentDesktopError(errObj *struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}) error {
	if errObj == nil {
		return &stageRelayError{code: "desktop_capture_failed", detail: "desktop capture failed"}
	}
	codeUpper := strings.ToUpper(strings.TrimSpace(errObj.Code))
	msg := strings.TrimSpace(errObj.Message)
	if codeUpper == "PERM_DENIED" || codeUpper == "PERMISSION_DENIED" || isScreenRecordingErrorText(msg) {
		return &stageRelayError{code: "screen_recording_required", detail: msg}
	}
	if codeUpper == "NO_DISPLAY" || codeUpper == "UNSUPPORTED" || strings.Contains(strings.ToLower(msg), "no display") {
		return &stageRelayError{code: "desktop_unavailable", detail: msg}
	}
	return &stageRelayError{code: "desktop_capture_failed", detail: msg}
}

func isScreenRecordingErrorText(msg string) bool {
	lower := strings.ToLower(msg)
	return strings.Contains(lower, "screen recording") ||
		strings.Contains(lower, "screen capture") && strings.Contains(lower, "permission") ||
		strings.Contains(lower, "could not create image from display")
}

func probePrimaryDisplayOrigin(ctx context.Context, binary, dataDir string) displayOrigin {
	if binary == "" {
		return displayOrigin{}
	}
	probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(probeCtx, binary, "list-displays")
	cmd.Env = hostDesktopCommandEnv(dataDir)
	stdout, err := cmd.Output()
	if err != nil {
		return displayOrigin{}
	}
	var envelope struct {
		OK   bool `json:"ok"`
		Data []struct {
			IsPrimary bool `json:"is_primary"`
			Bounds    struct {
				X float64 `json:"x"`
				Y float64 `json:"y"`
			} `json:"bounds"`
		} `json:"data"`
	}
	if json.Unmarshal(bytes.TrimSpace(stdout), &envelope) != nil || !envelope.OK || len(envelope.Data) == 0 {
		return displayOrigin{}
	}
	for _, disp := range envelope.Data {
		if disp.IsPrimary {
			return displayOrigin{
				x: int(math.Round(disp.Bounds.X)),
				y: int(math.Round(disp.Bounds.Y)),
			}
		}
	}
	return displayOrigin{
		x: int(math.Round(envelope.Data[0].Bounds.X)),
		y: int(math.Round(envelope.Data[0].Bounds.Y)),
	}
}

func runHostDesktopInputCLI(ctx context.Context, binary, dataDir string, origin displayOrigin, input controlplane.BotStageInput) error {
	if binary == "" {
		return nil
	}
	env := hostDesktopCommandEnv(dataDir)
	run := func(stdinText string, args ...string) error {
		cmdCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		cmd := exec.CommandContext(cmdCtx, binary, args...)
		cmd.Env = env
		if stdinText != "" {
			cmd.Stdin = strings.NewReader(stdinText)
		}
		return cmd.Run()
	}

	switch input.Type {
	case "input_mouse":
		absX := input.X + origin.x
		absY := input.Y + origin.y
		switch input.EventType {
		case "mousePressed":
			btn := input.Button
			if btn == "" {
				btn = "left"
			}
			count := input.ClickCount
			if count <= 0 {
				count = 1
			}
			args := []string{
				"--headed",
				"mouse-click",
				fmt.Sprintf("--xy=%d,%d", absX, absY),
				"--button", btn,
				"--count", strconv.Itoa(count),
			}
			for _, mod := range hostDesktopModifiers(input.Modifiers) {
				args = append(args, "--modifiers", mod)
			}
			return run("", args...)
		case "mouseWheel":
			dy := scaleWheelLines(-input.DeltaY)
			dx := scaleWheelLines(input.DeltaX)
			if dx == 0 && dy == 0 {
				return nil
			}
			args := []string{
				"--headed",
				"mouse-wheel",
				fmt.Sprintf("--x=%d", absX),
				fmt.Sprintf("--y=%d", absY),
				fmt.Sprintf("--dx=%d", dx),
				fmt.Sprintf("--dy=%d", dy),
			}
			for _, mod := range hostDesktopModifiers(input.Modifiers) {
				args = append(args, "--modifiers", mod)
			}
			return run("", args...)
		}

	case "input_keyboard":
		pasteText := func(text string) error {
			if err := run(text, "clipboard-set", "--stdin"); err != nil {
				return err
			}
			pasteCombo := "ctrl+v"
			if runtime.GOOS == "darwin" {
				pasteCombo = "cmd+v"
			}
			return run("", "--headed", "press", pasteCombo)
		}
		switch input.EventType {
		case "char":
			if input.Text == "" {
				return nil
			}
			return pasteText(input.Text)
		case "keyDown":
			if input.Text != "" && input.Modifiers&^8 == 0 {
				return pasteText(input.Text)
			}
			combo := formatHostDesktopKeyCombo(input.Key, input.Modifiers)
			if combo == "" {
				return nil
			}
			return run("", "--headed", "press", combo)
		}
	}
	return nil
}

func scaleWheelLines(deltaPixels int) int {
	if deltaPixels == 0 {
		return 0
	}
	lines := int(math.Round(float64(deltaPixels) / 40.0))
	if lines == 0 {
		if deltaPixels > 0 {
			return 1
		}
		return -1
	}
	if lines > 20 {
		return 20
	}
	if lines < -20 {
		return -20
	}
	return lines
}

func hostDesktopModifiers(mask int) []string {
	var mods []string
	if mask&2 != 0 {
		mods = append(mods, "ctrl")
	}
	if mask&1 != 0 {
		mods = append(mods, "alt")
	}
	if mask&4 != 0 {
		if runtime.GOOS == "darwin" {
			mods = append(mods, "cmd")
		} else {
			mods = append(mods, "meta")
		}
	}
	if mask&8 != 0 {
		mods = append(mods, "shift")
	}
	return mods
}

func formatHostDesktopKeyCombo(key string, modifiers int) string {
	trimmed := key
	if trimmed == "" {
		return ""
	}
	switch trimmed {
	case "Shift", "Control", "Alt", "Meta", "CapsLock", "Dead", "Unidentified":
		return ""
	}
	var mapped string
	switch trimmed {
	case "Enter":
		mapped = "return"
	case "Escape":
		mapped = "escape"
	case "Tab":
		mapped = "tab"
	case " ":
		mapped = "space"
	case "Backspace":
		mapped = "delete"
	case "Delete":
		mapped = "forwarddelete"
	case "ArrowUp":
		mapped = "up"
	case "ArrowDown":
		mapped = "down"
	case "ArrowLeft":
		mapped = "left"
	case "ArrowRight":
		mapped = "right"
	case "Home":
		mapped = "home"
	case "End":
		mapped = "end"
	case "PageUp":
		mapped = "pageup"
	case "PageDown":
		mapped = "pagedown"
	default:
		lower := strings.ToLower(trimmed)
		if utf8.RuneCountInString(trimmed) == 1 {
			mapped = lower
		} else if strings.HasPrefix(lower, "f") && len(lower) <= 3 {
			mapped = lower
		} else {
			mapped = lower
		}
	}

	parts := make([]string, 0, 5)
	if modifiers&2 != 0 {
		parts = append(parts, "ctrl")
	}
	if modifiers&1 != 0 {
		parts = append(parts, "alt")
	}
	if modifiers&4 != 0 {
		if runtime.GOOS == "darwin" {
			parts = append(parts, "cmd")
		} else {
			parts = append(parts, "meta")
		}
	}
	if modifiers&8 != 0 {
		// Preserve Shift on chords, named keys, and uppercase single letters.
		if utf8.RuneCountInString(trimmed) > 1 || (trimmed >= "A" && trimmed <= "Z") || modifiers&^8 != 0 {
			parts = append(parts, "shift")
		}
	}
	parts = append(parts, mapped)
	return strings.Join(parts, "+")
}
