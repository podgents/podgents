package service

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestRenderInfraUnit covers the privileged executor unit: root identity, fixed subcommand, and protections.
func TestRenderInfraUnit(t *testing.T) {
	manager := New(Options{
		GOOS:       "linux",
		BinaryPath: "/usr/local/bin/podgents-daemon",
		DataDir:    "/var/lib/podgents",
		ConfigPath: "/etc/podgents/daemon.yaml",
	})
	content, err := manager.RenderInfra()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"User=root",
		"Group=root",
		"ExecStart=/usr/local/bin/podgents-daemon daemon infra run --data-dir /var/lib/podgents --config /etc/podgents/daemon.yaml",
		"NoNewPrivileges=true",

		"StartLimitIntervalSec=300",
		"WantedBy=multi-user.target",
	} {
		if !strings.Contains(content, want) {
			t.Fatalf("infra unit missing %q:\n%s", want, content)
		}
	}
	// The privileged unit runs no models, tools, or builds; it does not start the main daemon command.
	if strings.Contains(content, " daemon run --data-dir") {
		t.Fatalf("infra unit must not start the tool daemon:\n%s", content)
	}
	if _, err := manager.Path(); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.InfraPath(); err != nil {
		t.Fatal(err)
	}
}

// TestInfraExecutorMarker covers the installed-privileged-unit marker that tells the main daemon to skip infra steps.
func TestInfraExecutorMarker(t *testing.T) {
	dataDir := t.TempDir()
	if InfraExecutorInstalled(dataDir) {
		t.Fatal("fresh data dir must not report the privileged executor")
	}
	marker := InfraMarkerPath(dataDir)
	if err := os.WriteFile(marker, []byte(`{"installed":true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if !InfraExecutorInstalled(dataDir) {
		t.Fatal("marker must be observed")
	}
	info, err := os.Stat(marker)
	if err != nil {
		t.Fatal(err)
	}
	// The main daemon runs as a dedicated account and only needs to read the marker, which contains no secrets.
	if info.Mode().Perm() != 0o644 {
		t.Fatalf("marker mode = %v, want 0644", info.Mode().Perm())
	}
	manager := New(Options{GOOS: "linux", DataDir: dataDir})
	if err := manager.ClearInfraExecutor(); err != nil {
		t.Fatal(err)
	}
	if InfraExecutorInstalled(dataDir) {
		t.Fatal("clearing the marker must restore the default claim behaviour")
	}
	if err := manager.ClearInfraExecutor(); err != nil {
		t.Fatalf("clearing an absent marker must be idempotent: %v", err)
	}
}

// TestStatusReportsInfraExecutor covers service status reporting both units.
func TestStatusReportsInfraExecutor(t *testing.T) {
	var calls []string
	manager := New(Options{
		GOOS:    "linux",
		DataDir: filepath.Join(t.TempDir(), "data"),
		Run: func(name string, args ...string) (string, error) {
			calls = append(calls, name+" "+strings.Join(args, " "))
			if strings.HasSuffix(strings.Join(args, " "), InfraUnitName) {
				return "inactive\n", nil
			}
			return "active\n", nil
		},
	})
	status, err := manager.Status()
	if err != nil {
		t.Fatal(err)
	}
	infra, _ := status["infra_executor"].(map[string]any)
	if infra == nil {
		t.Fatalf("status must report the privileged executor: %+v", status)
	}
	if infra["unit"] != InfraUnitName || infra["marker"] != false {
		t.Fatalf("infra status = %+v", infra)
	}
	joined := strings.Join(calls, "\n")
	if !strings.Contains(joined, "systemctl is-active "+InfraUnitName) {
		t.Fatalf("status must query both units: %s", joined)
	}
}

// TestInstallInfraRequiresLinuxRoot covers explicit opt-in and rejection: non-Linux platforms do not offer the privileged unit.
func TestInstallInfraRequiresLinuxRoot(t *testing.T) {
	manager := New(Options{GOOS: "darwin", BinaryPath: "/tmp/podgents-daemon", DataDir: t.TempDir(),
		Run: func(string, ...string) (string, error) { return "", nil }})
	if _, err := manager.InstallInfra(); err == nil || !strings.Contains(err.Error(), "linux") {
		t.Fatalf("infra executor on darwin = %v", err)
	}
}

