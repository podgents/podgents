package service

import (
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// renderManaged renders the managed unit (Linux systemd / macOS launchd).
//
// It differs from a regular unit only in entry point and restart semantics:
//   - ExecStart points at `daemon service-run`: it reads the version selector
//     in data_dir, falls back to the previous version if needed, then execs
//     into the selected binary;
//   - Type=notify + TimeoutStartSec: the new version must register within the
//     timeout and have its heartbeat acknowledged by the control plane,
//     otherwise it counts as not ready and the selector rolls back after 3
//     accumulated failures;
//   - Restart=always: an upgrade exits after writing the selector, so the
//     service manager must start the launcher instead of relying on root
//     running systemctl restart (non-root service accounts lack that permission).
//
// No StartLimitBurst: a bad version should be rolled back, not left as a failed unit.
func (m *Manager) renderManaged() (string, error) {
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
	if m.GOOS == "darwin" {
		// launchd rejects empty program arguments: omit this pair when there is
		// no explicit --config, otherwise the plist contains <string></string>
		// and bootstrap fails outright.
		configArgs := ""
		if strings.TrimSpace(m.ConfigPath) != "" {
			configArgs = "\n    <string>--config</string>\n    <string>" + m.ConfigPath + "</string>"
		}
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
    <string>service-run</string>
    <string>--data-dir</string>
    <string>%s</string>%s
  </array>
  <key>RunAtLoad</key>
  <true/>
  <key>KeepAlive</key>
  <true/>
  <key>ThrottleInterval</key>
  <integer>5</integer>
</dict>
</plist>
`, Label, binary, dataDir, configArgs), nil
	}
	if m.Scope == "user" {
		return fmt.Sprintf(`[Unit]
Description=PodGents managed daemon
Documentation=https://github.com/podgents/podgents
After=network-online.target
Wants=network-online.target
# The version selector handles rollback; no start limit here, otherwise a bad version just stops the unit.
StartLimitIntervalSec=0

[Service]
Type=notify
NotifyAccess=main
TimeoutStartSec=120
ExecStart=%s daemon service-run --data-dir %s%s
Environment=HOME=%%h
Environment=PATH=%%h/.local/bin:/usr/local/bin:/usr/bin:/bin
Restart=always
RestartSec=5s
LimitNOFILE=65536
NoNewPrivileges=true
PrivateTmp=true

[Install]
WantedBy=default.target
`, binary, dataDir, configLine), nil
	}
	return fmt.Sprintf(`[Unit]
Description=PodGents managed daemon
Documentation=https://github.com/podgents/podgents
After=network-online.target
Wants=network-online.target
# The version selector handles rollback; no start limit here, otherwise a bad version just stops the unit.
StartLimitIntervalSec=0

[Service]
Type=notify
NotifyAccess=main
TimeoutStartSec=120
User=%s
Group=%s
ExecStart=%s daemon service-run --data-dir %s%s
Restart=always
RestartSec=5s
LimitNOFILE=65536
NoNewPrivileges=true
PrivateTmp=true
ProtectSystem=strict
ProtectHome=true
ReadWritePaths=%s

[Install]
WantedBy=multi-user.target
`, m.ServiceUser, m.ServiceUser, binary, dataDir, configLine, dataDir), nil
}

// ChownToServiceUser hands the managed directory to the service account.
//
// A system install creates data_dir/bin as root, so those files are owned by
// root by default. The daemon runs as the service account, and without this
// the first selector write fails with permission denied, so managed upgrades
// never take effect.
func (m *Manager) ChownToServiceUser(root string) error {
	if runtime.GOOS != "linux" || os.Geteuid() != 0 {
		return nil
	}
	account, err := user.Lookup(m.ServiceUser)
	if err != nil {
		return fmt.Errorf("lookup service user %s: %w", m.ServiceUser, err)
	}
	uid, err := strconv.Atoi(account.Uid)
	if err != nil {
		return err
	}
	gid, err := strconv.Atoi(account.Gid)
	if err != nil {
		return err
	}
	return filepath.Walk(root, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		return os.Lchown(path, uid, gid)
	})
}

// renderManagedInfra renders the managed privileged executor unit.
//
// It differs from a regular infra unit only in entry point and restart
// semantics: the entry point is the version selector (`service-run --role
// infra`), which reads state.infra.json and execs into the current version;
// Type=notify lets "started but not ready" time out and roll back;
// Restart=always makes "exit after writing the selector" equivalent to a
// restart, since otherwise a root unit under on-failure stops on exit code 0
// and the machine stops claiming infrastructure steps entirely.
func (m *Manager) renderManagedInfra() (string, error) {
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
# The version selector handles rollback; no start limit, so a bad version is replaced instead of staying failed.
StartLimitIntervalSec=0

[Service]
Type=notify
NotifyAccess=main
TimeoutStartSec=120
# Runs only fixed infrastructure steps (precheck/install/init/join/ingress check/destroy).
# Runs no models, tools or builds; never reads or writes working directories.
User=root
Group=root
ExecStart=%s daemon service-run --role infra --data-dir %s%s
Restart=always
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

// ManagedInfraStatePath returns the version selector path for the privileged executor.
func ManagedInfraStatePath(dataDir string) string {
	return filepath.Join(dataDir, "bin", "state.infra.json")
}
