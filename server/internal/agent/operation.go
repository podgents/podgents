package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/contracts/go/v1/authz"
	"github.com/podgents/podgents/server/internal/audit"
)

// Operation is a single elevation request. An approval is valid only for this operation_id + target + params digest.
type Operation struct {
	ID               string          `json:"id"`
	RunID            string          `json:"run_id"`
	TopicID          string          `json:"topic_id,omitempty"`
	AgentID          string          `json:"agent_id,omitempty"`
	AttemptID        string          `json:"attempt_id,omitempty"`
	PermissionPoint  string          `json:"permission_point"`
	AppID            string          `json:"app_id,omitempty"`
	TargetResource   string          `json:"target_resource"`
	ParamsDigest     string          `json:"params_digest"`
	SummaryKey       string          `json:"summary_key"`
	State            string          `json:"state"`
	RequestedBy      string          `json:"requested_by,omitempty"`
	DecidedBy        string          `json:"decided_by,omitempty"`
	DecidedByRole    string          `json:"decided_by_role,omitempty"`
	DecidedAt        *time.Time      `json:"decided_at,omitempty"`
	RequestedAt      time.Time       `json:"requested_at"`
	ExpiresAt        time.Time       `json:"expires_at"`
	Result           json.RawMessage `json:"result,omitempty"`
	ExternalEvidence string          `json:"external_evidence,omitempty"`
	Note             string          `json:"note,omitempty"`
	// CanDecide is a read-only eligibility result: whether the current viewer can decide this request right now.
	// Only list reads compute it (decision responses leave it unset), so a pointer distinguishes "not computed" from "computed false".
	// It is not authorization, is not cached, and is not persisted; decisions re-evaluate it server-side by the same rules.
	CanDecide *bool `json:"can_decide,omitempty"`
	// DecisionBlockedReason is a stable reason code when CanDecide=false, for UI localization.
	DecisionBlockedReason string `json:"decision_blocked_reason,omitempty"`
}

// Reason codes for read-only eligibility. Values map one-to-one to the error codes
// DecideOperation actually returns, so the page need not guess; new values must also be reproducible on the decision path.
const (
	decisionBlockedExpired          = "expired"            // state=expired, or requested and past expiry → elevation_expired
	decisionBlockedAlreadyDecided   = "already_decided"    // approved/rejected → same direction idempotent 200, opposite conflict/elevation_denied
	decisionBlockedAlreadyApplied   = "already_applied"    // applied → conflict(operation_already_applied)
	decisionBlockedVoided           = "voided"             // voided → 410 operation_voided
	decisionBlockedNotDecidable     = "not_decidable"      // failed/unknown → conflict(operation_not_decidable)
	decisionBlockedRoleInsufficient = "role_insufficient"  // insufficient authz role → elevation_denied(approver_not_qualified)
	decisionBlockedAppNotAuthorized = "app_not_authorized" // app not authorized → elevation_denied(approver_not_qualified)
)

// operationActor holds the caller facts for decisions and eligibility: taken only from the request context, without extra queries.
type operationActor struct {
	WorkspaceID string
	ActorID     string
	Role        v1.UserRole
	Permissions []v1.PermissionPoint
	AppIDs      []string
}

// operationEligibility judges "can this be decided now" using the same rules as DecideOperation.
//
// Pure function: no DB writes, no events, no IO. Branch order matches DecideOperation
// (state → expiry → authz), so the page cannot claim eligibility while the decision is rejected under another order.
// Expiry persistence (expireOperation) and events stay in DecideOperation, so the read path has no side effects.
func operationEligibility(op Operation, actor operationActor, now time.Time) (bool, string) {
	switch v1.OperationState(op.State) {
	case v1.OperationRequested:
		if !now.Before(op.ExpiresAt) {
			return false, decisionBlockedExpired
		}
		decision, ok := approverDecision(op, actor, now)
		if !ok {
			return false, decisionBlockedNotDecidable
		}
		if decision.Allowed {
			return true, ""
		}
		// A user decision is blocked only by these two (authz.decideUser): app-not-authorized takes
		// precedence over insufficient role, matching DecideOperation's details.code.
		if decision.Code == v1.ErrAppNotAuthorized {
			return false, decisionBlockedAppNotAuthorized
		}
		return false, decisionBlockedRoleInsufficient
	case v1.OperationApproved, v1.OperationRejected:
		return false, decisionBlockedAlreadyDecided
	case v1.OperationApplied:
		return false, decisionBlockedAlreadyApplied
	case v1.OperationExpired:
		return false, decisionBlockedExpired
	case v1.OperationVoided:
		return false, decisionBlockedVoided
	default:
		return false, decisionBlockedNotDecidable
	}
}

// approverDecision is the single implementation of approval eligibility: permission point + app authorization.
// DecideOperation and read-only eligibility share it to avoid rule drift.
func approverDecision(op Operation, actor operationActor, now time.Time) (authz.Decision, bool) {
	spec, ok := v1.PermissionSpecFor(v1.PermissionPoint(op.PermissionPoint))
	if !ok {
		return authz.Decision{}, false
	}
	return authz.Decide(authz.Actor{
		Kind: authz.ActorUser, ID: actor.ActorID, WorkspaceID: actor.WorkspaceID,
		Role: actor.Role, Permissions: actor.Permissions, AppIDs: actor.AppIDs,
	}, authz.Request{
		WorkspaceID: actor.WorkspaceID, Point: spec.Point, AppID: op.AppID,
		Target: op.TargetResource, ParamsDigest: op.ParamsDigest,
	}, now), true
}

// OperationRequest is a single elevation request from the executor (tool proxy).
// Params is used only to compute the digest, never persisted or emitted, keeping sensitive tool params out of audits and cards.
type OperationRequest struct {
	WorkspaceID     string
	RunID           string
	TopicID         string
	AgentID         string
	AttemptID       string
	RequestedBy     string
	Point           v1.PermissionPoint
	AppID           string
	Target          string
	Params          map[string]any
	SummaryKey      string
	TTL             time.Duration
	ArrangedByOwner bool
}

