package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// Operation is a single elevation request. An approval is valid only for this operation_id + target + params digest.
type Operation struct {
	ID                    string          `json:"id"`
	RunID                 string          `json:"run_id"`
	TopicID               string          `json:"topic_id,omitempty"`
	AgentID               string          `json:"agent_id,omitempty"`
	AttemptID             string          `json:"attempt_id,omitempty"`
	PermissionPoint       string          `json:"permission_point"`
	AppID                 string          `json:"app_id,omitempty"`
	TargetResource        string          `json:"target_resource"`
	ParamsDigest          string          `json:"params_digest"`
	SummaryKey            string          `json:"summary_key"`
	State                 string          `json:"state"`
	RequestedBy           string          `json:"requested_by,omitempty"`
	DecidedBy             string          `json:"decided_by,omitempty"`
	DecidedByRole         string          `json:"decided_by_role,omitempty"`
	DecidedAt             *time.Time      `json:"decided_at,omitempty"`
	RequestedAt           time.Time       `json:"requested_at"`
	ExpiresAt             time.Time       `json:"expires_at"`
	Result                json.RawMessage `json:"result,omitempty"`
	ExternalEvidence      string          `json:"external_evidence,omitempty"`
	Note                  string          `json:"note,omitempty"`
	CanDecide             *bool           `json:"can_decide,omitempty"`
	DecisionBlockedReason string          `json:"decision_blocked_reason,omitempty"`
}

// OperationRequest is a single elevation request from the executor.
// Params is used only to compute the digest, never persisted or emitted.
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
	WorkspaceID  string
	OperationID  string
	ActorID      string
	Role         v1.UserRole
	AppIDs       []string
	Permissions  []v1.PermissionPoint
	Decision     string
	ParamsDigest string
	Note         string
}

// ResultInput is the logical operation result reported by the executor.
type ResultInput struct {
	WorkspaceID string
	OperationID string
	State       string
	Code        string
	Evidence    string
	Note        string
}

// RunVisibility reports whether a user can view a run and its elevation requests.
type RunVisibility interface {
	Visible(ctx context.Context, workspaceID, runID, userID string) (bool, error)
}

// Digest computes the canonical SHA-256 digest of logical operation params.
func Digest(params map[string]any) string {
	if params == nil {
		params = map[string]any{}
	}
	payload := sqlkit.MarshalJSONOr(params, []byte("{}"))
	sum := sha256.Sum256(payload)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// RequestOperation creates or reuses an elevation request when an agent lacks a permission point.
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

	operationID, err := sqlkit.QueryScalar[string](ctx, s.pool, `
		INSERT INTO operation_journal (
			id, workspace_id, run_id, topic_id, agent_id, attempt_id, permission_point, target_resource,
			params_digest, state, requested_at, expires_at, summary_key, app_id, requested_by
		) VALUES ($1,$2,$3::uuid,$4::uuid,$5::uuid,NULLIF($6,'')::uuid,$7,$8,$9,'requested',$10,$11,$12,$13,$14::uuid)
		RETURNING id`,
		uuid.NewString(), in.WorkspaceID, in.RunID, in.TopicID, in.AgentID, in.AttemptID,
		string(in.Point), target, digest, now, expiresAt, summaryKey, in.AppID, in.RequestedBy)
	if err != nil {
		if sqlkit.IsUniqueViolation(err) {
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

// ListOperations returns a run's elevation requests after expiring due entries, attaching read-only eligibility.
func (s *Service) ListOperations(ctx context.Context, workspaceID, runID, viewerID string,
	viewerRole v1.UserRole, viewerPermissions []v1.PermissionPoint, viewerAppIDs []string) ([]Operation, error) {
	if _, err := uuid.Parse(runID); err != nil {
		return nil, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	if err := s.expireDue(ctx, workspaceID, runID); err != nil {
		return nil, err
	}
	items, err := sqlkit.QueryAll(ctx, s.pool, `
		SELECT `+operationColumns+`
		FROM operation_journal
		WHERE workspace_id = $1 AND run_id = $2
		ORDER BY requested_at`,
		func(sc sqlkit.Scanner) (Operation, error) { return scanOperation(sc) }, workspaceID, runID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	requester := ""
	if len(items) > 0 {
		requester = items[0].RequestedBy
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

// VoidRunOperations voids unexecuted requests when a run ends or params change and returns the count.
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
