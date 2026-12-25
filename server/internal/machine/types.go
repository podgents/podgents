// Package machine implements machine enrollment, Daemon registration, and unbinding.
//
// Rules:
//   - Connect instructions are time-limited, bound to the target workspace, and single-use; only a
//     sha256 digest of the token is stored, and the plaintext appears only once in the create response
//     and never again in lists, audits, or logs.
//   - Registrations of the same physical machine in different workspaces are independent records; the
//     server does not correlate across workspaces, avoiding leaking that this machine is also registered
//     in another workspace. Unbinding only removes the platform-side binding and does not destroy the
//     real machine.
//   - Daemon heartbeats carry tool discovery and capability verification results; the server accepts only
//     tool/capability names within the contract, and online state is derived from last_seen_at, not
//     self-reported by the client.
//   - Machine credentials are only used on daemon endpoints; all user operations still go through
//     workspace membership and unified authorization.
package machine

import (
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/identity"
	"github.com/podgents/podgents/server/internal/repository"
)

// RequestMeta carries the request ID used for auditing.
type RequestMeta = identity.RequestMeta

// Tool and capability names must match contracts/go/v1/tools and SUPPORT-MATRIX.
var (
	knownTools = map[string]bool{
		"claude-code": true, "codex": true, "pi": true, "gemini": true,
		"qoder": true, "qoderclicn": true, "cursor": true, "codebuddy": true,
		"qwen": true, "kimi": true, "copilot": true, "opencode": true,
		"deveco": true, "codearts": true, "openclaw": true, "hermes": true,
		"reasonix": true, "kiro": true, "traecli": true, "grok": true,
		"antigravity": true, "qwenpaw": true, "mcode": true, "dsh": true,
		"dim": true, "zeroclaw": true, "cline": true, "kilo": true,
		"goose": true, "command-code": true, "mistral-vibe": true, "crush": true,
	}
	knownCapabilities = map[string]bool{
		"append_input": true, "resume_session": true, "tool_events": true,
		"usage_report": true, "model_select": true, "mcp": true, "skills": true,
	}
	knownCapabilityStatuses = map[string]bool{"supported": true, "unsupported": true}
)

// Capability is the support verdict for one tool capability.
type Capability struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Note   string `json:"note,omitempty"`
}

// Tool is a single tool status reported by the Daemon.
type Tool struct {
	Tool             string       `json:"tool"`
	Installed        bool         `json:"installed"`
	Version          string       `json:"version,omitempty"`
	Authenticated    *bool        `json:"authenticated,omitempty"`
	VersionSupported *bool        `json:"version_supported,omitempty"`
	Reason           string       `json:"reason,omitempty"`
	Capabilities     []Capability `json:"capabilities,omitempty"`
	// Models is the model catalog reported by the tool itself; empty means none was read and the UI falls back to free entry.
	Models []ModelOption `json:"models,omitempty"`
	Quota  *v1.ToolQuota `json:"quota,omitempty"`
}

// ModelOption is one model reported by the tool and its configurable options.
// This only carries facts: selectable models, supported thinking levels, and whether a faster tier exists.
type ModelOption struct {
	ID                   string   `json:"id"`
	Label                string   `json:"label,omitempty"`
	ThinkingLevels       []string `json:"thinking_levels,omitempty"`
	DefaultThinkingLevel string   `json:"default_thinking_level,omitempty"`
	// FastTier non-empty means fast mode is supported; the value is the tool-side tier identifier (e.g. Codex's priority).
	FastTier string `json:"fast_tier,omitempty"`
}

// RuntimeSkill is a runtime built-in skill reported by a machine (SKILL.md in the tool's own directory).
// Content is used only for heartbeat content changes and imports; list endpoints do not return it.
type RuntimeSkill struct {
	Tool        string    `json:"tool"`
	Name        string    `json:"name"`
	Description string    `json:"description,omitempty"`
	Path        string    `json:"path"`
	Hash        string    `json:"hash"`
	SourceURL   string    `json:"source_url,omitempty"`
	UpdatedAt   time.Time `json:"updated_at,omitempty"`
	Content     string    `json:"content,omitempty"`
}

