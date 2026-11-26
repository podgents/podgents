package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"testing"

	"github.com/google/uuid"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// TestAgentHTTPChannelRunTokenAndGrants covers the HTTP side of the execution channel:
// claim → Agent calls the platform API with a run token → access follows only the origin user's personal grants →
// Agent cannot grant itself permissions → a user's self-grant takes effect immediately → lease and run terminal state invalidate the token.
//
// The full elevation lifecycle is covered by TestElevationLifecycle (same service entry);
// this test checks that an ungranted action asks for an operation and does not execute before approval.
func TestAgentHTTPChannelRunTokenAndGrants(t *testing.T) {
	env := newT05Env(t)

	adminToken, _ := env.registerUser("owner@example.dev", "孙然")
	created := env.request(http.MethodPost, "/api/v1/workspaces", adminToken, map[string]any{"name": "权限通道"})
	expectStatus(t, created, http.StatusCreated, "create workspace")
	workspaceID := str(created.body, "id")
	machineID, machineToken := env.enrollMachine(adminToken, workspaceID, 2)

	// Agent only has collab.topic.message: reading topics is allowed; creating one needs a personal grant.
	body := agentBody(machineID, "交付员", "public", "claude-code")
	agentCreated := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/agents", adminToken, body)
	expectStatus(t, agentCreated, http.StatusCreated, "create agent")
	agentID := str(agentCreated.body, "id")
	permissionsPath := "/api/v1/workspaces/" + workspaceID + "/agents/" + agentID + "/permissions"
	grant := func(points ...v1.PermissionPoint) response {
		values := make([]string, 0, len(points))
		for _, point := range points {
			values = append(values, string(point))
		}
		return env.request(http.MethodPut, permissionsPath, adminToken,
			map[string]any{"permission_points": values})
	}
	expectStatus(t, grant(v1.PermTopicMessage), http.StatusOK, "grant topic read")

	topicCreated := env.createMentionTopic(adminToken, workspaceID, agentID, "发布检查", "请按需创建应用")
	topicID := str(topicCreated, "id")
	lease := leaseOf(t, env.claim(machineToken), "claim")
	runID, runToken := str(lease, "run_id"), str(lease, "run_token")
	if runToken == "" {
		t.Fatal("claim must hand out a run token for the agent to call the platform API")
	}

	// The run token posts as the Agent, not as the origin user.
	posted := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics/"+topicID+"/messages",
		runToken, map[string]any{"body_format": "markdown", "body": "运行内的回复"})
	expectStatus(t, posted, http.StatusOK, "agent posts message with run token")
	if kind := str(posted.body, "author_kind"); kind != "agent" {
		t.Fatalf("agent message author_kind = %q, want agent", kind)
	}
	if author := str(posted.body, "author_id"); author != agentID {
		t.Fatalf("agent message author_id = %q, want %s", author, agentID)
	}

	// Reply with an attachment: the Agent uploads the file first (the user must also grant file upload),
	// then references it in the body as `attachment:<id>`; the server attaches the file
	// to this reply without a separate message.
	expectStatus(t, grant(v1.PermTopicMessage, v1.PermFileUpload), http.StatusOK, "grant file upload")
	fileID := uploadAsAgent(t, env, runToken, workspaceID)
	withImage := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics/"+topicID+"/messages",
		runToken, map[string]any{
			"body_format": "markdown",
			"body":        "图在下面：\n\n![shot.png](attachment:" + fileID + ")",
		})
	expectStatus(t, withImage, http.StatusOK, "agent reply carrying an attachment")
	if kind := str(withImage.body, "author_kind"); kind != "agent" {
		t.Fatalf("reply author_kind = %q, want agent", kind)
	}
	attachments, _ := withImage.body["attachments"].([]any)
	if len(attachments) != 1 || str(attachments[0].(map[string]any), "file_id") != fileID {
		t.Fatalf("body reference must attach the file: %s", withImage.raw)
	}

	topicsPath := "/api/v1/workspaces/" + workspaceID + "/topics"
	// Granted action: allowed directly without creating an elevation request.
	expectStatus(t, env.request(http.MethodGet, topicsPath, runToken, nil), http.StatusOK, "agent lists topics")

	// Updating own config: the route exists, but the origin user has not granted this point, so the call asks for one approval.
	agentPath := "/api/v1/workspaces/" + workspaceID + "/agents/" + agentID
	writeSelf := env.request(http.MethodPut, agentPath, runToken, map[string]any{"name": "改名"})
	expectCode(t, writeSelf, string(v1.ErrElevationRequired), "agent writes own config without personal grant")
	if operationID := errorDetail(writeSelf, "operation_id"); operationID == "" {
		t.Fatalf("missing grant must create an elevation request (body: %s)", writeSelf.raw)
	}

	// Granting permissions is interactive: a run token cannot change its own grants.
	selfGrant := env.request(http.MethodPut, permissionsPath, runToken,
		map[string]any{"permission_points": []string{string(v1.PermTopicMessage), string(v1.PermTopicCreate)}})
	expectCode(t, selfGrant, string(v1.ErrForbidden), "agent grants itself a point")
	if reason := errorDetail(selfGrant, "reason"); reason != "agent_human_only" {
		t.Fatalf("self grant reason = %q, want agent_human_only (body: %s)", reason, selfGrant.raw)
	}

	// Ungranted elevatable actions ask for approval and do not execute before it.
	topicBody := map[string]any{
		"title": "第二个话题", "visibility": "private", "mode": "free",
		"first_message": map[string]any{"body_format": "markdown", "body": "第二个话题的正文"},
	}
	denied := env.request(http.MethodPost, topicsPath, runToken, topicBody)
	expectCode(t, denied, string(v1.ErrElevationRequired), "agent creates topic without grant")
	if operationID := errorDetail(denied, "operation_id"); operationID == "" {
		t.Fatalf("ungranted action must create an elevation request (body: %s)", denied.raw)
	}
	if count := topicCount(t, env, workspaceID); count != 1 {
		t.Fatalf("denied create must not write a topic: count = %d", count)
	}

	// The user grants themselves topic creation: the next request with the same run token uses the new grant immediately.
	expectStatus(t, grant(v1.PermTopicMessage, v1.PermTopicCreate), http.StatusOK, "grant topic create")
	createdTopic := env.request(http.MethodPost, topicsPath, runToken, topicBody)
	expectStatus(t, createdTopic, http.StatusCreated, "agent creates topic after self grant")
	if count := topicCount(t, env, workspaceID); count != 2 {
		t.Fatalf("topic count = %d, want 2", count)
	}

	// Lease expired: the token cannot call the platform API until the executor renews the lease.
	if _, err := env.pool.Exec(context.Background(), `
		UPDATE run_attempts SET lease_expires_at = now() - interval '1 minute'
		WHERE workspace_id = $1 AND run_id = $2`, workspaceID, runID); err != nil {
		t.Fatalf("expire lease: %v", err)
	}
	expectCode(t, env.request(http.MethodGet, topicsPath, runToken, nil), string(v1.ErrLeaseLost), "lease expired")
	if _, err := env.pool.Exec(context.Background(), `
		UPDATE run_attempts SET lease_expires_at = now() + interval '10 minutes'
		WHERE workspace_id = $1 AND run_id = $2`, workspaceID, runID); err != nil {
		t.Fatalf("renew lease: %v", err)
	}
	expectStatus(t, env.request(http.MethodGet, topicsPath, runToken, nil), http.StatusOK, "lease restored")

	// Run terminal state: the token is invalidated immediately, not only by the 12-hour TTL.
	finished := env.reportResult(machineToken, runID, map[string]any{
		"attempt_id": str(lease, "attempt_id"), "daemon_instance": "daemon-test-1", "state": "failed",
		"duration_ms": 800,
		"failure":     map[string]any{"stage": "tool", "code": string(v1.ErrInternal), "retryable": false},
	})
	expectStatus(t, finished, http.StatusOK, "report non-retryable failure")
	expectCode(t, env.request(http.MethodGet, topicsPath, runToken, nil), string(v1.ErrOperationVoided), "run finished")
}

