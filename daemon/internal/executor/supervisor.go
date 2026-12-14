package executor

import (
	"context"
	"log/slog"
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

// Supervisor reloads workspace bindings independently when registrations change.
type Supervisor struct {
	Registrations *registration.Store
	ClientFactory ClientFactory
	// NewExecutor is injected by the caller with the engine, directory layout and parameters;
	// workspaceID scopes recovery and result submission in the shared attempt ledger.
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

	// Only the reload loop writes these maps. Workers signal completion to their own generation.
	loops map[string]*workspaceLoop
}

type workspaceLoop struct {
	fingerprint [32]byte
	ctx         context.Context
	cancel      context.CancelFunc
	done        chan struct{}
	workers     map[string]<-chan struct{}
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
	s.loops = make(map[string]*workspaceLoop)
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
		id := item.WorkspaceID
		seen[id] = true
		loop := s.loops[id]
		fingerprint := item.Fingerprint()
		if loop == nil || loop.ctx.Err() != nil || loop.fingerprint != fingerprint {
			var previous <-chan struct{}
			if loop != nil {
				loop.cancel()
				previous = loop.done
			}
			client := s.ClientFactory(item.ControlPlaneURL, item.MachineToken)
			executor := s.NewExecutor(id, client)
			if executor == nil {
				continue
			}
			executor.workspaceID = id
			loopCtx, cancel := context.WithCancel(ctx)
			loop = &workspaceLoop{
				fingerprint: fingerprint, ctx: loopCtx, cancel: cancel,
				done: make(chan struct{}), workers: make(map[string]<-chan struct{}),
			}
			s.loops[id] = loop
			go func() {
				defer close(loop.done)
				defer cancel()
				// Startup reconciles the local attempt ledger. Let the previous executor
				// finish its runs first, without blocking other workspaces or relays.
				if previous != nil {
					<-previous
				}
				if loopCtx.Err() != nil {
					return
				}
				s.Logger.Info("executor_started", "workspace_id", id)
				if err := executor.Run(loopCtx); err != nil {
					s.Logger.Error("executor_stopped_with_error", "workspace_id", id, "error", err.Error())
				}
			}()
		}
		s.ensureWorker(loop, item, "infra_executor", s.NewInfra)
		s.ensureWorker(loop, item, "build_executor", s.NewBuild)
		s.ensureWorker(loop, item, "terminal_executor", s.NewTerminal)
		s.ensureWorker(loop, item, "bot_stage_executor", s.NewBotStage)
		s.ensureWorker(loop, item, "vdesktop_pool_worker", s.NewVDesktopPool)
	}
	for id, loop := range s.loops {
		if !seen[id] {
			if loop.ctx.Err() == nil {
				loop.cancel()
				s.Logger.Info("executor_stopped", "workspace_id", id)
			}
			select {
			case <-loop.done:
				delete(s.loops, id)
			default:
			}
		}
	}
}

// A worker exit is retried on the next registration reload, not in a tight loop
// with a rejected credential. Other workers and active runs stay independent.
func (s *Supervisor) ensureWorker(loop *workspaceLoop, item registration.Registration, name string, factory func(string, string, string) Runner) {
	if factory == nil {
		return
	}
	if done, ok := loop.workers[name]; ok {
		select {
		case <-done:
		default:
			return
		}
	}
	id := item.WorkspaceID
	worker := factory(id, item.ControlPlaneURL, item.MachineToken)
	if worker == nil {
		loop.workers[name] = nil // Disabled for this registration.
		return
	}
	done := make(chan struct{})
	loop.workers[name] = done
	go func() {
		defer close(done)
		s.Logger.Info(name+"_started", "workspace_id", id)
		if err := worker.Run(loop.ctx); err != nil {
			s.Logger.Error(name+"_stopped_with_error", "workspace_id", id, "error", err.Error())
		}
	}()
}

func (s *Supervisor) stopAll() {
	for _, loop := range s.loops {
		loop.cancel()
	}
	s.loops = nil
}

var (
	errRegistrationStoreRequired = errorString("executor: registration store is required")
	errExecutorFactoryRequired   = errorString("executor: NewExecutor is required")
)

type errorString string

func (e errorString) Error() string { return string(e) }
