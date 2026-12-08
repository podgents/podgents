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

// Machine-readable error reasons returned when a virtual desktop backend requires setup or attention.
const (
	VirtualDesktopReasonDockerRequired          = "docker_required"
	VirtualDesktopReasonDockerNotRunning        = "docker_not_running"
	VirtualDesktopReasonDockerOutdated          = "docker_outdated"
	VirtualDesktopReasonDockerWindowsContainers = "docker_windows_containers"
	VirtualDesktopReasonDockerContextInvalid    = "docker_context_invalid"
	VirtualDesktopReasonDockerConfigCorrupt     = "docker_config_corrupt"
	VirtualDesktopReasonDockerPermissionDenied  = "docker_permission_denied"
	VirtualDesktopReasonDockerWSLRequired       = "docker_wsl_required"
	VirtualDesktopReasonDockerRestartRequired   = "docker_restart_required"
	VirtualDesktopReasonDockerReloginRequired   = "docker_relogin_required"
	VirtualDesktopReasonDockerVirtDisabled      = "docker_virtualization_disabled"
	VirtualDesktopReasonDockerOSUnsupported     = "docker_os_unsupported"
	VirtualDesktopReasonDockerLowDisk           = "docker_low_disk"
	VirtualDesktopReasonDockerElevationCanceled = "docker_elevation_canceled"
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
	ProgressPhase     string   `json:"progress_phase,omitempty"`
	CanSetup          bool     `json:"can_setup,omitempty"`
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
