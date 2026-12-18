package sqlkit

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// PostgreSQL SQLSTATE error codes used across domain services.
const (
	CodeUniqueViolation      = "23505"
	CodeForeignKeyViolation  = "23503"
	CodeCheckViolation       = "23514"
	CodeSerializationFailure = "40001"
)

// IsNotFound reports whether err is pgx.ErrNoRows.
func IsNotFound(err error) bool {
	return errors.Is(err, pgx.ErrNoRows)
}

// MapNotFound replaces pgx.ErrNoRows with notFound and leaves all other errors unchanged.
func MapNotFound(err, notFound error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return notFound
	}
	return err
}

// PgError extracts the underlying *pgconn.PgError from err if present.
func PgError(err error) (*pgconn.PgError, bool) {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr, true
	}
	return nil, false
}

// IsPgCode reports whether err carries the specified PostgreSQL SQLSTATE code.
func IsPgCode(err error, code string) bool {
	pgErr, ok := PgError(err)
	return ok && pgErr.Code == code
}

// IsUniqueViolation reports whether err is a PostgreSQL unique violation (23505),
// optionally restricted to one of the given constraint names.
func IsUniqueViolation(err error, constraints ...string) bool {
	return matchPgCodeAndConstraint(err, CodeUniqueViolation, constraints)
}

// IsForeignKeyViolation reports whether err is a PostgreSQL foreign-key violation (23503),
// optionally restricted to one of the given constraint names.
func IsForeignKeyViolation(err error, constraints ...string) bool {
	return matchPgCodeAndConstraint(err, CodeForeignKeyViolation, constraints)
}

// IsCheckViolation reports whether err is a PostgreSQL check-constraint violation (23514),
// optionally restricted to one of the given constraint names.
func IsCheckViolation(err error, constraints ...string) bool {
	return matchPgCodeAndConstraint(err, CodeCheckViolation, constraints)
}

// IsSerializationFailure reports whether err is a PostgreSQL serialization failure (40001).
func IsSerializationFailure(err error) bool {
	return IsPgCode(err, CodeSerializationFailure)
}

func matchPgCodeAndConstraint(err error, code string, constraints []string) bool {
	pgErr, ok := PgError(err)
	if !ok || pgErr.Code != code {
		return false
	}
	if len(constraints) == 0 {
		return true
	}
	for _, name := range constraints {
		if pgErr.ConstraintName == name {
			return true
		}
	}
	return false
}

// NullString converts an empty or whitespace-only string to nil for nullable SQL columns.
func NullString(s string) any {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return s
}

// MarshalJSONOr marshals v to JSON and returns fallback if marshaling fails.
func MarshalJSONOr(v any, fallback []byte) []byte {
	raw, err := json.Marshal(v)
	if err != nil {
		return fallback
	}
	return raw
}

// UnmarshalJSONOr decodes raw JSON into T and returns fallback on empty input or decode failure.
func UnmarshalJSONOr[T any](raw []byte, fallback T) T {
	if len(raw) == 0 {
		return fallback
	}
	var out T
	if err := json.Unmarshal(raw, &out); err != nil {
		return fallback
	}
	return out
}
