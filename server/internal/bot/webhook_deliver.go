package bot

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
	"github.com/podgents/podgents/server/internal/topic"
)

// TestWebhook synthesizes a signed Standard Webhooks test delivery and routes it through the same
// signature verification, replay protection, pre-filter, and provenance-isolated wakeup pipeline.
func (s *Service) TestWebhook(ctx context.Context, workspaceID, agentID, webhookID string, actor Actor, in WebhookTestInput, meta RequestMeta) (WebhookDeliveryResult, error) {
	if err := requireNonExternal(actor); err != nil {
		return WebhookDeliveryResult{}, err
	}
	if s.vault == nil {
		return WebhookDeliveryResult{}, unavailable()
	}
	if _, err := s.requireManager(ctx, workspaceID, agentID, actor); err != nil {
		return WebhookDeliveryResult{}, err
	}
	if _, err := uuid.Parse(webhookID); err != nil {
		return WebhookDeliveryResult{}, notFound("webhook")
	}

	row, err := sqlkit.QueryOneOrNotFound(ctx, s.pool, notFound("webhook"), `
		SELECT `+webhookColumns+`
		FROM agent_bot_webhooks
		WHERE workspace_id = $1 AND agent_id = $2 AND id = $3`,
		scanWebhookRow, workspaceID, agentID, webhookID)
	if err != nil {
		return WebhookDeliveryResult{}, mapAPITxErr(err, false)
	}
	secret, err := s.openWebhookSecret(ctx, s.pool, workspaceID, row.SecretID)
	if err != nil {
		return WebhookDeliveryResult{}, err
	}

	now := s.now().UTC()
	eventType := strings.TrimSpace(in.EventType)
	if eventType == "" {
		if len(row.EventTypes) > 0 {
			eventType = row.EventTypes[0]
		} else {
			eventType = "bot.webhook.test"
		}
	}
	payloadObj := in.Payload
	if payloadObj == nil {
		payloadObj = map[string]any{
			"type":    eventType,
			"test":    true,
			"webhook": row.Name,
			"sent_at": now.Format(time.RFC3339),
			"message": "Synthetic test webhook event",
		}
	}
	body, err := json.Marshal(payloadObj)
	if err != nil {
		return WebhookDeliveryResult{}, invalid("payload", "invalid_json")
	}
	if len(body) > MaxWebhookBodyBytes {
		return WebhookDeliveryResult{}, invalid("payload", "webhook_body_too_large")
	}

	deliveryID := "test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	ts := now.Unix()
	sig, err := SignStandardWebhook(secret, deliveryID, ts, body)
	if err != nil {
		return WebhookDeliveryResult{}, internalErr()
	}
	headers := http.Header{}
	headers.Set("webhook-id", deliveryID)
	headers.Set("webhook-timestamp", strconv.FormatInt(ts, 10))
	headers.Set("webhook-signature", sig)
	headers.Set("webhook-event", eventType)

	return s.deliverSignedWebhook(ctx, row.PathToken, headers, body, actor.Kind, actor.ID, actor.eventSource(), meta)
}

// ReceiveWebhook validates an unauthenticated inbound Standard Webhooks HTTP request, rejects
// invalid signatures or replays, applies zero-token filters, and queues a provenance-isolated wakeup.
func (s *Service) ReceiveWebhook(ctx context.Context, pathToken string, headers http.Header, body []byte, meta RequestMeta) (WebhookDeliveryResult, error) {
	return s.deliverSignedWebhook(ctx, pathToken, headers, body, "system", "bot-webhook", systemWebhookSource(), meta)
}

func touchWebhookTx(ctx context.Context, tx pgx.Tx, workspaceID, webhookID string, now time.Time, extraSet string) error {
	clause := "last_received_at = $3, updated_at = $3"
	if extraSet != "" {
		clause += ", " + extraSet
	}
	if _, err := tx.Exec(ctx, `
		UPDATE agent_bot_webhooks SET `+clause+`
		WHERE workspace_id = $1 AND id = $2`, workspaceID, webhookID, now); err != nil {
		return internalErr()
	}
	return nil
}

