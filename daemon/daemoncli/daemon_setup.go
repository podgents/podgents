package daemoncli

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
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
	"github.com/podgents/podgents/daemon/internal/registration"
	"github.com/podgents/podgents/daemon/internal/service"
	"github.com/podgents/podgents/daemon/internal/terminal"
	"github.com/podgents/podgents/daemon/internal/toolchain"
	"github.com/podgents/podgents/daemon/internal/vdesktop"
	"github.com/podgents/podgents/daemon/internal/workspace"
	"github.com/podgents/podgents/daemon/repocache"
)

type daemonShims struct {
	executable       string
	execErr          error
	realGit          string
	shimDir          string
	realAgentDesktop string
	realAgentBrowser string
}

// prepareDaemonShims installs PATH shims for git repo caching and desktop foreground approval.
func prepareDaemonShims(cfg config.Config, logger *slog.Logger) daemonShims {
	out := daemonShims{}
	out.realGit, _ = exec.LookPath("git")
	out.executable, out.execErr = os.Executable()
	binDir := filepath.Join(cfg.DataDir, "bin")

	if out.realGit != "" {
		if out.execErr != nil {
			logger.Warn("repo_shim_unavailable", "error", out.execErr.Error())
		} else if dir, err := repocache.EnsureGitShim(binDir, out.executable); err != nil {
			logger.Warn("repo_shim_unavailable", "error", err.Error())
		} else {
			out.shimDir = dir
			logger.Info("repo_shim_ready", "dir", dir, "git", out.realGit)
		}
	}

	if strings.TrimSpace(os.Getenv(desktopgate.EnvURL)) != "" && strings.TrimSpace(os.Getenv(desktopgate.EnvToken)) != "" {
		if resolved, err := desktopgate.ResolveRealBinary("", os.Getenv("PATH")); err == nil {
			out.realAgentDesktop = resolved
		}
		if resolved, err := desktopgate.ResolveRealBrowserBinary("", os.Getenv("PATH")); err == nil {
			out.realAgentBrowser = resolved
		}
		if out.execErr != nil {
			logger.Warn("desktop_shim_unavailable", "error", out.execErr.Error())
		} else {
			if dir, err := desktopgate.EnsureShim(binDir, out.executable); err != nil {
				logger.Warn("desktop_shim_unavailable", "error", err.Error())
			} else {
				out.shimDir = dir
				logger.Info("desktop_shim_ready", "dir", dir)
			}
			if dir, err := desktopgate.EnsureBrowserShim(binDir, out.executable); err != nil {
				logger.Warn("browser_shim_unavailable", "error", err.Error())
			} else {
				if out.shimDir == "" {
					out.shimDir = dir
				}
				logger.Info("browser_shim_ready", "dir", dir)
			}
		}
	}
	return out
}

type vdesktopHooks struct {
	configPath string
	mgr        *vdesktop.Manager
	poolMgr    *vdesktop.PoolManager
	statusFn   func(context.Context) *v1.VirtualDesktopStatus
	poolReport func(context.Context, string) *v1.VirtualDesktopPoolStatus
	poolOffer  func(string, *v1.VirtualDesktopPoolConfig)
	enabledFn  func() bool
	cleanup    func()
}

