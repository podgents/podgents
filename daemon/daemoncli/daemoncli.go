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
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/daemon/desktopgate"
	"github.com/podgents/podgents/daemon/internal/botstage"
	"github.com/podgents/podgents/daemon/internal/buildexec"
	"github.com/podgents/podgents/daemon/internal/config"
	"github.com/podgents/podgents/daemon/internal/controlplane"
	"github.com/podgents/podgents/daemon/internal/draingate"
	"github.com/podgents/podgents/daemon/internal/executor"
	"github.com/podgents/podgents/daemon/internal/infraexec"
	"github.com/podgents/podgents/daemon/internal/ledger"
	"github.com/podgents/podgents/daemon/internal/lifecycle"
	"github.com/podgents/podgents/daemon/internal/logrotate"
	"github.com/podgents/podgents/daemon/internal/metrics"
	"github.com/podgents/podgents/daemon/internal/registration"
	daemonruntime "github.com/podgents/podgents/daemon/internal/runtime"
	"github.com/podgents/podgents/daemon/internal/selfcheck"
	"github.com/podgents/podgents/daemon/internal/selfupdate"
	"github.com/podgents/podgents/daemon/internal/service"
	"github.com/podgents/podgents/daemon/internal/terminal"
	"github.com/podgents/podgents/daemon/internal/toolchain"
	"github.com/podgents/podgents/daemon/internal/tools"
	"github.com/podgents/podgents/daemon/internal/vdesktop"
	"github.com/podgents/podgents/daemon/internal/workspace"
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

func runStatus(args []string) error {
	flags := flag.NewFlagSet("status", flag.ContinueOnError)
	configPath := flags.String("config", config.DefaultConfigPath(), "path to daemon config YAML")
	dataDir := flags.String("data-dir", "", "daemon data dir (overrides config)")
	if err := flags.Parse(args); err != nil {
		return err
	}
	cfg, _, err := loadConfig(*configPath, *dataDir)
	if err != nil {
		return err
	}
	metadata, err := lifecycle.ReadMetadata(cfg.DataDir)
	if err != nil {
		return err
	}
	store := registration.New(cfg.DataDir)
	items, err := store.Load()
	if err != nil {
		return err
	}
	entries, err := ledger.New(cfg.DataDir).Read(200)
	if err != nil {
		return err
	}
	recent := make([]map[string]any, 0, 5)
	recentRegistrations := make([]map[string]any, 0, 3)
	for index := len(entries) - 1; index >= 0; index-- {
		entry := entries[index]
		if strings.HasPrefix(entry.Kind, "tool.run.") && len(recent) < 5 {
			item := map[string]any{
				"at": entry.At, "kind": entry.Kind, "run_id": entry.RunID,
				"workspace_id": entry.WorkspaceID, "tool": entry.Tool, "state": entry.State,
			}
			if entry.Usage != nil {
				item["usage"] = entry.Usage
			}
			recent = append(recent, item)
		}
		if strings.HasPrefix(entry.Kind, "registration.") && len(recentRegistrations) < 3 {
			item := map[string]any{
				"at": entry.At, "kind": entry.Kind, "workspace_id": entry.WorkspaceID,
				"state": entry.State, "detail": entry.Detail,
			}
			recentRegistrations = append(recentRegistrations, item)
		}
		if len(recent) >= 5 && len(recentRegistrations) >= 3 {
			break
		}
	}

	registrations := registration.Redacted(items)
	running := lifecycle.Running(cfg.DataDir)
	response := map[string]any{
		"running":              running,
		"device_id":            config.DeviceID(),
		"data_dir":             cfg.DataDir,
		"registrations":        registrations,
		"recent_runs":          recent,
		"recent_registrations": recentRegistrations,
		"ledger_path":          filepath.Join(cfg.DataDir, "runs.jsonl"),
		"host_lock":            lifecycle.InspectHost(cfg.DataDir),
	}
	if metadata != nil {
		response["instance"] = metadata
	}
	if !running {
		response["reason"] = "not_running"
	}
	if len(registrations) == 0 {
		response["note"] = "no workspace registrations; run podgents daemon enroll with a connect token"
	}
	writeJSON(response)
	return nil
}

func runTools(args []string) error {
	flags := flag.NewFlagSet("tools", flag.ContinueOnError)
	configPath := flags.String("config", config.DefaultConfigPath(), "path to daemon config YAML")
	dataDir := flags.String("data-dir", "", "daemon data dir (overrides config)")
	verify := flags.Bool("verify", false, "run one real start/append/resume per installed tool (incurs model usage)")
	timeout := flags.Duration("timeout", 5*time.Minute, "per-tool verification timeout")
	model := flags.String("model", "", "model override for verification")
	onlyTool := flags.String("tool", "", "verify only one tool: claude-code, codex, pi, qoder or cursor")
	if err := flags.Parse(args); err != nil {
		return err
	}
	cfg, _, err := loadConfig(*configPath, *dataDir)
	if err != nil {
		return err
	}
	tools.DefaultPathResolver().InheritProcessPath()
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()
	detector := newDetector(cfg)
	detections := detector.DetectAll(ctx)
	response := map[string]any{
		"tools":  detections,
		"matrix": tools.Summary(detections),
	}
	if *verify {
		registry := newRegistry(cfg)
		verification := make([]selfcheck.Evidence, 0, len(detections))
		for _, detection := range detections {
			if *onlyTool != "" && string(detection.Tool) != *onlyTool {
				continue
			}
			if !detection.Installed {
				continue
			}
			if detection.Authenticated != nil && !*detection.Authenticated {
				verification = append(verification, selfcheck.Evidence{
					Tool: string(detection.Tool), Version: detection.Version,
					Authenticated: detection.Authenticated,
					Error:         "tool_not_authenticated",
					Note:          "工具未登录：不执行真实调用；请先在该机器上完成登录",
				})
				continue
			}
			verification = append(verification, selfcheck.Verify(ctx, registry, detection, *model,
				filepath.Join(cfg.DataDir, "verify"), filepath.Join(cfg.DataDir, "logs"), *timeout))
		}
		response["verification"] = verification
		response["verification_note"] = "真实执行会产生模型调用费用；结果只保留事件计数、用量与摘要"
	}
	writeJSON(response)
	return nil
}

