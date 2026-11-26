package notification

import "testing"

func TestMachineLinkOnlyForWorkspaceMachines(t *testing.T) {
	for _, kind := range []string{"user", "desktop"} {
		if got := machineLink(kind, "machine-1"); got != "infra/machines/machine-1" {
			t.Fatalf("%s machine link = %q", kind, got)
		}
	}
	if got := machineLink("official", "machine-1"); got != "" {
		t.Fatalf("official machine has no workspace page, link = %q", got)
	}
}
