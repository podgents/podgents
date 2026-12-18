package daemoncli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"github.com/podgents/podgents/daemon/internal/config"
	"github.com/podgents/podgents/daemon/internal/draingate"
	"github.com/podgents/podgents/daemon/internal/executor"
	"github.com/podgents/podgents/daemon/internal/ledger"
	"github.com/podgents/podgents/daemon/internal/lifecycle"
	"github.com/podgents/podgents/daemon/internal/metrics"
	"github.com/podgents/podgents/daemon/internal/registration"
	daemonruntime "github.com/podgents/podgents/daemon/internal/runtime"
	"github.com/podgents/podgents/daemon/internal/selfupdate"
	"github.com/podgents/podgents/daemon/internal/service"
	"github.com/podgents/podgents/daemon/internal/toolchain"
	"github.com/podgents/podgents/daemon/internal/tools"
	"github.com/podgents/podgents/daemon/internal/workspace"
)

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
		cfg.Update.Mode = config.UpdateModeOff
	}
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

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

	tools.DefaultPathResolver().InheritProcessPath()
	shims := prepareDaemonShims(cfg, logger)
	vd := setupVirtualDesktop(ctx, cfg, &shims, logger)
	defer vd.cleanup()

	logger.Info("daemon_started",
		"version", version, "data_dir", cfg.DataDir, "capacity", cfg.Capacity,
		"heartbeat", cfg.Heartbeat.String(),
		"tool_timeout", cfg.ToolTimeout.String(),
		"run_timeout", cfg.RunTimeout.String(),
		"run_idle_timeout", cfg.RunIdleTimeout.String())

	if removed, err := toolchain.SweepMcpConfigDir(filepath.Join(cfg.DataDir, "mcp")); err != nil {
		logger.Warn("mcp_config_sweep_failed", "error", err.Error())
	} else if removed > 0 {
		logger.Info("mcp_config_swept", "removed", removed)
	}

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
	var updater *selfupdate.Controller
	if runtime.GOOS != "windows" {
		updater = selfupdate.New(selfupdate.Options{
			DataDir:        cfg.DataDir,
			Policy:         cfg.Update,
			RunningVersion: version,
			Gate:           gate,
			Logger:         logger,
			OnActivate: func() {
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
		VirtualDesktopStatus:     vd.statusFn,
		VirtualDesktopPoolReport: vd.poolReport,
		VirtualDesktopPoolOffer:  vd.poolOffer,
		OnReady: func() {
			if updater != nil {
				updater.Ready()
			}
			notifyReady()
		},
	}

	detections := manager.ProbeTools(ctx)
	stateStore, err := executor.NewStore(cfg.DataDir)
	if err != nil {
		return err
	}
	registry := newRegistry(cfg)
	hostname, _ := os.Hostname()
	daemonInstance := fmt.Sprintf("%s-%d", firstNonEmpty(hostname, "daemon"), os.Getpid())

	supervisor := buildExecutorSupervisor(cfg, store, stateStore, registry, daemonInstance, shims, vd, gate, logger)
	executorCtx, stopExecutors := context.WithCancel(ctx)
	defer stopExecutors()
	go func() {
		if err := supervisor.Run(executorCtx); err != nil {
			logger.Error("executor_supervisor_failed", "error", err.Error())
		}
	}()

	if len(items) == 0 {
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
