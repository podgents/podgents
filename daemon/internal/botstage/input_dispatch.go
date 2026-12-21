package botstage

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/daemon/internal/controlplane"
)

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
