package executor

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/podgents/podgents/daemon/internal/registration"
)

// ClientFactory builds a control-plane client for a workspace registration, carrying that registration's machine credentials.
type ClientFactory func(baseURL, machineToken string) ControlPlane

// Runner is a cancelable long-running loop (run scheduling or infrastructure execution).
type Runner interface {
	Run(ctx context.Context) error
}

// InfraFactory builds an infrastructure execution loop for a workspace registration; it shares the
// registration and credentials with run scheduling, but the two do not block each other: one
// failing does not stop the other.
type InfraFactory func(workspaceID, baseURL, machineToken string) Runner

// BuildFactory builds an app build execution loop for a workspace registration; it shares the
// registration and credentials with run scheduling and infrastructure execution, and neither
// blocks the other.
type BuildFactory func(workspaceID, baseURL, machineToken string) Runner

// TerminalFactory builds the interactive terminal loop for a workspace registration; terminals
// claim independently so a long shell does not delay runs, builds or infra steps.
type TerminalFactory func(workspaceID, baseURL, machineToken string) Runner

// BotStageFactory builds the on-demand remote browser/desktop relay loop for a workspace registration.
type BotStageFactory func(workspaceID, baseURL, machineToken string) Runner

// Supervisor maintains one executor loop per workspace from the registration file: adding or
// removing registrations takes effect while running, and disconnecting or unregistering one
// workspace does not affect the others.
type Supervisor struct {
	Registrations *registration.Store
	ClientFactory ClientFactory
	// NewExecutor is injected by the caller with the engine, directory layout and parameters;
	// workspaceID is only used for logging and naming.
	NewExecutor func(workspaceID string, client ControlPlane) *Executor
	// NewInfra is optional: builds the infrastructure step execution loop.
	NewInfra InfraFactory
	// NewBuild is optional: builds the app build execution loop.
	NewBuild BuildFactory
	// NewTerminal is optional: builds the interactive terminal loop.
	NewTerminal TerminalFactory
	// NewBotStage is optional: builds the on-demand remote browser/desktop relay loop.
	NewBotStage BotStageFactory
	// NewVDesktopPool is optional: builds the remote virtual desktop pool command worker.
	NewVDesktopPool BotStageFactory
	Logger          *slog.Logger
	// ReloadInterval is the interval for re-reading the registration file.
	ReloadInterval time.Duration

	mu    sync.Mutex
	loops map[string]context.CancelFunc
}

