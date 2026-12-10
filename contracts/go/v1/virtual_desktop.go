package v1

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// VirtualDesktopStageSession is the reserved remote stage session name that targets
// a machine's optional isolated Linux virtual desktop.
const VirtualDesktopStageSession = "vdesktop"

// VirtualDesktopInstanceStagePrefix prefixes stage session names targeting one remote pool instance.
const VirtualDesktopInstanceStagePrefix = "vdesktop-"

// Default image and resource parameters shared across control plane and daemon pool hosts.
const (
	DefaultVirtualDesktopImage            = "ghcr.io/podgents/podgents-vdesktop:0.1.0"
	DefaultVirtualDesktopResolution       = "1280x800"
	DefaultVirtualDesktopMaxInstances     = 2
	DefaultVirtualDesktopCPUs             = 2
	DefaultVirtualDesktopMemoryMiB        = 2048
	DefaultVirtualDesktopShmSizeMiB       = 512
	DefaultVirtualDesktopPidsLimit        = 512
	DefaultVirtualDesktopIdleSleepMinutes = 30

	MaxVirtualDesktopPoolInstances = 64
	MaxVirtualDesktopCPUs          = 64
	MinVirtualDesktopMemoryMiB     = 512
	MaxVirtualDesktopMemoryMiB     = 131072
	MinVirtualDesktopShmSizeMiB    = 128
	MaxVirtualDesktopShmSizeMiB    = 16384
	MinVirtualDesktopPidsLimit     = 64
	MaxVirtualDesktopPidsLimit     = 32768
	MaxVirtualDesktopIdleMinutes   = 24 * 60
)