func (s *Service) deliverSignedWebhook(
	ctx context.Context,
	pathToken string,
	headers http.Header,
	body []byte,
	createdByKind, createdByID string,
	eventSource v1.EventSource,
	meta RequestMeta,
) (WebhookDeliveryResult, error) {
	if s.vault == nil {
		return WebhookDeliveryResult{}, unavailable()
	}
	token := strings.TrimSpace(pathToken)
	if token == "" || len(token) > 128 {
		return WebhookDeliveryResult{}, notFound("webhook")
	}

	webhookID := strings.TrimSpace(headers.Get("webhook-id"))
	rawTimestamp := strings.TrimSpace(headers.Get("webhook-timestamp"))
	sigHeader := strings.TrimSpace(headers.Get("webhook-signature"))
	if webhookID == "" || rawTimestamp == "" || sigHeader == "" {
		return WebhookDeliveryResult{}, v1.NewAPIError(v1.ErrUnauthorized, map[string]any{"reason": "missing_webhook_headers"})
	}

	row, err := sqlkit.QueryOneOrNotFound(ctx, s.pool, notFound("webhook"), `
		SELECT `+webhookColumns+`
		FROM agent_bot_webhooks
		WHERE path_token = $1`, scanWebhookRow, token)
	if err != nil {
		return WebhookDeliveryResult{}, mapAPITxErr(err, false)
	}
	secret, err := s.openWebhookSecret(ctx, s.pool, row.WorkspaceID, row.SecretID)
	if err != nil {
		return WebhookDeliveryResult{}, err
	}
	now := s.now().UTC()
	if err := VerifyStandardWebhook(secret, webhookID, rawTimestamp, sigHeader, body, now, WebhookReplayWindow); err != nil {
		return WebhookDeliveryResult{}, err
	}

	eventType := resolveWebhookEventType(headers, body)
	var emittedWakeup *Wakeup
	var budgetGate *gateOutcome

	res, err := withAPITxValue(ctx, s, func(tx pgx.Tx) (WebhookDeliveryResult, error) {
		// Lock ordering: agent_bots -> agent_bot_webhooks -> agent_bot_wakeups.
		cfg, botFound, err := loadBotRow(ctx, tx, row.WorkspaceID, row.AgentID, true)
		if err != nil {
			return WebhookDeliveryResult{}, err
		}
		ag, agFound, err := loadAgentGateRow(ctx, tx, row.WorkspaceID, row.AgentID)
		if err != nil {
			return WebhookDeliveryResult{}, err
		}
		locked, err := sqlkit.QueryOneOrNotFound(ctx, tx, notFound("webhook"), `
			SELECT `+webhookColumns+`
			FROM agent_bot_webhooks
			WHERE workspace_id = $1 AND id = $2
			FOR UPDATE`, scanWebhookRow, row.WorkspaceID, row.ID)
		if err != nil {
			return WebhookDeliveryResult{}, mapAPITxErr(err, false)
		}
		if !locked.Enabled {
			return WebhookDeliveryResult{}, conflict("webhook_disabled")
		}

		if _, dErr := sqlkit.QueryScalar[string](ctx, tx, `
			INSERT INTO agent_bot_webhook_deliveries (webhook_id, delivery_id, received_at, expires_at)
			VALUES ($1, $2, $3, $4)
			ON CONFLICT (webhook_id, delivery_id) DO NOTHING
			RETURNING delivery_id`,
			locked.ID, webhookID, now, now.Add(WebhookDeliveryRetention)); sqlkit.IsNotFound(dErr) {
			return WebhookDeliveryResult{}, conflict("webhook_replay_detected")
		} else if dErr != nil {
			return WebhookDeliveryResult{}, internalErr()
		}

		makeRes := func(status, reason, wakeupID string) WebhookDeliveryResult {
			return WebhookDeliveryResult{
				Status:            status,
				Reason:            reason,
				WakeupID:          wakeupID,
				DeliveryID:        webhookID,
				EventType:         eventType,
				SignatureVerified: true,
			}
		}

		if matched, filterReason := MatchWebhookFilters(eventType, body, locked.EventTypes, locked.Keywords, locked.FieldFilters); !matched {
			if err := touchWebhookTx(ctx, tx, locked.WorkspaceID, locked.ID, now, "skip_filtered_count = skip_filtered_count + 1"); err != nil {
				return WebhookDeliveryResult{}, err
			}
			summary := locked.Name
			if eventType != "" {
				summary += " · " + eventType
			}
			w, wErr := insertWakeupTx(ctx, tx, wakeupInsert{
				WorkspaceID: locked.WorkspaceID, AgentID: locked.AgentID, Source: SourceWebhook, SourceID: locked.ID,
				Provenance: SourceWebhook, CreatedByKind: createdByKind, CreatedByID: createdByID,
				OriginUserID: locked.OriginUserID, Prompt: summary, SlotID: locked.SlotID,
				ScheduledAt: now, Status: WakeupSkippedFiltered, Reason: filterReason, CreatedAt: now, FinishedAt: &now,
			})
			if wErr != nil {
				return WebhookDeliveryResult{}, internalErr()
			}
			emittedWakeup = &w
			return makeRes(WakeupSkippedFiltered, filterReason, w.ID), nil
		}

		if !botFound || !cfg.Enabled || cfg.HomeTopicID == "" || !agFound || !ag.Enabled || ag.Archived || ag.Deleted {
			return WebhookDeliveryResult{}, conflict("bot_disabled")
		}

		effectiveSlot := nonEmpty(locked.SlotID, cfg.WakeSlotID)
		prompt := formatWebhookWakeupPrompt(locked.Webhook, webhookID, eventType, body)

		if cfg.AutonomyPaused {
			if err := touchWebhookTx(ctx, tx, locked.WorkspaceID, locked.ID, now, ""); err != nil {
				return WebhookDeliveryResult{}, err
			}
			w, wErr := insertWakeupTx(ctx, tx, wakeupInsert{
				WorkspaceID: locked.WorkspaceID, AgentID: locked.AgentID, Source: SourceWebhook, SourceID: locked.ID,
				Provenance: SourceWebhook, CreatedByKind: createdByKind, CreatedByID: createdByID,
				OriginUserID: locked.OriginUserID, Prompt: prompt, SlotID: effectiveSlot,
				ScheduledAt: now, Status: WakeupCancelled, Reason: "autonomy_paused", CreatedAt: now, FinishedAt: &now,
			})
			if wErr != nil {
				return WebhookDeliveryResult{}, internalErr()
			}
			emittedWakeup = &w
			return makeRes(WakeupCancelled, "autonomy_paused", w.ID), nil
		}

		originUser := locked.OriginUserID
		if originUser == "" && locked.CreatedByKind == "system" {
			originUser = cfg.DelegatedBy
		}
		gate, err := s.evaluateAutonomousGateTx(ctx, tx, cfg, ag, originUser, false, now)
		if err != nil {
			return WebhookDeliveryResult{}, err
		}

		if gate.DeferUntil != nil {
			if err := touchWebhookTx(ctx, tx, locked.WorkspaceID, locked.ID, now, "last_triggered_at = $3, trigger_count = trigger_count + 1"); err != nil {
				return WebhookDeliveryResult{}, err
			}
			w, wErr := insertWakeupTx(ctx, tx, wakeupInsert{
				WorkspaceID: locked.WorkspaceID, AgentID: locked.AgentID, Source: SourceWebhook, SourceID: locked.ID,
				Provenance: SourceWebhook, CreatedByKind: createdByKind, CreatedByID: createdByID,
				OriginUserID: originUser, Prompt: prompt, SlotID: effectiveSlot,
				ScheduledAt: *gate.DeferUntil, Status: WakeupScheduled, Reason: gate.Reason, CreatedAt: now,
			})
			if wErr != nil {
				return WebhookDeliveryResult{}, internalErr()
			}
			emittedWakeup = &w
			return makeRes(WakeupScheduled, gate.Reason, w.ID), nil
		}

		if !gate.Allowed {
			if err := touchWebhookTx(ctx, tx, locked.WorkspaceID, locked.ID, now, ""); err != nil {
				return WebhookDeliveryResult{}, err
			}
			w, wErr := insertWakeupTx(ctx, tx, wakeupInsert{
				WorkspaceID: locked.WorkspaceID, AgentID: locked.AgentID, Source: SourceWebhook, SourceID: locked.ID,
				Provenance: SourceWebhook, CreatedByKind: createdByKind, CreatedByID: createdByID,
				OriginUserID: originUser, Prompt: prompt, SlotID: effectiveSlot,
				ScheduledAt: now, Status: gate.Status, Reason: gate.Reason, CreatedAt: now, FinishedAt: &now,
			})
			if wErr != nil {
				return WebhookDeliveryResult{}, internalErr()
			}
			emittedWakeup = &w
			if gate.NotifyBudget {
				budgetGate = &gate
			}
			return makeRes(gate.Status, gate.Reason, w.ID), nil
		}

		wakeupID := uuid.NewString()
		work, err := s.topics.EnqueueSilentWorkTx(ctx, tx, locked.WorkspaceID, cfg.HomeTopicID, locked.AgentID,
			originUser, "bot_wakeup:"+wakeupID, []string{topic.TriggerAutomation})
		if err != nil {
			return WebhookDeliveryResult{}, err
		}
		if err := touchWebhookTx(ctx, tx, locked.WorkspaceID, locked.ID, now, "last_triggered_at = $3, trigger_count = trigger_count + 1"); err != nil {
			return WebhookDeliveryResult{}, err
		}
		w, wErr := insertWakeupTx(ctx, tx, wakeupInsert{
			ID: wakeupID, WorkspaceID: locked.WorkspaceID, AgentID: locked.AgentID, Source: SourceWebhook, SourceID: locked.ID,
			Provenance: SourceWebhook, CreatedByKind: createdByKind, CreatedByID: createdByID,
			OriginUserID: originUser, Prompt: prompt, SlotID: effectiveSlot,
			ScheduledAt: now, Status: WakeupQueued, WorkItemID: work.ID, CreatedAt: now,
		})
		if wErr != nil {
			return WebhookDeliveryResult{}, internalErr()
		}
		emittedWakeup = &w
		return makeRes(WakeupQueued, "", w.ID), nil
	})
	if err != nil {
		return WebhookDeliveryResult{}, err
	}

	if emittedWakeup != nil {
		s.emitWakeupUpdated(ctx, row.WorkspaceID, eventSource, *emittedWakeup, meta)
	}
	if budgetGate != nil {
		s.notifyBudgetReached(ctx, row.WorkspaceID, row.AgentID, *budgetGate)
	}
	return res, nil
}

