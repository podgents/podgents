package httpapi_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/podgents/podgents/server/internal/topic"
)

type stubTopicTitleGenerator struct {
	title  string
	source string
}

func (s *stubTopicTitleGenerator) Enabled() bool { return true }

func (s *stubTopicTitleGenerator) GenerateText(_ context.Context, _, userPrompt string) (string, error) {
	s.source = userPrompt
	return s.title, nil
}

// TestTopicTitleUsesConfiguredGenerator covers the model path of auto titles: the create
// endpoint passes the first message to the configured generator and writes the result to the topic.
func TestTopicTitleUsesConfiguredGenerator(t *testing.T) {
	generator := &stubTopicTitleGenerator{title: "「发布前检查」。"}
	env := newT07EnvWithOptions(t, topic.Options{Titles: generator})
	token, _ := env.registerUser("auto-title-llm@example.dev", "自动标题模型")
	workspaceID := env.createWorkspace(token, "自动标题模型空间")

	body := t07TopicBody("", "public", "directed", nil)
	body["first_message"] = map[string]any{"body_format": "markdown", "body": "上线前还需要确认哪些检查项"}
	created := env.createTopic(token, workspaceID, body)
	expectStatus(t, created, http.StatusCreated, "create topic with configured title generator")
	if got := str(created.body, "title"); got != "发布前检查" {
		t.Fatalf("generated title = %q, want 发布前检查", got)
	}
	if generator.source == "" {
		t.Fatal("title generator did not receive the first message")
	}
}
