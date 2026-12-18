// Daemon update channel: desired version, phase convergence, batch operations.
package machine

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"
)

// UpdateArtifacts provides artifact references for a platform at the current fixed release version.
type UpdateArtifacts interface {
	ArtifactRef(ctx context.Context, osName, arch string) (ArtifactRef, error)
}

// Update capability and phase enums.
const (
	CapabilityUpdateV1 = "update-v1"

	UpdateStateIdle       = "idle"
	UpdateStatePending    = "pending"
	UpdateStateDownload   = "downloading"
	UpdateStateVerifying  = "verifying"
	UpdateStateAwaiting   = "awaiting_approval"
	UpdateStateDeferred   = "deferred"
	UpdateStateActivating = "activating"
	UpdateStateFailed     = "failed"
	UpdateStateRolledBack = "rolled_back"
	UpdateStateBlocked    = "blocked"
)

// Local policy: configured by the Daemon itself; the control plane keeps a read-only mirror.
const (
	UpdatePolicyUnknown = "unknown"
	UpdatePolicyAuto    = "auto"
	UpdatePolicyNotify  = "notify"
	UpdatePolicyOff     = "off"
)

// Delivery reasons for desired Daemon updates.
const (
	UpdateReasonTargetNewer = "target_newer"
	UpdateReasonAdminPush   = "admin_push"
)

// Skip reasons for batch operations.
const (
	SkipAlreadyAtTarget     = "already_at_target"
	SkipPolicyOffForce      = "policy_off_requires_force"
	SkipNoCapability        = "no_update_capability"
	SkipUpdateInFlight      = "update_in_flight"
	SkipHostPeerSelected    = "host_peer_selected"
	SkipMachineRevoked      = "machine_revoked"
	SkipTargetNotNewer      = "target_not_newer"
	SkipArtifactUnavailable = "artifact_unavailable"
)

// Batch operation states.
const (
	OperationRunning   = "running"
	OperationSucceeded = "succeeded"
	OperationPartial   = "partial"
	OperationFailed    = "failed"
	OperationCanceled  = "canceled"
)

var validUpdatePhases = map[string]bool{
	"":              true,
	UpdateStateIdle: true, UpdateStatePending: true, UpdateStateDownload: true,
	UpdateStateVerifying: true, UpdateStateAwaiting: true, UpdateStateDeferred: true,
	UpdateStateActivating: true, UpdateStateFailed: true, UpdateStateRolledBack: true,
	UpdateStateBlocked: true,
}

var validUpdatePolicies = map[string]bool{
	UpdatePolicyUnknown: true, UpdatePolicyAuto: true, UpdatePolicyNotify: true, UpdatePolicyOff: true,
}

// validUpdateErrorCodes are the stable error codes a Daemon may report.
var validUpdateErrorCodes = map[string]bool{
	"":                            true,
	"update_download_failed":      true,
	"update_checksum_mismatch":    true,
	"update_unpack_failed":        true,
	"update_probe_mismatch":       true,
	"update_disk_full":            true,
	"update_permission_denied":    true,
	"update_activate_failed":      true,
	"update_readiness_failed":     true,
	"update_artifact_quarantined": true,
	"update_unsupported_scope":    true,
	"update_artifact_unavailable": true,
	"update_target_mismatch":      true,
	"update_deferred_timeout":     true,
	"update_timeout":              true,
}

// UpdateRequest is a batch or single-machine update request. Empty TargetVersion uses the fixed release version.
type UpdateRequest struct {
	MachineIDs    []string `json:"machine_ids"`
	All           bool     `json:"all"`
	TargetVersion string   `json:"target_version"`
	Force         bool     `json:"force"`
}

// UpdateTargetOutcome is the per-machine result: accepted, or the skip reason.
type UpdateTargetOutcome struct {
	MachineID string `json:"machine_id"`
	Name      string `json:"name"`
	Accepted  bool   `json:"accepted"`
	Skipped   string `json:"skipped,omitempty"`
}

