package migrations_test

import (
	"testing"

	"github.com/podgents/podgents/server/internal/migrations"
)

// TestMigrationsAreVersionedAndReversible verifies migration numbering, names, and reversibility.
func TestMigrationsAreVersionedAndReversible(t *testing.T) {
	all, err := migrations.Load()
	if err != nil {
		t.Fatalf("load migrations: %v", err)
	}
	if len(all) == 0 {
		t.Fatal("no migrations found")
	}
	expected := int64(1)
	for _, migration := range all {
		if migration.Version != expected {
			t.Errorf("migration versions must be contiguous from 1: got %d, want %d", migration.Version, expected)
		}
		expected++
		if migration.Name == "" {
			t.Errorf("migration %d: name required", migration.Version)
		}
		if migration.DownSQL == "" {
			t.Errorf("migration %d: every migration must be reversible", migration.Version)
		}
		if migration.Checksum == "" {
			t.Errorf("migration %d: checksum required", migration.Version)
		}
	}
	baseline := all[0]
	if baseline.Version != 1 {
		t.Fatalf("baseline version = %d", baseline.Version)
	}
	for _, table := range []string{
		"workspaces", "users", "workspace_members", "sessions",
		"event_journal", "operation_journal", "idempotency_keys",
	} {
		if !contains(baseline.UpSQL, "CREATE TABLE "+table+" (") {
			t.Errorf("baseline migration must create %s", table)
		}
	}
	// Isolation and ordering constraints must live in the baseline, not in per-module implementations.
	if !contains(baseline.UpSQL, "PRIMARY KEY (workspace_id, sequence)") {
		t.Error("event_journal needs (workspace_id, sequence) as its ordering key")
	}
	if !contains(baseline.UpSQL, "workspace_members_single_superadmin") ||
		!contains(baseline.UpSQL, "WHERE ((role = 'superadmin'::text) AND (removed_at IS NULL))") {
		t.Error("workspace_members must enforce a single active superadmin")
	}
	if !contains(baseline.DownSQL, "DROP TABLE IF EXISTS event_journal") {
		t.Error("down migration must drop the journal tables")
	}
}

func contains(haystack, needle string) bool {
	return len(needle) == 0 || (len(haystack) >= len(needle) && indexOf(haystack, needle) >= 0)
}

func indexOf(haystack, needle string) int {
	for i := 0; i+len(needle) <= len(haystack); i++ {
		if haystack[i:i+len(needle)] == needle {
			return i
		}
	}
	return -1
}
