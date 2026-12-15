package alerting

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestFeishuChannelProviderValidationAndWebhookDelivery(t *testing.T) {
	var mu sync.Mutex
	var lastReqPath string
	var lastBody map[string]any

	client := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			raw, _ := io.ReadAll(r.Body)
			var body map[string]any
			_ = json.Unmarshal(raw, &body)
			mu.Lock()
			lastReqPath = r.URL.String()
			lastBody = body
			mu.Unlock()
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"code":0,"msg":"success"}`)),
			}, nil
		}),
	}

	reg := NewChannelRegistryWithOptions(nil, "https://podgents.example.com", client)
	rawProvider, ok := reg.Get(ChannelTypeFeishu)
	if !ok {
		t.Fatal("feishu channel provider not registered")
	}
	if !rawProvider.Descriptor().Available {
		t.Fatal("feishu channel provider should be available")
	}

	validator, ok := rawProvider.(ChannelSecretValidator)
	if !ok {
		t.Fatal("feishu provider must implement ChannelSecretValidator")
	}

	// Reject SSRF / non-HTTPS webhook URL.
	if err := validator.ValidateWithSecrets(map[string]any{"mode": "webhook"}, map[string]string{
		"webhook_url": "http://127.0.0.1:8080/hook",
	}); err == nil {
		t.Fatal("expected loopback webhook URL to be rejected")
	}
	// Accept valid HTTPS webhook URL.
	if err := validator.ValidateWithSecrets(map[string]any{"mode": "webhook"}, map[string]string{
		"webhook_url": "https://open.feishu.cn/open-apis/bot/v2/hook/test-123",
		"sign_secret": "sec-abc",
	}); err != nil {
		t.Fatalf("unexpected validation error: %v", err)
	}

	// Deliver firing alert card through webhook mode.
	ch := Channel{
		ID:          "ch-1",
		ChannelType: ChannelTypeFeishu,
		Name:        "On-Call Feishu",
		Enabled:     true,
		Config:      map[string]any{"mode": "webhook"},
		secretPlaintext: map[string]string{
			"webhook_url": "https://open.feishu.cn/open-apis/bot/v2/hook/test-123",
			"sign_secret": "sec-abc",
		},
	}
	err := rawProvider.Send(context.Background(), ch, DispatchPayload{
		WorkspaceID: "ws-1",
		Event: Event{
			ID:           "ev-1",
			RuleName:     "High CPU Usage",
			Severity:     SeverityCritical,
			TargetName:   "prod-node-1",
			TriggerValue: 96.4,
			Threshold:    85,
			Operator:     ">=",
			StartedAt:    time.Now().UTC(),
		},
		Summary:   "CPU reached 96.4%",
		ValueText: "96.4% >= 85%",
		Link:      "/#/monitoring?tab=alerts&event=ev-1",
	})
	if err != nil {
		t.Fatalf("webhook send failed: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if lastReqPath != "https://open.feishu.cn/open-apis/bot/v2/hook/test-123" {
		t.Fatalf("unexpected webhook URL: %s", lastReqPath)
	}
	if lastBody["msg_type"] != "interactive" {
		t.Fatalf("msg_type = %v, want interactive", lastBody["msg_type"])
	}
	if lastBody["sign"] == "" || lastBody["timestamp"] == "" {
		t.Fatalf("expected signed webhook payload, got %+v", lastBody)
	}
}

func TestFeishuChannelProviderAppModeDelivery(t *testing.T) {
	var mu sync.Mutex
	var tokenCalls, msgCalls int
	var sentReceiveID string

	client := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			mu.Lock()
			defer mu.Unlock()
			switch {
			case strings.HasSuffix(r.URL.Path, "/auth/v3/tenant_access_token/internal"):
				tokenCalls++
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(strings.NewReader(`{"code":0,"tenant_access_token":"t-app-token","expire":7200}`)),
				}, nil
			case strings.HasSuffix(r.URL.Path, "/im/v1/messages"):
				msgCalls++
				raw, _ := io.ReadAll(r.Body)
				var body map[string]any
				_ = json.Unmarshal(raw, &body)
				sentReceiveID, _ = body["receive_id"].(string)
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(strings.NewReader(`{"code":0,"data":{"message_id":"om_alert_1"}}`)),
				}, nil
			default:
				t.Fatalf("unexpected Feishu request: %s %s", r.Method, r.URL.String())
				return nil, nil
			}
		}),
	}

	reg := NewChannelRegistryWithOptions(nil, "https://podgents.example.com", client)
	rawProvider, _ := reg.Get(ChannelTypeFeishu)
	validator := rawProvider.(ChannelSecretValidator)

	if err := validator.ValidateWithSecrets(
		map[string]any{"mode": "app", "region": "feishu", "app_id": "cli_test", "chat_id": "oc_group_1"},
		map[string]string{"app_secret": "sec_test"},
	); err != nil {
		t.Fatalf("valid app config rejected: %v", err)
	}

	ch := Channel{
		ID:          "ch-app-1",
		ChannelType: ChannelTypeFeishu,
		Name:        "Ops Bot Group",
		Enabled:     true,
		Config:      map[string]any{"mode": "app", "region": "feishu", "app_id": "cli_test", "chat_id": "oc_group_1"},
		secretPlaintext: map[string]string{
			"app_secret": "sec_test",
		},
	}
	err := rawProvider.Send(context.Background(), ch, DispatchPayload{
		WorkspaceID: "ws-1",
		Event: Event{
			ID:         "ev-2",
			RuleName:   "Pod CrashLoop",
			Severity:   SeverityWarning,
			TargetName: "api-server",
			StartedAt:  time.Now().UTC(),
		},
		Resolved: true,
		Summary:  "Recovered",
		Link:     "/#/monitoring?tab=alerts&event=ev-2",
	})
	if err != nil {
		t.Fatalf("app mode send failed: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if tokenCalls != 1 || msgCalls != 1 || sentReceiveID != "oc_group_1" {
		t.Fatalf("unexpected app delivery state: tokenCalls=%d msgCalls=%d receiveID=%q", tokenCalls, msgCalls, sentReceiveID)
	}
}
