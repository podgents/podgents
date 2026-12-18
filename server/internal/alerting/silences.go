package alerting

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// ListSilences returns workspace silences ordered with active ones first.
func (s *Service) ListSilences(ctx context.Context, workspaceID string, activeOnly bool) ([]Silence, error) {
	now := s.now()
	cond := "sl.workspace_id = $1"
	if activeOnly {
		cond += " AND sl.expired_early_at IS NULL AND sl.starts_at <= $2 AND sl.ends_at > $2"
	}
	items, err := sqlkit.QueryAll(ctx, s.pool, `
		SELECT sl.id::text, sl.workspace_id::text, sl.name, sl.comment,
		       sl.scope_kind, coalesce(sl.scope_id::text, ''), coalesce(sl.rule_id::text, ''),
		       coalesce(r.name, ''), sl.severity, sl.matchers, sl.starts_at, sl.ends_at,
		       sl.expired_early_at, coalesce(sl.created_by::text, ''), coalesce(u.display_name, ''), sl.created_at
		FROM alert_silences sl
		LEFT JOIN alert_rules r ON r.id = sl.rule_id
		LEFT JOIN users u ON u.id = sl.created_by
		WHERE `+cond+`
		ORDER BY (sl.expired_early_at IS NULL AND sl.starts_at <= $2 AND sl.ends_at > $2) DESC, sl.created_at DESC
		LIMIT 200`, func(sc sqlkit.Scanner) (Silence, error) {
		var item Silence
		var rawMatchers []byte
		if err := sc.Scan(
			&item.ID, &item.WorkspaceID, &item.Name, &item.Comment,
			&item.ScopeKind, &item.ScopeID, &item.RuleID, &item.RuleName,
			&item.Severity, &rawMatchers, &item.StartsAt, &item.EndsAt,
			&item.ExpiredEarlyAt, &item.CreatedBy, &item.CreatedByName, &item.CreatedAt,
		); err != nil {
			return Silence{}, err
		}
		item.Matchers = sqlkit.UnmarshalJSONOr(rawMatchers, []LabelMatcher{})
		item.StartsAt = item.StartsAt.UTC()
		item.EndsAt = item.EndsAt.UTC()
		item.CreatedAt = item.CreatedAt.UTC()
		if item.ExpiredEarlyAt != nil {
			u := item.ExpiredEarlyAt.UTC()
			item.ExpiredEarlyAt = &u
		}
		item.Status = silenceStatus(item, now)
		return item, nil
	}, workspaceID, now)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}

	targetNames := s.loadTargetNames(ctx, workspaceID)
	for i := range items {
		if items[i].ScopeKind != "" && items[i].ScopeID != "" {
			items[i].TargetName = targetNames[items[i].ScopeKind+":"+items[i].ScopeID]
		}
	}
	return items, nil
}

// listActiveSilencesRaw loads active silences for evaluation without extra target name joins.
func (s *Service) listActiveSilencesRaw(ctx context.Context, workspaceID string, now time.Time) ([]Silence, error) {
	return sqlkit.QueryAll(ctx, s.pool, `
		SELECT id::text, workspace_id::text, scope_kind, coalesce(scope_id::text, ''), coalesce(rule_id::text, ''),
		       severity, matchers, starts_at, ends_at, expired_early_at
		FROM alert_silences
		WHERE workspace_id = $1 AND expired_early_at IS NULL AND starts_at <= $2 AND ends_at > $2`,
		func(sc sqlkit.Scanner) (Silence, error) {
			var item Silence
			var rawMatchers []byte
			if err := sc.Scan(
				&item.ID, &item.WorkspaceID, &item.ScopeKind, &item.ScopeID, &item.RuleID,
				&item.Severity, &rawMatchers, &item.StartsAt, &item.EndsAt, &item.ExpiredEarlyAt,
			); err != nil {
				return Silence{}, err
			}
			item.Matchers = sqlkit.UnmarshalJSONOr(rawMatchers, []LabelMatcher{})
			item.StartsAt = item.StartsAt.UTC()
			item.EndsAt = item.EndsAt.UTC()
			return item, nil
		}, workspaceID, now)
}

