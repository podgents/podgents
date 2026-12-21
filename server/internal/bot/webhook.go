package bot

import (
	"context"
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/podgents/podgents/server/internal/sqlkit"
)

const webhookColumns = `
	id::text, workspace_id::text, agent_id::text, name, path_token, secret_id::text,
	secret_version, event_types, keywords, field_filters, prompt, slot_id, enabled,
	last_received_at, last_triggered_at, skip_filtered_count, trigger_count,
	created_by_kind, created_by_id, coalesce(origin_user_id::text, ''),
	version, created_at, updated_at`

type webhookRow struct {
	Webhook
	PathToken string
	SecretID  string
}

func scanWebhookRow(row sqlkit.Scanner) (webhookRow, error) {
	var r webhookRow
	var fieldsRaw []byte
	err := row.Scan(
		&r.ID, &r.WorkspaceID, &r.AgentID, &r.Name, &r.PathToken, &r.SecretID,
		&r.SecretVersion, &r.EventTypes, &r.Keywords, &fieldsRaw, &r.Prompt, &r.SlotID, &r.Enabled,
		&r.LastReceivedAt, &r.LastTriggeredAt, &r.SkipFilteredCount, &r.TriggerCount,
		&r.CreatedByKind, &r.CreatedByID, &r.OriginUserID,
		&r.Version, &r.CreatedAt, &r.UpdatedAt,
	)
	if err != nil {
		return webhookRow{}, err
	}
	if r.EventTypes == nil {
		r.EventTypes = []string{}
	}
	if r.Keywords == nil {
		r.Keywords = []string{}
	}
	r.FieldFilters = sqlkit.UnmarshalJSONOr(fieldsRaw, []FieldFilter{})
	if r.FieldFilters == nil {
		r.FieldFilters = []FieldFilter{}
	}
	r.LastReceivedAt = utcPtr(r.LastReceivedAt)
	r.LastTriggeredAt = utcPtr(r.LastTriggeredAt)
	r.CreatedAt = r.CreatedAt.UTC()
	r.UpdatedAt = r.UpdatedAt.UTC()
	return r, nil
}

func (s *Service) decorateWebhook(r webhookRow, includeURL bool) Webhook {
	out := r.Webhook
	if includeURL && r.PathToken != "" {
		out.IngestPath = "/api/v1/webhooks/bot/" + r.PathToken
		if base := strings.TrimSuffix(strings.TrimSpace(s.publicURL), "/"); base != "" {
			out.WebhookURL = base + out.IngestPath
		} else {
			out.WebhookURL = out.IngestPath
		}
	}
	return out
}

// ListWebhooks returns all inbound webhooks for a Bot without secret material.
func (s *Service) ListWebhooks(ctx context.Context, workspaceID, agentID string, actor Actor) ([]Webhook, error) {
	item, err := s.loadAccessibleAgent(ctx, workspaceID, agentID, actor, false)
	if err != nil {
		return nil, err
	}
	isManager := !actor.IsExternalProvenance() && (actor.ManagesAny || (actor.Kind == "user" && item.CreatedBy == actor.UserID))
	rows, err := sqlkit.QueryAll(ctx, s.pool, `
		SELECT `+webhookColumns+`
		FROM agent_bot_webhooks
		WHERE workspace_id = $1 AND agent_id = $2
		ORDER BY created_at ASC, id ASC`, scanWebhookRow, workspaceID, agentID)
	if err != nil {
		return nil, unavailable()
	}
	out := make([]Webhook, 0, len(rows))
	for _, r := range rows {
		out = append(out, s.decorateWebhook(r, isManager))
	}
	return out, nil
}

