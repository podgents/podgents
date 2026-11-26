// Daemon update channel: desired version, phase convergence, batch operations.
//
// Split with the install path:
//   - install (install package) puts the Daemon on a machine the first time, using a one-time join token;
//   - update (this file) converges registered machines to the target version, using machine credentials + desired state.
//
// Three invariants:
//  1. Declarative: writes desired_daemon_version, not a one-off command; offline machines converge once they come online.
//     The desired value only covers the interval before convergence: it is cleared once the observed version reaches it,
//     so an explicit push never outlives itself and pins the machine away from later release targets.
//  2. Success is observed only: complete when daemon_version equals the target; the phase reported by the Daemon is for display only.
//  3. No automatic retry of the same artifact: when the Daemon reports update_state=failed with an unchanged target, the control plane stops delivering; an admin must change the version or retry explicitly, avoiding restart loops on a bad version.
package machine

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
)

// UpdateArtifacts provides artifact references for a platform at the current fixed release version.
// Implemented by install distribution (same fixed version and artifact source); no updates are pushed when unset.
type UpdateArtifacts interface {
	ArtifactRef(ctx context.Context, osName, arch string) (ArtifactRef, error)
}

// Update capability and phase enums. Phases only describe what the Daemon is doing.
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

// Delivery reasons. Only two:
//   - target_newer: the control plane auto-converges per local auto policy;
//   - admin_push: explicit admin push (notify runs only this; off requires force).
const (
	UpdateReasonTargetNewer = "target_newer"
	UpdateReasonAdminPush   = "admin_push"
)

// Skip reasons for batch operations (stable enums; the UI renders by message_key).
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

// validUpdateErrorCodes are the stable error codes a Daemon may report. Free text is rejected:
// the UI renders by code; logs and audit never contain upstream diagnostic strings.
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

// UpdateStateInput is carried by HeartbeatInput; this only normalizes and validates.
func normalizeUpdateState(in UpdateState) (UpdateState, error) {
	phase := strings.TrimSpace(in.Phase)
	if !validUpdatePhases[phase] {
		return UpdateState{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "update_state.phase", "reason": "unknown_phase",
		})
	}
	errorCode := strings.TrimSpace(in.ErrorCode)
	if !validUpdateErrorCodes[errorCode] {
		return UpdateState{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "update_state.error_code", "reason": "unknown_error_code",
		})
	}
	targetVersion := strings.TrimSpace(in.TargetVersion)
	if len(targetVersion) > 64 {
		return UpdateState{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "update_state.target_version", "reason": "too_long",
		})
	}
	if in.Attempts < 0 || in.Attempts > 100 {
		return UpdateState{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "update_state.attempts", "reason": "out_of_range",
		})
	}
	if in.DeferredSeconds < 0 || in.DeferredSeconds > 30*24*3600 {
		return UpdateState{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "update_state.deferred_seconds", "reason": "out_of_range",
		})
	}
	return UpdateState{
		Phase: phase, TargetVersion: targetVersion, ErrorCode: errorCode,
		Attempts: in.Attempts, DeferredSeconds: in.DeferredSeconds,
	}, nil
}

func normalizeUpdateCapabilities(in []string) ([]string, error) {
	out := make([]string, 0, len(in))
	seen := map[string]bool{}
	for _, item := range in {
		name := strings.TrimSpace(item)
		if name == "" || len(name) > 64 || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	if len(out) > 32 {
		return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "update_capabilities"})
	}
	return out, nil
}

func normalizeUpdatePolicy(policy string) (string, error) {
	normalized := strings.ToLower(strings.TrimSpace(policy))
	if normalized == "" {
		return UpdatePolicyUnknown, nil
	}
	if !validUpdatePolicies[normalized] {
		return "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "update_policy", "reason": "unknown_policy",
		})
	}
	return normalized, nil
}

func hasUpdateCapability(capabilities []string) bool {
	for _, item := range capabilities {
		if item == CapabilityUpdateV1 {
			return true
		}
	}
	return false
}