// Virtual desktop runtime lifecycle states mirrored from a machine Daemon.
const (
	VirtualDesktopStateOff         = "off"
	VirtualDesktopStatePreparing   = "preparing"
	VirtualDesktopStateStarting    = "starting"
	VirtualDesktopStateRunning     = "running"
	VirtualDesktopStateSleeping    = "sleeping"
	VirtualDesktopStateStopping    = "stopping"
	VirtualDesktopStateRemoving    = "removing"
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

// Bot virtual desktop source policies selecting between local single-instance and workspace dynamic pool.
const (
	DesktopSourceAuto  = "auto"
	DesktopSourceLocal = "local"
	DesktopSourcePool  = "pool"
)

// Remote virtual desktop execution modes delivered inside RunExecution.
const (
	VirtualDesktopModeNone   = "none"
	VirtualDesktopModeAuto   = "auto"
	VirtualDesktopModeLocal  = "local"
	VirtualDesktopModeRemote = "remote"
)

// Command action identifiers relayed from control plane to a pool host Daemon.
const (
	VirtualDesktopCmdEnsureStarted = "ensure_started"
	VirtualDesktopCmdExec          = "exec"
	VirtualDesktopCmdCopyIn        = "copy_in"
	VirtualDesktopCmdCopyOut       = "copy_out"
	VirtualDesktopCmdStop          = "stop"
	VirtualDesktopCmdReset         = "reset"
	VirtualDesktopCmdRemove        = "remove"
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

// VirtualDesktopPoolSettings configures multi-instance Docker virtual desktops hosted on one machine.
type VirtualDesktopPoolSettings struct {
	Enabled             bool   `json:"enabled" yaml:"enabled,omitempty"`
	MaxInstances        int    `json:"max_instances" yaml:"max_instances,omitempty"`
	CPUsPerDesktop      int    `json:"cpus_per_desktop" yaml:"cpus_per_desktop,omitempty"`
	MemoryMiBPerDesktop int    `json:"memory_mib_per_desktop" yaml:"memory_mib_per_desktop,omitempty"`
	ShmSizeMiB          int    `json:"shm_size_mib,omitempty" yaml:"shm_size_mib,omitempty"`
	PidsLimit           int    `json:"pids_limit,omitempty" yaml:"pids_limit,omitempty"`
	Resolution          string `json:"resolution,omitempty" yaml:"resolution,omitempty"`
	Image               string `json:"image,omitempty" yaml:"image,omitempty"`
	IdleSleepMinutes    int    `json:"idle_sleep_minutes" yaml:"idle_sleep_minutes,omitempty"`
}

// DefaultVirtualDesktopPoolSettings returns disabled pool defaults with safe Docker ceilings.
func DefaultVirtualDesktopPoolSettings() VirtualDesktopPoolSettings {
	return VirtualDesktopPoolSettings{
		Enabled:             false,
		MaxInstances:        DefaultVirtualDesktopMaxInstances,
		CPUsPerDesktop:      DefaultVirtualDesktopCPUs,
		MemoryMiBPerDesktop: DefaultVirtualDesktopMemoryMiB,
		ShmSizeMiB:          DefaultVirtualDesktopShmSizeMiB,
		PidsLimit:           DefaultVirtualDesktopPidsLimit,
		Resolution:          DefaultVirtualDesktopResolution,
		Image:               DefaultVirtualDesktopImage,
		IdleSleepMinutes:    DefaultVirtualDesktopIdleSleepMinutes,
	}
}

// Normalize fills omitted pool settings with defaults and validates every bound.
func (s VirtualDesktopPoolSettings) Normalize() (VirtualDesktopPoolSettings, error) {
	out := s
	if out.MaxInstances == 0 {
		out.MaxInstances = DefaultVirtualDesktopMaxInstances
	}
	if out.MaxInstances < 1 || out.MaxInstances > MaxVirtualDesktopPoolInstances {
		return out, fmt.Errorf("max_instances must be between 1 and %d", MaxVirtualDesktopPoolInstances)
	}
	if out.CPUsPerDesktop == 0 {
		out.CPUsPerDesktop = DefaultVirtualDesktopCPUs
	}
	if out.CPUsPerDesktop < 1 || out.CPUsPerDesktop > MaxVirtualDesktopCPUs {
		return out, fmt.Errorf("cpus_per_desktop must be between 1 and %d", MaxVirtualDesktopCPUs)
	}
	if out.MemoryMiBPerDesktop == 0 {
		out.MemoryMiBPerDesktop = DefaultVirtualDesktopMemoryMiB
	}
	if out.MemoryMiBPerDesktop < MinVirtualDesktopMemoryMiB || out.MemoryMiBPerDesktop > MaxVirtualDesktopMemoryMiB {
		return out, fmt.Errorf("memory_mib_per_desktop must be between %d and %d", MinVirtualDesktopMemoryMiB, MaxVirtualDesktopMemoryMiB)
	}
	if out.ShmSizeMiB == 0 {
		out.ShmSizeMiB = DefaultVirtualDesktopShmSizeMiB
	}
	if out.ShmSizeMiB < MinVirtualDesktopShmSizeMiB || out.ShmSizeMiB > MaxVirtualDesktopShmSizeMiB {
		return out, fmt.Errorf("shm_size_mib must be between %d and %d", MinVirtualDesktopShmSizeMiB, MaxVirtualDesktopShmSizeMiB)
	}
	if out.PidsLimit == 0 {
		out.PidsLimit = DefaultVirtualDesktopPidsLimit
	}
	if out.PidsLimit < MinVirtualDesktopPidsLimit || out.PidsLimit > MaxVirtualDesktopPidsLimit {
		return out, fmt.Errorf("pids_limit must be between %d and %d", MinVirtualDesktopPidsLimit, MaxVirtualDesktopPidsLimit)
	}
	res := strings.ToLower(strings.TrimSpace(out.Resolution))
	if res == "" {
		res = DefaultVirtualDesktopResolution
	}
	w, h, err := ParseVirtualDesktopResolution(res)
	if err != nil {
		return out, err
	}
	out.Resolution = fmt.Sprintf("%dx%d", w, h)

	img := strings.TrimSpace(out.Image)
	if img == "" {
		img = DefaultVirtualDesktopImage
	}
	if len(img) > 256 || strings.ContainsAny(img, " \t\r\n") || strings.HasPrefix(img, "-") {
		return out, fmt.Errorf("invalid image %q", s.Image)
	}
	out.Image = img

	if out.IdleSleepMinutes < 0 || out.IdleSleepMinutes > MaxVirtualDesktopIdleMinutes {
		return out, fmt.Errorf("idle_sleep_minutes must be between 0 and %d", MaxVirtualDesktopIdleMinutes)
	}
	return out, nil
}

// ParseVirtualDesktopResolution validates a WxH string within safe virtual display bounds.
func ParseVirtualDesktopResolution(raw string) (int, int, error) {
	parts := strings.Split(strings.ToLower(strings.TrimSpace(raw)), "x")
	if len(parts) != 2 {
		return 0, 0, fmt.Errorf("invalid resolution %q (expected WxH)", raw)
	}
	w, errW := strconv.Atoi(parts[0])
	h, errH := strconv.Atoi(parts[1])
	if errW != nil || errH != nil || w < 640 || w > 3840 || h < 480 || h > 2160 {
		return 0, 0, fmt.Errorf("resolution %q out of range (640x480..3840x2160)", raw)
	}
	return w, h, nil
}

// VirtualDesktopPoolConfig pairs desired pool settings with a monotonic revision and the set of
// control-plane active instance IDs so a Daemon can reconcile and clean up orphaned containers.
type VirtualDesktopPoolConfig struct {
	VirtualDesktopPoolSettings
	Revision          int64    `json:"revision"`
	ActiveInstanceIDs []string `json:"active_instance_ids"`
}

// VirtualDesktopPoolInstanceReport is a redacted per-instance status snapshot emitted in heartbeats.
type VirtualDesktopPoolInstanceReport struct {
	ID             string `json:"id"`
	State          string `json:"state"`
	Resolution     string `json:"resolution,omitempty"`
	Image          string `json:"image,omitempty"`
	Viewers        int    `json:"viewers,omitempty"`
	ErrorReason    string `json:"error_reason,omitempty"`
	LastActivityAt string `json:"last_activity_at,omitempty"`
}

// VirtualDesktopPoolStatus is a redacted pool-host health report emitted in machine heartbeats.
type VirtualDesktopPoolStatus struct {
	Revision        int64                              `json:"revision"`
	DockerAvailable bool                               `json:"docker_available"`
	ErrorReason     string                             `json:"error_reason,omitempty"`
	ErrorDetail     string                             `json:"error_detail,omitempty"`
	RunningCount    int                                `json:"running_count"`
	Instances       []VirtualDesktopPoolInstanceReport `json:"instances,omitempty"`
}

// VirtualDesktopPoolSummary is a compact machine-level pool summary attached to Machine responses.
type VirtualDesktopPoolSummary struct {
	Enabled             bool   `json:"enabled"`
	Revision            int64  `json:"revision"`
	MaxInstances        int    `json:"max_instances"`
	ActiveInstances     int    `json:"active_instances"`
	RunningInstances    int    `json:"running_instances"`
	DockerAvailable     bool   `json:"docker_available"`
	CPUsPerDesktop      int    `json:"cpus_per_desktop"`
	MemoryMiBPerDesktop int    `json:"memory_mib_per_desktop"`
	ShmSizeMiB          int    `json:"shm_size_mib,omitempty"`
	PidsLimit           int    `json:"pids_limit,omitempty"`
	Resolution          string `json:"resolution,omitempty"`
	Image               string `json:"image,omitempty"`
	IdleSleepMinutes    int    `json:"idle_sleep_minutes"`
	ErrorReason         string `json:"error_reason,omitempty"`
}

// MachineVirtualDesktopPool combines desired machine pool configuration, observed daemon health,
// and live instances managed on that host.
type MachineVirtualDesktopPool struct {
	MachineID string                    `json:"machine_id"`
	Connected bool                      `json:"connected"`
	Config    VirtualDesktopPoolConfig  `json:"config"`
	Observed  *VirtualDesktopPoolStatus `json:"observed,omitempty"`
	Instances []VirtualDesktopInstance  `json:"instances"`
}

// VirtualDesktopInstance describes one dynamically pooled Docker Linux virtual desktop.
type VirtualDesktopInstance struct {
	ID               string     `json:"id"`
	WorkspaceID      string     `json:"workspace_id"`
	MachineID        string     `json:"machine_id"`
	MachineName      string     `json:"machine_name,omitempty"`
	MachineOnline    bool       `json:"machine_online,omitempty"`
	AgentID          string     `json:"agent_id,omitempty"`
	AgentName        string     `json:"agent_name,omitempty"`
	Backend          string     `json:"backend"`
	State            string     `json:"state"`
	StageSession     string     `json:"stage_session,omitempty"`
	CPUs             int        `json:"cpus"`
	MemoryMiB        int        `json:"memory_mib"`
	ShmSizeMiB       int        `json:"shm_size_mib"`
	PidsLimit        int        `json:"pids_limit"`
	Resolution       string     `json:"resolution"`
	Image            string     `json:"image"`
	IdleSleepMinutes int        `json:"idle_sleep_minutes"`
	ErrorReason      string     `json:"error_reason,omitempty"`
	ErrorDetail      string     `json:"error_detail,omitempty"`
	LeasedAt         *time.Time `json:"leased_at,omitempty"`
	LastActivityAt   time.Time  `json:"last_activity_at"`
	CreatedAt        time.Time  `json:"created_at"`
	UpdatedAt        time.Time  `json:"updated_at"`
}

// WorkspaceVirtualDesktopPoolOverview summarizes pool capacity across all online machines in a workspace.
type WorkspaceVirtualDesktopPoolOverview struct {
	ReadyMachines    int                      `json:"ready_machines"`
	EnabledMachines  int                      `json:"enabled_machines"`
	TotalCapacity    int                      `json:"total_capacity"`
	ActiveInstances  int                      `json:"active_instances"`
	RunningInstances int                      `json:"running_instances"`
	Instances        []VirtualDesktopInstance `json:"instances"`
}

// BotVirtualDesktopSummary describes the effective virtual desktop availability and active remote lease for a Bot.
type BotVirtualDesktopSummary struct {
	Available          bool                    `json:"available"`
	Mode               string                  `json:"mode"`
	Source             string                  `json:"source"`
	PinnedMachineID    string                  `json:"pinned_machine_id,omitempty"`
	PinnedMachineName  string                  `json:"pinned_machine_name,omitempty"`
	PinnedMachineReady bool                    `json:"pinned_machine_ready,omitempty"`
	PoolReady          bool                    `json:"pool_ready"`
	PoolMachines       int                     `json:"pool_machines"`
	PoolCapacity       int                     `json:"pool_capacity"`
	PoolInUse          int                     `json:"pool_in_use"`
	Instance           *VirtualDesktopInstance `json:"instance,omitempty"`
}

// VirtualDesktopCommandSpec carries the normalized container specification for a pool command.
type VirtualDesktopCommandSpec struct {
	CPUs       int    `json:"cpus"`
	MemoryMiB  int    `json:"memory_mib"`
	ShmSizeMiB int    `json:"shm_size_mib"`
	PidsLimit  int    `json:"pids_limit"`
	Resolution string `json:"resolution"`
	Image      string `json:"image"`
}

// VirtualDesktopCommand is one short-lived control-plane command claimed by a pool host Daemon.
type VirtualDesktopCommand struct {
	ID             string                     `json:"id"`
	DesktopID      string                     `json:"desktop_id"`
	Action         string                     `json:"action"`
	Spec           *VirtualDesktopCommandSpec `json:"spec,omitempty"`
	Argv           []string                   `json:"argv,omitempty"`
	WorkDir        string                     `json:"work_dir,omitempty"`
	Env            []string                   `json:"env,omitempty"`
	StdinBase64    string                     `json:"stdin_base64,omitempty"`
	GuestPath      string                     `json:"guest_path,omitempty"`
	TimeoutSeconds int                        `json:"timeout_seconds,omitempty"`
	HasPayload     bool                       `json:"has_payload,omitempty"`
}

// VirtualDesktopCommandResult reports the outcome of one VirtualDesktopCommand back to the server.
type VirtualDesktopCommandResult struct {
	OK           bool   `json:"ok"`
	ExitCode     int    `json:"exit_code"`
	StdoutBase64 string `json:"stdout_base64,omitempty"`
	StderrBase64 string `json:"stderr_base64,omitempty"`
	Truncated    bool   `json:"truncated,omitempty"`
	State        string `json:"state,omitempty"`
	ErrorCode    string `json:"error_code,omitempty"`
	ErrorDetail  string `json:"error_detail,omitempty"`
	SizeBytes    int64  `json:"size_bytes,omitempty"`
}

// VirtualDesktopInstanceStageSession builds the botstage session name for a specific pool instance.
func VirtualDesktopInstanceStageSession(desktopID string) string {
	compact := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(desktopID)), "-", "")
	if compact == "" {
		return VirtualDesktopStageSession
	}
	if len(compact) > 48 {
		compact = compact[:48]
	}
	return VirtualDesktopInstanceStagePrefix + compact
}