// Registration is a machine's registration state in a workspace.
type Registration struct {
	WorkspaceID string `json:"workspace_id"`
	State       string `json:"state"`
}

// Machine is the externally visible machine registration.
type Machine struct {
	ID string `json:"id"`
	// Kind tells a Daemon the user connected apart from the one the desktop app carries.
	Kind string `json:"kind"`
	// OwnerUserID and OwnerName identify the member who owns a desktop local runtime.
	OwnerUserID string `json:"owner_user_id,omitempty"`
	OwnerName   string `json:"owner_name,omitempty"`
	// RevocationReason distinguishes admin revocation, user disconnect, replacement, and restore.
	RevocationReason string `json:"revocation_reason,omitempty"`
	// Name is a user-editable display name; Hostname is the hostname reported at Daemon enrollment and is read-only.
	Name          string         `json:"name"`
	Hostname      string         `json:"hostname,omitempty"`
	OS            string         `json:"os"`
	Arch          string         `json:"arch"`
	DaemonVersion string         `json:"daemon_version,omitempty"`
	DaemonState   string         `json:"daemon_state"`
	LastSeenAt    *time.Time     `json:"last_seen_at,omitempty"`
	Tools         []Tool         `json:"tools"`
	ToolQuotas    []v1.ToolQuota `json:"tool_quotas,omitempty"`
	RuntimeSkills []RuntimeSkill `json:"runtime_skills"`
	// RuntimeMCPServers are the runtime MCP servers found by the last probe (name/transport/source only).
	RuntimeMCPServers []RuntimeMCPServer `json:"runtime_mcp_servers"`
	// RuntimeSkillsProbedAt is when the last on-demand probe completed; empty means never probed.
	RuntimeSkillsProbedAt *time.Time `json:"runtime_skills_probed_at,omitempty"`
	// ToolsProbedAt is when the last requested tool re-detection came back; empty means never requested.
	ToolsProbedAt *time.Time     `json:"tools_probed_at,omitempty"`
	Registrations []Registration `json:"registrations"`
	CreatedAt     time.Time      `json:"created_at"`
	Version       int            `json:"version"`

	// Update channel. host_id is only used to merge records on the same host, not for identity.
	HostID                string                        `json:"host_id,omitempty"`
	UpdateCapabilities    []string                      `json:"update_capabilities,omitempty"`
	UpdatePolicy          string                        `json:"update_policy"`
	DesiredDaemonVersion  string                        `json:"desired_daemon_version,omitempty"`
	UpdateState           string                        `json:"update_state"`
	UpdateTargetVersion   string                        `json:"update_target_version,omitempty"`
	UpdateErrorCode       string                        `json:"update_error_code,omitempty"`
	UpdateAttempts        int                           `json:"update_attempts"`
	UpdateDeferredSeconds int                           `json:"update_deferred_seconds"`
	UpdateRequestedAt     *time.Time                    `json:"update_requested_at,omitempty"`
	UpdateCompletedAt     *time.Time                    `json:"update_completed_at,omitempty"`
	UpdateOperationID     string                        `json:"update_operation_id,omitempty"`
	InfraVersion          string                        `json:"infra_version,omitempty"`
	VirtualDesktop        *v1.VirtualDesktopStatus      `json:"virtual_desktop,omitempty"`
	VirtualDesktopPool    *v1.VirtualDesktopPoolSummary `json:"virtual_desktop_pool,omitempty"`
}

// ConnectToken is a one-time connect instruction. Token appears only once, in this response.
type ConnectToken struct {
	Token          string        `json:"token"`
	ExpiresAt      time.Time     `json:"expires_at"`
	SessionID      string        `json:"session_id"`
	InstallCommand string        `json:"install_command"`
	InstallerURL   string        `json:"installer_url"`
	Platforms      []string      `json:"platforms"`
	Artifacts      ArtifactsInfo `json:"artifacts"`
}

// ArtifactsInfo describes the pinned artifact version and manifest URL used for this install.
type ArtifactsInfo struct {
	Version     string `json:"version"`
	ManifestURL string `json:"manifest_url"`
}

