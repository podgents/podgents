// Package service generates and installs the Daemon's system service definitions.
//
// Boundaries:
//   - Only one managed Daemon runs; a file lock enforces single-instance and the system layer adds no second rule.
//   - Linux uses a dedicated account and data dir; macOS uses the current user's LaunchAgent.
//   - Windows registers an SCM service running as LocalSystem; install/uninstall use the service manager.
//   - Install/uninstall return real command results; without permissions they report an actionable reason, never fake success.
package service

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Label is the macOS LaunchAgent identifier.
const Label = "ai.podgents.daemon"

// UnitName is the Linux systemd unit name.
const UnitName = "podgents-daemon.service"

// WindowsServiceName is the Windows Service Control Manager service name.
const WindowsServiceName = "PodGentsDaemon"

// InfraUnitName is the Linux privileged infrastructure executor unit name.
//
// It is installed only when an admin explicitly runs `service install --infra-executor`: the main
// Daemon keeps running tools/builds as the dedicated account, while the privileged unit runs only
// fixed cluster install/verify/destroy steps as root.
const InfraUnitName = "podgents-daemon-infra.service"

// InfraMarkerFile marks that the privileged executor unit is installed on this host (in the data dir).
// Once the main Daemon reads it, it stops claiming infrastructure steps, so one machine's credentials
// are not raced by two executors.
const InfraMarkerFile = "infra-executor.json"

// Options holds service definition parameters.
type Options struct {
	GOOS       string
	BinaryPath string
	DataDir    string
	ConfigPath string
	// ServiceUser is the Linux service account; defaults to podgents.
	ServiceUser string
	// HomeDir is used for the macOS LaunchAgent and Linux user unit paths; empty means the current user.
	HomeDir string
	// ConfigDir overrides the XDG config dir for the Linux user unit (default $XDG_CONFIG_HOME or ~/.config).
	ConfigDir string
	// Scope is the Linux service scope: user (new install default), system (existing system install), empty means user.
	Scope string
	// LoginUser is the linger target user; empty means the current user.
	LoginUser string
	// Run executes system commands; injectable for tests.
	Run func(name string, args ...string) (string, error)
	// RunEnv executes a command with extra env vars (systemctl --user needs XDG_RUNTIME_DIR/D-Bus address);
	// nil falls back to Run.
	RunEnv func(env []string, name string, args ...string) (string, error)
	// Managed means the unit is managed by a version selector (`daemon service-run`): upgrades only
	// change the selector in data_dir, no root unit edit. Unmanaged upgrades require rerunning the install script.
	Managed bool
}

// Manager manages one platform's service definitions.
type Manager struct {
	Options
}

// New constructs a service manager.
func New(options Options) *Manager {
	if options.GOOS == "" {
		options.GOOS = runtime.GOOS
	}
	if options.ServiceUser == "" {
		options.ServiceUser = "podgents"
	}
	if options.RunEnv == nil {
		options.RunEnv = func(env []string, name string, args ...string) (string, error) {
			command := exec.Command(name, args...)
			if len(env) > 0 {
				command.Env = append(os.Environ(), env...)
			}
			output, err := command.CombinedOutput()
			return string(output), err
		}
	}
	if options.Run == nil {
		options.Run = func(name string, args ...string) (string, error) {
			command := exec.Command(name, args...)
			output, err := command.CombinedOutput()
			return string(output), err
		}
	}
	if options.Scope == "" {
		// Preserve system-scope semantics for existing callers; new installs pass user explicitly from daemoncli.
		options.Scope = "system"
	}
	if options.LoginUser == "" {
		options.LoginUser = currentUserName()
	}
	return &Manager{Options: options}
}

// runWithEnv executes a command with extra environment variables.
func (m *Manager) runWithEnv(env []string, name string, args ...string) (string, error) {
	if m.RunEnv == nil {
		return m.Run(name, args...)
	}
	return m.RunEnv(env, name, args...)
}

func currentUserName() string {
	current, err := user.Current()
	if err != nil || current.Username == "" {
		return ""
	}
	return current.Username
}

