package httpapi_test

import (
	"encoding/json"
	"net/http"
	"testing"
)

func TestWorkspaceSearchObjectsAndPermissions(t *testing.T) {
	env := newT07Env(t)
	ownerToken, _ := env.registerUser("search-owner@example.dev", "Search Owner")
	memberToken, _ := env.registerUser("search-member@example.dev", "Search Member")
	workspaceID := env.createWorkspace(ownerToken, "Search Workspace")
	env.invite(ownerToken, workspaceID, "search-member@example.dev", "member", memberToken)

	base := "/api/v1/workspaces/" + workspaceID
	machineID := env.seedT07Machine(workspaceID)
	publicAgentID := env.createAgent(ownerToken, workspaceID, machineID, "Nova Search Agent", "public", nil)
	privateAgentID := env.createAgent(ownerToken, workspaceID, machineID, "Nova Secret Agent", "private", nil)

	groupResp := env.request(http.MethodPost, base+"/work-groups", ownerToken, map[string]any{
		"name": "Nova Squad", "members": []string{publicAgentID}, "first_handler_agent_id": publicAgentID,
	})
	expectStatus(t, groupResp, http.StatusCreated, "create work group")
	groupID := str(groupResp.body, "id")

	projectResp := env.request(http.MethodPost, base+"/projects", ownerToken, map[string]any{
		"name": "Nova Portal", "description": "global search target",
	})
	expectStatus(t, projectResp, http.StatusCreated, "create project")
	projectID := str(projectResp.body, "id")

	workflowResp := env.request(http.MethodPost, base+"/automations", ownerToken, map[string]any{
		"name": "Nova Nightly", "enabled": true,
		"trigger": map[string]any{"kind": "manual"},
		"steps":   []map[string]any{{"kind": "condition", "condition": "true"}},
	})
	expectStatus(t, workflowResp, http.StatusCreated, "create automation")
	workflowID := str(workflowResp.body, "id")

	skillResp := env.request(http.MethodPost, base+"/skills", ownerToken, map[string]any{
		"name": "nova-skill", "description": "search helper", "content": "# nova",
	})
	expectStatus(t, skillResp, http.StatusCreated, "create skill")
	skillID := str(skillResp.body, "id")

	publicTopic := env.createTopic(ownerToken, workspaceID, map[string]any{
		"title": "Nova Public Topic", "visibility": "public", "content": "hello",
	})
	expectStatus(t, publicTopic, http.StatusCreated, "create public topic")
	publicTopicID := str(publicTopic.body, "id")

	privateTopic := env.createTopic(ownerToken, workspaceID, map[string]any{
		"title": "Nova Private Topic", "visibility": "private", "content": "secret",
	})
	expectStatus(t, privateTopic, http.StatusCreated, "create private topic")
	privateTopicID := str(privateTopic.body, "id")

	search := func(tok, q string) []map[string]any {
		t.Helper()
		resp := env.request(http.MethodGet, base+"/search?q="+q, tok, nil)
		expectStatus(t, resp, http.StatusOK, "search "+q)
		var payload struct {
			Query string           `json:"query"`
			Items []map[string]any `json:"items"`
		}
		if err := json.Unmarshal(resp.raw, &payload); err != nil {
			t.Fatalf("decode search response: %v (%s)", err, resp.raw)
		}
		return payload.Items
	}
	hasItem := func(items []map[string]any, kind, id string) bool {
		for _, item := range items {
			if item["kind"] == kind && item["id"] == id {
				return true
			}
		}
		return false
	}

	ownerItems := search(ownerToken, "Nova")
	for _, want := range []struct {
		kind string
		id   string
	}{
		{"topic", publicTopicID},
		{"topic", privateTopicID},
		{"agent", publicAgentID},
		{"agent", privateAgentID},
		{"project", projectID},
		{"work_group", groupID},
		{"automation", workflowID},
		{"skill", skillID},
	} {
		if !hasItem(ownerItems, want.kind, want.id) {
			t.Fatalf("owner search missing %s/%s in %v", want.kind, want.id, ownerItems)
		}
	}

	memberItems := search(memberToken, "Nova")
	if !hasItem(memberItems, "topic", publicTopicID) {
		t.Fatal("member should find public topic")
	}
	if !hasItem(memberItems, "agent", publicAgentID) {
		t.Fatal("member should find public agent")
	}
	if !hasItem(memberItems, "project", projectID) {
		t.Fatal("member should find project")
	}
	if !hasItem(memberItems, "skill", skillID) {
		t.Fatal("member should find skill")
	}
	if hasItem(memberItems, "topic", privateTopicID) {
		t.Fatal("member must not see private topic in search")
	}
	if hasItem(memberItems, "agent", privateAgentID) {
		t.Fatal("member must not see private agent in search")
	}

	emptyItems := search(ownerToken, "")
	if !hasItem(emptyItems, "topic", publicTopicID) {
		t.Fatal("empty search should include recent topics")
	}
}

