package notification

import (
	"strings"
	"testing"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

func TestCatalogTypesBelongToKnownCategories(t *testing.T) {
	categories := map[string]bool{}
	for _, category := range Categories {
		if categories[category.Key] {
			t.Fatalf("duplicate category %q", category.Key)
		}
		categories[category.Key] = true
	}
	// Success receipts are opt-in; the conversation or incident summary already carries the outcome.
	optIn := map[string]bool{
		TypeRunSucceeded:       true,
		TypeOpsActionCompleted: true,
	}
	seen := map[string]bool{}
	for _, item := range Types {
		if seen[item.Key] {
			t.Fatalf("duplicate type %q", item.Key)
		}
		seen[item.Key] = true
		if !categories[item.Category] {
			t.Fatalf("type %q has unknown category %q", item.Key, item.Category)
		}
		if item.Severity != "info" && item.Severity != "success" && item.Severity != "warning" && item.Severity != "error" {
			t.Fatalf("type %q has invalid severity %q", item.Key, item.Severity)
		}
		if want := !optIn[item.Key]; item.DefaultEnabled != want {
			t.Fatalf("type %q default enabled = %v, want %v", item.Key, item.DefaultEnabled, want)
		}
	}
}

func TestTemplatesRenderForEveryCatalogType(t *testing.T) {
	meta := map[string]any{
		"agent_name": "Forge", "topic_title": "Ship the release",
		"machine_name": "studio", "hostname": "studio.local", "platform": "darwin/arm64",
		"app_name": "web", "environment_name": "staging", "state": "failed", "decision": "rejected",
	}
	for _, item := range Types {
		for _, locale := range []string{"zh-CN", "en"} {
			if title := renderTitle(locale, item.Key, meta); title == "" || title == item.Key {
				t.Fatalf("%s title for %s = %q", locale, item.Key, title)
			}
		}
	}
}

func TestTemplatesDoNotExposeRawMachineValues(t *testing.T) {
	for _, locale := range []string{"zh-CN", "en"} {
		body := renderBody(locale, TypeMachineConnectFail, map[string]any{"reason": "checksum_mismatch"})
		if body == "" || strings.Contains(body, "checksum_mismatch") {
			t.Fatalf("%s connect failure body = %q", locale, body)
		}
		if body := renderBody(locale, TypeBuildFinished, map[string]any{"state": "failed", "error": "exit status 1"}); body != "" {
			t.Fatalf("%s build failure body = %q", locale, body)
		}
	}
}

func TestBuildPreferencesUsesStoredOverrides(t *testing.T) {
	items := buildPreferences("en", map[string]bool{TypeRunFailed: false})
	total := 0
	found := false
	for _, category := range items {
		for _, item := range category.Types {
			total++
			if item.Type == TypeRunFailed {
				found = true
				if item.Enabled {
					t.Fatal("stored opt-out was ignored")
				}
			}
		}
	}
	if total != len(Types) || !found {
		t.Fatalf("preferences total = %d, found run failed = %v", total, found)
	}
}

func TestUniqueIDsKeepsOrderAndDropsEmpty(t *testing.T) {
	got := uniqueIDs([]string{"a", "b", "a", " ", "c"})
	if len(got) != 3 || got[0] != "a" || got[1] != "b" || got[2] != "c" {
		t.Fatalf("uniqueIDs = %#v", got)
	}
}

func TestLocalizedPermissionLabelCoversEveryContractSpec(t *testing.T) {
	specs := v1.PermissionSpecs()
	if len(specs) == 0 {
		t.Fatal("expected contract permission specs")
	}
	for _, spec := range specs {
		point := string(spec.Point)
		for _, locale := range []string{"zh-CN", "en"} {
			got := LocalizedPermissionLabel(locale, point, "")
			if got == "" || strings.Contains(got, point) || strings.Contains(got, spec.LabelKey) {
				t.Fatalf("locale=%s point=%s label=%q must be a friendly localized label", locale, point, got)
			}
			title := renderTitle(locale, TypeOpsActionCompleted, map[string]any{
				"agent_name":       "Sentinel",
				"permission_point": point,
				"object_name":      "edge-01",
			})
			if strings.Contains(title, point) {
				t.Fatalf("locale=%s title leaked raw permission point %s: %q", locale, point, title)
			}
		}
	}
}

func TestCancelledIncidentOutcomeTitle(t *testing.T) {
	meta := map[string]any{"agent_name": "Sentinel", "object_name": "edge-01", "state": "cancelled"}
	for _, locale := range []string{"zh-CN", "en"} {
		title := renderTitle(locale, TypeOpsIncidentCompleted, meta)
		if !strings.Contains(title, "取消") && !strings.Contains(title, "cancel") {
			t.Fatalf("%s cancelled outcome title = %q", locale, title)
		}
	}
}

func TestCancelledIncidentOutcomeBodyReportsExecutedActions(t *testing.T) {
	meta := map[string]any{"incident_title": "High CPU", "state": "cancelled", "actions_count": 3}
	for locale, want := range map[string]string{"zh-CN": "已执行 3 项操作", "en": "3 actions executed"} {
		body := renderBody(locale, TypeOpsIncidentCompleted, meta)
		if !strings.Contains(body, "High CPU") || !strings.Contains(body, want) {
			t.Fatalf("%s cancelled outcome body = %q", locale, body)
		}
	}
	meta["actions_count"] = 0
	for _, locale := range []string{"zh-CN", "en"} {
		if body := renderBody(locale, TypeOpsIncidentCompleted, meta); strings.Contains(body, "0") {
			t.Fatalf("%s cancelled outcome body reports zero actions: %q", locale, body)
		}
	}
}
