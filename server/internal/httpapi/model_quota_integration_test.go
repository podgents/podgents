package httpapi_test

import (
	"net/http"
	"testing"
)

// TestModelQuotaEndpoints covers the workspace-billed model limits: defaults before a policy is
// saved, validation of unsupported strategies, and that only workspace settings holders may read
// or change them.
func TestModelQuotaEndpoints(t *testing.T) {
	env := newT02Env(t)

	registered := env.request(http.MethodPost, "/api/v1/auth/register", "",
		authBody("quota-owner@example.dev", "correct horse battery", "Quota Owner"))
	expectStatus(t, registered, http.StatusCreated, "register owner")
	ownerToken := str(registered.body, "token")

	workspace := env.request(http.MethodPost, "/api/v1/workspaces", ownerToken, map[string]any{"name": "Quota WS"})
	expectStatus(t, workspace, http.StatusCreated, "create workspace")
	workspaceID := str(workspace.body, "id")
	base := "/api/v1/workspaces/" + workspaceID

	usage := env.request(http.MethodGet, base+"/model-usage", ownerToken, nil)
	expectStatus(t, usage, http.StatusOK, "read default usage")
	policy, _ := usage.body["policy"].(map[string]any)
	if policy["enabled"] != false || policy["mode"] != "per_member" || policy["period"] != "month" {
		t.Fatalf("default policy = %+v", policy)
	}

	saved := env.request(http.MethodPut, base+"/model-quota", ownerToken, map[string]any{
		"enabled": true, "mode": "shared", "period": "week", "token_limit": 500000,
		"overrides": []any{},
	})
	expectStatus(t, saved, http.StatusOK, "save quota")
	policy, _ = saved.body["policy"].(map[string]any)
	if policy["enabled"] != true || policy["mode"] != "shared" || policy["period"] != "week" {
		t.Fatalf("saved policy = %+v", policy)
	}
	if limit, _ := policy["token_limit"].(float64); limit != 500000 {
		t.Fatalf("saved token limit = %v", policy["token_limit"])
	}
	if window, _ := saved.body["window"].(map[string]any); window["from"] == nil || window["to"] == nil {
		t.Fatalf("usage window missing: %+v", saved.body["window"])
	}

	invalid := env.request(http.MethodPut, base+"/model-quota", ownerToken, map[string]any{
		"enabled": true, "mode": "team", "period": "week", "token_limit": 1, "overrides": []any{},
	})
	expectStatus(t, invalid, http.StatusBadRequest, "reject unsupported mode")
	expectCode(t, invalid, "invalid_argument", "unsupported mode")

	memberRegistered := env.request(http.MethodPost, "/api/v1/auth/register", "",
		authBody("quota-member@example.dev", "correct horse battery", "Quota Member"))
	expectStatus(t, memberRegistered, http.StatusCreated, "register member")
	memberToken := str(memberRegistered.body, "token")
	invited := env.request(http.MethodPost, base+"/invitations", ownerToken, map[string]any{
		"email": "quota-member@example.dev", "role": "member",
	})
	expectStatus(t, invited, http.StatusCreated, "invite member")
	accepted := env.request(http.MethodPost, "/api/v1/auth/invitations/accept", memberToken,
		map[string]any{"token": str(invited.body, "token")})
	expectStatus(t, accepted, http.StatusCreated, "member accepts")

	denied := env.request(http.MethodGet, base+"/model-usage", memberToken, nil)
	expectStatus(t, denied, http.StatusForbidden, "member reads usage")
	expectCode(t, denied, "role_required", "member reads usage")
}
