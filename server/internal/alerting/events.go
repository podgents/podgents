package alerting

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

const maxTriageAlertLimit = 1000

const activeSilencePredicate = `(e.silenced_by_id IS NOT NULL AND EXISTS (
	SELECT 1 FROM alert_silences sl
	WHERE sl.id = e.silenced_by_id AND sl.expired_early_at IS NULL AND sl.starts_at <= $2 AND sl.ends_at > $2
))`

const eventSelectFrom = `
	SELECT e.id::text, e.workspace_id::text, coalesce(e.rule_id::text, ''), e.fingerprint,
	       e.rule_name, e.scope_kind, coalesce(e.scope_id::text, ''), e.target_name,
	       e.severity, e.state, e.metric_name, e.trigger_expr, e.trigger_value, e.threshold, e.operator,
	       e.labels, e.annotations, e.started_at, e.last_eval_at,
	       e.acked_at, coalesce(e.acked_by::text, ''), coalesce(ua.display_name, ''), e.ack_note,
	       e.resolved_at, coalesce(e.resolved_by::text, ''), coalesce(ur.display_name, ''), e.resolve_reason,
	       e.closed_at, coalesce(e.closed_by::text, ''), coalesce(uc.display_name, ''), e.close_note,
	       e.last_notified_at, e.notify_count, coalesce(e.silenced_by_id::text, ''),
	       ` + activeSilencePredicate + `,
	       e.created_at, e.updated_at
	FROM alert_events e
	LEFT JOIN users ua ON ua.id = e.acked_by
	LEFT JOIN users ur ON ur.id = e.resolved_by
	LEFT JOIN users uc ON uc.id = e.closed_by`

// buildEventFilterWhere constructs parameterized SQL predicates for alert event list and count queries.
func buildEventFilterWhere(workspaceID string, now time.Time, filter EventFilter) (*sqlkit.WhereBuilder, error) {
	w := sqlkit.NewWhere(workspaceID, now)
	w.And("e.workspace_id = $1")

	switch status := strings.ToLower(strings.TrimSpace(filter.Status)); status {
	case "", "active":
		w.And("e.state IN ('firing', 'acknowledged')")
	case "history":
		w.And("e.state IN ('resolved', 'closed')")
	case "firing", "acknowledged", "resolved", "closed":
		w.AndEq("e.state", status)
	case "all":
	}
	if sev := strings.TrimSpace(filter.Severity); sev != "" && sev != "all" {
		w.AndEq("e.severity", sev)
	}
	if sk := strings.TrimSpace(filter.ScopeKind); sk != "" && sk != "all" {
		w.AndEq("e.scope_kind", sk)
	}
	if sid := strings.TrimSpace(filter.ScopeID); sid != "" {
		if _, err := uuid.Parse(sid); err != nil {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "scope_id"})
		}
		w.AndEq("e.scope_id", sid)
	}
	if rid := strings.TrimSpace(filter.RuleID); rid != "" {
		if _, err := uuid.Parse(rid); err != nil {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "rule_id"})
		}
		w.AndEq("e.rule_id", rid)
	}
	if len(filter.AllowedAppIDs) > 0 {
		w.And("(e.scope_kind = 'app' AND e.scope_id::text = ANY(?::text[]))", filter.AllowedAppIDs)
	}
	if filter.ExcludeSilenced {
		w.And("NOT " + activeSilencePredicate)
	}
	for _, token := range strings.Fields(filter.Query) {
		p := w.AddArg("%" + token + "%")
		w.And(fmt.Sprintf("(e.rule_name ILIKE %s OR e.target_name ILIKE %s OR e.metric_name ILIKE %s OR e.id::text ILIKE %s)", p, p, p, p))
	}
	return w, nil
}

