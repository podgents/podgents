// Package controlplane is a minimal client for Daemon-to-control-plane communication.
//
// It implements capability discovery and unified error decoding only: the Daemon must
// determine whether the control plane is reachable, whether versions are compatible,
// and which stable error codes the server returns. Execution protocols such as claiming
// work, heartbeats, and result submission are out of scope; this package does not
// invent endpoints for them.
package controlplane

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// Client is a control plane connection.
type Client struct {
	BaseURL string
	Token   string
	HTTP    *http.Client
}

// Meta is the response of /api/v1/meta.
type Meta struct {
	Product       string          `json:"product"`
	APIVersion    string          `json:"api_version"`
	SchemaVersion string          `json:"schema_version"`
	InstanceMode  string          `json:"instance_mode"`
	Locales       []string        `json:"locales"`
	DefaultLocale string          `json:"default_locale"`
	Features      map[string]bool `json:"features"`
	Support       struct {
		MinDaemonVersion     string `json:"min_daemon_version"`
		MinWebVersion        string `json:"min_web_version"`
		MinKubernetesVersion string `json:"min_kubernetes_version"`
	} `json:"support"`
	Limits map[string]any `json:"limits"`
}

// Capability is a capability check item reported by the Daemon.
type Capability struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Note   string `json:"note,omitempty"`
}

// MachineTool is the status of a single tool reported by the Daemon.
type MachineTool struct {
	Tool             string       `json:"tool"`
	Installed        bool         `json:"installed"`
	Version          string       `json:"version,omitempty"`
	Authenticated    *bool        `json:"authenticated,omitempty"`
	VersionSupported *bool        `json:"version_supported,omitempty"`
	Reason           string       `json:"reason,omitempty"`
	Capabilities     []Capability `json:"capabilities,omitempty"`
	// Models is the model catalog reported by the tool itself; empty means unread, not unsupported.
	Models []ModelOption `json:"models,omitempty"`
}

// ModelOption is a model reported by the tool itself along with its configurable options.
type ModelOption struct {
	ID                   string   `json:"id"`
	Label                string   `json:"label,omitempty"`
	ThinkingLevels       []string `json:"thinking_levels,omitempty"`
	DefaultThinkingLevel string   `json:"default_thinking_level,omitempty"`
	FastTier             string   `json:"fast_tier,omitempty"`
}

// EnrollRequest is the exchange request for a one-time enrollment instruction.
type EnrollRequest struct {
	Token string `json:"token"`
	Name  string `json:"name"`
	// Hostname is the local hostname: renaming changes only the display name, so the control plane can still recognize this machine.
	Hostname      string `json:"hostname,omitempty"`
	OS            string `json:"os"`
	Arch          string `json:"arch"`
	DaemonVersion string `json:"daemon_version"`
	Capacity      int    `json:"capacity,omitempty"`
	// HostID is the stable local identity used by the control plane to merge registrations across workspaces into one update target.
	HostID string `json:"host_id,omitempty"`
	// DeviceID is the hardware identity of this computer; it keeps one machine record across
	// reinstalls, data directory changes, and switches between installed and desktop Daemons.
	DeviceID string `json:"device_id,omitempty"`
}

// EnrollResponse is the enrollment result; the machine credential is returned only once.
type EnrollResponse struct {
	MachineID                string `json:"machine_id"`
	WorkspaceID              string `json:"workspace_id"`
	MachineToken             string `json:"machine_token"`
	HeartbeatIntervalSeconds int    `json:"heartbeat_interval_seconds"`
}

