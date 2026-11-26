package pgtest

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/podgents/podgents/server/internal/store"
)

func TestWithDatabaseKeepsOtherParameters(t *testing.T) {
	cases := []struct {
		name string
		dsn  string
		want string
	}{
		{
			name: "url form",
			dsn:  "postgres://user:pw@127.0.0.1:5433/podgents?sslmode=disable&connect_timeout=5",
			want: "postgres://user:pw@127.0.0.1:5433/podgents__x?sslmode=disable&connect_timeout=5",
		},
		{
			name: "postgresql scheme",
			dsn:  "postgresql://u@localhost/base",
			want: "postgresql://u@localhost/podgents__x",
		},
		{
			name: "keyword form",
			dsn:  "host=127.0.0.1 port=5433 user=podgents dbname=podgents sslmode=disable",
			want: "host=127.0.0.1 port=5433 user=podgents dbname=podgents__x sslmode=disable",
		},
		{
			name: "keyword form without dbname",
			dsn:  "host=127.0.0.1 user=podgents sslmode=disable",
			want: "host=127.0.0.1 user=podgents sslmode=disable dbname=podgents__x",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := withDatabase(tc.dsn, "podgents__x")
			if err != nil {
				t.Fatalf("withDatabase: %v", err)
			}
			if got != tc.want {
				t.Fatalf("withDatabase = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestIsolatedName(t *testing.T) {
	if got := isolatedName("podgents", "podgents_t02_it"); got != "podgents__podgents_t02_it" {
		t.Fatalf("isolatedName = %q", got)
	}
	if got := isolatedName("podgents", "Store Test"); got != "podgents__store_test" {
		t.Fatalf("isolatedName must sanitize, got %q", got)
	}
	long := isolatedName(strings.Repeat("db", 40), "podgents_"+strings.Repeat("long", 20)+"_it")
	if len(long) > 63 {
		t.Fatalf("isolatedName length = %d, want <= 63", len(long))
	}
	if !strings.HasPrefix(long, "dbdb") || !strings.Contains(long, "__") {
		t.Fatalf("isolatedName must stay recognisable, got %q", long)
	}
}

// Each namespace uses its own database, so migrations and the agents table remain isolated.
func TestIsolatedNamespacesAreSeparateDatabases(t *testing.T) {
	first := DSN(t, "pgtest_ns_first")
	second := DSN(t, "pgtest_ns_second")
	if first == second {
		t.Fatalf("namespaces must not share a database: %q", first)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()

	for name, dsn := range map[string]string{"first": first, "second": second} {
		pool, err := pgxpool.New(ctx, dsn)
		if err != nil {
			t.Fatalf("%s: connect: %v", name, err)
		}
		if _, err := store.New(pool).MigrateUp(ctx); err != nil {
			pool.Close()
			t.Fatalf("%s: migrate: %v", name, err)
		}
		var applied, agents int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM schema_migrations`).Scan(&applied); err != nil {
			pool.Close()
			t.Fatalf("%s: count migrations: %v", name, err)
		}
		if err := pool.QueryRow(ctx, `
			SELECT count(*) FROM pg_class rel
			JOIN pg_namespace ns ON ns.oid = rel.relnamespace
			WHERE rel.relname = 'agents' AND ns.nspname NOT IN ('pg_catalog', 'information_schema')`).Scan(&agents); err != nil {
			pool.Close()
			t.Fatalf("%s: count agents relations: %v", name, err)
		}
		pool.Close()
		if applied == 0 {
			t.Fatalf("%s: no migration applied", name)
		}
		if agents != 1 {
			t.Fatalf("%s: agents relations in database = %d, want 1", name, agents)
		}
	}
}
