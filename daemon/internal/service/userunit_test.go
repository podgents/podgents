package service

import (
	"errors"
	"strings"
	"testing"
)

func TestRenderUserUnitKeepsIdentityWithTheCaller(t *testing.T) {
	manager := New(Options{
		GOOS: "linux", Scope: "user",
		BinaryPath: "/home/alice/.local/bin/podgents",
		DataDir:    "/home/alice/.local/share/podgents",
	})
	unit, err := manager.RenderUserUnit()
	if err != nil {
		t.Fatalf("render user unit: %v", err)
	}
	for _, want := range []string{
		"ExecStart=/home/alice/.local/bin/podgents daemon run --data-dir /home/alice/.local/share/podgents",
		"Environment=HOME=%h",
		"Environment=PATH=%h/.local/bin:/usr/local/bin:/usr/bin:/bin",
		"WantedBy=default.target",
		"Description=PodGents managed daemon",
	} {
		if !strings.Contains(unit, want) {
			t.Fatalf("user unit missing %q:\n%s", want, unit)
		}
	}
	// A user unit must not override identity or block the user's HOME.
	for _, forbidden := range []string{"User=", "Group=", "ProtectHome=true", "ProtectSystem=strict"} {
		if strings.Contains(unit, forbidden) {
			t.Fatalf("user unit must not contain %q:\n%s", forbidden, unit)
		}
	}
}

func TestRenderUserUnitCarriesConfigAndRejectsMissingData(t *testing.T) {
	manager := New(Options{
		GOOS: "linux", Scope: "user",
		BinaryPath: "/usr/local/bin/podgents", DataDir: "/data", ConfigPath: "/etc/podgents/daemon.yaml",
	})
	unit, err := manager.RenderUserUnit()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(unit, "--config /etc/podgents/daemon.yaml") {
		t.Fatalf("user unit must keep --config: %s", unit)
	}
	if _, err := New(Options{GOOS: "linux", Scope: "user", BinaryPath: "/bin/podgents"}).RenderUserUnit(); err == nil {
		t.Fatal("missing data dir must fail")
	}
}

func TestUserUnitPathFollowsXDGOrHome(t *testing.T) {
	path, err := UserUnitPath("/home/alice", "/custom/config")
	if err != nil || path != "/custom/config/systemd/user/podgents.service" {
		t.Fatalf("explicit config dir: %q %v", path, err)
	}
	t.Setenv("XDG_CONFIG_HOME", "")
	path, err = UserUnitPath("/home/alice", "")
	if err != nil || path != "/home/alice/.config/systemd/user/podgents.service" {
		t.Fatalf("home fallback: %q %v", path, err)
	}
}

func TestPatchSystemUnitOnlyRewritesExecStart(t *testing.T) {
	original := `[Unit]
Description=PodGents managed daemon

[Service]
Type=simple
User=podgents
Group=podgents
ExecStart=/usr/local/bin/podgents-daemon run --data-dir /var/lib/podgents --config /etc/podgents/daemon.yaml
ProtectSystem=strict
ProtectHome=true
ReadWritePaths=/var/lib/podgents

[Install]
WantedBy=multi-user.target
`
	patched, err := PatchSystemUnit(original, "/usr/local/bin/podgents", "", "")
	if err != nil {
		t.Fatalf("patch: %v", err)
	}
	if !strings.Contains(patched, "ExecStart=/usr/local/bin/podgents daemon run --data-dir /var/lib/podgents --config /etc/podgents/daemon.yaml") {
		t.Fatalf("ExecStart not normalised:\n%s", patched)
	}
	// Existing identity and hardening lines must be preserved verbatim.
	for _, want := range []string{"User=podgents", "ProtectSystem=strict", "ProtectHome=true", "ReadWritePaths=/var/lib/podgents"} {
		if !strings.Contains(patched, want) {
			t.Fatalf("patch must preserve %q:\n%s", want, patched)
		}
	}
}

func TestPatchSystemUnitRefusesUnknownUnit(t *testing.T) {
	if _, err := PatchSystemUnit("[Service]\nType=simple\n", "/usr/local/bin/podgents", "/var/lib/podgents", ""); err == nil {
		t.Fatal("unit without ExecStart must be rejected instead of rewritten blindly")
	}
}

