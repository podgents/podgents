// Package audit records the origin of operations: who did what to which resource, in which workspace, with which request ID.
//
// Records never contain secrets or passwords; history is retained after members are removed.
package audit

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5/pgconn"
)

// Entry is a single audit record.
type Entry struct {
	WorkspaceID string
	ActorKind   string
	ActorID     string
	Action      string
	TargetKind  string
	TargetID    string
	RequestID   string
	TraceID     string
	Details     map[string]any
}

// Execer is satisfied by both *pgxpool.Pool and pgx.Tx, so audits can be written in the business transaction.
type Execer interface {
	Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error)
}

// Write inserts one audit record. details must contain only structured data that is safe to store.
func Write(ctx context.Context, db Execer, entry Entry) error {
	if entry.ActorKind == "" {
		entry.ActorKind = "system"
	}
	details := entry.Details
	if details == nil {
		details = map[string]any{}
	}
	payload, err := json.Marshal(details)
	if err != nil {
		return err
	}
	// Identity actions have no workspace: pass an empty string and convert it to NULL in SQL to avoid an untyped nil argument.
	_, err = db.Exec(ctx, `
		INSERT INTO audit_log (
			workspace_id, actor_kind, actor_id, action, target_kind, target_id,
			request_id, trace_id, details
		) VALUES (NULLIF($1, '')::uuid,$2,$3,$4,$5,$6,$7,$8,$9)`,
		entry.WorkspaceID, entry.ActorKind, entry.ActorID, entry.Action,
		entry.TargetKind, entry.TargetID, entry.RequestID, entry.TraceID, payload)
	return err
}
