package vdesktoppool

import (
	"bytes"
	"context"
	"testing"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

func TestRelayHubDispatchClaimPayloadAndComplete(t *testing.T) {
	hub := NewRelayHub(time.Now)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	done := make(chan struct{})
	var gotRes v1.VirtualDesktopCommandResult
	var gotOut []byte
	var gotErr error

	go func() {
		defer close(done)
		gotRes, gotOut, gotErr = hub.Dispatch(ctx, "ws-1", "m-1", v1.VirtualDesktopCommand{
			DesktopID: "d-1",
			Action:    v1.VirtualDesktopCmdCopyOut,
			GuestPath: "/home/podgents/out.png",
		}, []byte("in-bytes"), 2*time.Second)
	}()

	cmd, err := hub.Claim(ctx, "ws-1", "m-1", 2*time.Second)
	if err != nil || cmd == nil {
		t.Fatalf("claim failed: cmd=%+v err=%v", cmd, err)
	}
	if !cmd.HasPayload {
		t.Fatal("expected HasPayload=true")
	}

	// Wrong machine cannot access payload or complete command.
	if _, err := hub.InputPayload("ws-1", "m-other", cmd.ID); err == nil {
		t.Fatal("expected cross-machine payload denial")
	}
	if err := hub.Complete("ws-other", "m-1", cmd.ID, v1.VirtualDesktopCommandResult{OK: true}); err == nil {
		t.Fatal("expected cross-workspace complete denial")
	}

	inData, err := hub.InputPayload("ws-1", "m-1", cmd.ID)
	if err != nil || !bytes.Equal(inData, []byte("in-bytes")) {
		t.Fatalf("unexpected input payload: %q err=%v", inData, err)
	}
	if err := hub.SetOutputPayload("ws-1", "m-1", cmd.ID, []byte("out-png")); err != nil {
		t.Fatalf("SetOutputPayload failed: %v", err)
	}
	if err := hub.Complete("ws-1", "m-1", cmd.ID, v1.VirtualDesktopCommandResult{OK: true, SizeBytes: 7}); err != nil {
		t.Fatalf("Complete failed: %v", err)
	}

	<-done
	if gotErr != nil || !gotRes.OK || gotRes.SizeBytes != 7 || !bytes.Equal(gotOut, []byte("out-png")) {
		t.Fatalf("dispatch outcome mismatch: res=%+v out=%q err=%v", gotRes, gotOut, gotErr)
	}
}

func TestRelayHubClaimTimeoutWhenNoDaemon(t *testing.T) {
	hub := NewRelayHub(time.Now)
	_, _, err := hub.Dispatch(context.Background(), "ws-1", "m-offline", v1.VirtualDesktopCommand{
		DesktopID: "d-1",
		Action:    v1.VirtualDesktopCmdExec,
		Argv:      []string{"true"},
	}, nil, 40*time.Millisecond)
	if err == nil {
		t.Fatal("expected timeout error when no daemon claims command")
	}
}

func TestBuildPoolSummaryUsesServerDefaultImage(t *testing.T) {
	cfgRaw := []byte(`{"enabled":true,"max_instances":2}`)
	summary := BuildPoolSummary(cfgRaw, nil, 0, 0, "registry.example.com/podgents-vdesktop:0.2.0")
	if summary == nil {
		t.Fatal("expected non-nil summary")
	}
	if summary.Image != "registry.example.com/podgents-vdesktop:0.2.0" {
		t.Fatalf("summary.Image = %q, want custom default", summary.Image)
	}
}
