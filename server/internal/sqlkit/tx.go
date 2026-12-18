package sqlkit

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// Beginner is satisfied by *pgxpool.Pool and *pgx.Conn.
type Beginner interface {
	Begin(ctx context.Context) (pgx.Tx, error)
}

// BatchSender is satisfied by *pgxpool.Pool, *pgx.Conn, and pgx.Tx.
type BatchSender interface {
	SendBatch(ctx context.Context, b *pgx.Batch) pgx.BatchResults
}

// WithTx runs fn inside a database transaction, rolling back on error or panic and committing on nil error.
func WithTx(ctx context.Context, b Beginner, fn func(tx pgx.Tx) error) error {
	tx, err := b.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// WithTxValue runs fn inside a database transaction and returns its value after commit.
func WithTxValue[T any](ctx context.Context, b Beginner, fn func(tx pgx.Tx) (T, error)) (T, error) {
	var zero T
	tx, err := b.Begin(ctx)
	if err != nil {
		return zero, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	value, err := fn(tx)
	if err != nil {
		return zero, err
	}
	if err := tx.Commit(ctx); err != nil {
		return zero, err
	}
	return value, nil
}

// BatchQuerier combines Querier and BatchSender for best-effort batch execution with per-statement fallback.
type BatchQuerier interface {
	Querier
	BatchSender
}

// ExecBatch sends a pgx.Batch and executes every queued statement, returning the first error encountered.
func ExecBatch(ctx context.Context, s BatchSender, batch *pgx.Batch) error {
	if batch == nil || batch.Len() == 0 {
		return nil
	}
	br := s.SendBatch(ctx, batch)
	defer func() { _ = br.Close() }()

	for i := 0; i < batch.Len(); i++ {
		if _, err := br.Exec(); err != nil {
			return err
		}
	}
	return br.Close()
}

// ExecBatchBestEffort runs a batch in one round-trip and, on error, replays each statement independently
// so a single failing row does not roll back unrelated statements in pgx's implicit batch transaction.
func ExecBatchBestEffort(ctx context.Context, q BatchQuerier, batch *pgx.Batch) error {
	if batch == nil || batch.Len() == 0 {
		return nil
	}
	batchErr := ExecBatch(ctx, q, batch)
	if batchErr == nil {
		return nil
	}
	var firstErr error
	for _, qq := range batch.QueuedQueries {
		if _, err := q.Exec(ctx, qq.SQL, qq.Arguments...); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if firstErr != nil {
		return firstErr
	}
	return batchErr
}
