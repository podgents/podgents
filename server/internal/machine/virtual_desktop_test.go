package machine

import (
	"strings"
	"testing"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

func TestSanitizeVirtualDesktopStatus(t *testing.T) {
	if sanitizeVirtualDesktopStatus(nil) != nil {
		t.Fatalf("expected nil for nil input")
	}
	in := &v1.VirtualDesktopStatus{
		Enabled:           true,
		State:             "bogus",
		Backend:           "  boxlite ",
		SupportedBackends: []string{"boxlite", "invalid-engine", "docker"},
		Progress:          180,
		IdleSleepMinutes:  99999,
		Image:             strings.Repeat("a", 400),
		ProgressPhase:     strings.Repeat("p", 64),
		CanSetup:          true,
		ErrorReason:       "prepare_failed",
	}
	got := sanitizeVirtualDesktopStatus(in)
	if got.State != v1.VirtualDesktopStateSleeping {
		t.Fatalf("State = %q, want sleeping", got.State)
	}
	if got.Progress != 100 || got.IdleSleepMinutes != 24*60 {
		t.Fatalf("clamped bounds failed: progress=%d idle=%d", got.Progress, got.IdleSleepMinutes)
	}
	if len(got.SupportedBackends) != 2 || got.SupportedBackends[0] != "boxlite" || got.SupportedBackends[1] != "docker" {
		t.Fatalf("unexpected SupportedBackends: %v", got.SupportedBackends)
	}
	if len(got.Image) != 256 || got.Backend != "boxlite" || len(got.ProgressPhase) != 32 || !got.CanSetup {
		t.Fatalf("trim/bound failed: len(image)=%d backend=%q phase=%d canSetup=%v", len(got.Image), got.Backend, len(got.ProgressPhase), got.CanSetup)
	}
}