// uploadAsAgent uploads a file with the run token and returns its ID.
func uploadAsAgent(t *testing.T, env *t05Env, runToken, workspaceID string) string {
	t.Helper()
	body := &bytes.Buffer{}
	contentType := multipartWriter(t, body, "shot.png", "image/png", "png-bytes")
	request, err := http.NewRequest(http.MethodPost, env.server.URL+"/api/v1/workspaces/"+workspaceID+"/files", body)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", contentType)
	request.Header.Set("Authorization", "Bearer "+runToken)
	request.Header.Set("Idempotency-Key", uuid.NewString())
	resp, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("agent upload: status %d (%s)", resp.StatusCode, raw)
	}
	var uploaded map[string]any
	if err := json.Unmarshal(raw, &uploaded); err != nil {
		t.Fatal(err)
	}
	return str(uploaded, "id")
}

// topicCount returns the number of topics in the workspace.
func topicCount(t *testing.T, env *t05Env, workspaceID string) int {
	t.Helper()
	var count int
	if err := env.pool.QueryRow(context.Background(),
		`SELECT count(*) FROM topics WHERE workspace_id = $1`, workspaceID).Scan(&count); err != nil {
		t.Fatalf("count topics: %v", err)
	}
	return count
}

// errorDetail returns one field from details in an error envelope.
func errorDetail(resp response, key string) string {
	envelope, ok := resp.body["error"].(map[string]any)
	if !ok {
		return ""
	}
	details, ok := envelope["details"].(map[string]any)
	if !ok {
		return ""
	}
	value, _ := details[key].(string)
	return value
}