// CreateWebhook provisions a new signed inbound webhook and returns its plaintext `whsec_` secret once.
func (s *Service) CreateWebhook(ctx context.Context, workspaceID, agentID string, actor Actor, in WebhookCreateInput, meta RequestMeta) (WebhookWithSecret, error) {
	if err := requireNonExternal(actor); err != nil {
		return WebhookWithSecret{}, err
	}
	if s.vault == nil {
		return WebhookWithSecret{}, unavailable()
	}
	item, err := s.requireManager(ctx, workspaceID, agentID, actor)
	if err != nil {
		return WebhookWithSecret{}, err
	}
	if _, err := uuid.Parse(actor.UserID); err != nil {
		return WebhookWithSecret{}, forbidden("origin_user_required")
	}

	name := strings.TrimSpace(in.Name)
	if name == "" {
		return WebhookWithSecret{}, invalid("name", "required")
	}
	if utf8.RuneCountInString(name) > MaxWebhookNameRunes {
		return WebhookWithSecret{}, invalid("name", "too_long")
	}
	eventTypes, err := NormalizeStringList("event_types", in.EventTypes, MaxFilterItems, MaxFilterValueRunes)
	if err != nil {
		return WebhookWithSecret{}, err
	}
	keywords, err := NormalizeStringList("keywords", in.Keywords, MaxFilterItems, MaxFilterValueRunes)
	if err != nil {
		return WebhookWithSecret{}, err
	}
	fieldFilters, err := NormalizeFieldFilters("field_filters", in.FieldFilters)
	if err != nil {
		return WebhookWithSecret{}, err
	}
	prompt := strings.TrimSpace(in.Prompt)
	if utf8.RuneCountInString(prompt) > MaxWakeupPromptRunes {
		return WebhookWithSecret{}, invalid("prompt", "too_long")
	}
	slotID := strings.TrimSpace(in.SlotID)
	if err := validateSlotExists(item, slotID); err != nil {
		return WebhookWithSecret{}, err
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}

	plaintextSecret, err := GenerateWebhookSecret()
	if err != nil {
		return WebhookWithSecret{}, internalErr()
	}
	pathToken, err := GenerateWebhookPathToken()
	if err != nil {
		return WebhookWithSecret{}, internalErr()
	}

	now := s.now().UTC()
	fieldsJSON, _ := json.Marshal(fieldFilters)
	created, err := withAPITxValue(ctx, s, func(tx pgx.Tx) (webhookRow, error) {
		botCfg, found, err := loadBotRow(ctx, tx, workspaceID, agentID, true)
		if err != nil {
			return webhookRow{}, err
		}
		if !found || !botCfg.Enabled || botCfg.HomeTopicID == "" {
			return webhookRow{}, conflict("bot_disabled")
		}
		count, err := sqlkit.QueryScalar[int](ctx, tx, `
			SELECT count(*)::int FROM agent_bot_webhooks
			WHERE workspace_id = $1 AND agent_id = $2`, workspaceID, agentID)
		if err != nil {
			return webhookRow{}, unavailable()
		}
		if count >= MaxWebhooksPerBot {
			return webhookRow{}, conflict("webhook_limit_reached", map[string]any{"limit": MaxWebhooksPerBot})
		}

		secretID, err := s.storeWebhookSecretTx(ctx, tx, workspaceID, name, plaintextSecret, 1)
		if err != nil {
			return webhookRow{}, err
		}
		row, err := sqlkit.QueryOne(ctx, tx, `
			INSERT INTO agent_bot_webhooks (
				workspace_id, agent_id, name, path_token, secret_id, secret_version,
				event_types, keywords, field_filters, prompt, slot_id, enabled,
				created_by_kind, created_by_id, origin_user_id, version, created_at, updated_at
			) VALUES ($1,$2,$3,$4,$5::uuid,1,$6,$7,$8,$9,$10,$11,$12,$13,$14::uuid,1,$15,$15)
			RETURNING `+webhookColumns,
			scanWebhookRow,
			workspaceID, agentID, name, pathToken, secretID,
			eventTypes, keywords, fieldsJSON, prompt, slotID, enabled,
			actor.Kind, actor.ID, actor.UserID, now)
		if err != nil {
			return webhookRow{}, internalErr()
		}
		if err := writeAgentAuditTx(ctx, tx, workspaceID, agentID, actor, "bot.webhook.created", map[string]any{
			"webhook_id":     row.ID,
			"name":           row.Name,
			"secret_version": row.SecretVersion,
			"enabled":        row.Enabled,
		}, meta); err != nil {
			return webhookRow{}, err
		}
		return row, nil
	})
	if err != nil {
		return WebhookWithSecret{}, err
	}

	view := s.decorateWebhook(created, true)
	s.emitWebhookUpdated(ctx, workspaceID, actor.eventSource(), view, "created", meta)
	return WebhookWithSecret{Webhook: view, Secret: plaintextSecret}, nil
}

