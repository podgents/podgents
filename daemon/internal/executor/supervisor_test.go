package executor

import (
	"context"
	"log/slog"
	"net/http"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/daemon/internal/botstage"
	"github.com/podgents/podgents/daemon/internal/controlplane"
	"github.com/podgents/podgents/daemon/internal/registration"
	"github.com/podgents/podgents/daemon/internal/vdesktop"
	"github.com/podgents/podgents/daemon/internal/workspace"
)

type supervisorRunner func(context.Context) error

func (f supervisorRunner) Run(ctx context.Context) error { return f(ctx) }

func testSupervisor(t *testing.T) *Supervisor {
	t.Helper()
	dir := t.TempDir()
	store, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	return &Supervisor{
		Registrations: registration.New(dir),
		Logger:        slog.New(slog.DiscardHandler),
		loops:         make(map[string]*workspaceLoop),
		ClientFactory: func(_, _ string) ControlPlane { return &fakeControlPlane{} },
		NewExecutor: func(_ string, cp ControlPlane) *Executor {
			return New(cp, nil, store, workspace.Layout{}, Options{DisableRunClaims: true})
		},
	}
}

func TestSupervisorReloadsOnlyChangedBindings(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := testSupervisor(t)
		defer s.stopAll()
		ctx := t.Context()
		item := registration.Registration{WorkspaceID: "a", MachineID: "m", ControlPlaneURL: "https://first.test", MachineToken: "first"}
		other := item
		other.WorkspaceID = "b"
		if err := s.Registrations.Upsert(other); err != nil {
			t.Fatal(err)
		}
		var starts int
		s.NewTerminal = func(id, url, token string) Runner {
			starts++
			if id == "a" && (url != item.ControlPlaneURL || token != item.MachineToken) {
				t.Fatal("factory received stale binding")
			}
			return supervisorRunner(func(ctx context.Context) error { <-ctx.Done(); return nil })
		}
		reload := func() {
			t.Helper()
			if err := s.Registrations.Upsert(item); err != nil {
				t.Fatal(err)
			}
			s.sync(ctx)
			synctest.Wait()
		}
		reload()
		a, b := s.loops["a"], s.loops["b"]
		item.State = "active"
		item.LastHeartbeatAt = new(time.Now())
		reload()
		if starts != 2 || s.loops["a"] != a {
			t.Fatal("heartbeat restarted a worker")
		}
		item.MachineToken = "second"
		reload()
		rotated := s.loops["a"]
		if starts != 3 || a.ctx.Err() == nil || rotated == a || rotated.ctx.Err() != nil {
			t.Fatal("token rotation did not replace the old generation")
		}
		item.ControlPlaneURL = "https://second.test"
		reload()
		s.sync(ctx) // A late exit of the old executor must not evict its replacement.
		if starts != 4 || rotated.ctx.Err() == nil || s.loops["a"].ctx.Err() != nil {
			t.Fatal("URL change did not leave exactly one active generation")
		}
		if err := s.Registrations.Remove("a"); err != nil {
			t.Fatal(err)
		}
		s.sync(ctx)
		synctest.Wait()
		s.sync(ctx)
		if s.loops["a"] != nil || s.loops["b"] != b || b.ctx.Err() != nil {
			t.Fatal("unregister did not preserve the other workspace")
		}
	})
}

func TestRestartLeavesOtherWorkspacesAttemptsAlone(t *testing.T) {
	client := &fakeControlPlane{}
	executor, store := newTestExecutor(t, client, nil)
	executor.workspaceID = "a"
	for _, id := range []string{"running", "pending"} {
		if err := store.SaveAttempt(AttemptRecord{WorkspaceID: "b", AttemptID: id, RunID: id}); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.FinishAttempt("pending", v1.RunResultRequest{AttemptID: "pending"}); err != nil {
		t.Fatal(err)
	}
	executor.recoverLocalAttempts(t.Context())
	executor.submitPending(t.Context())
	if len(client.reconciles) != 0 || len(client.results) != 0 {
		t.Fatal("restarted executor processed another workspace's ledger")
	}
}

// One claim is still blocked when its sibling receives a 401.
type rejectedRelay struct {
	*controlplane.Client
	calls     atomic.Int32
	rejection error
}

func (c *rejectedRelay) claim(ctx context.Context) error {
	if c.calls.Add(1) == 1 {
		<-ctx.Done()
		return ctx.Err()
	}
	return c.rejection
}

func (c *rejectedRelay) ClaimBotStage(ctx context.Context, _ time.Duration) (*controlplane.BotStageSession, error) {
	return nil, c.claim(ctx)
}

func (c *rejectedRelay) ClaimVDesktopCommand(ctx context.Context, _ time.Duration) (*v1.VirtualDesktopCommand, error) {
	return nil, c.claim(ctx)
}

func TestSupervisorRetriesRejectedRelaysWithoutRestartingRuns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := testSupervisor(t)
		defer s.stopAll()
		if err := s.Registrations.Upsert(registration.Registration{WorkspaceID: "a", ControlPlaneURL: "https://test", MachineToken: "token"}); err != nil {
			t.Fatal(err)
		}
		var stage, pool int
		check := func(worker Runner, rejection error) Runner {
			return supervisorRunner(func(ctx context.Context) error {
				err := worker.Run(ctx)
				if err != rejection {
					t.Errorf("worker returned %v, want %v", err, rejection)
				}
				return err
			})
		}
		s.NewBotStage = func(_, _, _ string) Runner {
			stage++
			cp := &rejectedRelay{rejection: &controlplane.Error{Status: http.StatusUnauthorized, Code: v1.ErrUnauthorized, Details: map[string]any{"reason": "machine_credential_expired"}}}
			return check(botstage.New(cp, botstage.Options{MaxSessions: 2}), cp.rejection)
		}
		s.NewVDesktopPool = func(_, _, _ string) Runner {
			pool++
			cp := &rejectedRelay{rejection: &controlplane.Error{Status: http.StatusUnauthorized}}
			return check(vdesktop.NewPoolWorker(cp, vdesktop.PoolWorkerOptions{Manager: &vdesktop.PoolManager{}, MaxConcurrency: 2}), cp.rejection)
		}
		s.sync(t.Context())
		synctest.Wait()
		loop := s.loops["a"]
		if stage != 1 || pool != 1 || loop.ctx.Err() != nil {
			t.Fatal("unexpected retry before registration reload")
		}
		s.sync(t.Context())
		synctest.Wait()
		if stage != 2 || pool != 2 || s.loops["a"] != loop || loop.ctx.Err() != nil {
			t.Fatal("only the rejected relays should restart on reload")
		}
	})
}