func TestExecParsersReadExistingSystemUnit(t *testing.T) {
	content := "[Service]\nExecStart=/opt/podgents/bin/podgents daemon run --data-dir /srv/podgents --config /etc/t.yml\n"
	if got := ExecBinary(content); got != "/opt/podgents/bin/podgents" {
		t.Fatalf("binary = %q", got)
	}
	if got := ExecDataDir(content); got != "/srv/podgents" {
		t.Fatalf("data dir = %q", got)
	}
	if got := ExecConfig(content); got != "/etc/t.yml" {
		t.Fatalf("config = %q", got)
	}
	if got := ExecDataDir("[Service]\n"); got != "" {
		t.Fatalf("missing data dir = %q", got)
	}
}

func TestLingerStateOnlyTrustsRecheck(t *testing.T) {
	manager := New(Options{
		GOOS: "linux",
		Run: func(name string, args ...string) (string, error) {
			if name != "loginctl" {
				return "", errors.New("unexpected command")
			}
			switch {
			case len(args) >= 4 && args[0] == "show-user" && args[3] == "yes":
				return "yes\n", nil
			case len(args) >= 4 && args[0] == "show-user":
				return "no\n", nil
			case args[0] == "enable-linger":
				return "", nil // Exit code 0 does not prove success
			}
			return "", errors.New("not found")
		},
	})
	manager.Run = func(name string, args ...string) (string, error) {
		if len(args) >= 4 && args[0] == "show-user" && args[3] == "yes" {
			return "yes", nil
		}
		if len(args) >= 4 && args[0] == "show-user" {
			return "no", nil
		}
		return "", nil
	}
	if got := manager.LingerState("alice"); got != "disabled" {
		t.Fatalf("linger state = %q, want disabled", got)
	}
	if got := manager.EnableLinger("alice"); got != "disabled" {
		t.Fatalf("enable must report the rechecked state, got %q", got)
	}

	// Missing loginctl: always unavailable so callers fail closed.
	missing := New(Options{GOOS: "linux", Run: func(string, ...string) (string, error) {
		return "", errors.New("exec: loginctl: not found")
	}})
	if got := missing.LingerState("alice"); got != "unavailable" {
		t.Fatalf("missing loginctl = %q, want unavailable", got)
	}
}

// TestPatchSystemUnitNormalisesInfraUnit covers normalising old syntax in privileged executor units:
// old `infra run` must become `daemon infra run`; the default branch must not produce `daemon run infra run`.
func TestPatchSystemUnitNormalisesInfraUnit(t *testing.T) {
	original := `[Unit]
Description=PodGents privileged infrastructure executor

[Service]
Type=simple
User=root
ExecStart=/usr/local/bin/podgents infra run --data-dir /var/lib/podgents
ProtectSystem=strict

[Install]
WantedBy=multi-user.target
`
	if !IsPodGentsUnit(original) {
		t.Fatal("infra unit must be recognised as ours")
	}
	patched, err := PatchSystemUnit(original, "/usr/local/bin/podgents", "", "")
	if err != nil {
		t.Fatalf("patch infra unit: %v", err)
	}
	if !strings.Contains(patched, "ExecStart=/usr/local/bin/podgents daemon infra run --data-dir /var/lib/podgents") {
		t.Fatalf("infra ExecStart not normalised:\n%s", patched)
	}
	if strings.Contains(patched, "daemon run infra run") {
		t.Fatalf("default branch must not be used for infra units:\n%s", patched)
	}
	// Units already using the new syntax only get the binary replaced; daemon is not added again.
	already := strings.Replace(original, "infra run", "daemon infra run", 1)
	repatched, err := PatchSystemUnit(already, "/opt/podgents/bin/podgents", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(repatched, "ExecStart=/opt/podgents/bin/podgents daemon infra run --data-dir /var/lib/podgents") {
		t.Fatalf("already-normalised unit mangled:\n%s", repatched)
	}
}

// TestIsPodGentsUnitRejectsForeignUnits ensures only files with provable ownership are modified.
func TestIsPodGentsUnitRejectsForeignUnits(t *testing.T) {
	foreign := "[Unit]\nDescription=Some other daemon\n\n[Service]\nExecStart=/usr/bin/other run\n"
	if IsPodGentsUnit(foreign) {
		t.Fatal("foreign unit must not be treated as ours")
	}
	main := "[Unit]\nDescription=PodGents managed daemon\n"
	if !IsPodGentsUnit(main) {
		t.Fatal("main unit must be recognised")
	}
}
