package service

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// UserUnitName is the Linux user-level main unit name. Users only see `podgents`, with no `-daemon` suffix.
const UserUnitName = "podgents.service"

// UserUnitPath returns the user-level unit path: $XDG_CONFIG_HOME/systemd/user/podgents.service.
//
// The unit belongs to the target user: the installer is the runner, no root is needed, and /etc is not written.
func UserUnitPath(homeDir, configDir string) (string, error) {
	base := strings.TrimSpace(configDir)
	if base == "" {
		if env := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); env != "" {
			base = env
		} else {
			home := strings.TrimSpace(homeDir)
			if home == "" {
				home = strings.TrimSpace(os.Getenv("HOME"))
			}
			if home == "" {
				return "", fmt.Errorf("cannot resolve home directory for the user unit")
			}
			base = filepath.Join(home, ".config")
		}
	}
	return filepath.Join(base, "systemd", "user", UserUnitName), nil
}

// RenderUserUnit renders the Linux user-level unit.
//
// Differences from the system unit:
//   - No User=/Group=: identity is decided by the user manager, so the main daemon is never root;
//   - No ProtectHome=true / ProtectSystem=strict: those would block Claude/Codex/Pi and their
//     login state in the user's HOME, which is the problem being fixed;
//   - Environment is limited to a trusted allowlist (HOME/PATH), and no shell rc is sourced.
func (m *Manager) RenderUserUnit() (string, error) {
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
	if m.Managed {
		return m.renderManaged()
	}
	return fmt.Sprintf(`[Unit]
Description=PodGents managed daemon
Documentation=https://github.com/podgents/podgents
After=network-online.target
Wants=network-online.target
# Three failures within five minutes enter failed so systemctl --user reset-failed can recover it.
StartLimitIntervalSec=300
StartLimitBurst=3

[Service]
Type=simple
ExecStart=%s daemon run --data-dir %s%s
# Environment allowlist: only the login user's trusted HOME/PATH; no shell rc files are read.
Environment=HOME=%%h
Environment=PATH=%%h/.local/bin:/usr/local/bin:/usr/bin:/bin
Restart=on-failure
RestartSec=5s
# The daemon file lock enforces a single instance; this only keeps the unit from starting twice.
LimitNOFILE=65536
NoNewPrivileges=true
PrivateTmp=true

[Install]
WantedBy=default.target
`, binary, dataDir, configLine), nil
}

// InstallUser writes and enables the user-level unit (systemctl --user).
func (m *Manager) InstallUser() (string, error) {
	if m.GOOS != "linux" {
		return "", fmt.Errorf("user unit is only supported on linux (current: %s)", m.GOOS)
	}
	path, err := m.UserPath()
	if err != nil {
		return "", err
	}
	content, err := m.RenderUserUnit()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", fmt.Errorf("create user unit dir: %w", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return "", fmt.Errorf("write user unit %s: %w", path, err)
	}
	if output, err := m.systemctlUser("daemon-reload"); err != nil {
		return path, fmt.Errorf("systemctl --user daemon-reload: %w (%s)", err, strings.TrimSpace(output))
	}
	if output, err := m.systemctlUser("enable", "--now", UserUnitName); err != nil {
		return path, fmt.Errorf("systemctl --user enable --now %s: %w (%s)", UserUnitName, err, strings.TrimSpace(output))
	}
	// When the unit is already running, enable --now does not restart the process: after an upgrade replaces
	// the binary, restart must be explicit, otherwise the install script sees running=true (the old process)
	// and mistakes the old version for the new one.
	if output, err := m.systemctlUser("restart", UserUnitName); err != nil {
		return path, fmt.Errorf("systemctl --user restart %s after update: %w (%s)", UserUnitName, err, strings.TrimSpace(output))
	}
	return path, nil
}

// UninstallUser stops and removes the user-level unit.
func (m *Manager) UninstallUser() error {
	path, err := m.UserPath()
	if err != nil {
		return err
	}
	if _, err := m.systemctlUser("disable", "--now", UserUnitName); err != nil {
		_ = err // continue removing files even when not enabled
	}
	if _, err := m.systemctlUser("daemon-reload"); err != nil {
		_ = err
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove user unit: %w", err)
	}
	return nil
}