func TestWorkspaceSearchMemberAppGrants(t *testing.T) {
	env := newAppEnv(t, "podgents_search_app_it")
	ownerToken, workspaceID, _ := env.bootstrap("app-search")

	regResp := env.request(http.MethodPost, "/api/v1/auth/register", "",
		authBody("app-search-member@example.dev", "correct horse battery", "Member"))
	expectStatus(t, regResp, http.StatusCreated, "register member")
	memberToken := str(regResp.body, "token")
	memberUserID := str(regResp.body["user"].(map[string]any), "id")

	base := "/api/v1/workspaces/" + workspaceID
	invResp := env.request(http.MethodPost, base+"/invitations", ownerToken,
		map[string]any{"email": "app-search-member@example.dev", "role": "member"})
	expectStatus(t, invResp, http.StatusCreated, "invite member")
	expectStatus(t, env.request(http.MethodPost, "/api/v1/auth/invitations/accept", memberToken,
		map[string]any{"token": str(invResp.body, "token")}), http.StatusCreated, "accept invitation")
	ungrantedResp := env.request(http.MethodPost, base+"/apps", ownerToken, map[string]any{
		"name": "Nova Billing", "description": "invoice engine", "source": "image", "service_port": 8080,
		"image": map[string]any{"reference": "registry.example.dev/nova/billing:v1"},
	})
	expectStatus(t, ungrantedResp, http.StatusCreated, "create ungranted app")
	ungrantedAppID := str(ungrantedResp.body, "id")

	grantedResp := env.request(http.MethodPost, base+"/apps", ownerToken, map[string]any{
		"name": "Nova Granted", "description": "granted app", "source": "image", "service_port": 8080,
		"image": map[string]any{"reference": "registry.example.dev/nova/granted:v1"},
	})
	expectStatus(t, grantedResp, http.StatusCreated, "create granted app")
	grantedAppID := str(grantedResp.body, "id")

	grantResp := env.request(http.MethodPatch, base+"/members/"+memberUserID, ownerToken, map[string]any{
		"app_ids": []string{grantedAppID},
	})
	expectStatus(t, grantResp, http.StatusOK, "grant app to member")

	search := func(tok, q string) []map[string]any {
		t.Helper()
		resp := env.request(http.MethodGet, base+"/search?q="+q, tok, nil)
		expectStatus(t, resp, http.StatusOK, "search "+q)
		var payload struct {
			Items []map[string]any `json:"items"`
		}
		if err := json.Unmarshal(resp.raw, &payload); err != nil {
			t.Fatalf("decode search response: %v (%s)", err, resp.raw)
		}
		return payload.Items
	}
	hasApp := func(items []map[string]any, id string) bool {
		for _, item := range items {
			if item["kind"] == "app" && item["id"] == id {
				return true
			}
		}
		return false
	}

	ownerItems := search(ownerToken, "Nova")
	if !hasApp(ownerItems, grantedAppID) || !hasApp(ownerItems, ungrantedAppID) {
		t.Fatalf("owner should find both apps, got %v", ownerItems)
	}

	memberItems := search(memberToken, "Nova")
	if !hasApp(memberItems, grantedAppID) {
		t.Fatalf("member should find granted app %s, got %v", grantedAppID, memberItems)
	}
	if hasApp(memberItems, ungrantedAppID) {
		t.Fatalf("member must not find ungranted app %s, got %v", ungrantedAppID, memberItems)
	}
}
