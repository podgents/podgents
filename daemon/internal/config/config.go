// Package config defines the configuration and directory conventions for the
// machine-level Daemon.
//
// Boundaries:
//   - Only one managed Daemon runs per machine; concurrent multi-user installs
//     are handled by a single-instance lock and explicit diagnostics.
//   - One Daemon can hold independent registrations for multiple workspaces;
//     unbinding one does not affect the others.
//   - The run directory is layered by workspace / topic / Agent with 0700
//     permissions; the platform does not promise that the workspace ID alone
//     keeps out arbitrary programs on the same machine, so system accounts and
//     directory/container boundaries must be explicit at install time.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/podgents/podgents/daemon/internal/vdesktop"
)

// Tools holds override paths for tool executables; empty means look up via PATH.
type Tools struct {
	ClaudeCode string `yaml:"claude_code"`
	Codex      string `yaml:"codex"`
	Pi         string `yaml:"pi"`
}

// Update is the local update policy.
//
// Three modes:
//   - auto: after the control plane pushes a target version, download, activate
//     and verify automatically while idle;
//   - notify (default): only prepare (download + verify) and wait for an admin
//     to click "Update" in the UI before activating;
//   - off: never download or activate, only report that the version is behind.
//     Runs still stop accepting work when below the control plane's minimum:
//     the switch only decides when to upgrade, not whether it is required.
//
// The policy is set by local config; the control plane only keeps a read-only
// mirror. Admin-forced pushes require an explicit checkbox and are audited.
type Update struct {
	Mode string `yaml:"mode"`
	// Window is an optional local maintenance window (e.g. "02:00-05:00");
	// empty means any idle period.
	Window string `yaml:"window,omitempty"`
	// MaxDefer is how long execution may be deferred while busy; after that no
	// automatic execution happens and only a UI hint is shown.
	MaxDefer time.Duration `yaml:"max_defer,omitempty"`
	// KeepVersions is the number of historical versions to keep (including previous).
	KeepVersions int `yaml:"keep_versions,omitempty"`
}

// Update policy modes.
const (
	UpdateModeAuto   = "auto"
	UpdateModeNotify = "notify"
	UpdateModeOff    = "off"
)

// Config is the Daemon configuration.
type Config struct {
	// DataDir stores the run ledger, session references and work directories.
	DataDir string `yaml:"data_dir"`
	// LogFile is the Daemon's own log; when not set explicitly it follows
	// data_dir (data_dir/daemon.log) instead of /tmp, where names can easily
	// collide with other files.
	LogFile  string `yaml:"log_file"`
	LogLevel string `yaml:"log_level"`
	// Capacity is the number of concurrent executions allowed on this machine.
	Capacity int `yaml:"capacity"`
	// Official marks the platform-provided host started by the control plane. It executes Agent
	// runs only: infrastructure steps, app builds and self-updates stay with user machines.
	Official bool `yaml:"official"`
	// Desktop marks the Daemon bundled with the desktop app. It does the same work as a Daemon the
	// user installed, except self-update: the app replaces its binaries.
	Desktop   bool          `yaml:"desktop"`
	Heartbeat time.Duration `yaml:"heartbeat"`
	// ToolTimeout is the per-call limit for control plane calls and tool version
	// probes (communication budget). It is not agent run time: it measures a
	// single HTTP round trip in seconds, and using it to cap an agent run would
	// kill normal tasks after tens of seconds.
	ToolTimeout time.Duration `yaml:"tool_timeout"`
	// RunTimeout is the hard limit for a single agent run (execution budget);
	// 0 means no limit, so the run ends only when the tool exits or an abort
	// request arrives. There is no wall-clock limit by default: a legitimate but
	// long task (large refactor, full test run, slow network download) should not
	// be killed by a fixed duration; RunIdleTimeout detects real hangs.
	RunTimeout time.Duration `yaml:"run_timeout"`
	// RunIdleTimeout is the fallback for "the tool went completely silent": stop
	// after the event stream has produced no output for this long. It measures
	// hangs, not duration; 0 means no fallback.
	RunIdleTimeout time.Duration `yaml:"run_idle_timeout"`
	// WorkspaceRoot is the root of work directories; defaults to data_dir/workspaces.
	WorkspaceRoot string `yaml:"workspace_root"`
	// MinVersions holds the minimum supported tool versions from the control
	// plane's /meta support matrix.
	MinVersions map[string]string `yaml:"min_versions"`
	Tools       Tools             `yaml:"tools"`
	Metrics     *Metrics          `yaml:"metrics,omitempty"`
	// Update is the local update policy; the zero value is treated as notify.
	Update Update `yaml:"update"`
	// VirtualDesktop configures the optional isolated Linux virtual desktop on this machine.
	VirtualDesktop vdesktop.Config `yaml:"virtual_desktop,omitempty"`
	// LegacyRegistrations only detects legacy config: workspace registrations and
	// machine credentials now live in data_dir/registrations.json (0600). The
	// presence of this field makes startup fail explicitly rather than silently
	// ignoring it, so old tokens do not remain in the config file without taking
	// effect.
	LegacyRegistrations []map[string]any `yaml:"registrations"`
}

