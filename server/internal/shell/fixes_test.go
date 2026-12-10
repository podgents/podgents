package shell

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestDesktopMachineShellAndDetachedClusterRejected(t *testing.T) {
	fixture := newShellFixture(t, "podgents_shell_desktop_it")
	ctx := context.Background()

	desktopID := uuid.NewString()
	if _, err := fixture.pool.Exec(ctx, `
		INSERT INTO machines (id, workspace_id, name, os, arch, kind, daemon_state, last_seen_at)
		VALUES ($1, $2, 'my-mac', 'darwin', 'arm64', 'desktop', 'online', now())`, desktopID, fixture.workspaceID); err != nil {
		t.Fatalf("seed desktop machine: %v", err)
	}
	target, err := fixture.service.ResolveTarget(ctx, []string{fixture.workspaceID}, "machine/my-mac")
	if err != nil {
		t.Fatalf("resolve desktop: %v", err)
	}
	session, err := fixture.service.Create(ctx, CreateInput{Target: target, CreatedBy: fixture.userID})
	if err != nil {
		t.Fatalf("desktop machine must allow shell creation: %v", err)
	}
	_ = fixture.service.Close(ctx, session.ID, "test_done")

	// Detached cluster must be rejected during Create even with a pre-resolved Target.
	clusterID := fixture.addAdoptedCluster(t, "detached-c")
	podTarget := Target{Kind: KindPod, WorkspaceID: fixture.workspaceID, ClusterID: clusterID, ClusterName: "detached-c", Namespace: "default", Pod: "p1"}
	if _, err := fixture.pool.Exec(ctx, `UPDATE clusters SET detached_at = now() WHERE id = $1`, clusterID); err != nil {
		t.Fatalf("detach cluster: %v", err)
	}
	if _, err := fixture.service.Create(ctx, CreateInput{Target: podTarget, CreatedBy: fixture.userID}); err == nil {
		t.Fatal("detached cluster must be rejected by Create")
	}
}

func TestWaitOutputWakeupExitRaceReaperClosedAtAndFriendlyMissingSh(t *testing.T) {
	fixture := newShellFixture(t, "podgents_shell_fixes_it")
	ctx := context.Background()
	target := fixture.machineTarget(t, "box")

	session, err := fixture.service.Create(ctx, CreateInput{Target: target, CreatedBy: fixture.userID})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := fixture.service.Claim(ctx, fixture.machineID, fixture.workspaceID, time.Second); err != nil {
		t.Fatalf("claim: %v", err)
	}

	// WaitOutput must wake promptly on signalHub publish rather than sleeping for the full wait duration.
	start := time.Now()
	done := make(chan OutputBatch, 1)
	go func() {
		batch, waitErr := fixture.service.WaitOutput(ctx, session.ID, 0, 5*time.Second)
		if waitErr == nil {
			done <- batch
		}
	}()
	time.Sleep(30 * time.Millisecond)
	if _, err := fixture.service.AppendOutput(ctx, fixture.machineID, session.ID, []InputFrame{
		{Stream: streamStdout, Payload: []byte("wake-fast")},
	}); err != nil {
		t.Fatalf("append output: %v", err)
	}
	select {
	case batch := <-done:
		if len(batch.Frames) != 1 || string(batch.Frames[0].Payload) != "wake-fast" {
			t.Fatalf("unexpected batch: %+v", batch)
		}
		if elapsed := time.Since(start); elapsed > time.Second {
			t.Fatalf("WaitOutput took %v, expected immediate signal wakeup", elapsed)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("WaitOutput did not wake on output publish")
	}

	// Close followed by Exit must not overwrite close_reason or duplicate shell.close audit.
	if err := fixture.service.Close(ctx, session.ID, "client_closed"); err != nil {
		t.Fatalf("close: %v", err)
	}
	if err := fixture.service.Exit(ctx, fixture.machineID, session.ID, 0, "", ""); err != nil {
		t.Fatalf("exit after close: %v", err)
	}
	got, err := fixture.service.Get(ctx, session.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.CloseReason != "client_closed" || got.ExitCode != nil {
		t.Fatalf("exit overwrote closed session: reason=%q exit=%v", got.CloseReason, got.ExitCode)
	}
	var closeAudits int
	if err := fixture.pool.QueryRow(ctx, `SELECT count(*) FROM audit_log WHERE target_id = $1 AND action = 'shell.close'`, session.ID).Scan(&closeAudits); err != nil {
		t.Fatal(err)
	}
	if closeAudits != 1 {
		t.Fatalf("shell.close audits = %d, want 1", closeAudits)
	}

	// Reaper closed_at must record `now`, not the backdated silence cutoff.
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	fixture.service.opts.Now = func() time.Time { return now }
	fixture.service.opts.DaemonSilence = 5 * time.Minute
	s2, err := fixture.service.Create(ctx, CreateInput{Target: target, CreatedBy: fixture.userID})
	if err != nil {
		t.Fatalf("create s2: %v", err)
	}
	if _, err := fixture.pool.Exec(ctx, `UPDATE shell_sessions SET state = 'claimed', claimed_at = $2, last_seen_at = $2 WHERE id = $1`,
		s2.ID, now.Add(-10*time.Minute)); err != nil {
		t.Fatal(err)
	}
	fixture.service.ReapOnce(ctx)
	reaped, err := fixture.service.Get(ctx, s2.ID)
	if err != nil {
		t.Fatal(err)
	}
	if reaped.State != stateClosed || reaped.ClosedAt == nil || !reaped.ClosedAt.Equal(now) {
		t.Fatalf("reaped closed_at = %v, want %v", reaped.ClosedAt, now)
	}

	// Missing sh in distroless/scratch container produces clear guidance.
	friendly := friendlyPodExecError(`OCI runtime exec failed: exec failed: unable to start container process: exec: "sh": executable file not found in $PATH: unknown`)
	if !strings.Contains(friendly, "distroless") || !strings.Contains(friendly, "POSIX shell") {
		t.Fatalf("unexpected friendly error: %q", friendly)
	}
}