// UpdateOperation is a batch update operation.
type UpdateOperation struct {
	ID            string                   `json:"id"`
	WorkspaceID   string                   `json:"workspace_id"`
	TargetVersion string                   `json:"target_version"`
	State         string                   `json:"state"`
	MachineTotal  int                      `json:"machine_total"`
	Forced        bool                     `json:"forced"`
	CreatedAt     time.Time                `json:"created_at"`
	UpdatedAt     time.Time                `json:"updated_at"`
	Machines      []UpdateOperationMachine `json:"machines,omitempty"`
}

// UpdateOperationMachine is per-machine progress within an operation.
type UpdateOperationMachine struct {
	MachineID      string     `json:"machine_id"`
	Name           string     `json:"name"`
	DaemonVersion  string     `json:"daemon_version,omitempty"`
	DesiredVersion string     `json:"desired_daemon_version,omitempty"`
	State          string     `json:"update_state"`
	ErrorCode      string     `json:"update_error_code,omitempty"`
	Attempts       int        `json:"update_attempts"`
	RequestedAt    *time.Time `json:"update_requested_at,omitempty"`
	CompletedAt    *time.Time `json:"update_completed_at,omitempty"`
}

// UpdateResult is the immediate result of RequestUpdate: operation record + per-machine accept/skip.
type UpdateResult struct {
	Operation UpdateOperation       `json:"operation"`
	Targets   []UpdateTargetOutcome `json:"targets"`
}

// UpdateTarget is this instance's Daemon convergence target and threshold.
type UpdateTarget struct {
	TargetVersion     string `json:"target_version"`
	MinDaemonVersion  string `json:"min_daemon_version,omitempty"`
	ArtifactAvailable bool   `json:"artifact_available"`
}

type candidateMachine struct {
	ID             string
	Name           string
	OS             string
	Arch           string
	HostID         string
	DaemonVersion  string
	UpdateState    string
	UpdateTarget   string
	Capabilities   []string
	Policy         string
	Revoked        bool
	DesiredVersion string
}

// updatePatch is the update state change to write back in the heartbeat.
type updatePatch struct {
	completed    bool
	clearDesired bool
	phase        string
	phaseIfEmpty string
	errorCode    string
	attempts     int
}

// machineRow is the update-related snapshot read in the heartbeat transaction.
type machineRow struct {
	ID                   string
	OS                   string
	Arch                 string
	DaemonVersion        string
	DesiredDaemonVersion string
	UpdateState          string
	UpdateTarget         string
	UpdateErrorCode      string
	UpdatePolicy         string
	Capabilities         []string
	OperationID          string
	ForcedOperation      bool
	Reported             UpdateState
}

// UpdateTargetInfo returns the current convergence target and artifact availability.
func (s *Service) UpdateTargetInfo() UpdateTarget {
	return UpdateTarget{
		TargetVersion:     strings.TrimSpace(s.opts.TargetVersion),
		MinDaemonVersion:  strings.TrimSpace(s.opts.MinDaemonVersion),
		ArtifactAvailable: s.opts.UpdateArtifacts != nil,
	}
}

// planUpdate decides whether and what to deliver, based on persisted desired state and this report.
func (s *Service) planUpdate(ctx context.Context, machine machineRow) (*DesiredUpdate, updatePatch) {
	patch := updatePatch{}
	desired := strings.TrimSpace(machine.DesiredDaemonVersion)
	if desired != "" && machine.DaemonVersion == desired {
		patch.completed, patch.clearDesired = true, true
		desired = ""
	}
	autoConverge := false
	if desired == "" {
		if machine.UpdatePolicy != UpdatePolicyAuto {
			return nil, patch
		}
		target := strings.TrimSpace(s.opts.TargetVersion)
		if target == "" || target == machine.DaemonVersion || !targetIsNewer(target, machine.DaemonVersion) {
			return nil, patch
		}
		desired = target
		autoConverge = true
		patch.completed = false
	}
	if !hasUpdateCapability(machine.Capabilities) {
		patch.errorCode = "update_unsupported_scope"
		return nil, patch
	}
	reported := machine.Reported
	if reported.TargetVersion == desired &&
		(reported.Phase == UpdateStateFailed || reported.Phase == UpdateStateRolledBack) &&
		machine.UpdateState != UpdateStatePending {
		patch.phase, patch.errorCode = reported.Phase, reported.ErrorCode
		patch.attempts = reported.Attempts
		return nil, patch
	}
	if s.opts.UpdateArtifacts == nil {
		patch.errorCode = "update_artifact_unavailable"
		return nil, patch
	}
	ref, err := s.opts.UpdateArtifacts.ArtifactRef(ctx, machine.OS, machine.Arch)
	if err != nil {
		patch.errorCode = "update_artifact_unavailable"
		return nil, patch
	}
	if ref.Version == "" {
		ref.Version = desired
	}
	if ref.Version != desired {
		patch.errorCode = "update_target_mismatch"
		return nil, patch
	}
	reason := UpdateReasonAdminPush
	if autoConverge {
		reason = UpdateReasonTargetNewer
	}
	if reported.Phase != "" && inUpdateFlight(reported.Phase) && reported.TargetVersion == desired {
		patch.phase = reported.Phase
	}
	patch.phaseIfEmpty = UpdateStatePending
	patch.attempts = reported.Attempts
	return &DesiredUpdate{
		OperationID:   machine.OperationID,
		TargetVersion: desired,
		Artifact:      ref,
		Reason:        reason,
		Force:         machine.ForcedOperation,
	}, patch
}

