package bot

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/podgents/podgents/server/internal/sqlkit"
	"github.com/podgents/podgents/server/internal/topic"
)

// CompleteTakeover marks an active takeover completed and enqueues a resume wakeup carrying the user note.
func (s *Service) CompleteTakeover(ctx context.Context, workspaceID, agentID, takeoverID string, actor Actor, in TakeoverResolveInput, meta RequestMeta) (Takeover, error) {
	return s.resolveTakeover(ctx, workspaceID, agentID, takeoverID, actor, TakeoverCompleted, in, meta)
}

// SkipTakeover marks an active takeover skipped and enqueues a resume wakeup so the Bot can proceed.
func (s *Service) SkipTakeover(ctx context.Context, workspaceID, agentID, takeoverID string, actor Actor, in TakeoverResolveInput, meta RequestMeta) (Takeover, error) {
	return s.resolveTakeover(ctx, workspaceID, agentID, takeoverID, actor, TakeoverSkipped, in, meta)
}

func (s *Service) resolveTakeover(ctx context.Context, workspaceID, agentID, takeoverID string, actor Actor, outcome string, in TakeoverResolveInput, meta RequestMeta) (Takeover, error) {
	if actor.Kind != "user" {
		return Takeover{}, forbidden("takeover_human_only")
	}
	item, err := s.loadAccessibleAgent(ctx, workspaceID, agentID, actor, true)
	if err != nil {
		return Takeover{}, err
	}
	if _, err := uuid.Parse(takeoverID); err != nil {
		return Takeover{}, notFound("takeover")
	}
	if _, err := uuid.Parse(actor.UserID); err != nil {
		return Takeover{}, forbidden("origin_user_required")
	}
	note := strings.TrimSpace(in.Note)
	if utf8.RuneCountInString(note) > MaxTakeoverNoteRunes {
		return Takeover{}, invalid("note", "too_long")
	}

	now := s.now().UTC()
	var resumeWakeup *Wakeup
	res, err := withAPITxValue(ctx, s, func(tx pgx.Tx) (takeoverTxOutcome, error) {
		cfg, cfgFound, err := loadBotRow(ctx, tx, workspaceID, agentID, true)
		if err != nil {
			return takeoverTxOutcome{}, err
		}
		current, err := loadTakeoverByID(ctx, tx, workspaceID, agentID, takeoverID, true)
		if err != nil {
			return takeoverTxOutcome{}, err
		}
		if isTakeoverActive(current.Status) && !current.ExpiresAt.After(now) {
			expired, expErr := s.markTakeoverExpiredTx(ctx, tx, current, now, meta)
			if expErr != nil {
				return takeoverTxOutcome{}, expErr
			}
			return takeoverTxOutcome{takeover: expired, expired: true}, nil
		}
		if !isTakeoverActive(current.Status) {
			return takeoverTxOutcome{}, conflict("takeover_not_active", map[string]any{"status": current.Status})
		}
		if current.Status == TakeoverInControl && current.ControllerUserID != "" &&
			current.ControllerUserID != actor.UserID && !isAgentManager(item, actor) {
			return takeoverTxOutcome{}, conflict("takeover_controlled_by_other", map[string]any{
				"controller_user_id": current.ControllerUserID,
				"controller_name":    current.ControllerName,
			})
		}

		resolverName := loadUserDisplayName(ctx, tx, actor.UserID)
		var resumeWakeupIDArg *string
		if s.topics != nil && cfgFound && cfg.Enabled && item.Enabled && item.ArchivedAt == nil {
			resumeTopicID := strings.TrimSpace(current.TopicID)
			if resumeTopicID != "" {
				alive, err := sqlkit.QueryScalar[bool](ctx, tx, `
					SELECT EXISTS (
						SELECT 1 FROM topics
						WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL
					)`, workspaceID, resumeTopicID)
				if err != nil {
					return takeoverTxOutcome{}, unavailable()
				}
				if !alive {
					resumeTopicID = ""
				}
			}
			if resumeTopicID == "" {
				resumeTopicID = cfg.HomeTopicID
			}
			if resumeTopicID != "" {
				wakeupID := uuid.NewString()
				work, wErr := s.topics.EnqueueSilentWorkTx(ctx, tx, workspaceID, resumeTopicID, agentID,
					actor.UserID, "bot_takeover_resume:"+current.ID, []string{topic.TriggerDirect})
				if wErr != nil {
					return takeoverTxOutcome{}, wErr
				}
				childProvenance := "human"
				if IsExternalProvenance(current.Provenance) {
					childProvenance = current.Provenance
				}
				w, insErr := insertWakeupTx(ctx, tx, wakeupInsert{
					ID:            wakeupID,
					WorkspaceID:   workspaceID,
					AgentID:       agentID,
					Source:        SourceTakeover,
					SourceID:      current.ID,
					Provenance:    childProvenance,
					CreatedByKind: "user",
					CreatedByID:   actor.UserID,
					OriginUserID:  actor.UserID,
					Prompt:        buildTakeoverResumePrompt(current, outcome, note, resolverName),
					ScheduledAt:   now,
					Status:        WakeupQueued,
					WorkItemID:    work.ID,
					Reason:        "takeover_" + outcome,
					CreatedAt:     now,
				})
				if insErr != nil {
					return takeoverTxOutcome{}, internalErr()
				}
				resumeWakeup = &w
				resumeWakeupIDArg = &w.ID
			}
		}

		updated, err := sqlkit.QueryOne(ctx, tx, `
			WITH tk AS (
				UPDATE agent_bot_takeovers
				SET status = $4, controller_user_id = NULL, resolved_by_user_id = $5::uuid,
				    note = $6, resume_wakeup_id = $7::uuid, resolved_at = $8,
				    version = version + 1, updated_at = $8
				WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
				RETURNING *
			)
			SELECT `+takeoverSelectColumns+`
			FROM tk`+takeoverUsersJoin,
			scanTakeover, workspaceID, agentID, takeoverID, outcome, actor.UserID, note, resumeWakeupIDArg, now)
		if err != nil {
			return takeoverTxOutcome{}, internalErr()
		}
		auditAction := "bot.takeover.completed"
		if outcome == TakeoverSkipped {
			auditAction = "bot.takeover.skipped"
		}
		if err := writeAgentAuditTx(ctx, tx, workspaceID, agentID, Actor{Kind: "user", ID: actor.UserID}, auditAction, map[string]any{
			"takeover_id":      updated.ID,
			"resume_wakeup_id": updated.ResumeWakeupID,
			"has_note":         note != "",
		}, meta); err != nil {
			return takeoverTxOutcome{}, err
		}
		return takeoverTxOutcome{takeover: updated}, nil
	})
	if err != nil {
		return Takeover{}, err
	}
	if res.expired {
		s.emitTakeoverUpdated(ctx, workspaceID, systemSource(), res.takeover, "expired", meta)
		return Takeover{}, conflict("takeover_expired")
	}

	s.emitTakeoverUpdated(ctx, workspaceID, actor.eventSource(), res.takeover, outcome, meta)
	if resumeWakeup != nil {
		s.emitWakeupUpdated(ctx, workspaceID, actor.eventSource(), *resumeWakeup, meta)
	}
	return res.takeover, nil
}