// UserPath returns the Linux user unit path.
func (m *Manager) UserPath() (string, error) {
	if m.GOOS != "linux" {
		return "", fmt.Errorf("user unit is only supported on linux (current: %s)", m.GOOS)
	}
	return UserUnitPath(m.HomeDir, m.ConfigDir)
}

// Path returns the service definition file path.
func (m *Manager) Path() (string, error) {
	switch m.GOOS {
	case "linux":
		return filepath.Join("/etc/systemd/system", UnitName), nil
	case "darwin":
		home := m.HomeDir
		if home == "" {
			current, err := user.Current()
			if err != nil || current.HomeDir == "" {
				return "", fmt.Errorf("resolve home directory: %w", err)
			}
			home = current.HomeDir
		}
		return filepath.Join(home, "Library", "LaunchAgents", Label+".plist"), nil
	case "windows":
		return "", fmt.Errorf("Windows services have no definition file; the Service Control Manager holds the configuration")
	default:
		return "", fmt.Errorf("service management is not supported on %s (supported: linux, darwin, windows)", m.GOOS)
	}
}

// Render returns the service definition content.
func (m *Manager) Render() (string, error) {
	binary := strings.TrimSpace(m.BinaryPath)
	if binary == "" {
		return "", fmt.Errorf("service install requires --binary")
	}
	dataDir := strings.TrimSpace(m.DataDir)
	if dataDir == "" {
		return "", fmt.Errorf("service install requires --data-dir")
	}
	if m.Managed {
		return m.renderManaged()
	}
	switch m.GOOS {
	case "linux":
		configLine := ""
		if strings.TrimSpace(m.ConfigPath) != "" {
			configLine = " --config " + m.ConfigPath
		}
		return fmt.Sprintf(`[Unit]
Description=PodGents managed daemon
Documentation=https://github.com/podgents/podgents
After=network-online.target
Wants=network-online.target
# Do not restart forever when startup keeps failing (for example a log path taken by a file):
# three failures within five minutes enter failed; fix it and reset-failed before starting again.
StartLimitIntervalSec=300
StartLimitBurst=3

[Service]
Type=simple
User=%s
Group=%s
ExecStart=%s daemon run --data-dir %s%s
Restart=on-failure
RestartSec=5s
# The daemon file lock enforces a single instance; this only keeps the unit from starting twice.
LimitNOFILE=65536
NoNewPrivileges=true
PrivateTmp=true
ProtectSystem=strict
ProtectHome=true
ReadWritePaths=%s

[Install]
WantedBy=multi-user.target
`, m.ServiceUser, m.ServiceUser, binary, dataDir, configLine, dataDir), nil
	case "darwin":
		return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>%s</string>
  <key>ProgramArguments</key>
  <array>
    <string>%s</string>
    <string>daemon</string>
    <string>run</string>
    <string>--data-dir</string>
    <string>%s</string>
  </array>
  <key>RunAtLoad</key>
  <true/>
  <key>KeepAlive</key>
  <dict>
    <key>SuccessfulExit</key>
    <false/>
  </dict>
  <key>ProcessType</key>
  <string>Background</string>
  <key>StandardOutPath</key>
  <string>%s</string>
  <key>StandardErrorPath</key>
  <string>%s</string>
</dict>
</plist>
`, Label, binary, dataDir, filepath.Join(dataDir, "daemon.out.log"), filepath.Join(dataDir, "daemon.err.log")), nil
	case "windows":
		return "", fmt.Errorf("Windows services are registered directly with the Service Control Manager; no unit file is rendered")
	default:
		return "", fmt.Errorf("service management is not supported on %s", m.GOOS)
	}
}

// Install writes and loads the service definition. Returns the definition path and real command output.
// On Windows it returns the service name instead: the SCM stores the definition.
func (m *Manager) Install() (string, error) {
	if m.GOOS == "windows" {
		return windowsInstall(m.Options)
	}
	path, err := m.Path()
	if err != nil {
		return "", err
	}
	content, err := m.Render()
	if err != nil {
		return "", err
	}
	// Existing system install: replace only ExecStart, keeping User=/Group=/hardening/args (incl. --config).
	// Rewriting the whole unit would silently change identity and security policy, which this design avoids.
	if m.GOOS == "linux" && m.Scope == "system" {
		if existing, readErr := os.ReadFile(path); readErr == nil && strings.Contains(string(existing), "PodGents managed daemon") {
			patched, patchErr := PatchSystemUnit(string(existing), m.BinaryPath, m.DataDir, m.ConfigPath)
			if patchErr != nil {
				return "", patchErr
			}
			backup := fmt.Sprintf("%s.bak.%d", path, time.Now().Unix())
			if writeErr := os.WriteFile(backup, existing, 0o644); writeErr != nil {
				return "", fmt.Errorf("backup existing unit: %w", writeErr)
			}
			content = patched
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", fmt.Errorf("create service dir: %w", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return "", fmt.Errorf("write service definition %s: %w (Linux 需要 root，请用 sudo 运行)", path, err)
	}
	// WriteFile does not change permissions of existing files: a leftover 0600 from an old install
	// makes launchd load flaky, so normalize explicitly (0644 for both macOS LaunchAgent and Linux unit).
	if err := os.Chmod(path, 0o644); err != nil {
		return "", fmt.Errorf("chmod service definition %s: %w", path, err)
	}
	// System install upgrades must also normalize the privileged executor unit: its ExecStart uses
	// the old `infra run` syntax, so after the binary switches to the unified entry it would fail on
	// next restart while the marker still keeps the main Daemon off infra steps -> silent cluster
	// install/destroy failure.
	if m.GOOS == "linux" && m.Scope == "system" {
		if err := m.patchExistingInfraUnit(); err != nil {
			return path, err
		}
	}
	switch m.GOOS {
	case "linux":
		if _, err := m.Run("systemctl", "daemon-reload"); err != nil {
			return path, fmt.Errorf("systemctl daemon-reload: %w", err)
		}
		if _, err := m.Run("systemctl", "enable", "--now", UnitName); err != nil {
			return path, fmt.Errorf("systemctl enable --now %s: %w", UnitName, err)
		}
		// On upgrade the binary is replaced, but enable --now does not reload a running unit;
		// without an explicit restart we'd report success while the old version still runs.
		if _, err := m.Run("systemctl", "restart", UnitName); err != nil {
			return path, fmt.Errorf("systemctl restart %s after update: %w", UnitName, err)
		}
	case "darwin":
		domain := fmt.Sprintf("gui/%d", os.Getuid())
		if err := m.bootstrapLaunchAgent(domain, path); err != nil {
			return path, err
		}
	}
	return path, nil
}

// Uninstall unloads and removes the service definition.
// InfraPath returns the privileged executor unit path.
func (m *Manager) InfraPath() (string, error) {
	if m.GOOS != "linux" {
		return "", fmt.Errorf("privileged infra executor is only supported on linux (current: %s)", m.GOOS)
	}
	return filepath.Join("/etc/systemd/system", InfraUnitName), nil
}

// RenderInfra returns the privileged infrastructure executor unit content.
//
// Boundary: runs only the fixed step set from daemon/internal/infraexec, loads no tools/builds/run
// scheduling, and touches no working dirs or model credentials; protections follow k3s's real write
// paths, while cgroup and kernel params via /proc and /sys bypass these mount points.
func (m *Manager) RenderInfra() (string, error) {
	if m.Managed {
		return m.renderManagedInfra()
	}
	binary := strings.TrimSpace(m.BinaryPath)
	if binary == "" {
		return "", fmt.Errorf("service install requires --binary")
	}
	dataDir := strings.TrimSpace(m.DataDir)
	if dataDir == "" {
		return "", fmt.Errorf("service install requires --data-dir")
	}
	configLine := ""
	if strings.TrimSpace(m.ConfigPath) != "" {
		configLine = " --config " + m.ConfigPath
	}
	return fmt.Sprintf(`[Unit]
Description=PodGents privileged infrastructure executor
Documentation=https://github.com/podgents/podgents
After=network-online.target
Wants=network-online.target
# Install/uninstall are explicit actions; failures never restart forever.
StartLimitIntervalSec=300
StartLimitBurst=3

[Service]
Type=simple
# Runs only fixed infrastructure steps (precheck/install/init/join/ingress check/destroy).
# Runs no models, tools or builds; never reads or writes working directories.
User=root
Group=root
ExecStart=%s daemon infra run --data-dir %s%s
Restart=on-failure
RestartSec=5s
LimitNOFILE=65536
# k3s runs directly as root and needs no setuid escalation.
NoNewPrivileges=true
# Do not enable PrivateTmp/ProtectHome/ProtectSystem or other private mount namespaces:
# k3s manages kubelet volumes and cgroups in the host mount view; a private namespace hides
# that view, leaves mounts behind on destroy and cannot remove directories (reproduced by E2E).
# The fixed step set, not a mount sandbox, constrains root.
# Do not use ProtectSystem=strict: E2E shows k3s writing /usr/local/bin, /etc/systemd/system,
# /var/lib/{rancher,cni,kubelet}, /opt/cni and cgroups; under strict, cleaning /var/lib/kubelet
# (leftover tmpfs mounts) turns read-only and fails silently, so the machine cannot be rebuilt.
# Keep full root filesystem access; the fixed step set and install marker enforce the boundary.

[Install]
WantedBy=multi-user.target
`, binary, dataDir, configLine), nil
}

// InfraMarkerPath returns the privileged executor marker path.
func InfraMarkerPath(dataDir string) string { return filepath.Join(dataDir, InfraMarkerFile) }

// InfraExecutorInstalled reports whether this host has the privileged executor unit installed.
func InfraExecutorInstalled(dataDir string) bool {
	_, err := os.Stat(InfraMarkerPath(dataDir))
	return err == nil
}

// EnsureServicePaths ensures the dedicated account and data dir exist with correct ownership on Linux (idempotent).
// Call only when installing the system service as root; repeated runs do not overwrite existing data.
func (m *Manager) EnsureServicePaths() error {
	if m.GOOS != "linux" {
		return nil
	}
	dataDir := strings.TrimSpace(m.DataDir)
	if dataDir == "" {
		return fmt.Errorf("service install requires --data-dir")
	}
	if _, err := m.Run("id", "-u", m.ServiceUser); err != nil {
		if output, err := m.Run("useradd", "--system", "--user-group", "--home-dir", dataDir,
			"--shell", "/usr/sbin/nologin", m.ServiceUser); err != nil {
			return fmt.Errorf("create system account %s: %w (%s)", m.ServiceUser, err, strings.TrimSpace(output))
		}
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return fmt.Errorf("create data dir %s: %w", dataDir, err)
	}
	if err := os.Chmod(dataDir, 0o700); err != nil {
		return fmt.Errorf("chmod data dir %s: %w", dataDir, err)
	}
	if output, err := m.Run("chown", m.ServiceUser+":"+m.ServiceUser, dataDir); err != nil {
		return fmt.Errorf("chown data dir %s: %w (%s)", dataDir, err, strings.TrimSpace(output))
	}
	return nil
}

// InstallInfra installs and starts the privileged executor unit and writes the marker so the main Daemon yields infrastructure steps.
func (m *Manager) InstallInfra() (string, error) {
	if m.GOOS != "linux" {
		return "", fmt.Errorf("privileged infra executor is only supported on linux (current: %s)", m.GOOS)
	}
	if os.Geteuid() != 0 {
		return "", fmt.Errorf("installing the privileged infra executor requires root: " +
			"run `sudo podgents-daemon service install --infra-executor`")
	}
	path, err := m.InfraPath()
	if err != nil {
		return "", err
	}
	content, err := m.RenderInfra()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", fmt.Errorf("create service dir: %w", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return "", fmt.Errorf("write service definition %s: %w", path, err)
	}
	// WriteFile does not change permissions of existing files: a leftover 0600 from an old install makes launchd load flaky.
	if err := os.Chmod(path, 0o644); err != nil {
		return "", fmt.Errorf("chmod service definition %s: %w", path, err)
	}
	if output, err := m.Run("systemctl", "daemon-reload"); err != nil {
		return path, fmt.Errorf("systemctl daemon-reload: %w (%s)", err, strings.TrimSpace(output))
	}
	if output, err := m.Run("systemctl", "enable", "--now", InfraUnitName); err != nil {
		return path, fmt.Errorf("systemctl enable --now %s: %w (%s)", InfraUnitName, err, strings.TrimSpace(output))
	}
	// If already installed, enable --now does not reload new unit content (e.g. security option changes), so restart explicitly.
	if _, err := m.Run("systemctl", "restart", InfraUnitName); err != nil {
		return path, fmt.Errorf("systemctl restart %s after update: %w", InfraUnitName, err)
	}
	marker := map[string]any{"installed": true, "unit": InfraUnitName, "installed_at": time.Now().UTC().Format(time.RFC3339)}
	payload, err := json.Marshal(marker)
	if err != nil {
		return path, err
	}
	// 0644: the main Daemon runs as the dedicated account and only reads whether it is installed; the marker holds no secrets.
	if err := os.MkdirAll(m.DataDir, 0o700); err != nil {
		return path, fmt.Errorf("create data dir: %w", err)
	}
	if err := os.WriteFile(InfraMarkerPath(m.DataDir), payload, 0o644); err != nil {
		return path, fmt.Errorf("write infra executor marker: %w", err)
	}
	// Make a running main Daemon reload and yield infrastructure steps; ignore failure if the main unit is not installed.
	if _, err := m.Run("systemctl", "restart", UnitName); err != nil {
		_ = err
	}
	return path, nil
}

// ClearInfraExecutor removes the privileged executor marker so the main Daemon resumes claiming infrastructure steps.
func (m *Manager) ClearInfraExecutor() error {
	if err := os.Remove(InfraMarkerPath(m.DataDir)); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove infra executor marker: %w", err)
	}
	return nil
}

// UninstallInfra stops and removes the privileged executor unit (no-op if absent) and restores the main Daemon's claiming.
func (m *Manager) UninstallInfra() error {
	if m.GOOS != "linux" {
		return nil
	}
	path, err := m.InfraPath()
	if err != nil {
		return err
	}
	if _, err := m.Run("systemctl", "disable", "--now", InfraUnitName); err != nil {
		_ = err
	}
	if _, err := m.Run("systemctl", "daemon-reload"); err != nil {
		_ = err
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove service definition %s: %w", path, err)
	}
	if err := m.ClearInfraExecutor(); err != nil {
		return err
	}
	if _, err := m.Run("systemctl", "restart", UnitName); err != nil {
		_ = err
	}
	return nil
}

func (m *Manager) Uninstall() error {
	if m.GOOS == "windows" {
		return windowsUninstall()
	}
	if m.GOOS == "linux" && m.Scope == "user" {
		return m.UninstallUser()
	}
	path, err := m.Path()
	if err != nil {
		return err
	}
	switch m.GOOS {
	case "linux":
		// By default also remove the privileged executor unit: a dangling root unit is more dangerous than one less confirmation.
		if err := m.UninstallInfra(); err != nil {
			return err
		}
		if _, err := m.Run("systemctl", "disable", "--now", UnitName); err != nil {
			// Continue removing files even if the unit was not enabled.
			_ = err
		}
		if _, err := m.Run("systemctl", "daemon-reload"); err != nil {
			_ = err
		}
	case "darwin":
		target := fmt.Sprintf("gui/%d", os.Getuid())
		if _, err := m.Run("launchctl", "bootout", target+"/"+Label); err != nil {
			_ = err
		}
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove service definition: %w", err)
	}
	return nil
}

// Status returns whether the service definition exists and its load state.
func (m *Manager) Status() (map[string]any, error) {
	if m.GOOS == "windows" {
		return windowsStatus()
	}
	if m.GOOS == "linux" && m.Scope == "user" {
		return m.statusUser()
	}
	path, err := m.Path()
	if err != nil {
		return nil, err
	}
	result := map[string]any{"platform": m.GOOS, "path": path, "scope": "system"}
	info, statErr := os.Stat(path)
	result["installed"] = statErr == nil && !info.IsDir()
	switch m.GOOS {
	case "linux":
		output, runErr := m.Run("systemctl", "is-active", UnitName)
		result["active"] = strings.TrimSpace(output) == "active"
		result["state"] = strings.TrimSpace(output)
		if runErr != nil && !result["active"].(bool) {
			result["detail"] = strings.TrimSpace(output)
		}
		infraPath, _ := m.InfraPath()
		info, statErr := os.Stat(infraPath)
		infraOutput, infaRunErr := m.Run("systemctl", "is-active", InfraUnitName)
		infraActive := strings.TrimSpace(infraOutput) == "active"
		infra := map[string]any{
			"path":      infraPath,
			"unit":      InfraUnitName,
			"installed": statErr == nil && info != nil && !info.IsDir(),
			"active":    infraActive,
			"state":     strings.TrimSpace(infraOutput),
		}
		if infaRunErr != nil && !infraActive {
			infra["detail"] = strings.TrimSpace(infraOutput)
		}
		infra["marker"] = InfraExecutorInstalled(m.DataDir)
		result["infra_executor"] = infra
	case "darwin":
		target := fmt.Sprintf("gui/%d/%s", os.Getuid(), Label)
		output, runErr := m.Run("launchctl", "print", target)
		result["active"] = runErr == nil && strings.TrimSpace(output) != ""
		if runErr != nil {
			result["state"] = "not_loaded"
		} else {
			result["state"] = "loaded"
		}
	}
	return result, nil
}

// statusUser reports the user unit and linger state.
//
// linger only reports enabled/disabled/unavailable: callers (install scripts) fail closed on this;
// an "active session" must not be treated as surviving logout.
func (m *Manager) statusUser() (map[string]any, error) {
	path, err := m.UserPath()
	if err != nil {
		return nil, err
	}
	result := map[string]any{"platform": m.GOOS, "path": path, "scope": "user", "unit": UserUnitName}
	info, statErr := os.Stat(path)
	result["installed"] = statErr == nil && info != nil && !info.IsDir()
	state, active := m.systemctlUserActive(UserUnitName)
	result["active"] = active
	result["state"] = state
	result["linger"] = m.LingerState(m.LoginUser)
	result["user_manager"] = userManagerAvailable()
	if systemPath, err := m.Path(); err == nil {
		if info, statErr := os.Stat(systemPath); statErr == nil && info != nil && !info.IsDir() {
			result["system_unit_present"] = true
		}
	}
	return result, nil
}

// userManagerAvailable reports whether the current user has a usable systemd user manager.
func userManagerAvailable() bool {
	if _, err := os.Stat(fmt.Sprintf("/run/user/%d/bus", os.Getuid())); err == nil {
		return true
	}
	return strings.TrimSpace(os.Getenv("XDG_RUNTIME_DIR")) != ""
}

// patchExistingInfraUnit normalizes an existing privileged executor unit.
//
// Only handles files provably ours (fixed Description); does nothing if absent or not ours.
// Backs up before writing and returns an error rather than leaving a half-written definition.
func (m *Manager) patchExistingInfraUnit() error {
	infraPath, err := m.InfraPath()
	if err != nil {
		return nil
	}
	existing, err := os.ReadFile(infraPath)
	if err != nil {
		return nil // no privileged executor installed is a normal state
	}
	if !IsPodGentsUnit(string(existing)) {
		return nil
	}
	// Managed mode changes both entry and restart semantics (service-run / Type=notify / Restart=always);
	// replacing only ExecStart leaves Restart=on-failure, so the unit stops after an exit-0 upgrade.
	if m.Managed {
		managed, err := m.renderManagedInfra()
		if err != nil {
			return fmt.Errorf("render managed infra unit: %w", err)
		}
		if managed == string(existing) {
			return nil
		}
		backup := fmt.Sprintf("%s.bak.%d", infraPath, time.Now().Unix())
		if err := os.WriteFile(backup, existing, 0o644); err != nil {
			return fmt.Errorf("backup infra unit: %w", err)
		}
		if err := os.WriteFile(infraPath, []byte(managed), 0o644); err != nil {
			return fmt.Errorf("write infra unit %s: %w", infraPath, err)
		}
		return nil
	}
	patched, err := PatchSystemUnit(string(existing), m.BinaryPath, m.DataDir, m.ConfigPath)
	if err != nil {
		return fmt.Errorf("patch infra unit %s: %w", infraPath, err)
	}
	if patched == string(existing) {
		return nil
	}
	backup := fmt.Sprintf("%s.bak.%d", infraPath, time.Now().Unix())
	if err := os.WriteFile(backup, existing, 0o644); err != nil {
		return fmt.Errorf("backup infra unit: %w", err)
	}
	if err := os.WriteFile(infraPath, []byte(patched), 0o644); err != nil {
		return fmt.Errorf("write infra unit %s: %w", infraPath, err)
	}
	return nil
}

// RunningVersion reads the running version reported by the privileged executor.
//
// The main Daemon and root executor are two units sharing one versions dir, so upgrade consistency
// must be observable; otherwise "main upgraded, infra still old" mismatches go silent.
func RunningVersion(dataDir string) string {
	if strings.TrimSpace(dataDir) == "" {
		return ""
	}
	data, err := os.ReadFile(filepath.Join(dataDir, "infra", "version"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

// RecordRunningVersion is called by the privileged executor after startup to write its version.
func RecordRunningVersion(dataDir, version string) error {
	if strings.TrimSpace(dataDir) == "" || strings.TrimSpace(version) == "" {
		return nil
	}
	dir := filepath.Join(dataDir, "infra")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	path := filepath.Join(dir, "version")
	temp := path + ".tmp"
	if err := os.WriteFile(temp, []byte(strings.TrimSpace(version)), 0o600); err != nil {
		return err
	}
	return os.Rename(temp, path)
}

// bootstrapLaunchAgent installs the LaunchAgent into the current login session.
//
// launchctl bootstrap returns EIO ("Input/output error") in two hard-to-distinguish cases:
//  1. the old job is still being unloaded (bootout is async), so bootstrap hits the leftover job;
//  2. the job is already loaded, so a second bootstrap necessarily fails.
//
// The install script treats such a step-5 failure as fatal, so one leftover fails the whole install.
// Handle the cases separately: bootout and give launchd a moment; if bootstrap fails but the job is
// actually running, treat it as installed and kickstart -k; otherwise surface the original output.
func (m *Manager) bootstrapLaunchAgent(domain, path string) error {
	label := domain + "/" + Label
	if _, err := m.Run("launchctl", "bootout", label); err != nil {
		// bootout failing when not loaded is normal.
		_ = err
	}
	// Unload is async: bootstrapping immediately collides with the leftover job (shows as EIO in real installs).
	time.Sleep(500 * time.Millisecond)
	if output, err := m.Run("launchctl", "bootstrap", domain, path); err == nil {
		return nil
	} else if m.launchAgentLoaded(domain) {
		// Already loaded: just restart to the latest config; don't report "already running" as an install failure.
		if _, kickErr := m.Run("launchctl", "kickstart", "-k", label); kickErr != nil {
			return fmt.Errorf("launchctl kickstart %s: %w (bootstrap said: %s)", label, kickErr, strings.TrimSpace(output))
		}
		return nil
	} else {
		return fmt.Errorf("launchctl bootstrap %s: %w (%s)", domain, err, strings.TrimSpace(output))
	}
}

// launchAgentLoaded reports whether the current user domain already has our job.
func (m *Manager) launchAgentLoaded(domain string) bool {
	if output, err := m.Run("launchctl", "print", domain+"/"+Label); err == nil {
		return strings.Contains(output, "ai.podgents.daemon")
	}
	return false
}