// systemctlUser runs systemctl --user as the current user.
//
// Install scripts often run without a login session (ssh command, CI, `curl | sh`); in that case
// missing XDG_RUNTIME_DIR/D-Bus addresses make systemctl --user fail outright. Defaults are filled
// from the uid, injected only when the variables are genuinely missing, never overriding the user's environment.
func (m *Manager) systemctlUser(args ...string) (string, error) {
	env := make([]string, 0, 2)
	if strings.TrimSpace(os.Getenv("XDG_RUNTIME_DIR")) == "" {
		env = append(env, fmt.Sprintf("XDG_RUNTIME_DIR=/run/user/%d", os.Getuid()))
	}
	// Inject only when the session bus actually exists; on images without dbus-user-session,
	// pointing at a nonexistent socket makes some operations fail.
	if strings.TrimSpace(os.Getenv("DBUS_SESSION_BUS_ADDRESS")) == "" {
		bus := fmt.Sprintf("/run/user/%d/bus", os.Getuid())
		if _, err := os.Stat(bus); err == nil {
			env = append(env, "DBUS_SESSION_BUS_ADDRESS=unix:path="+bus)
		}
	}
	return m.runWithEnv(env, "systemctl", append([]string{"--user"}, args...)...)
}

// systemctlUserActive reports whether the user unit is active.
func (m *Manager) systemctlUserActive(unit string) (string, bool) {
	output, err := m.systemctlUser("is-active", unit)
	state := strings.TrimSpace(output)
	return state, err == nil && state == "active"
}

// LingerState returns the target user's linger state: enabled / disabled / unavailable.
//
// A missing loginctl or a failed call is always treated as unavailable: callers must fail closed
// and not assume the service can outlive the session just because the check found nothing.
func (m *Manager) LingerState(user string) string {
	if m.GOOS != "linux" {
		return "unavailable"
	}
	user = strings.TrimSpace(user)
	if user == "" {
		return "unavailable"
	}
	output, err := m.Run("loginctl", "show-user", user, "-p", "Linger", "--value")
	if err != nil {
		return "unavailable"
	}
	switch strings.TrimSpace(output) {
	case "yes", "true":
		return "enabled"
	case "no", "false":
		return "disabled"
	default:
		return "unavailable"
	}
}

// EnableLinger tries to enable linger for the target user and returns the re-checked state.
//
// Only the re-checked result counts; the `enable-linger` exit code is not proof of success.
func (m *Manager) EnableLinger(user string) string {
	if m.GOOS != "linux" {
		return "unavailable"
	}
	if _, err := m.Run("loginctl", "enable-linger", strings.TrimSpace(user)); err != nil {
		// Re-check anyway: it may already have taken effect under concurrency or permissive policy.
		return m.LingerState(user)
	}
	return m.LingerState(user)
}

// PatchSystemUnit replaces only the ExecStart line of an existing system unit and keeps the rest.
//
// The default for a system install is to keep the identity/data dir/hardening and update only the binary and command:
//   - Keep existing User=/Group=/Protect*= lines and do not upgrade the security policy along the way;
//   - Keep existing arguments (--data-dir/--config/...), changing only the binary to the new root path
//     and normalizing the old `run` syntax to `daemon run`;
//   - Return an error when no ExecStart is found (no guessing, no rewriting the whole unit).
func PatchSystemUnit(content, binaryPath, dataDir, configPath string) (string, error) {
	binary := strings.TrimSpace(binaryPath)
	if binary == "" {
		return "", fmt.Errorf("patch system unit: binary path is required")
	}
	lines := strings.Split(content, "\n")
	found := false
	for index, line := range lines {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "ExecStart=") {
			continue
		}
		fields := strings.Fields(strings.TrimPrefix(trimmed, "ExecStart="))
		if len(fields) == 0 {
			return "", fmt.Errorf("patch system unit: empty ExecStart")
		}
		args := fields[1:]
		switch {
		case len(args) > 0 && args[0] == "daemon":
			// Already the new syntax: replace the binary only.
		case len(args) > 0 && args[0] == "run":
			// Old main daemon syntax: run … -> daemon run …
			args = append([]string{"daemon"}, args...)
		case len(args) > 0 && args[0] == "infra":
			// Old privileged executor syntax: infra run … -> daemon infra run …
			// Must not fall through to default, which would produce daemon run infra run ….
			args = append([]string{"daemon"}, args...)
		default:
			args = append([]string{"daemon", "run"}, args...)
		}
		args = withDataDir(args, dataDir, configPath)
		lines[index] = "ExecStart=" + strings.Join(append([]string{binary}, args...), " ")
		found = true
		break
	}
	if !found {
		return "", fmt.Errorf("patch system unit: no ExecStart line; refusing to rewrite the unit blindly")
	}
	return strings.Join(lines, "\n"), nil
}

