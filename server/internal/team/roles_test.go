package team

import (
	"errors"
	"testing"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

func TestNormalizeRoleWriteKeepsDelegablePoints(t *testing.T) {
	name, description, points, err := normalizeRoleWrite(RoleWrite{
		Name:             "  Release manager ",
		Description:      " ships releases ",
		PermissionPoints: []string{string(v1.PermAppRelease), string(v1.PermAppRelease), string(v1.PermAppLogs)},
	}, v1.PresetPermissionPoints(v1.RoleAdmin))
	if err != nil {
		t.Fatalf("valid role rejected: %v", err)
	}
	if name != "Release manager" || description != "ships releases" {
		t.Fatalf("trimmed role = %q / %q", name, description)
	}
	if len(points) != 2 || points[0] != string(v1.PermAppRelease) || points[1] != string(v1.PermAppLogs) {
		t.Fatalf("points = %v", points)
	}
}

func TestNormalizeRoleWriteRejectsOwnerOnlyPoints(t *testing.T) {
	_, _, _, err := normalizeRoleWrite(RoleWrite{
		Name:             "Owner",
		PermissionPoints: []string{string(v1.PermWorkspaceDelete)},
	}, v1.PresetPermissionPoints(v1.RoleSuperAdmin))
	var apiErr v1.APIError
	if !errors.As(err, &apiErr) || apiErr.Code != v1.ErrInvalidArgument || apiErr.Details["reason"] != "owner_only_permission" {
		t.Fatalf("owner-only point = %v, want invalid_argument/owner_only_permission", err)
	}
}

func TestNormalizeRoleWriteRejectsPointsAboveActor(t *testing.T) {
	_, _, _, err := normalizeRoleWrite(RoleWrite{
		Name:             "Infra",
		PermissionPoints: []string{string(v1.PermClusterCreate)},
	}, v1.PresetPermissionPoints(v1.RoleMember))
	var apiErr v1.APIError
	if !errors.As(err, &apiErr) || apiErr.Code != v1.ErrRoleRequired {
		t.Fatalf("member creating infra role = %v, want role_required", err)
	}
}

func TestRoleWithinActor(t *testing.T) {
	admin := v1.PresetPermissionPoints(v1.RoleAdmin)
	if !roleWithinPermissions([]string{string(v1.PermClusterCreate), string(v1.PermAppRelease)}, admin) {
		t.Fatal("admin must contain infrastructure and release points")
	}
	if roleWithinPermissions([]string{string(v1.PermWorkspaceDelete)}, admin) {
		t.Fatal("admin must not contain the workspace delete point")
	}
}

func TestEffectivePermissionsUsesPresetOrCustomPoints(t *testing.T) {
	preset := effectivePermissions(v1.RoleMember, "", nil)
	if len(preset) != len(v1.PresetPermissionPoints(v1.RoleMember)) {
		t.Fatalf("preset length = %d", len(preset))
	}
	custom := effectivePermissions(v1.RoleMember, "role-1", []string{string(v1.PermAppLogs)})
	if len(custom) != 1 || custom[0] != v1.PermAppLogs {
		t.Fatalf("custom points = %v", custom)
	}
}