// TestAgentConfigWriteByRunToken covers that a run token can write Agent config (own and others'),
// but cannot change "who can do what"; personal grants are interactive-only and not on the Agent route allowlist.
func TestAgentConfigWriteByRunToken(t *testing.T) {
	env := newT05Env(t)

	adminToken, _ := env.registerUser("self@example.dev", "林舟")
	created := env.request(http.MethodPost, "/api/v1/workspaces", adminToken, map[string]any{"name": "自助改配置"})
	expectStatus(t, created, http.StatusCreated, "create workspace")
	workspaceID := str(created.body, "id")
	machineID, machineToken := env.enrollMachine(adminToken, workspaceID, 2)

	own := agentBody(machineID, "自助员", "public", "claude-code")
	createdOwn := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/agents", adminToken, own)
	expectStatus(t, createdOwn, http.StatusCreated, "create agent")
	agentID := str(createdOwn.body, "id")
	ownPoints := env.request(http.MethodPut, "/api/v1/workspaces/"+workspaceID+"/agents/"+agentID+"/permissions",
		adminToken, map[string]any{"permission_points": []string{
			string(v1.PermTopicMessage), string(v1.PermAgentManageAny)}})
	expectStatus(t, ownPoints, http.StatusOK, "grant own permissions")

	other := agentBody(machineID, "另一位", "public", "claude-code")
	createdOther := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/agents", adminToken, other)
	expectStatus(t, createdOther, http.StatusCreated, "create second agent")
	otherID := str(createdOther.body, "id")

	env.createMentionTopic(adminToken, workspaceID, agentID, "自助检查", "按需改自己的配置")
	lease := leaseOf(t, env.claim(machineToken), "claim")
	runToken := str(lease, "run_token")
	if runToken == "" {
		t.Fatal("claim must hand out a run token")
	}

	agentPath := "/api/v1/workspaces/" + workspaceID + "/agents/" + agentID
	expectStatus(t, env.request(http.MethodGet, agentPath, runToken, nil), http.StatusOK, "agent reads own config")

	// Update own config: the role prompt changes and saves as a new version; grants are separate from config and unaffected.
	update := agentBody(machineID, "自助员", "public", "claude-code")
	update["role_prompt"] = "自己写的提示词"
	updated := env.requestWithHeaders(http.MethodPut, agentPath, runToken, update, map[string]string{"If-Match": "1"})
	expectStatus(t, updated, http.StatusOK, "agent updates own config")
	if got := str(updated.body, "role_prompt"); got != "自己写的提示词" {
		t.Fatalf("role_prompt = %q", got)
	}
	if version, _ := updated.body["config_version"].(float64); int(version) != 2 {
		t.Fatalf("config_version = %v, want 2", updated.body["config_version"])
	}
	if points, _ := updated.body["my_permission_points"].([]any); len(points) != 2 {
		t.Fatalf("run token must see its origin user's grant: %v", updated.body["my_permission_points"])
	}

	// Update another Agent: holding workspace.agent.manage_any allows writing its config.
	otherPath := "/api/v1/workspaces/" + workspaceID + "/agents/" + otherID
	foreignBody := agentBody(machineID, "另一位", "public", "claude-code")
	foreignBody["role_prompt"] = "别人替你写的提示词"
	foreign := env.requestWithHeaders(http.MethodPut, otherPath, runToken, foreignBody,
		map[string]string{"If-Match": "1"})
	expectStatus(t, foreign, http.StatusOK, "agent updates another agent")
	if got := str(foreign.body, "role_prompt"); got != "别人替你写的提示词" {
		t.Fatalf("role_prompt = %q", got)
	}

	// Grant permissions to self or others: this changes "who can do what", is accepted only in interactive sessions, and creates no config version.
	for _, path := range []string{agentPath, otherPath} {
		grant := env.request(http.MethodPut, path+"/permissions", runToken,
			map[string]any{"permission_points": []string{string(v1.PermTopicMessage), string(v1.PermWorkspaceDelete)}})
		expectCode(t, grant, string(v1.ErrForbidden), "agent writes a permission grant")
		if reason := errorDetail(grant, "reason"); reason != "agent_human_only" {
			t.Fatalf("reason = %q, want agent_human_only (body: %s)", reason, grant.raw)
		}
	}
	after := env.request(http.MethodGet, agentPath, runToken, nil)
	expectStatus(t, after, http.StatusOK, "agent reads own config after refusals")
	if version, _ := after.body["config_version"].(float64); int(version) != 2 {
		t.Fatalf("refusals must not create versions (config_version = %v)", after.body["config_version"])
	}
	if points, _ := after.body["my_permission_points"].([]any); len(points) != 2 {
		t.Fatalf("permission grant changed: %v", after.body["my_permission_points"])
	}
	otherAfter := env.request(http.MethodGet, otherPath, runToken, nil)
	expectStatus(t, otherAfter, http.StatusOK, "read the other agent after refusals")
	if version, _ := otherAfter.body["config_version"].(float64); int(version) != 2 {
		t.Fatalf("other config_version = %v, want 2", otherAfter.body["config_version"])
	}
	if points, _ := otherAfter.body["my_permission_points"].([]any); len(points) != 0 {
		t.Fatalf("other agent must not inherit a grant: %v", otherAfter.body["my_permission_points"])
	}
}
