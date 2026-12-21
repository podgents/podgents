package daemoncli

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/podgents/podgents/daemon/internal/selfupdate"
	"github.com/podgents/podgents/daemon/internal/service"
)

func runService(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: podgents daemon service install|uninstall|status [--scope auto|user|system]")
	}
	action := args[0]
	flags := flag.NewFlagSet("service "+action, flag.ContinueOnError)
	dataDir := flags.String("data-dir", "", "daemon data dir")
	configPath := flags.String("config", "", "path to daemon config YAML")
	binary := flags.String("binary", "", "daemon binary path (default: current executable)")
	scopeFlag := flags.String("scope", "auto", "service scope: auto, user or system (Windows always uses a system service)")
	roleFlag := flags.String("role", "main", "service-run role: main or infra (privileged executor)")
	migrate := flags.Bool("migrate-to-user", false,
		"migrate an existing system install to the invoking user (root + SUDO_USER required)")
	managed := flags.Bool("managed", false,
		"install the managed unit: upgrades switch the version selector in the data dir without touching the unit")
	infraExecutor := flags.Bool("infra-executor", false,
		"also install the privileged infrastructure executor unit (root, Linux only)")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if *infraExecutor && runtime.GOOS != "linux" {
		return fmt.Errorf("--infra-executor is only supported on linux (current: %s)", runtime.GOOS)
	}
	// System installs run as a dedicated account, so use the system data location, not the caller's HOME.
	if runtime.GOOS == "linux" && os.Geteuid() == 0 && strings.TrimSpace(*dataDir) == "" && *scopeFlag != "user" {
		*dataDir = "/var/lib/podgents"
	}
	// The Windows service runs as LocalSystem: keep its data machine-wide instead of under the
	// installing account's profile.
	if runtime.GOOS == "windows" && action == "install" && strings.TrimSpace(*dataDir) == "" {
		if programData := strings.TrimSpace(os.Getenv("ProgramData")); programData != "" {
			*dataDir = filepath.Join(programData, "PodGents")
		}
	}
	executable := *binary
	if executable == "" {
		resolved, err := os.Executable()
		if err != nil {
			return fmt.Errorf("resolve executable: %w", err)
		}
		executable = resolved
	}
	// The service definition only needs the data dir; failure to read runtime config must
	// not prevent installation (an existing system install's --config may be root-only).
	effectiveDataDir := strings.TrimSpace(*dataDir)
	if effectiveDataDir == "" {
		cfg, _, err := loadConfig(*configPath, "")
		if err != nil {
			return err
		}
		effectiveDataDir = cfg.DataDir
	}
	scope, err := resolveServiceScope(*scopeFlag)
	if err != nil {
		return err
	}
	if *migrate {
		scope = "system"
	}
	// User-scope installs must be run by the user: as root the unit lands in root's own
	// ~/.config, producing a service the user (and their tools) can't see — harder to
	// diagnose than a plain failure.
	if scope == "user" && runtime.GOOS == "linux" && os.Geteuid() == 0 {
		return errors.New("user scope must run as the target user, not root: " +
			"run `podgents daemon service install` as yourself (do not use sudo); " +
			"root with SUDO_USER is handled by the install command, which re-runs the installer as that user")
	}
	manager := service.New(service.Options{
		BinaryPath: executable,
		DataDir:    effectiveDataDir,
		ConfigPath: *configPath,
		Scope:      scope,
	})
	// Identity migration requires root; handle it before the user-scope guard.
	if *migrate {
		if action != "install" {
			return errors.New("--migrate-to-user is only valid with `service install`")
		}
		return runMigrateToUser(manager, effectiveDataDir)
	}
	// Ensure the service account and data directory exist before managed-install chown runs.
	if action == "install" && scope == "system" && runtime.GOOS == "linux" && os.Geteuid() == 0 {
		if err := manager.EnsureServicePaths(); err != nil {
			return err
		}
	}
	// Managed units need an initialized version selector. On failure fall back to a plain
	// unit and say so, rather than installing a unit that can't start (fail-open only
	// goes as far as preserving current behavior).
	if *managed && action == "install" && !*migrate {
		if runtime.GOOS == "windows" {
			return errors.New("--managed is not supported on windows: install the plain service; " +
				"an upgrade replaces the binary and restarts the service")
		}
		withInfra := *infraExecutor || service.InfraExecutorInstalled(effectiveDataDir)
		if err := bootstrapManaged(effectiveDataDir, version, executable, withInfra); err != nil {
			fmt.Fprintf(os.Stderr, "podgents daemon: 托管升级未启用（%v）；已退回普通单元，升级仍需重跑安装命令\n", err)
		} else {
			manager.Managed = true
			// A system install creates data_dir/bin as root: hand it to the service account,
			// otherwise the daemon can't write the selector.
			if err := manager.ChownToServiceUser(filepath.Join(effectiveDataDir, "bin")); err != nil {
				fmt.Fprintf(os.Stderr, "podgents daemon: 托管目录属主修正失败（%v）\n", err)
			}
		}
	}
	switch action {
	case "service-run":
		// Managed launcher: read the version selector, roll back to the previous version
		// if needed, then exec the selected binary. The unit's ExecStart always points
		// here, so upgrades only rewrite the selector in data_dir and need no root edit
		// of the unit.
		//
		// --role picks the selector and the exec subcommand: the main daemon and the root
		// privileged executor are two units with separate selectors sharing one versions/ dir.
		statePath := strings.TrimSpace(os.Getenv("PODGENTS_DAEMON_UPDATE_STATE"))
		role := strings.TrimSpace(*roleFlag)
		if role == "" {
			role = "main"
		}
		switch role {
		case "main":
			if statePath == "" {
				statePath = filepath.Join(effectiveDataDir, "bin", "state.json")
			}
		case "infra":
			if statePath == "" {
				statePath = service.ManagedInfraStatePath(effectiveDataDir)
			}
		default:
			return fmt.Errorf("unknown service-run role %q (expected main or infra)", role)
		}
		// NOTIFY_SOCKET is systemd's readiness contract; launchd has none, relying on
		// KeepAlive and its own watchdog. Requiring it on macOS would make the managed
		// unit exit immediately on startup.
		if runtime.GOOS == "linux" && os.Getenv("NOTIFY_SOCKET") == "" {
			return errors.New("service-run requires a Type=notify systemd service (NOTIFY_SOCKET is empty)")
		}
		if _, err := os.Stat(statePath); err != nil {
			return fmt.Errorf("update state %s is missing; re-run `podgents daemon service install --managed` "+
				"to initialize it (error: %v)", statePath, err)
		}
		state, selected, err := selfupdate.Next(statePath)
		if err != nil {
			return err
		}
		args := []string{selected, "daemon", "run", "--data-dir", effectiveDataDir}
		if role == "infra" {
			args = []string{selected, "daemon", "infra", "run", "--data-dir", effectiveDataDir}
		}
		if strings.TrimSpace(*configPath) != "" {
			args = append(args, "--config", *configPath)
		}
		if state.RolledBack {
			fmt.Fprintf(os.Stderr, "podgents daemon: 上一个版本未通过就绪检查，已回退到 %s\n", state.Current)
		}
		env := os.Environ()
		if role == "infra" {
			// Have the infra process commit this activation and notify systemd when ready
			// (still sent by this PID after exec).
			env = append(env, "PODGENTS_DAEMON_INFRA_STATE="+statePath)
		}
		return replaceProcess(selected, args, env)
	case "install":
		if scope == "user" {
			return installUserService(manager)
		}
		if strings.TrimSpace(*configPath) == "" {
			// System units run as the service account and often set ProtectHome=true:
			// without --config the daemon looks for the default config under that HOME
			// and fails on permissions.
			switch runtime.GOOS {
			case "linux":
				fmt.Fprintln(os.Stderr, "podgents daemon: 提示：系统安装未指定 --config，"+
					"Daemon 将尝试读取服务账号 HOME 下的默认配置（ProtectHome=true 时会失败）；"+
					"建议显式指定 `--config /etc/podgents/daemon.yaml`")
			case "windows":
				fmt.Fprintln(os.Stderr, "podgents daemon: 提示：Windows 服务以 LocalSystem 运行，"+
					"工具与模型凭据需要对该账号可用；建议显式指定 `--config <path>`")
			}
		}
		path, err := manager.Install()
		if err != nil {
			return err
		}
		result := map[string]any{"installed": true, "scope": scope}
		if runtime.GOOS == "windows" {
			result["service"] = path
		} else {
			result["path"] = path
		}
		if *infraExecutor {
			infraPath, err := manager.InstallInfra()
			if err != nil {
				return err
			}
			result["infra_executor"] = map[string]any{
				"installed": true, "path": infraPath, "unit": service.InfraUnitName,
			}
		}
		status, _ := manager.Status()
		result["status"] = status
		writeJSON(result)
		return nil
	case "uninstall":
		if err := manager.Uninstall(); err != nil {
			return err
		}
		writeJSON(map[string]any{"installed": false, "scope": scope})
		return nil
	case "status":
		status, err := manager.Status()
		if err != nil {
			return err
		}
		writeJSON(status)
		return nil
	default:
		return fmt.Errorf("unknown service action %q (expected install, uninstall, status or migrate)", action)
	}
}

