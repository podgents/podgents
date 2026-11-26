package service

import (
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/podgents/podgents/daemon/internal/lifecycle"
)

// SystemUnitPath returns the Linux system-level unit path.
func SystemUnitPath() string {
	return filepath.Join("/etc/systemd/system", UnitName)
}

// MigrateSystemToUser migrates an existing system install (system unit + service account data dir) to the target user.
//
// Boundaries (reviewed safety invariants):
//   - Act only when all preconditions hold; any unmet precondition fails the whole migration, no partial work.
//   - Migration scope: stop the system unit, chown the data dir to the target user, write and enable the user unit.
//   - Rollback lives in the same function: chown back to the service account, re-enable the system unit.
//   - Never copy tool credentials, delete data, or touch other units in /etc.
func (m *Manager) MigrateSystemToUser(targetUser, dataDir string) error {
	if m.GOOS != "linux" {
		return fmt.Errorf("identity migration is only supported on linux (current: %s)", m.GOOS)
	}
	if os.Geteuid() != 0 {
		return fmt.Errorf("identity migration requires root: run `sudo podgents ... service install --migrate-to-user`")
	}
	target, err := user.Lookup(strings.TrimSpace(targetUser))
	if err != nil {
		return fmt.Errorf("target user %q: %w", targetUser, err)
	}
	dataDir = strings.TrimSpace(dataDir)
	if dataDir == "" {
		dataDir = "/var/lib/podgents"
	}

	// Precondition 1: the data dir must be owned entirely by the service account (or be empty), otherwise migration would chown files owned by others.
	serviceAccount, _ := user.Lookup(m.ServiceUser)
	if err := m.checkDataOwner(dataDir, serviceAccount); err != nil {
		return err
	}
	// Precondition 2: no Daemon is running on this host, or the system unit was not running at all.
	if err := m.ensureSystemInstanceStopped(); err != nil {
		return err
	}
	// Precondition 3: the target user can start a user manager.
	if m.LingerState(target.Username) == "unavailable" {
		// A failed linger query does not mean the user manager is unavailable (e.g. a just-created user has no session yet);
		// here only loginctl availability is required; real availability is rechecked with is-active after startup.
		if _, err := m.Run("loginctl", "show-user", target.Username); err != nil {
			return fmt.Errorf("user manager unavailable for %s: %w", target.Username, err)
		}
	}

	uid, err := strconv.Atoi(target.Uid)
	if err != nil {
		return fmt.Errorf("target uid %q: %w", target.Uid, err)
	}
	originalGroup := m.ServiceUser
	if serviceAccount != nil {
		originalGroup = serviceAccount.Username
	}

	// Migration: ownership -> user.
	if output, err := m.Run("chown", "-R", target.Username+":"+target.Username, dataDir); err != nil {
		return fmt.Errorf("chown data dir to %s: %w (%s)", target.Username, err, strings.TrimSpace(output))
	}
	unitBackup, _ := os.ReadFile(SystemUnitPath())
	// Path of the user unit written during migration (cleaned up on rollback); declared before the closure so rollback can capture it.
	var unitPath string

	// Rollback: stop the user unit (must run as the target user; root's systemctl --user cannot see it),
	// chown back to the service account, and confirm the system unit still exists and can restart. Errors are no longer swallowed silently.
	rollback := func(cause error) error {
		_, _ = m.runAsUser(target.Username, uid, "systemctl", "--user", "disable", "--now", UserUnitName)
		if output, err := m.Run("chown", "-R", originalGroup+":"+originalGroup, dataDir); err != nil {
			return fmt.Errorf("%w；回滚属主失败（需人工处理）：%s", cause, strings.TrimSpace(output))
		}
		if _, statErr := os.Stat(SystemUnitPath()); statErr != nil {
			// Unit was deleted (in theory only possible if the removal stage failed): write back the content cached before migration,
			// so "roll back to the system install" holds at any failure point.
			if len(unitBackup) > 0 {
				if writeErr := os.WriteFile(SystemUnitPath(), unitBackup, 0o644); writeErr != nil {
					return fmt.Errorf("%w；系统单元已不存在且写回失败（%s）：%s", cause, SystemUnitPath(), writeErr)
				}
				_, _ = m.Run("systemctl", "daemon-reload")
			} else {
				return fmt.Errorf("%w；系统单元已不存在（%s），需人工恢复", cause, SystemUnitPath())
			}
		}
		if output, err := m.Run("systemctl", "enable", "--now", UnitName); err != nil {
			return fmt.Errorf("%w；回滚恢复系统单元失败：%s", cause, strings.TrimSpace(output))
		}
		// Also remove the user unit written by this migration so the next install does not treat a half-finished one as an existing install.
		if unitPath != "" {
			_, _ = m.runAsUser(target.Username, uid, "systemctl", "--user", "daemon-reload")
			_ = os.Remove(unitPath)
		}
		return cause
	}

	unitPath, err = m.writeUserUnitFor(target.HomeDir, uid)
	if err != nil {
		return rollback(err)
	}
	if _, err := m.runAsUser(target.Username, uid, "systemctl", "--user", "daemon-reload"); err != nil {
		return rollback(fmt.Errorf("systemctl --user daemon-reload: %w", err))
	}
	if _, err := m.runAsUser(target.Username, uid, "systemctl", "--user", "enable", "--now", UserUnitName); err != nil {
		return rollback(fmt.Errorf("systemctl --user enable --now %s: %w", UserUnitName, err))
	}
	// Verify the new identity works before tearing down the old unit, so any failure can still roll back to the system install.
	if linger := m.EnableLinger(target.Username); linger != "enabled" {
		return rollback(fmt.Errorf("linger unavailable for %s after migration", target.Username))
	}
	// Allow time for the process to start after migration: a freshly enabled user unit is briefly activating.
	// Only state=active counts: neither "activating" nor exit code 0 means startup succeeded.
	active := false
	for attempt := 0; attempt < 20; attempt++ {
		output, _ := m.runAsUser(target.Username, uid, "systemctl", "--user", "is-active", UserUnitName)
		if strings.TrimSpace(output) == "active" {
			active = true
			break
		}
		time.Sleep(300 * time.Millisecond)
	}
	if !active {
		return rollback(fmt.Errorf("migrated user unit is not active after 6s"))
	}

	// Only after the new identity is running, disable and remove the old system unit (avoid two executors contending for the same registration).
	_, _ = m.Run("systemctl", "disable", "--now", UnitName)
	if err := os.Remove(SystemUnitPath()); err != nil && !os.IsNotExist(err) {
		return rollback(fmt.Errorf("remove system unit: %w", err))
	}
	if _, err := m.Run("systemctl", "daemon-reload"); err != nil {
		return rollback(fmt.Errorf("systemctl daemon-reload: %w", err))
	}
	// The migration log belongs to the target user; otherwise the user cannot read the 0700/0600 dirs root created in their home.
	_ = m.appendMigrationLog(target.HomeDir, uid, map[string]string{
		"at": time.Now().UTC().Format(time.RFC3339), "action": "migrate_system_to_user",
		"from_user": originalGroup, "to_user": target.Username,
		"data_dir": dataDir, "unit": unitPath,
	})
	return nil
}

