package httpapi_test

import (
	"net/http"
	"testing"
)

// TestTopicTitleGeneratedFromFirstMessage covers automatic titles when creation omits a title:
// without an auxiliary model, it falls back to a deterministic title derived from the first message; explicit titles are preserved.
func TestTopicTitleGeneratedFromFirstMessage(t *testing.T) {
	env := newT07Env(t)
	token, userID := env.registerUser("auto-title@example.dev", "自动标题")
	workspaceID := env.createWorkspace(token, "自动标题空间")

	body := t07TopicBody("", "public", "directed", nil)
	body["first_message"] = map[string]any{"body_format": "markdown", "body": "# 修复登录跳转\n详情稍后补充"}
	created := env.createTopic(token, workspaceID, body)
	expectStatus(t, created, http.StatusCreated, "create topic without title")
	if got := str(created.body, "title"); got != "修复登录跳转" {
		t.Fatalf("generated title = %q, want 修复登录跳转", got)
	}

	explicit := t07TopicBody("手工标题", "public", "directed", nil)
	explicitCreated := env.createTopic(token, workspaceID, explicit)
	expectStatus(t, explicitCreated, http.StatusCreated, "create topic with explicit title")
	if got := str(explicitCreated.body, "title"); got != "手工标题" {
		t.Fatalf("explicit title = %q, want 手工标题", got)
	}

	parentID := str(created.body, "id")
	subtopic := map[string]any{
		"owner":        map[string]any{"kind": "user", "id": userID},
		"participants": []map[string]any{{"kind": "user", "id": userID}},
		"first_message": map[string]any{
			"body_format": "markdown",
			"body":        "把登录跳转的回归用例补上",
		},
	}
	subCreated := env.request(http.MethodPost,
		"/api/v1/workspaces/"+workspaceID+"/topics/"+parentID+"/subtopics", token, subtopic)
	expectStatus(t, subCreated, http.StatusCreated, "create subtopic without title")
	if got := str(subCreated.body, "title"); got != "把登录跳转的回归用例补上" {
		t.Fatalf("subtopic generated title = %q", got)
	}
}