// Default returns the built-in defaults with XDG-style per-user paths.
// LogFile is left empty and derived by the caller as data_dir/daemon.log once
// data_dir is known: the log must follow an explicit --data-dir and must not
// point somewhere unrelated to the current data directory.
func Default() Config {
	base := DefaultDataDir()
	return Config{
		DataDir:        base,
		LogLevel:       "info",
		Capacity:       2,
		Heartbeat:      15 * time.Second,
		ToolTimeout:    30 * time.Second,
		RunTimeout:     0,
		RunIdleTimeout: 2 * time.Hour,
		WorkspaceRoot:  filepath.Join(base, "workspaces"),
		Update: Update{
			Mode:         UpdateModeNotify,
			MaxDefer:     24 * time.Hour,
			KeepVersions: 3,
		},
		MinVersions: map[string]string{
			// Support floors are the versions actually verified; lower versions
			// were not verified, so they are not claimed compatible.
			"claude-code": "2.1.270",
			"codex":       "0.164.0",
			"pi":          "1.4.0",
			// Versions confirmed by real probing.
			"antigravity": "1.5.12",
			"qoder":       "1.1.25",
			"cursor":      "2026.1.28",
		},
	}
}

// DefaultDataDir returns the default data directory for the current system.
func DefaultDataDir() string {
	if runtime.GOOS == "windows" {
		if appData := os.Getenv("LOCALAPPDATA"); appData != "" {
			return filepath.Join(appData, "PodGents")
		}
		return filepath.Join(os.Getenv("USERPROFILE"), "AppData", "Local", "PodGents")
	}
	if xdg := os.Getenv("XDG_DATA_HOME"); xdg != "" {
		return filepath.Join(xdg, "podgents")
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return filepath.Join(os.TempDir(), "podgents")
	}
	return filepath.Join(home, ".local", "share", "podgents")
}

// DefaultConfigPath returns the default config file location (XDG_CONFIG_HOME/podgents/daemon.yaml,
// APPDATA\PodGents\daemon.yaml on Windows).
func DefaultConfigPath() string {
	if runtime.GOOS == "windows" {
		if appData := os.Getenv("APPDATA"); appData != "" {
			return filepath.Join(appData, "PodGents", "daemon.yaml")
		}
	}
	if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
		return filepath.Join(xdg, "podgents", "daemon.yaml")
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return filepath.Join(os.TempDir(), "podgents-daemon.yaml")
	}
	return filepath.Join(home, ".config", "podgents", "daemon.yaml")
}

