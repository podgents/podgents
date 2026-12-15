package executor

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// fakeAgentDesktop puts a script named agent-desktop on PATH that logs every call and answers the
// overlay request with output.
func fakeAgentDesktop(t *testing.T, output string) (calls func() []string) {
	t.Helper()
	dir := t.TempDir()
	record := filepath.Join(dir, "calls")
	script := filepath.Join(dir, "agent-desktop")
	body := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> " + record + "\nprintf '%s' '" + output + "'\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatalf("write fake CLI: %v", err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return func() []string {
		content, err := os.ReadFile(record)
		if err != nil {
			return nil
		}
		return strings.Split(strings.TrimSpace(string(content)), "\n")
	}
}

const cursorDrawnEnvelope = `{"version":"2.6","ok":true,"data":{"rendered":true}}`

func TestPrepareDesktopCursorEnablesTheSessionOverlay(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("desktop cursor overlay runs on darwin/windows and the fake CLI is a POSIX shell script")
	}
	calls := fakeAgentDesktop(t, cursorDrawnEnvelope)
	home := t.TempDir()
	t.Setenv("PODGENTS_DESKTOP_CURSOR_OVERLAY", "1")
	t.Setenv("AGENT_DESKTOP_HOME", home)
	t.Setenv("AGENT_DESKTOP_SESSION", "run-1")
	t.Setenv("PODGENTS_DESKTOP_CURSOR_IMAGE", "")
	t.Setenv("PODGENTS_DESKTOP_CURSOR_POINTER_IMAGE", "")

	enableDesktopCursor(context.Background())

	arrowPath := filepath.Join(home, "cursor", "arrow.png")
	pointerPath := filepath.Join(home, "cursor", "pointer.png")
	want := strings.Join(desktopCursorEnableArgs("run-1", arrowPath, pointerPath), " ")
	if got := calls(); len(got) != 1 || got[0] != want {
		t.Fatalf("calls = %q, want [%q]", got, want)
	}
	if !isRegularPNG(arrowPath) || !isRegularPNG(pointerPath) {
		t.Fatalf("expected materialized PNG cursor assets in %s", filepath.Join(home, "cursor"))
	}
}

func TestPrepareDesktopCursorUsesBundledImageEnvWhenPresent(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("desktop cursor overlay runs on darwin/windows and the fake CLI is a POSIX shell script")
	}
	calls := fakeAgentDesktop(t, cursorDrawnEnvelope)
	dir := t.TempDir()
	arrowPath := filepath.Join(dir, "arrow.png")
	pointerPath := filepath.Join(dir, "pointer.png")
	if err := os.WriteFile(arrowPath, desktopCursorArrowPNG, 0o600); err != nil {
		t.Fatalf("write arrow: %v", err)
	}
	if err := os.WriteFile(pointerPath, desktopCursorPointerPNG, 0o600); err != nil {
		t.Fatalf("write pointer: %v", err)
	}
	t.Setenv("PODGENTS_DESKTOP_CURSOR_OVERLAY", "1")
	t.Setenv("AGENT_DESKTOP_HOME", "")
	t.Setenv("AGENT_DESKTOP_SESSION", "run-env")
	t.Setenv("PODGENTS_DESKTOP_CURSOR_IMAGE", arrowPath)
	t.Setenv("PODGENTS_DESKTOP_CURSOR_POINTER_IMAGE", pointerPath)

	enableDesktopCursor(context.Background())

	want := strings.Join(desktopCursorEnableArgs("run-env", arrowPath, pointerPath), " ")
	if got := calls(); len(got) != 1 || got[0] != want {
		t.Fatalf("calls = %q, want [%q]", got, want)
	}
}

func TestPrepareDesktopCursorFallsBackWithoutHomeOrImages(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("desktop cursor overlay runs on darwin/windows and the fake CLI is a POSIX shell script")
	}
	calls := fakeAgentDesktop(t, cursorDrawnEnvelope)
	t.Setenv("PODGENTS_DESKTOP_CURSOR_OVERLAY", "1")
	t.Setenv("AGENT_DESKTOP_HOME", "")
	t.Setenv("AGENT_DESKTOP_SESSION", "run-fallback")
	t.Setenv("PODGENTS_DESKTOP_CURSOR_IMAGE", "")
	t.Setenv("PODGENTS_DESKTOP_CURSOR_POINTER_IMAGE", "")

	enableDesktopCursor(context.Background())

	want := strings.Join(desktopCursorEnableArgs("run-fallback", "", ""), " ")
	if got := calls(); len(got) != 1 || got[0] != want {
		t.Fatalf("calls = %q, want [%q]", got, want)
	}
}