// DecisionInput approves or rejects an elevation request.
type DecisionInput struct {
	WorkspaceID string
	OperationID string
	ActorID     string
	Role        v1.UserRole
	AppIDs      []string
	Permissions []v1.PermissionPoint
	Decision    string
	// ParamsDigest is the params digest shown in the UI; a mismatch is rejected to prevent UI/request mismatch.
	ParamsDigest string
	Note         string
}

// ResultInput is the logical operation result reported by the executor. On an unclear result use explicit unknown; the caller verifies before retrying.
type ResultInput struct {
	WorkspaceID string
	OperationID string
	State       string
	Code        string
	Evidence    string
	Note        string
}

// RunVisibility reports whether a user can view a run and its elevation requests (injected by topic visibility).
type RunVisibility interface {
	Visible(ctx context.Context, workspaceID, runID, userID string) (bool, error)
}

// Digest computes the params digest. encoding/json sorts object keys, so identical logical params yield the same digest.
func Digest(params map[string]any) string {
	if params == nil {
		params = map[string]any{}
	}
	payload, err := json.Marshal(params)
	if err != nil {
		payload = []byte("{}")
	}
	sum := sha256.Sum256(payload)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// RequestOperation creates (or reuses) an elevation request when the Agent lacks a permission point.
//
// Reuse rules:
//   - If the same run + permission point + target + params digest already has requested/approved/unknown/applied/rejected,
//     return it, so repeated clicks and safe retries cause no extra changes or events.
//   - expired/voided/failed are terminal failure paths and may be requested again; old records are not revived.
func (s *Service) RequestOperation(ctx context.Context, in OperationRequest, meta RequestMeta) (Operation, error) {
	spec, ok := v1.PermissionSpecFor(in.Point)
	if !ok {
		return Operation{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "permission_point", "reason": "unknown_permission_point",
		})
	}
	if !spec.Elevatable {
		return Operation{}, v1.NewAPIError(v1.ErrForbidden, map[string]any{
			"permission_point": string(in.Point), "reason": "permission_not_elevatable",
		})
	}
	if spec.AppScoped && strings.TrimSpace(in.AppID) == "" {
		return Operation{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "app_id", "reason": "required_for_app_scoped_point",
		})
	}
	if _, err := uuid.Parse(in.RunID); err != nil {
		return Operation{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "run_id"})
	}
	if _, err := uuid.Parse(in.TopicID); err != nil {
		return Operation{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "topic_id"})
	}
	if _, err := uuid.Parse(in.RequestedBy); err != nil {
		return Operation{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "requested_by"})
	}
	target := strings.TrimSpace(in.Target)
	if target == "" || len([]rune(target)) > 300 || hasControlChars(target) {
		return Operation{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "target"})
	}
	// Summary keys accept only localization keys, so callers cannot smuggle arbitrary (possibly secret) text into cards and events.
	summaryKey := strings.TrimSpace(in.SummaryKey)
	if summaryKey == "" {
		summaryKey = "operation.generic"
	}
	if !summaryKeyPattern.MatchString(summaryKey) {
		return Operation{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "summary_key"})
	}
	digest := Digest(in.Params)

	row, err := s.loadAgent(ctx, in.WorkspaceID, in.AgentID)
	if err != nil {
		return Operation{}, err
	}
	if !row.Enabled {
		return Operation{}, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "agent_disabled"})
	}
	cfg, err := s.loadConfig(ctx, row.ID, row.ConfigVersion)
	if err != nil {
		return Operation{}, err
	}
	if err := s.requireUsage(ctx, row, in.RequestedBy, in.ArrangedByOwner); err != nil {
		return Operation{}, err
	}

	ttl := in.TTL
	if ttl <= 0 {
		ttl = s.opts.ElevationTTL
	}
	now := s.now()
	expiresAt := now.Add(ttl)

	existing, err := s.findOperation(ctx, s.pool, in.WorkspaceID, in.RunID, in.Point, target, digest)
	if err != nil {
		return Operation{}, err
	}
	if existing != nil && isDedupedState(existing.State) {
		return *existing, nil
	}

	var operationID string
	err = s.pool.QueryRow(ctx, `
		INSERT INTO operation_journal (
			id, workspace_id, run_id, topic_id, agent_id, attempt_id, permission_point, target_resource,
			params_digest, state, requested_at, expires_at, summary_key, app_id, requested_by
		) VALUES ($1,$2,$3::uuid,$4::uuid,$5::uuid,NULLIF($6,'')::uuid,$7,$8,$9,'requested',$10,$11,$12,$13,$14::uuid)
		RETURNING id`,
		uuid.NewString(), in.WorkspaceID, in.RunID, in.TopicID, in.AgentID, in.AttemptID,
		string(in.Point), target, digest, now, expiresAt, summaryKey, in.AppID, in.RequestedBy,
	).Scan(&operationID)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			// Concurrent request for the same operation: return the existing row instead of creating a second request.
			existing, findErr := s.findOperation(ctx, s.pool, in.WorkspaceID, in.RunID, in.Point, target, digest)
			if findErr != nil {
				return Operation{}, findErr
			}
			if existing != nil {
				return *existing, nil
			}
		}
		return Operation{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	created := Operation{
		ID: operationID, RunID: in.RunID, TopicID: in.TopicID, AgentID: in.AgentID, AttemptID: in.AttemptID,
		PermissionPoint: string(in.Point), AppID: in.AppID, TargetResource: target, ParamsDigest: digest,
		SummaryKey: summaryKey, State: string(v1.OperationRequested), RequestedBy: in.RequestedBy,
		RequestedAt: now, ExpiresAt: expiresAt,
	}
	if err := audit.Write(ctx, s.pool, audit.Entry{
		WorkspaceID: in.WorkspaceID, ActorKind: "agent", ActorID: in.AgentID,
		Action: "operation.request", TargetKind: "operation", TargetID: created.ID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"permission_point": string(in.Point), "target": target, "requested_by": in.RequestedBy},
	}); err != nil {
		s.logger().Error("operation_audit_failed", "error", err, "operation_id", created.ID)
	}
	s.emit(ctx, v1.EventEnvelope{
		Type: v1.EventOperationRequested, WorkspaceID: in.WorkspaceID,
		Source:    v1.EventSource{Kind: v1.SourceKindAgent, ID: in.AgentID},
		Subject:   v1.Subject{TopicID: in.TopicID, RunID: in.RunID, AgentID: in.AgentID, OperationID: created.ID},
		Causality: v1.Causality{TraceID: traceOr(meta.TraceID, meta.RequestID)},
		Versions:  v1.Versions{AgentConfigVersion: int64(cfg.Version), Tool: cfg.Tool},
		Payload: mustPayload(v1.OperationRequestedPayload{
			PermissionPoint: string(in.Point), TargetResource: target, ParamsDigest: digest,
			ExpiresAt: expiresAt.UTC().Format(time.RFC3339), SummaryKey: summaryKey,
		}),
	})
	return created, nil
}

