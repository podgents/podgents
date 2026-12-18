package bot

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

type takeoverTxOutcome struct {
	takeover Takeover
	expired  bool
	noop     bool
}

// StartTakeover acquires exclusive human control for a pending takeover request.
// Enforces a single active controller per Bot across all concurrent takeover cards.
func (s *Service) StartTakeover(ctx context.Context, workspaceID, agentID, takeoverID string, actor Actor, meta RequestMeta) (Takeover, error) {
	if actor.Kind != "user" {
		return Takeover{}, forbidden("takeover_human_only")
	}
	if _, err := s.loadAccessibleAgent(ctx, workspaceID, agentID, actor, true); err != nil {
		return Takeover{}, err
	}
	if _, err := uuid.Parse(takeoverID); err != nil {
		return Takeover{}, notFound("takeover")
	}
	if _, err := uuid.Parse(actor.UserID); err != nil {
		return Takeover{}, forbidden("origin_user_required")
	}

	now := s.now().UTC()
	res, err := withAPITxValue(ctx, s, func(tx pgx.Tx) (takeoverTxOutcome, error) {
		if _, found, err := loadBotRow(ctx, tx, workspaceID, agentID, true); err != nil {
			return takeoverTxOutcome{}, err
		} else if !found {
			return takeoverTxOutcome{}, notFound("bot")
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
		if current.Status == TakeoverInControl {
			if current.ControllerUserID == actor.UserID {
				return takeoverTxOutcome{takeover: current, noop: true}, nil
			}
			return takeoverTxOutcome{}, conflict("takeover_already_controlled", map[string]any{
				"controller_user_id": current.ControllerUserID,
				"controller_name":    current.ControllerName,
			})
		}
		if current.Status != TakeoverPending {
			return takeoverTxOutcome{}, conflict("takeover_not_active", map[string]any{"status": current.Status})
		}

		var otherID, otherUserID, otherUserName string
		otherErr := tx.QueryRow(ctx, `
			SELECT tk.id::text, coalesce(tk.controller_user_id::text, ''),
			       coalesce(nullif(u.display_name, ''), u.email, '')
			FROM agent_bot_takeovers tk
			LEFT JOIN users u ON u.id = tk.controller_user_id
			WHERE tk.workspace_id = $1 AND tk.agent_id = $2
			  AND tk.status = 'in_control' AND tk.id <> $3
			  AND tk.expires_at > $4
			LIMIT 1`, workspaceID, agentID, takeoverID, now).Scan(&otherID, &otherUserID, &otherUserName)
		if otherErr == nil {
			return takeoverTxOutcome{}, conflict("takeover_already_controlled", map[string]any{
				"takeover_id":        otherID,
				"controller_user_id": otherUserID,
				"controller_name":    otherUserName,
			})
		}
		if !sqlkit.IsNotFound(otherErr) {
			return takeoverTxOutcome{}, unavailable()
		}

		if _, err := tx.Exec(ctx, `
			UPDATE agent_bot_takeovers
			SET status = 'expired', controller_user_id = NULL, resolved_at = $3,
			    version = version + 1, updated_at = $3
			WHERE workspace_id = $1 AND agent_id = $2
			  AND status = 'in_control' AND expires_at <= $3`,
			workspaceID, agentID, now); err != nil {
			return takeoverTxOutcome{}, unavailable()
		}

		updated, err := sqlkit.QueryOne(ctx, tx, `
			WITH tk AS (
				UPDATE agent_bot_takeovers
				SET status = 'in_control', controller_user_id = $4::uuid,
				    taken_over_at = coalesce(taken_over_at, $5),
				    version = version + 1, updated_at = $5
				WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
				RETURNING *
			)
			SELECT `+takeoverSelectColumns+`
			FROM tk`+takeoverUsersJoin,
			scanTakeover, workspaceID, agentID, takeoverID, actor.UserID, now)
		if err != nil {
			if sqlkit.IsUniqueViolation(err) {
				return takeoverTxOutcome{}, conflict("takeover_already_controlled")
			}
			return takeoverTxOutcome{}, internalErr()
		}
		if err := writeAgentAuditTx(ctx, tx, workspaceID, agentID, Actor{Kind: "user", ID: actor.UserID}, "bot.takeover.started", map[string]any{
			"takeover_id":  updated.ID,
			"session_name": updated.SessionName,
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
	if !res.noop {
		s.emitTakeoverUpdated(ctx, workspaceID, actor.eventSource(), res.takeover, "started", meta)
	}
	return res.takeover, nil
}

// ReleaseTakeover hands exclusive control back to pending without resolving the takeover request.
func (s *Service) ReleaseTakeover(ctx context.Context, workspaceID, agentID, takeoverID string, actor Actor, meta RequestMeta) (Takeover, error) {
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
		if current.Status == TakeoverPending {
			return takeoverTxOutcome{takeover: current, noop: true}, nil
		}
		if current.Status != TakeoverInControl {
			return takeoverTxOutcome{}, conflict("takeover_not_active", map[string]any{"status": current.Status})
		}
		if current.ControllerUserID != "" && current.ControllerUserID != actor.UserID && !isAgentManager(item, actor) {
			return takeoverTxOutcome{}, conflict("takeover_controlled_by_other", map[string]any{
				"controller_user_id": current.ControllerUserID,
				"controller_name":    current.ControllerName,
			})
		}

		updated, err := sqlkit.QueryOne(ctx, tx, `
			WITH tk AS (
				UPDATE agent_bot_takeovers
				SET status = 'pending', controller_user_id = NULL,
				    version = version + 1, updated_at = $4
				WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
				RETURNING *
			)
			SELECT `+takeoverSelectColumns+`
			FROM tk`+takeoverUsersJoin,
			scanTakeover, workspaceID, agentID, takeoverID, now)
		if err != nil {
			return takeoverTxOutcome{}, internalErr()
		}
		if err := writeAgentAuditTx(ctx, tx, workspaceID, agentID, Actor{Kind: "user", ID: actor.UserID}, "bot.takeover.released", map[string]any{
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
	if !res.noop {
		s.emitTakeoverUpdated(ctx, workspaceID, actor.eventSource(), res.takeover, "released", meta)
	}
	return res.takeover, nil
}

// ReleaseTakeoverOnDisconnect reverts an in_control takeover back to pending when the controlling
// viewer's remote stage stream disconnects or times out.
func (s *Service) ReleaseTakeoverOnDisconnect(ctx context.Context, workspaceID, agentID, takeoverID, controllerUserID, reason string) {
	if s == nil || s.pool == nil || takeoverID == "" || controllerUserID == "" {
		return
	}
	if _, err := uuid.Parse(takeoverID); err != nil {
		return
	}
	rCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()

	now := s.now().UTC()
	var updated *Takeover
	if err := sqlkit.WithTx(rCtx, s.pool, func(tx pgx.Tx) error {
		tk, err := sqlkit.QueryOne(rCtx, tx, `
			WITH tk AS (
				UPDATE agent_bot_takeovers
				SET status = 'pending', controller_user_id = NULL,
				    version = version + 1, updated_at = $5
				WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
				  AND status = 'in_control' AND controller_user_id = $4::uuid
				RETURNING *
			)
			SELECT `+takeoverSelectColumns+`
			FROM tk`+takeoverUsersJoin,
			scanTakeover, workspaceID, agentID, takeoverID, controllerUserID, now)
		if sqlkit.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		_ = audit.Write(rCtx, tx, audit.Entry{
			WorkspaceID: workspaceID,
			ActorKind:   "system",
			ActorID:     "bot-stage",
			Action:      "bot.takeover.released",
			TargetKind:  "agent",
			TargetID:    agentID,
			Details: map[string]any{
				"takeover_id":        takeoverID,
				"controller_user_id": controllerUserID,
				"reason":             reason,
			},
		})
		updated = &tk
		return nil
	}); err != nil || updated == nil {
		return
	}
	s.emitTakeoverUpdated(rCtx, workspaceID, systemSource(), *updated, "released", RequestMeta{})
}
