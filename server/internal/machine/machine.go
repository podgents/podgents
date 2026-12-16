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
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/identity"
	"github.com/podgents/podgents/server/internal/repository"
	"github.com/podgents/podgents/server/internal/team"
	"github.com/podgents/podgents/server/internal/vdesktoppool"
)

// RequestMeta carries the request ID used for auditing.
type RequestMeta = identity.RequestMeta

// Tool and capability names must match contracts/go/v1/tools and SUPPORT-MATRIX.
var (
	knownTools        = map[string]bool{"claude-code": true, "codex": true, "pi": true, "gemini": true, "qoder": true, "qoderclicn": true, "cursor": true, "codebuddy": true, "qwen": true, "kimi": true, "copilot": true, "opencode": true, "deveco": true, "codearts": true, "openclaw": true, "hermes": true, "reasonix": true, "kiro": true, "traecli": true, "grok": true, "antigravity": true, "qwenpaw": true, "mcode": true, "dsh": true, "dim": true, "zeroclaw": true, "cline": true, "kilo": true, "goose": true, "command-code": true, "mistral-vibe": true, "openhands": true}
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
//
// It only describes skills already present locally in the tool and is not the workspace skill catalog:
// the workspace must explicitly import one to use it, and an Agent switch only controls whether the
// skill is passed to the tool for this run without changing the tool's local configuration.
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
	// Kind tells a Daemon the user connected apart from the one the desktop app carries: both
	// execute work in the workspace, but only the desktop device belongs to a single user.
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
//
// session_id is not secret (it may appear in logs) and is useless on its own: the page uses it to query
// this connect session's status, while success is still determined solely by machine_state=online for
// this session's machine_id.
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
//
// It must fail closed when nil or when no artifact source is configured: better to refuse to generate
// an instruction than to emit a command that cannot install.
// Implemented in server/internal/install; commands and download/verify/session state share one pinned version config.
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
	// Name is the display name at enrollment; Hostname is the local hostname (falls back to Name when old Daemons omit it).
	Name          string `json:"name"`
	Hostname      string `json:"hostname,omitempty"`
	OS            string `json:"os"`
	Arch          string `json:"arch"`
	DaemonVersion string `json:"daemon_version"`
	Capacity      int    `json:"capacity"`
	// HostID is a stable local identifier generated at install time, used to merge the same physical machine across workspaces.
	HostID string `json:"host_id,omitempty"`
	// DeviceID is the hardware identity of the computer, so one physical machine keeps one record
	// even when its Daemon is reinstalled, moved to another data directory, or replaced by the one
	// shipped with the desktop app.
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
//
// Runtime skills are no longer reported in heartbeats: a heartbeat only says "I am online and which
// tools I have", and the control plane probes the skill list on demand (see skill_probe.go).
type HeartbeatInput struct {
	CollectorStatus *v1.CollectorStatus `json:"collector_status,omitempty"`
	DaemonVersion   string              `json:"daemon_version"`
	DaemonState     string              `json:"daemon_state"`
	Capacity        int                 `json:"capacity"`
	Tools           []Tool              `json:"tools"`
	// BundledTools are the tools the host ships for its local runtime: the desktop app's Pi is
	// reserved for it and is not a machine client the user can pick.
	BundledTools []Tool         `json:"bundled_tools,omitempty"`
	ToolQuotas   []v1.ToolQuota `json:"tool_quotas,omitempty"`
	// Update channel report: capabilities, local policy, current phase, and privileged executor version.
	HostID string `json:"host_id,omitempty"`
	// DeviceID is the hardware identity of the computer, reported so a record enrolled before this
	// field existed learns which computer it belongs to.
	DeviceID           string      `json:"device_id,omitempty"`
	UpdateCapabilities []string    `json:"update_capabilities,omitempty"`
	UpdatePolicy       string      `json:"update_policy,omitempty"`
	UpdateState        UpdateState `json:"update_state,omitempty"`
	InfraVersion       string      `json:"infra_version,omitempty"`
	// Repositories is the local workspace repository cache summary. nil means not reported this time; an empty array confirms no cache.
	Repositories []repository.Report `json:"repositories"`
	// ToolProbeServed says this beat's tool catalog came from a requested re-detection rather than the cache.
	ToolProbeServed bool `json:"tool_probe_served,omitempty"`
	// VirtualDesktop is a read-only redacted mirror of the machine's optional Linux virtual desktop.
	VirtualDesktop *v1.VirtualDesktopStatus `json:"virtual_desktop,omitempty"`
	// VirtualDesktopPool reports Docker availability and live pooled virtual desktop status.
	VirtualDesktopPool *v1.VirtualDesktopPoolStatus `json:"virtual_desktop_pool,omitempty"`
}

// UpdateState is the update phase self-reported by the Daemon. A phase only says what is happening; it is not evidence of a successful upgrade.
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
	// Reason explains why this is being sent now: target_newer (automatic convergence) / admin_push (explicit admin push).
	Reason string `json:"reason"`
	// Force means the admin explicitly overrides the local auto-update switch.
	Force bool `json:"force,omitempty"`
}

// ArtifactRef is an artifact reference. The URL is generated by the control plane; the Daemon does not accept arbitrary URL overrides.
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

// Options is instance-level configuration for the machine service.
type Options struct {
	// Installer generates connect commands and provides pinned version/platform info; refuses to generate instructions when unconfigured.
	Installer Installer
	// UpdateArtifacts provides artifact references for a platform at the current release version; no updates are pushed when unconfigured.
	UpdateArtifacts UpdateArtifacts
	// TargetVersion is the default convergence target version (= the control plane's pinned release version).
	TargetVersion string
	// MinDaemonVersion is the hard runtime minimum; machines below it stop taking new work.
	MinDaemonVersion string
	// ConnectTokenTTL is the connect instruction lifetime.
	ConnectTokenTTL time.Duration
	// HeartbeatInterval is sent to the Daemon.
	HeartbeatInterval time.Duration
	// OfflineAfter is the threshold after which no recent contact means offline.
	OfflineAfter time.Duration
	// CredentialTTL is the optional machine credential lifetime; 0 means no automatic expiry.
	CredentialTTL time.Duration
	// DefaultVDesktopImage is the instance-configured recommended virtual desktop OCI image for pool summaries.
	DefaultVDesktopImage string
	// Repositories receives workspace repository cache summaries reported by Daemons.
	Repositories *repository.Service
}

// Service is the sole entry point for machine registration.
type Service struct {
	pool              *pgxpool.Pool
	opts              Options
	now               func() time.Time
	newID             func() string
	notifier          Notifier
	collectorResolver func(ctx context.Context, workspaceID, machineID string, base *v1.CollectorConfig) (*v1.CollectorConfig, error)
	alertProvisioner  func(ctx context.Context, workspaceID, scopeKind, scopeID, targetName, creatorID string) error
}

// SetCollectorResolver registers a resolver that merges workspace/scope monitoring configs into heartbeat collector settings.
func (s *Service) SetCollectorResolver(fn func(ctx context.Context, workspaceID, machineID string, base *v1.CollectorConfig) (*v1.CollectorConfig, error)) {
	s.collectorResolver = fn
}

// SetAlertProvisioner registers a callback invoked after machine enrollment to provision built-in alert rules.
func (s *Service) SetAlertProvisioner(fn func(ctx context.Context, workspaceID, scopeKind, scopeID, targetName, creatorID string) error) {
	s.alertProvisioner = fn
}

// New constructs the machine service; defaults are chosen to fail safe.
func New(pool *pgxpool.Pool, opts Options) *Service {
	if opts.ConnectTokenTTL <= 0 {
		opts.ConnectTokenTTL = 30 * time.Minute
	}
	if opts.HeartbeatInterval <= 0 {
		opts.HeartbeatInterval = 30 * time.Second
	}
	if opts.OfflineAfter <= 0 {
		opts.OfflineAfter = 3 * opts.HeartbeatInterval
	}
	return &Service{
		pool:  pool,
		opts:  opts,
		now:   func() time.Time { return time.Now().UTC() },
		newID: randomToken,
	}
}

// SetClock lets tests control time.
func (s *Service) SetClock(now func() time.Time) { s.now = now }

// Options returns the effective instance configuration (for tests and documentation checks).
func (s *Service) Options() Options { return s.opts }