// Installer provides the metadata and command generation needed for a one-line install.
// It must fail closed when nil or when no artifact source is configured.
type Installer interface {
	Configured() bool
	Version() string
	Platforms() []string
	ManifestURL() string
	InstallerURL() string
	InstallCommand(workspaceID, token string) (string, error)
}

// EnrollInput is a Daemon request to exchange for a machine credential.
type EnrollInput struct {
	Token string `json:"token"`
	// Name is the display name at enrollment; Hostname falls back to Name when omitted.
	Name          string `json:"name"`
	Hostname      string `json:"hostname,omitempty"`
	OS            string `json:"os"`
	Arch          string `json:"arch"`
	DaemonVersion string `json:"daemon_version"`
	Capacity      int    `json:"capacity"`
	// HostID is a stable local identifier generated at install time, used to merge the same physical machine across workspaces.
	HostID string `json:"host_id,omitempty"`
	// DeviceID is the hardware identity of the computer so one physical machine keeps one record.
	DeviceID string `json:"device_id,omitempty"`
}

// EnrollResult is the successful enrollment response; MachineToken is returned only once.
type EnrollResult struct {
	MachineID                string `json:"machine_id"`
	WorkspaceID              string `json:"workspace_id"`
	MachineToken             string `json:"machine_token"`
	HeartbeatIntervalSeconds int    `json:"heartbeat_interval_seconds"`
}

// HeartbeatInput is the Daemon's periodic report.
type HeartbeatInput struct {
	CollectorStatus *v1.CollectorStatus `json:"collector_status,omitempty"`
	DaemonVersion   string              `json:"daemon_version"`
	DaemonState     string              `json:"daemon_state"`
	Capacity        int                 `json:"capacity"`
	Tools           []Tool              `json:"tools"`
	// BundledTools are the tools the host ships for its local runtime.
	BundledTools       []Tool         `json:"bundled_tools,omitempty"`
	ToolQuotas         []v1.ToolQuota `json:"tool_quotas,omitempty"`
	HostID             string         `json:"host_id,omitempty"`
	DeviceID           string         `json:"device_id,omitempty"`
	UpdateCapabilities []string       `json:"update_capabilities,omitempty"`
	UpdatePolicy       string         `json:"update_policy,omitempty"`
	UpdateState        UpdateState    `json:"update_state,omitempty"`
	InfraVersion       string         `json:"infra_version,omitempty"`
	// Repositories is the local workspace repository cache summary. nil means not reported; an empty array confirms no cache.
	Repositories []repository.Report `json:"repositories"`
	// ToolProbeServed says this beat's tool catalog came from a requested re-detection rather than the cache.
	ToolProbeServed bool `json:"tool_probe_served,omitempty"`
	// VirtualDesktop is a read-only redacted mirror of the machine's optional Linux virtual desktop.
	VirtualDesktop *v1.VirtualDesktopStatus `json:"virtual_desktop,omitempty"`
	// VirtualDesktopPool reports Docker availability and live pooled virtual desktop status.
	VirtualDesktopPool *v1.VirtualDesktopPoolStatus `json:"virtual_desktop_pool,omitempty"`
}

// UpdateState is the update phase self-reported by the Daemon.
type UpdateState struct {
	Phase           string `json:"phase,omitempty"`
	TargetVersion   string `json:"target_version,omitempty"`
	ErrorCode       string `json:"error_code,omitempty"`
	Attempts        int    `json:"attempts,omitempty"`
	DeferredSeconds int    `json:"deferred_seconds,omitempty"`
}

// DesiredUpdate is the desired state sent by the control plane; the Daemon reports progress via phase.
type DesiredUpdate struct {
	OperationID   string      `json:"operation_id,omitempty"`
	TargetVersion string      `json:"target_version"`
	Artifact      ArtifactRef `json:"artifact"`
	// Reason explains why this is being sent now: target_newer or admin_push.
	Reason string `json:"reason"`
	// Force means the admin explicitly overrides the local auto-update switch.
	Force bool `json:"force,omitempty"`
}