// DecideOperation approves or rejects an elevation request.
//
// Eligibility checks three things at once: the run's requests are visible, the actor currently qualifies for the point (role + app authorization),
// and the request is still requested and unexpired. Approval writes only this operation and changes no long-term permissions.
func (s *Service) DecideOperation(ctx context.Context, in DecisionInput, meta RequestMeta) (Operation, error) {
	if in.Decision != "approved" && in.Decision != "rejected" {
		return Operation{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "decision"})
	}
	if len([]rune(in.Note)) > 1000 || hasControlChars(in.Note) {
		return Operation{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "note"})
	}
	op, err := s.loadOperation(ctx, in.WorkspaceID, in.OperationID)
	if err != nil {
		return Operation{}, err
	}
	visible, err := s.canViewRun(ctx, in.WorkspaceID, op.RunID, in.ActorID, op.RequestedBy)
	if err != nil {
		return Operation{}, err
	}
	if !visible {
		return Operation{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}

	now := s.now()
	switch v1.OperationState(op.State) {
	case v1.OperationRequested:
		if !now.Before(op.ExpiresAt) {
			if _, err := s.expireOperation(ctx, in.WorkspaceID, op.ID, "ttl", meta); err != nil {
				return Operation{}, err
			}
			return Operation{}, v1.NewAPIError(v1.ErrElevationExpired, map[string]any{"operation_id": op.ID})
		}
		if in.ParamsDigest != "" && in.ParamsDigest != op.ParamsDigest {
			return Operation{}, v1.NewAPIError(v1.ErrConflict, map[string]any{
				"reason": "params_mismatch", "operation_id": op.ID,
			})
		}
		decision, specOK := approverDecision(op, operationActor{
			WorkspaceID: in.WorkspaceID, ActorID: in.ActorID, Role: in.Role,
			Permissions: in.Permissions, AppIDs: in.AppIDs,
		}, now)
		if !specOK {
			return Operation{}, v1.NewAPIError(v1.ErrInternal, map[string]any{"reason": "operation_permission_point_invalid"})
		}
		if !decision.Allowed {
			return Operation{}, v1.NewAPIError(v1.ErrElevationDenied, map[string]any{
				"operation_id": op.ID, "permission_point": op.PermissionPoint,
				"reason": "approver_not_qualified", "code": string(decision.Code),
			})
		}
		var decidedAt time.Time
		err := s.pool.QueryRow(ctx, `
			UPDATE operation_journal
			SET state = $3, decided_by = $4, decided_by_role = $5, decided_at = now(), note = $6
			WHERE workspace_id = $1 AND id = $2 AND state = 'requested'
			RETURNING decided_at`,
			in.WorkspaceID, op.ID, in.Decision, in.ActorID, string(in.Role), in.Note,
		).Scan(&decidedAt)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				// Concurrent decision: defer to the final DB state and do not change it again.
				latest, loadErr := s.loadOperation(ctx, in.WorkspaceID, op.ID)
				if loadErr != nil {
					return Operation{}, loadErr
				}
				if latest.State == in.Decision {
					return latest, nil
				}
				return Operation{}, v1.NewAPIError(v1.ErrConflict, map[string]any{
					"reason": "operation_already_decided", "state": latest.State,
				})
			}
			return Operation{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := audit.Write(ctx, s.pool, audit.Entry{
			WorkspaceID: in.WorkspaceID, ActorKind: "user", ActorID: in.ActorID,
			Action: "operation." + in.Decision, TargetKind: "operation", TargetID: op.ID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{"permission_point": op.PermissionPoint, "approver_role": string(in.Role)},
		}); err != nil {
			s.logger().Error("operation_audit_failed", "error", err, "operation_id", op.ID)
		}
		updated, err := s.loadOperation(ctx, in.WorkspaceID, op.ID)
		if err != nil {
			return Operation{}, err
		}
		s.emit(ctx, v1.EventEnvelope{
			Type: v1.EventOperationDecided, WorkspaceID: in.WorkspaceID,
			Source:    v1.EventSource{Kind: v1.SourceKindUser, ID: in.ActorID},
			Subject:   v1.Subject{TopicID: updated.TopicID, RunID: updated.RunID, AgentID: updated.AgentID, OperationID: updated.ID},
			Causality: v1.Causality{TraceID: traceOr(meta.TraceID, meta.RequestID)},
			Payload: mustPayload(v1.OperationDecidedPayload{
				Decision: in.Decision, DecidedBy: in.ActorID, ApproverRole: string(in.Role),
			}),
		})
		return updated, nil

	case v1.OperationApproved:
		// Resubmitting the same decision causes no extra change; the opposite decision is rejected.
		if in.Decision == "approved" {
			return op, nil
		}
		return Operation{}, v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason": "operation_already_decided", "state": op.State,
		})
	case v1.OperationApplied:
		return Operation{}, v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason": "operation_already_applied", "state": op.State,
		})
	case v1.OperationRejected:
		if in.Decision == "rejected" {
			return op, nil
		}
		return Operation{}, v1.NewAPIError(v1.ErrElevationDenied, map[string]any{
			"operation_id": op.ID, "reason": "operation_rejected",
		})
	case v1.OperationExpired:
		return Operation{}, v1.NewAPIError(v1.ErrElevationExpired, map[string]any{"operation_id": op.ID})
	case v1.OperationVoided:
		return Operation{}, v1.NewAPIError(v1.ErrOperationVoided, map[string]any{"operation_id": op.ID})
	default:
		return Operation{}, v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason": "operation_not_decidable", "state": op.State,
		})
	}
}

