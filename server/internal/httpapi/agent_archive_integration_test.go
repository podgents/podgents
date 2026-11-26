package httpapi_test

import (
	"encoding/json"
	"net/http"
	"testing"
)

// TestAgentArchive covers the archived view of the agent list.
//
// Expected behavior:
//   - archiving records a marker and keeps the agent readable;
//   - the default list stops carrying it, `?archived=true` returns it and reports the archived total;
//   - restoring clears the marker, so the agent is back in the default list;
//   - only the creator or a role that manages every agent may change the marker.
func TestAgentArchive(t *testing.T) {
	env := newAppEnv(t, "podgents_agent_archive_it")
	token, workspaceID, _ := env.bootstrap("归档空间")
	base := "/api/v1/workspaces/" + workspaceID
	machineID := seedAvatarMachine(t, env, workspaceID)

	created := env.request(http.MethodPost, base+"/agents", token, map[string]any{
		"name": "归档助手", "visibility": "public", "machine_id": machineID, "tool": "claude-code",
		"model": "claude-sonnet-4-5", "role_prompt": "你是归档助手",
	})
	expectStatus(t, created, http.StatusCreated, "create agent")
	agentID := str(created.body, "id")

	listIDs := func(query string) []string {
		t.Helper()
		resp := env.request(http.MethodGet, base+"/agents"+query, token, nil)
		expectStatus(t, resp, http.StatusOK, "list agents"+query)
		var rows []map[string]any
		if err := json.Unmarshal(resp.raw, &rows); err != nil {
			t.Fatalf("list agents%s must be an array: %v (%s)", query, err, resp.raw)
		}
		ids := make([]string, 0, len(rows))
		for _, row := range rows {
			ids = append(ids, str(row, "id"))
		}
		return ids
	}
	contains := func(ids []string, want string) bool {
		for _, id := range ids {
			if id == want {
				return true
			}
		}
		return false
	}

	if !contains(listIDs(""), agentID) {
		t.Fatal("a new agent must be in the default list")
	}

	archived := env.request(http.MethodPatch, base+"/agents/"+agentID, token, map[string]any{"archived": true})
	expectStatus(t, archived, http.StatusOK, "archive agent")
	if str(archived.body, "archived_at") == "" {
		t.Fatalf("archived agent must report archived_at: %s", archived.raw)
	}
	if str(archived.body, "name") != "归档助手" || number(archived.body, "config_version") != 1 {
		t.Fatalf("archiving must not touch the configuration: %s", archived.raw)
	}

	if contains(listIDs(""), agentID) {
		t.Fatal("an archived agent must leave the default list")
	}
	if !contains(listIDs("?archived=true"), agentID) {
		t.Fatal("the archived view must return the archived agent")
	}
	archivedList := env.request(http.MethodGet, base+"/agents?archived=true", token, nil)
	if got := archivedList.headers.Get("X-PodGents-Count-archived"); got != "1" {
		t.Fatalf("X-PodGents-Count-archived = %q, want 1", got)
	}

	restored := env.request(http.MethodPatch, base+"/agents/"+agentID, token, map[string]any{"archived": false})
	expectStatus(t, restored, http.StatusOK, "restore agent")
	if _, present := restored.body["archived_at"]; present {
		t.Fatalf("restored agent must not carry archived_at: %s", restored.raw)
	}
	if !contains(listIDs(""), agentID) {
		t.Fatal("a restored agent must be back in the default list")
	}

	// A plain member neither created this agent nor manages every agent: the marker is not theirs to change.
	member := env.request(http.MethodPost, "/api/v1/auth/register", "",
		authBody("member@example.dev", "correct horse battery", "Member"))
	expectStatus(t, member, http.StatusCreated, "register member")
	memberToken := str(member.body, "token")
	link := env.request(http.MethodPost, base+"/invitations", token, map[string]any{"role": "member"})
	expectStatus(t, link, http.StatusCreated, "create invitation")
	joined := env.request(http.MethodPost, "/api/v1/auth/invitations/accept", memberToken,
		map[string]any{"token": str(link.body, "token")})
	expectStatus(t, joined, http.StatusCreated, "member joins")

	denied := env.request(http.MethodPatch, base+"/agents/"+agentID, memberToken, map[string]any{"archived": true})
	expectStatus(t, denied, http.StatusForbidden, "member archives someone else's agent")
}