func runEnroll(args []string) error {
	flags := flag.NewFlagSet("enroll", flag.ContinueOnError)
	configPath := flags.String("config", config.DefaultConfigPath(), "path to daemon config YAML")
	dataDir := flags.String("data-dir", "", "daemon data dir (overrides config)")
	server := flags.String("server", "", "control plane base URL")
	connectToken := flags.String("token", "", "one-time connect token from the control plane")
	name := flags.String("name", "", "machine display name (default: hostname)")
	if err := flags.Parse(args); err != nil {
		return err
	}
	// The desktop app passes the one-time token through the environment so it never appears in
	// the process list; a manual enrollment can keep using the flag.
	if strings.TrimSpace(*connectToken) == "" {
		*connectToken = strings.TrimSpace(os.Getenv("PODGENTS_DAEMON_CONNECT_TOKEN"))
	}
	if strings.TrimSpace(*server) == "" || strings.TrimSpace(*connectToken) == "" {
		return errors.New("usage: podgents daemon enroll --server <url> --token <connect-token> [--name <machine>]")
	}
	cfg, _, err := loadConfig(*configPath, *dataDir)
	if err != nil {
		return err
	}
	hostname, _ := os.Hostname()
	if strings.TrimSpace(*name) == "" {
		*name = hostname
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	client := controlplane.New(*server, "", cfg.ToolTimeout)
	hostID, err := config.EnsureHostID(cfg.DataDir)
	if err != nil {
		hostID = ""
	}
	response, err := client.Enroll(ctx, controlplane.EnrollRequest{
		Token:         strings.TrimSpace(*connectToken),
		Name:          *name,
		Hostname:      hostname,
		OS:            runtime.GOOS,
		Arch:          runtime.GOARCH,
		DaemonVersion: version,
		Capacity:      cfg.Capacity,
		HostID:        hostID,
		DeviceID:      config.DeviceID(),
	})
	if err != nil {
		return describeEnrollError(err)
	}
	store := registration.New(cfg.DataDir)
	item := registration.Registration{
		WorkspaceID:              response.WorkspaceID,
		MachineID:                response.MachineID,
		ControlPlaneURL:          strings.TrimRight(*server, "/"),
		MachineToken:             response.MachineToken,
		EnrolledAt:               time.Now().UTC(),
		HeartbeatIntervalSeconds: response.HeartbeatIntervalSeconds,
		State:                    "active",
	}
	if err := store.Upsert(item); err != nil {
		return err
	}
	_ = ledger.New(cfg.DataDir).Append(ledger.Entry{
		Kind: ledger.KindRegistrationEnrolled, WorkspaceID: item.WorkspaceID,
		MachineID: item.MachineID, State: "active",
		Detail: map[string]any{"control_plane_url": item.ControlPlaneURL, "name": *name},
	})
	writeJSON(map[string]any{
		"enrolled":                   true,
		"workspace_id":               item.WorkspaceID,
		"machine_id":                 item.MachineID,
		"control_plane_url":          item.ControlPlaneURL,
		"heartbeat_interval_seconds": item.HeartbeatIntervalSeconds,
		"data_dir":                   cfg.DataDir,
		"token_configured":           item.MachineToken != "",
		"note":                       "机器凭据只保存在本机 0600 文件；运行 podgents daemon run 开始心跳",
	})
	return nil
}

// describeEnrollError turns enrollment failures into actionable reasons without echoing the token.
func describeEnrollError(err error) error {
	var contractErr *controlplane.Error
	if errors.As(err, &contractErr) {
		reason, _ := contractErr.Details["reason"].(string)
		switch reason {
		case "connect_token_used":
			return errors.New("接入指令已使用：请让管理员重新生成，不能在同一指令上重试")
		case "connect_token_expired":
			return errors.New("接入指令已过期：请让管理员重新生成")
		case "connect_token_invalid":
			return errors.New("接入指令无效：请确认令牌完整且属于目标空间")
		default:
			return fmt.Errorf("接入失败（%s http %d）：%s", contractErr.Code, contractErr.Status, reason)
		}
	}
	return fmt.Errorf("接入失败：%w", err)
}

func runUnenroll(args []string) error {
	flags := flag.NewFlagSet("unenroll", flag.ContinueOnError)
	configPath := flags.String("config", config.DefaultConfigPath(), "path to daemon config YAML")
	dataDir := flags.String("data-dir", "", "daemon data dir (overrides config)")
	workspaceID := flags.String("workspace", "", "workspace id to remove from this machine")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*workspaceID) == "" {
		return errors.New("usage: podgents daemon unenroll --workspace <workspace-id>")
	}
	cfg, _, err := loadConfig(*configPath, *dataDir)
	if err != nil {
		return err
	}
	store := registration.New(cfg.DataDir)
	items, err := store.Load()
	if err != nil {
		return err
	}
	found := false
	for _, item := range items {
		if item.WorkspaceID == *workspaceID {
			found = true
		}
	}
	if err := store.Remove(*workspaceID); err != nil {
		return err
	}
	if found {
		_ = ledger.New(cfg.DataDir).Append(ledger.Entry{
			Kind: ledger.KindRegistrationUnenrolled, WorkspaceID: *workspaceID, State: "removed",
			Detail: map[string]any{"note": "本机不再心跳；服务端登记仍由管理员解绑"},
		})
	}
	writeJSON(map[string]any{
		"workspace_id": *workspaceID,
		"removed":      found,
		"data_dir":     cfg.DataDir,
		"note":         "其他空间登记不受影响；服务端机器记录需管理员 revoke 才会标记解绑",
	})
	return nil
}