// Run blocks until ctx is canceled.
func (s *Supervisor) Run(ctx context.Context) error {
	if s.Registrations == nil {
		return errRegistrationStoreRequired
	}
	if s.NewExecutor == nil {
		return errExecutorFactoryRequired
	}
	if s.ReloadInterval <= 0 {
		s.ReloadInterval = 10 * time.Second
	}
	if s.Logger == nil {
		s.Logger = slog.Default()
	}
	s.mu.Lock()
	s.loops = map[string]context.CancelFunc{}
	s.mu.Unlock()
	defer s.stopAll()

	ticker := time.NewTicker(s.ReloadInterval)
	defer ticker.Stop()
	for {
		s.sync(ctx)
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

func (s *Supervisor) sync(ctx context.Context) {
	items, err := s.Registrations.Load()
	if err != nil {
		s.Logger.Error("executor_load_registrations_failed", "error", err.Error())
		return
	}
	seen := map[string]bool{}
	for _, item := range items {
		if item.WorkspaceID == "" || item.MachineToken == "" || item.ControlPlaneURL == "" {
			continue
		}
		seen[item.WorkspaceID] = true
		s.mu.Lock()
		_, running := s.loops[item.WorkspaceID]
		s.mu.Unlock()
		if running {
			continue
		}
		client := s.ClientFactory(item.ControlPlaneURL, item.MachineToken)
		executor := s.NewExecutor(item.WorkspaceID, client)
		if executor == nil {
			continue
		}
		loopCtx, cancel := context.WithCancel(ctx)
		s.mu.Lock()
		s.loops[item.WorkspaceID] = cancel
		s.mu.Unlock()
		go func(workspaceID string) {
			s.Logger.Info("executor_started", "workspace_id", workspaceID)
			if err := executor.Run(loopCtx); err != nil {
				s.Logger.Error("executor_stopped_with_error", "workspace_id", workspaceID, "error", err.Error())
			}
			s.mu.Lock()
			delete(s.loops, workspaceID)
			s.mu.Unlock()
			cancel()
		}(item.WorkspaceID)
		if s.NewInfra != nil {
			infra := s.NewInfra(item.WorkspaceID, item.ControlPlaneURL, item.MachineToken)
			if infra != nil {
				go func(workspaceID string) {
					s.Logger.Info("infra_executor_started", "workspace_id", workspaceID)
					if err := infra.Run(loopCtx); err != nil {
						s.Logger.Error("infra_executor_stopped_with_error", "workspace_id", workspaceID, "error", err.Error())
					}
				}(item.WorkspaceID)
			}
		}
		if s.NewBuild != nil {
			build := s.NewBuild(item.WorkspaceID, item.ControlPlaneURL, item.MachineToken)
			if build != nil {
				go func(workspaceID string) {
					s.Logger.Info("build_executor_started", "workspace_id", workspaceID)
					if err := build.Run(loopCtx); err != nil {
						s.Logger.Error("build_executor_stopped_with_error", "workspace_id", workspaceID, "error", err.Error())
					}
				}(item.WorkspaceID)
			}
		}
		if s.NewTerminal != nil {
			terminalLoop := s.NewTerminal(item.WorkspaceID, item.ControlPlaneURL, item.MachineToken)
			if terminalLoop != nil {
				go func(workspaceID string) {
					s.Logger.Info("terminal_executor_started", "workspace_id", workspaceID)
					if err := terminalLoop.Run(loopCtx); err != nil {
						s.Logger.Error("terminal_executor_stopped_with_error", "workspace_id", workspaceID, "error", err.Error())
					}
				}(item.WorkspaceID)
			}
		}
		if s.NewBotStage != nil {
			stageLoop := s.NewBotStage(item.WorkspaceID, item.ControlPlaneURL, item.MachineToken)
			if stageLoop != nil {
				go func(workspaceID string) {
					s.Logger.Info("bot_stage_executor_started", "workspace_id", workspaceID)
					if err := stageLoop.Run(loopCtx); err != nil {
						s.Logger.Error("bot_stage_executor_stopped_with_error", "workspace_id", workspaceID, "error", err.Error())
					}
				}(item.WorkspaceID)
			}
		}
		if s.NewVDesktopPool != nil {
			poolLoop := s.NewVDesktopPool(item.WorkspaceID, item.ControlPlaneURL, item.MachineToken)
			if poolLoop != nil {
				go func(workspaceID string) {
					s.Logger.Info("vdesktop_pool_worker_started", "workspace_id", workspaceID)
					if err := poolLoop.Run(loopCtx); err != nil {
						s.Logger.Error("vdesktop_pool_worker_stopped_with_error", "workspace_id", workspaceID, "error", err.Error())
					}
				}(item.WorkspaceID)
			}
		}
	}
	s.mu.Lock()
	for workspaceID, cancel := range s.loops {
		if !seen[workspaceID] {
			// Unregistering only stops this workspace's execution loop; other registrations are unaffected.
			cancel()
			delete(s.loops, workspaceID)
			s.Logger.Info("executor_stopped", "workspace_id", workspaceID)
		}
	}
	s.mu.Unlock()
}

func (s *Supervisor) stopAll() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, cancel := range s.loops {
		cancel()
	}
	s.loops = map[string]context.CancelFunc{}
}

var (
	errRegistrationStoreRequired = errorString("executor: registration store is required")
	errExecutorFactoryRequired   = errorString("executor: NewExecutor is required")
)

type errorString string

func (e errorString) Error() string { return string(e) }