// RuntimeSkill is a runtime-bundled skill reported by the Daemon. Content is included only when it changes.
type RuntimeSkill struct {
	Tool        string `json:"tool"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Path        string `json:"path"`
	Hash        string `json:"hash"`
	SourceURL   string `json:"source_url,omitempty"`
	Content     string `json:"content,omitempty"`
}

// HeartbeatRequest is the periodic report payload.
//
// Runtime skills are not reported with heartbeats: the control plane probes on demand,
// and the Daemon claims probes through separate polling.
type HeartbeatRequest struct {
	CollectorStatus *v1.CollectorStatus `json:"collector_status,omitempty"`
	DaemonVersion   string              `json:"daemon_version"`
	DaemonState     string              `json:"daemon_state"`
	Capacity        int                 `json:"capacity,omitempty"`
	Tools           []MachineTool       `json:"tools"`
	// BundledTools are the tools the host itself ships for its local runtime (the desktop app's
	// Pi). They are not part of the machine catalog.
	BundledTools []MachineTool  `json:"bundled_tools,omitempty"`
	ToolQuotas   []v1.ToolQuota `json:"tool_quotas,omitempty"`
	// Repositories is the workspace repository cache summary for this machine. nil means no report was made (e.g. the summary is unreadable), while an empty array confirms the workspace has no caches; the control plane uses this to clean up stale cache records.
	Repositories []RepositoryCache `json:"repositories"`

	// Update channel: capabilities, local policy, current phase, and privileged executor version.
	// HostID merges the same physical machine across workspaces so the control plane pushes an update only once.
	HostID string `json:"host_id,omitempty"`
	// DeviceID is the hardware identity of this computer, reported so a record enrolled before this
	// field existed still learns which computer it belongs to.
	DeviceID           string       `json:"device_id,omitempty"`
	UpdateCapabilities []string     `json:"update_capabilities,omitempty"`
	UpdatePolicy       string       `json:"update_policy,omitempty"`
	UpdateState        *UpdateState `json:"update_state,omitempty"`
	InfraVersion       string       `json:"infra_version,omitempty"`
	// ToolProbeServed marks that this heartbeat's tool catalog comes from a probe the control plane asked for, not from the local cache.
	ToolProbeServed bool `json:"tool_probe_served,omitempty"`
	// VirtualDesktop is a read-only redacted snapshot of the machine's optional Linux virtual desktop.
	VirtualDesktop *v1.VirtualDesktopStatus `json:"virtual_desktop,omitempty"`
	// VirtualDesktopPool reports Docker readiness and active pooled virtual desktops for this workspace.
	VirtualDesktopPool *v1.VirtualDesktopPoolStatus `json:"virtual_desktop_pool,omitempty"`
}

// RepositoryCache is a workspace-level repository cache summary reported by the Daemon. It contains no local paths or credentials.
type RepositoryCache struct {
	URL           string     `json:"url"`
	Name          string     `json:"name"`
	DefaultBranch string     `json:"default_branch,omitempty"`
	WorktreeCount int        `json:"worktree_count"`
	LastUsedAt    *time.Time `json:"last_used_at,omitempty"`
}

// SkillProbeClaim is the claim result of a probe request.
// Non-empty Paths means the report must include the bodies of these skills.
type SkillProbeClaim struct {
	Requested bool     `json:"requested"`
	Paths     []string `json:"paths,omitempty"`
}

// UpdateState is the update phase self-reported by the Daemon. A phase is not evidence of a successful upgrade.
type UpdateState struct {
	Phase           string `json:"phase,omitempty"`
	TargetVersion   string `json:"target_version,omitempty"`
	ErrorCode       string `json:"error_code,omitempty"`
	Attempts        int    `json:"attempts,omitempty"`
	DeferredSeconds int    `json:"deferred_seconds,omitempty"`
}

// DesiredUpdate is the desired version issued by the control plane.
type DesiredUpdate struct {
	OperationID   string         `json:"operation_id,omitempty"`
	TargetVersion string         `json:"target_version"`
	Artifact      UpdateArtifact `json:"artifact"`
	Reason        string         `json:"reason"`
	Force         bool           `json:"force,omitempty"`
}

// UpdateArtifact is an artifact reference. The URL is generated by the control plane; arbitrary overrides are not accepted.
type UpdateArtifact struct {
	Version string `json:"version"`
	SHA256  string `json:"sha256"`
	URL     string `json:"url"`
	Size    int64  `json:"size,omitempty"`
}

// HeartbeatResponse confirms the registration is still valid and may carry a desired version.
type HeartbeatResponse struct {
	Collector                *v1.CollectorConfig `json:"collector,omitempty"`
	MachineID                string              `json:"machine_id"`
	WorkspaceID              string              `json:"workspace_id"`
	State                    string              `json:"state"`
	HeartbeatIntervalSeconds int                 `json:"heartbeat_interval_seconds"`
	ServerTime               time.Time           `json:"server_time"`
	Update                   *DesiredUpdate      `json:"update,omitempty"`
	// ToolProbe asks for an immediate tool re-detection instead of waiting for the local probe cache to expire.
	ToolProbe bool `json:"tool_probe,omitempty"`
	// VirtualDesktopPool carries desired pool host settings and active control-plane instance IDs.
	VirtualDesktopPool *v1.VirtualDesktopPoolConfig `json:"virtual_desktop_pool,omitempty"`
}

var sharedControlPlaneTransport = func() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	// A single enrolled workspace runs ~20 concurrent long-poll and heartbeat loops against the same host.
	t.MaxIdleConns = 64
	t.MaxIdleConnsPerHost = 32
	t.IdleConnTimeout = 90 * time.Second
	return t
}()

// New constructs a client.
func New(baseURL, token string, timeout time.Duration) *Client {
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	return &Client{
		BaseURL: strings.TrimRight(baseURL, "/"),
		Token:   token,
		HTTP: &http.Client{
			Timeout:   timeout,
			Transport: sharedControlPlaneTransport,
		},
	}
}

// Enroll exchanges a one-time enrollment token for a machine credential.
func (c *Client) Enroll(ctx context.Context, request EnrollRequest) (EnrollResponse, error) {
	var response EnrollResponse
	payload, err := json.Marshal(request)
	if err != nil {
		return EnrollResponse{}, err
	}
	err = c.doJSON(ctx, http.MethodPost, "/api/v1/machines/enroll", bytes.NewReader(payload), &response)
	return response, err
}

// Heartbeat reports local status. The machine credential is passed by the caller as token and never logged.
func (c *Client) Heartbeat(ctx context.Context, request HeartbeatRequest) (HeartbeatResponse, error) {
	var response HeartbeatResponse
	payload, err := json.Marshal(request)
	if err != nil {
		return HeartbeatResponse{}, err
	}
	err = c.doJSON(ctx, http.MethodPost, "/api/v1/machines/heartbeat", bytes.NewReader(payload), &response)
	return response, err
}

// ClaimSkillProbe claims a runtime skill probe request; Requested is false when there is none.
func (c *Client) ClaimSkillProbe(ctx context.Context) (SkillProbeClaim, error) {
	var claim SkillProbeClaim
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/machines/skill-probe/claim", bytes.NewReader([]byte("{}")), &claim)
	return claim, err
}

// MCPServerInfo is a runtime MCP server reported by the machine (non-secret information).
type MCPServerInfo struct {
	Tool      string `json:"tool"`
	Name      string `json:"name"`
	Transport string `json:"transport,omitempty"`
	Source    string `json:"source,omitempty"`
}

// ReportSkillProbe reports the probed runtime skills and MCP inventory.
func (c *Client) ReportSkillProbe(ctx context.Context, skills []RuntimeSkill, mcpServers []MCPServerInfo) error {
	payload, err := json.Marshal(map[string]any{"skills": skills, "mcp_servers": mcpServers})
	if err != nil {
		return err
	}
	return c.doJSON(ctx, http.MethodPost, "/api/v1/machines/skill-probe/report", bytes.NewReader(payload), nil)
}

// FetchMeta reads instance metadata (no authentication required).
func (c *Client) FetchMeta(ctx context.Context) (Meta, error) {
	var meta Meta
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/meta", nil, &meta); err != nil {
		return Meta{}, err
	}
	if meta.APIVersion != "v1" {
		return Meta{}, fmt.Errorf("control plane api_version %q is not supported by this daemon (need v1)", meta.APIVersion)
	}
	return meta, nil
}

// IsSemver reports whether the version is a comparable dotted numeric form (x.y.z or x.y.z.rev).
// Local builds often use a commit hash (e.g. "d0813ca") as the version; such values cannot be compared with a minimum supported version, so callers must report "undetermined" rather than "too old" or "compatible".
func IsSemver(version string) bool {
	trimmed := strings.TrimPrefix(strings.TrimSpace(version), "v")
	if index := strings.IndexAny(trimmed, "-+"); index >= 0 {
		trimmed = trimmed[:index]
	}
	parts := strings.Split(trimmed, ".")
	if len(parts) < 2 || len(parts) > 4 {
		return false
	}
	for _, part := range parts {
		if part == "" {
			return false
		}
		for _, char := range part {
			if char < '0' || char > '9' {
				return false
			}
		}
	}
	return true
}

// Compliant reports whether the Daemon version meets the minimum declared by the control plane.
// It is meaningful only when daemonVersion is valid semver; check IsSemver first.
func (m Meta) Compliant(daemonVersion string) bool {
	minimum := strings.TrimSpace(m.Support.MinDaemonVersion)
	if minimum == "" {
		return true
	}
	return compareVersions(daemonVersion, minimum) >= 0
}

func (c *Client) doJSON(ctx context.Context, method, path string, body io.Reader, target any) error {
	request, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, body)
	if err != nil {
		return err
	}
	request.Header.Set("Accept", "application/json")
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if method != http.MethodGet {
		// The contract requires idempotency keys on side-effecting requests; the Daemon generates a new key per request so a response cannot be matched to a different request. Enrollment tokens are one-time and do not rely on server-side replay.
		request.Header.Set("Idempotency-Key", newIdempotencyKey())
	}
	if c.Token != "" {
		request.Header.Set("Authorization", "Bearer "+c.Token)
	}
	response, err := c.HTTP.Do(request)
	if err != nil {
		return fmt.Errorf("call control plane %s: %w", path, err)
	}
	defer func() { _ = response.Body.Close() }()
	payload, err := io.ReadAll(io.LimitReader(response.Body, 8<<20))
	if err != nil {
		return err
	}
	if response.StatusCode >= 400 {
		return decodeError(response.StatusCode, payload)
	}
	if target != nil && len(payload) > 0 {
		if err := json.Unmarshal(payload, target); err != nil {
			return fmt.Errorf("decode %s response: %w", path, err)
		}
	}
	return nil
}

// Error is a contract error returned by the control plane; the Daemon uses it to decide whether to wait, retry, or report an actionable reason.
type Error struct {
	Status int
	Code   v1.ErrorCode
	// Retryable comes from the server contract and means "safe to retry after conditions improve".
	Retryable bool
	RequestID string
	TraceID   string
	// Details is the structured details from the contract (e.g. reason=machine_revoked).
	Details map[string]any
}

func (e *Error) Error() string {
	return fmt.Sprintf("control plane error %s (http %d, retryable=%v)", e.Code, e.Status, e.Retryable)
}

func decodeError(status int, payload []byte) error {
	var envelope struct {
		Error struct {
			Code      v1.ErrorCode   `json:"code"`
			Retryable bool           `json:"retryable"`
			RequestID string         `json:"request_id"`
			TraceID   string         `json:"trace_id"`
			Details   map[string]any `json:"details"`
		} `json:"error"`
	}
	if err := json.Unmarshal(payload, &envelope); err != nil || envelope.Error.Code == "" {
		return &Error{Status: status, Code: v1.ErrUnavailable}
	}
	return &Error{
		Status:    status,
		Code:      envelope.Error.Code,
		Retryable: envelope.Error.Retryable,
		RequestID: envelope.Error.RequestID,
		TraceID:   envelope.Error.TraceID,
		Details:   envelope.Error.Details,
	}
}

// compareVersions compares dotted versions; missing trailing segments count as 0, so 0.1.2 and 0.1.2.0 are equal.
func compareVersions(left, right string) int {
	leftParts := splitVersion(left)
	rightParts := splitVersion(right)
	length := len(leftParts)
	if len(rightParts) > length {
		length = len(rightParts)
	}
	for i := 0; i < length; i++ {
		var leftValue, rightValue int
		if i < len(leftParts) {
			leftValue = leftParts[i]
		}
		if i < len(rightParts) {
			rightValue = rightParts[i]
		}
		if leftValue < rightValue {
			return -1
		}
		if leftValue > rightValue {
			return 1
		}
	}
	return 0
}

func splitVersion(version string) []int {
	trimmed := strings.TrimPrefix(strings.TrimSpace(version), "v")
	if index := strings.IndexAny(trimmed, "-+"); index >= 0 {
		trimmed = trimmed[:index]
	}
	parts := strings.Split(trimmed, ".")
	out := make([]int, len(parts))
	for i, part := range parts {
		value := 0
		for _, char := range part {
			if char < '0' || char > '9' {
				break
			}
			value = value*10 + int(char-'0')
		}
		out[i] = value
	}
	return out
}

func newIdempotencyKey() string {
	buffer := make([]byte, 16)
	if _, err := rand.Read(buffer); err != nil {
		return fmt.Sprintf("daemon-%d", time.Now().UnixNano())
	}
	return "daemon-" + hex.EncodeToString(buffer)
}

// Reason returns the contract details.reason; empty when absent.
func (e *Error) Reason() string {
	if e == nil || e.Details == nil {
		return ""
	}
	value, _ := e.Details["reason"].(string)
	return value
}

// IsUnauthorized also recognizes 401 responses without a contract error envelope.
func IsUnauthorized(err error) bool {
	var e *Error
	return errors.As(err, &e) && (e.Status == http.StatusUnauthorized || e.Code == v1.ErrUnauthorized)
}

// IsMachineRevoked reports whether the error means the registration was unbound or the workspace was deleted.
func IsMachineRevoked(err error) bool {
	var contractErr *Error
	return errors.As(err, &contractErr) && contractErr.Code == v1.ErrUnauthorized && contractErr.Reason() == "machine_revoked"
}

// IsMachineCredentialExpired reports whether the machine credential has expired and an admin must regenerate the enrollment instruction.
func IsMachineCredentialExpired(err error) bool {
	var contractErr *Error
	return errors.As(err, &contractErr) && contractErr.Code == v1.ErrUnauthorized && contractErr.Reason() == "machine_credential_expired"
}
