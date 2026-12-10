package machine

import (
	"strings"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// sanitizeVirtualDesktopStatus clamps and bounds Daemon-reported virtual desktop status before persistence.
func sanitizeVirtualDesktopStatus(in *v1.VirtualDesktopStatus) *v1.VirtualDesktopStatus {
	if in == nil {
		return nil
	}
	state := strings.TrimSpace(in.State)
	switch state {
	case v1.VirtualDesktopStateOff,
		v1.VirtualDesktopStatePreparing,
		v1.VirtualDesktopStateStarting,
		v1.VirtualDesktopStateRunning,
		v1.VirtualDesktopStateSleeping,
		v1.VirtualDesktopStateError,
		v1.VirtualDesktopStateUnavailable:
	default:
		if in.Enabled {
			state = v1.VirtualDesktopStateSleeping
		} else {
			state = v1.VirtualDesktopStateOff
		}
	}
	progress := in.Progress
	if progress < 0 {
		progress = 0
	}
	if progress > 100 {
		progress = 100
	}
	idle := in.IdleSleepMinutes
	if idle < 0 {
		idle = 0
	}
	if idle > 24*60 {
		idle = 24 * 60
	}
	supported := make([]string, 0, len(in.SupportedBackends))
	for _, b := range in.SupportedBackends {
		switch strings.TrimSpace(b) {
		case v1.VirtualDesktopBackendXvfb, v1.VirtualDesktopBackendBoxLite, v1.VirtualDesktopBackendDocker:
			supported = append(supported, strings.TrimSpace(b))
		}
	}
	return &v1.VirtualDesktopStatus{
		Enabled:           in.Enabled,
		State:             state,
		Backend:           trimBounded(in.Backend, 32),
		PreferredBackend:  trimBounded(in.PreferredBackend, 32),
		SupportedBackends: supported,
		Resolution:        trimBounded(in.Resolution, 24),
		Profile:           trimBounded(in.Profile, 24),
		IdleSleepMinutes:  idle,
		MountWorkspace:    in.MountWorkspace,
		Image:             trimBounded(in.Image, 256),
		RunningImage:      trimBounded(in.RunningImage, 256),
		ImageDigest:       trimBounded(in.ImageDigest, 128),
		Progress:          progress,
		ProgressPhase:     trimBounded(in.ProgressPhase, 32),
		CanSetup:          in.CanSetup,
		ErrorReason:       trimBounded(in.ErrorReason, 64),
	}
}

func trimBounded(raw string, limit int) string {
	s := strings.TrimSpace(raw)
	if len(s) > limit {
		return s[:limit]
	}
	return s
}
