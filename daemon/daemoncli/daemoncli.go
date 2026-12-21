// Package daemoncli is the machine-level executor entry point (`podgents daemon …`).
//
// Subcommands:
//
//	enroll      register a workspace with a one-time connect token from an admin
//	unenroll    remove this machine's registration for a workspace (others unaffected)
//	run         take the single-instance lock, detect tools, heartbeat per registration and keep running
//	infra       run the privileged infrastructure executor as root (claims only /machines/infra-operations steps)
//	status      show the local instance, registrations and recent run ledger (no tokens)
//	tools       print tool and capability verification status; --verify really runs start/append/resume
//	service    install | uninstall | status (systemd / launchd / Windows service)
//	service-run managed launcher: read the version selector and exec the selected binary (for service units)
//	update     local policy and state for managed updates (status / policy)
//	version    print version and support matrix
//
// Missing tools, missing login or unsupported versions only report actionable
// reasons; the machine is never switched.
package daemoncli

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/podgents/podgents/daemon/desktopgate"
	"github.com/podgents/podgents/daemon/internal/config"
	"github.com/podgents/podgents/daemon/internal/logrotate"
	"github.com/podgents/podgents/daemon/internal/toolchain"
	"github.com/podgents/podgents/daemon/internal/tools"
	"github.com/podgents/podgents/daemon/repocache"
)

var (
	version = "dev"
	commit  = "unknown"
)

// Run executes a daemon subcommand. version/commit are injected by the host
// executable so `podgents version` and `podgents daemon version` report the same build.
func Run(args []string, buildVersion, buildCommit string) error {
	if buildVersion != "" {
		version = buildVersion
	}
	if buildCommit != "" {
		commit = buildCommit
	}
	cleaned, err := stripHostFlags(args)
	if err != nil {
		return err
	}
	return run(cleaned)
}

// stripHostFlags drops flags that only belong to the CLI globally: daemon
// subcommands always emit JSON, so `--output json` is accepted as a no-op and
// any other value is an explicit error rather than a silent fallback.
// `--lang` is likewise ignored (daemon output is machine-readable, not localized).
func stripHostFlags(args []string) ([]string, error) {
	cleaned := make([]string, 0, len(args))
	for index := 0; index < len(args); index++ {
		arg := args[index]
		if !strings.HasPrefix(arg, "-") {
			cleaned = append(cleaned, arg)
			continue
		}
		name := strings.TrimLeft(arg, "-")
		value := ""
		inline := false
		if cut := strings.Index(name, "="); cut >= 0 {
			name, value, inline = name[:cut], name[cut+1:], true
		}
		switch name {
		case "output", "lang":
			if !inline {
				if index+1 >= len(args) {
					return nil, fmt.Errorf("--%s requires a value", name)
				}
				value = args[index+1]
				index++
			}
			if name == "output" && value != "json" {
				return nil, fmt.Errorf("podgents daemon only writes JSON; --output %s is not supported", value)
			}
		default:
			cleaned = append(cleaned, arg)
		}
	}
	return cleaned, nil
}

func run(args []string) error {
	command := "run"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		command = args[0]
		args = args[1:]
	}
	switch command {
	case "version":
		writeJSON(map[string]any{
			"product":        "podgents",
			"role":           "daemon",
			"version":        version,
			"commit":         commit,
			"os":             runtime.GOOS,
			"arch":           runtime.GOARCH,
			"api_version":    "v1",
			"schema_version": "v1",
		})
		return nil
	case "run":
		return runDaemon(args)
	case "status":
		return runStatus(args)
	case "device-id":
		writeJSON(map[string]any{"device_id": config.DeviceID()})
		return nil
	case "tools":
		return runTools(args)
	case "enroll":
		return runEnroll(args)
	case "unenroll":
		return runUnenroll(args)
	case "service":
		return runService(args)
	case "service-run":
		// Service units invoke `daemon service-run` directly: the managed launcher is
		// the persistent entry point, so units shouldn't need a `service service-run` double prefix.
		return runService(append([]string{"service-run"}, args...))
	case "infra":
		return runInfra(args)
	case "update":
		return runUpdate(args)
	case "vdesktop":
		return runVDesktopCommand(args)
	case "x11stage":
		return runX11Stage(args)
	default:
		return fmt.Errorf("unknown command %q (expected run, infra, status, tools, enroll, unenroll, service, update, vdesktop, x11stage or version)", command)
	}
}