// CreateSilence persists a temporary mute window and links any currently matching active alerts.
func (s *Service) CreateSilence(ctx context.Context, workspaceID, actorKind, actorID string, in SilenceInput, meta RequestMeta) (Silence, error) {
	now := s.now()
	// When created directly from an alert event, inherit scope/rule/target from that event.
	if evID := strings.TrimSpace(in.EventID); evID != "" {
		if _, parseErr := uuid.Parse(evID); parseErr == nil {
			if ev, err := s.getEvent(ctx, workspaceID, evID, now); err == nil {
				if in.ScopeKind == "" {
					in.ScopeKind = ev.ScopeKind
				}
				if in.ScopeID == "" {
					in.ScopeID = ev.ScopeID
				}
				if in.RuleID == "" {
					in.RuleID = ev.RuleID
				}
				if strings.TrimSpace(in.Name) == "" {
					in.Name = ev.RuleName
					if ev.TargetName != "" {
						in.Name += " · " + ev.TargetName
					}
				}
			}
		}
	}

	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = "临时屏蔽"
	}
	name = truncateRunes(name, 120)
	comment := truncateRunes(strings.TrimSpace(in.Comment), 500)
	scopeKind := strings.TrimSpace(in.ScopeKind)
	if scopeKind != "" && !isValidScopeKind(scopeKind) {
		return Silence{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "scope_kind"})
	}
	var scopeUUID any
	if sid := strings.TrimSpace(in.ScopeID); sid != "" {
		if _, err := uuid.Parse(sid); err != nil {
			return Silence{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "scope_id"})
		}
		scopeUUID = sid
	}
	var ruleUUID any
	if rid := strings.TrimSpace(in.RuleID); rid != "" {
		if _, err := uuid.Parse(rid); err != nil {
			return Silence{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "rule_id"})
		}
		ruleUUID = rid
	}
	severity := strings.TrimSpace(in.Severity)
	if severity != "" && !isValidSeverity(severity) {
		return Silence{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "severity"})
	}

	startsAt := now
	if in.StartsAt != nil && !in.StartsAt.IsZero() {
		startsAt = in.StartsAt.UTC()
	}
	var endsAt time.Time
	if in.EndsAt != nil && !in.EndsAt.IsZero() {
		endsAt = in.EndsAt.UTC()
	} else {
		mins := sqlkit.ClampLimit(in.DurationMinutes, 60, 43200)
		endsAt = startsAt.Add(time.Duration(mins) * time.Minute)
	}
	if !endsAt.After(startsAt) || !endsAt.After(now) {
		return Silence{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "ends_at"})
	}
	matchersJSON := sqlkit.MarshalJSONOr(sanitizeMatchers(in.Matchers), []byte("[]"))

	created, err := sqlkit.WithTxValue(ctx, s.pool, func(tx pgx.Tx) (Silence, error) {
		var sl Silence
		var rawM []byte
		err := tx.QueryRow(ctx, `
			INSERT INTO alert_silences (
				workspace_id, name, comment, scope_kind, scope_id, rule_id, severity, matchers, starts_at, ends_at, created_by
			) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
			RETURNING id::text, workspace_id::text, name, comment, scope_kind, coalesce(scope_id::text, ''),
			          coalesce(rule_id::text, ''), severity, matchers, starts_at, ends_at, created_at`,
			workspaceID, name, comment, scopeKind, scopeUUID, ruleUUID, severity, matchersJSON, startsAt, endsAt, optionalUUID(actorID)).Scan(
			&sl.ID, &sl.WorkspaceID, &sl.Name, &sl.Comment, &sl.ScopeKind,
			&sl.ScopeID, &sl.RuleID, &sl.Severity, &rawM, &sl.StartsAt, &sl.EndsAt, &sl.CreatedAt)
		if err != nil {
			return Silence{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		sl.Matchers = sqlkit.UnmarshalJSONOr(rawM, []LabelMatcher{})
		sl.StartsAt = sl.StartsAt.UTC()
		sl.EndsAt = sl.EndsAt.UTC()
		sl.CreatedAt = sl.CreatedAt.UTC()
		sl.Status = silenceStatus(sl, now)

		// Only attach the silence to active events when the silence window is active at creation time.
		if evID := strings.TrimSpace(in.EventID); evID != "" && sl.Status == "active" {
			actorName := s.lookupUserName(ctx, actorID)
			tag, _ := tx.Exec(ctx, `
				UPDATE alert_events
				SET silenced_by_id = $3, updated_at = $4
				WHERE workspace_id = $1 AND id = $2 AND state IN ('firing', 'acknowledged')`,
				workspaceID, evID, sl.ID, now)
			if tag.RowsAffected() > 0 {
				_, _ = tx.Exec(ctx, `
					INSERT INTO alert_event_activities (workspace_id, event_id, action, actor_kind, actor_id, actor_name, message, created_at)
					VALUES ($1, $2, 'silenced', $3, $4, $5, $6, $7)`,
					workspaceID, evID, actorKind, strings.TrimSpace(actorID), actorName, comment, now)
			}
		}
		_ = audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: actorKind, ActorID: actorID,
			Action: "alerting.silence.create", TargetKind: "alert_silence", TargetID: sl.ID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
		})
		return sl, nil
	})
	return created, mapAPIError(err, v1.ErrInternal)
}

// ExpireSilence immediately ends an active silence.
func (s *Service) ExpireSilence(ctx context.Context, workspaceID, silenceID, actorKind, actorID string, meta RequestMeta) error {
	if _, err := uuid.Parse(silenceID); err != nil {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "silence_id"})
	}
	now := s.now()
	return mapAPIError(sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			UPDATE alert_silences SET expired_early_at = coalesce(expired_early_at, $3), updated_at = $3
			WHERE workspace_id = $1 AND id = $2`, workspaceID, silenceID, now)
		if err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		if tag.RowsAffected() == 0 {
			return v1.NewAPIError(v1.ErrNotFound, nil)
		}
		_ = audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: actorKind, ActorID: actorID,
			Action: "alerting.silence.expire", TargetKind: "alert_silence", TargetID: silenceID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
		})
		return nil
	}), v1.ErrInternal)
}

func silenceStatus(sl Silence, now time.Time) string {
	if sl.ExpiredEarlyAt != nil || !now.Before(sl.EndsAt) {
		return "expired"
	}
	if now.Before(sl.StartsAt) {
		return "pending"
	}
	return "active"
}
