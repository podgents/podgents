// Package pgtest provides isolated environments for integration tests that need a real PostgreSQL.
//
// Isolation is per database, not per schema: migrations may inspect catalog tables across the whole
// database while DDL resolves names through search_path, so a same-named table in another schema can
// change what a migration sees or drops. Each test namespace therefore gets its own database that
// holds only its own objects, and migrations can run repeatedly.
package pgtest

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// EnvVar is the admin connection string for integration test databases; the database it points to is used only to create and drop test databases.
const EnvVar = "PODGENTS_TEST_DATABASE_URL"

// databaseNotice is the actionable hint shown when the role lacks database creation privileges.
const databaseNotice = "the integration test role must be able to CREATE/DROP DATABASE " +
	"(GRANT CREATEDB TO <role>), because each test namespace runs in its own database"

var (
	mu       sync.Mutex
	prepared = map[string]bool{}
)

// DSN returns the connection string for the database dedicated to the test namespace name.
//
// The database is named <admin database>__<name> and is rebuilt on first use in this
// process, so every run starts from a clean schema and leftover state from a previous
// failure cannot change results. Skips the test when EnvVar is unset.
func DSN(t *testing.T, name string) string {
	t.Helper()
	base := os.Getenv(EnvVar)
	if base == "" {
		t.Skipf("skipped: %s is not set; PostgreSQL integration tests need a real database", EnvVar)
	}
	dsn, err := prepare(base, name)
	if err != nil {
		t.Fatalf("prepare isolated database for %q: %v", name, err)
	}
	return dsn
}

// prepare ensures the dedicated database behind dsn is ready (rebuilt once per database per process).
func prepare(base, name string) (string, error) {
	cfg, err := pgx.ParseConfig(base)
	if err != nil {
		return "", fmt.Errorf("parse %s: %w", EnvVar, err)
	}
	database := isolatedName(cfg.Database, name)
	dsn, err := withDatabase(base, database)
	if err != nil {
		return "", err
	}

	mu.Lock()
	defer mu.Unlock()
	if prepared[dsn] {
		return dsn, nil
	}
	if err := resetDatabase(cfg, database); err != nil {
		return "", err
	}
	prepared[dsn] = true
	return dsn, nil
}

// resetDatabase rebuilds the dedicated database: drops connections left by a previous run, then creates an empty database.
func resetDatabase(cfg *pgx.ConnConfig, database string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return fmt.Errorf("connect %s: %w", cfg.Database, err)
	}
	defer func() { _ = conn.Close(ctx) }()

	quoted := pgx.Identifier{database}.Sanitize()
	// PostgreSQL 13+ supports WITH (FORCE) to drop leftover connections; older versions fall back to a plain DROP.
	if _, err := conn.Exec(ctx, "DROP DATABASE IF EXISTS "+quoted+" WITH (FORCE)"); err != nil {
		if _, plain := conn.Exec(ctx, "DROP DATABASE IF EXISTS "+quoted); plain != nil {
			return withNotice(fmt.Errorf("drop database %s: %w", database, plain))
		}
	}
	if _, err := conn.Exec(ctx, "CREATE DATABASE "+quoted); err != nil {
		return withNotice(fmt.Errorf("create database %s: %w", database, err))
	}
	return nil
}

// withNotice appends the required privilege to permission errors instead of leaving only a SQLSTATE.
func withNotice(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "42501" {
		return fmt.Errorf("%w (%s)", err, databaseNotice)
	}
	return err
}

// isolatedName builds the dedicated database name from the admin database name and test namespace (63-byte identifier limit).
func isolatedName(base, name string) string {
	prefix := sanitize(base)
	suffix := sanitize(name)
	out := prefix + "__" + suffix
	if len(out) <= 63 {
		return out
	}
	sum := sha256.Sum256([]byte(name))
	hashed := hex.EncodeToString(sum[:4])
	keep := 63 - len(hashed) - 2 - 1
	if keep < 1 {
		keep = 1
	}
	if len(prefix) > keep {
		prefix = prefix[:keep]
	}
	return prefix + "__" + hashed
}

var identifierUnsafe = regexp.MustCompile(`[^a-z0-9_]+`)

// sanitize reduces name to a safe lowercase identifier fragment.
func sanitize(name string) string {
	out := identifierUnsafe.ReplaceAllString(strings.ToLower(name), "_")
	out = strings.Trim(out, "_")
	if out == "" {
		return "it"
	}
	return out
}

var keywordDBName = regexp.MustCompile(`(?i)(^|\s)dbname\s*=\s*("[^"]*"|'[^']*'|\S+)`)

// withDatabase replaces only the database name in the DSN, keeping all other parameters (sslmode, timeouts, etc.) unchanged.
func withDatabase(dsn, database string) (string, error) {
	if parsed, err := url.Parse(dsn); err == nil && (parsed.Scheme == "postgres" || parsed.Scheme == "postgresql") {
		parsed.Path = "/" + database
		return parsed.String(), nil
	}
	if keywordDBName.MatchString(dsn) {
		return keywordDBName.ReplaceAllString(dsn, "${1}dbname="+database), nil
	}
	if strings.TrimSpace(dsn) == "" {
		return "", fmt.Errorf("%s is empty", EnvVar)
	}
	return strings.TrimSpace(dsn) + " dbname=" + database, nil
}
