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
	if found["build-target set"] != string(v1.PermMachineConnect) {
		t.Fatalf("build-target set point = %q", found["build-target set"])
	}
	if found["alert rule list"] != string(v1.PermInfraRead) {
		t.Fatalf("alert rule list point = %q", found["alert rule list"])
	}
	if found["alert rule create"] != string(v1.PermAlertManage) {
		t.Fatalf("alert rule create point = %q", found["alert rule create"])
	}
	if found["alert event ack"] != string(v1.PermAlertRespond) {
		t.Fatalf("alert event ack point = %q", found["alert event ack"])
	}
	if found["alert silence create"] != string(v1.PermAlertManage) {
		t.Fatalf("alert silence create point = %q", found["alert silence create"])
	}
	if found["alert channel update"] != string(v1.PermAlertManage) {
		t.Fatalf("alert channel update point = %q", found["alert channel update"])
	}
	if found["ops incident list"] != string(v1.PermInfraRead) {
		t.Fatalf("ops incident list point = %q", found["ops incident list"])
	}
	if found["cluster k8s apply"] != string(v1.PermNodeManage) {
		t.Fatalf("cluster k8s apply point = %q", found["cluster k8s apply"])
	}
	if found["skill check-updates"] != string(v1.PermSkillManage) {
		t.Fatalf("skill check-updates point = %q", found["skill check-updates"])
	}
	if found["login"] != "" {
		t.Fatalf("login must not claim a permission point, got %q", found["login"])
	}
}