// loadConfig reads the config; when no explicit path is given and the default file
// is absent, built-in defaults are used.
func loadConfig(path, dataDir string) (config.Config, bool, error) {
	explicit := path != "" && path != config.DefaultConfigPath()
	cfg, err := config.Load(path)
	if err != nil {
		// A system install (User=podgents + ProtectHome=true) can't read the default
		// config under the service account's HOME; a bare permission error is not actionable.
		// Tell the operator to point --config at a readable location.
		if !explicit && errors.Is(err, os.ErrPermission) {
			return config.Config{}, explicit, fmt.Errorf("%w\n"+
				"默认配置文件位于当前账号的 HOME 下，而 systemd 单元常以 ProtectHome=true 隐藏 HOME；"+
				"请为系统安装显式指定 `--config <可读路径>`（例如 /etc/podgents/daemon.yaml）"+
				"或把配置放到服务账号可读的位置", err)
		}
		if explicit || !errors.Is(err, os.ErrNotExist) {
			return config.Config{}, explicit, err
		}
		// Environment overrides must still apply when the default config file is missing:
		// explicit settings like PODGENTS_DAEMON_WORKSPACE_ROOT / LOG_LEVEL must not be dropped.
		cfg, err = config.Load("")
		if err != nil {
			return config.Config{}, explicit, err
		}
	}
	if dataDir != "" {
		cfg.DataDir = dataDir
		if os.Getenv("PODGENTS_DAEMON_WORKSPACE_ROOT") == "" {
			cfg.WorkspaceRoot = filepath.Join(dataDir, "workspaces")
		}
	}
	// When log_file is unset it follows the final data_dir: the default and --data-dir
	// share one root, so changing data_dir never writes logs somewhere unrelated to this run.
	if strings.TrimSpace(cfg.LogFile) == "" {
		cfg.LogFile = filepath.Join(cfg.DataDir, "daemon.log")
	}
	return cfg, explicit, nil
}

// newDetector probes the tools the user installed. Inside the desktop app the bundled Pi runs
// the local runtime only, so the machine catalog must resolve the Pi the user installed.
func newDetector(cfg config.Config) *tools.Detector {
	paths := map[tools.Tool]string{
		tools.ClaudeCode: cfg.Tools.ClaudeCode,
		tools.Codex:      cfg.Tools.Codex,
		tools.Pi:         cfg.Tools.Pi,
	}
	if !cfg.Desktop {
		return tools.New(paths, cfg.MinVersions, cfg.ToolTimeout)
	}
	paths[tools.Pi] = ""
	detector := tools.New(paths, cfg.MinVersions, cfg.ToolTimeout)
	resolver := desktopUserResolver(cfg)
	detector.LookPath = resolver.LookPath
	detector.PathResolver = resolver
	return detector
}

// desktopUserResolver keeps the app's own launcher directory out of lookups: the app puts it on
// PATH, and it must not stand in for a copy the user installed.
func desktopUserResolver(cfg config.Config) *tools.PathResolver {
	var skipDirs []string
	if bundled := strings.TrimSpace(cfg.Tools.Pi); bundled != "" {
		skipDirs = []string{filepath.Dir(bundled)}
	}
	return tools.DefaultPathResolver().CloneWithSkipDirs(skipDirs...)
}

// newRegistry resolves tool executables for runs. Inside the desktop app the app's own launcher
// directory is skipped, so a machine run uses the tool the user installed.
func newRegistry(cfg config.Config) *toolchain.Registry {
	paths := map[tools.Tool]string{
		tools.ClaudeCode: cfg.Tools.ClaudeCode,
		tools.Codex:      cfg.Tools.Codex,
		tools.Pi:         cfg.Tools.Pi,
	}
	if !cfg.Desktop {
		return toolchain.NewRegistry(paths)
	}
	paths[tools.Pi] = ""
	registry := toolchain.NewRegistry(paths)
	resolver := desktopUserResolver(cfg)
	registry.SetLookPath(resolver.LookPath)
	registry.SetPathResolver(resolver)
	return registry
}