// CreateConnectToken generates a time-limited, workspace-bound connect instruction (super admin/admin).
func (s *Service) CreateConnectToken(ctx context.Context, workspaceID, actorID string, meta RequestMeta) (ConnectToken, error) {
	// Validate distribution config and public URLs first: when incomplete, persist nothing and emit no non-executable command.
	if s.opts.Installer == nil || !s.opts.Installer.Configured() {
		return ConnectToken{}, v1.NewAPIError(v1.ErrUnavailable, map[string]any{
			"reason": "artifact_source_unconfigured",
		})
	}
	token := s.newID()
	hash := hashToken(token)
	expiresAt := s.now().Add(s.opts.ConnectTokenTTL)
	command, err := s.opts.Installer.InstallCommand(workspaceID, token)
	if err != nil {
		return ConnectToken{}, err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return ConnectToken{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var sessionID string
	if err := tx.QueryRow(ctx, `
		INSERT INTO machine_connect_tokens (workspace_id, token_hash, created_by, expires_at, artifacts_version, kind)
		VALUES ($1, $2, $3, $4, $5, 'user') RETURNING id`,
		workspaceID, hash, actorID, expiresAt, s.opts.Installer.Version()).Scan(&sessionID); err != nil {
		return ConnectToken{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
		Action: "machine.connect_token.create", TargetKind: "workspace", TargetID: workspaceID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"expires_at": expiresAt, "ttl_seconds": int(s.opts.ConnectTokenTTL.Seconds())},
	}); err != nil {
		return ConnectToken{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return ConnectToken{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return ConnectToken{
		Token:          token,
		ExpiresAt:      expiresAt,
		SessionID:      sessionID,
		InstallCommand: command,
		InstallerURL:   s.opts.Installer.InstallerURL(),
		Platforms:      s.opts.Installer.Platforms(),
		Artifacts: ArtifactsInfo{
			Version:     s.opts.Installer.Version(),
			ManifestURL: s.opts.Installer.ManifestURL(),
		},
	}, nil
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
// It lets the desktop shell distinguish "never enrolled", "active", "user disconnected",
// "admin revoked" (blocked from re-enrolling until restored), and "restored", and reports any
// active standalone Daemon sharing this computer in the same workspace.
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

// LocalRuntimeStatus returns the caller's desktop local runtime state in this workspace.
func (s *Service) LocalRuntimeStatus(ctx context.Context, workspaceID, actorID string) (LocalRuntimeStatus, error) {
	return s.LocalRuntimeStatusFor(ctx, workspaceID, actorID, LocalRuntimeTarget{})
}

// LocalRuntimeStatusFor returns the caller's desktop local runtime state, scoped to target when specified.
func (s *Service) LocalRuntimeStatusFor(ctx context.Context, workspaceID, actorID string, target LocalRuntimeTarget) (LocalRuntimeStatus, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id::text, name, coalesce(hostname, ''), os, arch, coalesce(device_id, ''),
		       last_seen_at, coalesce(revocation_reason, ''), revoked_at
		FROM machines
		WHERE workspace_id = $1 AND kind = 'desktop' AND owner_user_id = $2
		ORDER BY (revoked_at IS NULL) DESC, last_seen_at DESC NULLS LAST, created_at DESC`,
		workspaceID, actorID)
	if err != nil {
		return LocalRuntimeStatus{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()

	type desktopRow struct {
		device   LocalRuntimeDevice
		deviceID string
		reason   string
	}
	now := s.now()
	all := make([]desktopRow, 0, 2)
	devices := make([]LocalRuntimeDevice, 0, 2)
	for rows.Next() {
		var r desktopRow
		var lastSeen, revokedAt *time.Time
		if err := rows.Scan(&r.device.ID, &r.device.Name, &r.device.Hostname, &r.device.OS, &r.device.Arch,
			&r.deviceID, &lastSeen, &r.reason, &revokedAt); err != nil {
			return LocalRuntimeStatus{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if lastSeen != nil {
			utc := lastSeen.UTC()
			r.device.LastSeenAt = &utc
		}
		if revokedAt != nil {
			utc := revokedAt.UTC()
			r.device.RevokedAt = &utc
			r.device.DaemonState = "offline"
		} else {
			r.device.DaemonState = deriveState(r.device.LastSeenAt, now, s.opts.OfflineAfter)
		}
		r.device.RevocationReason = r.reason
		all = append(all, r)
		devices = append(devices, r.device)
	}
	if err := rows.Err(); err != nil {
		return LocalRuntimeStatus{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	var matched *desktopRow
	machineID := strings.TrimSpace(target.MachineID)
	deviceID := strings.TrimSpace(target.DeviceID)
	normalizedDeviceID := ""
	if deviceID != "" {
		if normalized, err := normalizeDeviceID(deviceID); err == nil {
			normalizedDeviceID = normalized
		}
	}
	if machineID != "" {
		if _, err := uuid.Parse(machineID); err == nil {
			for i := range all {
				if all[i].device.ID == machineID {
					matched = &all[i]
					break
				}
			}
		}
	} else if normalizedDeviceID != "" {
		for i := range all {
			if all[i].deviceID == normalizedDeviceID {
				matched = &all[i]
				break
			}
		}
	} else if len(all) > 0 {
		matched = &all[0]
	}

	var standalone *StandaloneMachine
	if normalizedDeviceID != "" {
		standalone, err = s.activeStandaloneMachine(ctx, workspaceID, normalizedDeviceID, now)
		if err != nil {
			return LocalRuntimeStatus{}, err
		}
	}

	if matched == nil {
		return LocalRuntimeStatus{State: "none", Devices: devices, StandaloneMachine: standalone}, nil
	}
	if matched.device.RevokedAt == nil {
		return LocalRuntimeStatus{State: "active", MachineID: matched.device.ID, Devices: devices, StandaloneMachine: standalone}, nil
	}
	switch matched.reason {
	case "admin_revoked":
		return LocalRuntimeStatus{State: "admin_revoked", MachineID: matched.device.ID, RevokedAt: matched.device.RevokedAt, Devices: devices, StandaloneMachine: standalone}, nil
	case "user_disconnected":
		return LocalRuntimeStatus{State: "disconnected", MachineID: matched.device.ID, RevokedAt: matched.device.RevokedAt, Devices: devices, StandaloneMachine: standalone}, nil
	case "restored":
		return LocalRuntimeStatus{State: "restored", MachineID: matched.device.ID, RevokedAt: matched.device.RevokedAt, Devices: devices, StandaloneMachine: standalone}, nil
	default:
		return LocalRuntimeStatus{State: "none", MachineID: matched.device.ID, RevokedAt: matched.device.RevokedAt, Devices: devices, StandaloneMachine: standalone}, nil
	}
}

// activeStandaloneMachine returns an active standalone Daemon registered for the same hardware
// identity in this workspace, or nil when none exists.
func (s *Service) activeStandaloneMachine(ctx context.Context, workspaceID, deviceID string, now time.Time) (*StandaloneMachine, error) {
	var item StandaloneMachine
	var lastSeen *time.Time
	err := s.pool.QueryRow(ctx, `
		SELECT id::text, name, coalesce(hostname, ''), coalesce(daemon_version, ''), last_seen_at
		FROM machines
		WHERE workspace_id = $1 AND kind = 'user' AND device_id = $2 AND revoked_at IS NULL
		ORDER BY last_seen_at DESC NULLS LAST, created_at DESC
		LIMIT 1`, workspaceID, deviceID,
	).Scan(&item.ID, &item.Name, &item.Hostname, &item.DaemonVersion, &lastSeen)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if lastSeen != nil {
		utc := lastSeen.UTC()
		item.LastSeenAt = &utc
	}
	item.DaemonState = deriveState(item.LastSeenAt, now, s.opts.OfflineAfter)
	return &item, nil
}

// desktopRuntimeAdminRevoked reports whether the targeted desktop device (or the user's latest
// desktop device when no target is supplied) is blocked by an administrative revocation.
func desktopRuntimeAdminRevoked(ctx context.Context, tx pgx.Tx, workspaceID, ownerUserID string, target LocalRuntimeTarget) (bool, error) {
	machineID := strings.TrimSpace(target.MachineID)
	if machineID != "" {
		if _, err := uuid.Parse(machineID); err != nil {
			return false, nil
		}
		var reason string
		var revokedAt *time.Time
		err := tx.QueryRow(ctx, `
			SELECT coalesce(revocation_reason, ''), revoked_at FROM machines
			WHERE workspace_id = $1 AND id = $2 AND kind = 'desktop' AND owner_user_id = $3`,
			workspaceID, machineID, ownerUserID).Scan(&reason, &revokedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		return revokedAt != nil && reason == "admin_revoked", nil
	}

	deviceID := strings.TrimSpace(target.DeviceID)
	if deviceID != "" {
		normalized, err := normalizeDeviceID(deviceID)
		if err != nil {
			return false, err
		}
		if normalized != "" {
			var reason string
			var revokedAt *time.Time
			err := tx.QueryRow(ctx, `
				SELECT coalesce(revocation_reason, ''), revoked_at FROM machines
				WHERE workspace_id = $1 AND kind = 'desktop' AND owner_user_id = $2 AND device_id = $3
				ORDER BY (revoked_at IS NULL) DESC, revoked_at DESC NULLS LAST, created_at DESC
				LIMIT 1`,
				workspaceID, ownerUserID, normalized).Scan(&reason, &revokedAt)
			if errors.Is(err, pgx.ErrNoRows) {
				return false, nil
			}
			if err != nil {
				return false, err
			}
			return revokedAt != nil && reason == "admin_revoked", nil
		}
	}

	var activeCount int
	if err := tx.QueryRow(ctx, `
		SELECT count(*) FROM machines
		WHERE workspace_id = $1 AND kind = 'desktop' AND owner_user_id = $2 AND revoked_at IS NULL`,
		workspaceID, ownerUserID).Scan(&activeCount); err != nil {
		return false, err
	}
	if activeCount > 0 {
		return false, nil
	}
	var reason string
	err := tx.QueryRow(ctx, `
		SELECT coalesce(revocation_reason, '') FROM machines
		WHERE workspace_id = $1 AND kind = 'desktop' AND owner_user_id = $2 AND revoked_at IS NOT NULL
		ORDER BY revoked_at DESC, created_at DESC LIMIT 1`,
		workspaceID, ownerUserID).Scan(&reason)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return reason == "admin_revoked", nil
}

// CreateLocalRuntimeToken issues a one-time token that enrolls the Daemon shipped with the
// desktop app as the caller's own local runtime. The app already contains the binaries, so the
// response only carries the token and its lifetime, not an install command.
func (s *Service) CreateLocalRuntimeToken(ctx context.Context, workspaceID, actorID string, meta RequestMeta) (ConnectToken, error) {
	return s.CreateLocalRuntimeTokenFor(ctx, workspaceID, actorID, LocalRuntimeTarget{}, meta)
}

// CreateLocalRuntimeTokenFor issues a one-time desktop enrollment token after verifying target is not admin-revoked.
func (s *Service) CreateLocalRuntimeTokenFor(ctx context.Context, workspaceID, actorID string, target LocalRuntimeTarget, meta RequestMeta) (ConnectToken, error) {
	token := s.newID()
	expiresAt := s.now().Add(s.opts.ConnectTokenTTL)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return ConnectToken{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	blocked, err := desktopRuntimeAdminRevoked(ctx, tx, workspaceID, actorID, target)
	if err != nil {
		return ConnectToken{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if blocked {
		return ConnectToken{}, v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason": "desktop_runtime_revoked",
			"detail": "管理员已解除本机在该空间的纳管，需管理员在基础设施页面恢复后方可重新连接",
		})
	}

	var sessionID string
	if err := tx.QueryRow(ctx, `
		INSERT INTO machine_connect_tokens (workspace_id, token_hash, created_by, expires_at, kind)
		VALUES ($1, $2, $3, $4, 'desktop') RETURNING id`,
		workspaceID, hashToken(token), actorID, expiresAt).Scan(&sessionID); err != nil {
		return ConnectToken{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
		Action: "machine.connect_token.create", TargetKind: "workspace", TargetID: workspaceID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"kind": "desktop", "expires_at": expiresAt, "ttl_seconds": int(s.opts.ConnectTokenTTL.Seconds())},
	}); err != nil {
		return ConnectToken{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return ConnectToken{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return ConnectToken{Token: token, ExpiresAt: expiresAt, SessionID: sessionID}, nil
}

// DisconnectLocalRuntime disconnects the caller's single active desktop local runtime from one workspace.
func (s *Service) DisconnectLocalRuntime(ctx context.Context, workspaceID, actorID string, meta RequestMeta) (LocalRuntimeStatus, error) {
	return s.DisconnectLocalRuntimeTarget(ctx, workspaceID, actorID, LocalRuntimeTarget{}, meta)
}

// DisconnectLocalRuntimeFor disconnects the specified desktop machine owned by the caller in one workspace.
func (s *Service) DisconnectLocalRuntimeFor(ctx context.Context, workspaceID, actorID, machineID string, meta RequestMeta) (LocalRuntimeStatus, error) {
	return s.DisconnectLocalRuntimeTarget(ctx, workspaceID, actorID, LocalRuntimeTarget{MachineID: machineID}, meta)
}

// DisconnectLocalRuntimeTarget disconnects the targeted desktop machine (by machine_id or device_id)
// owned by the caller in one workspace without affecting their other computers. When neither
// identifier is provided and more than one active desktop device exists, it refuses rather than
// disconnecting every computer.
func (s *Service) DisconnectLocalRuntimeTarget(ctx context.Context, workspaceID, actorID string, target LocalRuntimeTarget, meta RequestMeta) (LocalRuntimeStatus, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return LocalRuntimeStatus{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	trimmedID := strings.TrimSpace(target.MachineID)
	deviceID, err := normalizeDeviceID(target.DeviceID)
	if err != nil {
		return LocalRuntimeStatus{}, err
	}

	var query string
	var args []any
	switch {
	case trimmedID != "":
		if _, err := uuid.Parse(trimmedID); err != nil {
			return LocalRuntimeStatus{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "machine_id"})
		}
		query = `
			SELECT id::text FROM machines
			WHERE workspace_id = $1 AND kind = 'desktop' AND owner_user_id = $2 AND revoked_at IS NULL
			  AND id = $3::uuid
			FOR UPDATE`
		args = []any{workspaceID, actorID, trimmedID}
	case deviceID != "":
		query = `
			SELECT id::text FROM machines
			WHERE workspace_id = $1 AND kind = 'desktop' AND owner_user_id = $2 AND revoked_at IS NULL
			  AND device_id = $3
			FOR UPDATE`
		args = []any{workspaceID, actorID, deviceID}
	default:
		query = `
			SELECT id::text FROM machines
			WHERE workspace_id = $1 AND kind = 'desktop' AND owner_user_id = $2 AND revoked_at IS NULL
			ORDER BY last_seen_at DESC NULLS LAST, created_at DESC
			FOR UPDATE`
		args = []any{workspaceID, actorID}
	}

	rows, err := tx.Query(ctx, query, args...)
	if err != nil {
		return LocalRuntimeStatus{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	machineIDs := make([]string, 0, 2)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return LocalRuntimeStatus{}, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		machineIDs = append(machineIDs, id)
	}
	rows.Close()
	if rows.Err() != nil {
		return LocalRuntimeStatus{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if len(machineIDs) == 0 {
		return LocalRuntimeStatus{State: "disconnected", MachineID: trimmedID}, nil
	}
	if trimmedID == "" && deviceID == "" && len(machineIDs) > 1 {
		return LocalRuntimeStatus{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "machine_id", "reason": "desktop_target_required",
		})
	}

	now := s.now()
	if _, err := tx.Exec(ctx, `
		UPDATE machines SET revoked_at = $3, revocation_reason = 'user_disconnected',
		       daemon_state = 'offline', version = version + 1, updated_at = $3
		WHERE workspace_id = $1 AND id = ANY($2::uuid[])`, workspaceID, machineIDs, now); err != nil {
		return LocalRuntimeStatus{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE machine_credentials SET revoked_at = coalesce(revoked_at, $3)
		WHERE workspace_id = $1 AND machine_id = ANY($2::uuid[])`, workspaceID, machineIDs, now); err != nil {
		return LocalRuntimeStatus{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if s.opts.Repositories != nil {
		for _, id := range machineIDs {
			if err := s.opts.Repositories.RemoveMachine(ctx, tx, workspaceID, id); err != nil {
				return LocalRuntimeStatus{}, err
			}
		}
	}
	for _, id := range machineIDs {
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
			Action: "machine.disconnect", TargetKind: "machine", TargetID: id,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{"kind": "desktop", "reason": "user_disconnected"},
		}); err != nil {
			return LocalRuntimeStatus{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return LocalRuntimeStatus{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	utc := now.UTC()
	return LocalRuntimeStatus{State: "disconnected", MachineID: machineIDs[0], RevokedAt: &utc}, nil
}

// Enroll exchanges a one-time connect instruction for a machine credential.
//
// Connect instructions are single-use: they are voided as soon as the exchange succeeds. If the
// response is lost on the network, a new instruction must be generated rather than allowing replay
// (machine credentials must not be stored in a recoverable form).
func (s *Service) Enroll(ctx context.Context, in EnrollInput, meta RequestMeta) (EnrollResult, error) {
	token := strings.TrimSpace(in.Token)
	if token == "" {
		return EnrollResult{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "token"})
	}
	name, err := normalizeName(in.Name)
	if err != nil {
		return EnrollResult{}, err
	}
	// The hostname only identifies the machine and may be empty; when empty it falls back to the enrollment name for old Daemons.
	hostname := truncateRunes(strings.TrimSpace(in.Hostname), maxHostnameLength)
	if hostname == "" {
		hostname = name
	}
	osName, err := normalizePlatform(in.OS, "unknown")
	if err != nil {
		return EnrollResult{}, err
	}
	arch, err := normalizePlatform(in.Arch, "unknown")
	if err != nil {
		return EnrollResult{}, err
	}
	daemonVersion, err := normalizeVersion(in.DaemonVersion)
	if err != nil {
		return EnrollResult{}, err
	}
	capacity := in.Capacity
	if capacity < 0 || capacity > 1024 {
		return EnrollResult{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "capacity"})
	}
	deviceID, err := normalizeDeviceID(in.DeviceID)
	if err != nil {
		return EnrollResult{}, err
	}

	now := s.now()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return EnrollResult{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var tokenID, workspaceID, tokenKind, tokenCreator string
	var expiresAt time.Time
	var usedAt *time.Time
	err = tx.QueryRow(ctx, `
		SELECT id, workspace_id, expires_at, used_at, kind, created_by::text
		FROM machine_connect_tokens WHERE token_hash = $1 FOR UPDATE`, hashToken(token),
	).Scan(&tokenID, &workspaceID, &expiresAt, &usedAt, &tokenKind, &tokenCreator)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return EnrollResult{}, v1.NewAPIError(v1.ErrUnauthorized, map[string]any{"reason": "connect_token_invalid"})
		}
		return EnrollResult{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if usedAt != nil {
		s.notifyConnectFailure(ctx, workspaceID, tokenCreator, name, "used")
		return EnrollResult{}, v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason": "connect_token_used", "detail": "接入指令已使用；请重新生成，不能在原指令上重试",
		})
	}
	if !expiresAt.After(now) {
		s.notifyConnectFailure(ctx, workspaceID, tokenCreator, name, "expired")
		return EnrollResult{}, v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason": "connect_token_expired", "expires_at": expiresAt,
		})
	}

	var deletedAt *time.Time
	if err := tx.QueryRow(ctx, `SELECT deleted_at FROM workspaces WHERE id = $1`, workspaceID).Scan(&deletedAt); err != nil {
		return EnrollResult{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if deletedAt != nil {
		s.notifyConnectFailure(ctx, workspaceID, tokenCreator, name, "workspace_deleted")
		return EnrollResult{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "workspace_deleted"})
	}

	// Only the desktop runtime is tied to a user; a user-connected machine stays a shared
	// workspace resource and must never be able to claim someone's local Agents.
	owner := ""
	if tokenKind == "desktop" {
		owner = tokenCreator
	}
	// One record per computer: serialize concurrent enrollments of the same hardware identity in
	// this workspace so parallel requests reuse the same machine record cleanly.
	if deviceID != "" {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1 || ':' || $2))`, workspaceID, deviceID); err != nil {
			return EnrollResult{}, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
	}
	reusedID, err := s.reusableMachine(ctx, tx, workspaceID, deviceID, tokenCreator)
	if err != nil {
		return EnrollResult{}, err
	}
	var machineID string
	if tokenKind == "desktop" {
		// Enforce admin revocation per hardware device when available so revoking one computer
		// does not block the user's other desktop devices from enrolling or staying online.
		target := LocalRuntimeTarget{DeviceID: deviceID}
		blocked, err := desktopRuntimeAdminRevoked(ctx, tx, workspaceID, tokenCreator, target)
		if err != nil {
			return EnrollResult{}, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		if blocked {
			return EnrollResult{}, v1.NewAPIError(v1.ErrConflict, map[string]any{
				"reason": "desktop_runtime_revoked",
				"detail": "管理员已解除本机在该空间的纳管，需管理员在基础设施页面恢复后方可重新连接",
			})
		}
	}
	if reusedID != "" {
		// The stored display name stays: renaming is a user decision that a re-enrollment must not undo.
		if _, err := tx.Exec(ctx, `
			UPDATE machine_credentials SET revoked_at = coalesce(revoked_at, $3)
			WHERE workspace_id = $1 AND machine_id = $2`, workspaceID, reusedID, now); err != nil {
			return EnrollResult{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE machines
			SET hostname = $3, os = $4, arch = $5, daemon_version = $6, capacity = $7,
			    host_id = coalesce(nullif($8, ''), host_id), kind = $9,
			    owner_user_id = nullif($10, '')::uuid, device_id = nullif($11, ''),
			    revoked_at = NULL, revocation_reason = NULL, daemon_state = 'unknown',
			    version = version + 1, updated_at = $12
			WHERE workspace_id = $1 AND id = $2`,
			workspaceID, reusedID, hostname, osName, arch, daemonVersion, capacity,
			strings.TrimSpace(in.HostID), tokenKind, owner, deviceID, now); err != nil {
			return EnrollResult{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		machineID = reusedID
	} else if err := tx.QueryRow(ctx, `
		INSERT INTO machines (workspace_id, name, hostname, os, arch, daemon_version, daemon_state, capacity, host_id, kind, owner_user_id, device_id)
		VALUES ($1, $2, $3, $4, $5, $6, 'unknown', $7, nullif($8, ''), $9, nullif($10, '')::uuid, nullif($11, ''))
		RETURNING id`, workspaceID, name, hostname, osName, arch, daemonVersion, capacity,
		strings.TrimSpace(in.HostID), tokenKind, owner, deviceID).Scan(&machineID); err != nil {
		return EnrollResult{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	// Bindings left on an unbound record of this same computer follow it into the live one, so a
	// Daemon replacement does not leave its Agents without a machine.
	if err := s.adoptOrphanBindings(ctx, tx, workspaceID, machineID, now); err != nil {
		return EnrollResult{}, err
	}

	machineToken := s.newID()
	var credentialExpiresAt *time.Time
	if s.opts.CredentialTTL > 0 {
		expires := now.Add(s.opts.CredentialTTL)
		credentialExpiresAt = &expires
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO machine_credentials (workspace_id, machine_id, token_hash, expires_at)
		VALUES ($1, $2, $3, $4)`, workspaceID, machineID, hashToken(machineToken), credentialExpiresAt); err != nil {
		return EnrollResult{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE machine_connect_tokens SET used_at = $2, machine_id = $3 WHERE id = $1`,
		tokenID, now, machineID); err != nil {
		return EnrollResult{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "machine", ActorID: machineID,
		Action: "machine.enroll", TargetKind: "machine", TargetID: machineID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"name": name, "hostname": hostname, "os": osName, "arch": arch, "daemon_version": daemonVersion, "kind": tokenKind},
	}); err != nil {
		return EnrollResult{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return EnrollResult{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if s.notifier != nil && tokenCreator != "" {
		s.notifier.MachineConnected(ctx, workspaceID, machineID, tokenCreator)
	}
	if s.alertProvisioner != nil && tokenKind != "official" && tokenKind != "desktop" {
		_ = s.alertProvisioner(ctx, workspaceID, "machine", machineID, name, tokenCreator)
	}

	return EnrollResult{
		MachineID:                machineID,
		WorkspaceID:              workspaceID,
		MachineToken:             machineToken,
		HeartbeatIntervalSeconds: int(s.opts.HeartbeatInterval.Seconds()),
	}, nil
}

// reusableMachine returns the machine record this hardware already owns in the workspace.
//
// A live record wins over a revoked one, so reconnecting a device continues its history; a revoked
// record is reused when the device comes back after an unbind or a Daemon replacement, which keeps
// one record per computer and its Agent bindings intact. A private local runtime belongs to one
// user, so it is never handed over to another user enrolling the same computer.
func (s *Service) reusableMachine(ctx context.Context, tx pgx.Tx, workspaceID, deviceID, enroller string) (string, error) {
	if deviceID == "" {
		return "", nil
	}
	var machineID string
	err := tx.QueryRow(ctx, `
		SELECT id::text FROM machines
		WHERE workspace_id = $1 AND device_id = $2 AND kind IN ('user', 'desktop')
		  AND coalesce(revocation_reason, '') <> 'admin_revoked'
		  AND (kind <> 'desktop' OR coalesce(owner_user_id::text, '') IN ('', $3))
		ORDER BY (revoked_at IS NULL) DESC, created_at DESC
		LIMIT 1
		FOR UPDATE`, workspaceID, deviceID, enroller).Scan(&machineID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return machineID, nil
}

// adoptOrphanBindings moves Agent bindings from unbound records of the same computer onto the live
// record. A Daemon replacement revokes the previous record, and its Agents would otherwise look
// unbound even though the computer is still connected.
//
// Only unbound records qualify, so a running machine never loses its Agents, and only ones that were
// replaced or unbound without a reason: an administrative unbind or a disconnect from the desktop
// app keeps its bindings until the owner decides otherwise. Only this computer's records are
// considered too: a record that already carries a hardware identity must be the same one, and a
// record from before that identity existed is matched by the host, OS and architecture reported at
// enrollment, plus the owner when it was a private local runtime.
//
// The host falls back to the enrollment name, which is the hostname by default: records enrolled by
// Daemons that did not report a hostname keep an empty column and would never match otherwise.
func (s *Service) adoptOrphanBindings(ctx context.Context, tx pgx.Tx, workspaceID, machineID string, now time.Time) error {
	var host, osName, arch, owner, kind, deviceID string
	if err := tx.QueryRow(ctx, `
		SELECT coalesce(nullif(trim(hostname), ''), name), os, arch,
		       coalesce(owner_user_id::text, ''), kind, coalesce(device_id, '')
		FROM machines WHERE workspace_id = $1 AND id = $2`, workspaceID, machineID,
	).Scan(&host, &osName, &arch, &owner, &kind, &deviceID); err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if strings.TrimSpace(host) == "" {
		return nil
	}
	rows, err := tx.Query(ctx, `
		SELECT m.id::text FROM machines m
		WHERE m.workspace_id = $1 AND m.revoked_at IS NOT NULL AND m.id <> $2
		  AND coalesce(nullif(trim(m.hostname), ''), m.name) = $3 AND m.os = $4 AND m.arch = $5
		  AND coalesce(m.revocation_reason, '') NOT IN ('admin_revoked', 'user_disconnected')
		  AND (m.device_id IS NULL OR m.device_id = $7)
		  AND (m.kind <> 'desktop' OR coalesce(m.owner_user_id::text, '') = $6)
		  AND EXISTS (SELECT 1 FROM agents a WHERE a.workspace_id = $1 AND a.machine_id = m.id)`,
		workspaceID, machineID, host, osName, arch, owner, deviceID)
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	orphans := make([]string, 0, 1)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		orphans = append(orphans, id)
	}
	rows.Close()
	if rows.Err() != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if len(orphans) == 0 {
		return nil
	}
	return moveBindings(ctx, tx, workspaceID, orphans, machineID, now)
}

// moveBindings rebinds Agents, and their current configuration version, from the given machines to one target.
func moveBindings(ctx context.Context, tx pgx.Tx, workspaceID string, from []string, target string, now time.Time) error {
	if _, err := tx.Exec(ctx, `
		UPDATE agent_config_versions v SET machine_id = $3
		FROM agents a
		WHERE a.id = v.agent_id AND a.workspace_id = $1 AND v.version = a.config_version
		  AND a.machine_id = ANY($2::uuid[])`, workspaceID, from, target); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE agents SET machine_id = $3, updated_at = $4
		WHERE workspace_id = $1 AND machine_id = ANY($2::uuid[])`,
		workspaceID, from, target, now); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	return nil
}

// Heartbeat validates the machine credential and updates last contact and tool status. Revoked machines get machine_revoked.
// Runtime skill report limits: count, field, and content lengths must all be bounded so one probe cannot blow up the machine record.
// The shared Agent Skills library is reported once per installed tool, so the count covers several runtimes.
const (
	maxRuntimeSkills     = 1000
	maxRuntimeSkillName  = 80
	maxRuntimeSkillDesc  = 500
	maxRuntimeSkillPath  = 512
	maxRuntimeSkillBytes = 20000
)

// normalizeRuntimeSkills validates and normalizes the report; anything invalid rejects the whole batch instead of silently dropping entries.
func normalizeRuntimeSkills(items []RuntimeSkill) ([]RuntimeSkill, error) {
	if len(items) > maxRuntimeSkills {
		return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "runtime_skills"})
	}
	seen := make(map[string]bool, len(items))
	out := make([]RuntimeSkill, 0, len(items))
	for _, item := range items {
		tool := strings.TrimSpace(item.Tool)
		if !knownTools[tool] {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "runtime_skills.tool"})
		}
		name := strings.TrimSpace(item.Name)
		if name == "" || len([]rune(name)) > maxRuntimeSkillName {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "runtime_skills.name"})
		}
		description := strings.TrimSpace(item.Description)
		if len([]rune(description)) > maxRuntimeSkillDesc {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "runtime_skills.description"})
		}
		skillPath := strings.TrimSpace(item.Path)
		if skillPath == "" || len([]rune(skillPath)) > maxRuntimeSkillPath {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "runtime_skills.path"})
		}
		hash := strings.TrimSpace(item.Hash)
		if hash == "" || len(hash) > 64 {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "runtime_skills.hash"})
		}
		if len([]rune(item.Content)) > maxRuntimeSkillBytes {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "runtime_skills.content"})
		}
		sourceURL := strings.TrimSpace(item.SourceURL)
		if len([]rune(sourceURL)) > 1024 {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "runtime_skills.source_url"})
		}
		key := tool + "\u0000" + skillPath
		if seen[key] {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "runtime_skills"})
		}
		seen[key] = true
		out = append(out, RuntimeSkill{
			Tool: tool, Name: name, Description: description, Path: skillPath,
			Hash: hash, SourceURL: sourceURL, Content: item.Content,
		})
	}
	return out, nil
}

// mergeRuntimeSkills merges a probe snapshot with the previous cache:
//   - a probe is a full snapshot, so skills absent this time are considered deleted on the tool side;
//   - when a probe carries no content, keep the previous content instead of clearing usable data;
//   - when content, name, and description are unchanged, keep the previous updated time so the UI can show the last actual change.
func mergeRuntimeSkills(previous []RuntimeSkill, incoming []RuntimeSkill, now time.Time) []RuntimeSkill {
	byKey := make(map[string]RuntimeSkill, len(previous))
	for _, item := range previous {
		byKey[item.Tool+"\u0000"+item.Path] = item
	}
	out := make([]RuntimeSkill, 0, len(incoming))
	for _, item := range incoming {
		old, seen := byKey[item.Tool+"\u0000"+item.Path]
		if seen && strings.TrimSpace(item.Content) == "" {
			if item.Hash == "" {
				item.Hash = old.Hash
			}
			// Keep the previous content when unchanged; a changed hash means the tool-side content changed,
			// so old content cannot pair with the new hash — clear it and let import re-read content by path.
			if item.Hash == old.Hash {
				item.Content = old.Content
			}
		}
		item.UpdatedAt = now.UTC()
		if seen && old.Hash == item.Hash && old.Name == item.Name &&
			old.Description == item.Description && old.Content == item.Content &&
			old.SourceURL == item.SourceURL {
			item.UpdatedAt = old.UpdatedAt
		}
		out = append(out, item)
	}
	return out
}

// normalizeRepositories validates Daemon-reported repository summaries: count, field lengths, and worktree count are bounded;
// anything invalid rejects the whole batch instead of silently dropping entries. nil and empty array have different meanings and must be preserved.
func normalizeRepositories(items []repository.Report) ([]repository.Report, error) {
	if items == nil {
		return nil, nil
	}
	if len(items) > 200 {
		return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "repositories"})
	}
	out := make([]repository.Report, 0, len(items))
	seen := make(map[string]bool, len(items))
	for _, item := range items {
		url := strings.TrimSpace(item.URL)
		name := strings.TrimSpace(item.Name)
		branch := strings.TrimSpace(item.DefaultBranch)
		if url == "" || len(url) > 2048 || name == "" || len([]rune(name)) > 120 ||
			len([]rune(branch)) > 200 || item.WorktreeCount < 0 || item.WorktreeCount > 10000 {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "repositories"})
		}
		if seen[url] {
			continue
		}
		seen[url] = true
		out = append(out, repository.Report{
			URL: url, Name: name, DefaultBranch: branch,
			WorktreeCount: item.WorktreeCount, LastUsedAt: item.LastUsedAt,
		})
	}
	return out, nil
}

func (s *Service) Heartbeat(ctx context.Context, machineToken string, in HeartbeatInput, meta RequestMeta) (HeartbeatResult, error) {
	token := strings.TrimSpace(machineToken)
	if token == "" {
		return HeartbeatResult{}, v1.NewAPIError(v1.ErrUnauthorized, map[string]any{"reason": "machine_token_missing"})
	}
	tools, err := normalizeTools(in.Tools)
	if err != nil {
		return HeartbeatResult{}, err
	}
	bundledTools, err := normalizeTools(in.BundledTools)
	if err != nil {
		return HeartbeatResult{}, err
	}
	daemonVersion, err := normalizeVersion(in.DaemonVersion)
	if err != nil {
		return HeartbeatResult{}, err
	}
	capacity := in.Capacity
	if capacity < 0 || capacity > 1024 {
		return HeartbeatResult{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "capacity"})
	}
	state := strings.TrimSpace(in.DaemonState)
	if state == "" {
		state = "online"
	}
	if state != "online" && state != "offline" && state != "unknown" {
		return HeartbeatResult{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "daemon_state"})
	}
	updateCapabilities, err := normalizeUpdateCapabilities(in.UpdateCapabilities)
	if err != nil {
		return HeartbeatResult{}, err
	}
	updatePolicy, err := normalizeUpdatePolicy(in.UpdatePolicy)
	if err != nil {
		return HeartbeatResult{}, err
	}
	updateReported, err := normalizeUpdateState(in.UpdateState)
	if err != nil {
		return HeartbeatResult{}, err
	}
	hostID := strings.TrimSpace(in.HostID)
	if len(hostID) > 64 {
		return HeartbeatResult{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "host_id", "reason": "too_long"})
	}
	deviceID, err := normalizeDeviceID(in.DeviceID)
	if err != nil {
		return HeartbeatResult{}, err
	}
	infraVersion, err := normalizeVersion(in.InfraVersion)
	if err != nil {
		return HeartbeatResult{}, err
	}
	repositories, err := normalizeRepositories(in.Repositories)
	if err != nil {
		return HeartbeatResult{}, err
	}

	now := s.now()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return HeartbeatResult{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var credentialID, machineID, workspaceID string
	var machineRevokedAt, workspaceDeletedAt, credentialExpiresAt, credentialRevokedAt *time.Time
	var toolProbeRequested bool
	var previousState string
	snapshot := machineRow{}
	var reportedErrorCode string
	err = tx.QueryRow(ctx, `
		SELECT c.id, c.machine_id, c.workspace_id, c.revoked_at, c.expires_at, m.revoked_at, w.deleted_at,
		       m.os, m.arch, coalesce(m.daemon_version, ''), m.daemon_state, coalesce(m.desired_daemon_version, ''),
		       m.update_state, coalesce(m.update_target_version, ''), coalesce(m.update_error_code, ''),
		       m.update_policy, m.update_capabilities, coalesce(m.update_operation_id::text, ''), coalesce(uo.forced, false),
		       m.tool_probe_requested_at IS NOT NULL
		FROM machine_credentials c
		JOIN machines m ON m.id = c.machine_id
		JOIN workspaces w ON w.id = c.workspace_id
		LEFT JOIN machine_update_operations uo ON uo.id = m.update_operation_id
		WHERE c.token_hash = $1`, hashToken(token),
	).Scan(&credentialID, &machineID, &workspaceID, &credentialRevokedAt, &credentialExpiresAt,
		&machineRevokedAt, &workspaceDeletedAt, &snapshot.OS, &snapshot.Arch, &snapshot.DaemonVersion, &previousState,
		&snapshot.DesiredDaemonVersion, &snapshot.UpdateState, &snapshot.UpdateTarget,
		&reportedErrorCode, &snapshot.UpdatePolicy, &snapshot.Capabilities,
		&snapshot.OperationID, &snapshot.ForcedOperation, &toolProbeRequested)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return HeartbeatResult{}, v1.NewAPIError(v1.ErrUnauthorized, map[string]any{"reason": "machine_token_invalid"})
		}
		return HeartbeatResult{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if credentialRevokedAt != nil || machineRevokedAt != nil || workspaceDeletedAt != nil {
		// Revoked: the Daemon deletes its local registration based on this, without affecting the same machine's registrations in other workspaces.
		return HeartbeatResult{}, v1.NewAPIError(v1.ErrUnauthorized, map[string]any{"reason": "machine_revoked"})
	}
	if credentialExpiresAt != nil && !credentialExpiresAt.After(now) {
		return HeartbeatResult{}, v1.NewAPIError(v1.ErrUnauthorized, map[string]any{
			"reason": "machine_credential_expired", "expires_at": credentialExpiresAt,
		})
	}

	toolsJSON, err := json.Marshal(tools)
	if err != nil {
		return HeartbeatResult{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	bundledToolsJSON, err := json.Marshal(bundledTools)
	if err != nil {
		return HeartbeatResult{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	var vdesktopJSON []byte
	if sanitizedVD := sanitizeVirtualDesktopStatus(in.VirtualDesktop); sanitizedVD != nil {
		vdesktopJSON, _ = json.Marshal(sanitizedVD)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE machines
		SET daemon_version = $2, daemon_state = $3, last_seen_at = $4, tools = $5,
		    capacity = $6, updated_at = $4,
		    host_id = coalesce(nullif($7, ''), host_id),
		    update_capabilities = $8, update_policy = $9, infra_version = $10,
		    tool_probe_requested_at = CASE WHEN $12 THEN NULL ELSE tool_probe_requested_at END,
		    tools_probed_at = CASE WHEN $12 THEN $4 ELSE tools_probed_at END,
		    device_id = coalesce(nullif($13, ''), device_id),
		    bundled_tools = $14,
		    virtual_desktop_status = COALESCE($15, virtual_desktop_status)
		WHERE id = $1 AND workspace_id = $11`,
		machineID, daemonVersion, state, now, toolsJSON, capacity,
		hostID, updateCapabilities, updatePolicy, infraVersion, workspaceID, in.ToolProbeServed, deviceID,
		bundledToolsJSON, vdesktopJSON); err != nil {
		return HeartbeatResult{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	// Bindings left on an unbound duplicate of this computer follow it, so a replaced Daemon does not
	// leave its Agents without a machine; it runs until none are left, and is a read-only pass after.
	if err := s.adoptOrphanBindings(ctx, tx, workspaceID, machineID, now); err != nil {
		return HeartbeatResult{}, err
	}

	// Converge the desired version: write back the Daemon-reported phase first, then decide whether to send an update.
	snapshot.ID, snapshot.DaemonVersion = machineID, daemonVersion
	snapshot.Reported = updateReported
	desired, patch := s.planUpdate(ctx, snapshot)
	if patch.clearDesired {
		// The desired value is spent once observed: clearing it keeps policy auto machines following the release target
		// instead of being pinned to the version an admin pushed once.
		if _, err := tx.Exec(ctx, `
			UPDATE machines SET desired_daemon_version = NULL, updated_at = $3
			WHERE id = $1 AND workspace_id = $2`, machineID, workspaceID, now); err != nil {
			return HeartbeatResult{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
	}
	if patch.completed && snapshot.UpdateState != UpdateStateIdle {
		// Already idle means the previous beat already committed it: do not write again, avoiding a completion-time refresh every 15 seconds.
		if _, err := tx.Exec(ctx, `
			UPDATE machines SET update_state = $3, update_error_code = NULL, update_attempts = 0,
			    update_deferred_seconds = 0, update_completed_at = $4, updated_at = $4
			WHERE id = $1 AND workspace_id = $2`, machineID, workspaceID, UpdateStateIdle, now); err != nil {
			return HeartbeatResult{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
	} else if !patch.completed {
		nextState, nextError := resolveUpdatePersistence(snapshot, updateReported, reportedErrorCode, desired != nil, patch)
		if _, err := tx.Exec(ctx, `
			UPDATE machines SET update_state = $3, update_error_code = nullif($4, ''),
			    update_attempts = $5, update_deferred_seconds = $6,
			    update_target_version = coalesce(nullif($7, ''), update_target_version), updated_at = $8
			WHERE id = $1 AND workspace_id = $2`,
			machineID, workspaceID, nextState, nextError, updateReported.Attempts,
			updateReported.DeferredSeconds, updateReported.TargetVersion, now); err != nil {
			return HeartbeatResult{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
	}
	if _, err := tx.Exec(ctx, `
		UPDATE machine_credentials SET last_used_at = $2 WHERE id = $1`, credentialID, now); err != nil {
		return HeartbeatResult{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	collector, err := collectorHeartbeat(ctx, tx, workspaceID, machineID, in.CollectorStatus, now)
	if err != nil {
		return HeartbeatResult{}, err
	}
	if s.opts.Repositories != nil && repositories != nil {
		if err := s.opts.Repositories.ReportCaches(ctx, tx, workspaceID, machineID, repositories, now); err != nil {
			return HeartbeatResult{}, err
		}
	}
	if toolQuotas := normalizeToolQuotas(in.ToolQuotas, now); len(toolQuotas) > 0 {
		if err := upsertToolQuotasTx(ctx, tx, workspaceID, machineID, toolQuotas, now); err != nil {
			return HeartbeatResult{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return HeartbeatResult{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if s.collectorResolver != nil && in.CollectorStatus != nil {
		if resolved, resolveErr := s.collectorResolver(ctx, workspaceID, machineID, collector); resolveErr == nil && resolved != nil {
			collector = resolved
		}
	}
	if s.notifier != nil && previousState == "online" && state != "online" {
		s.notifier.MachineDisconnected(ctx, workspaceID, machineID)
	}
	return HeartbeatResult{
		MachineID:                machineID,
		WorkspaceID:              workspaceID,
		State:                    "active",
		HeartbeatIntervalSeconds: int(s.opts.HeartbeatInterval.Seconds()),
		ServerTime:               now,
		Update:                   desired,
		Collector:                collector,
		// Keep asking until the Daemon confirms it re-detected, so a refresh click never waits forever on a stale catalog.
		ToolProbe: toolProbeRequested && !in.ToolProbeServed,
	}, nil
}

// List returns machine registrations in the workspace, newest first. Revoked machines are kept as history.
//
// The probed runtime skill inventory is deliberately left out: it is a per-machine snapshot that can hold
// hundreds of skills (hundreds of kilobytes for one machine), and every page that only needs "is this
// machine online" would pay for it. `GET /machines/{machine_id}/runtime-skills` is the read path for the
// inventory itself, so the list stays a small document even on a slow uplink.
func (s *Service) List(ctx context.Context, workspaceID string) ([]Machine, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT m.id, m.kind, coalesce(m.owner_user_id::text, ''), coalesce(nullif(u.display_name, ''), u.email, ''),
		       coalesce(m.revocation_reason, ''), m.name, coalesce(m.hostname, ''), m.os, m.arch,
		       coalesce(m.daemon_version, ''), m.daemon_state, m.last_seen_at,
		       m.tools, m.runtime_mcp_servers, m.runtime_skills_probed_at, m.tools_probed_at,
		       m.created_at, m.revoked_at, m.version,
		       coalesce(m.host_id, ''), m.update_capabilities, m.update_policy,
		       coalesce(m.desired_daemon_version, ''), m.update_state,
		       coalesce(m.update_target_version, ''), coalesce(m.update_error_code, ''),
		       m.update_attempts, m.update_deferred_seconds, m.update_requested_at, m.update_completed_at,
		       coalesce(m.update_operation_id::text, ''), coalesce(m.infra_version, ''),
		       m.virtual_desktop_status, m.virtual_desktop_pool_config, m.virtual_desktop_pool_status
		FROM machines m
		LEFT JOIN users u ON u.id = m.owner_user_id
		WHERE m.workspace_id = $1 AND m.kind IN ('user', 'desktop')
		ORDER BY m.created_at DESC`, workspaceID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()

	now := s.now()
	poolCounts := vdesktoppool.MachinePoolCounts(ctx, s.pool, workspaceID)
	out := make([]Machine, 0)
	for rows.Next() {
		var item Machine
		var toolsJSON, runtimeMCPJSON, vdesktopJSON, poolCfgJSON, poolStatusJSON []byte
		var revokedAt *time.Time
		if err := rows.Scan(&item.ID, &item.Kind, &item.OwnerUserID, &item.OwnerName, &item.RevocationReason,
			&item.Name, &item.Hostname, &item.OS, &item.Arch, &item.DaemonVersion,
			&item.DaemonState, &item.LastSeenAt, &toolsJSON, &runtimeMCPJSON,
			&item.RuntimeSkillsProbedAt, &item.ToolsProbedAt, &item.CreatedAt, &revokedAt, &item.Version,
			&item.HostID, &item.UpdateCapabilities, &item.UpdatePolicy,
			&item.DesiredDaemonVersion, &item.UpdateState,
			&item.UpdateTargetVersion, &item.UpdateErrorCode,
			&item.UpdateAttempts, &item.UpdateDeferredSeconds, &item.UpdateRequestedAt, &item.UpdateCompletedAt,
			&item.UpdateOperationID, &item.InfraVersion, &vdesktopJSON, &poolCfgJSON, &poolStatusJSON); err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if len(vdesktopJSON) > 0 {
			var vd v1.VirtualDesktopStatus
			if err := json.Unmarshal(vdesktopJSON, &vd); err == nil {
				item.VirtualDesktop = &vd
			}
		}
		counts := poolCounts[item.ID]
		item.VirtualDesktopPool = vdesktoppool.BuildPoolSummary(poolCfgJSON, poolStatusJSON, counts[0], counts[1], s.opts.DefaultVDesktopImage)
		item.Tools = []Tool{}
		if len(toolsJSON) > 0 {
			if err := json.Unmarshal(toolsJSON, &item.Tools); err != nil {
				return nil, v1.NewAPIError(v1.ErrInternal, map[string]any{"reason": "invalid_stored_tools"})
			}
			if item.Tools == nil {
				item.Tools = []Tool{}
			}
			normalizeStoredCapabilityStatuses(item.Tools)
		}
		item.RuntimeSkills = []RuntimeSkill{}
		item.RuntimeMCPServers = []RuntimeMCPServer{}
		if len(runtimeMCPJSON) > 0 {
			if err := json.Unmarshal(runtimeMCPJSON, &item.RuntimeMCPServers); err != nil {
				return nil, v1.NewAPIError(v1.ErrInternal, map[string]any{"reason": "invalid_stored_runtime_mcp"})
			}
			if item.RuntimeMCPServers == nil {
				item.RuntimeMCPServers = []RuntimeMCPServer{}
			}
		}
		if item.RuntimeSkillsProbedAt != nil {
			utc := item.RuntimeSkillsProbedAt.UTC()
			item.RuntimeSkillsProbedAt = &utc
		}
		if item.ToolsProbedAt != nil {
			utc := item.ToolsProbedAt.UTC()
			item.ToolsProbedAt = &utc
		}
		item.CreatedAt = item.CreatedAt.UTC()
		if item.LastSeenAt != nil {
			utc := item.LastSeenAt.UTC()
			item.LastSeenAt = &utc
		}
		if revokedAt != nil {
			item.DaemonState = "offline"
			item.Registrations = []Registration{{WorkspaceID: workspaceID, State: "revoked"}}
		} else {
			item.DaemonState = deriveState(item.LastSeenAt, now, s.opts.OfflineAfter)
			item.Registrations = []Registration{{WorkspaceID: workspaceID, State: "active"}}
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, v1.NewAPIError(v1.ErrInternal, nil)
	}
	quotasByMachine, err := loadWorkspaceQuotas(ctx, s.pool, workspaceID)
	if err != nil {
		return nil, err
	}
	for i := range out {
		quotas := quotasByMachine[out[i].ID]
		if len(quotas) == 0 {
			continue
		}
		out[i].ToolQuotas = quotas
		byTool := make(map[string]v1.ToolQuota, len(quotas))
		for _, q := range quotas {
			byTool[q.Tool] = q
		}
		for j := range out[i].Tools {
			if q, ok := byTool[out[i].Tools[j].Tool]; ok {
				copyQ := q
				out[i].Tools[j].Quota = &copyQ
			}
		}
	}
	return out, nil
}

// RequestToolProbe marks the machine as needing a tool catalog re-detection.
//
// Repeated requests keep the earliest request time: every heartbeat carries the request until the Daemon
// reports it re-detected (ToolProbeServed), so concurrent refresh clicks cannot be lost.
func (s *Service) RequestToolProbe(ctx context.Context, workspaceID, machineID string) error {
	if _, err := uuid.Parse(machineID); err != nil {
		return v1.NewAPIError(v1.ErrNotFound, nil)
	}
	tag, err := s.pool.Exec(ctx, `
		UPDATE machines
		SET tool_probe_requested_at = COALESCE(tool_probe_requested_at, now()), updated_at = now()
		WHERE workspace_id = $1 AND id = $2 AND revoked_at IS NULL`, workspaceID, machineID)
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if tag.RowsAffected() == 0 {
		return v1.NewAPIError(v1.ErrNotFound, nil)
	}
	return nil
}

// RuntimeSkills returns runtime skill metadata for a machine (without content).
// When the snapshot is stale it probes on demand first (see skill_probe.go); revoked or cross-workspace
// machines are treated as nonexistent to avoid leaking existence.
func (s *Service) RuntimeSkills(ctx context.Context, workspaceID, machineID string) ([]RuntimeSkill, error) {
	items, _, err := s.ProbeRuntimeSkills(ctx, workspaceID, machineID)
	if err != nil {
		return nil, err
	}
	for i := range items {
		items[i].Content = ""
	}
	return items, nil
}

// deriveState derives online state from last contact; client-claimed state is not used.
func deriveState(lastSeen *time.Time, now time.Time, offlineAfter time.Duration) string {
	if lastSeen == nil {
		return "unknown"
	}
	if now.Sub(*lastSeen) <= offlineAfter {
		return "online"
	}
	return "offline"
}

// Revoke removes the platform binding between a machine and a workspace. The real machine is not destroyed,
// and the same machine's registrations in other workspaces are unaffected.
func (s *Service) Revoke(ctx context.Context, workspaceID, machineID, actorID string, meta RequestMeta) (RevokeResult, error) {
	if _, err := uuid.Parse(machineID); err != nil {
		return RevokeResult{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "machine_id"})
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return RevokeResult{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	now := s.now()
	// The official runtime is managed by the platform: unbinding it would silently disable every
	// Agent bound to it, so it is not a user-revocable machine.
	var kind string
	if err := tx.QueryRow(ctx, `
		SELECT kind FROM machines WHERE workspace_id = $1 AND id = $2 FOR UPDATE`,
		workspaceID, machineID).Scan(&kind); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return RevokeResult{}, v1.NewAPIError(v1.ErrNotFound, nil)
		}
		return RevokeResult{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if kind == "official" {
		return RevokeResult{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "official_runtime_managed"})
	}
	tag, err := tx.Exec(ctx, `
		UPDATE machines
		SET revocation_reason = CASE WHEN revoked_at IS NULL THEN 'admin_revoked' ELSE revocation_reason END,
		    revoked_at = coalesce(revoked_at, $3),
		    daemon_state = 'offline',
		    version = version + 1,
		    updated_at = $3
		WHERE workspace_id = $1 AND id = $2`, workspaceID, machineID, now)
	if err != nil {
		return RevokeResult{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if tag.RowsAffected() == 0 {
		return RevokeResult{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE machine_credentials SET revoked_at = coalesce(revoked_at, $3)
		WHERE workspace_id = $1 AND machine_id = $2`, workspaceID, machineID, now); err != nil {
		return RevokeResult{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if s.opts.Repositories != nil {
		if err := s.opts.Repositories.RemoveMachine(ctx, tx, workspaceID, machineID); err != nil {
			return RevokeResult{}, err
		}
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
		Action: "machine.revoke", TargetKind: "machine", TargetID: machineID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"kind": kind, "detail": "解除平台绑定，不销毁真实机器"},
	}); err != nil {
		return RevokeResult{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return RevokeResult{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return RevokeResult{
		MachineID: machineID,
		State:     "revoked",
		Detail:    "已解除平台绑定；真实机器与同机其他空间登记不受影响",
	}, nil
}

// Restore lifts an administrative revocation block on a desktop machine so its owner can reconnect
// their desktop Daemon (either via desktop settings or on next launch). Credentials are never
// un-revoked; re-enrollment issues a fresh credential and carries over Agents bound to this device.
func (s *Service) Restore(ctx context.Context, workspaceID, machineID, actorID string, meta RequestMeta) (RestoreResult, error) {
	if _, err := uuid.Parse(machineID); err != nil {
		return RestoreResult{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "machine_id"})
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return RestoreResult{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var kind, ownerUserID string
	var revokedAt *time.Time
	err = tx.QueryRow(ctx, `
		SELECT kind, coalesce(owner_user_id::text, ''), revoked_at
		FROM machines WHERE workspace_id = $1 AND id = $2 FOR UPDATE`,
		workspaceID, machineID).Scan(&kind, &ownerUserID, &revokedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return RestoreResult{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	if err != nil {
		return RestoreResult{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if kind != "desktop" {
		return RestoreResult{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "machine_not_restorable"})
	}
	if revokedAt == nil {
		return RestoreResult{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "machine_already_active"})
	}
	now := s.now()
	if _, err := tx.Exec(ctx, `
		UPDATE machines
		SET revocation_reason = 'restored', version = version + 1, updated_at = $3
		WHERE workspace_id = $1 AND id = $2`,
		workspaceID, machineID, now); err != nil {
		return RestoreResult{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
		Action: "machine.restore", TargetKind: "machine", TargetID: machineID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"kind": "desktop", "owner_user_id": ownerUserID},
	}); err != nil {
		return RestoreResult{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return RestoreResult{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return RestoreResult{
		MachineID: machineID,
		State:     "restored",
		Detail:    "已允许重新接入；用户可在桌面端设置中重新连接或重启桌面端自动恢复",
	}, nil
}

// Rename changes a machine's display name. The hostname stays the same: renaming only affects display,
// not which machine this is. Revoked registrations are kept as history and no longer accept renames
// (consistent with other writes after revocation).
func (s *Service) Rename(ctx context.Context, workspaceID, machineID, name, actorID string, meta RequestMeta) (RenameResult, error) {
	if _, err := uuid.Parse(machineID); err != nil {
		return RenameResult{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "machine_id"})
	}
	normalized, err := normalizeMachineName(name)
	if err != nil {
		return RenameResult{}, err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return RenameResult{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var previous string
	var revokedAt *time.Time
	var kind string
	err = tx.QueryRow(ctx, `
		SELECT name, revoked_at, kind FROM machines
		WHERE workspace_id = $1 AND id = $2 FOR UPDATE`, workspaceID, machineID).Scan(&previous, &revokedAt, &kind)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return RenameResult{}, v1.NewAPIError(v1.ErrNotFound, nil)
		}
		return RenameResult{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if revokedAt != nil {
		return RenameResult{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "machine_revoked"})
	}
	if kind == "official" {
		return RenameResult{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "official_runtime_managed"})
	}

	now := s.now()
	var version int
	if err := tx.QueryRow(ctx, `
		UPDATE machines SET name = $3, version = version + 1, updated_at = $4
		WHERE workspace_id = $1 AND id = $2
		RETURNING version`, workspaceID, machineID, normalized, now).Scan(&version); err != nil {
		return RenameResult{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
		Action: "machine.rename", TargetKind: "machine", TargetID: machineID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"from": previous, "to": normalized},
	}); err != nil {
		return RenameResult{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return RenameResult{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return RenameResult{MachineID: machineID, Name: normalized, Version: version}, nil
}

// Reaper plugs the machine module into workspace deletion: unbind only, never destroy.
type Reaper struct{}

// Name implements team.Reaper.
func (Reaper) Name() string { return "machines" }

// Inventory counts still-active machine registrations and marks them as external resources to unbind.
func (Reaper) Inventory(ctx context.Context, db *pgxpool.Pool, workspaceID string) (team.Inventory, error) {
	var inventory team.Inventory
	rows, err := db.Query(ctx, `
		SELECT id, name FROM machines
		WHERE workspace_id = $1 AND revoked_at IS NULL
		ORDER BY created_at`, workspaceID)
	if err != nil {
		return team.Inventory{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var external team.ExternalResource
		external.Kind = "machine"
		external.Action = "unbind"
		if err := rows.Scan(&external.ID, &external.Name); err != nil {
			return team.Inventory{}, err
		}
		inventory.External = append(inventory.External, external)
	}
	if err := rows.Err(); err != nil {
		return team.Inventory{}, err
	}
	return inventory, nil
}

// Detach revokes machine credentials and registrations in the same transaction; it does not touch the real machine.
func (Reaper) Detach(ctx context.Context, tx pgx.Tx, workspaceID string) (team.ReapResult, error) {
	// Unused connect instructions become invalid with workspace deletion; only token hashes are stored, so marking them used is enough.
	if _, err := tx.Exec(ctx, `
		UPDATE machine_connect_tokens SET used_at = coalesce(used_at, now())
		WHERE workspace_id = $1 AND used_at IS NULL`, workspaceID); err != nil {
		return team.ReapResult{}, fmt.Errorf("invalidate connect tokens: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE machine_credentials SET revoked_at = coalesce(revoked_at, now())
		WHERE workspace_id = $1`, workspaceID); err != nil {
		return team.ReapResult{}, fmt.Errorf("revoke machine credentials: %w", err)
	}
	tag, err := tx.Exec(ctx, `
		UPDATE machines SET revoked_at = coalesce(revoked_at, now()), daemon_state = 'offline',
		       version = version + 1, updated_at = now()
		WHERE workspace_id = $1 AND revoked_at IS NULL`, workspaceID)
	if err != nil {
		return team.ReapResult{}, fmt.Errorf("unbind machines: %w", err)
	}
	return team.ReapResult{
		Resource: "machines",
		State:    "detached",
		Affected: int(tag.RowsAffected()),
		Detail:   "已解除平台绑定并撤销机器凭据；真实机器未被销毁",
	}, nil
}

// Name length limits match enrollment: enrollment names, display names, and hostnames must all be bounded.
const (
	maxMachineNameLength = 120
	maxHostnameLength    = 255
)

func normalizeName(value string) (string, error) {
	name := strings.TrimSpace(value)
	if name == "" {
		name = "machine"
	}
	if len([]rune(name)) > maxMachineNameLength {
		return "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "name", "reason": "too_long"})
	}
	return name, nil
}

// normalizeMachineName is for renames: the name is user input, so an empty value must not silently become the default.
func normalizeMachineName(value string) (string, error) {
	name := strings.TrimSpace(value)
	if name == "" {
		return "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "name", "reason": "required"})
	}
	if len([]rune(name)) > maxMachineNameLength {
		return "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "name", "reason": "too_long"})
	}
	return name, nil
}

func truncateRunes(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit])
}

func normalizePlatform(value, fallback string) (string, error) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return fallback, nil
	}
	if len(trimmed) > 40 {
		return "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "platform", "reason": "too_long"})
	}
	return trimmed, nil
}

func normalizeVersion(value string) (string, error) {
	trimmed := strings.TrimSpace(value)
	if len(trimmed) > 120 {
		return "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "daemon_version", "reason": "too_long"})
	}
	return trimmed, nil
}

// maxDeviceIDLength bounds the reported hardware identity; the Daemon sends a hash, not a serial.
const maxDeviceIDLength = 64

// normalizeDeviceID validates the hardware identity reported by a Daemon. Only an opaque token is
// accepted, because the value is compared and may be echoed back.
func normalizeDeviceID(value string) (string, error) {
	trimmed := strings.ToLower(strings.TrimSpace(value))
	if trimmed == "" {
		return "", nil
	}
	if len(trimmed) > maxDeviceIDLength {
		return "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "device_id", "reason": "too_long"})
	}
	for _, r := range trimmed {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			continue
		}
		return "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "device_id", "reason": "malformed"})
	}
	return trimmed, nil
}

// normalizeTools validates the Daemon-reported tool matrix and rejects tools or capability names outside the contract.
func normalizeTools(in []Tool) ([]Tool, error) {
	if len(in) > len(knownTools) {
		return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "tools", "reason": "too_many"})
	}
	out := make([]Tool, 0, len(in))
	for _, tool := range in {
		if !knownTools[tool.Tool] {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "tools", "reason": "unknown_tool"})
		}
		if len(tool.Version) > 120 || len(tool.Reason) > 200 {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "tools", "reason": "field_too_long"})
		}
		capabilities := make([]Capability, 0, len(tool.Capabilities))
		for _, capability := range tool.Capabilities {
			if !knownCapabilities[capability.Name] {
				return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
					"field": "tools.capabilities", "reason": "unknown_capability",
				})
			}
			if capability.Status == "unverified" {
				// Map legacy unverified capability statuses from older Daemons to unsupported.
				capability.Status = "unsupported"
			}
			if !knownCapabilityStatuses[capability.Status] {
				return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
					"field": "tools.capabilities", "reason": "unknown_status",
				})
			}
			if len(capability.Note) > 500 {
				return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
					"field": "tools.capabilities", "reason": "note_too_long",
				})
			}
			capabilities = append(capabilities, capability)
		}
		models, err := normalizeModels(tool.Models)
		if err != nil {
			return nil, err
		}
		out = append(out, Tool{
			Tool:             tool.Tool,
			Installed:        tool.Installed,
			Version:          tool.Version,
			Authenticated:    tool.Authenticated,
			VersionSupported: tool.VersionSupported,
			Reason:           tool.Reason,
			Capabilities:     capabilities,
			Models:           models,
		})
	}
	return out, nil
}

// normalizeModels validates catalog size and value lengths: the catalog comes from tool output and must not be accepted unconditionally.
func normalizeModels(in []ModelOption) ([]ModelOption, error) {
	const (
		maxModels      = 200
		maxLevels      = 16
		maxIDLength    = 120
		maxLabelLength = 120
	)
	if len(in) > maxModels {
		return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "tools.models", "reason": "too_many"})
	}
	out := make([]ModelOption, 0, len(in))
	seen := make(map[string]struct{}, len(in))
	for _, model := range in {
		id := strings.TrimSpace(model.ID)
		if id == "" || len(id) > maxIDLength {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "tools.models", "reason": "invalid_model_id",
			})
		}
		if _, exists := seen[id]; exists {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "tools.models", "reason": "duplicate_model_id",
			})
		}
		seen[id] = struct{}{}
		if len(model.Label) > maxLabelLength {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "tools.models", "reason": "label_too_long",
			})
		}
		if len(model.ThinkingLevels) > maxLevels {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "tools.models", "reason": "too_many_thinking_levels",
			})
		}
		levels := make([]string, 0, len(model.ThinkingLevels))
		for _, level := range model.ThinkingLevels {
			trimmed := strings.TrimSpace(level)
			if trimmed == "" || len(trimmed) > 40 {
				return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
					"field": "tools.models", "reason": "invalid_thinking_level",
				})
			}
			levels = append(levels, trimmed)
		}
		if model.FastTier != "" && len(model.FastTier) > 40 {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "tools.models", "reason": "invalid_fast_tier",
			})
		}
		out = append(out, ModelOption{
			ID: id, Label: strings.TrimSpace(model.Label), ThinkingLevels: levels,
			DefaultThinkingLevel: strings.TrimSpace(model.DefaultThinkingLevel),
			FastTier:             strings.TrimSpace(model.FastTier),
		})
	}
	return out, nil
}

func normalizeStoredCapabilityStatuses(tools []Tool) {
	for i := range tools {
		for j := range tools[i].Capabilities {
			if tools[i].Capabilities[j].Status == "unverified" {
				tools[i].Capabilities[j].Status = "unsupported"
			}
		}
	}
}

func hashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

// randomToken generates a 32-byte random token (base64url, no padding).
func randomToken() string {
	buffer := make([]byte, 32)
	if _, err := rand.Read(buffer); err != nil {
		// Never degrade to a predictable token when the random source fails: panic so a process restart surfaces the problem.
		panic(fmt.Sprintf("machine: crypto/rand unavailable: %v", err))
	}
	return base64.RawURLEncoding.EncodeToString(buffer)
}
