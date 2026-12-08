package v1

// VirtualDesktopStageSession is the reserved remote stage session name that targets
// a machine's optional isolated Linux virtual desktop.
const VirtualDesktopStageSession = "vdesktop"

// Virtual desktop runtime lifecycle states mirrored from a machine Daemon.
const (
	VirtualDesktopStateOff         = "off"
	VirtualDesktopStatePreparing   = "preparing"
	VirtualDesktopStateStarting    = "starting"
	VirtualDesktopStateRunning     = "running"
	VirtualDesktopStateSleeping    = "sleeping"
	VirtualDesktopStateError       = "error"
	VirtualDesktopStateUnavailable = "unavailable"
)

// Virtual desktop backend identifiers.
const (
	VirtualDesktopBackendAuto    = "auto"
	VirtualDesktopBackendXvfb    = "xvfb"
	VirtualDesktopBackendBoxLite = "boxlite"
	VirtualDesktopBackendDocker  = "docker"
)

// Bot desktop routing preferences controlling default choice between host and virtual desktop.
const (
	DesktopPreferenceHostFirst    = "host_first"
	DesktopPreferenceVirtualFirst = "virtual_first"
	DesktopPreferenceVirtualOnly  = "virtual_only"
)

// VirtualDesktopStatus is a read-only snapshot of a machine's optional Linux virtual desktop.
// Local paths and loopback stream tokens are never included.
type VirtualDesktopStatus struct {
	Enabled           bool     `json:"enabled"`
	State             string   `json:"state"`
	Backend           string   `json:"backend,omitempty"`
	PreferredBackend  string   `json:"preferred_backend,omitempty"`
	SupportedBackends []string `json:"supported_backends,omitempty"`
	Resolution        string   `json:"resolution,omitempty"`
	Profile           string   `json:"profile,omitempty"`
	IdleSleepMinutes  int      `json:"idle_sleep_minutes,omitempty"`
	MountWorkspace    bool     `json:"mount_workspace,omitempty"`
	Image             string   `json:"image,omitempty"`
	Progress          int      `json:"progress,omitempty"`
	ErrorReason       string   `json:"error_reason,omitempty"`
}

// IsValidDesktopPreference reports whether value is a recognized Bot desktop routing mode.
func IsValidDesktopPreference(value string) bool {
	switch value {
	case DesktopPreferenceHostFirst, DesktopPreferenceVirtualFirst, DesktopPreferenceVirtualOnly:
		return true
	default:
		return false
	}
}
