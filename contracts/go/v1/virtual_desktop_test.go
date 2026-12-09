package v1

import (
	"encoding/json"
	"testing"
)

func TestVirtualDesktopPoolConfigActiveInstanceIDsJSON(t *testing.T) {
	// Empty non-nil ActiveInstanceIDs must serialize as [] so daemons reconcile all orphaned instances.
	empty := VirtualDesktopPoolConfig{
		VirtualDesktopPoolSettings: DefaultVirtualDesktopPoolSettings(),
		Revision:                   2,
		ActiveInstanceIDs:          []string{},
	}
	raw, err := json.Marshal(empty)
	if err != nil {
		t.Fatalf("marshal empty ActiveInstanceIDs: %v", err)
	}
	var decoded VirtualDesktopPoolConfig
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal empty ActiveInstanceIDs: %v", err)
	}
	if decoded.ActiveInstanceIDs == nil || len(decoded.ActiveInstanceIDs) != 0 {
		t.Fatalf("expected non-nil empty ActiveInstanceIDs after round-trip, got %#v (raw=%s)", decoded.ActiveInstanceIDs, string(raw))
	}

	// Nil ActiveInstanceIDs remains nil after round-trip so callers without reconciliation context skip cleanup.
	unset := VirtualDesktopPoolConfig{
		VirtualDesktopPoolSettings: DefaultVirtualDesktopPoolSettings(),
		Revision:                   1,
	}
	rawNil, err := json.Marshal(unset)
	if err != nil {
		t.Fatalf("marshal nil ActiveInstanceIDs: %v", err)
	}
	var decodedNil VirtualDesktopPoolConfig
	if err := json.Unmarshal(rawNil, &decodedNil); err != nil {
		t.Fatalf("unmarshal nil ActiveInstanceIDs: %v", err)
	}
	if decodedNil.ActiveInstanceIDs != nil {
		t.Fatalf("expected nil ActiveInstanceIDs after round-trip, got %#v", decodedNil.ActiveInstanceIDs)
	}
}
