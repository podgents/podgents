package llm

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDisabledClientMakesNoRequest(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
	}))
	defer server.Close()

	client := New(Config{BaseURL: ""})
	if client.Enabled() {
		t.Fatal("client without API key or base URL must be disabled")
	}
	_, err := client.GenerateText(context.Background(), "system", "hello")
	if !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("err = %v, want ErrNotConfigured", err)
	}
	if requests != 0 {
		t.Fatalf("disabled client sent %d requests", requests)
	}
}

func TestGenerateTextUsesConfiguredEndpointAndReturnsContent(t *testing.T) {
	var gotPath, gotAuth, gotModel string
	var gotMessages []chatMessage
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		var body chatRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
		}
		gotModel = body.Model
		gotMessages = body.Messages
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"  修复登录跳转  "}}]}`))
	}))
	defer server.Close()

	client := New(Config{APIKey: "test-key", BaseURL: server.URL + "/v1/", DefaultModel: "test-model"})
	if !client.Enabled() {
		t.Fatal("configured client must be enabled")
	}
	content, err := client.GenerateText(context.Background(), "system prompt", "用户首条消息")
	if err != nil {
		t.Fatalf("GenerateText: %v", err)
	}
	if content != "修复登录跳转" {
		t.Fatalf("content = %q", content)
	}
	if gotPath != "/v1/chat/completions" {
		t.Fatalf("path = %q, want /v1/chat/completions", gotPath)
	}
	if gotAuth != "Bearer test-key" {
		t.Fatalf("authorization = %q", gotAuth)
	}
	if gotModel != "test-model" {
		t.Fatalf("model = %q, want test-model", gotModel)
	}
	if len(gotMessages) != 2 || gotMessages[0].Role != "system" || gotMessages[1].Role != "user" {
		t.Fatalf("messages = %#v", gotMessages)
	}
	if gotMessages[1].Content != "用户首条消息" {
		t.Fatalf("user content = %q", gotMessages[1].Content)
	}
}

func TestGenerateTextAllowsKeylessLocalEndpoint(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if auth := r.Header.Get("Authorization"); auth != "" {
			t.Errorf("unexpected Authorization header %q", auth)
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"local title"}}]}`))
	}))
	defer server.Close()

	client := New(Config{BaseURL: server.URL})
	content, err := client.GenerateText(context.Background(), "", "hello")
	if err != nil {
		t.Fatalf("GenerateText: %v", err)
	}
	if content != "local title" {
		t.Fatalf("content = %q", content)
	}
}

func TestGenerateTextRejectsUpstreamFailureAndEmptyResponses(t *testing.T) {
	cases := map[string]struct {
		status int
		body   string
		want   string
	}{
		"upstream 500":  {http.StatusInternalServerError, "sensitive upstream body", "500"},
		"invalid json":  {http.StatusOK, "not json", "decode"},
		"empty choices": {http.StatusOK, `{"choices":[]}`, "no choices"},
		"empty content": {http.StatusOK, `{"choices":[{"message":{"content":"  "}}]}`, "empty content"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()
			client := New(Config{APIKey: "k", BaseURL: server.URL})
			_, err := client.GenerateText(context.Background(), "system", "hello")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want contains %q", err, tc.want)
			}
			if strings.Contains(err.Error(), "sensitive upstream body") {
				t.Fatal("error must not echo the upstream response body")
			}
		})
	}
}