// CancelTakeover cancels an active takeover without enqueuing a resume wakeup.
// Agents may cancel their own pending takeovers, but cannot interrupt a human currently in control.
func (s *Service) CancelTakeover(ctx context.Context, workspaceID, agentID, takeoverID string, actor Actor, in TakeoverResolveInput, meta RequestMeta) (Takeover, error) {
	item, err := s.loadAccessibleAgent(ctx, workspaceID, agentID, actor, true)
	if err != nil {
		return Takeover{}, err
	}
	if _, err := uuid.Parse(takeoverID); err != nil {
		return Takeover{}, notFound("takeover")
	}
	note := strings.TrimSpace(in.Note)
	if utf8.RuneCountInString(note) > MaxTakeoverNoteRunes {
		return Takeover{}, invalid("note", "too_long")
	}

	now := s.now().UTC()
	res, err := withAPITxValue(ctx, s, func(tx pgx.Tx) (takeoverTxOutcome, error) {
		current, err := loadTakeoverByID(ctx, tx, workspaceID, agentID, takeoverID, true)
		if err != nil {
			return takeoverTxOutcome{}, err
		}
		if isTakeoverActive(current.Status) && !current.ExpiresAt.After(now) {
			expired, expErr := s.markTakeoverExpiredTx(ctx, tx, current, now, meta)
			if expErr != nil {
				return takeoverTxOutcome{}, expErr
			}
			return takeoverTxOutcome{takeover: expired, expired: true}, nil
		}
		if !isTakeoverActive(current.Status) {
			return takeoverTxOutcome{}, conflict("takeover_not_active", map[string]any{"status": current.Status})
		}
		if current.Status == TakeoverInControl {
			if actor.Kind == "agent" {
				return takeoverTxOutcome{}, conflict("takeover_in_control")
			}
			if current.ControllerUserID != "" && current.ControllerUserID != actor.UserID && !isAgentManager(item, actor) {
				return takeoverTxOutcome{}, conflict("takeover_controlled_by_other", map[string]any{
					"controller_user_id": current.ControllerUserID,
					"controller_name":    current.ControllerName,
				})
			}
		}

		var resolvedByArg *string
		if actor.Kind == "user" {
			if _, err := uuid.Parse(actor.UserID); err == nil {
				u := actor.UserID
				resolvedByArg = &u
			}
		}
		updated, err := sqlkit.QueryOne(ctx, tx, `
			WITH tk AS (
				UPDATE agent_bot_takeovers
				SET status = 'cancelled', controller_user_id = NULL, resolved_by_user_id = $4::uuid,
				    note = CASE WHEN $5 <> '' THEN $5 ELSE note END,
				    resolved_at = $6, version = version + 1, updated_at = $6
				WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
				RETURNING *
			)
			SELECT `+takeoverSelectColumns+`
			FROM tk`+takeoverUsersJoin,
			scanTakeover, workspaceID, agentID, takeoverID, resolvedByArg, note, now)
		if err != nil {
			return takeoverTxOutcome{}, internalErr()
		}
		if err := writeAgentAuditTx(ctx, tx, workspaceID, agentID, actor, "bot.takeover.cancelled", map[string]any{
			"takeover_id": updated.ID,
		}, meta); err != nil {
			return takeoverTxOutcome{}, err
		}
		return takeoverTxOutcome{takeover: updated}, nil
	})
	if err != nil {
		return Takeover{}, err
	}
	if res.expired {
		s.emitTakeoverUpdated(ctx, workspaceID, systemSource(), res.takeover, "expired", meta)
		return Takeover{}, conflict("takeover_expired")
	}

	s.emitTakeoverUpdated(ctx, workspaceID, actor.eventSource(), res.takeover, "cancelled", meta)
	return res.takeover, nil
}