// ListEvents returns alert events filtered by state, severity, scope, rule, or keyword.
func (s *Service) ListEvents(ctx context.Context, workspaceID string, filter EventFilter) ([]Event, error) {
	w, err := buildEventFilterWhere(workspaceID, s.now(), filter)
	if err != nil {
		return nil, err
	}
	limit := filter.Limit
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	return s.queryEvents(ctx, w, limit)
}

// ListTriageEvents returns unsilenced firing alert events matching filter along with the exact
// post-filter count before applying limit. Passing filter.Limit <= 0 returns only the exact count.
func (s *Service) ListTriageEvents(ctx context.Context, workspaceID string, filter EventFilter) ([]Event, int, error) {
	filter.Status = StateFiring
	filter.ExcludeSilenced = true
	w, err := buildEventFilterWhere(workspaceID, s.now(), filter)
	if err != nil {
		return nil, 0, err
	}

	limit := min(filter.Limit, maxTriageAlertLimit)
	if limit <= 0 {
		total, countErr := s.countEvents(ctx, w)
		return nil, total, countErr
	}

	events, queryErr := s.queryEvents(ctx, w, limit)
	if queryErr != nil {
		return nil, 0, queryErr
	}
	if len(events) < limit {
		return events, len(events), nil
	}
	total, countErr := s.countEvents(ctx, w)
	if countErr != nil {
		return nil, 0, countErr
	}
	return events, total, nil
}

func (s *Service) countEvents(ctx context.Context, w *sqlkit.WhereBuilder) (int, error) {
	total, err := sqlkit.QueryScalar[int](ctx, s.pool, `SELECT COUNT(*)::int FROM alert_events e `+w.Clause(), w.Args()...)
	if err != nil {
		return 0, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return total, nil
}

func (s *Service) queryEvents(ctx context.Context, w *sqlkit.WhereBuilder, limit int) ([]Event, error) {
	baseArgs := w.Args()
	args := make([]any, len(baseArgs)+1)
	copy(args, baseArgs)
	args[len(baseArgs)] = limit

	events, err := sqlkit.QueryAll(ctx, s.pool, eventSelectFrom+`
		`+w.Clause()+`
		ORDER BY CASE e.state WHEN 'firing' THEN 0 WHEN 'acknowledged' THEN 1 WHEN 'resolved' THEN 2 ELSE 3 END,
		         CASE e.severity WHEN 'critical' THEN 0 WHEN 'info' THEN 2 ELSE 1 END,
		         e.started_at DESC,
		         e.id::text ASC
		LIMIT $`+strconv.Itoa(len(args)), scanEvent, args...)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return events, nil
}

// getEvent loads one alert event without querying activity or delivery history.
func (s *Service) getEvent(ctx context.Context, workspaceID, eventID string, now time.Time) (Event, error) {
	ev, err := sqlkit.QueryOneOrNotFound(ctx, s.pool, v1.NewAPIError(v1.ErrNotFound, nil),
		eventSelectFrom+` WHERE e.workspace_id = $1 AND e.id = $3`,
		scanEvent, workspaceID, now, eventID)
	if err != nil {
		return Event{}, mapAPIError(err, v1.ErrUnavailable)
	}
	return ev, nil
}

// GetEventDetail returns one alert event along with its activity timeline and notification deliveries.
func (s *Service) GetEventDetail(ctx context.Context, workspaceID, eventID string) (EventDetail, error) {
	if _, err := uuid.Parse(eventID); err != nil {
		return EventDetail{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "event_id"})
	}
	ev, err := s.getEvent(ctx, workspaceID, eventID, s.now())
	if err != nil {
		return EventDetail{}, err
	}

	activities, aErr := sqlkit.QueryAll(ctx, s.pool, `
		SELECT id::text, event_id::text, action, actor_kind, actor_id, actor_name, message, metadata, created_at
		FROM alert_event_activities
		WHERE workspace_id = $1 AND event_id = $2
		ORDER BY created_at ASC`, func(sc sqlkit.Scanner) (EventActivity, error) {
		var a EventActivity
		var rawMeta []byte
		if err := sc.Scan(&a.ID, &a.EventID, &a.Action, &a.ActorKind, &a.ActorID, &a.ActorName, &a.Message, &rawMeta, &a.CreatedAt); err != nil {
			return EventActivity{}, err
		}
		a.Metadata = sqlkit.UnmarshalJSONOr(rawMeta, map[string]any{})
		a.CreatedAt = a.CreatedAt.UTC()
		return a, nil
	}, workspaceID, eventID)
	if aErr != nil {
		activities = make([]EventActivity, 0)
	}

	deliveries, dErr := sqlkit.QueryAll(ctx, s.pool, `
		SELECT d.id::text, d.event_id::text, coalesce(d.channel_id::text, ''), d.channel_type,
		       coalesce(d.recipient_user_id::text, ''), coalesce(u.display_name, ''), d.status, d.error_message, d.sent_at
		FROM alert_deliveries d
		LEFT JOIN users u ON u.id = d.recipient_user_id
		WHERE d.workspace_id = $1 AND d.event_id = $2
		ORDER BY d.sent_at DESC
		LIMIT 50`, func(sc sqlkit.Scanner) (Delivery, error) {
		var d Delivery
		if err := sc.Scan(&d.ID, &d.EventID, &d.ChannelID, &d.ChannelType, &d.RecipientUserID, &d.RecipientName, &d.Status, &d.ErrorMessage, &d.SentAt); err != nil {
			return Delivery{}, err
		}
		d.SentAt = d.SentAt.UTC()
		return d, nil
	}, workspaceID, eventID)
	if dErr != nil {
		deliveries = make([]Delivery, 0)
	}

	return EventDetail{Event: ev, Activities: activities, Deliveries: deliveries}, nil
}