func runDaemon(args []string) error {
	flags := flag.NewFlagSet("run", flag.ContinueOnError)
	configPath := flags.String("config", config.DefaultConfigPath(), "path to daemon config YAML")
	dataDir := flags.String("data-dir", "", "daemon data dir (overrides config)")
	if err := flags.Parse(args); err != nil {
		return err
	}
	cfg, _, err := loadConfig(*configPath, *dataDir)
	if err != nil {
		return err
	}
	if cfg.Official || cfg.Desktop {
		// The platform host and the desktop app own their own binaries, so neither updates itself.
		cfg.Update.Mode = config.UpdateModeOff
	}
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	// A Windows service must answer the SCM's control dispatcher; the loop then runs under it.
	if handled, err := runAsWindowsService(cancel, func() error { return runDaemonInstance(ctx, cancel, cfg) }); handled {
		return err
	}
	return runDaemonInstance(ctx, cancel, cfg)
}

// runDaemonInstance acquires the single-instance locks and runs heartbeats and execution loops.
func runDaemonInstance(ctx context.Context, cancel context.CancelFunc, cfg config.Config) error {
	store := registration.New(cfg.DataDir)
	items, err := store.Load()
	if err != nil {
		return err
	}
	controlPlanes := make([]string, 0, len(items))
	seenControlPlanes := map[string]bool{}
	for _, item := range items {
		if seenControlPlanes[item.ControlPlaneURL] {
			continue
		}
		seenControlPlanes[item.ControlPlaneURL] = true
		controlPlanes = append(controlPlanes, item.ControlPlaneURL)
	}

	metadata, holder, err := lifecycle.Acquire(cfg.DataDir, lifecycle.Metadata{
		Version: version, ControlPlane: controlPlanes,
	})
	if errors.Is(err, lifecycle.ErrAlreadyRunning) {
		// A duplicate start neither runs a second instance nor pretends to succeed:
		// report the existing instance and exit non-zero.
		writeJSON(map[string]any{
			"running": true,
			"error":   "already_running",
			"holder":  holder,
		})
		return lifecycle.ErrAlreadyRunning
	}
	if err != nil {
		return err
	}
	defer func() { _ = metadata.Release() }()

	layout := workspace.New(cfg.WorkspaceRoot)
	if err := os.MkdirAll(layout.Root, 0o700); err != nil {
		return fmt.Errorf("create workspace root: %w", err)
	}
	logger, closeLog, err := newLogger(cfg.LogFile, cfg.DataDir)
	if err != nil {
		return err
	}
	defer closeLog()
	// Enrich the daemon's own PATH from the user's login shell and platform fallbacks once at
	// startup so git, Docker, tool probes, and all agent subprocesses inherit user toolchains
	// even when launched from launchd, systemd, or a GUI app bundle.
	tools.DefaultPathResolver().InheritProcessPath()
	// Workspace repo cache: put a git entry point first on the tool process PATH.
	// Agents still run `git clone` normally; the platform uses it to reuse bare
	// mirrors and materialize worktrees; without the shim it degrades to a plain clone.
	realGit, _ := exec.LookPath("git")
	shimDir := ""
	executable, execErr := os.Executable()
	if realGit != "" {
		if execErr != nil {
			logger.Warn("repo_shim_unavailable", "error", execErr.Error())
		} else if dir, err := repocache.EnsureGitShim(filepath.Join(cfg.DataDir, "bin"), executable); err != nil {
			logger.Warn("repo_shim_unavailable", "error", err.Error())
		} else {
			shimDir = dir
			logger.Info("repo_shim_ready", "dir", dir, "git", realGit)
		}
	}
	// Desktop foreground gate: intercept foreground-requiring agent-desktop and headed agent-browser
	// invocations when the desktop shell exposes its loopback approval bridge.
	realAgentDesktop := ""
	realAgentBrowser := ""
	if strings.TrimSpace(os.Getenv(desktopgate.EnvURL)) != "" && strings.TrimSpace(os.Getenv(desktopgate.EnvToken)) != "" {
		if resolved, err := desktopgate.ResolveRealBinary("", os.Getenv("PATH")); err == nil {
			realAgentDesktop = resolved
		}
		if resolved, err := desktopgate.ResolveRealBrowserBinary("", os.Getenv("PATH")); err == nil {
			realAgentBrowser = resolved
		}
		if execErr != nil {
			logger.Warn("desktop_shim_unavailable", "error", execErr.Error())
		} else {
			if dir, err := desktopgate.EnsureShim(filepath.Join(cfg.DataDir, "bin"), executable); err != nil {
				logger.Warn("desktop_shim_unavailable", "error", err.Error())
			} else {
				shimDir = dir
				logger.Info("desktop_shim_ready", "dir", dir)
			}
			if dir, err := desktopgate.EnsureBrowserShim(filepath.Join(cfg.DataDir, "bin"), executable); err != nil {
				logger.Warn("browser_shim_unavailable", "error", err.Error())
			} else {
				if shimDir == "" {
					shimDir = dir
				}
				logger.Info("browser_shim_ready", "dir", dir)
			}
		}
	}
	vdesktopBinDir := filepath.Join(cfg.DataDir, "bin")
	vdesktopConfigPath := firstNonEmpty(os.Getenv("PODGENTS_DAEMON_CONFIG"), filepath.Join(cfg.DataDir, "daemon.yaml"))
	loadVDesktopConfig := func() (vdesktop.Config, bool) {
		reloaded, err := config.Load(vdesktopConfigPath)
		if err == nil {
			return reloaded.VirtualDesktop, true
		}
		if errors.Is(err, os.ErrNotExist) {
			return cfg.VirtualDesktop, true
		}
		return vdesktop.Config{}, false
	}
	initialVDCfg := cfg.VirtualDesktop
	if loaded, ok := loadVDesktopConfig(); ok {
		initialVDCfg = loaded
	}
	if !cfg.Official && execErr == nil {
		if initialVDCfg.Enabled {
			if dir, err := vdesktop.EnsureShim(vdesktopBinDir, executable); err == nil && shimDir == "" {
				shimDir = dir
			}
		} else {
			vdesktop.RemoveShim(vdesktopBinDir)
		}
	}
	var vdesktopMgr *vdesktop.Manager
	if !cfg.Official {
		if m, mErr := vdesktop.NewManager(vdesktop.ManagerOptions{
			DataDir:        cfg.DataDir,
			WorkspaceMount: cfg.WorkspaceRoot,
			Config:         initialVDCfg,
			ConfigLoader:   loadVDesktopConfig,
			SelfBinary:     executable,
			Logger:         logger,
		}); mErr != nil {
			logger.Warn("vdesktop_manager_init_failed", "error", mErr.Error())
		} else {
			vdesktopMgr = m
			go vdesktopMgr.RunIdleLoop(ctx)
			defer func() {
				// Leave sleeping/stopped cleanly when daemon exits so no orphan VM lingers.
				if st, ok := vdesktop.ReadState(cfg.DataDir); ok && st.State == v1.VirtualDesktopStateRunning {
					stopCtx, stopCancel := context.WithTimeout(context.Background(), 10*time.Second)
					_, _ = vdesktopMgr.Stop(stopCtx)
					stopCancel()
				}
			}()
		}
	}
	var vdesktopPoolMgr *vdesktop.PoolManager
	if !cfg.Official {
		vdesktopPoolMgr = vdesktop.NewPoolManager(vdesktop.PoolManagerOptions{
			DataDir: cfg.DataDir,
			Logger:  logger,
		})
	}
	vdesktopPoolReportFn := func(beatCtx context.Context, workspaceID string) *v1.VirtualDesktopPoolStatus {
		if cfg.Official || vdesktopPoolMgr == nil {
			return nil
		}
		return vdesktopPoolMgr.Report(beatCtx, workspaceID)
	}
	vdesktopPoolOfferFn := func(workspaceID string, desired *v1.VirtualDesktopPoolConfig) {
		if cfg.Official || vdesktopPoolMgr == nil {
			return
		}
		vdesktopPoolMgr.OfferConfig(workspaceID, desired)
	}
	vdesktopStatusFn := func(beatCtx context.Context) *v1.VirtualDesktopStatus {
		if cfg.Official || vdesktopMgr == nil {
			return nil
		}
		pub := vdesktopMgr.HeartbeatStatus(beatCtx, vdesktopPoolMgr.HeartbeatDockerProbe)
		return &pub
	}
	vdesktopEnabledFn := func() bool {
		if cfg.Official {
			return false
		}
		liveCfg := cfg.VirtualDesktop
		if loaded, ok := loadVDesktopConfig(); ok {
			liveCfg = loaded
		}
		if execErr == nil && liveCfg.Enabled {
			_, _ = vdesktop.EnsureShim(vdesktopBinDir, executable)
		}
		return liveCfg.Enabled
	}
	// Log the effective key budgets on one line: the tool_timeout (communication)
	// and run_timeout (execution) limits must be readable directly from the log.
	logger.Info("daemon_started",
		"version", version, "data_dir", cfg.DataDir, "capacity", cfg.Capacity,
		"heartbeat", cfg.Heartbeat.String(),
		"tool_timeout", cfg.ToolTimeout.String(),
		"run_timeout", cfg.RunTimeout.String(),
		"run_idle_timeout", cfg.RunIdleTimeout.String())

	// Clean up MCP injection configs a previous process left behind (kill/crash).
	if removed, err := toolchain.SweepMcpConfigDir(filepath.Join(cfg.DataDir, "mcp")); err != nil {
		logger.Warn("mcp_config_sweep_failed", "error", err.Error())
	} else if removed > 0 {
		logger.Info("mcp_config_swept", "removed", removed)
	}

	// Drain gate for upgrades: executors, builds and infra steps share one, so a single pause stops them all.
	gate := draingate.New()
	hostID, err := config.EnsureHostID(cfg.DataDir)
	if err != nil {
		logger.Warn("host_id_unavailable", "error", err.Error())
	}
	var collector *metrics.Runner
	if hostID != "" && !cfg.Official {
		metricsOpts := metrics.Options{HostID: hostID}
		if c := cfg.Metrics; c != nil {
			metricsOpts.ManagedWorkspace = c.ManagedWorkspace
			metricsOpts.CategrafDir = c.CategrafDir
			metricsOpts.WriteURL = c.WriteURL
			metricsOpts.TokenFile = c.TokenFile
		}
		collector, err = metrics.New(metricsOpts, logger)
		if err != nil {
			logger.Warn("metrics_disabled", "error", err)
		} else {
			metricsCtx, stopMetrics := context.WithCancel(ctx)
			done := make(chan struct{})
			go func() {
				defer close(done)
				collector.Run(metricsCtx)
			}()
			defer func() {
				stopMetrics()
				select {
				case <-done:
				case <-time.After(5 * time.Second):
					logger.Warn("metrics_shutdown_timed_out")
				}
			}()
		}
	}
	infraVersion := service.RunningVersion(cfg.DataDir)
	// Windows installs a plain SCM service with no version selector: an upgrade replaces the
	// binary and restarts the service, so managed updates are not started there.
	var updater *selfupdate.Controller
	if runtime.GOOS != "windows" {
		updater = selfupdate.New(selfupdate.Options{
			DataDir:        cfg.DataDir,
			Policy:         cfg.Update,
			RunningVersion: version,
			Gate:           gate,
			Logger:         logger,
			OnActivate: func() {
				// The selector is persisted: after stopping all loops, exit 0 so the service
				// manager starts the launcher on the new version. Don't let in-flight work
				// block it — draining already happened before activation; this is a bounded shutdown.
				logger.Info("update_restart_requested", "target_version", updater.Snapshot().TargetVersion)
				cancel()
				go func() {
					time.Sleep(5 * time.Second)
					os.Exit(0)
				}()
			},
		})
		updater.Startup()
		startReadinessWatchdog(ctx, updater, logger)
	}

	manager := &daemonruntime.Manager{
		Collector:                collector,
		Store:                    store,
		Ledger:                   ledger.New(cfg.DataDir),
		Detector:                 newDetector(cfg),
		BundledDetector:          newBundledDetector(cfg),
		QuotaDetector:            tools.NewQuotaDetector(),
		Config:                   cfg,
		Version:                  version,
		Logger:                   logger,
		Updater:                  updater,
		UpdatePolicy:             cfg.Update.Mode,
		HostID:                   hostID,
		DeviceID:                 config.DeviceID(),
		InfraVersion:             infraVersion,
		VirtualDesktopStatus:     vdesktopStatusFn,
		VirtualDesktopPoolReport: vdesktopPoolReportFn,
		VirtualDesktopPoolOffer:  vdesktopPoolOfferFn,
		OnReady: func() {
			// Ready only once the control plane confirms the first heartbeat: commit the activation and notify the service manager.
			if updater != nil {
				updater.Ready()
			}
			notifyReady()
		},
	}

	detections := manager.ProbeTools(ctx)

	// Execution loops run alongside heartbeats: heartbeats keep the registration alive while
	// executors claim by lease, append input, report results and backfill.
	stateStore, err := executor.NewStore(cfg.DataDir)
	if err != nil {
		return err
	}
	// Machine runs use the tools the user installed; the app's own Pi is passed per run by the
	// executor when the local runtime is selected.
	registry := newRegistry(cfg)
	hostname, _ := os.Hostname()
	daemonInstance := fmt.Sprintf("%s-%d", firstNonEmpty(hostname, "daemon"), os.Getpid())
	privilegedInfra := service.InfraExecutorInstalled(cfg.DataDir)
	if privilegedInfra {
		logger.Info("infra_executor_managed_externally", "unit", service.InfraUnitName,
			"data_dir", cfg.DataDir)
	}
	supervisor := &executor.Supervisor{
		Registrations: store,
		ClientFactory: func(baseURL, token string) executor.ControlPlane {
			return controlplane.New(baseURL, token, cfg.ToolTimeout)
		},
		NewExecutor: func(workspaceID string, client executor.ControlPlane) *executor.Executor {
			return executor.New(client, &executor.ToolEngine{Registry: registry}, stateStore,
				workspace.New(cfg.WorkspaceRoot), executor.Options{
					DaemonInstance:        daemonInstance,
					Capacity:              cfg.Capacity,
					DisableRunClaims:      cfg.Capacity == 0,
					RunTimeout:            cfg.RunTimeout,
					IdleTimeout:           cfg.RunIdleTimeout,
					LogDir:                filepath.Join(cfg.DataDir, "logs"),
					McpDir:                filepath.Join(cfg.DataDir, "mcp"),
					DataDir:               cfg.DataDir,
					ConfigPath:            vdesktopConfigPath,
					VirtualDesktopEnabled: vdesktopEnabledFn,
					ShimDir:               shimDir,
					RealGit:               realGit,
					RealAgentDesktop:      realAgentDesktop,
					RealAgentBrowser:      realAgentBrowser,
					RuntimeHome:           filepath.Join(cfg.DataDir, "runtimes"),
					BundledTools:          bundledTools(cfg),
					NoUserSkills:          cfg.Desktop,
					Logger:                logger,
					Gate:                  gate,
					Version:               version,
				})
		},
		// Infra steps are claimed in parallel with run scheduling: cluster/node operations
		// don't consume tool concurrency.
		//
		// When the privileged executor unit is installed (`service install --infra-executor`),
		// infra steps are claimed by the root unit: with both processes claiming under the
		// same machine credential, the non-root main unit would grab install steps and fail.
		NewInfra: func(workspaceID, baseURL, token string) executor.Runner {
			// Cluster install/verify steps are Linux-only (k3s); other hosts must not claim them.
			if cfg.Official || privilegedInfra || runtime.GOOS != "linux" {
				return nil
			}
			return infraexec.New(controlplane.New(baseURL, token, cfg.ToolTimeout), infraexec.Options{
				DataDir: cfg.DataDir,
				Logger:  logger,
				Gate:    gate,
			})
		},
		// App builds are claimed in parallel with runs/infra: builds are long, so they
		// don't consume tool concurrency.
		NewBuild: func(workspaceID, baseURL, token string) executor.Runner {
			if cfg.Official {
				return nil
			}
			return buildexec.New(controlplane.New(baseURL, token, cfg.ToolTimeout), buildexec.Options{
				DataDir: cfg.DataDir,
				Logger:  logger,
				Gate:    gate,
			})
		},
		// Interactive terminals are claimed independently: a long shell does not delay runs
		// or builds, and a paused daemon update stops new shells.
		NewTerminal: func(workspaceID, baseURL, token string) executor.Runner {
			return terminal.New(controlplane.New(baseURL, token, cfg.ToolTimeout), terminal.Options{
				DataDir: cfg.DataDir,
				Logger:  logger,
				Gate:    gate,
			})
		},
		// On-demand remote browser/desktop relay for Bot takeover; official runtime hosts are excluded.
		NewBotStage: func(workspaceID, baseURL, token string) executor.Runner {
			if cfg.Official {
				return nil
			}
			return botstage.New(controlplane.New(baseURL, token, cfg.ToolTimeout), botstage.Options{
				DataDir:     cfg.DataDir,
				WorkspaceID: workspaceID,
				MaxSessions: 8,
				Logger:      logger,
				Gate:        gate,
			})
		},
		NewVDesktopPool: func(workspaceID, baseURL, token string) executor.Runner {
			if cfg.Official || vdesktopPoolMgr == nil {
				return nil
			}
			return vdesktop.NewPoolWorker(controlplane.New(baseURL, token, cfg.ToolTimeout), vdesktop.PoolWorkerOptions{
				WorkspaceID:    workspaceID,
				Manager:        vdesktopPoolMgr,
				Gate:           gate,
				Logger:         logger,
				MaxConcurrency: 8,
			})
		},
		Logger: logger,
	}
	executorCtx, stopExecutors := context.WithCancel(ctx)
	defer stopExecutors()
	go func() {
		if err := supervisor.Run(executorCtx); err != nil {
			logger.Error("executor_supervisor_failed", "error", err.Error())
		}
	}()

	if len(items) == 0 {
		// With no registrations no heartbeat will ever happen, so readiness degrades to
		// "process started and serving". Otherwise a new version would never become READY,
		// get restarted by systemd and roll back — and the old version can't start either.
		logger.Warn("daemon_ready_without_registrations",
			"detail", "本机没有空间登记；就绪判定不使用心跳确认")
		if updater != nil {
			updater.Ready()
		}
		notifyReady()
	}

	writeJSON(map[string]any{
		"state":           "ready",
		"version":         version,
		"pid":             os.Getpid(),
		"daemon_instance": daemonInstance,
		"data_dir":        cfg.DataDir,
		"workspace_root":  cfg.WorkspaceRoot,
		"registrations":   len(items),
		"tools":           tools.Summary(detections),
		"service_log":     cfg.LogFile,
		"update":          describeUpdater(updater),
		"note":            "heartbeat and execution scheduling run in parallel per registration",
	})
	return manager.Run(ctx)
}

