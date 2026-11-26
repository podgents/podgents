package main

import (
	"testing"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// TestCommandPointsAreKnown verifies the mapping table only references real permission points,
// so the CLI cannot invent a point the server does not know.
func TestCommandPointsAreKnown(t *testing.T) {
	known := map[string]bool{}
	for _, point := range v1.PermissionPoints() {
		known[string(point)] = true
	}
	for command, point := range commandPoints {
		if !known[string(point)] {
			t.Fatalf("command %q maps to unknown permission point %q", command, point)
		}
	}
}

// TestCommandPointsExistInTable verifies mapped commands exist in the command table,
// so docs and help never reference a missing command.
func TestCommandPointsExistInTable(t *testing.T) {
	paths := map[string]bool{}
	for _, spec := range commandTable() {
		key := ""
		for index, part := range spec.Path {
			if index > 0 {
				key += " "
			}
			key += part
		}
		paths[key] = true
	}
	for command := range commandPoints {
		if !paths[command] {
			t.Fatalf("mapped command %q is not in the command table", command)
		}
	}
}

// TestCatalogEntriesCarryPermissionPoint verifies every command in help --output json
// carries permission_point (an explicit empty string when there is none).
func TestCatalogEntriesCarryPermissionPoint(t *testing.T) {
	found := map[string]string{}
	for _, spec := range commandTable() {
		entry := catalogEntry(spec)
		path, _ := entry["path"].(string)
		point, ok := entry["permission_point"].(string)
		if !ok {
			t.Fatalf("command %q catalog entry has no permission_point field", path)
		}
		found[path] = point
	}
	if found["app restart"] != string(v1.PermAppRestart) {
		t.Fatalf("app restart point = %q", found["app restart"])
	}
	if found["stats overview"] != string(v1.PermStatsRead) {
		t.Fatalf("stats overview point = %q", found["stats overview"])
	}
	if found["login"] != "" {
		t.Fatalf("login must not claim a permission point, got %q", found["login"])
	}
}