// ListOperations returns a run's elevation requests, first marking due requests as expired.
//
// Each request carries the read-only eligibility result can_decide/decision_blocked_reason:
// computed from the current viewer's role/app authorization and the current time, without persistence or audit writes.
// DecideOperation still re-evaluates with the same rules, so the page result is not authorization.
func (s *Service) ListOperations(ctx context.Context, workspaceID, runID, viewerID string,
	viewerRole v1.UserRole, viewerPermissions []v1.PermissionPoint, viewerAppIDs []string) ([]Operation, error) {
	if _, err := uuid.Parse(runID); err != nil {
		return nil, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	if err := s.expireDue(ctx, workspaceID, runID); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT `+operationColumns+`
		FROM operation_journal
		WHERE workspace_id = $1 AND run_id = $2
		ORDER BY requested_at`, workspaceID, runID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()
	items := make([]Operation, 0)
	requester := ""
	for rows.Next() {
		item, err := scanOperation(rows)
		if err != nil {
			return nil, err
		}
		if requester == "" {
			requester = item.RequestedBy
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, v1.NewAPIError(v1.ErrInternal, nil)
	}
	visible, err := s.canViewRun(ctx, workspaceID, runID, viewerID, requester)
	if err != nil {
		return nil, err
	}
	if !visible {
		return nil, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	now := s.now()
	actor := operationActor{
		WorkspaceID: workspaceID, ActorID: viewerID, Role: viewerRole,
		Permissions: viewerPermissions, AppIDs: viewerAppIDs,
	}
	for index := range items {
		allowed, reason := operationEligibility(items[index], actor, now)
		canDecide := allowed
		items[index].CanDecide = &canDecide
		items[index].DecisionBlockedReason = reason
	}
	return items, nil
}

// RecordResult reports the logical operation result and rejects illegal transitions via the state machine.
func (s *Service) RecordResult(ctx context.Context, in ResultInput, meta RequestMeta) (Operation, error) {
	next := v1.OperationState(in.State)
	switch next {
	case v1.OperationApplied, v1.OperationFailed, v1.OperationUnknown:
	default:
		return Operation{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "state"})
	}
	op, err := s.loadOperation(ctx, in.WorkspaceID, in.OperationID)
	if err != nil {
		return Operation{}, err
	}
	if op.State == string(next) {
		// Repeated reports of the same result are idempotent: existing evidence is not overwritten and no extra events are emitted.
		return op, nil
	}
	if !v1.CanTransitionOperation(v1.OperationState(op.State), next) {
		return Operation{}, v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason": "invalid_state_transition", "state": op.State,
		})
	}
	resultPayload := map[string]any{"state": string(next)}
	if in.Code != "" {
		resultPayload["code"] = in.Code
	}
	if in.Evidence != "" {
		resultPayload["external_evidence"] = in.Evidence
	}
	resultJSON, _ := json.Marshal(resultPayload)
	tag, err := s.pool.Exec(ctx, `
		UPDATE operation_journal
		SET state = $3, result = $4, external_evidence = NULLIF($5, ''), note = $6
		WHERE workspace_id = $1 AND id = $2 AND state = $7`,
		in.WorkspaceID, in.OperationID, string(next), resultJSON, in.Evidence, in.Note, op.State)
	if err != nil {
		return Operation{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if tag.RowsAffected() == 0 {
		return Operation{}, v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason": "operation_state_changed", "operation_id": op.ID,
		})
	}
	if err := audit.Write(ctx, s.pool, audit.Entry{
		WorkspaceID: in.WorkspaceID, ActorKind: "agent", ActorID: op.AgentID,
		Action: "operation.result", TargetKind: "operation", TargetID: op.ID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"state": string(next), "code": in.Code},
	}); err != nil {
		s.logger().Error("operation_audit_failed", "error", err, "operation_id", op.ID)
	}
	updated, err := s.loadOperation(ctx, in.WorkspaceID, in.OperationID)
	if err != nil {
		return Operation{}, err
	}
	s.emit(ctx, v1.EventEnvelope{
		Type: v1.EventOperationResult, WorkspaceID: in.WorkspaceID,
		Source:    v1.EventSource{Kind: v1.SourceKindAgent, ID: op.AgentID},
		Subject:   v1.Subject{TopicID: op.TopicID, RunID: op.RunID, AgentID: op.AgentID, OperationID: op.ID},
		Causality: v1.Causality{TraceID: traceOr(meta.TraceID, meta.RequestID)},
		Payload: mustPayload(v1.OperationResultPayload{
			State: next, Code: v1.ErrorCode(in.Code), ExternalEvidence: in.Evidence,
		}),
	})
	return updated, nil
}

// VoidRunOperations voids unexecuted requests when a run ends or params change; late approvals no longer take effect.
// Returns the voided count. Applied operations are unaffected.
func (s *Service) VoidRunOperations(ctx context.Context, workspaceID, runID, reason string, meta RequestMeta) (int, error) {
	switch reason {
	case "run_finished", "params_changed", "permission_revoked":
	default:
		return 0, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "reason"})
	}
	ids, err := voidRunOperations(ctx, s.pool, workspaceID, runID)
	if err != nil {
		return 0, err
	}
	s.emitVoided(ctx, workspaceID, ids, reason, meta)
	return len(ids), nil
}

// ToolRequest is one permission check from the tool proxy. A non-empty OperationID means using an approved elevation.
type ToolRequest struct {
	WorkspaceID     string
	AgentID         string
	RunID           string
	TopicID         string
	AttemptID       string
	RequestedBy     string
	ArrangedByOwner bool
	Point           v1.PermissionPoint
	AppID           string
	Target          string
	Params          map[string]any
	SummaryKey      string
	OperationID     string
}

// ToolDecision is the authorization result for a tool request. Allowed=false with a non-nil Operation means a pending request was created.
type ToolDecision struct {
	Allowed       bool
	Elevated      bool
	ConfigVersion int
	Operation     *Operation
	Decision      authz.Decision
}

// CheckPoint is a side-effect-free read-only probe: whether the requester can make this Agent execute a permission point right now.
//
// Unlike AuthorizeTool it creates/reuses no elevation request: it only trims response fields by permission point
// (e.g. instance resource sampling) and is not an allow decision.
func (s *Service) CheckPoint(ctx context.Context, workspaceID, agentID, userID string,
	point v1.PermissionPoint, appID string) (bool, error) {
	spec, ok := v1.PermissionSpecFor(point)
	if !ok {
		return false, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "permission_point", "reason": "unknown_permission_point",
		})
	}
	row, err := s.loadAgent(ctx, workspaceID, agentID)
	if err != nil {
		return false, err
	}
	if !row.Enabled {
		return false, nil
	}
	role, permissions, appIDs, member, err := s.membership(ctx, workspaceID, userID)
	if err != nil || !member {
		return false, err
	}
	points, err := s.grantPoints(ctx, workspaceID, row.ID, userID)
	if err != nil {
		return false, err
	}
	return authz.Decide(authz.Actor{
		Kind: authz.ActorAgent, ID: row.ID, WorkspaceID: workspaceID,
		Role: role, Permissions: permissions, AppIDs: appIDs, Capabilities: toPermissionPoints(points),
	}, authz.Request{WorkspaceID: workspaceID, Point: spec.Point, AppID: appID}, s.now()).Allowed, nil
}

// AppScopeForPoint reports whether an enabled Agent can exercise an app-scoped permission point
// on behalf of userID, returning allApps=true for admin/superadmin initiators or the initiator's
// authorized app IDs for member initiators.
func (s *Service) AppScopeForPoint(ctx context.Context, workspaceID, agentID, userID string,
	point v1.PermissionPoint) (allowed bool, allApps bool, appIDs []string, err error) {
	spec, ok := v1.PermissionSpecFor(point)
	if !ok {
		return false, false, nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "permission_point", "reason": "unknown_permission_point",
		})
	}
	row, err := s.loadAgent(ctx, workspaceID, agentID)
	if err != nil {
		return false, false, nil, err
	}
	if !row.Enabled {
		return false, false, nil, nil
	}
	role, permissions, memberAppIDs, member, err := s.membership(ctx, workspaceID, userID)
	if err != nil || !member {
		return false, false, nil, err
	}
	points, err := s.grantPoints(ctx, workspaceID, row.ID, userID)
	if err != nil {
		return false, false, nil, err
	}
	actor := authz.Actor{
		Kind: authz.ActorAgent, ID: row.ID, WorkspaceID: workspaceID,
		Role: role, Permissions: permissions, AppIDs: memberAppIDs, Capabilities: toPermissionPoints(points),
	}
	if role != v1.RoleMember {
		if authz.Decide(actor, authz.Request{WorkspaceID: workspaceID, Point: spec.Point}, s.now()).Allowed {
			return true, true, nil, nil
		}
		return false, false, nil, nil
	}
	if len(memberAppIDs) == 0 {
		return false, false, nil, nil
	}
	if authz.Decide(actor, authz.Request{WorkspaceID: workspaceID, Point: spec.Point, AppID: memberAppIDs[0]}, s.now()).Allowed {
		return true, false, append([]string(nil), memberAppIDs...), nil
	}
	return false, false, nil, nil
}

// AuthorizeTool is the tool proxy's real-time authorization entry point.
//
// Permission points are evaluated against the latest config version: capabilities revoked in config stop applying to
// subsequent requests, with no run-start snapshot. When permission is missing and elevation is possible, it also
// creates/reuses a request, avoiding duplicate requests across call sites.
func (s *Service) AuthorizeTool(ctx context.Context, in ToolRequest, meta RequestMeta) (ToolDecision, error) {
	spec, ok := v1.PermissionSpecFor(in.Point)
	if !ok {
		return ToolDecision{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "permission_point", "reason": "unknown_permission_point",
		})
	}
	// Tool requests bind to the run requester: once removed, an old run cannot keep executing on old credentials.
	if _, err := uuid.Parse(in.RequestedBy); err != nil {
		return ToolDecision{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "requested_by"})
	}
	// Execution capability follows the requester: permissions and app authorization come from the requester, and personal grants only from their own set.
	role, permissions, appIDs, member, err := s.membership(ctx, in.WorkspaceID, in.RequestedBy)
	if err != nil {
		return ToolDecision{}, err
	}
	if !member {
		return ToolDecision{}, v1.NewAPIError(v1.ErrWorkspaceScope, map[string]any{"reason": "requester is not an active member"})
	}
	row, err := s.loadAgent(ctx, in.WorkspaceID, in.AgentID)
	if err != nil {
		return ToolDecision{}, err
	}
	if !row.Enabled {
		return ToolDecision{}, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "agent_disabled"})
	}
	cfg, err := s.loadConfig(ctx, row.ID, row.ConfigVersion)
	if err != nil {
		return ToolDecision{}, err
	}
	points, err := s.grantPoints(ctx, in.WorkspaceID, row.ID, in.RequestedBy)
	if err != nil {
		return ToolDecision{}, err
	}
	digest := Digest(in.Params)

	if in.OperationID != "" {
		op, err := s.loadOperation(ctx, in.WorkspaceID, in.OperationID)
		if err != nil {
			return ToolDecision{}, err
		}
		if op.RunID != in.RunID || op.AgentID != in.AgentID {
			return ToolDecision{}, v1.NewAPIError(v1.ErrElevationExpired, map[string]any{
				"reason": "operation_bound_to_other_run", "operation_id": op.ID,
			})
		}
		switch v1.OperationState(op.State) {
		case v1.OperationRequested:
			if !s.now().Before(op.ExpiresAt) {
				if _, err := s.expireOperation(ctx, in.WorkspaceID, op.ID, "ttl", meta); err != nil {
					return ToolDecision{}, err
				}
				return ToolDecision{}, v1.NewAPIError(v1.ErrElevationExpired, map[string]any{"operation_id": op.ID})
			}
			return ToolDecision{ConfigVersion: cfg.Version, Operation: &op, Decision: authz.Decision{
				ElevationRequired: true, Code: v1.ErrElevationRequired,
			}}, nil
		case v1.OperationRejected:
			return ToolDecision{}, v1.NewAPIError(v1.ErrElevationDenied, map[string]any{
				"operation_id": op.ID, "reason": "operation_rejected",
			})
		case v1.OperationExpired:
			return ToolDecision{}, v1.NewAPIError(v1.ErrElevationExpired, map[string]any{"operation_id": op.ID})
		case v1.OperationVoided:
			return ToolDecision{}, v1.NewAPIError(v1.ErrOperationVoided, map[string]any{"operation_id": op.ID})
		case v1.OperationApplied:
			return ToolDecision{}, v1.NewAPIError(v1.ErrConflict, map[string]any{
				"reason": "operation_already_applied", "operation_id": op.ID,
			})
		case v1.OperationFailed:
			return ToolDecision{}, v1.NewAPIError(v1.ErrConflict, map[string]any{
				"reason": "operation_failed", "operation_id": op.ID,
			})
		case v1.OperationUnknown:
			return ToolDecision{}, v1.NewAPIError(v1.ErrResultUnknown, map[string]any{"operation_id": op.ID})
		}
		decision := authz.Decide(authz.Actor{
			Kind: authz.ActorAgent, ID: row.ID, WorkspaceID: in.WorkspaceID,
			Role: role, Permissions: permissions, AppIDs: appIDs, Capabilities: toPermissionPoints(points),
		}, authz.Request{
			WorkspaceID: in.WorkspaceID, Point: spec.Point, AppID: in.AppID,
			Target: in.Target, ParamsDigest: digest,
			Grant: &authz.ElevationGrant{
				OperationID: op.ID, WorkspaceID: in.WorkspaceID, Point: spec.Point,
				Target: op.TargetResource, ParamsDigest: op.ParamsDigest,
				State: v1.OperationState(op.State), ExpiresAt: op.ExpiresAt,
			},
		}, s.now())
		if !decision.Allowed {
			return ToolDecision{}, decisionError(decision, op.ID)
		}
		return ToolDecision{Allowed: true, Elevated: decision.Elevated, ConfigVersion: cfg.Version, Decision: decision}, nil
	}

	decision := authz.Decide(authz.Actor{
		Kind: authz.ActorAgent, ID: row.ID, WorkspaceID: in.WorkspaceID,
		Role: role, Permissions: permissions, AppIDs: appIDs, Capabilities: toPermissionPoints(points),
	}, authz.Request{WorkspaceID: in.WorkspaceID, Point: spec.Point, AppID: in.AppID,
		Target: in.Target, ParamsDigest: digest}, s.now())
	if decision.Allowed {
		return ToolDecision{Allowed: true, Elevated: decision.Elevated, ConfigVersion: cfg.Version, Decision: decision}, nil
	}
	if !decision.ElevationRequired {
		return ToolDecision{}, decisionError(decision, "")
	}
	op, err := s.RequestOperation(ctx, OperationRequest{
		WorkspaceID: in.WorkspaceID, RunID: in.RunID, TopicID: in.TopicID, AgentID: in.AgentID,
		AttemptID: in.AttemptID, RequestedBy: in.RequestedBy, ArrangedByOwner: in.ArrangedByOwner,
		Point: spec.Point, AppID: in.AppID, Target: in.Target, Params: in.Params, SummaryKey: in.SummaryKey,
	}, meta)
	if err != nil {
		return ToolDecision{}, err
	}
	switch v1.OperationState(op.State) {
	case v1.OperationRequested:
		return ToolDecision{ConfigVersion: cfg.Version, Operation: &op, Decision: decision}, nil
	case v1.OperationApproved:
		// The same logical operation is already approved: the approval is bound to this target + params digest, so allow this call.
		if !s.now().Before(op.ExpiresAt) {
			if _, err := s.expireOperation(ctx, in.WorkspaceID, op.ID, "ttl", meta); err != nil {
				return ToolDecision{}, err
			}
			return ToolDecision{}, v1.NewAPIError(v1.ErrElevationExpired, map[string]any{"operation_id": op.ID})
		}
		return ToolDecision{
			Allowed: true, Elevated: true, ConfigVersion: cfg.Version, Operation: &op,
			Decision: authz.Decision{Allowed: true, Elevated: true},
		}, nil
	case v1.OperationRejected:
		return ToolDecision{}, v1.NewAPIError(v1.ErrElevationDenied, map[string]any{
			"operation_id": op.ID, "reason": "operation_rejected",
		})
	case v1.OperationApplied:
		return ToolDecision{}, v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason": "operation_already_applied", "operation_id": op.ID,
		})
	default:
		return ToolDecision{}, v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason": "operation_state_blocks_retry", "state": op.State, "operation_id": op.ID,
		})
	}
}

func decisionError(decision authz.Decision, operationID string) error {
	details := map[string]any{"reason": decision.Reason}
	if operationID != "" {
		details["operation_id"] = operationID
	}
	code := decision.Code
	if code == "" {
		code = v1.ErrForbidden
	}
	return v1.NewAPIError(code, details)
}

// CheckUsage verifies whether a user can trigger an Agent.
// Private Agents are re-checked on every trigger; topic/group membership does not grant access, nor does admin role.
func (s *Service) CheckUsage(ctx context.Context, workspaceID, agentID, userID string, arrangedByOwner bool) (authz.Decision, error) {
	row, err := s.loadAgent(ctx, workspaceID, agentID)
	if err != nil {
		return authz.Decision{}, err
	}
	if !row.Enabled {
		return authz.Decision{Code: v1.ErrConflict, Reason: "agent_disabled"}, nil
	}
	_, _, _, member, err := s.membership(ctx, workspaceID, userID)
	if err != nil {
		return authz.Decision{}, err
	}
	if !member {
		return authz.Decision{Code: v1.ErrWorkspaceScope, Reason: "requester is not an active member"}, nil
	}
	return authz.CanUseAgent(authz.UsageEligibility{
		AgentWorkspaceID: row.WorkspaceID, AgentPublic: row.Visibility == "public",
		AgentOwnerID: row.CreatedBy, ArrangedByOwner: arrangedByOwner,
		RequestUserID: userID, RequestWorkspaceID: workspaceID,
	}), nil
}

func (s *Service) requireUsage(ctx context.Context, row agentRow, userID string, arrangedByOwner bool) error {
	decision, err := s.CheckUsage(ctx, row.WorkspaceID, row.ID, userID, arrangedByOwner)
	if err != nil {
		return err
	}
	if decision.Allowed {
		return nil
	}
	if decision.Code == v1.ErrConflict {
		return v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "agent_disabled"})
	}
	code := decision.Code
	if code == "" {
		code = v1.ErrAgentUsageDenied
	}
	return v1.NewAPIError(code, map[string]any{"reason": decision.Reason})
}

func (s *Service) canViewRun(ctx context.Context, workspaceID, runID, userID, requester string) (bool, error) {
	if s.opts.RunVisibility != nil {
		visible, err := s.opts.RunVisibility.Visible(ctx, workspaceID, runID, userID)
		if err != nil {
			return false, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		return visible, nil
	}
	// Conservative default without the run module: only the run's requester can see requests and their params digest.
	return userID != "" && userID == requester, nil
}

const operationColumns = `
	id, coalesce(run_id::text, ''), coalesce(topic_id::text, ''), coalesce(agent_id::text, ''),
	coalesce(attempt_id::text, ''), permission_point, app_id, target_resource, params_digest,
	summary_key, state, coalesce(requested_by::text, ''), coalesce(decided_by::text, ''),
	coalesce(decided_by_role, ''), decided_at, requested_at, expires_at, result,
	coalesce(external_evidence, ''), note`

func scanOperation(row pgx.Row) (Operation, error) {
	var op Operation
	var result []byte
	err := row.Scan(&op.ID, &op.RunID, &op.TopicID, &op.AgentID, &op.AttemptID, &op.PermissionPoint,
		&op.AppID, &op.TargetResource, &op.ParamsDigest, &op.SummaryKey, &op.State, &op.RequestedBy,
		&op.DecidedBy, &op.DecidedByRole, &op.DecidedAt, &op.RequestedAt, &op.ExpiresAt,
		&result, &op.ExternalEvidence, &op.Note)
	if err != nil {
		return Operation{}, err
	}
	op.RequestedAt = op.RequestedAt.UTC()
	op.ExpiresAt = op.ExpiresAt.UTC()
	if op.DecidedAt != nil {
		utc := op.DecidedAt.UTC()
		op.DecidedAt = &utc
	}
	if len(result) > 0 {
		op.Result = json.RawMessage(result)
	}
	return op, nil
}

type queryRower interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func (s *Service) loadOperation(ctx context.Context, workspaceID, operationID string) (Operation, error) {
	if _, err := uuid.Parse(operationID); err != nil {
		return Operation{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	op, err := scanOperation(s.pool.QueryRow(ctx, `
		SELECT `+operationColumns+` FROM operation_journal
		WHERE workspace_id = $1 AND id = $2`, workspaceID, operationID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Operation{}, v1.NewAPIError(v1.ErrNotFound, nil)
		}
		return Operation{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return op, nil
}

func (s *Service) findOperation(ctx context.Context, db queryRower, workspaceID, runID string,
	point v1.PermissionPoint, target, digest string) (*Operation, error) {
	op, err := scanOperation(db.QueryRow(ctx, `
		SELECT `+operationColumns+` FROM operation_journal
		WHERE workspace_id = $1 AND run_id = $2 AND permission_point = $3
		  AND target_resource = $4 AND params_digest = $5
		ORDER BY requested_at DESC LIMIT 1`,
		workspaceID, runID, string(point), target, digest))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return &op, nil
}

func isDedupedState(state string) bool {
	switch v1.OperationState(state) {
	case v1.OperationRequested, v1.OperationApproved, v1.OperationRejected,
		v1.OperationApplied, v1.OperationUnknown:
		return true
	}
	return false
}

// expireDue marks due requests still in requested state for a run as expired.
func (s *Service) expireDue(ctx context.Context, workspaceID, runID string) error {
	rows, err := s.pool.Query(ctx, `
		UPDATE operation_journal SET state = 'expired'
		WHERE workspace_id = $1 AND run_id = $2 AND state = 'requested' AND expires_at <= now()
		RETURNING id, COALESCE(topic_id::text, ''), COALESCE(run_id::text, ''), COALESCE(agent_id::text, '')`, workspaceID, runID)
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	ops, err := scanOperationRefs(rows)
	if err != nil {
		return err
	}
	for _, op := range ops {
		s.emit(ctx, v1.EventEnvelope{
			Type: v1.EventOperationExpired, WorkspaceID: workspaceID,
			Source:    v1.EventSource{Kind: v1.SourceKindSystem, ID: "controlplane"},
			Subject:   v1.Subject{TopicID: op.TopicID, RunID: op.RunID, AgentID: op.AgentID, OperationID: op.ID},
			Causality: v1.Causality{TraceID: uuid.NewString()},
			Payload:   mustPayload(v1.OperationExpiredPayload{Reason: "ttl"}),
		})
	}
	return nil
}

func (s *Service) expireOperation(ctx context.Context, workspaceID, operationID, reason string, meta RequestMeta) (Operation, error) {
	tag, err := s.pool.Exec(ctx, `
		UPDATE operation_journal SET state = 'expired'
		WHERE workspace_id = $1 AND id = $2 AND state = 'requested'`, workspaceID, operationID)
	if err != nil {
		return Operation{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	op, err := s.loadOperation(ctx, workspaceID, operationID)
	if err != nil {
		return Operation{}, err
	}
	if tag.RowsAffected() == 0 {
		// Already handled elsewhere (e.g. concurrent approval): emit no duplicate event and return the current state.
		return op, nil
	}
	s.emit(ctx, v1.EventEnvelope{
		Type: v1.EventOperationExpired, WorkspaceID: workspaceID,
		Source:    v1.EventSource{Kind: v1.SourceKindSystem, ID: "controlplane"},
		Subject:   v1.Subject{TopicID: op.TopicID, RunID: op.RunID, AgentID: op.AgentID, OperationID: op.ID},
		Causality: v1.Causality{TraceID: traceOr(meta.TraceID, meta.RequestID)},
		Payload:   mustPayload(v1.OperationExpiredPayload{Reason: reason}),
	})
	return op, nil
}

type execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

type operationRef struct {
	ID      string
	TopicID string
	RunID   string
	AgentID string
}

// voidRunOperations voids unexecuted requests for a run.
func voidRunOperations(ctx context.Context, db execer, workspaceID, runID string) ([]operationRef, error) {
	rows, err := db.Query(ctx, `
		UPDATE operation_journal SET state = 'voided'
		WHERE workspace_id = $1 AND run_id = $2 AND state IN ('requested', 'approved', 'unknown')
		RETURNING id, COALESCE(topic_id::text, ''), COALESCE(run_id::text, ''), COALESCE(agent_id::text, '')`, workspaceID, runID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return scanOperationRefs(rows)
}

// voidRevokedOperations voids invalid pending requests inside the config-save or personal-grant transaction.
//
//   - enabled=false: the Agent is disabled, so all pending requests for it are voided (regardless of user).
//   - enabled=true and userID non-empty: only this user is handled; items outside their latest grants are voided;
//     other users' grants are independent and are not voided by this save.
//   - enabled=true and userID empty: a config save affects no requests (grants are not part of config).
func voidRevokedOperations(ctx context.Context, db execer, workspaceID, agentID, userID string,
	points []string, enabled bool) ([]operationRef, error) {
	query := `
		UPDATE operation_journal SET state = 'voided'
		WHERE workspace_id = $1 AND agent_id = $2 AND state IN ('requested', 'approved', 'unknown')`
	args := []any{workspaceID, agentID}
	switch {
	case !enabled:
	case userID != "":
		query += ` AND requested_by = $3 AND NOT (permission_point = ANY($4::text[]))`
		args = append(args, userID, points)
	default:
		return []operationRef{}, nil
	}
	rows, err := db.Query(ctx, query+` RETURNING id, COALESCE(topic_id::text, ''), COALESCE(run_id::text, ''), COALESCE(agent_id::text, '')`, args...)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return scanOperationRefs(rows)
}

func scanOperationRefs(rows pgx.Rows) ([]operationRef, error) {
	defer rows.Close()
	out := make([]operationRef, 0)
	for rows.Next() {
		var ref operationRef
		if err := rows.Scan(&ref.ID, &ref.TopicID, &ref.RunID, &ref.AgentID); err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		out = append(out, ref)
	}
	if err := rows.Err(); err != nil {
		return nil, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return out, nil
}

func (s *Service) emitVoided(ctx context.Context, workspaceID string, ops []operationRef, reason string, meta RequestMeta) {
	for _, op := range ops {
		s.emit(ctx, v1.EventEnvelope{
			Type: v1.EventOperationVoided, WorkspaceID: workspaceID,
			Source:    v1.EventSource{Kind: v1.SourceKindSystem, ID: "controlplane"},
			Subject:   v1.Subject{TopicID: op.TopicID, RunID: op.RunID, AgentID: op.AgentID, OperationID: op.ID},
			Causality: v1.Causality{TraceID: traceOr(meta.TraceID, meta.RequestID)},
			Payload:   mustPayload(v1.OperationVoidedPayload{Reason: reason}),
		})
	}
}

func (s *Service) emit(ctx context.Context, envelope v1.EventEnvelope) {
	if s.pub == nil {
		return
	}
	envelope.EventID = uuid.NewString()
	envelope.SchemaVersion = v1.SchemaVersion
	envelope.OccurredAt = s.now().UTC()
	if envelope.Source.Kind == "" || envelope.Source.ID == "" {
		envelope.Source = v1.EventSource{Kind: v1.SourceKindSystem, ID: "controlplane"}
	}
	if envelope.Causality.TraceID == "" {
		envelope.Causality.TraceID = uuid.NewString()
	}
	if _, err := s.pub.Append(ctx, envelope); err != nil {
		// Business state is committed; a failed event write does not roll back. The operation row stays authoritative and clients can re-fetch.
		s.logger().Error("operation_event_failed", "error", err,
			"workspace_id", envelope.WorkspaceID, "type", string(envelope.Type))
	}
}

func (s *Service) logger() *slog.Logger {
	if s.opts.Logger != nil {
		return s.opts.Logger
	}
	return slog.Default()
}

func mustPayload(value any) json.RawMessage {
	payload, err := json.Marshal(value)
	if err != nil {
		return json.RawMessage(`{}`)
	}
	return payload
}

func toPermissionPoints(values []string) []v1.PermissionPoint {
	out := make([]v1.PermissionPoint, 0, len(values))
	for _, value := range values {
		out = append(out, v1.PermissionPoint(value))
	}
	return out
}

func containsPoint(values []string, want v1.PermissionPoint) bool {
	for _, value := range values {
		if value == string(want) {
			return true
		}
	}
	return false
}

// summaryKeyPattern restricts summary keys to stable localization keys.
var summaryKeyPattern = regexp.MustCompile(`^[a-z][a-z0-9_.]{0,119}$`)

// hasControlChars rejects newlines, tabs and other control chars, keeping multiline text out of logs, events and cards.
func hasControlChars(value string) bool {
	for _, r := range value {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

func traceOr(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return uuid.NewString()
}