// ParseVirtualDesktopInstanceStageSession extracts the compact instance identifier when sessionName
// targets a remote pool instance.
func ParseVirtualDesktopInstanceStageSession(sessionName string) (string, bool) {
	trimmed := strings.ToLower(strings.TrimSpace(sessionName))
	if !strings.HasPrefix(trimmed, VirtualDesktopInstanceStagePrefix) {
		return "", false
	}
	compact := strings.TrimPrefix(trimmed, VirtualDesktopInstanceStagePrefix)
	if len(compact) < 8 || len(compact) > 48 {
		return "", false
	}
	for _, r := range compact {
		if !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')) {
			return "", false
		}
	}
	return compact, true
}

// IsVirtualDesktopStageSession reports whether sessionName targets either the local virtual desktop
// or a specific remote pool virtual desktop instance.
func IsVirtualDesktopStageSession(sessionName string) bool {
	if strings.TrimSpace(sessionName) == VirtualDesktopStageSession {
		return true
	}
	_, ok := ParseVirtualDesktopInstanceStageSession(sessionName)
	return ok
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

// IsValidDesktopSource reports whether value is a recognized Bot virtual desktop source mode.
func IsValidDesktopSource(value string) bool {
	switch value {
	case DesktopSourceAuto, DesktopSourceLocal, DesktopSourcePool:
		return true
	default:
		return false
	}
}