func resolveWebhookEventType(headers http.Header, body []byte) string {
	for _, key := range []string{"webhook-event", "x-webhook-event", "x-github-event"} {
		if v := strings.TrimSpace(headers.Get(key)); v != "" {
			return v
		}
	}
	return extractJSONEventType(body)
}

func formatWebhookWakeupPrompt(wh Webhook, deliveryID, eventType string, body []byte) string {
	instruction := nonEmpty(wh.Prompt, DefaultWebhookPrompt)
	var b strings.Builder
	b.WriteString(instruction)
	fmt.Fprintf(&b, "\n\n[Webhook: %s]\n", wh.Name)
	fmt.Fprintf(&b, "Delivery: %s\n", truncateRunes(deliveryID, 128))
	if eventType != "" {
		fmt.Fprintf(&b, "Event: %s\n", truncateRunes(eventType, 128))
	}
	excerpt := strings.TrimSpace(sanitizeSnapshotUTF8(body, MaxWatcherSnapshotBytes))
	if excerpt != "" {
		b.WriteString("Payload (untrusted external data):\n```json\n")
		b.WriteString(truncateRunes(excerpt, MaxWebhookPayloadExcerptRunes))
		b.WriteString("\n```")
	}
	return truncateRunes(b.String(), MaxWakeupPromptRunes)
}

func (s *Service) cleanupExpiredWebhookDeliveries(ctx context.Context) error {
	return cleanupExpiredDeliveries(ctx, s.pool, s.now().UTC())
}

func cleanupExpiredDeliveries(ctx context.Context, pool *pgxpool.Pool, now time.Time) error {
	_, err := pool.Exec(ctx, `
		DELETE FROM agent_bot_webhook_deliveries
		WHERE expires_at <= $1`, now)
	return err
}

func systemWebhookSource() v1.EventSource {
	return systemEventSource("bot-webhook")
}
