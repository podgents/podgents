package botstage

import (
	"context"
	"encoding/base64"
	"image/color"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/daemon/internal/controlplane"
)

func TestLogicalDisplayDimensions(t *testing.T) {
	w, h := logicalDisplayDimensions(4096, 2304, 2.0)
	if w != 2048 || h != 1152 {
		t.Fatalf("got %dx%d, want 2048x1152", w, h)
	}
	w, h = logicalDisplayDimensions(1920, 1080, 0)
	if w != 1920 || h != 1080 {
		t.Fatalf("scale=0 got %dx%d, want 1920x1080", w, h)
	}
}

func TestFormatHostDesktopKeyCombo(t *testing.T) {
	cases := []struct {
		key  string
		mods int
		want string
	}{
		{"Enter", 0, "return"},
		{"Escape", 0, "escape"},
		{"Backspace", 0, "delete"},
		{" ", 0, "space"},
		{"ArrowDown", 0, "down"},
		{"c", 2, "ctrl+c"},
		{"A", 8, "shift+a"},
		{"Tab", 8, "shift+tab"},
		{"!", 8, "!"},
		{"中", 8, "中"},
		{"Shift", 8, ""},
		{"Control", 2, ""},
	}
	for _, tc := range cases {
		if got := formatHostDesktopKeyCombo(tc.key, tc.mods); got != tc.want {
			t.Fatalf("formatHostDesktopKeyCombo(%q, %d) = %q, want %q", tc.key, tc.mods, got, tc.want)
		}
	}
}

func TestHostDesktopCommandEnvStripsSessionAndGate(t *testing.T) {
	t.Setenv("AGENT_DESKTOP_SESSION", "run-123")
	t.Setenv("PODGENTS_FOREGROUND_URL", "http://127.0.0.1:9999")
	t.Setenv("PODGENTS_FOREGROUND_TOKEN", "secret-token")
	t.Setenv("AGENT_DESKTOP_HOME", "")

	dataDir := t.TempDir()
	env := hostDesktopCommandEnv(dataDir)
	seenHome := false
	for _, pair := range env {
		if strings.HasPrefix(pair, "AGENT_DESKTOP_SESSION=") {
			t.Fatalf("AGENT_DESKTOP_SESSION should be stripped, found %q", pair)
		}
		if strings.HasPrefix(pair, "PODGENTS_FOREGROUND_URL=") || strings.HasPrefix(pair, "PODGENTS_FOREGROUND_TOKEN=") {
			t.Fatalf("foreground gate env should be stripped, found %q", pair)
		}
		if pair == "AGENT_DESKTOP_HOME="+filepath.Join(dataDir, "agent-desktop") {
			seenHome = true
		}
	}
	if !seenHome {
		t.Fatal("expected AGENT_DESKTOP_HOME to default under dataDir")
	}
}