// resolveUpdatePersistence decides the phase and error code to persist after a heartbeat write-back.
func resolveUpdatePersistence(
	snapshot machineRow,
	reported UpdateState,
	reportedError string,
	desiredDelivered bool,
	patch updatePatch,
) (string, string) {
	state := snapshot.UpdateState
	errorCode := reportedError
	reportedMatchesTarget := reported.TargetVersion == "" || reported.TargetVersion == snapshot.DesiredDaemonVersion
	if reported.Phase != "" && reportedMatchesTarget {
		state = reported.Phase
		if !inUpdateFlight(reported.Phase) {
			errorCode = reported.ErrorCode
		}
	}
	if patch.phase != "" {
		state = patch.phase
	}
	if patch.errorCode != "" {
		errorCode = patch.errorCode
	}
	if desiredDelivered && reported.Phase == "" && !inUpdateFlight(state) && !terminalOrBlocked(state) {
		state = UpdateStatePending
	}
	return state, errorCode
}

func hasUpdateCapability(capabilities []string) bool {
	return slices.Contains(capabilities, CapabilityUpdateV1)
}

// compareSemver compares two dotted versions (x.y.z or x.y.z.rev); returns ok=false when unparseable.
func compareSemver(a, b string) (int, bool) {
	left, okLeft := parseSemver(a)
	right, okRight := parseSemver(b)
	if !okLeft || !okRight {
		return 0, false
	}
	length := max(len(left), len(right))
	for i := 0; i < length; i++ {
		var aValue, bValue int
		if i < len(left) {
			aValue = left[i]
		}
		if i < len(right) {
			bValue = right[i]
		}
		if aValue < bValue {
			return -1, true
		}
		if aValue > bValue {
			return 1, true
		}
	}
	return 0, true
}

// parseSemver parses x.y.z with an optional fourth numeric segment.
func parseSemver(raw string) ([]int, bool) {
	trimmed := strings.TrimPrefix(strings.TrimSpace(raw), "v")
	parts := strings.Split(trimmed, ".")
	if len(parts) < 2 || len(parts) > 4 {
		return nil, false
	}
	out := make([]int, len(parts))
	for index, part := range parts {
		if part == "" || len(part) > 9 {
			return nil, false
		}
		value, err := strconv.Atoi(part)
		if err != nil || value < 0 {
			return nil, false
		}
		out[index] = value
	}
	return out, true
}

func inUpdateFlight(state string) bool {
	switch state {
	case UpdateStatePending, UpdateStateDownload, UpdateStateVerifying, UpdateStateActivating:
		return true
	default:
		return false
	}
}

func terminalOrBlocked(state string) bool {
	switch state {
	case UpdateStateFailed, UpdateStateRolledBack, UpdateStateAwaiting,
		UpdateStateBlocked, UpdateStateDeferred:
		return true
	default:
		return false
	}
}

func targetIsNewer(target, current string) bool {
	if current == "" {
		return true
	}
	comparison, ok := compareSemver(target, current)
	if !ok {
		return true
	}
	return comparison > 0
}
