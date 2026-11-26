package registration

import (
	"os"
	"testing"
	"time"
)

func TestStorePersistsIndependentRegistrations(t *testing.T) {
	store := New(t.TempDir())
	now := time.Now().UTC()
	first := Registration{
		WorkspaceID: "ws-a", MachineID: "machine-a", ControlPlaneURL: "https://a.example",
		MachineToken: "secret-token-a", EnrolledAt: now, HeartbeatIntervalSeconds: 30, State: "active",
	}
	second := Registration{
		WorkspaceID: "ws-b", MachineID: "machine-b", ControlPlaneURL: "https://b.example",
		MachineToken: "secret-token-b", EnrolledAt: now, HeartbeatIntervalSeconds: 30, State: "active",
	}
	if err := store.Upsert(first); err != nil {
		t.Fatal(err)
	}
	if err := store.Upsert(second); err != nil {
		t.Fatal(err)
	}
	items, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 || items[0].WorkspaceID != "ws-a" || items[1].WorkspaceID != "ws-b" {
		t.Fatalf("unexpected registrations: %+v", items)
	}

	info, err := os.Stat(store.Path())
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("registration file mode = %o, want 600", info.Mode().Perm())
	}

	// Redacted summaries must not contain tokens.
	public := Redacted(items)
	for _, item := range public {
		for _, value := range item {
			if text, ok := value.(string); ok && text == "secret-token-a" {
				t.Fatal("redacted registration leaked machine token")
			}
		}
	}

	// Removing one workspace does not affect another.
	if err := store.Remove("ws-a"); err != nil {
		t.Fatal(err)
	}
	items, _ = store.Load()
	if len(items) != 1 || items[0].WorkspaceID != "ws-b" {
		t.Fatalf("removing ws-a must keep ws-b: %+v", items)
	}

	// Upsert replaces entries for the same workspace.
	items[0].State = "unreachable"
	if err := store.Upsert(items[0]); err != nil {
		t.Fatal(err)
	}
	items, _ = store.Load()
	if len(items) != 1 || items[0].State != "unreachable" {
		t.Fatalf("upsert should replace the same workspace: %+v", items)
	}
}

func TestUpdateOnlyTouchesTarget(t *testing.T) {
	store := New(t.TempDir())
	for _, id := range []string{"ws-a", "ws-b"} {
		if err := store.Upsert(Registration{WorkspaceID: id, MachineToken: "token-" + id}); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Update("ws-a", func(item *Registration) { item.State = "unreachable" }); err != nil {
		t.Fatal(err)
	}
	items, _ := store.Load()
	if items[0].State != "unreachable" || items[1].State != "" {
		t.Fatalf("update leaked to other registration: %+v", items)
	}
}

func TestSanitizeErrorRemovesToken(t *testing.T) {
	message := "request failed: Bearer super-secret-token"
	sanitized := SanitizeError(message, "super-secret-token")
	if sanitized == message || sanitized == "" {
		t.Fatalf("token must be redacted, got %q", sanitized)
	}
}