// TransitionEvent advances an alert event through acknowledge, unacknowledge, resolve, close, or comment actions.
func (s *Service) TransitionEvent(ctx context.Context, workspaceID, eventID, action, note, actorKind, actorID string, meta RequestMeta) (EventDetail, error) {
	if _, err := uuid.Parse(eventID); err != nil {
		return EventDetail{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "event_id"})
	}
	note = truncateRunes(strings.TrimSpace(note), 1000)
	actorUUID := optionalUUID(actorID)
	actorName := s.lookupUserName(ctx, actorID)
	now := s.now()

	err := sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		var currentState, ruleID, fingerprint string
		err := tx.QueryRow(ctx, `
			SELECT state, coalesce(rule_id::text, ''), fingerprint
			FROM alert_events
			WHERE workspace_id = $1 AND id = $2
			FOR UPDATE`, workspaceID, eventID).Scan(&currentState, &ruleID, &fingerprint)
		if err != nil {
			return mapAPIError(sqlkit.MapNotFound(err, v1.NewAPIError(v1.ErrNotFound, nil)), v1.ErrUnavailable)
		}

		var activityAction string
		switch action {
		case "ack":
			if currentState != StateFiring {
				return v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "event_not_firing"})
			}
			_, err = tx.Exec(ctx, `
				UPDATE alert_events
				SET state = 'acknowledged', acked_at = $3, acked_by = $4, ack_note = $5, updated_at = $3
				WHERE workspace_id = $1 AND id = $2`, workspaceID, eventID, now, actorUUID, note)
			activityAction = "acknowledged"
		case "unack":
			if currentState != StateAcknowledged {
				return v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "event_not_acknowledged"})
			}
			_, err = tx.Exec(ctx, `
				UPDATE alert_events
				SET state = 'firing', acked_at = NULL, acked_by = NULL, ack_note = '', updated_at = $3
				WHERE workspace_id = $1 AND id = $2`, workspaceID, eventID, now)
			activityAction = "unacknowledged"
		case "resolve":
			if currentState != StateFiring && currentState != StateAcknowledged {
				return v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "event_already_resolved"})
			}
			reason := note
			if reason == "" {
				reason = "manual"
			}
			_, err = tx.Exec(ctx, `
				UPDATE alert_events
				SET state = 'resolved', resolved_at = $3, resolved_by = $4, resolve_reason = $5, updated_at = $3
				WHERE workspace_id = $1 AND id = $2`, workspaceID, eventID, now, actorUUID, reason)
			if ruleID != "" {
				_, _ = tx.Exec(ctx, `DELETE FROM alert_rule_states WHERE rule_id = $1 AND fingerprint = $2`, ruleID, fingerprint)
			}
			activityAction = "resolved"
		case "close":
			if currentState == StateClosed {
				return v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "event_already_closed"})
			}
			_, err = tx.Exec(ctx, `
				UPDATE alert_events
				SET state = 'closed',
				    resolved_at = coalesce(resolved_at, $3),
				    resolved_by = coalesce(resolved_by, $4),
				    closed_at = $3, closed_by = $4, close_note = $5, updated_at = $3
				WHERE workspace_id = $1 AND id = $2`, workspaceID, eventID, now, actorUUID, note)
			if ruleID != "" {
				_, _ = tx.Exec(ctx, `DELETE FROM alert_rule_states WHERE rule_id = $1 AND fingerprint = $2`, ruleID, fingerprint)
			}
			activityAction = "closed"
		case "comment":
			if note == "" {
				return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "note"})
			}
			activityAction = "commented"
		default:
			return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "action"})
		}
		if err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}

		if _, err = tx.Exec(ctx, `
			INSERT INTO alert_event_activities (workspace_id, event_id, action, actor_kind, actor_id, actor_name, message, created_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
			workspaceID, eventID, activityAction, actorKind, actorID, actorName, note, now); err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		_ = audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: actorKind, ActorID: actorID,
			Action: "alerting.event." + activityAction, TargetKind: "alert_event", TargetID: eventID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
		})
		return nil
	})
	if err != nil {
		return EventDetail{}, mapAPIError(err, v1.ErrInternal)
	}
	return s.GetEventDetail(ctx, workspaceID, eventID)
}

func scanEvent(row sqlkit.Scanner) (Event, error) {
	var e Event
	var rawLabels, rawAnns []byte
	err := row.Scan(
		&e.ID, &e.WorkspaceID, &e.RuleID, &e.Fingerprint,
		&e.RuleName, &e.ScopeKind, &e.ScopeID, &e.TargetName,
		&e.Severity, &e.State, &e.MetricName, &e.TriggerExpr, &e.TriggerValue, &e.Threshold, &e.Operator,
		&rawLabels, &rawAnns, &e.StartedAt, &e.LastEvalAt,
		&e.AckedAt, &e.AckedBy, &e.AckedByName, &e.AckNote,
		&e.ResolvedAt, &e.ResolvedBy, &e.ResolvedByName, &e.ResolveReason,
		&e.ClosedAt, &e.ClosedBy, &e.ClosedByName, &e.CloseNote,
		&e.LastNotifiedAt, &e.NotifyCount, &e.SilencedByID, &e.Silenced,
		&e.CreatedAt, &e.UpdatedAt,
	)
	if err != nil {
		return Event{}, err
	}
	if !e.Silenced {
		e.SilencedByID = ""
	}
	e.Labels = sqlkit.UnmarshalJSONOr(rawLabels, map[string]string{})
	e.Annotations = sqlkit.UnmarshalJSONOr(rawAnns, map[string]string{})
	e.StartedAt = e.StartedAt.UTC()
	e.LastEvalAt = e.LastEvalAt.UTC()
	e.CreatedAt = e.CreatedAt.UTC()
	e.UpdatedAt = e.UpdatedAt.UTC()
	for _, ptr := range []*time.Time{e.AckedAt, e.ResolvedAt, e.ClosedAt, e.LastNotifiedAt} {
		if ptr != nil {
			*ptr = ptr.UTC()
		}
	}
	return e, nil
}
