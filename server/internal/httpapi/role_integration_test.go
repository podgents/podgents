package httpapi_test

import (
	"net/http"
	"strings"
	"testing"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// TestWorkspaceRoleRBAC covers custom role creation, assignment, immediate effect and deletion rules.
func TestWorkspaceRoleRBAC(t *testing.T) {
	env := newT02Env(t)

	owner := env.request(http.MethodPost, "/api/v1/auth/register", "",
		authBody("owner@example.dev", "correct horse battery", "Owner"))
	expectStatus(t, owner, http.StatusCreated, "register owner")
	ownerToken := str(owner.body, "token")

	member := env.request(http.MethodPost, "/api/v1/auth/register", "",
		authBody("member@example.dev", "correct horse battery", "Member"))
	expectStatus(t, member, http.StatusCreated, "register member")
	memberToken := str(member.body, "token")

	workspace := env.request(http.MethodPost, "/api/v1/workspaces", ownerToken, map[string]any{"name": "RBAC"})
	expectStatus(t, workspace, http.StatusCreated, "create workspace")
	workspaceID := str(workspace.body, "id")

	roles := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/roles", ownerToken, nil)
	expectStatus(t, roles, http.StatusOK, "list built-in roles")
	if strings.Count(string(roles.raw), `"builtin":true`) != 3 {
		t.Fatalf("built-in roles = %s", roles.raw)
	}

	releaseRole := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/roles", ownerToken, map[string]any{
		"name":              "发布员",
		"description":       "只负责发布与日志",
		"permission_points": []string{string(v1.PermAppRelease), string(v1.PermAppLogs)},
	})
	expectStatus(t, releaseRole, http.StatusCreated, "create custom role")
	roleID := str(releaseRole.body, "id")
	if roleID == "" || str(releaseRole.body, "name") != "发布员" {
		t.Fatalf("created role = %s", releaseRole.raw)
	}

	ownerOnly := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/roles", ownerToken, map[string]any{
		"name": "Owner only", "permission_points": []string{string(v1.PermWorkspaceDelete)},
	})
	expectStatus(t, ownerOnly, http.StatusBadRequest, "owner-only point must be rejected")
	expectCode(t, ownerOnly, "invalid_argument", "owner-only point")

	duplicate := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/roles", ownerToken, map[string]any{
		"name": "发布员", "permission_points": []string{},
	})
	expectStatus(t, duplicate, http.StatusConflict, "duplicate role name")

	invitation := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/invitations", ownerToken, map[string]any{
		"email": "member@example.dev", "role": "member", "role_id": roleID,
	})
	expectStatus(t, invitation, http.StatusCreated, "invite with custom role")

	accepted := env.request(http.MethodPost, "/api/v1/auth/invitations/accept", memberToken,
		map[string]any{"token": str(invitation.body, "token")})
	expectStatus(t, accepted, http.StatusCreated, "accept invitation")
	memberID := str(accepted.body, "user_id")
	if str(accepted.body, "role_id") != roleID || str(accepted.body, "role_name") != "发布员" {
		t.Fatalf("accepted custom role = %s", accepted.raw)
	}

	// The custom role replaces the member preset: app release points remain, topic creation does not.
	session := env.request(http.MethodGet, "/api/v1/auth/session", memberToken, nil)
	expectStatus(t, session, http.StatusOK, "member session")
	if !strings.Contains(string(session.raw), string(v1.PermAppRelease)) ||
		strings.Contains(string(session.raw), string(v1.PermTopicCreate)) {
		t.Fatalf("custom role permissions = %s", session.raw)
	}

	deniedTopic := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics", memberToken,
		map[string]any{"title": "custom role", "visibility": "public", "mode": "free"})
	expectStatus(t, deniedTopic, http.StatusForbidden, "custom role without topic.create")
	expectCode(t, deniedTopic, "role_required", "custom role without topic.create")

	deniedRole := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/roles", memberToken, map[string]any{
		"name": "Nope", "permission_points": []string{},
	})
	expectStatus(t, deniedRole, http.StatusForbidden, "custom role without role.manage")
	expectCode(t, deniedRole, "role_required", "custom role without role.manage")

	// A role assigner cannot demote a member whose current role holds points outside their own set.
	assignerRole := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/roles", ownerToken, map[string]any{
		"name": "成员分配员", "permission_points": []string{string(v1.PermMemberRole)},
	})
	expectStatus(t, assignerRole, http.StatusCreated, "create role assigner")
	assigner := env.request(http.MethodPost, "/api/v1/auth/register", "",
		authBody("assigner@example.dev", "correct horse battery", "Assigner"))
	expectStatus(t, assigner, http.StatusCreated, "register assigner")
	assignerToken := str(assigner.body, "token")
	assignerInvite := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/invitations", ownerToken, map[string]any{
		"email": "assigner@example.dev", "role": "member", "role_id": str(assignerRole.body, "id"),
	})
	expectStatus(t, assignerInvite, http.StatusCreated, "invite role assigner")
	env.request(http.MethodPost, "/api/v1/auth/invitations/accept", assignerToken,
		map[string]any{"token": str(assignerInvite.body, "token")})

	deniedDemote := env.request(http.MethodPut, "/api/v1/workspaces/"+workspaceID+"/members/"+memberID+"/role",
		assignerToken, map[string]any{"role": "member"})
	expectStatus(t, deniedDemote, http.StatusForbidden, "assigner cannot demote a wider role")
	expectCode(t, deniedDemote, "role_required", "assigner cannot demote a wider role")

	inUse := env.request(http.MethodDelete, "/api/v1/workspaces/"+workspaceID+"/roles/"+roleID, ownerToken, nil)
	expectStatus(t, inUse, http.StatusConflict, "role in use")
	expectCode(t, inUse, "conflict", "role in use")

	backToMember := env.request(http.MethodPut, "/api/v1/workspaces/"+workspaceID+"/members/"+memberID+"/role",
		ownerToken, map[string]any{"role": "member"})
	expectStatus(t, backToMember, http.StatusOK, "assign built-in member")
	if str(backToMember.body, "role_id") != "" {
		t.Fatalf("built-in role must clear role_id: %s", backToMember.raw)
	}

	deleted := env.request(http.MethodDelete, "/api/v1/workspaces/"+workspaceID+"/roles/"+roleID, ownerToken, nil)
	expectStatus(t, deleted, http.StatusNoContent, "delete unused role")

	allowedTopic := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics", memberToken,
		map[string]any{"title": "built-in role", "visibility": "public", "mode": "free",
			"first_message": map[string]any{"body": "hello"}})
	expectStatus(t, allowedTopic, http.StatusCreated, "member preset restored")
}