// Load reads the config and applies environment variable overrides.
func Load(path string) (Config, error) {
	cfg := Default()
	workspaceRootExplicit := false
	if path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			return cfg, fmt.Errorf("read daemon config %s: %w", path, err)
		}
		if err := yaml.Unmarshal(data, &cfg); err != nil {
			return cfg, fmt.Errorf("parse daemon config %s: %w", path, err)
		}
		var raw map[string]any
		if err := yaml.Unmarshal(data, &raw); err == nil {
			_, workspaceRootExplicit = raw["workspace_root"]
		}
	}
	if value := os.Getenv("PODGENTS_DAEMON_DATA_DIR"); value != "" {
		cfg.DataDir = value
		if os.Getenv("PODGENTS_DAEMON_WORKSPACE_ROOT") == "" {
			cfg.WorkspaceRoot = filepath.Join(value, "workspaces")
		}
	}
	if value := os.Getenv("PODGENTS_DAEMON_WORKSPACE_ROOT"); value != "" {
		cfg.WorkspaceRoot = value
	}
	if value := os.Getenv("PODGENTS_DAEMON_LOG_LEVEL"); value != "" {
		cfg.LogLevel = value
	}
	if value := os.Getenv("PODGENTS_DAEMON_CAPACITY"); value != "" {
		parsed, err := strconv.Atoi(value)
		if err != nil {
			return cfg, fmt.Errorf("PODGENTS_DAEMON_CAPACITY: %w", err)
		}
		cfg.Capacity = parsed
	}
	if value := os.Getenv("PODGENTS_DAEMON_OFFICIAL"); value != "" {
		parsed, err := strconv.ParseBool(value)
		if err != nil {
			return cfg, fmt.Errorf("PODGENTS_DAEMON_OFFICIAL: %w", err)
		}
		cfg.Official = parsed
	}
	if value := os.Getenv("PODGENTS_DAEMON_DESKTOP"); value != "" {
		parsed, err := strconv.ParseBool(value)
		if err != nil {
			return cfg, fmt.Errorf("PODGENTS_DAEMON_DESKTOP: %w", err)
		}
		cfg.Desktop = parsed
	}
	if cfg.DataDir == "" {
		cfg.DataDir = DefaultDataDir()
	}
	// WorkspaceRoot follows data_dir unless configured explicitly, so changing
	// the data directory does not leave work directories at the old location.
	if cfg.WorkspaceRoot == "" || (!workspaceRootExplicit && os.Getenv("PODGENTS_DAEMON_WORKSPACE_ROOT") == "") {
		cfg.WorkspaceRoot = filepath.Join(cfg.DataDir, "workspaces")
	}
	if cfg.Capacity < 0 {
		return cfg, errors.New("invalid daemon config: capacity must not be negative")
	}
	if cfg.ToolTimeout < 0 {
		return cfg, errors.New("invalid daemon config: tool_timeout must not be negative")
	}
	if cfg.RunTimeout < 0 {
		return cfg, errors.New("invalid daemon config: run_timeout must not be negative")
	}
	if cfg.RunIdleTimeout < 0 {
		return cfg, errors.New("invalid daemon config: run_idle_timeout must not be negative")
	}
	cfg.Update = normalizeUpdate(cfg.Update, os.Getenv)
	if err := cfg.ValidateUpdate(); err != nil {
		return cfg, err
	}
	if _, err := cfg.VirtualDesktop.Normalize(); err != nil {
		return cfg, fmt.Errorf("invalid daemon config: %w", err)
	}
	if len(cfg.LegacyRegistrations) > 0 {
		return cfg, errors.New("invalid daemon config: registrations moved out of YAML; run `podgents-daemon enroll` (stored in data_dir/registrations.json, mode 0600)")
	}
	return cfg, nil
}

// Redacted returns a config summary safe to print (no tokens).
// Workspace registrations and machine credentials are not in the config file;
// see registration.Store.
func (c Config) Redacted() map[string]any {
	return map[string]any{
		"data_dir":         c.DataDir,
		"workspace_root":   c.WorkspaceRoot,
		"capacity":         c.Capacity,
		"heartbeat":        c.Heartbeat.String(),
		"tool_timeout":     c.ToolTimeout.String(),
		"run_timeout":      c.RunTimeout.String(),
		"run_idle_timeout": c.RunIdleTimeout.String(),
	}
}