// withDataDir ensures ExecStart carries --data-dir and any existing --config:
// existing arguments are kept as-is and the default data dir is added only when missing.
func withDataDir(args []string, dataDir, configPath string) []string {
	hasDataDir, hasConfig := false, false
	for index, arg := range args {
		if arg == "--data-dir" || strings.HasPrefix(arg, "--data-dir=") {
			hasDataDir = true
			if !strings.HasPrefix(arg, "--data-dir=") && index+1 < len(args) {
				dataDir = args[index+1]
			}
		}
		if arg == "--config" || strings.HasPrefix(arg, "--config=") {
			hasConfig = true
		}
	}
	result := append([]string(nil), args...)
	if !hasDataDir && strings.TrimSpace(dataDir) != "" {
		result = append(result, "--data-dir", dataDir)
	}
	if !hasConfig && strings.TrimSpace(configPath) != "" {
		result = append(result, "--config", configPath)
	}
	return result
}

// IsPodGentsUnit reports whether the unit content belongs to this product (so only provably owned files are touched).
//
// The main daemon and the privileged executor each have a fixed Description. Both must be recognized, otherwise
// a system install upgrade misses the infra unit, which then fails on its next restart after the binary is renamed.
func IsPodGentsUnit(content string) bool {
	return strings.Contains(content, "PodGents managed daemon") ||
		strings.Contains(content, "PodGents privileged infrastructure executor")
}

// ExecDataDir parses --data-dir from an existing system unit's ExecStart; returns empty when missing.
//
// The install script uses it to keep the original data dir instead of guessing a path under $HOME and creating a second registry.
func ExecDataDir(content string) string {
	for _, line := range strings.Split(content, "\n") {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "ExecStart=") {
			continue
		}
		fields := strings.Fields(strings.TrimPrefix(trimmed, "ExecStart="))
		for index, field := range fields {
			if field == "--data-dir" && index+1 < len(fields) {
				return fields[index+1]
			}
			if strings.HasPrefix(field, "--data-dir=") {
				return strings.TrimPrefix(field, "--data-dir=")
			}
		}
		return ""
	}
	return ""
}

// ExecBinary parses the absolute binary path from an existing system unit's ExecStart; returns empty when missing.
func ExecBinary(content string) string {
	for _, line := range strings.Split(content, "\n") {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "ExecStart=") {
			continue
		}
		fields := strings.Fields(strings.TrimPrefix(trimmed, "ExecStart="))
		if len(fields) > 0 {
			return fields[0]
		}
		return ""
	}
	return ""
}

// ExecConfig parses --config from an existing system unit's ExecStart; returns empty when missing.
func ExecConfig(content string) string {
	for _, line := range strings.Split(content, "\n") {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "ExecStart=") {
			continue
		}
		fields := strings.Fields(strings.TrimPrefix(trimmed, "ExecStart="))
		for index, field := range fields {
			if field == "--config" && index+1 < len(fields) {
				return fields[index+1]
			}
			if strings.HasPrefix(field, "--config=") {
				return strings.TrimPrefix(field, "--config=")
			}
		}
		return ""
	}
	return ""
}
