package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"testing"

	"github.com/podgents/podgents/server/internal/machine"
)

// TestAvatarSettings covers avatar settings for agents, work groups, projects, and apps:
// the shared preset pool, shadcn icons, emoji, user uploads, and rejection paths for unknown presets/icons and non-image uploads.
func TestAvatarSettings(t *testing.T) {
	env := newAppEnv(t, "podgents_avatar_it")
	token, workspaceID, _ := env.bootstrap("头像空间")
	base := "/api/v1/workspaces/" + workspaceID

	// --- Project: preset avatar (cross-family presets are also allowed) ---
	created := env.request(http.MethodPost, base+"/projects", token, map[string]any{
		"name": "头像项目", "description": "", "avatar": "set:group:group-05-duo-sky",
	})
	expectStatus(t, created, http.StatusCreated, "create project with preset avatar")
	projectID := str(created.body, "id")
	if got := str(created.body, "avatar"); got != "set:group:group-05-duo-sky" {
		t.Fatalf("project avatar = %q, want preset", got)
	}

	// --- Project: replace preset with emoji and read back latest version ---
	updated := env.requestWithHeaders(http.MethodPatch, base+"/projects/"+projectID, token,
		map[string]any{"name": "头像项目", "description": "", "avatar": "emoji:🌱"},
		map[string]string{"If-Match": "1"})
	expectStatus(t, updated, http.StatusOK, "update project avatar to emoji")
	if got := str(updated.body, "avatar"); got != "emoji:🌱" {
		t.Fatalf("project avatar = %q, want emoji", got)
	}
	fetched := env.request(http.MethodGet, base+"/projects/"+projectID, token, nil)
	expectStatus(t, fetched, http.StatusOK, "get project")
	if got := str(fetched.body, "avatar"); got != "emoji:🌱" {
		t.Fatalf("persisted project avatar = %q, want emoji", got)
	}

	// --- Rejection paths: retired app preset, unknown preset, unknown icon, fake emoji, missing format, bad file ID ---
	for _, bad := range []struct {
		value  string
		reason string
	}{
		{"set:app:app-09-auth", "unknown_preset"},
		{"set:agent:agent-99-missing", "unknown_preset"},
		{"icon:not-an-icon", "unknown_icon"},
		{"emoji:hello", "invalid_emoji"},
		{"app-09-auth", "invalid_format"},
		{"upload:not-a-uuid", "invalid_file_id"},
	} {
		resp := env.requestWithHeaders(http.MethodPatch, base+"/projects/"+projectID, token,
			map[string]any{"name": "头像项目", "description": "", "avatar": bad.value},
			map[string]string{"If-Match": "2"})
		expectStatus(t, resp, http.StatusBadRequest, "reject avatar "+bad.value)
		expectCode(t, resp, "invalid_argument", "reject avatar "+bad.value)
		if reason := errorReason(resp); reason != bad.reason {
			t.Fatalf("reject %q: reason = %q, want %q (body %s)", bad.value, reason, bad.reason, resp.raw)
		}
	}

	// --- Upload image: store in workspace file library, then set file ID as avatar ---
	fileID := uploadTestFile(t, env, token, workspaceID, "avatar.png", "image/png", pngBytes)
	uploaded := env.requestWithHeaders(http.MethodPatch, base+"/projects/"+projectID, token,
		map[string]any{"name": "头像项目", "description": "", "avatar": "upload:" + fileID},
		map[string]string{"If-Match": "2"})
	expectStatus(t, uploaded, http.StatusOK, "update project avatar to upload")
	if got := str(uploaded.body, "avatar"); got != "upload:"+fileID {
		t.Fatalf("project avatar = %q, want upload:%s", got, fileID)
	}

	// Non-image files cannot be used as avatars (but can still be uploaded as regular attachments).
	textFileID := uploadTestFile(t, env, token, workspaceID, "notes.txt", "text/plain", []byte("not an image"))
	notImage := env.requestWithHeaders(http.MethodPatch, base+"/projects/"+projectID, token,
		map[string]any{"name": "头像项目", "description": "", "avatar": "upload:" + textFileID},
		map[string]string{"If-Match": "3"})
	expectStatus(t, notImage, http.StatusBadRequest, "reject non-image upload avatar")
	if reason := errorReason(notImage); reason != "upload_not_image" {
		t.Fatalf("non-image avatar reason = %q, want upload_not_image (body %s)", reason, notImage.raw)
	}

	// --- App: preset avatar (cross-family presets are also allowed) ---
	appCreated := env.createGitApp(token, workspaceID, "头像应用")
	expectStatus(t, appCreated, http.StatusCreated, "create app")
	appID := str(appCreated.body, "id")
	appUpdated := env.request(http.MethodPatch, base+"/apps/"+appID, token,
		map[string]any{"avatar": "set:project:project-05-plum"})
	expectStatus(t, appUpdated, http.StatusOK, "update app avatar")
	if got := str(appUpdated.body, "avatar"); got != "set:project:project-05-plum" {
		t.Fatalf("app avatar = %q, want preset", got)
	}
	// shadcn icon: allowed if in the list shipped with the web build; saved by name as-is.
	appIcon := env.request(http.MethodPatch, base+"/apps/"+appID, token,
		map[string]any{"avatar": "icon:rocket"})
	expectStatus(t, appIcon, http.StatusOK, "update app avatar to icon")
	if got := str(appIcon.body, "avatar"); got != "icon:rocket" {
		t.Fatalf("app avatar = %q, want icon:rocket", got)
	}

	// --- Agent: requires a machine reporting an available tool ---
	machineID := seedAvatarMachine(t, env, workspaceID)
	agentCreated := env.request(http.MethodPost, base+"/agents", token, map[string]any{
		"name": "头像助手", "visibility": "private", "machine_id": machineID,
		"tool": "claude-code", "model": "claude-sonnet-4-5", "role_prompt": "你是助手",
		"permission_points": []string{"app.release.deploy"}, "avatar": "set:agent:agent-05-headset-amber",
	})
	expectStatus(t, agentCreated, http.StatusCreated, "create agent with preset avatar")
	agentID := str(agentCreated.body, "id")
	if got := str(agentCreated.body, "avatar"); got != "set:agent:agent-05-headset-amber" {
		t.Fatalf("agent avatar = %q, want preset", got)
	}
	// Changing the avatar does not create a new config version (avatars are not in config snapshots).
	agentUpdated := env.requestWithHeaders(http.MethodPut, base+"/agents/"+agentID, token, map[string]any{
		"name": "头像助手", "visibility": "private", "machine_id": machineID,
		"tool": "claude-code", "model": "claude-sonnet-4-5", "role_prompt": "你是助手",
		"permission_points": []string{"app.release.deploy"}, "avatar": "emoji:🪄",
	}, map[string]string{"If-Match": "1"})
	expectStatus(t, agentUpdated, http.StatusOK, "update agent avatar")
	if got := str(agentUpdated.body, "avatar"); got != "emoji:🪄" {
		t.Fatalf("agent avatar = %q, want emoji", got)
	}

	// --- Work group: preset avatar (shared pool) ---
	groupCreated := env.request(http.MethodPost, base+"/work-groups", token, map[string]any{
		"name": "头像工作群", "description": "", "members": []string{agentID},
		"avatar": "set:group:group-05-duo-sky",
	})
	expectStatus(t, groupCreated, http.StatusCreated, "create work group with preset avatar")
	groupID := str(groupCreated.body, "id")
	if got := str(groupCreated.body, "avatar"); got != "set:group:group-05-duo-sky" {
		t.Fatalf("group avatar = %q, want preset", got)
	}
	crossFamily := env.requestWithHeaders(http.MethodPut, base+"/work-groups/"+groupID, token, map[string]any{
		"name": "头像工作群", "description": "", "members": []string{agentID},
		"avatar": "set:project:project-05-plum",
	}, map[string]string{"If-Match": "1"})
	expectStatus(t, crossFamily, http.StatusOK, "accept shared preset on work group")
	if got := str(crossFamily.body, "avatar"); got != "set:project:project-05-plum" {
		t.Fatalf("work group avatar = %q, want shared preset", got)
	}

	// --- Clear avatar: empty string restores the default identifier ---
	cleared := env.requestWithHeaders(http.MethodPut, base+"/work-groups/"+groupID, token, map[string]any{
		"name": "头像工作群", "description": "", "members": []string{agentID}, "avatar": "",
	}, map[string]string{"If-Match": "2"})
	expectStatus(t, cleared, http.StatusOK, "clear work group avatar")
	if got := str(cleared.body, "avatar"); got != "" {
		t.Fatalf("group avatar = %q, want empty after clearing", got)
	}
}

