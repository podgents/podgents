package service

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRenderSystemdUnit(t *testing.T) {
	manager := New(Options{
		GOOS:       "linux",
		BinaryPath: "/usr/local/bin/podgents-daemon",
		DataDir:    "/var/lib/podgents",
		ConfigPath: "/etc/podgents/daemon.yaml",
	})
	content, err := manager.Render()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"User=podgents",
		"ExecStart=/usr/local/bin/podgents-daemon daemon run --data-dir /var/lib/podgents --config /etc/podgents/daemon.yaml",
		"ReadWritePaths=/var/lib/podgents",
		"WantedBy=multi-user.target",
		// Startup failures must not cause endless restart loops.
		"StartLimitIntervalSec=300",
		"StartLimitBurst=3",
	} {
		if !strings.Contains(content, want) {
			t.Fatalf("systemd unit missing %q:\n%s", want, content)
		}
	}
}

func TestRenderLaunchAgent(t *testing.T) {
	manager := New(Options{
		GOOS:       "darwin",
		BinaryPath: "/usr/local/bin/podgents-daemon",
		DataDir:    "/Users/example/.local/share/podgents",
	})
	content, err := manager.Render()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"<string>" + Label + "</string>",
		"<string>daemon</string>",
		"<string>run</string>",
		"<string>/Users/example/.local/share/podgents</string>",
		"<key>KeepAlive</key>",
	} {
		if !strings.Contains(content, want) {
			t.Fatalf("launch agent missing %q:\n%s", want, content)
		}
	}
	// ProgramArguments must be ordered binary → daemon → run → --data-dir → directory:
	// the unified entry point rejects a bare `run`, so launchd would exit immediately.
	start := strings.Index(content, "<key>ProgramArguments</key>")
	if start < 0 {
		t.Fatalf("launch agent missing ProgramArguments:\n%s", content)
	}
	block := content[start:]
	end := strings.Index(block, "</array>")
	if end < 0 {
		t.Fatalf("launch agent ProgramArguments is not closed:\n%s", content)
	}
	var got []string
	for _, line := range strings.Split(block[:end], "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "<string>") {
			got = append(got, strings.TrimSuffix(strings.TrimPrefix(line, "<string>"), "</string>"))
		}
	}
	wantArgs := []string{
		"/usr/local/bin/podgents-daemon",
		"daemon",
		"run",
		"--data-dir",
		"/Users/example/.local/share/podgents",
	}
	if strings.Join(got, " ") != strings.Join(wantArgs, " ") {
		t.Fatalf("launch agent ProgramArguments = %v, want %v", got, wantArgs)
	}
}

func TestInstallWritesUnitAndCallsLoader(t *testing.T) {
	home := t.TempDir()
	var calls []string
	manager := New(Options{
		GOOS:       "darwin",
		BinaryPath: "/tmp/podgents-daemon",
		DataDir:    filepath.Join(home, "data"),
		HomeDir:    home,
		Run: func(name string, args ...string) (string, error) {
			calls = append(calls, name+" "+strings.Join(args, " "))
			return "", nil
		},
	})
	path, err := manager.Install()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("service definition not written: %v", err)
	}
	joined := strings.Join(calls, "\n")
	if !strings.Contains(joined, "launchctl bootout") || !strings.Contains(joined, "launchctl bootstrap") {
		t.Fatalf("install must load the service: %s", joined)
	}
	status, err := manager.Status()
	if err != nil {
		t.Fatal(err)
	}
	if status["installed"] != true {
		t.Fatalf("status should report installed: %+v", status)
	}
}

func TestUnsupportedPlatformFailsExplicitly(t *testing.T) {
	manager := New(Options{GOOS: "windows"})
	if _, err := manager.Path(); err == nil {
		t.Fatal("windows service management must fail explicitly, not pretend success")
	}
}

