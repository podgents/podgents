package alerting

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/podgents/podgents/server/internal/sqlkit"
)

func (e *Engine) dispatchEventNotification(ctx context.Context, rule Rule, ev Event, resolved bool, now time.Time, cache *evalWorkspaceCache) {
	recipientRoutes := e.resolveRecipients(ctx, rule, ev)
	if len(recipientRoutes) == 0 {
		return
	}
	channels, err := cache.getChannels(ctx, e.svc, rule.WorkspaceID)
	if err != nil {
		return
	}

	summary := ev.Annotations["summary"]
	if summary == "" {
		summary = rule.Description
	}
	valueText := fmt.Sprintf("%s %s %s", formatVal(ev.TriggerValue), ev.Operator, formatVal(ev.Threshold))
	link := "monitoring/alerts?event=" + ev.ID

	notifiedUsers := map[string]bool{}
	dispatchedAny := false
	var deliveryBatch pgx.Batch

	for _, ch := range channels {
		if !ch.Enabled {
			continue
		}
		provider, ok := e.svc.channels.Get(ch.ChannelType)
		if !ok || !provider.Descriptor().Available {
			continue
		}
		chRecipients := make([]string, 0, len(recipientRoutes))
		for uid, allowedChannels := range recipientRoutes {
			if allowedChannels == nil || allowedChannels[ch.ID] {
				chRecipients = append(chRecipients, uid)
			}
		}
		if len(chRecipients) == 0 {
			continue
		}
		sendCtx, sendCancel := context.WithTimeout(ctx, alertChannelSendTimeout)
		sendErr := provider.Send(sendCtx, ch, DispatchPayload{
			WorkspaceID: rule.WorkspaceID,
			Event:       ev,
			Resolved:    resolved,
			Recipients:  chRecipients,
			Summary:     summary,
			ValueText:   valueText,
			Link:        link,
		})
		sendCancel()

		status, errText := "sent", ""
		if sendErr != nil {
			status = "failed"
			errText = sendErr.Error()
			var partial *PartialDeliveryError
			if errors.As(sendErr, &partial) && partial.Succeeded > 0 {
				dispatchedAny = true
				for _, uid := range chRecipients {
					notifiedUsers[uid] = true
				}
			}
		} else {
			dispatchedAny = true
			for _, uid := range chRecipients {
				notifiedUsers[uid] = true
			}
		}
		for _, uid := range chRecipients {
			deliveryBatch.Queue(`
				INSERT INTO alert_deliveries (workspace_id, event_id, channel_id, channel_type, recipient_user_id, status, error_message, sent_at)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
				rule.WorkspaceID, ev.ID, ch.ID, ch.ChannelType, optionalUUID(uid), status, errText, now)
		}
	}
	if err := sqlkit.ExecBatchBestEffort(ctx, e.pool, &deliveryBatch); err != nil {
		e.logger.Warn("alert_delivery_record_failed", "workspace_id", rule.WorkspaceID, "event_id", ev.ID, "error", err)
	}

	if dispatchedAny && !resolved {
		_, _ = e.pool.Exec(ctx, `
			UPDATE alert_events SET last_notified_at = $3, notify_count = notify_count + 1, updated_at = $3
			WHERE workspace_id = $1 AND id = $2`, rule.WorkspaceID, ev.ID, now)
		_, _ = e.pool.Exec(ctx, `
			INSERT INTO alert_event_activities (workspace_id, event_id, action, actor_kind, message, metadata, created_at)
			VALUES ($1, $2, 'notified', 'system', $3, $4, $5)`,
			rule.WorkspaceID, ev.ID, fmt.Sprintf("%d recipients", len(notifiedUsers)),
			sqlkit.MarshalJSONOr(map[string]any{"recipient_count": len(notifiedUsers)}, []byte("{}")), now)
	}
}

// resolveRecipients collects default recipients (object creator / owner) plus explicit user subscriptions.
// Explicit subscriptions override defaults by specificity (rule > object > scope), allowing default
// responsible users to unsubscribe (enabled=false) or restrict severities and channels.
func (e *Engine) resolveRecipients(ctx context.Context, rule Rule, ev Event) map[string]map[string]bool {
	defaultUsers := map[string]bool{}
	addDefault := func(id string) {
		id = strings.TrimSpace(id)
		if _, err := uuid.Parse(id); err == nil {
			defaultUsers[id] = true
		}
	}

	scopeID := ev.ScopeID
	if scopeID == "" {
		scopeID = rule.ScopeID
	}
	defaultObjOwners, _ := e.svc.objectDefaultRecipients(ctx, rule.WorkspaceID, ev.ScopeKind, scopeID)
	for _, uid := range defaultObjOwners {
		addDefault(uid)
	}
	if !rule.IsBuiltin && rule.CreatedBy != "" {
		addDefault(rule.CreatedBy)
	}
	if len(defaultUsers) == 0 && e.svc.notifier != nil {
		if admins, err := e.svc.notifier.Admins(ctx, rule.WorkspaceID); err == nil {
			for _, a := range admins {
				addDefault(a)
			}
		}
	}

	type subRow struct {
		targetType string
		enabled    bool
		severities []string
		channelIDs []string
	}
	subsByUser, _ := sqlkit.QueryGrouped(ctx, e.pool, `
		SELECT user_id::text, target_type, enabled, severities, coalesce(channel_ids, '{}'::uuid[])::text[]
		FROM alert_subscriptions
		WHERE workspace_id = $1
		  AND (
		      (target_type = 'rule' AND rule_id = $2) OR
		      (target_type = 'object' AND scope_kind = $3 AND scope_id = $4) OR
		      (target_type = 'scope' AND scope_kind = $3)
		  )`, func(sc sqlkit.Scanner) (string, subRow, error) {
		var uid string
		var row subRow
		err := sc.Scan(&uid, &row.targetType, &row.enabled, &row.severities, &row.channelIDs)
		return strings.TrimSpace(uid), row, err
	}, rule.WorkspaceID, optionalUUID(rule.ID), ev.ScopeKind, optionalUUID(scopeID))

	routes := map[string]map[string]bool{}
	for uid := range defaultUsers {
		if _, hasExplicit := subsByUser[uid]; !hasExplicit {
			routes[uid] = nil
		}
	}
	for uid, userSubs := range subsByUser {
		if _, err := uuid.Parse(uid); err != nil {
			continue
		}
		bestPri := 0
		for _, sub := range userSubs {
			if p := subTargetPriority(sub.targetType); p > bestPri {
				bestPri = p
			}
		}
		var allowed map[string]bool
		allowAll := false
		matchedAny := false
		for _, sub := range userSubs {
			if subTargetPriority(sub.targetType) != bestPri || !sub.enabled || !slices.Contains(sub.severities, ev.Severity) {
				continue
			}
			matchedAny = true
			if len(sub.channelIDs) == 0 {
				allowAll = true
				break
			}
			if allowed == nil {
				allowed = map[string]bool{}
			}
			for _, chID := range sub.channelIDs {
				if trimmed := strings.TrimSpace(chID); trimmed != "" {
					allowed[trimmed] = true
				}
			}
		}
		if !matchedAny {
			continue
		}
		if allowAll {
			routes[uid] = nil
		} else if len(allowed) > 0 {
			routes[uid] = allowed
		}
	}
	return routes
}

func subTargetPriority(targetType string) int {
	switch targetType {
	case SubTargetRule:
		return 3
	case SubTargetObject:
		return 2
	case SubTargetScope:
		return 1
	default:
		return 0
	}
}
