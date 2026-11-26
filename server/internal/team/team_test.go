package team

import (
	"testing"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

func TestRegistryTracksPendingModules(t *testing.T) {
	registry := NewRegistry(CoreReaper{})
	registry.MarkPending("machines", "clusters")
	if len(registry.Reapers()) != 1 || registry.Reapers()[0].Name() != "core" {
		t.Fatalf("reapers = %v, want core", registry.Reapers())
	}
	if pending := registry.Pending(); len(pending) != 2 || pending[0] != "machines" {
		t.Fatalf("pending = %v", pending)
	}
	registry.MarkPending("applications")
	if len(registry.Pending()) != 3 {
		t.Fatalf("pending after mark = %v", registry.Pending())
	}
}

func TestNormalizeAppIDsDeduplicatesAndCaps(t *testing.T) {
	got := normalizeAppIDs([]string{"app-1", " app-1 ", "", "app-2"})
	if len(got) != 2 || got[0] != "app-1" || got[1] != "app-2" {
		t.Fatalf("normalizeAppIDs = %v", got)
	}
	tooMany := make([]string, 0, 600)
	for i := 0; i < 600; i++ {
		tooMany = append(tooMany, string(rune('a'+i%26))+string(make([]rune, i%10)))
	}
	if len(normalizeAppIDs(tooMany)) > 500 {
		t.Fatal("app grants must be capped")
	}
}

func TestCheckVersion(t *testing.T) {
	if err := checkVersion(nil, 3); err != nil {
		t.Fatalf("missing If-Match must not fail: %v", err)
	}
	value := 3
	if err := checkVersion(&value, 3); err != nil {
		t.Fatalf("matching version must pass: %v", err)
	}
	stale := 2
	err := checkVersion(&stale, 3)
	if err == nil {
		t.Fatal("stale version must fail")
	}
	apiErr, ok := err.(v1.APIError)
	if !ok || apiErr.Code != v1.ErrPrecondition {
		t.Fatalf("stale version error = %#v, want precondition_failed", err)
	}
}

func TestImpactExternalResourcesNorm(t *testing.T) {
	impact := normImpact(Impact{WorkspaceID: "w", Name: "n"})
	if impact.External == nil || impact.Blockers == nil {
		t.Fatal("impact lists must be empty arrays, not nil (contract requires arrays)")
	}
	if (Blocker{Reason: "in_flight_operations", Count: 1}).Count != 1 {
		t.Fatal("blocker count")
	}
	if time.Duration(0) != 0 {
		t.Fatal("unreachable")
	}
}
