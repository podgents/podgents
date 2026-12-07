package botstage

import (
	"context"
	"sync"
	"testing"
	"time"
)

func TestOnDemandLifecycleAndDisconnectAutoStop(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	svc := New(Options{Now: func() time.Time { return now }})

	// Idle claim returns nil immediately when wait=0.
	claim, err := svc.Claim(context.Background(), "ws-1", "m-1", 0)
	if err != nil || claim != nil {
		t.Fatalf("idle Claim = (%v, %v), want (nil, nil)", claim, err)
	}

	// Long-polling claim wakes immediately once the first viewer attaches.
	claimCh := make(chan *DaemonClaim, 1)
	go func() {
		c, _ := svc.Claim(context.Background(), "ws-1", "m-1", 5*time.Second)
		claimCh <- c
	}()
	time.Sleep(25 * time.Millisecond)

	v1, err := svc.AttachViewer(ViewerTarget{
		WorkspaceID: "ws-1",
		AgentID:     "a-1",
		MachineID:   "m-1",
		MachineName: "vps-1",
		SessionName: "bot-abc",
		UserID:      "u-1",
		UserName:    "Alice",
		Config:      StreamConfig{MaxFPS: 4, MaxWidth: 800, Quality: 72},
	})
	if err != nil {
		t.Fatalf("AttachViewer: %v", err)
	}

	select {
	case claim = <-claimCh:
	case <-time.After(2 * time.Second):
		t.Fatal("Claim did not wake after viewer attached")
	}
	if claim == nil || claim.ID != v1.SessionID || claim.SessionName != "bot-abc" || claim.MaxFPS != 4 {
		t.Fatalf("unexpected claim: %+v", claim)
	}

	// Start a command poll and detach the sole viewer; poll must return closed immediately.
	cmdCh := make(chan DaemonCommands, 1)
	go func() {
		cmds, _ := svc.PollCommands(context.Background(), "ws-1", "m-1", claim.ID, 0, 4, 800, 72, 0, 5*time.Second)
		cmdCh <- cmds
	}()
	time.Sleep(25 * time.Millisecond)

	svc.DetachViewer(v1.SessionID, v1.ViewerID)

	select {
	case cmds := <-cmdCh:
		if cmds.State != SessionClosed || cmds.CloseReason != "no_viewers" {
			t.Fatalf("PollCommands after disconnect = %+v, want closed/no_viewers", cmds)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("PollCommands did not stop on viewer disconnect")
	}

	ack, err := svc.PushFrame("ws-1", "m-1", claim.ID, FrameUpload{
		Data: []byte("fake-jpg"), Width: 640, Height: 480,
	})
	if err != nil || ack.State != SessionClosed {
		t.Fatalf("PushFrame after close = (%+v, %v), want closed", ack, err)
	}
	if st := svc.Status("ws-1", "a-1", "bot-abc"); st.Streaming || st.ViewerCount != 0 {
		t.Fatalf("Status after close = %+v, want not streaming", st)
	}
}

func TestSingleControllerMutexAcrossSessionsAndInputAuth(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	svc := New(Options{Now: func() time.Time { return now }})

	v1, err := svc.AttachViewer(ViewerTarget{
		WorkspaceID: "ws-1", AgentID: "a-1", MachineID: "m-1", SessionName: "bot-main",
		UserID: "u-1", UserName: "Alice",
	})
	if err != nil {
		t.Fatalf("attach v1: %v", err)
	}
	v2, err := svc.AttachViewer(ViewerTarget{
		WorkspaceID: "ws-1", AgentID: "a-1", MachineID: "m-1", SessionName: "bot-main",
		UserID: "u-2", UserName: "Bob",
	})
	if err != nil {
		t.Fatalf("attach v2: %v", err)
	}
	// Different browser session of the same Bot shares the same single-controller mutex.
	vOtherSess, err := svc.AttachViewer(ViewerTarget{
		WorkspaceID: "ws-1", AgentID: "a-1", MachineID: "m-1", SessionName: "bot-aux",
		UserID: "u-3", UserName: "Carol",
	})
	if err != nil {
		t.Fatalf("attach vOtherSess: %v", err)
	}

	// Input before acquiring control is rejected.
	if err := svc.EnqueueInput(v1.SessionID, v1.ViewerID, "u-1", InputCommand{
		Type: "input_mouse", EventType: "mousePressed", X: 100, Y: 200, Button: "left",
	}); err == nil {
		t.Fatal("expected input before control to fail")
	}

	if _, created, err := svc.AcquireControl(v1.SessionID, v1.ViewerID, "u-1", "Alice", "tk-1"); err != nil || !created {
		t.Fatalf("AcquireControl v1: created=%v err=%v", created, err)
	}
	if _, created, err := svc.AcquireControl(v1.SessionID, v1.ViewerID, "u-1", "Alice", "tk-1"); err != nil || created {
		t.Fatalf("idempotent re-acquire v1: created=%v err=%v", created, err)
	}
	if _, _, err := svc.AcquireControl(v2.SessionID, v2.ViewerID, "u-2", "Bob", "tk-1"); err == nil {
		t.Fatal("expected v2 AcquireControl to fail while v1 holds control")
	}
	if _, _, err := svc.AcquireControl(vOtherSess.SessionID, vOtherSess.ViewerID, "u-3", "Carol", ""); err == nil {
		t.Fatal("expected cross-session AcquireControl on same Bot to fail")
	}
	if err := svc.EnqueueInput(v2.SessionID, v2.ViewerID, "u-2", InputCommand{
		Type: "input_keyboard", EventType: "keyDown", Key: "Enter",
	}); err == nil {
		t.Fatal("expected input from non-controller v2 to fail")
	}
	if err := svc.EnqueueInput(v1.SessionID, v1.ViewerID, "u-1", InputCommand{
		Type: "input_mouse", EventType: "mousePressed", X: 120, Y: 240, Button: "left",
	}); err != nil {
		t.Fatalf("controller EnqueueInput: %v", err)
	}

	// Non-manager cannot release another user's lock.
	if _, err := svc.ReleaseControl(v2.SessionID, v2.ViewerID, "u-2", false, "steal"); err == nil {
		t.Fatal("expected non-controller release to fail")
	}

	// Detaching controller auto-releases with summary input count; v2 remains connected and can acquire.
	now = now.Add(12 * time.Second)
	rel := svc.DetachViewer(v1.SessionID, v1.ViewerID)
	if rel == nil || rel.UserID != "u-1" || rel.TakeoverID != "tk-1" || rel.InputCount != 1 || rel.Reason != "client_disconnected" {
		t.Fatalf("unexpected release info: %+v", rel)
	}
	if _, created, err := svc.AcquireControl(v2.SessionID, v2.ViewerID, "u-2", "Bob", "tk-1"); err != nil || !created {
		t.Fatalf("v2 AcquireControl after v1 disconnect: created=%v err=%v", created, err)
	}
}

func TestCaptureScreenshotCachedAndEphemeral(t *testing.T) {
	svc := New(Options{})
	target := ViewerTarget{
		WorkspaceID: "ws-1", AgentID: "a-1", MachineID: "m-1", SessionName: "bot-shot",
		UserID: "u-1", UserName: "Alice",
	}

	// Ephemeral one-shot capture when no viewer is connected.
	errCh := make(chan error, 1)
	go func() {
		claim, err := svc.Claim(context.Background(), "ws-1", "m-1", 3*time.Second)
		if err != nil || claim == nil {
			errCh <- err
			return
		}
		if !claim.ScreenshotOnly {
			t.Errorf("expected ScreenshotOnly=true on idle capture")
		}
		_, err = svc.PushFrame("ws-1", "m-1", claim.ID, FrameUpload{
			Data:        []byte("jpeg-shot-1"),
			ContentType: "image/jpeg",
			Width:       1280,
			Height:      720,
			URL:         "https://example.com/login",
			Source:      "screenshot",
		})
		errCh <- err
	}()

	frame, err := svc.CaptureScreenshot(context.Background(), target, false, 3*time.Second)
	if err != nil {
		t.Fatalf("CaptureScreenshot: %v", err)
	}
	if string(frame.Data) != "jpeg-shot-1" || frame.Width != 1280 || frame.URL != "https://example.com/login" {
		t.Fatalf("unexpected frame: %+v", frame)
	}
	if postErr := <-errCh; postErr != nil {
		t.Fatalf("daemon push error: %v", postErr)
	}
	if st := svc.Status("ws-1", "a-1", "bot-shot"); st.Streaming {
		t.Fatalf("expected ephemeral screenshot session to close immediately, got %+v", st)
	}
}

func TestReaperClosesSilentDaemonAndIdleControl(t *testing.T) {
	var mu sync.Mutex
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	getNow := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	var released []ControlReleaseInfo
	svc := New(Options{
		Now:                getNow,
		DaemonSilence:      30 * time.Second,
		ControlIdleTimeout: 10 * time.Second,
		OnControlReleased: func(info ControlReleaseInfo) {
			mu.Lock()
			released = append(released, info)
			mu.Unlock()
		},
	})

	v, err := svc.AttachViewer(ViewerTarget{
		WorkspaceID: "ws-1", AgentID: "a-1", MachineID: "m-1", SessionName: "bot-reap",
		UserID: "u-1", UserName: "Alice",
	})
	if err != nil {
		t.Fatalf("attach: %v", err)
	}
	claim, err := svc.Claim(context.Background(), "ws-1", "m-1", 0)
	if err != nil || claim == nil {
		t.Fatalf("claim: %v %v", claim, err)
	}
	if _, _, err := svc.AcquireControl(v.SessionID, v.ViewerID, "u-1", "Alice", "tk-idle"); err != nil {
		t.Fatalf("acquire: %v", err)
	}

	// Advance past ControlIdleTimeout while keeping daemon alive.
	mu.Lock()
	now = now.Add(15 * time.Second)
	mu.Unlock()
	svc.ReapOnce()

	mu.Lock()
	gotReleased := len(released)
	mu.Unlock()
	if gotReleased != 1 || released[0].Reason != "idle_timeout" || released[0].TakeoverID != "tk-idle" {
		t.Fatalf("expected idle_timeout release, got %+v", released)
	}
	if st := svc.Status("ws-1", "a-1", "bot-reap"); !st.Streaming || st.Controller != nil {
		t.Fatalf("expected stream active without controller, got %+v", st)
	}

	// Advance past DaemonSilence; session closes cleanly.
	mu.Lock()
	now = now.Add(20 * time.Second)
	mu.Unlock()
	svc.ReapOnce()
	if st := svc.Status("ws-1", "a-1", "bot-reap"); st.Streaming {
		t.Fatalf("expected session closed after daemon silence, got %+v", st)
	}
}

func TestValidateAndNormalizeInput(t *testing.T) {
	if _, err := ValidateAndNormalizeInput(InputCommand{Type: "unknown"}); err == nil {
		t.Fatal("expected unknown type error")
	}
	if _, err := ValidateAndNormalizeInput(InputCommand{Type: "input_mouse", EventType: "mousePressed", X: 99999, Y: 10}); err == nil {
		t.Fatal("expected out-of-range coordinate error")
	}
	if _, err := ValidateAndNormalizeInput(InputCommand{Type: "input_mouse", EventType: "mousePressed", X: 10, Y: 10, Button: "invalid"}); err == nil {
		t.Fatal("expected invalid mouse button error")
	}
	if _, err := ValidateAndNormalizeInput(InputCommand{Type: "input_keyboard", EventType: "char"}); err == nil {
		t.Fatal("expected empty char text error")
	}
	norm, err := ValidateAndNormalizeInput(InputCommand{Type: "input_mouse", EventType: "mousePressed", X: 50, Y: 60, Modifiers: 0xff})
	if err != nil || norm.Button != "left" || norm.ClickCount != 1 || norm.Modifiers != 0x0f {
		t.Fatalf("unexpected normalized mouse command: (%+v, %v)", norm, err)
	}
}
