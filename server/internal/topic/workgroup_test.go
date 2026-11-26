package topic

import "testing"

// TestGroupMemberAvailable aligns roster availability with usage eligibility: a private
// agent owned by another member is not usable, while the owner and public agents are.
func TestGroupMemberAvailable(t *testing.T) {
	const (
		workspace = "workspace-1"
		viewer    = "user-viewer"
		other     = "user-other"
	)
	cases := []struct {
		name       string
		enabled    bool
		visibility string
		owner      string
		want       bool
	}{
		{"public enabled", true, "public", other, true},
		{"public disabled", false, "public", other, false},
		{"private owned by viewer", true, "private", viewer, true},
		{"private owned by another member", true, "private", other, false},
	}
	for _, tc := range cases {
		if got := groupMemberAvailable(workspace, viewer, tc.owner, tc.visibility, tc.enabled); got != tc.want {
			t.Errorf("%s: available = %v, want %v", tc.name, got, tc.want)
		}
	}
}
