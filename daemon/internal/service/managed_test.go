package service

import (
	"errors"
	"strings"
	"testing"
)

var errFake = errors.New("command failed")

func TestManagedUnitUsesVersionSelector(t *testing.T) {
	manager := New(Options{
		GOOS:        "linux",
		BinaryPath:  "/usr/local/bin/podgents",
		DataDir:     "/var/lib/podgents",
		ServiceUser: "podgents",
		Scope:       "system",
		Managed:     true,
	})
	content, err := manager.Render()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"ExecStart=/usr/local/bin/podgents daemon service-run --data-dir /var/lib/podgents",
		"Type=notify",
		"TimeoutStartSec=120",
		"Restart=always",
		// A bad version must roll back instead of leaving the unit failed.
		"StartLimitIntervalSec=0",
	} {
		if !strings.Contains(content, want) {
			t.Fatalf("managed unit missing %q:\n%s", want, content)
		}
	}
	if strings.Contains(content, "StartLimitBurst") {
		t.Fatal("managed unit must not cap restarts: rollback owns that decision")
	}
}

func TestUnmanagedUnitKeepsCurrentBehaviour(t *testing.T) {
	manager := New(Options{
		GOOS: "linux", BinaryPath: "/usr/local/bin/podgents", DataDir: "/var/lib/podgents", ServiceUser: "podgents",
	})
	content, err := manager.Render()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(content, "daemon run --data-dir /var/lib/podgents") {
		t.Fatalf("unmanaged unit changed unexpectedly:\n%s", content)
	}
	if strings.Contains(content, "Type=notify") {
		t.Fatal("unmanaged unit must stay Type=simple")
	}
}

func TestManagedUserUnitIsNotifyToo(t *testing.T) {
	manager := New(Options{
		GOOS: "linux", BinaryPath: "/home/alice/.local/bin/podgents",
		DataDir: "/home/alice/.local/share/podgents", Scope: "user", Managed: true, HomeDir: "/home/alice",
	})
	content, err := manager.RenderUserUnit()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(content, "daemon service-run") || !strings.Contains(content, "Type=notify") {
		t.Fatalf("managed user unit:\n%s", content)
	}
	if strings.Contains(content, "ProtectHome=true") {
		t.Fatal("user unit must not protect the user's home: tools and their login state live there")
	}
}

// Managed infra units must start through the selector and support exit-then-restart semantics.
func TestManagedInfraUnitUsesSelector(t *testing.T) {
	manager := New(Options{
		GOOS: "linux", BinaryPath: "/usr/local/bin/podgents", DataDir: "/var/lib/podgents",
		ServiceUser: "podgents", Scope: "system", Managed: true,
	})
	content, err := manager.RenderInfra()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"ExecStart=/usr/local/bin/podgents daemon service-run --role infra --data-dir /var/lib/podgents",
		"Type=notify",
		"Restart=always",
		"TimeoutStartSec=120",
		"StartLimitIntervalSec=0",
		"User=root",
	} {
		if !strings.Contains(content, want) {
			t.Fatalf("managed infra unit missing %q:\n%s", want, content)
		}
	}
	if strings.Contains(content, "daemon infra run --data-dir") {
		t.Fatal("managed infra unit must not exec the fixed binary directly")
	}
	if strings.Contains(content, "Restart=on-failure") {
		t.Fatal("on-failure would stop the unit on the upgrade's exit-0 handoff")
	}
}

func TestUnmanagedInfraUnitUnchanged(t *testing.T) {
	manager := New(Options{
		GOOS: "linux", BinaryPath: "/usr/local/bin/podgents", DataDir: "/var/lib/podgents",
		ServiceUser: "podgents", Scope: "system",
	})
	content, err := manager.RenderInfra()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(content, "daemon infra run --data-dir /var/lib/podgents") {
		t.Fatalf("unmanaged infra unit changed unexpectedly:\n%s", content)
	}
	if strings.Contains(content, "Type=notify") {
		t.Fatal("unmanaged infra unit must stay Type=simple")
	}
}

// A managed macOS unit must not contain empty launch arguments: launchd bootstrap fails.
func TestManagedDarwinPlistOmitsEmptyConfigArgument(t *testing.T) {
	manager := New(Options{
		GOOS: "darwin", BinaryPath: "/Users/u/.local/bin/podgents",
		DataDir: "/Users/u/.local/share/podgents", Managed: true,
	})
	content, err := manager.Render()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(content, "<string></string>") {
		t.Fatalf("plist must not contain empty arguments:\n%s", content)
	}
	if !strings.Contains(content, "daemon</string>") || !strings.Contains(content, "service-run</string>") {
		t.Fatalf("managed plist must start through the selector:\n%s", content)
	}

	withConfig := New(Options{
		GOOS: "darwin", BinaryPath: "/Users/u/.local/bin/podgents",
		DataDir: "/Users/u/.local/share/podgents", ConfigPath: "/Users/u/.config/podgents/daemon.yaml",
		Managed: true,
	})
	content, err = withConfig.Render()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(content, "<string>--config</string>") {
		t.Fatalf("explicit config must be passed through:\n%s", content)
	}
}

// If bootstrap fails but the job is already loaded, treat it as installed and restart it.
func TestBootstrapLaunchAgentToleratesAlreadyLoaded(t *testing.T) {
	var calls []string
	manager := New(Options{
		GOOS: "darwin", BinaryPath: "/x", DataDir: "/y",
		Run: func(name string, args ...string) (string, error) {
			calls = append(calls, name+" "+strings.Join(args, " "))
			switch {
			case len(args) >= 2 && args[0] == "bootstrap":
				return "Bootstrap failed: 5: Input/output error", errFake
			case len(args) >= 2 && args[0] == "print":
				return "gui/501/ai.podgents.daemon = { state = running }", nil
			}
			return "", nil
		},
	})
	if err := manager.bootstrapLaunchAgent("gui/501", "/tmp/ai.podgents.daemon.plist"); err != nil {
		t.Fatalf("already-loaded job must not fail the install: %v", err)
	}
	joined := strings.Join(calls, " | ")
	if !strings.Contains(joined, "kickstart -k gui/501/ai.podgents.daemon") {
		t.Fatalf("expected kickstart after bootstrap failure, calls=%s", joined)
	}
}

func TestBootstrapLaunchAgentReportsRealFailure(t *testing.T) {
	manager := New(Options{
		GOOS: "darwin", BinaryPath: "/x", DataDir: "/y",
		Run: func(name string, args ...string) (string, error) {
			if len(args) >= 2 && args[0] == "bootstrap" {
				return "Bootstrap failed: 5: Input/output error", errFake
			}
			return "could not find service", errFake
		},
	})
	if err := manager.bootstrapLaunchAgent("gui/501", "/tmp/ai.podgents.daemon.plist"); err == nil {
		t.Fatal("a bootstrap failure with no loaded job must surface")
	}
}

