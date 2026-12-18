package alerting

import (
	"context"
	"slices"
	"strings"

	"github.com/google/uuid"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// ListSubscriptions returns the current user's alert subscriptions in a workspace.
func (s *Service) ListSubscriptions(ctx context.Context, workspaceID, userID string) ([]Subscription, error) {
	items, err := sqlkit.QueryAll(ctx, s.pool, `
		SELECT sub.id::text, sub.workspace_id::text, sub.user_id::text, sub.target_type,
		       sub.scope_kind, coalesce(sub.scope_id::text, ''), coalesce(sub.rule_id::text, ''),
		       coalesce(r.name, ''), sub.severities, coalesce(sub.channel_ids::text[], ARRAY[]::text[]),
		       sub.enabled, sub.created_at, sub.updated_at
		FROM alert_subscriptions sub
		LEFT JOIN alert_rules r ON r.id = sub.rule_id
		WHERE sub.workspace_id = $1 AND sub.user_id = $2
		ORDER BY sub.target_type ASC, sub.created_at DESC`, func(sc sqlkit.Scanner) (Subscription, error) {
		var item Subscription
		if err := sc.Scan(
			&item.ID, &item.WorkspaceID, &item.UserID, &item.TargetType,
			&item.ScopeKind, &item.ScopeID, &item.RuleID, &item.RuleName,
			&item.Severities, &item.ChannelIDs, &item.Enabled, &item.CreatedAt, &item.UpdatedAt,
		); err != nil {
			return Subscription{}, err
		}
		item.CreatedAt = item.CreatedAt.UTC()
		item.UpdatedAt = item.UpdatedAt.UTC()
		return item, nil
	}, workspaceID, userID)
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

// UpsertSubscription creates or updates one subscription for a user.
func (s *Service) UpsertSubscription(ctx context.Context, workspaceID, userID string, in SubscriptionInput) (Subscription, error) {
	if _, err := uuid.Parse(userID); err != nil {
		return Subscription{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "user_id"})
	}
	targetType := strings.ToLower(strings.TrimSpace(in.TargetType))
	scopeKind := strings.ToLower(strings.TrimSpace(in.ScopeKind))
	var scopeUUID, ruleUUID any

	switch targetType {
	case SubTargetRule:
		if _, err := uuid.Parse(in.RuleID); err != nil {
			return Subscription{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "rule_id"})
		}
		ruleUUID = in.RuleID
		if scopeKind == "" {
			scopeKind, _ = sqlkit.QueryScalar[string](ctx, s.pool,
				`SELECT scope_kind FROM alert_rules WHERE workspace_id = $1 AND id = $2`, workspaceID, in.RuleID)
		}
	case SubTargetObject:
		if !isValidScopeKind(scopeKind) || scopeKind == ScopeSystem {
			return Subscription{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "scope_kind"})
		}
		if _, err := uuid.Parse(in.ScopeID); err != nil {
			return Subscription{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "scope_id"})
		}
		scopeUUID = in.ScopeID
	case SubTargetScope:
		if !isValidScopeKind(scopeKind) {
			return Subscription{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "scope_kind"})
		}
	default:
		return Subscription{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "target_type"})
	}

	sevs := normalizeSeverities(in.Severities)
	chIDs := make([]string, 0, len(in.ChannelIDs))
	for _, cid := range in.ChannelIDs {
		if _, err := uuid.Parse(cid); err == nil {
			chIDs = append(chIDs, cid)
		}
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}

	item, err := sqlkit.QueryOne(ctx, s.pool, `
		INSERT INTO alert_subscriptions (workspace_id, user_id, target_type, scope_kind, scope_id, rule_id, severities, channel_ids, enabled)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8::uuid[], $9)
		ON CONFLICT (
			workspace_id, user_id, target_type, scope_kind,
			coalesce(scope_id, '00000000-0000-0000-0000-000000000000'::uuid),
			coalesce(rule_id, '00000000-0000-0000-0000-000000000000'::uuid)
		)
		DO UPDATE SET severities = EXCLUDED.severities, channel_ids = EXCLUDED.channel_ids, enabled = EXCLUDED.enabled, updated_at = now()
		RETURNING id::text, workspace_id::text, user_id::text, target_type, scope_kind,
		          coalesce(scope_id::text, ''), coalesce(rule_id::text, ''), severities,
		          coalesce(channel_ids::text[], ARRAY[]::text[]), enabled, created_at, updated_at`,
		func(sc sqlkit.Scanner) (Subscription, error) {
			var sub Subscription
			if err := sc.Scan(
				&sub.ID, &sub.WorkspaceID, &sub.UserID, &sub.TargetType, &sub.ScopeKind,
				&sub.ScopeID, &sub.RuleID, &sub.Severities, &sub.ChannelIDs, &sub.Enabled, &sub.CreatedAt, &sub.UpdatedAt,
			); err != nil {
				return Subscription{}, err
			}
			sub.CreatedAt = sub.CreatedAt.UTC()
			sub.UpdatedAt = sub.UpdatedAt.UTC()
			return sub, nil
		}, workspaceID, userID, targetType, scopeKind, scopeUUID, ruleUUID, sevs, chIDs, enabled)
	if err != nil {
		return Subscription{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return item, nil
}

// BatchSubscriptions subscribes or unsubscribes multiple rules, objects, or scope layers for a user.
func (s *Service) BatchSubscriptions(ctx context.Context, workspaceID, userID string, in BatchSubscriptionInput) (int, error) {
	action := strings.ToLower(strings.TrimSpace(in.Action))
	if action == "" {
		action = "subscribe"
	}
	if action != "subscribe" && action != "unsubscribe" {
		return 0, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "action"})
	}
	if len(in.Items) == 0 || len(in.Items) > 200 {
		return 0, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "items"})
	}

	affected := 0
	for _, item := range in.Items {
		if action == "subscribe" {
			if _, err := s.UpsertSubscription(ctx, workspaceID, userID, item); err == nil {
				affected++
			}
			continue
		}
		// Persist an explicit enabled=false opt-out when the user is a default recipient.
		if s.isDefaultRecipientForTarget(ctx, workspaceID, userID, item) {
			disabled := false
			optOut := item
			optOut.Enabled = &disabled
			if _, err := s.UpsertSubscription(ctx, workspaceID, userID, optOut); err == nil {
				affected++
			}
			continue
		}
		switch strings.ToLower(strings.TrimSpace(item.TargetType)) {
		case SubTargetRule:
			if _, err := uuid.Parse(item.RuleID); err == nil {
				tag, _ := s.pool.Exec(ctx, `
					DELETE FROM alert_subscriptions
					WHERE workspace_id = $1 AND user_id = $2 AND target_type = 'rule' AND rule_id = $3`,
					workspaceID, userID, item.RuleID)
				affected += int(tag.RowsAffected())
			}
		case SubTargetObject:
			if isValidScopeKind(item.ScopeKind) && item.ScopeID != "" {
				tag, _ := s.pool.Exec(ctx, `
					DELETE FROM alert_subscriptions
					WHERE workspace_id = $1 AND user_id = $2 AND target_type = 'object' AND scope_kind = $3 AND scope_id = $4`,
					workspaceID, userID, item.ScopeKind, item.ScopeID)
				affected += int(tag.RowsAffected())
			}
		case SubTargetScope:
			if isValidScopeKind(item.ScopeKind) {
				tag, _ := s.pool.Exec(ctx, `
					DELETE FROM alert_subscriptions
					WHERE workspace_id = $1 AND user_id = $2 AND target_type = 'scope' AND scope_kind = $3`,
					workspaceID, userID, item.ScopeKind)
				affected += int(tag.RowsAffected())
			}
		}
	}
	return affected, nil
}