// describeUpdater reports local update state; a nil controller means this install cannot run
// managed updates, as on Windows where a fixed binary is installed as a service.
func describeUpdater(updater *selfupdate.Controller) map[string]any {
	if updater == nil {
		return map[string]any{"managed": false, "reason": "manual_updates_only"}
	}
	return updater.Describe()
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

// runInfra runs the privileged infrastructure executor: it claims and executes only
// the fixed steps of /machines/infra-operations.
//
// It is started by the root unit generated by `service install --infra-executor`; the
// main daemon stays non-root, so tools, builds, run scheduling and model credentials
// never enter this process.
func runInfra(args []string) error {
	if len(args) > 0 {
		if args[0] == "run" {
			args = args[1:]
		} else if !strings.HasPrefix(args[0], "-") {
			return fmt.Errorf("usage: podgents daemon infra run --data-dir <dir> [--config <path>]")
		}
	}
	flags := flag.NewFlagSet("infra run", flag.ContinueOnError)
	configPath := flags.String("config", config.DefaultConfigPath(), "path to daemon config YAML")
	dataDir := flags.String("data-dir", "", "daemon data dir (overrides config)")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if runtime.GOOS != "linux" || os.Geteuid() != 0 {
		return fmt.Errorf("infra executor requires root on linux; install it with " +
			"`sudo podgents daemon service install --infra-executor`")
	}
	cfg, _, err := loadConfig(*configPath, *dataDir)
	if err != nil {
		return err
	}
	tools.DefaultPathResolver().InheritProcessPath()
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	// Separate from the main daemon's single-instance lock: each process has its own, so neither blocks the other.
	lockDir := filepath.Join(cfg.DataDir, "infra")
	if err := os.MkdirAll(lockDir, 0o700); err != nil {
		return fmt.Errorf("create infra dir: %w", err)
	}
	// A privileged executor is not a runtime Daemon: it keeps its own lock and stays out of the host registry.
	instance, holder, err := lifecycle.AcquireWithRegistry(lockDir, "", lifecycle.Metadata{
		Version: version, DataDir: cfg.DataDir,
	})
	if errors.Is(err, lifecycle.ErrAlreadyRunning) {
		writeJSON(map[string]any{"running": true, "error": "already_running", "holder": holder})
		return lifecycle.ErrAlreadyRunning
	}
	if err != nil {
		return err
	}
	defer func() { _ = instance.Release() }()

	// The privileged executor logs separately (0600), never mixed into the main daemon's tool logs.
	logger, closeLog, err := newLogger(filepath.Join(cfg.DataDir, "logs", "infra.log"), cfg.DataDir)
	if err != nil {
		return err
	}
	defer closeLog()
	logger.Info("infra_executor_ready", "data_dir", cfg.DataDir, "pid", os.Getpid())
	if err := service.RecordRunningVersion(cfg.DataDir, version); err != nil {
		logger.Warn("infra_version_record_failed", "error", err.Error())
	}
	// When started by the managed selector, commit the activation only once truly ready
	// (lock held, version recorded, about to claim steps): this way a new version that
	// crashes or hangs on startup rolls back within 3 attempts instead of being restarted forever by systemd.
	if statePath := strings.TrimSpace(os.Getenv("PODGENTS_DAEMON_INFRA_STATE")); statePath != "" {
		_ = selfupdate.MarkStarted(statePath, version)
		if err := selfupdate.MarkReady(statePath, version); err != nil {
			logger.Warn("infra_update_ready_failed", "error", err.Error())
		}
		notifyReady()
	}
	// Follow the main daemon's target version: the root unit doesn't heartbeat, so
	// data_dir/bin/target.json keeps them aligned.
	//
	// Only managed units start the watcher: an unmanaged infra unit is Restart=on-failure,
	// so "exit and wait for restart" would simply stop it. When unmanaged, the main
	// daemon's heartbeat still reports infra_version, so a lagging version stays visible
	// and following resumes automatically after migrating to a managed unit.
	gate := draingate.New()
	infraStatePath := service.ManagedInfraStatePath(cfg.DataDir)
	if _, err := os.Stat(infraStatePath); err == nil {
		go func() {
			if err := selfupdate.RunInfraWatcher(ctx, selfupdate.Options{
				DataDir:        cfg.DataDir,
				StatePath:      infraStatePath,
				RunningVersion: version,
				Gate:           gate,
				Logger:         logger,
			}); err != nil {
				logger.Error("infra_update_watcher_stopped", "error", err.Error())
			}
		}()
	} else {
		logger.Info("infra_update_watcher_disabled", "reason", "infra_unit_not_managed",
			"state", infraStatePath)
	}
	return runInfraLoops(ctx, registration.New(cfg.DataDir), cfg, logger, gate)
}

// runInfraLoops maintains one infra execution loop per registration: added and removed
// registrations take effect at runtime, and one failing workspace doesn't affect the others.
func runInfraLoops(ctx context.Context, store *registration.Store, cfg config.Config, logger *slog.Logger, gate *draingate.Gate) error {
	var mu sync.Mutex
	loops := map[string]context.CancelFunc{}
	syncLoops := func() {
		items, err := store.Load()
		if err != nil {
			logger.Warn("infra_registrations_load_failed", "error", err.Error())
			return
		}
		seen := map[string]bool{}
		for _, item := range items {
			if item.WorkspaceID == "" || item.MachineToken == "" || item.ControlPlaneURL == "" {
				continue
			}
			seen[item.WorkspaceID] = true
			mu.Lock()
			_, running := loops[item.WorkspaceID]
			mu.Unlock()
			if running {
				continue
			}
			loopCtx, cancel := context.WithCancel(ctx)
			mu.Lock()
			loops[item.WorkspaceID] = cancel
			mu.Unlock()
			worker := infraexec.New(controlplane.New(item.ControlPlaneURL, item.MachineToken, cfg.ToolTimeout),
				infraexec.Options{DataDir: cfg.DataDir, Logger: logger, Gate: gate})
			go func(workspaceID string) {
				logger.Info("infra_executor_workspace_started", "workspace_id", workspaceID)
				if err := worker.Run(loopCtx); err != nil {
					logger.Error("infra_executor_stopped_with_error", "workspace_id", workspaceID, "error", err.Error())
				}
				mu.Lock()
				delete(loops, workspaceID)
				mu.Unlock()
			}(item.WorkspaceID)
		}
		mu.Lock()
		for workspaceID, cancel := range loops {
			if !seen[workspaceID] {
				cancel()
				delete(loops, workspaceID)
				logger.Info("infra_executor_workspace_stopped", "workspace_id", workspaceID)
			}
		}
		mu.Unlock()
	}
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		syncLoops()
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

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

func writeJSON(value any) {
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	_ = encoder.Encode(value)
}

// runUpdate is the entry point for local update policy and state (no control-plane operations).
//
// Usage:
//
//	podgents daemon update status
//	podgents daemon update policy --mode auto|notify|off
//
// The policy is written back to daemon.yaml (atomic replace), never as an in-memory-only
// change: it must survive a restart, or upgrade behavior drifts across restarts.
func runUpdate(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: podgents daemon update status | policy --mode auto|notify|off [--config <path>]")
	}
	action := args[0]
	flags := flag.NewFlagSet("update "+action, flag.ContinueOnError)
	configPath := flags.String("config", config.DefaultConfigPath(), "path to daemon config YAML")
	dataDir := flags.String("data-dir", "", "daemon data dir (overrides config)")
	mode := flags.String("mode", "", "update policy: auto, notify or off")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	cfg, _, err := loadConfig(*configPath, *dataDir)
	if err != nil {
		return err
	}
	statePath := filepath.Join(cfg.DataDir, "bin", "state.json")
	controller := selfupdate.New(selfupdate.Options{
		DataDir:        cfg.DataDir,
		StatePath:      statePath,
		Policy:         cfg.Update,
		RunningVersion: version,
	})
	switch action {
	case "status":
		result := controller.Describe()
		result["config"] = *configPath
		writeJSON(result)
		return nil
	case "policy":
		target := strings.ToLower(strings.TrimSpace(*mode))
		switch target {
		case config.UpdateModeAuto, config.UpdateModeNotify, config.UpdateModeOff:
		default:
			return fmt.Errorf("--mode must be auto, notify or off (got %q)", *mode)
		}
		if target == config.UpdateModeAuto && runtime.GOOS == "windows" {
			return errors.New("Windows 安装使用固定二进制，不支持自动更新：请替换二进制后重启服务")
		}
		if err := writeUpdatePolicy(*configPath, target); err != nil {
			return err
		}
		writeJSON(map[string]any{"updated": true, "mode": target, "config": *configPath,
			"note": "Daemon 重启或下一次配置加载后生效"})
		return nil
	default:
		return fmt.Errorf("unknown update action %q (expected status or policy)", action)
	}
}

// writeUpdatePolicy atomically rewrites daemon.yaml, changing only the update.mode line
// (other content and comments preserved).
func writeUpdatePolicy(path, mode string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		data = nil
	}
	text := string(data)
	if strings.TrimSpace(text) == "" {
		text = "update:\n  mode: " + mode + "\n"
	} else if !strings.Contains(text, "update:") {
		text = strings.TrimRight(text, "\n") + "\n\nupdate:\n  mode: " + mode + "\n"
	} else {
		lines := strings.Split(text, "\n")
		inUpdate := false
		replaced := false
		for index, line := range lines {
			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(trimmed, "update:") && !strings.HasPrefix(trimmed, "update_") {
				inUpdate = true
				continue
			}
			if inUpdate {
				if strings.HasPrefix(trimmed, "mode:") {
					indent := line[:len(line)-len(strings.TrimLeft(line, " \t"))]
					lines[index] = indent + "mode: " + mode
					replaced = true
					break
				}
				if trimmed != "" && !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "\t") {
					// Leaving the update section: insert a mode line at its end.
					lines = append(lines[:index], append([]string{"  mode: " + mode}, lines[index:]...)...)
					replaced = true
					break
				}
			}
		}
		if !replaced {
			lines = append(lines, "  mode: "+mode)
		}
		text = strings.Join(lines, "\n")
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	// Preserve the original file mode: a system install's daemon.yaml is written by root
	// and read by the service account (0644), so overwriting with 0600 would make the next
	// service start fail with "permission denied". New files are created 0644; the config
	// itself holds no tokens (those live in data_dir/registrations.json, 0600).
	fileMode := os.FileMode(0o644)
	if info, err := os.Stat(path); err == nil {
		fileMode = info.Mode().Perm()
	}
	temp := path + ".tmp"
	if err := os.WriteFile(temp, []byte(text), fileMode); err != nil {
		return err
	}
	if err := os.Chmod(temp, fileMode); err != nil {
		_ = os.Remove(temp)
		return err
	}
	return os.Rename(temp, path)
}