func TestEmbeddedDesktopCursorPNGsAreRetinaSized(t *testing.T) {
	pngSig := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}
	for name, raw := range map[string][]byte{
		"arrow.png":   desktopCursorArrowPNG,
		"pointer.png": desktopCursorPointerPNG,
	} {
		if len(raw) < 32 || string(raw[:8]) != string(pngSig) {
			t.Fatalf("%s is not a valid PNG", name)
		}
		if !strings.Contains(string(raw), "pHYs") {
			t.Fatalf("%s missing pHYs DPI metadata chunk", name)
		}
	}
}

func TestPrepareDesktopCursorKeepsWorkingWithoutASession(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake CLI is a POSIX shell script")
	}
	calls := fakeAgentDesktop(t, cursorDrawnEnvelope)
	t.Setenv("AGENT_DESKTOP_SESSION", "")

	enableDesktopCursor(context.Background())

	if got := calls(); len(got) != 0 {
		t.Fatalf("calls = %q, want none", got)
	}
}

func TestPrepareDesktopCursorRunsOnceAfterADraw(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("desktop cursor overlay runs on darwin/windows and the fake CLI is a POSIX shell script")
	}
	calls := fakeAgentDesktop(t, cursorDrawnEnvelope)
	t.Setenv("PODGENTS_DESKTOP_CURSOR_OVERLAY", "1")
	t.Setenv("AGENT_DESKTOP_HOME", "")
	t.Setenv("AGENT_DESKTOP_SESSION", "run-2")

	executor := &Executor{}
	executor.prepareDesktopCursor(context.Background())
	executor.prepareDesktopCursor(context.Background())

	if got := calls(); len(got) != 1 {
		t.Fatalf("calls = %q, want one", got)
	}
}

func TestPrepareDesktopCursorRetriesAfterAnEmptyDraw(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("desktop cursor overlay runs on darwin/windows and the fake CLI is a POSIX shell script")
	}
	calls := fakeAgentDesktop(t, `{"version":"2.6","ok":true,"data":{"rendered":false}}`)
	t.Setenv("PODGENTS_DESKTOP_CURSOR_OVERLAY", "1")
	t.Setenv("AGENT_DESKTOP_HOME", "")
	t.Setenv("AGENT_DESKTOP_SESSION", "run-3")

	executor := &Executor{}
	executor.prepareDesktopCursor(context.Background())
	executor.prepareDesktopCursor(context.Background())

	if got := calls(); len(got) != 2 {
		t.Fatalf("calls = %q, want two", got)
	}
}

func TestPrepareDesktopCursorSkipsWhenOverlayDisabled(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("desktop cursor overlay runs on darwin/windows and the fake CLI is a POSIX shell script")
	}
	calls := fakeAgentDesktop(t, cursorDrawnEnvelope)
	t.Setenv("AGENT_DESKTOP_HOME", "")
	t.Setenv("AGENT_DESKTOP_SESSION", "run-4")
	t.Setenv("PODGENTS_DESKTOP_CURSOR_OVERLAY", "0")

	if enableDesktopCursor(context.Background()) {
		t.Fatalf("enableDesktopCursor() = true, want false when PODGENTS_DESKTOP_CURSOR_OVERLAY=0")
	}
	if got := calls(); len(got) != 0 {
		t.Fatalf("calls = %q, want none", got)
	}
}

func TestPrepareDesktopCursorRespectsLiveFlagFileWithoutRestart(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("desktop cursor overlay runs on darwin/windows and the fake CLI is a POSIX shell script")
	}
	calls := fakeAgentDesktop(t, cursorDrawnEnvelope)
	home := t.TempDir()
	flagPath := filepath.Join(home, ".podgents-cursor-overlay")
	t.Setenv("AGENT_DESKTOP_HOME", home)
	t.Setenv("AGENT_DESKTOP_SESSION", "run-5")
	t.Setenv("PODGENTS_DESKTOP_CURSOR_OVERLAY", "0")

	if err := os.WriteFile(flagPath, []byte("0\n"), 0o600); err != nil {
		t.Fatalf("write flag file: %v", err)
	}
	executor := &Executor{}
	executor.prepareDesktopCursor(context.Background())
	if got := calls(); len(got) != 0 {
		t.Fatalf("calls while disabled = %q, want none", got)
	}

	if err := os.WriteFile(flagPath, []byte("1\n"), 0o600); err != nil {
		t.Fatalf("enable flag file: %v", err)
	}
	executor.prepareDesktopCursor(context.Background())
	if got := calls(); len(got) != 1 {
		t.Fatalf("calls after live enable = %q, want one", got)
	}
}

func TestCursorDrawn(t *testing.T) {
	cases := map[string]bool{
		`{"data":{"rendered":true}}`:  true,
		`{"data":{"rendered":false}}`: false,
		`{"data":{}}`:                 true,
		`not json`:                    true,
		`{"ok":true,"data":{"enabled":true,"rendered":false}}`: false,
	}
	for output, want := range cases {
		if got := cursorDrawn([]byte(output)); got != want {
			t.Fatalf("cursorDrawn(%s) = %v, want %v", output, got, want)
		}
	}
}
