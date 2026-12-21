package bot

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/agent"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

var sqlLikeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

func invalid(field, reason string) error {
	return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": field, "reason": reason})
}

func conflict(reason string, extra ...map[string]any) error {
	details := map[string]any{"reason": reason}
	for _, m := range extra {
		for k, v := range m {
			details[k] = v
		}
	}
	return v1.NewAPIError(v1.ErrConflict, details)
}

func notFound(resource string) error {
	return v1.NewAPIError(v1.ErrNotFound, map[string]any{"resource": resource})
}

func forbidden(reason string) error {
	return v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": reason})
}

func unavailable() error {
	return v1.NewAPIError(v1.ErrUnavailable, nil)
}

func internalErr() error {
	return v1.NewAPIError(v1.ErrInternal, nil)
}

func checkVersionMatch(ifMatch *int, actual int) error {
	if ifMatch != nil && *ifMatch != actual {
		return v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"expected": *ifMatch, "actual": actual,
		})
	}
	return nil
}

func utcPtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}

func earliestTime(candidates ...*time.Time) *time.Time {
	var best *time.Time
	for _, c := range candidates {
		if c == nil || c.IsZero() {
			continue
		}
		u := c.UTC()
		if best == nil || u.Before(*best) {
			copyU := u
			best = &copyU
		}
	}
	return best
}

func validateSlotExists(a agent.Agent, slotID string) error {
	slotID = strings.TrimSpace(slotID)
	if slotID == "" {
		return nil
	}
	if len(slotID) > MaxSlotIDLength {
		return invalid("slot_id", "too_long")
	}
	if len(a.RuntimePool.Slots) == 0 {
		if slotID == "slot-1" {
			return nil
		}
		return invalid("slot_id", fmt.Sprintf("unknown_slot:%s", slotID))
	}
	for _, slot := range a.RuntimePool.Slots {
		if slot.ID == slotID {
			return nil
		}
	}
	return invalid("slot_id", "unknown_slot")
}

func escapeSQLLike(s string) string {
	return sqlLikeEscaper.Replace(s)
}

func systemEventSource(id string) v1.EventSource {
	return v1.EventSource{Kind: v1.SourceKindSystem, ID: id}
}

func mapAPITxErr(err error, ran bool) error {
	if err == nil {
		return nil
	}
	var apiErr v1.APIError
	if errors.As(err, &apiErr) {
		return err
	}
	if !ran {
		return unavailable()
	}
	return internalErr()
}

func (s *Service) withAPITx(ctx context.Context, fn func(tx pgx.Tx) error) error {
	ran := false
	err := sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		ran = true
		return fn(tx)
	})
	return mapAPITxErr(err, ran)
}

func withAPITxValue[T any](ctx context.Context, s *Service, fn func(tx pgx.Tx) (T, error)) (T, error) {
	ran := false
	val, err := sqlkit.WithTxValue(ctx, s.pool, func(tx pgx.Tx) (T, error) {
		ran = true
		return fn(tx)
	})
	if err != nil {
		var zero T
		return zero, mapAPITxErr(err, ran)
	}
	return val, nil
}

func writeAgentAuditTx(ctx context.Context, q audit.Execer, workspaceID, agentID string, actor Actor, action string, details map[string]any, meta RequestMeta) error {
	if err := audit.Write(ctx, q, audit.Entry{
		WorkspaceID: workspaceID,
		ActorKind:   actor.Kind,
		ActorID:     actor.ID,
		Action:      action,
		TargetKind:  "agent",
		TargetID:    agentID,
		RequestID:   meta.RequestID,
		TraceID:     meta.TraceID,
		Details:     details,
	}); err != nil {
		return internalErr()
	}
	return nil
}
