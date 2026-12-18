package agent

import (
	"context"
	"encoding/json"
	"log/slog"
	"regexp"
	"strings"

	"github.com/google/uuid"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

const operationColumns = `
	id, coalesce(run_id::text, ''), coalesce(topic_id::text, ''), coalesce(agent_id::text, ''),
	coalesce(attempt_id::text, ''), permission_point, app_id, target_resource, params_digest,
	summary_key, state, coalesce(requested_by::text, ''), coalesce(decided_by::text, ''),
	coalesce(decided_by_role, ''), decided_at, requested_at, expires_at, result,
	coalesce(external_evidence, ''), note`

func scanOperation(row sqlkit.Scanner, extra ...any) (Operation, error) {
	var op Operation
	var result []byte
	dest := make([]any, 0, 20+len(extra))
	dest = append(dest, &op.ID, &op.RunID, &op.TopicID, &op.AgentID, &op.AttemptID, &op.PermissionPoint,
		&op.AppID, &op.TargetResource, &op.ParamsDigest, &op.SummaryKey, &op.State, &op.RequestedBy,
		&op.DecidedBy, &op.DecidedByRole, &op.DecidedAt, &op.RequestedAt, &op.ExpiresAt,
		&result, &op.ExternalEvidence, &op.Note)
	dest = append(dest, extra...)
	if err := row.Scan(dest...); err != nil {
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

func (s *Service) loadOperation(ctx context.Context, workspaceID, operationID string) (Operation, error) {
	if _, err := uuid.Parse(operationID); err != nil {
		return Operation{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	op, err := scanOperation(s.pool.QueryRow(ctx, `
		SELECT `+operationColumns+` FROM operation_journal
		WHERE workspace_id = $1 AND id = $2`, workspaceID, operationID))
	if err != nil {
		if sqlkit.IsNotFound(err) {
			return Operation{}, v1.NewAPIError(v1.ErrNotFound, nil)
		}
		return Operation{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return op, nil
}

func (s *Service) findOperation(ctx context.Context, db sqlkit.Querier, workspaceID, runID string,
	point v1.PermissionPoint, target, digest string) (*Operation, error) {
	op, err := scanOperation(db.QueryRow(ctx, `
		SELECT `+operationColumns+` FROM operation_journal
		WHERE workspace_id = $1 AND run_id = $2 AND permission_point = $3
		  AND target_resource = $4 AND params_digest = $5
		ORDER BY requested_at DESC LIMIT 1`,
		workspaceID, runID, string(point), target, digest))
	if err != nil {
		if sqlkit.IsNotFound(err) {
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

type operationRef struct {
	ID      string
	TopicID string
	RunID   string
	AgentID string
}

func scanOperationRef(sc sqlkit.Scanner) (operationRef, error) {
	var ref operationRef
	err := sc.Scan(&ref.ID, &ref.TopicID, &ref.RunID, &ref.AgentID)
	return ref, err
}

// expireDue marks due requests still in requested state for a run as expired and emits events.
func (s *Service) expireDue(ctx context.Context, workspaceID, runID string) error {
	ops, err := sqlkit.QueryAll(ctx, s.pool, `
		UPDATE operation_journal SET state = 'expired'
		WHERE workspace_id = $1 AND run_id = $2 AND state = 'requested' AND expires_at <= now()
		RETURNING id, COALESCE(topic_id::text, ''), COALESCE(run_id::text, ''), COALESCE(agent_id::text, '')`,
		scanOperationRef, workspaceID, runID)
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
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
	op, err := scanOperation(s.pool.QueryRow(ctx, `
		UPDATE operation_journal SET state = 'expired'
		WHERE workspace_id = $1 AND id = $2 AND state = 'requested'
		RETURNING `+operationColumns, workspaceID, operationID))
	if err != nil {
		if sqlkit.IsNotFound(err) {
			return s.loadOperation(ctx, workspaceID, operationID)
		}
		return Operation{}, v1.NewAPIError(v1.ErrInternal, nil)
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

// voidRunOperations voids unexecuted elevation requests belonging to a run.
func voidRunOperations(ctx context.Context, db sqlkit.Querier, workspaceID, runID string) ([]operationRef, error) {
	ops, err := sqlkit.QueryAll(ctx, db, `
		UPDATE operation_journal SET state = 'voided'
		WHERE workspace_id = $1 AND run_id = $2 AND state IN ('requested', 'approved', 'unknown')
		RETURNING id, COALESCE(topic_id::text, ''), COALESCE(run_id::text, ''), COALESCE(agent_id::text, '')`,
		scanOperationRef, workspaceID, runID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return ops, nil
}

// voidRevokedOperations voids invalid pending requests inside a config-save or grant-update transaction.
func voidRevokedOperations(ctx context.Context, db sqlkit.Querier, workspaceID, agentID, userID string,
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
	ops, err := sqlkit.QueryAll(ctx, db,
		query+` RETURNING id, COALESCE(topic_id::text, ''), COALESCE(run_id::text, ''), COALESCE(agent_id::text, '')`,
		scanOperationRef, args...)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return ops, nil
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
	return json.RawMessage(sqlkit.MarshalJSONOr(value, []byte("{}")))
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

// hasControlChars rejects newlines, tabs, and other ASCII control characters.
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
