package httpapi_test

import (
	"net/http"
	"strings"
	"testing"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// TestShareLinkInvitations covers workspace share links: anyone signed in can preview and
// join through the same link until it is revoked, while email invitations keep their single-use
// and matching-email rules.
func TestShareLinkInvitations(t *testing.T) {
	env := newT02Env(t)

	register := func(email, name string) (token, id string) {
		t.Helper()
		resp := env.request(http.MethodPost, "/api/v1/auth/register", "", authBody(email, "correct horse battery", name))
		expectStatus(t, resp, http.StatusCreated, "register "+email)
		return str(resp.body, "token"), str(resp.body["user"].(map[string]any), "id")
	}

	ownerToken, _ := register("owner@example.dev", "Owner")
	secondToken, _ := register("second@example.dev", "Second")
	thirdToken, _ := register("third@example.dev", "Third")
	fourthToken, _ := register("fourth@example.dev", "Fourth")
	fifthToken, _ := register("fifth@example.dev", "Fifth")

	created := env.request(http.MethodPost, "/api/v1/workspaces", ownerToken, map[string]any{"name": "Shared"})
	expectStatus(t, created, http.StatusCreated, "create workspace")
	workspaceID := str(created.body, "id")

	link := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/invitations", ownerToken, map[string]any{"role": "member"})
	expectStatus(t, link, http.StatusCreated, "create share link")
	linkToken := str(link.body, "token")
	if !strings.HasPrefix(linkToken, "ts_inv_") {
		t.Fatalf("link token = %q, want ts_inv_ prefix", linkToken)
	}
	if _, hasEmail := link.body["email"]; hasEmail {
		t.Fatalf("share link response must not carry an email: %s", link.raw)
	}
	linkID := str(link.body, "id")

	preview := env.request(http.MethodGet, "/api/v1/auth/invitations/preview?token="+linkToken, "", nil)
	expectStatus(t, preview, http.StatusOK, "preview share link")
	if str(preview.body, "workspace_id") != workspaceID || str(preview.body, "workspace_name") != "Shared" {
		t.Fatalf("preview workspace = %s", preview.raw)
	}
	if str(preview.body, "kind") != "link" || str(preview.body, "role") != "member" || str(preview.body, "invited_by_name") != "Owner" {
		t.Fatalf("preview fields = %s", preview.raw)
	}

	for _, token := range []string{secondToken, thirdToken} {
		accepted := env.request(http.MethodPost, "/api/v1/auth/invitations/accept", token, map[string]any{"token": linkToken})
		expectStatus(t, accepted, http.StatusCreated, "accept share link")
		if str(accepted.body, "role") != "member" {
			t.Fatalf("joined role = %s", accepted.raw)
		}
	}

	// The link stays pending and usable after each acceptance.
	afterAccept := env.request(http.MethodGet, "/api/v1/auth/invitations/preview?token="+linkToken, "", nil)
	expectStatus(t, afterAccept, http.StatusOK, "preview after acceptance")
	listed := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/invitations", ownerToken, nil)
	expectStatus(t, listed, http.StatusOK, "list invitations")
	if strings.Contains(string(listed.raw), linkToken) {
		t.Fatal("invitation list must never expose the token")
	}
	if !strings.Contains(string(listed.raw), linkID) {
		t.Fatalf("share link must stay pending in the list: %s", listed.raw)
	}

	// Accepting a share link while already a member is a no-op.
	again := env.request(http.MethodPost, "/api/v1/auth/invitations/accept", secondToken, map[string]any{"token": linkToken})
	expectStatus(t, again, http.StatusCreated, "accept share link again")

	// Email invitations keep the matching-email and single-use rules.
	emailInvite := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/invitations", ownerToken, map[string]any{
		"email": "fourth@example.dev", "role": "member",
	})
	expectStatus(t, emailInvite, http.StatusCreated, "create email invitation")
	emailToken := str(emailInvite.body, "token")
	emailPreview := env.request(http.MethodGet, "/api/v1/auth/invitations/preview?token="+emailToken, "", nil)
	expectStatus(t, emailPreview, http.StatusOK, "preview email invitation")
	if str(emailPreview.body, "kind") != "email" {
		t.Fatalf("email invitation preview = %s", emailPreview.raw)
	}
	mismatch := env.request(http.MethodPost, "/api/v1/auth/invitations/accept", thirdToken, map[string]any{"token": emailToken})
	expectCode(t, mismatch, "invitation_invalid", "email invitation rejects another account")
	emailAccepted := env.request(http.MethodPost, "/api/v1/auth/invitations/accept", fourthToken, map[string]any{"token": emailToken})
	expectStatus(t, emailAccepted, http.StatusCreated, "accept email invitation")
	emailReplay := env.request(http.MethodPost, "/api/v1/auth/invitations/accept", fourthToken, map[string]any{"token": emailToken})
	expectCode(t, emailReplay, "invitation_invalid", "email invitation is single use")

	// Revoking the share link stops further joins and hides its preview.
	revoked := env.request(http.MethodDelete, "/api/v1/workspaces/"+workspaceID+"/invitations/"+linkID, ownerToken, nil)
	expectStatus(t, revoked, http.StatusNoContent, "revoke share link")
	revokedPreview := env.request(http.MethodGet, "/api/v1/auth/invitations/preview?token="+linkToken, "", nil)
	expectCode(t, revokedPreview, "invitation_invalid", "revoked share link preview")
	revokedAccept := env.request(http.MethodPost, "/api/v1/auth/invitations/accept", fifthToken, map[string]any{"token": linkToken})
	expectCode(t, revokedAccept, "invitation_invalid", "revoked share link acceptance")

	if strings.Contains(env.logs.String(), linkToken) || strings.Contains(env.logs.String(), emailToken) {
		t.Fatal("invitation tokens must not be written to logs")
	}
}

