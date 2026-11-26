package agent

import (
	"errors"
	"testing"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// Authorization follows the user: members can only grant points their own role can perform directly;
// self-granting does not unlock admin points.

func TestRequireGrantableRejectsAboveRole(t *testing.T) {
	member := []string{string(v1.PermAppRelease), string(v1.PermTopicMessage)}
	if err := requireGrantable(v1.PresetPermissionPoints(v1.RoleMember), member); err != nil {
		t.Fatalf("member grantable points rejected: %v", err)
	}
	err := requireGrantable(v1.PresetPermissionPoints(v1.RoleMember), []string{string(v1.PermWorkspaceDelete)})
	var apiErr v1.APIError
	if !errors.As(err, &apiErr) || apiErr.Code != v1.ErrRoleRequired {
		t.Fatalf("member granting an admin point = %v, want role_required", err)
	}
	if details := apiErr.Details; details["permission_point"] != string(v1.PermWorkspaceDelete) {
		t.Fatalf("rejection must name the point: %v", details)
	}
	// Admins can grant admin points to themselves, but not superadmin points.
	if err := requireGrantable(v1.PresetPermissionPoints(v1.RoleAdmin), []string{string(v1.PermAgentManageAny)}); err != nil {
		t.Fatalf("admin must be able to grant admin points: %v", err)
	}
	if err := requireGrantable(v1.PresetPermissionPoints(v1.RoleAdmin), []string{string(v1.PermWorkspaceSettings)}); err == nil {
		t.Fatal("admin must not be able to grant superadmin points")
	}
}

func TestRequireGrantableRejectsUnknownPoint(t *testing.T) {
	err := requireGrantable(v1.PresetPermissionPoints(v1.RoleSuperAdmin), []string{"app.release.everything"})
	var apiErr v1.APIError
	if !errors.As(err, &apiErr) || apiErr.Code != v1.ErrInvalidArgument {
		t.Fatalf("unknown point = %v, want invalid_argument", err)
	}
}

func TestGrantablePointsFollowRole(t *testing.T) {
	member := grantablePoints(v1.PresetPermissionPoints(v1.RoleMember))
	superadmin := grantablePoints(v1.PresetPermissionPoints(v1.RoleSuperAdmin))
	if len(member) == 0 || len(member) >= len(superadmin) {
		t.Fatalf("member grantable = %d, superadmin = %d", len(member), len(superadmin))
	}
	for _, point := range member {
		spec, ok := v1.PermissionSpecFor(v1.PermissionPoint(point))
		if !ok || spec.MinUserRole != v1.RoleMember {
			t.Fatalf("member grantable contains %s (min role %s)", point, spec.MinUserRole)
		}
	}
}
