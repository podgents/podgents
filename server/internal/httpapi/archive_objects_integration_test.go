package httpapi_test

import (
	"encoding/json"
	"net/http"
	"testing"
)

// TestObjectArchive covers archival for automations, projects and work groups.
//
// Expected behavior:
//   - archiving records a marker and keeps the record readable;
//   - the default list stops carrying it and `?archived=true` returns it;
//   - restoring clears the marker and puts it back in the default list;
//   - an archived automation stops scheduling and comes back paused after a restore.
func TestObjectArchive(t *testing.T) {
	env := newT07Env(t)
	token, _ := env.registerUser("owner@example.dev", "归档负责人")
	workspaceID := env.createWorkspace(token, "归档空间")
	base := "/api/v1/workspaces/" + workspaceID
	machineID := env.seedT07Machine(workspaceID)
	agentID := env.createAgent(token, workspaceID, machineID, "归档值班助手", "public", nil)

	group := env.request(http.MethodPost, base+"/work-groups", token, map[string]any{
		"name": "归档值班群", "members": []string{agentID}, "first_handler_agent_id": agentID,
	})
	expectStatus(t, group, http.StatusCreated, "create work group")

	project := env.request(http.MethodPost, base+"/projects", token, map[string]any{"name": "归档项目"})
	expectStatus(t, project, http.StatusCreated, "create project")

	workflow := env.request(http.MethodPost, base+"/automations", token, map[string]any{
		"name": "归档流程", "enabled": true, "trigger": map[string]any{"kind": "manual"},
		"steps": []map[string]any{{"kind": "condition", "condition": "结果为空"}},
	})
	expectStatus(t, workflow, http.StatusCreated, "create automation")

	projectID := str(project.body, "id")
	groupID := str(group.body, "id")
	workflowID := str(workflow.body, "id")

	groupWorkflow := env.request(http.MethodPost, base+"/automations", token, map[string]any{
		"work_group_id": groupID, "name": "群归档流程", "enabled": true,
		"trigger": map[string]any{"kind": "manual"},
		"steps":   []map[string]any{{"kind": "condition", "condition": "结果为空"}},
	})
	expectStatus(t, groupWorkflow, http.StatusCreated, "create group automation")

	listIDs := func(path, query string) []string {
		t.Helper()
		resp := env.request(http.MethodGet, base+path+query, token, nil)
		expectStatus(t, resp, http.StatusOK, "list "+path+query)
		var rows []map[string]any
		if err := json.Unmarshal(resp.raw, &rows); err != nil {
			t.Fatalf("list %s%s must be an array: %v (%s)", path, query, err, resp.raw)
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

	cases := []struct {
		name string
		path string
		id   string
	}{
		{"automation", "/automations", workflowID},
		{"project", "/projects", projectID},
		{"work group", "/work-groups", groupID},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if !contains(listIDs(tc.path, ""), tc.id) {
				t.Fatalf("a new %s must be in the default list", tc.name)
			}

			archived := env.request(http.MethodPatch, base+tc.path+"/"+tc.id+"/archive", token,
				map[string]any{"archived": true})
			expectStatus(t, archived, http.StatusOK, "archive "+tc.name)
			if str(archived.body, "archived_at") == "" {
				t.Fatalf("archived %s must report archived_at: %s", tc.name, archived.raw)
			}
			if contains(listIDs(tc.path, ""), tc.id) {
				t.Fatalf("an archived %s must leave the default list", tc.name)
			}
			if !contains(listIDs(tc.path, "?archived=true"), tc.id) {
				t.Fatalf("the archived view must return the archived %s", tc.name)
			}

			restored := env.request(http.MethodPatch, base+tc.path+"/"+tc.id+"/archive", token,
				map[string]any{"archived": false})
			expectStatus(t, restored, http.StatusOK, "restore "+tc.name)
			if _, present := restored.body["archived_at"]; present {
				t.Fatalf("restored %s must not carry archived_at: %s", tc.name, restored.raw)
			}
			if !contains(listIDs(tc.path, ""), tc.id) {
				t.Fatalf("a restored %s must be back in the default list", tc.name)
			}
		})
	}

	// A plain member cannot change the marker.
	memberToken, _ := env.registerUser("member@example.dev", "普通成员")
	env.invite(token, workspaceID, "member@example.dev", "member", memberToken)
	denied := env.request(http.MethodPatch, base+"/projects/"+projectID+"/archive", memberToken,
		map[string]any{"archived": true})
	expectStatus(t, denied, http.StatusForbidden, "member archives someone else's project")

	// An archived automation stops scheduling; a restore keeps it paused until someone enables it.
	archivedWorkflow := env.request(http.MethodPatch, base+"/automations/"+workflowID+"/archive", token,
		map[string]any{"archived": true})
	expectStatus(t, archivedWorkflow, http.StatusOK, "archive automation again")
	if archivedWorkflow.body["enabled"] != false {
		t.Fatalf("archiving must stop the schedule: %s", archivedWorkflow.raw)
	}
	archivedRun := env.request(http.MethodPost, base+"/automations/"+workflowID+"/runs", token, nil)
	expectStatus(t, archivedRun, http.StatusConflict, "run archived automation")
	if details, ok := archivedRun.body["error"].(map[string]any)["details"].(map[string]any); !ok || str(details, "reason") != "workflow_archived" {
		t.Fatalf("archived run conflict must name workflow_archived: %s", archivedRun.raw)
	}
	restoredWorkflow := env.request(http.MethodPatch, base+"/automations/"+workflowID+"/archive", token,
		map[string]any{"archived": false})
	expectStatus(t, restoredWorkflow, http.StatusOK, "restore automation again")
	if restoredWorkflow.body["enabled"] != false {
		t.Fatalf("a restored automation must come back paused: %s", restoredWorkflow.raw)
	}

	// Archiving a group pauses its automations; restoring it makes them runnable again.
	archivedGroup := env.request(http.MethodPatch, base+"/work-groups/"+groupID+"/archive", token,
		map[string]any{"archived": true})
	expectStatus(t, archivedGroup, http.StatusOK, "archive group with automation")
	groupRun := env.request(http.MethodPost, base+"/automations/"+str(groupWorkflow.body, "id")+"/runs", token, nil)
	expectStatus(t, groupRun, http.StatusConflict, "run automation of archived group")
	if details, ok := groupRun.body["error"].(map[string]any)["details"].(map[string]any); !ok || str(details, "reason") != "work_group_archived" {
		t.Fatalf("group run conflict must name work_group_archived: %s", groupRun.raw)
	}
	restoredGroup := env.request(http.MethodPatch, base+"/work-groups/"+groupID+"/archive", token,
		map[string]any{"archived": false})
	expectStatus(t, restoredGroup, http.StatusOK, "restore group with automation")
	runnable := env.request(http.MethodPost, base+"/automations/"+str(groupWorkflow.body, "id")+"/runs", token, nil)
	expectStatus(t, runnable, http.StatusAccepted, "run automation of restored group")
}