// setupVirtualDesktop initializes local virtual desktop management and pool hooks.
func setupVirtualDesktop(ctx context.Context, cfg config.Config, shims *daemonShims, logger *slog.Logger) vdesktopHooks {
	binDir := filepath.Join(cfg.DataDir, "bin")
	cfgPath := firstNonEmpty(os.Getenv("PODGENTS_DAEMON_CONFIG"), filepath.Join(cfg.DataDir, "daemon.yaml"))
	loadCfg := func() (vdesktop.Config, bool) {
		reloaded, err := config.Load(cfgPath)
		if err == nil {
			return reloaded.VirtualDesktop, true
		}
		if errors.Is(err, os.ErrNotExist) {
			return cfg.VirtualDesktop, true
		}
		return vdesktop.Config{}, false
	}
	initial := cfg.VirtualDesktop
	if loaded, ok := loadCfg(); ok {
		initial = loaded
	}
	if !cfg.Official && shims.execErr == nil {
		if initial.Enabled {
			if dir, err := vdesktop.EnsureShim(binDir, shims.executable); err == nil && shims.shimDir == "" {
				shims.shimDir = dir
			}
		} else {
			vdesktop.RemoveShim(binDir)
		}
	}

	hooks := vdesktopHooks{configPath: cfgPath, cleanup: func() {}}
	if !cfg.Official {
		if m, err := vdesktop.NewManager(vdesktop.ManagerOptions{
			DataDir:        cfg.DataDir,
			WorkspaceMount: cfg.WorkspaceRoot,
			Config:         initial,
			ConfigLoader:   loadCfg,
			SelfBinary:     shims.executable,
			Logger:         logger,
		}); err != nil {
			logger.Warn("vdesktop_manager_init_failed", "error", err.Error())
		} else {
			hooks.mgr = m
			go m.RunIdleLoop(ctx)
			hooks.cleanup = func() {
				if st, ok := vdesktop.ReadState(cfg.DataDir); ok && st.State == v1.VirtualDesktopStateRunning {
					stopCtx, stopCancel := context.WithTimeout(context.Background(), 10*time.Second)
					_, _ = m.Stop(stopCtx)
					stopCancel()
				}
			}
		}
		hooks.poolMgr = vdesktop.NewPoolManager(vdesktop.PoolManagerOptions{
			DataDir: cfg.DataDir,
			Logger:  logger,
		})
	}

	hooks.poolReport = func(beatCtx context.Context, workspaceID string) *v1.VirtualDesktopPoolStatus {
		if cfg.Official || hooks.poolMgr == nil {
			return nil
		}
		return hooks.poolMgr.Report(beatCtx, workspaceID)
	}
	hooks.poolOffer = func(workspaceID string, desired *v1.VirtualDesktopPoolConfig) {
		if cfg.Official || hooks.poolMgr == nil {
			return
		}
		hooks.poolMgr.OfferConfig(workspaceID, desired)
	}
	hooks.statusFn = func(beatCtx context.Context) *v1.VirtualDesktopStatus {
		if cfg.Official || hooks.mgr == nil {
			return nil
		}
		pub := hooks.mgr.HeartbeatStatus(beatCtx, hooks.poolMgr.HeartbeatDockerProbe)
		return &pub
	}
	hooks.enabledFn = func() bool {
		if cfg.Official {
			return false
		}
		liveCfg := cfg.VirtualDesktop
		if loaded, ok := loadCfg(); ok {
			liveCfg = loaded
		}
		if shims.execErr == nil && liveCfg.Enabled {
			_, _ = vdesktop.EnsureShim(binDir, shims.executable)
		}
		return liveCfg.Enabled
	}
	return hooks
}

// buildExecutorSupervisor wires all per-registration workers managed by the daemon supervisor.
func buildExecutorSupervisor(
	cfg config.Config,
	store *registration.Store,
	stateStore *executor.Store,
	registry *toolchain.Registry,
	daemonInstance string,
	shims daemonShims,
	vd vdesktopHooks,
	gate *draingate.Gate,
	logger *slog.Logger,
) *executor.Supervisor {
	privilegedInfra := service.InfraExecutorInstalled(cfg.DataDir)
	if privilegedInfra {
		logger.Info("infra_executor_managed_externally", "unit", service.InfraUnitName, "data_dir", cfg.DataDir)
	}
	return &executor.Supervisor{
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
					ConfigPath:            vd.configPath,
					VirtualDesktopEnabled: vd.enabledFn,
					ShimDir:               shims.shimDir,
					RealGit:               shims.realGit,
					RealAgentDesktop:      shims.realAgentDesktop,
					RealAgentBrowser:      shims.realAgentBrowser,
					RuntimeHome:           filepath.Join(cfg.DataDir, "runtimes"),
					BundledTools:          bundledTools(cfg),
					NoUserSkills:          cfg.Desktop,
					Logger:                logger,
					Gate:                  gate,
					Version:               version,
				})
		},
		NewInfra: func(workspaceID, baseURL, token string) executor.Runner {
			if cfg.Official || privilegedInfra || runtime.GOOS != "linux" {
				return nil
			}
			return infraexec.New(controlplane.New(baseURL, token, cfg.ToolTimeout), infraexec.Options{
				DataDir: cfg.DataDir, Logger: logger, Gate: gate,
			})
		},
		NewBuild: func(workspaceID, baseURL, token string) executor.Runner {
			if cfg.Official {
				return nil
			}
			return buildexec.New(controlplane.New(baseURL, token, cfg.ToolTimeout), buildexec.Options{
				DataDir: cfg.DataDir, Logger: logger, Gate: gate,
			})
		},
		NewTerminal: func(workspaceID, baseURL, token string) executor.Runner {
			return terminal.New(controlplane.New(baseURL, token, cfg.ToolTimeout), terminal.Options{
				DataDir: cfg.DataDir, Logger: logger, Gate: gate,
			})
		},
		NewBotStage: func(workspaceID, baseURL, token string) executor.Runner {
			if cfg.Official {
				return nil
			}
			return botstage.New(controlplane.New(baseURL, token, cfg.ToolTimeout), botstage.Options{
				DataDir: cfg.DataDir, WorkspaceID: workspaceID, MaxSessions: 8, Logger: logger, Gate: gate,
			})
		},
		NewVDesktopPool: func(workspaceID, baseURL, token string) executor.Runner {
			if cfg.Official || vd.poolMgr == nil {
				return nil
			}
			return vdesktop.NewPoolWorker(controlplane.New(baseURL, token, cfg.ToolTimeout), vdesktop.PoolWorkerOptions{
				WorkspaceID: workspaceID, Manager: vd.poolMgr, Gate: gate, Logger: logger, MaxConcurrency: 8,
			})
		},
		Logger: logger,
	}
}