// bundledTools lists executables the host ships for its local runtime.
func bundledTools(cfg config.Config) map[tools.Tool]string {
	if !cfg.Desktop || strings.TrimSpace(cfg.Tools.Pi) == "" {
		return nil
	}
	return map[tools.Tool]string{tools.Pi: cfg.Tools.Pi}
}

// newBundledDetector reports the tools shipped with the desktop app. They serve the local runtime
// and stay out of the machine catalog, so a device without them behaves like any other machine.
func newBundledDetector(cfg config.Config) *tools.Detector {
	if !cfg.Desktop || strings.TrimSpace(cfg.Tools.Pi) == "" {
		return nil
	}
	detector := tools.New(map[tools.Tool]string{tools.Pi: cfg.Tools.Pi}, cfg.MinVersions, cfg.ToolTimeout)
	// The app's Pi keeps its state beside the runtime, away from the user's own Pi configuration.
	detector.Env = []string{"PI_CODING_AGENT_DIR=" + filepath.Join(cfg.DataDir, "pi")}
	detector.Only = []tools.Tool{tools.Pi}
	return detector
}

// IsGitShimInvocation reports whether this process was started as `git` (the PATH entry the platform injects).
func IsGitShimInvocation(argv0 string) bool {
	base := strings.ToLower(filepath.Base(strings.TrimSpace(argv0)))
	return base == "git" || base == "git.exe"
}

// RunGitShim runs the git shim; only `clone` goes through the workspace repo cache.
func RunGitShim(args []string) int { return repocache.RunGitShim(args) }

// IsDesktopShimInvocation reports whether this process was started as `agent-desktop`.
func IsDesktopShimInvocation(argv0 string) bool { return desktopgate.IsShimInvocation(argv0) }

// RunDesktopShim enforces user approval and automatic focus restore for foreground desktop actions.
func RunDesktopShim(args []string) int { return desktopgate.RunShim(args) }

// IsBrowserShimInvocation reports whether this process was started as `agent-browser`.
func IsBrowserShimInvocation(argv0 string) bool { return desktopgate.IsBrowserShimInvocation(argv0) }

// RunBrowserShim enforces user approval and automatic focus restore for headed browser actions.
func RunBrowserShim(args []string) int { return desktopgate.RunBrowserShim(args) }

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

// newLogger opens the daemon's own log. Unusable paths produce actionable diagnostics;
// logs are never silently dropped and existing user files are never deleted or overwritten.
func newLogger(path, dataDir string) (*slog.Logger, func(), error) {
	if strings.TrimSpace(path) == "" {
		// Fallback: when unset and the caller derived nothing, follow the data dir rather than /tmp.
		base := strings.TrimSpace(dataDir)
		if base == "" {
			base = config.DefaultDataDir()
		}
		path = filepath.Join(base, "daemon.log")
	}
	dir := filepath.Dir(path)
	if info, err := os.Stat(dir); err == nil && !info.IsDir() {
		return nil, nil, fmt.Errorf("daemon log directory %s is not a directory (%s occupies that path); "+
			"move or rename it, or set log_file to another file", dir, info.Name())
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, nil, fmt.Errorf("create daemon log directory %s: %w", dir, err)
	}
	_ = os.Chmod(dir, 0o700)
	if info, err := os.Stat(path); err == nil && info.IsDir() {
		return nil, nil, fmt.Errorf("daemon log path %s is a directory; set log_file to a file path", path)
	}
	rotating, err := logrotate.New(path, logrotate.DefaultMaxSize, logrotate.DefaultMaxBackups)
	if err != nil {
		return nil, nil, fmt.Errorf("open daemon log %s: %w", path, err)
	}
	logger := slog.New(slog.NewJSONHandler(rotating, &slog.HandlerOptions{Level: slog.LevelInfo}))
	return logger, func() { _ = rotating.Close() }, nil
}

func writeJSON(value any) {
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	_ = encoder.Encode(value)
}