// isDefaultRecipientForTarget reports whether userID receives alerts by default for the given subscription target.
func (s *Service) isDefaultRecipientForTarget(ctx context.Context, workspaceID, userID string, item SubscriptionInput) bool {
	if _, err := uuid.Parse(userID); err != nil {
		return false
	}
	isAdmin := func() bool {
		if s.notifier == nil {
			return false
		}
		admins, err := s.notifier.Admins(ctx, workspaceID)
		return err == nil && slices.Contains(admins, userID)
	}
	isObjectOwner := func(scopeKind, scopeID string) bool {
		ids, found := s.objectDefaultRecipients(ctx, workspaceID, scopeKind, scopeID)
		if !found {
			return false
		}
		if len(ids) == 0 {
			return isAdmin()
		}
		return slices.Contains(ids, userID)
	}

	switch strings.ToLower(strings.TrimSpace(item.TargetType)) {
	case SubTargetRule:
		if _, err := uuid.Parse(item.RuleID); err != nil {
			return false
		}
		var scopeKind, scopeID, createdBy string
		var isBuiltin bool
		if err := s.pool.QueryRow(ctx, `
			SELECT scope_kind, coalesce(scope_id::text, ''), is_builtin, coalesce(created_by::text, '')
			FROM alert_rules WHERE workspace_id = $1 AND id = $2`, workspaceID, item.RuleID).Scan(&scopeKind, &scopeID, &isBuiltin, &createdBy); err != nil {
			return false
		}
		if !isBuiltin && createdBy == userID {
			return true
		}
		if scopeID != "" || scopeKind == ScopeSystem {
			return isObjectOwner(scopeKind, scopeID)
		}
		return isAdmin() || s.ownsAnyObjectInScope(ctx, workspaceID, userID, scopeKind)
	case SubTargetObject:
		return isObjectOwner(strings.ToLower(strings.TrimSpace(item.ScopeKind)), strings.TrimSpace(item.ScopeID))
	case SubTargetScope:
		return isAdmin()
	default:
		return false
	}
}