func (s *Service) markTakeoverExpiredTx(ctx context.Context, tx pgx.Tx, current Takeover, now time.Time, meta RequestMeta) (Takeover, error) {
	updated, err := sqlkit.QueryOne(ctx, tx, `
		WITH tk AS (
			UPDATE agent_bot_takeovers
			SET status = 'expired', controller_user_id = NULL, resolved_at = $4,
			    version = version + 1, updated_at = $4
			WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
			RETURNING *
		)
		SELECT `+takeoverSelectColumns+`
		FROM tk`+takeoverUsersJoin,
		scanTakeover, current.WorkspaceID, current.AgentID, current.ID, now)
	if err != nil {
		return Takeover{}, internalErr()
	}
	sysActor := Actor{Kind: "system", ID: "bot-scheduler"}
	if err := writeAgentAuditTx(ctx, tx, current.WorkspaceID, current.AgentID, sysActor, "bot.takeover.expired", map[string]any{
		"takeover_id": current.ID,
	}, meta); err != nil {
		return Takeover{}, err
	}
	return updated, nil
}

func (s *Service) expireDueTakeovers(ctx context.Context) error {
	now := s.now().UTC()
	expired, err := sqlkit.WithTxValue(ctx, s.pool, func(tx pgx.Tx) ([]Takeover, error) {
		items, err := sqlkit.QueryAll(ctx, tx, `
			WITH due AS (
				SELECT id
				FROM agent_bot_takeovers
				WHERE status IN ('pending', 'in_control') AND expires_at <= $1
				ORDER BY expires_at ASC, id ASC
				LIMIT 100
				FOR UPDATE SKIP LOCKED
			), tk AS (
				UPDATE agent_bot_takeovers t
				SET status = 'expired', controller_user_id = NULL, resolved_at = $1,
				    version = t.version + 1, updated_at = $1
				FROM due
				WHERE t.id = due.id
				RETURNING t.*
			)
			SELECT `+takeoverSelectColumns+`
			FROM tk`+takeoverUsersJoin, scanTakeover, now)
		if err != nil || len(items) == 0 {
			return items, err
		}
		sysActor := Actor{Kind: "system", ID: "bot-scheduler"}
		for _, tk := range items {
			if err := writeAgentAuditTx(ctx, tx, tk.WorkspaceID, tk.AgentID, sysActor, "bot.takeover.expired", map[string]any{
				"takeover_id": tk.ID,
			}, RequestMeta{}); err != nil {
				return nil, err
			}
		}
		return items, nil
	})
	if err != nil {
		return err
	}
	for _, tk := range expired {
		s.emitTakeoverUpdated(ctx, tk.WorkspaceID, systemSource(), tk, "expired", RequestMeta{})
	}
	return nil
}
