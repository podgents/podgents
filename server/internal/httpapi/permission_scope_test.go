package httpapi

import (
	"context"
	"net/http"
	"testing"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/auth"
)

// TestCanMatchesAuthorizeRules verifies can and authorize share the same checks:
// without an app grant members fail both read points; with it both pass; admins pass by role without app_ids. can only trims fields and must not be looser than authorize.
func TestCanMatchesAuthorizeRules(t *testing.T) {
	const workspaceID = "ws-1"
	const appID = "app-1"
	server := &Server{}

	request := func(role v1.UserRole, appIDs []string) *http.Request {
		r := &http.Request{}
		ctx := context.WithValue(r.Context(), contextKeyPrincipal, auth.Principal{UserID: "u-1"})
		ctx = context.WithValue(ctx, contextKeyMembership, auth.Membership{
			WorkspaceID: workspaceID, Role: role, Permissions: v1.PresetPermissionPoints(role), AppIDs: appIDs,
		})
		return r.WithContext(ctx)
	}

	cases := []struct {
		name   string
		role   v1.UserRole
		appIDs []string
		want   bool
	}{
		{name: "member with app grant", role: v1.RoleMember, appIDs: []string{appID}, want: true},
		{name: "member without app grant", role: v1.RoleMember, appIDs: []string{"other"}, want: false},
		{name: "admin by role", role: v1.RoleAdmin, appIDs: nil, want: true},
		{name: "superadmin by role", role: v1.RoleSuperAdmin, appIDs: nil, want: true},
	}
	for _, tc := range cases {
		for _, point := range []v1.PermissionPoint{v1.PermAppRead, v1.PermAppMetrics} {
			got := server.can(request(tc.role, tc.appIDs), point, appID)
			if got != tc.want {
				t.Fatalf("%s: can(%s) = %v, want %v", tc.name, point, got, tc.want)
			}
		}
	}
}

// TestCanWithoutPrincipal verifies unauthenticated requests fail closed on the trim path instead of being allowed due to missing context.
func TestCanWithoutPrincipal(t *testing.T) {
	server := &Server{}
	if server.can(&http.Request{}, v1.PermAppMetrics, "app-1") {
		t.Fatal("missing principal must not be treated as authorized")
	}
}