// errorReason extracts details.reason from the error envelope for rejection assertions.
func errorReason(resp response) string {
	envelope, ok := resp.body["error"].(map[string]any)
	if !ok {
		return ""
	}
	details, ok := envelope["details"].(map[string]any)
	if !ok {
		return ""
	}
	reason, _ := details["reason"].(string)
	return reason
}

// uploadTestFile uploads a file to the workspace file library via the real endpoint and returns its file ID.
func uploadTestFile(t *testing.T, env *t13Env, token, workspaceID, name, contentType string, content []byte) string {
	t.Helper()
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	header := textproto.MIMEHeader{}
	header.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename="%s"`, name))
	header.Set("Content-Type", contentType)
	part, err := writer.CreatePart(header)
	if err != nil {
		t.Fatalf("create multipart part: %v", err)
	}
	if _, err := part.Write(content); err != nil {
		t.Fatalf("write multipart part: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close multipart writer: %v", err)
	}
	request, err := http.NewRequest(http.MethodPost, env.server.URL+"/api/v1/workspaces/"+workspaceID+"/files", &buf)
	if err != nil {
		t.Fatalf("build upload request: %v", err)
	}
	request.Header.Set("Content-Type", writer.FormDataContentType())
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Idempotency-Key", "avatar-upload-"+name)
	resp, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("upload file: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	var body map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode upload response: %v", err)
	}
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("upload file: status = %d, want 201 (body %v)", resp.StatusCode, body)
	}
	id, _ := body["id"].(string)
	if id == "" {
		t.Fatalf("upload file: missing id (body %v)", body)
	}
	return id
}

// seedAvatarMachine inserts a machine reporting claude-code capabilities,
// so agent create/update can exercise the real availability checks.
func seedAvatarMachine(t *testing.T, env *t13Env, workspaceID string) string {
	t.Helper()
	yes := true
	tools := []machine.Tool{{
		Tool: "claude-code", Installed: true, Version: "2.1.0", Authenticated: &yes, VersionSupported: &yes,
		Capabilities: []machine.Capability{
			{Name: "append_input", Status: "supported"},
			{Name: "resume_session", Status: "supported"},
			{Name: "tool_events", Status: "supported"},
			{Name: "usage_report", Status: "supported"},
			{Name: "model_select", Status: "supported"},
			{Name: "mcp", Status: "supported"},
			{Name: "skills", Status: "supported"},
		},
	}}
	payload, err := json.Marshal(tools)
	if err != nil {
		t.Fatalf("encode tools: %v", err)
	}
	var id string
	if err := env.pool.QueryRow(context.Background(), `
		INSERT INTO machines (workspace_id, name, os, arch, daemon_version, daemon_state, last_seen_at, tools)
		VALUES ($1, 'avatar-machine', 'linux', 'amd64', '0.1.0', 'online', now(), $2)
		RETURNING id`, workspaceID, payload).Scan(&id); err != nil {
		t.Fatalf("seed machine: %v", err)
	}
	return id
}

// pngBytes is a minimal valid 1×1 PNG used to exercise real image type validation.
var pngBytes = []byte{
	0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a,
	0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52,
	0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
	0x08, 0x06, 0x00, 0x00, 0x00, 0x1f, 0x15, 0xc4,
	0x89, 0x00, 0x00, 0x00, 0x0a, 0x49, 0x44, 0x41,
	0x54, 0x78, 0x9c, 0x63, 0x00, 0x01, 0x00, 0x00,
	0x05, 0x00, 0x01, 0x0d, 0x0a, 0x2d, 0xb4, 0x00,
	0x00, 0x00, 0x00, 0x49, 0x45, 0x4e, 0x44, 0xae,
	0x42, 0x60, 0x82,
}