// bootstrapManaged initializes the version selector needed for managed upgrades.
//
// It does two things: copy the current binary into versions/ as the "current version",
// then write the initial state.json. An existing selector is never overwritten — that
// would wipe the rollback target and quarantine list.
func bootstrapManaged(dataDir, runningVersion, executable string, withInfra bool) error {
	dir := filepath.Join(dataDir, "bin", "versions", selfupdate.NormalizeVersionName(runningVersion)+"-initial")
	dest := filepath.Join(dir, "podgents")
	statePath := filepath.Join(dataDir, "bin", "state.json")
	infraStatePath := service.ManagedInfraStatePath(dataDir)

	// Leave an existing selector untouched: a reinstall must not wipe the rollback target and quarantine list.
	needMain := !exists(statePath)
	needInfra := withInfra && !exists(infraStatePath)
	if !needMain && !needInfra {
		return nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create managed version dir: %w", err)
	}
	if !exists(dest) {
		if err := copyExecutable(executable, dest); err != nil {
			return fmt.Errorf("stage current binary: %w", err)
		}
	}
	if needMain {
		if err := selfupdate.InitializeState(statePath, dest); err != nil {
			return fmt.Errorf("initialize update state: %w", err)
		}
	}
	if needInfra {
		// Both units share one versions/: before the first activation they point at the
		// same binary; during upgrades their selectors advance independently, each
		// rolling back on its own failure.
		if err := selfupdate.InitializeState(infraStatePath, dest); err != nil {
			return fmt.Errorf("initialize privileged executor update state: %w", err)
		}
	}
	return nil
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func copyExecutable(source, dest string) error {
	input, err := os.Open(source)
	if err != nil {
		return err
	}
	defer func() { _ = input.Close() }()
	temp := dest + ".tmp"
	output, err := os.OpenFile(temp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(output, input); err != nil {
		_ = output.Close()
		_ = os.Remove(temp)
		return err
	}
	if err := output.Sync(); err != nil {
		_ = output.Close()
		_ = os.Remove(temp)
		return err
	}
	if err := output.Close(); err != nil {
		_ = os.Remove(temp)
		return err
	}
	return os.Rename(temp, dest)
}

// startReadinessWatchdog is the managed readiness watchdog.
//
// systemd has TimeoutStartSec as a backstop; launchd doesn't. A new version stuck in
// startup (registration failure, unreachable platform, unreadable config) would stay
// "running but not ready", neither rolling back nor reporting an error. The process
// handles it itself: a pending version that isn't ready in time exits non-zero so the
// service manager restarts it and counts attempts; the selector rolls back on the 3rd.
func startReadinessWatchdog(ctx context.Context, updater *selfupdate.Controller, logger *slog.Logger) {
	if updater == nil {
		return
	}
	pending := updater.PendingVersion()
	if pending == "" || pending != version {
		return
	}
	go func() {
		timer := time.NewTimer(120 * time.Second)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		case <-readyPoll(ctx, updater):
			return
		}
		if updater.ReadySignal() {
			return
		}
		logger.Error("update_readiness_timeout",
			"detail", "待验证版本 120s 内未完成登记并确认心跳，按未就绪退出以触发回退",
			"target", pending)
		notifyStopping()
		os.Exit(1)
	}()
}

// readyPoll checks the ready signal once per second; a cancelled ctx means the process is shutting down normally.
func readyPoll(ctx context.Context, updater *selfupdate.Controller) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			if updater.ReadySignal() {
				close(done)
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	return done
}