// ArtifactRef is an artifact reference generated by the control plane.
type ArtifactRef struct {
	Version string `json:"version"`
	SHA256  string `json:"sha256"`
	URL     string `json:"url"`
	Size    int64  `json:"size,omitempty"`
}

// HeartbeatResult tells the Daemon that its registration is still valid, plus the next report interval.
type HeartbeatResult struct {
	Collector                *v1.CollectorConfig `json:"collector,omitempty"`
	MachineID                string              `json:"machine_id"`
	WorkspaceID              string              `json:"workspace_id"`
	State                    string              `json:"state"`
	HeartbeatIntervalSeconds int                 `json:"heartbeat_interval_seconds"`
	ServerTime               time.Time           `json:"server_time"`
	Update                   *DesiredUpdate      `json:"update,omitempty"`
	// ToolProbe asks the Daemon to re-detect tool catalogs now instead of waiting for its probe cache to expire.
	ToolProbe bool `json:"tool_probe,omitempty"`
	// VirtualDesktopPool carries desired multi-instance pool configuration and active control-plane IDs.
	VirtualDesktopPool *v1.VirtualDesktopPoolConfig `json:"virtual_desktop_pool,omitempty"`
}

// RevokeResult is the unbind result: it only removes the platform binding and does not destroy the real machine.
type RevokeResult struct {
	MachineID string `json:"machine_id"`
	State     string `json:"state"`
	Detail    string `json:"detail"`
}

// RenameResult is the minimal rename echo; the machine list remains the source of truth for the full record.
type RenameResult struct {
	MachineID string `json:"machine_id"`
	Name      string `json:"name"`
	Version   int    `json:"version"`
}

// LocalRuntimeTarget identifies one desktop computer of a workspace member.
type LocalRuntimeTarget struct {
	MachineID string
	DeviceID  string
}

// LocalRuntimeDevice summarizes one desktop device owned by the caller in a workspace.
type LocalRuntimeDevice struct {
	ID               string     `json:"id"`
	Name             string     `json:"name"`
	Hostname         string     `json:"hostname,omitempty"`
	OS               string     `json:"os"`
	Arch             string     `json:"arch"`
	DaemonState      string     `json:"daemon_state"`
	RevocationReason string     `json:"revocation_reason,omitempty"`
	LastSeenAt       *time.Time `json:"last_seen_at,omitempty"`
	RevokedAt        *time.Time `json:"revoked_at,omitempty"`
}

// StandaloneMachine describes an active standalone Daemon on the same computer in this workspace.
type StandaloneMachine struct {
	ID            string     `json:"id"`
	Name          string     `json:"name"`
	Hostname      string     `json:"hostname,omitempty"`
	DaemonVersion string     `json:"daemon_version,omitempty"`
	DaemonState   string     `json:"daemon_state"`
	LastSeenAt    *time.Time `json:"last_seen_at,omitempty"`
}

// LocalRuntimeStatus is the control-plane view of the caller's desktop local runtime in one workspace.
type LocalRuntimeStatus struct {
	State             string               `json:"state"`
	MachineID         string               `json:"machine_id,omitempty"`
	RevokedAt         *time.Time           `json:"revoked_at,omitempty"`
	Devices           []LocalRuntimeDevice `json:"devices,omitempty"`
	StandaloneMachine *StandaloneMachine   `json:"standalone_machine,omitempty"`
}

// RestoreResult is the response when an admin lifts an administrative revocation block on a desktop machine.
type RestoreResult struct {
	MachineID string `json:"machine_id"`
	State     string `json:"state"`
	Detail    string `json:"detail"`
}

// Options is instance-level configuration for the machine service.
type Options struct {
	Installer            Installer
	UpdateArtifacts      UpdateArtifacts
	TargetVersion        string
	MinDaemonVersion     string
	ConnectTokenTTL      time.Duration
	HeartbeatInterval    time.Duration
	OfflineAfter         time.Duration
	CredentialTTL        time.Duration
	DefaultVDesktopImage string
	Repositories         *repository.Service
}