// ownsAnyObjectInScope reports whether userID owns or created any active resource of scopeKind in the workspace.
func (s *Service) ownsAnyObjectInScope(ctx context.Context, workspaceID, userID, scopeKind string) bool {
	var query string
	switch scopeKind {
	case ScopeMachine:
		query = `SELECT EXISTS(
			SELECT 1 FROM machines m
			WHERE m.workspace_id = $1 AND m.revoked_at IS NULL
			  AND (m.owner_user_id = $2 OR EXISTS (
			      SELECT 1 FROM machine_connect_tokens t
			      WHERE t.workspace_id = m.workspace_id AND t.machine_id = m.id AND t.created_by = $2
			  )))`
	case ScopeCluster:
		query = `SELECT EXISTS(
			SELECT 1 FROM clusters
			WHERE workspace_id = $1 AND detached_at IS NULL AND destroyed_at IS NULL AND created_by = $2)`
	case ScopeEnvironment:
		query = `SELECT EXISTS(
			SELECT 1 FROM environments
			WHERE workspace_id = $1 AND created_by = $2)`
	case ScopeApp:
		query = `SELECT EXISTS(
			SELECT 1 FROM apps
			WHERE workspace_id = $1 AND deleted_at IS NULL AND (owner_id = $2 OR created_by = $2))`
	default:
		return false
	}
	exists, _ := sqlkit.QueryScalar[bool](ctx, s.pool, query, workspaceID, userID)
	return exists
}

// DeleteSubscription removes one subscription belonging to the user.
func (s *Service) DeleteSubscription(ctx context.Context, workspaceID, userID, subID string) error {
	if _, err := uuid.Parse(subID); err != nil {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "subscription_id"})
	}
	tag, err := s.pool.Exec(ctx, `
		DELETE FROM alert_subscriptions WHERE workspace_id = $1 AND user_id = $2 AND id = $3`,
		workspaceID, userID, subID)
	if err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if tag.RowsAffected() == 0 {
		return v1.NewAPIError(v1.ErrNotFound, nil)
	}
	return nil
}