// resolveServiceScope resolves --scope: auto keeps an existing system install,
// otherwise installs at user scope.
//
// Only a system unit provably belonging to this product counts; a read failure is
// treated as "unknown" and falls back to user scope, leaving safe failure to the
// install script.
func resolveServiceScope(scope string) (string, error) {
	if runtime.GOOS == "windows" {
		if strings.TrimSpace(scope) == "user" {
			return "", errors.New("--scope user is not supported on windows: the service runs as LocalSystem; " +
				"run `podgents daemon run` as the user for user-scoped tools and credentials")
		}
		return "system", nil
	}
	if runtime.GOOS != "linux" {
		return "system", nil
	}
	switch strings.TrimSpace(scope) {
	case "user", "system":
		return strings.TrimSpace(scope), nil
	case "", "auto":
		if content, err := os.ReadFile(service.SystemUnitPath()); err == nil {
			if strings.Contains(string(content), "PodGents managed daemon") {
				return "system", nil
			}
		}
		return "user", nil
	default:
		return "", fmt.Errorf("unknown --scope %q (expected auto, user or system)", scope)
	}
}

// installUserService installs the user-scope unit and ensures linger is enabled.
//
// Only the rechecked result counts: without linger the service stops at logout —
// "online but not durable" — so fail closed here instead of masking it with an
// active session.
func installUserService(manager *service.Manager) error {
	path, err := manager.InstallUser()
	if err != nil {
		return err
	}
	user := manager.LoginUser
	linger := manager.LingerState(user)
	if linger != "enabled" {
		linger = manager.EnableLinger(user)
	}
	result := map[string]any{
		"installed": true, "path": path, "scope": "user", "unit": service.UserUnitName,
		"linger": linger, "user": user,
	}
	if linger != "enabled" {
		result["reason"] = "linger_unavailable"
		result["action"] = fmt.Sprintf("sudo loginctl enable-linger %s 之后重跑同一条命令", user)
		writeJSON(result)
		return fmt.Errorf("linger unavailable for %s: 后台服务无法在登出后持续运行；"+
			"请先执行 `sudo loginctl enable-linger %s` 再重跑安装命令", user, user)
	}
	status, _ := manager.Status()
	result["status"] = status
	writeJSON(result)
	return nil
}

// runMigrateToUser migrates an existing system install to the invoking user
// (explicit, reversible).
//
// It only acts when every precondition holds: an unprovable caller, mixed data-dir
// ownership, another running Daemon or an unavailable user manager all fail outright, with
// no partial migration.
func runMigrateToUser(manager *service.Manager, dataDir string) error {
	if runtime.GOOS != "linux" {
		return errors.New("--migrate-to-user is only supported on linux")
	}
	if os.Geteuid() != 0 {
		return errors.New("identity migration requires root and SUDO_USER: " +
			"run `sudo -E podgents daemon service install --migrate-to-user` as the target user")
	}
	target := strings.TrimSpace(os.Getenv("SUDO_USER"))
	if target == "" || target == "root" {
		return errors.New("identity migration requires SUDO_USER to prove the real non-root caller")
	}
	if err := manager.MigrateSystemToUser(target, dataDir); err != nil {
		return err
	}
	writeJSON(map[string]any{
		"migrated": true, "scope": "user", "user": target, "data_dir": dataDir,
		"unit": service.UserUnitName,
	})
	return nil
}