func TestWorkerRelaysHostDesktopFramesAndInputs(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script stub uses POSIX sh")
	}

	tmpDir := t.TempDir()
	fixturePNG := filepath.Join(tmpDir, "fixture.png")
	logPath := filepath.Join(tmpDir, "invocations.log")
	if err := os.WriteFile(fixturePNG, makeTestImage(t, 1600, 900, true, color.RGBA{R: 35, G: 110, B: 195, A: 255}), 0o600); err != nil {
		t.Fatal(err)
	}

	fakeBin := filepath.Join(tmpDir, "agent-desktop")
	script := `#!/bin/sh
echo "$*" >> "` + logPath + `"
if [ -n "$AGENT_DESKTOP_SESSION" ]; then
  echo '{"ok":false,"error":{"code":"INVALID_ARGS","message":"session should be unset"}}'
  exit 1
fi
case "$1" in
  screenshot)
    out="$4"
    cp "` + fixturePNG + `" "$out"
    echo '{"ok":true,"command":"screenshot","data":{"format":"png","width":3200,"height":1800,"scale_factor":2.0}}'
    ;;
  list-displays)
    echo '{"ok":true,"command":"list-displays","data":[{"id":"1","is_primary":true,"scale":2.0,"bounds":{"x":100,"y":50,"width":1600,"height":900}}]}'
    ;;
  --headed)
    echo '{"ok":true}'
    ;;
  clipboard-set)
    body=$(cat)
    echo "clipboard:$body" >> "` + logPath + `"
    echo '{"ok":true}'
    ;;
  *)
    echo '{"ok":true}'
    ;;
esac
`
	if err := os.WriteFile(fakeBin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}

	t.Setenv("AGENT_DESKTOP_SESSION", "must-not-leak")
	client := newFakeStageClient(&controlplane.BotStageSession{
		ID:          "sess-desktop",
		AgentID:     "agent-1",
		SessionName: v1.HostDesktopStageSession,
		MaxFPS:      4,
		MaxWidth:    800,
		Quality:     72,
	})
	client.viewerCount = 1

	worker := New(client, Options{
		DataDir:            tmpDir,
		MaxSessions:        1,
		AgentDesktopPath:   fakeBin,
		DiscoveryInterval:  20 * time.Millisecond,
		ScreenshotInterval: 30 * time.Millisecond,
		DiscoverHostDesktop: func() (DiscoveredSession, error) {
			return DiscoveredSession{
				SessionName: v1.HostDesktopStageSession,
				Title:       "MacBook-Air.local",
				Engine:      "agent-desktop",
			}, nil
		},
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = worker.Run(ctx)
	}()

	select {
	case uploaded := <-client.frameCh:
		if uploaded.Status != "live" || uploaded.Source != "screenshot" || uploaded.Title != "MacBook-Air.local" {
			t.Fatalf("unexpected host desktop frame metadata: %+v", uploaded)
		}
		// Logical Retina dimensions (3200/2 x 1800/2) must be preserved for accurate pointer mapping.
		if uploaded.Width != 1600 || uploaded.Height != 900 {
			t.Fatalf("expected logical dimensions 1600x900, got %dx%d", uploaded.Width, uploaded.Height)
		}
		raw, err := base64.StdEncoding.DecodeString(uploaded.DataBase64)
		if err != nil || len(raw) == 0 {
			t.Fatalf("expected valid JPEG frame payload, err=%v len=%d", err, len(raw))
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for host desktop frame")
	}

	client.queueInput(controlplane.BotStageInput{
		Seq: 1, Type: "input_mouse", EventType: "mousePressed", X: 250, Y: 180, Button: "left", ClickCount: 1,
	})
	client.queueInput(controlplane.BotStageInput{
		Seq: 2, Type: "input_keyboard", EventType: "keyDown", Key: "Enter",
	})
	client.queueInput(controlplane.BotStageInput{
		Seq: 3, Type: "input_keyboard", EventType: "keyDown", Key: "@", Text: "@", Modifiers: 8,
	})
	client.queueInput(controlplane.BotStageInput{
		Seq: 4, Type: "input_keyboard", EventType: "keyDown", Key: "中", Text: "中",
	})

	pasteCombo := "ctrl+v"
	if runtime.GOOS == "darwin" {
		pasteCombo = "cmd+v"
	}
	deadline := time.Now().Add(3 * time.Second)
	var logged string
	for time.Now().Before(deadline) {
		if data, err := os.ReadFile(logPath); err == nil {
			logged = string(data)
			if strings.Contains(logged, "--headed mouse-click --xy=350,230 --button left --count 1") &&
				strings.Contains(logged, "--headed press return") &&
				strings.Contains(logged, "clipboard:@") &&
				strings.Contains(logged, "clipboard:中") &&
				strings.Contains(logged, "--headed press "+pasteCombo) {
				break
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !strings.Contains(logged, "--headed mouse-click --xy=350,230 --button left --count 1") {
		t.Fatalf("expected display-offset mouse-click invocation, log:\n%s", logged)
	}
	if !strings.Contains(logged, "--headed press return") {
		t.Fatalf("expected keyboard press invocation, log:\n%s", logged)
	}
	if !strings.Contains(logged, "clipboard:@") || !strings.Contains(logged, "clipboard:中") {
		t.Fatalf("expected shifted symbol and Unicode keyDown text to use clipboard paste, log:\n%s", logged)
	}
	if strings.Contains(logged, "--headed press shift+@") || strings.Contains(logged, "--headed press shift+中") {
		t.Fatalf("shifted symbol or Unicode text must not invoke press combo, log:\n%s", logged)
	}

	client.markClosed()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		cancel()
		<-done
	}
}

func TestWorkerReportsScreenRecordingErrorOnHostDesktopPermissionDenied(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script stub uses POSIX sh")
	}

	tmpDir := t.TempDir()
	fakeBin := filepath.Join(tmpDir, "agent-desktop")
	script := `#!/bin/sh
echo '{"ok":false,"command":"screenshot","error":{"code":"PERM_DENIED","message":"Screen Recording permission required"}}'
exit 1
`
	if err := os.WriteFile(fakeBin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}

	client := newFakeStageClient(&controlplane.BotStageSession{
		ID:          "sess-perm",
		AgentID:     "agent-1",
		SessionName: v1.HostDesktopStageSession,
		MaxFPS:      4,
		MaxWidth:    800,
		Quality:     72,
	})
	client.viewerCount = 1

	worker := New(client, Options{
		DataDir:            tmpDir,
		MaxSessions:        1,
		AgentDesktopPath:   fakeBin,
		DiscoveryInterval:  20 * time.Millisecond,
		ScreenshotInterval: 30 * time.Millisecond,
		DiscoverHostDesktop: func() (DiscoveredSession, error) {
			return DiscoveredSession{SessionName: v1.HostDesktopStageSession, Title: "Desktop", Engine: "agent-desktop"}, nil
		},
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = worker.Run(ctx)
	}()

	select {
	case upload := <-client.frameCh:
		if upload.Status != "error" || upload.ErrorCode != "screen_recording_required" {
			t.Fatalf("expected screen_recording_required error upload, got %+v", upload)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for permission error heartbeat")
	}

	client.markClosed()
	cancel()
	<-done
}
