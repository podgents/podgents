// Package sqlkit provides shared PostgreSQL query, transaction, pagination, dynamic SQL builder, and error-mapping helpers for domain services.
package sqlkit

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Querier is the common query interface satisfied by *pgxpool.Pool, *pgx.Conn, and pgx.Tx.
type Querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// Scanner is satisfied by both pgx.Row and pgx.Rows so a single scan function works for QueryOne and QueryAll.
type Scanner interface {
	Scan(dest ...any) error
}

// QueryAll executes a query and scans every row into a slice.
func QueryAll[T any](ctx context.Context, q Querier, query string, scan func(Scanner) (T, error), args ...any) ([]T, error) {
	return QueryAllCap(ctx, q, 0, query, scan, args...)
}

// QueryAllCap executes a query and scans every row into a slice pre-allocated with capHint capacity.
func QueryAllCap[T any](ctx context.Context, q Querier, capHint int, query string, scan func(Scanner) (T, error), args ...any) ([]T, error) {
	rows, err := q.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	if capHint < 0 {
		capHint = 0
	}
	out := make([]T, 0, capHint)
	for rows.Next() {
		item, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// QueryOne executes a query expecting a single row and scans it via scan.
func QueryOne[T any](ctx context.Context, q Querier, query string, scan func(Scanner) (T, error), args ...any) (T, error) {
	return scan(q.QueryRow(ctx, query, args...))
}

// QueryOneOrNotFound executes a query expecting a single row and maps pgx.ErrNoRows to notFound.
func QueryOneOrNotFound[T any](ctx context.Context, q Querier, notFound error, query string, scan func(Scanner) (T, error), args ...any) (T, error) {
	item, err := scan(q.QueryRow(ctx, query, args...))
	if err != nil {
		var zero T
		if errors.Is(err, pgx.ErrNoRows) {
			return zero, notFound
		}
		return zero, err
	}
	return item, nil
}

// QueryScalar scans a single scalar value from the first column of a single row.
func QueryScalar[T any](ctx context.Context, q Querier, query string, args ...any) (T, error) {
	var out T
	err := q.QueryRow(ctx, query, args...).Scan(&out)
	return out, err
}

// QueryScalars scans a single scalar column from every row returned by query.
func QueryScalars[T any](ctx context.Context, q Querier, query string, args ...any) ([]T, error) {
	return QueryAll(ctx, q, query, func(s Scanner) (T, error) {
		var v T
		err := s.Scan(&v)
		return v, err
	}, args...)
}

// QueryMap executes a query and indexes scanned key-value pairs into a map.
func QueryMap[K comparable, V any](ctx context.Context, q Querier, query string, scan func(Scanner) (K, V, error), args ...any) (map[K]V, error) {
	rows, err := q.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make(map[K]V)
	for rows.Next() {
		k, v, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out[k] = v
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// QueryGrouped executes a query and groups scanned values by key for 1-to-many batch lookups.
func QueryGrouped[K comparable, V any](ctx context.Context, q Querier, query string, scan func(Scanner) (K, V, error), args ...any) (map[K][]V, error) {
	rows, err := q.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make(map[K][]V)
	for rows.Next() {
		k, v, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out[k] = append(out[k], v)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