// compareSemver compares two dotted versions (x.y.z or x.y.z.rev); ok=false if either is unparseable, and callers must not treat that as higher/lower.
func compareSemver(a, b string) (int, bool) {
	left, okLeft := parseSemver(a)
	right, okRight := parseSemver(b)
	if !okLeft || !okRight {
		return 0, false
	}
	length := len(left)
	if len(right) > length {
		length = len(right)
	}
	for i := 0; i < length; i++ {
		var aValue, bValue int
		if i < len(left) {
			aValue = left[i]
		}
		if i < len(right) {
			bValue = right[i]
		}
		if aValue != bValue {
			if aValue < bValue {
				return -1, true
			}
			return 1, true
		}
	}
	return 0, true
}

// parseSemver accepts x.y.z with an optional fourth numeric segment; missing trailing segments count as 0.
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

// UpdateOperation is a batch operation.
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

// UpdateOperationMachine is per-machine progress within an operation (derived from machine rows, not a separate counter that can drift).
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

// UpdateResult is the immediate result: operation record + per-machine accept/skip.
type UpdateResult struct {
	Operation UpdateOperation       `json:"operation"`
	Targets   []UpdateTargetOutcome `json:"targets"`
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

// RequestUpdate writes the desired version (batch or single machine).
//
// Semantics:
//   - machines already at the target are skipped, avoiding a no-op that looks successful;
//   - machines with local policy=off accept only an explicit force, recorded as forced in the result;
//   - only one registration per host (same host_id) is chosen as the executor; the rest are marked host_peer_selected:
//     the binary is host-level, so duplicate delivery only makes the same machine report "another update in progress".
func (s *Service) RequestUpdate(ctx context.Context, workspaceID, actorID string, req UpdateRequest, meta RequestMeta) (UpdateResult, error) {
	if _, err := uuid.Parse(workspaceID); err != nil {
		return UpdateResult{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	target := strings.TrimSpace(req.TargetVersion)
	if target == "" {
		target = strings.TrimSpace(s.opts.TargetVersion)
	}
	if target == "" {
		return UpdateResult{}, v1.NewAPIError(v1.ErrUnavailable, map[string]any{
			"reason": "update_target_unconfigured",
		})
	}
	if len(target) > 64 || strings.ContainsAny(target, " \t\n\r\"'`") {
		return UpdateResult{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "target_version"})
	}
	// The artifact source only serves this instance's fixed release: writing another version makes machines download the fixed one,
	// then probe/readiness fails and a valid artifact is quarantined. Reject at write time instead.
	if release := strings.TrimSpace(s.opts.TargetVersion); release != "" && target != release {
		return UpdateResult{}, v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason": "target_not_in_release", "target_version": target, "release_version": release,
		})
	}
	if !req.All && len(req.MachineIDs) == 0 {
		return UpdateResult{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "machine_ids"})
	}
	if len(req.MachineIDs) > 200 {
		return UpdateResult{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "machine_ids", "reason": "too_many"})
	}
	ids := make([]string, 0, len(req.MachineIDs))
	for _, raw := range req.MachineIDs {
		parsed, err := uuid.Parse(strings.TrimSpace(raw))
		if err != nil {
			return UpdateResult{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "machine_ids"})
		}
		ids = append(ids, parsed.String())
	}
	if s.opts.UpdateArtifacts == nil {
		// Do not write the desired version without an artifact source: otherwise machines get a version they can never download.
		return UpdateResult{}, v1.NewAPIError(v1.ErrUnavailable, map[string]any{
			"reason": "artifact_unavailable",
		})
	}

	now := s.now()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return UpdateResult{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	candidates, err := s.loadCandidates(ctx, tx, workspaceID, ids, req.All)
	if err != nil {
		return UpdateResult{}, err
	}
	if len(candidates) == 0 {
		return UpdateResult{}, v1.NewAPIError(v1.ErrNotFound, map[string]any{"reason": "no_machines"})
	}

	outcomes := make([]UpdateTargetOutcome, 0, len(candidates))
	accepted := make([]string, 0, len(candidates))
	hostOwner := map[string]string{}
	for _, item := range candidates {
		outcome := UpdateTargetOutcome{MachineID: item.ID, Name: item.Name}
		switch {
		case item.Revoked:
			outcome.Skipped = SkipMachineRevoked
		case !hasUpdateCapability(item.Capabilities):
			outcome.Skipped = SkipNoCapability
		case item.Policy == UpdatePolicyOff && !req.Force:
			outcome.Skipped = SkipPolicyOffForce
		case item.DaemonVersion != "" && item.DaemonVersion == target && item.UpdateState == UpdateStateIdle:
			outcome.Skipped = SkipAlreadyAtTarget
		case !targetIsNewer(target, item.DaemonVersion):
			outcome.Skipped = SkipTargetNotNewer
		case inUpdateFlight(item.UpdateState) && item.UpdateTarget != "" && item.UpdateTarget != target:
			outcome.Skipped = SkipUpdateInFlight
		case item.HostID != "" && hostOwner[item.HostID] != "":
			outcome.Skipped = SkipHostPeerSelected
		default:
			outcome.Accepted = true
			accepted = append(accepted, item.ID)
			if item.HostID != "" {
				hostOwner[item.HostID] = item.ID
			}
		}
		outcomes = append(outcomes, outcome)
	}

	operation := UpdateOperation{
		WorkspaceID: workspaceID, TargetVersion: target, State: OperationRunning,
		MachineTotal: len(accepted), Forced: req.Force, CreatedAt: now, UpdatedAt: now,
	}
	if len(accepted) == 0 {
		operation.State = OperationPartial
		// Do not create an operation record when everything is skipped: nothing can progress, and an empty record only pollutes the audit.
		return UpdateResult{Operation: operation, Targets: outcomes}, nil
	}
	if err := tx.QueryRow(ctx, `
		INSERT INTO machine_update_operations (workspace_id, actor_id, target_version, state, machine_total, forced)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING id, created_at, updated_at`,
		workspaceID, actorID, target, OperationRunning, len(accepted), req.Force,
	).Scan(&operation.ID, &operation.CreatedAt, &operation.UpdatedAt); err != nil {
		return UpdateResult{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE machines
		SET desired_daemon_version = $3, update_target_version = $3, update_state = $4,
		    update_error_code = NULL, update_attempts = 0, update_deferred_seconds = 0,
		    update_requested_at = $5, update_completed_at = NULL, update_operation_id = $6,
		    updated_at = $5
		WHERE workspace_id = $1 AND id = ANY($2::uuid[])`,
		workspaceID, accepted, target, UpdateStatePending, now, operation.ID); err != nil {
		return UpdateResult{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
		Action: "machine.update.request", TargetKind: "machine_update_operation", TargetID: operation.ID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{
			"target_version": target, "machine_total": len(accepted),
			"forced": req.Force, "skipped": skippedSummary(outcomes),
		},
	}); err != nil {
		return UpdateResult{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return UpdateResult{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return UpdateResult{Operation: operation, Targets: outcomes}, nil
}

func skippedSummary(outcomes []UpdateTargetOutcome) map[string]int {
	summary := map[string]int{}
	for _, item := range outcomes {
		if item.Skipped != "" {
			summary[item.Skipped]++
		}
	}
	return summary
}

func inUpdateFlight(state string) bool {
	switch state {
	case UpdateStatePending, UpdateStateDownload, UpdateStateVerifying, UpdateStateActivating:
		return true
	default:
		return false
	}
}

// terminalOrBlocked reports states that must not be rewritten to pending just because a desired version was delivered:
// failed/rolled_back are terminal; awaiting/blocked are local-policy conclusions; deferred is an in-progress wait.
func terminalOrBlocked(state string) bool {
	switch state {
	case UpdateStateFailed, UpdateStateRolledBack, UpdateStateAwaiting,
		UpdateStateBlocked, UpdateStateDeferred:
		return true
	default:
		return false
	}
}

// targetIsNewer reports whether the target is actually higher than the current version; when uncomparable it treats it as "new" (local builds can be specified explicitly).
// A lower target counts as a downgrade: not automatic, so auto-update never moves machines to an older version.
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

func (s *Service) loadCandidates(ctx context.Context, tx pgx.Tx, workspaceID string, ids []string, all bool) ([]candidateMachine, error) {
	query := `
		SELECT id, name, os, arch, coalesce(host_id, ''), coalesce(daemon_version, ''),
		       update_state, coalesce(update_target_version, ''), update_capabilities,
		       update_policy, revoked_at IS NOT NULL, coalesce(desired_daemon_version, '')
		FROM machines
		WHERE workspace_id = $1 AND kind = 'user'`
	args := []any{workspaceID}
	if !all {
		query += ` AND id = ANY($2::uuid[])`
		args = append(args, ids)
	}
	rows, err := tx.Query(ctx, query, args...)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()
	out := make([]candidateMachine, 0, len(ids))
	for rows.Next() {
		var item candidateMachine
		if err := rows.Scan(&item.ID, &item.Name, &item.OS, &item.Arch, &item.HostID,
			&item.DaemonVersion, &item.UpdateState, &item.UpdateTarget, &item.Capabilities,
			&item.Policy, &item.Revoked, &item.DesiredVersion); err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return out, nil
}

// GetUpdateOperation returns the batch operation and per-machine progress. Progress is derived from machine rows to avoid counter drift.
func (s *Service) GetUpdateOperation(ctx context.Context, workspaceID, operationID string) (UpdateOperation, error) {
	parsed, err := uuid.Parse(operationID)
	if err != nil {
		return UpdateOperation{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	var operation UpdateOperation
	err = s.pool.QueryRow(ctx, `
		SELECT id, workspace_id, target_version, state, machine_total, forced, created_at, updated_at
		FROM machine_update_operations WHERE workspace_id = $1 AND id = $2`,
		workspaceID, parsed).Scan(&operation.ID, &operation.WorkspaceID, &operation.TargetVersion,
		&operation.State, &operation.MachineTotal, &operation.Forced, &operation.CreatedAt, &operation.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return UpdateOperation{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	if err != nil {
		return UpdateOperation{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, name, coalesce(daemon_version, ''), coalesce(desired_daemon_version, ''),
		       update_state, coalesce(update_error_code, ''), update_attempts,
		       update_requested_at, update_completed_at
		FROM machines WHERE workspace_id = $1 AND update_operation_id = $2
		ORDER BY name`, workspaceID, parsed)
	if err != nil {
		return UpdateOperation{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()
	for rows.Next() {
		var item UpdateOperationMachine
		if err := rows.Scan(&item.MachineID, &item.Name, &item.DaemonVersion, &item.DesiredVersion,
			&item.State, &item.ErrorCode, &item.Attempts, &item.RequestedAt, &item.CompletedAt); err != nil {
			return UpdateOperation{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		operation.Machines = append(operation.Machines, item)
	}
	if err := rows.Err(); err != nil {
		return UpdateOperation{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	operation.State = operationState(operation)
	return operation, nil
}

// operationState derives the operation state from per-machine progress.
// After activating, it is considered in flight; partial success does not end it early.
func operationState(operation UpdateOperation) string {
	if operation.State == OperationCanceled {
		return OperationCanceled
	}
	if len(operation.Machines) == 0 {
		return operation.State
	}
	succeeded, failed, running := 0, 0, 0
	for _, item := range operation.Machines {
		switch item.State {
		case UpdateStateIdle:
			// An operation has a single target, and the per-machine desired value is cleared on convergence; progress is
			// therefore judged against the operation target, or completed machines would never stop counting as running.
			if operation.TargetVersion != "" && item.DaemonVersion == operation.TargetVersion {
				succeeded++
			} else {
				running++
			}
		case UpdateStateFailed, UpdateStateRolledBack:
			failed++
		default:
			running++
		}
	}
	switch {
	case running > 0:
		return OperationRunning
	case failed == 0:
		return OperationSucceeded
	case succeeded == 0:
		return OperationFailed
	default:
		return OperationPartial
	}
}

// CancelUpdateOperation clears targets for machines not yet activated; machines already activating are not withdrawn (only rollback can do that).
func (s *Service) CancelUpdateOperation(ctx context.Context, workspaceID, operationID, actorID string, meta RequestMeta) (UpdateOperation, error) {
	parsed, err := uuid.Parse(operationID)
	if err != nil {
		return UpdateOperation{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	now := s.now()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return UpdateOperation{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	tag, err := tx.Exec(ctx, `
		UPDATE machine_update_operations SET state = $3, updated_at = $4
		WHERE workspace_id = $1 AND id = $2 AND state = $5`,
		workspaceID, parsed, OperationCanceled, now, OperationRunning)
	if err != nil {
		return UpdateOperation{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if tag.RowsAffected() == 0 {
		return UpdateOperation{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "operation_not_running"})
	}
	if _, err := tx.Exec(ctx, `
		UPDATE machines
		SET desired_daemon_version = NULL, update_state = $3, update_error_code = NULL,
		    update_deferred_seconds = 0, updated_at = $4
		WHERE workspace_id = $1 AND update_operation_id = $2 AND update_state = ANY($5::text[])`,
		workspaceID, parsed, UpdateStateIdle, now,
		[]string{UpdateStatePending, UpdateStateDownload}); err != nil {
		return UpdateOperation{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
		Action: "machine.update.cancel", TargetKind: "machine_update_operation", TargetID: parsed.String(),
		RequestID: meta.RequestID, TraceID: meta.TraceID,
	}); err != nil {
		return UpdateOperation{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return UpdateOperation{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return s.GetUpdateOperation(ctx, workspaceID, parsed.String())
}

// planUpdate decides whether and what to deliver, based on persisted desired state and this report.
//
// Returning nil means no push. Every "no push" reason is explainable:
//   - no update-v1 capability (old Daemon, needs one-time migration);
//   - desired version already reached (completion is judged by observation; the reached value is then cleared);
//   - same target already failed and target unchanged (no automatic retry of a bad artifact);
//   - artifact source unavailable (never send a command that cannot download).
func (s *Service) planUpdate(ctx context.Context, machine machineRow) (*DesiredUpdate, updatePatch) {
	patch := updatePatch{}
	desired := strings.TrimSpace(machine.DesiredDaemonVersion)
	if desired != "" && machine.DaemonVersion == desired {
		// Observed target version: the only success criterion. The push has been delivered, so drop the desired value;
		// keeping it would make this machine compare against a version it already runs and never look at the release again.
		patch.completed, patch.clearDesired = true, true
		desired = ""
	}
	autoConverge := false
	if desired == "" {
		// Auto-converge applies only to machines with local policy auto; others update only on explicit admin push.
		if machine.UpdatePolicy != UpdatePolicyAuto {
			return nil, patch
		}
		target := strings.TrimSpace(s.opts.TargetVersion)
		if target == "" || target == machine.DaemonVersion || !targetIsNewer(target, machine.DaemonVersion) {
			return nil, patch
		}
		desired = target
		autoConverge = true
		// A newer release target goes out in this same beat, so this heartbeat is a new delivery, not a completion.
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
		// Do not resend failures for the same target automatically: change the version or request explicitly (which sets the row back
		// to pending and allows one retry on the next tick), avoiding repeated download/restart of a bad artifact.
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
		// Artifact reference does not match the desired version: do not deliver, or the Daemon would activate a binary with the
		// wrong version name and quarantine a valid artifact after readiness fails.
		patch.errorCode = "update_target_mismatch"
		return nil, patch
	}
	// Distinguish explicit push from auto-converge at delivery time: notify runs only explicit pushes, auto runs both.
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

// updatePatch is the update state change to write back in the heartbeat.
type updatePatch struct {
	completed bool
	// clearDesired removes desired_daemon_version once the observed version has reached it.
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

// UpdateTarget is this instance's Daemon convergence target and threshold, shown on the page as "which version the fleet should be on".
type UpdateTarget struct {
	TargetVersion    string `json:"target_version"`
	MinDaemonVersion string `json:"min_daemon_version,omitempty"`
	// When ArtifactAvailable is false, push requests are rejected: no artifact source means no installable version.
	ArtifactAvailable bool `json:"artifact_available"`
}

// UpdateTargetInfo returns the current convergence target. When no artifact source is configured, TargetVersion is still returned
// but ArtifactAvailable=false, so the page can say "no artifact source configured" instead of showing a dead button.
func (s *Service) UpdateTargetInfo() UpdateTarget {
	return UpdateTarget{
		TargetVersion:     strings.TrimSpace(s.opts.TargetVersion),
		MinDaemonVersion:  strings.TrimSpace(s.opts.MinDaemonVersion),
		ArtifactAvailable: s.opts.UpdateArtifacts != nil,
	}
}

// resolveUpdatePersistence decides the phase and error code to persist after a heartbeat write-back.
//
// Three rules; miss one and the page lies:
//  1. Persist valid phases reported by the Daemon -- awaiting_approval / blocked / deferred are local-policy
//     conclusions; dropping them leaves the page stuck at pending, unable to tell "waiting for push" from "refusing".
//  2. Accept late reports only when they match the current desired target: an old target's failure must not overwrite a new request.
//  3. Record the desired version as pending only when the Daemon has not entered any phase yet.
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