// checkDataOwner verifies every file in the data dir is owned by the service account (empty dirs allowed).
func (m *Manager) checkDataOwner(dataDir string, serviceAccount *user.User) error {
	info, err := os.Stat(dataDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("stat data dir %s: %w", dataDir, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("data dir %s is not a directory", dataDir)
	}
	expectedUID := -1
	if serviceAccount != nil {
		expectedUID, _ = strconv.Atoi(serviceAccount.Uid)
	}
	var mixed []string
	_ = filepath.Walk(dataDir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info == nil {
			return nil
		}
		uid := ownerUID(info)
		if uid < 0 {
			return nil // skip the check on unsupported platforms; the real chown error surfaces later
		}
		if expectedUID >= 0 && uid != expectedUID {
			mixed = append(mixed, path)
			if len(mixed) >= 5 {
				return fmt.Errorf("stop")
			}
		}
		return nil
	})
	if len(mixed) > 0 {
		return fmt.Errorf("data owner mixed: %s 不属于服务账号 %s（示例：%s）",
			dataDir, m.ServiceUser, strings.Join(mixed, ", "))
	}
	return nil
}

// ensureSystemInstanceStopped stops an existing system instance and confirms it exited.
func (m *Manager) ensureSystemInstanceStopped() error {
	if _, err := m.Run("systemctl", "is-active", UnitName); err == nil {
		if output, err := m.Run("systemctl", "stop", UnitName); err != nil {
			return fmt.Errorf("stop existing system unit %s: %w (%s)", UnitName, err, strings.TrimSpace(output))
		}
	}
	// A record outlives the process that wrote it, so probe the instance's own lock instead of the
	// record to know whether the Daemon is still running.
	for attempt := 0; attempt < 15; attempt++ {
		if !lifecycle.InspectHost("").Held {
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	status := lifecycle.InspectHost("")
	if !status.Held {
		return nil
	}
	holder := "holder unknown"
	if status.Holder != nil {
		holder = fmt.Sprintf("pid=%d data_dir=%s", status.Holder.PID, status.Holder.DataDir)
	}
	return fmt.Errorf("another daemon is still running (%s): stop it first", holder)
}

// writeUserUnitFor writes the unit for the migration target user (root writes it, then hands it over), returning the path.
func (m *Manager) writeUserUnitFor(homeDir string, uid int) (string, error) {
	path, err := UserUnitPath(homeDir, "")
	if err != nil {
		return "", err
	}
	clone := *m
	clone.HomeDir = homeDir
	content, err := clone.RenderUserUnit()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", fmt.Errorf("create user unit dir: %w", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return "", fmt.Errorf("write user unit %s: %w", path, err)
	}
	// The unit must be owned by the target user; otherwise systemctl --user cannot read or modify it.
	if output, err := m.Run("chown", "-R", fmt.Sprintf("%d:%d", uid, uid), filepath.Join(homeDir, ".config", "systemd")); err != nil {
		return "", fmt.Errorf("chown user unit: %w (%s)", err, strings.TrimSpace(output))
	}
	return path, nil
}

// runAsUser runs a command as the target user (root migration path only).
//
// runuser accepts only a username (passing a uid yields "user does not exist"); the runtime dir is still built from the uid.
func (m *Manager) runAsUser(username string, uid int, name string, args ...string) (string, error) {
	env := []string{
		fmt.Sprintf("XDG_RUNTIME_DIR=/run/user/%d", uid),
		fmt.Sprintf("DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/%d/bus", uid),
	}
	command := append([]string{"-u", username, "--", name}, args...)
	return m.runWithEnv(env, "runuser", command...)
}

// appendMigrationLog records migration steps (failure does not block the migration result).
func (m *Manager) appendMigrationLog(homeDir string, uid int, fields map[string]string) error {
	dir := filepath.Join(homeDir, ".local", "share", "podgents")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	file, err := os.OpenFile(filepath.Join(dir, "migration.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	parts := make([]string, 0, len(fields))
	for key, value := range fields {
		parts = append(parts, key+"="+value)
	}
	_, err = file.WriteString(strings.Join(parts, " ") + "\n")
	_ = file.Close()
	// Both log and dir belong to the target user; otherwise the user cannot open the migration record in their own dir.
	_, _ = m.Run("chown", "-R", fmt.Sprintf("%d:%d", uid, uid), dir)
	return err
}
