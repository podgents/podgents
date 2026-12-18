package store

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// AppendEvent assigns a monotonically increasing per-workspace sequence within a transaction and writes the event to the journal.
func (s *Store) AppendEvent(ctx context.Context, envelope v1.EventEnvelope) (v1.EventEnvelope, error) {
	if err := envelope.Validate(); err != nil {
		return v1.EventEnvelope{}, err
	}
	subject, err := json.Marshal(envelope.Subject)
	if err != nil {
		return v1.EventEnvelope{}, err
	}
	versions, err := json.Marshal(envelope.Versions)
	if err != nil {
		return v1.EventEnvelope{}, err
	}

	return sqlkit.WithTxValue(ctx, s.pool, func(tx pgx.Tx) (v1.EventEnvelope, error) {
		// FOR NO KEY UPDATE serializes sequence assignment and workspace deletion without deadlocking against child-table locks.
		if _, err := sqlkit.QueryScalar[bool](ctx, tx,
			`SELECT true FROM workspaces WHERE id = $1 AND deleted_at IS NULL FOR NO KEY UPDATE`,
			envelope.WorkspaceID); err != nil {
			return v1.EventEnvelope{}, sqlkit.MapNotFound(err, ErrWorkspaceNotFound)
		}
		seq, err := sqlkit.QueryScalar[int64](ctx, tx,
			`SELECT coalesce(max(sequence), 0) + 1 FROM event_journal WHERE workspace_id = $1`,
			envelope.WorkspaceID)
		if err != nil {
			return v1.EventEnvelope{}, err
		}
		envelope.Sequence = seq
		envelope.OccurredAt = envelope.OccurredAt.UTC()
		if _, err := tx.Exec(ctx, `
			INSERT INTO event_journal (
				workspace_id, sequence, event_id, type, schema_version, occurred_at,
				source_kind, source_id, trace_id, correlation_id, subject, versions, payload
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,NULLIF($10,''),$11,$12,$13)`,
			envelope.WorkspaceID, envelope.Sequence, envelope.EventID, string(envelope.Type),
			envelope.SchemaVersion, envelope.OccurredAt, string(envelope.Source.Kind),
			envelope.Source.ID, envelope.Causality.TraceID, envelope.Causality.CorrelationID,
			subject, versions, []byte(envelope.Payload)); err != nil {
			return v1.EventEnvelope{}, err
		}
		return envelope, nil
	})
}

// EventsAfter reads events after a cursor (sequence > after) in ascending sequence order, up to limit rows.
func (s *Store) EventsAfter(ctx context.Context, workspaceID string, after int64, limit int) ([]v1.EventEnvelope, error) {
	limit = sqlkit.ClampLimit(limit, 2000, 2000)
	return sqlkit.QueryAll(ctx, s.pool, `
		SELECT sequence, event_id, type, schema_version, occurred_at, source_kind, source_id,
		       trace_id, coalesce(correlation_id, ''), subject, versions, payload
		FROM event_journal
		WHERE workspace_id = $1 AND sequence > $2
		ORDER BY sequence
		LIMIT $3`, func(sc sqlkit.Scanner) (v1.EventEnvelope, error) {
		return scanEventEnvelope(sc, workspaceID)
	}, workspaceID, after, limit)
}

// LatestSequence returns the workspace's current maximum event sequence (0 when there are no events).
func (s *Store) LatestSequence(ctx context.Context, workspaceID string) (int64, error) {
	return sqlkit.QueryScalar[int64](ctx, s.pool,
		`SELECT coalesce(max(sequence), 0) FROM event_journal WHERE workspace_id = $1`,
		workspaceID)
}

func scanEventEnvelope(sc sqlkit.Scanner, workspaceID string) (v1.EventEnvelope, error) {
	var envelope v1.EventEnvelope
	var subjectJSON, versionsJSON []byte
	var eventType, sourceKind string
	if err := sc.Scan(
		&envelope.Sequence, &envelope.EventID, &eventType, &envelope.SchemaVersion,
		&envelope.OccurredAt, &sourceKind, &envelope.Source.ID,
		&envelope.Causality.TraceID, &envelope.Causality.CorrelationID,
		&subjectJSON, &versionsJSON, &envelope.Payload,
	); err != nil {
		return v1.EventEnvelope{}, err
	}
	envelope.WorkspaceID = workspaceID
	envelope.Type = v1.EventType(eventType)
	envelope.Source.Kind = v1.EventSourceKind(sourceKind)
	if err := json.Unmarshal(subjectJSON, &envelope.Subject); err != nil {
		return v1.EventEnvelope{}, err
	}
	if err := json.Unmarshal(versionsJSON, &envelope.Versions); err != nil {
		return v1.EventEnvelope{}, err
	}
	envelope.OccurredAt = envelope.OccurredAt.UTC()
	return envelope, nil
}