// TestShareLinkCustomRole keeps a custom role on the reusable link and shows its name before joining.
func TestShareLinkCustomRole(t *testing.T) {
	env := newT02Env(t)

	owner := env.request(http.MethodPost, "/api/v1/auth/register", "",
		authBody("link-owner@example.dev", "correct horse battery", "Owner"))
	expectStatus(t, owner, http.StatusCreated, "register owner")
	ownerToken := str(owner.body, "token")
	workspace := env.request(http.MethodPost, "/api/v1/workspaces", ownerToken, map[string]any{"name": "Link RBAC"})
	expectStatus(t, workspace, http.StatusCreated, "create workspace")
	workspaceID := str(workspace.body, "id")

	role := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/roles", ownerToken, map[string]any{
		"name": "Reviewer", "permission_points": []string{string(v1.PermTopicCreate)},
	})
	expectStatus(t, role, http.StatusCreated, "create custom role")
	roleID := str(role.body, "id")

	link := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/invitations", ownerToken, map[string]any{
		"role": "member", "role_id": roleID,
	})
	expectStatus(t, link, http.StatusCreated, "create custom-role link")
	linkToken := str(link.body, "token")
	if str(link.body, "role_name") != "Reviewer" {
		t.Fatalf("created link role = %s", link.raw)
	}

	preview := env.request(http.MethodGet, "/api/v1/auth/invitations/preview?token="+linkToken, "", nil)
	expectStatus(t, preview, http.StatusOK, "preview custom-role link")
	if str(preview.body, "role_id") != roleID || str(preview.body, "role_name") != "Reviewer" {
		t.Fatalf("preview custom role = %s", preview.raw)
	}

	joiner := env.request(http.MethodPost, "/api/v1/auth/register", "",
		authBody("link-joiner@example.dev", "correct horse battery", "Joiner"))
	expectStatus(t, joiner, http.StatusCreated, "register joiner")
	joinerToken := str(joiner.body, "token")
	accepted := env.request(http.MethodPost, "/api/v1/auth/invitations/accept", joinerToken, map[string]any{"token": linkToken})
	expectStatus(t, accepted, http.StatusCreated, "accept custom-role link")
	if str(accepted.body, "role_id") != roleID || str(accepted.body, "role_name") != "Reviewer" {
		t.Fatalf("joined custom role = %s", accepted.raw)
	}
}