// UpdateWebhook partially updates a Bot inbound webhook without exposing or rotating its secret.
func (s *Service) UpdateWebhook(ctx context.Context, workspaceID, agentID, webhookID string, actor Actor, in WebhookUpdateInput, meta RequestMeta) (Webhook, error) {
	if err := requireNonExternal(actor); err != nil {
		return Webhook{}, err
	}
	item, err := s.requireManager(ctx, workspaceID, agentID, actor)
	if err != nil {
		return Webhook{}, err
	}
	if _, err := uuid.Parse(webhookID); err != nil {
		return Webhook{}, notFound("webhook")
	}
	if _, err := uuid.Parse(actor.UserID); err != nil {
		return Webhook{}, forbidden("origin_user_required")
	}

	now := s.now().UTC()
	updated, err := withAPITxValue(ctx, s, func(tx pgx.Tx) (webhookRow, error) {
		current, err := sqlkit.QueryOneOrNotFound(ctx, tx, notFound("webhook"), `
			SELECT `+webhookColumns+`
			FROM agent_bot_webhooks
			WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
			FOR UPDATE`, scanWebhookRow, workspaceID, agentID, webhookID)
		if err != nil {
			return webhookRow{}, mapAPITxErr(err, false)
		}
		if err := checkVersionMatch(in.IfMatch, current.Version); err != nil {
			return webhookRow{}, err
		}

		next := current
		refreshOrigin := false
		if in.Name != nil {
			name := strings.TrimSpace(*in.Name)
			if name == "" {
				return webhookRow{}, invalid("name", "required")
			}
			if utf8.RuneCountInString(name) > MaxWebhookNameRunes {
				return webhookRow{}, invalid("name", "too_long")
			}
			next.Name = name
		}
		if in.EventTypes != nil {
			list, err := NormalizeStringList("event_types", *in.EventTypes, MaxFilterItems, MaxFilterValueRunes)
			if err != nil {
				return webhookRow{}, err
			}
			next.EventTypes = list
			refreshOrigin = true
		}
		if in.Keywords != nil {
			list, err := NormalizeStringList("keywords", *in.Keywords, MaxFilterItems, MaxFilterValueRunes)
			if err != nil {
				return webhookRow{}, err
			}
			next.Keywords = list
			refreshOrigin = true
		}
		if in.FieldFilters != nil {
			list, err := NormalizeFieldFilters("field_filters", *in.FieldFilters)
			if err != nil {
				return webhookRow{}, err
			}
			next.FieldFilters = list
			refreshOrigin = true
		}
		if in.Prompt != nil {
			prompt := strings.TrimSpace(*in.Prompt)
			if utf8.RuneCountInString(prompt) > MaxWakeupPromptRunes {
				return webhookRow{}, invalid("prompt", "too_long")
			}
			if prompt != current.Prompt {
				refreshOrigin = true
			}
			next.Prompt = prompt
		}
		if in.SlotID != nil {
			slotID := strings.TrimSpace(*in.SlotID)
			if err := validateSlotExists(item, slotID); err != nil {
				return webhookRow{}, err
			}
			next.SlotID = slotID
		}
		if in.Enabled != nil {
			next.Enabled = *in.Enabled
		}
		if refreshOrigin {
			next.OriginUserID = actor.UserID
		}

		fieldsJSON, _ := json.Marshal(next.FieldFilters)
		row, err := sqlkit.QueryOne(ctx, tx, `
			UPDATE agent_bot_webhooks
			SET name = $4, event_types = $5, keywords = $6, field_filters = $7,
			    prompt = $8, slot_id = $9, enabled = $10,
			    origin_user_id = NULLIF($11,'')::uuid,
			    version = version + 1, updated_at = $12
			WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
			RETURNING `+webhookColumns,
			scanWebhookRow,
			workspaceID, agentID, webhookID, next.Name, next.EventTypes, next.Keywords,
			fieldsJSON, next.Prompt, next.SlotID, next.Enabled, next.OriginUserID, now)
		if err != nil {
			return webhookRow{}, internalErr()
		}
		if err := writeAgentAuditTx(ctx, tx, workspaceID, agentID, actor, "bot.webhook.updated", map[string]any{
			"webhook_id": row.ID,
			"enabled":    row.Enabled,
			"version":    row.Version,
		}, meta); err != nil {
			return webhookRow{}, err
		}
		return row, nil
	})
	if err != nil {
		return Webhook{}, err
	}

	view := s.decorateWebhook(updated, true)
	s.emitWebhookUpdated(ctx, workspaceID, actor.eventSource(), view, "updated", meta)
	return view, nil
}
