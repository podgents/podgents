package alerting

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/podgents/podgents/server/internal/feishu"
)

type feishuChannelProvider struct {
	publicURL  string
	httpClient *http.Client
	baseURL    string // optional override for tests
}

func (p *feishuChannelProvider) Descriptor() ChannelDescriptor {
	return ChannelDescriptor{
		Type:      ChannelTypeFeishu,
		Name:      map[string]string{"zh-CN": "飞书", "en": "Feishu / Lark"},
		Available: true,
		BuiltIn:   false,
		Fields: []ChannelField{
			{Key: "webhook_url", Type: "secret", Required: true, Placeholder: "https://open.feishu.cn/open-apis/bot/v2/hook/...", Label: map[string]string{"zh-CN": "机器人 Webhook", "en": "Bot Webhook URL"}},
			{Key: "sign_secret", Type: "secret", Label: map[string]string{"zh-CN": "签名密钥", "en": "Signing Secret"}},
		},
	}
}

func (p *feishuChannelProvider) ValidateConfig(cfg map[string]any) error {
	mode := feishuChannelMode(cfg)
	switch mode {
	case "webhook":
		return nil
	case "app":
		if strings.TrimSpace(stringField(cfg, "app_id")) == "" {
			return errors.New("app_id is required for Feishu app alert channel")
		}
		if strings.TrimSpace(stringField(cfg, "chat_id")) == "" {
			return errors.New("chat_id is required for Feishu app alert channel")
		}
		return nil
	default:
		return fmt.Errorf("unsupported feishu channel mode %q", mode)
	}
}

func (p *feishuChannelProvider) ValidateWithSecrets(cfg map[string]any, secrets map[string]string) error {
	if err := p.ValidateConfig(cfg); err != nil {
		return err
	}
	mode := feishuChannelMode(cfg)
	switch mode {
	case "webhook":
		webhookURL := strings.TrimSpace(secrets["webhook_url"])
		if webhookURL == "" {
			return errors.New("webhook_url is required")
		}
		_, err := feishu.ValidateWebhookURL(webhookURL)
		return err
	case "app":
		if strings.TrimSpace(secrets["app_secret"]) == "" {
			return errors.New("app_secret is required for Feishu app alert channel")
		}
		return nil
	default:
		return fmt.Errorf("unsupported feishu channel mode %q", mode)
	}
}

func (p *feishuChannelProvider) Send(ctx context.Context, channel Channel, payload DispatchPayload) error {
	card := feishu.BuildAlertCard(feishu.AlertCardInput{
		Severity:   payload.Event.Severity,
		Resolved:   payload.Resolved,
		RuleName:   payload.Event.RuleName,
		TargetName: payload.Event.TargetName,
		ScopeKind:  payload.Event.ScopeKind,
		MetricName: payload.Event.MetricName,
		Summary:    payload.Summary,
		ValueText:  payload.ValueText,
		LinkURL:    buildAlertDeepLink(p.publicURL, payload.Link),
	})

	if feishuChannelMode(channel.Config) == "app" {
		appID := strings.TrimSpace(stringField(channel.Config, "app_id"))
		chatID := strings.TrimSpace(stringField(channel.Config, "chat_id"))
		region := feishu.NormalizeRegion(stringField(channel.Config, "region"))
		appSecret := strings.TrimSpace(channel.secretPlaintext["app_secret"])
		if appID == "" || chatID == "" || appSecret == "" {
			return errors.New("feishu app alert channel is missing credentials or chat_id")
		}
		client := feishu.NewClient(appID, appSecret, feishu.ClientOptions{
			Region:     region,
			BaseURL:    p.baseURL,
			HTTPClient: p.httpClient,
		})
		_, err := client.SendMessage(ctx, "chat_id", chatID, "interactive", feishu.CardJSON(card))
		return err
	}

	webhookURL := strings.TrimSpace(channel.secretPlaintext["webhook_url"])
	signSecret := strings.TrimSpace(channel.secretPlaintext["sign_secret"])
	if webhookURL == "" {
		return errors.New("feishu webhook_url is not configured")
	}
	return feishu.SendWebhookCard(ctx, p.httpClient, webhookURL, signSecret, card)
}

type wecomChannelProvider struct {
	publicURL  string
	httpClient *http.Client
}

func (p *wecomChannelProvider) Descriptor() ChannelDescriptor {
	return ChannelDescriptor{
		Type:      ChannelTypeWeCom,
		Name:      map[string]string{"zh-CN": "企业微信", "en": "WeCom"},
		Available: true,
		BuiltIn:   false,
		Fields: []ChannelField{
			{Key: "webhook_url", Type: "secret", Required: true, Placeholder: "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=...", Label: map[string]string{"zh-CN": "群机器人 Webhook", "en": "Bot Webhook URL"}},
		},
	}
}

func (p *wecomChannelProvider) ValidateConfig(_ map[string]any) error { return nil }

func (p *wecomChannelProvider) ValidateWithSecrets(_ map[string]any, secrets map[string]string) error {
	webhookURL := strings.TrimSpace(secrets["webhook_url"])
	if webhookURL == "" {
		return errors.New("webhook_url is required")
	}
	_, err := feishu.ValidateWebhookURL(webhookURL)
	return err
}

func (p *wecomChannelProvider) Send(ctx context.Context, channel Channel, payload DispatchPayload) error {
	webhookURL := strings.TrimSpace(channel.secretPlaintext["webhook_url"])
	if webhookURL == "" {
		return errors.New("wecom webhook_url is not configured")
	}
	if _, err := feishu.ValidateWebhookURL(webhookURL); err != nil {
		return err
	}

	statusLabel, color := "告警触发", "warning"
	if payload.Resolved {
		statusLabel, color = "告警恢复", "info"
	}

	var b strings.Builder
	fmt.Fprintf(&b, "## <font color=\"%s\">[%s]</font> %s\n", color, statusLabel, strings.TrimSpace(payload.Event.RuleName))
	if payload.Event.Severity != "" {
		fmt.Fprintf(&b, "> 级别：%s\n", strings.ToUpper(payload.Event.Severity))
	}
	if target := strings.TrimSpace(payload.Event.TargetName); target != "" {
		fmt.Fprintf(&b, "> 对象：%s", target)
		if payload.Event.ScopeKind != "" {
			fmt.Fprintf(&b, " (%s)", payload.Event.ScopeKind)
		}
		b.WriteByte('\n')
	}
	if val := strings.TrimSpace(payload.ValueText); val != "" {
		fmt.Fprintf(&b, "> 触发值：%s\n", val)
	}
	if summary := strings.TrimSpace(payload.Summary); summary != "" {
		fmt.Fprintf(&b, "> 详情：%s\n", summary)
	}
	if linkURL := buildAlertDeepLink(p.publicURL, payload.Link); linkURL != "" {
		fmt.Fprintf(&b, "\n[查看告警详情](%s)", linkURL)
	}

	bodyBytes, err := json.Marshal(map[string]any{
		"msgtype": "markdown",
		"markdown": map[string]string{
			"content": truncateUTF8Bytes(b.String(), 4000),
		},
	})
	if err != nil {
		return err
	}

	statusCode, respBody, err := postWebhookJSON(ctx, p.httpClient, webhookURL, bodyBytes, nil, "invalid wecom webhook request", "wecom webhook request failed")
	if err != nil {
		return err
	}
	if statusCode < 200 || statusCode >= 300 {
		return fmt.Errorf("wecom webhook returned HTTP %d", statusCode)
	}
	var wecomResp struct {
		ErrCode int    `json:"errcode"`
		ErrMsg  string `json:"errmsg"`
	}
	if len(respBody) > 0 && json.Unmarshal(respBody, &wecomResp) == nil && wecomResp.ErrCode != 0 {
		return fmt.Errorf("wecom webhook error %d: %s", wecomResp.ErrCode, strings.TrimSpace(wecomResp.ErrMsg))
	}
	return nil
}

type webhookChannelProvider struct {
	publicURL  string
	httpClient *http.Client
}

func (p *webhookChannelProvider) Descriptor() ChannelDescriptor {
	return ChannelDescriptor{
		Type:      ChannelTypeWebhook,
		Name:      map[string]string{"zh-CN": "Webhook", "en": "Webhook"},
		Available: true,
		BuiltIn:   false,
		Fields: []ChannelField{
			{Key: "url", Type: "string", Required: true, Placeholder: "https://hooks.example.com/alerts", Label: map[string]string{"zh-CN": "回调地址", "en": "Endpoint URL"}},
			{Key: "secret", Type: "secret", Label: map[string]string{"zh-CN": "签名密钥", "en": "Signing Secret"}},
		},
	}
}

func (p *webhookChannelProvider) ValidateConfig(cfg map[string]any) error {
	endpoint := strings.TrimSpace(stringField(cfg, "url"))
	if endpoint == "" {
		return errors.New("url is required")
	}
	_, err := feishu.ValidateWebhookURL(endpoint)
	return err
}

func (p *webhookChannelProvider) ValidateWithSecrets(cfg map[string]any, _ map[string]string) error {
	return p.ValidateConfig(cfg)
}

func (p *webhookChannelProvider) Send(ctx context.Context, channel Channel, payload DispatchPayload) error {
	endpoint := strings.TrimSpace(stringField(channel.Config, "url"))
	if endpoint == "" {
		return errors.New("webhook url is not configured")
	}
	if _, err := feishu.ValidateWebhookURL(endpoint); err != nil {
		return err
	}

	status := "firing"
	if payload.Resolved {
		status = "resolved"
	}
	bodyBytes, err := json.Marshal(map[string]any{
		"event_id":      payload.Event.ID,
		"workspace_id":  payload.WorkspaceID,
		"status":        status,
		"rule_id":       payload.Event.RuleID,
		"rule_name":     payload.Event.RuleName,
		"severity":      payload.Event.Severity,
		"scope_kind":    payload.Event.ScopeKind,
		"scope_id":      payload.Event.ScopeID,
		"target_name":   payload.Event.TargetName,
		"metric_name":   payload.Event.MetricName,
		"trigger_expr":  payload.Event.TriggerExpr,
		"trigger_value": payload.Event.TriggerValue,
		"threshold":     payload.Event.Threshold,
		"operator":      payload.Event.Operator,
		"summary":       strings.TrimSpace(payload.Summary),
		"value_text":    strings.TrimSpace(payload.ValueText),
		"labels":        payload.Event.Labels,
		"annotations":   payload.Event.Annotations,
		"started_at":    payload.Event.StartedAt,
		"resolved_at":   payload.Event.ResolvedAt,
		"link":          buildAlertDeepLink(p.publicURL, payload.Link),
	})
	if err != nil {
		return err
	}

	headers := map[string]string{
		"User-Agent":       "PodGents-Alerting/1.0",
		"X-PodGents-Event": "alert." + status,
	}
	if secret := strings.TrimSpace(channel.secretPlaintext["secret"]); secret != "" {
		ts := strconv.FormatInt(time.Now().UTC().Unix(), 10)
		mac := hmac.New(sha256.New, []byte(secret))
		_, _ = mac.Write([]byte(ts))
		_, _ = mac.Write([]byte("."))
		_, _ = mac.Write(bodyBytes)
		headers["X-PodGents-Timestamp"] = ts
		headers["X-PodGents-Signature"] = "sha256=" + hex.EncodeToString(mac.Sum(nil))
	}

	statusCode, _, err := postWebhookJSON(ctx, p.httpClient, endpoint, bodyBytes, headers, "invalid webhook request", "webhook delivery failed")
	if err != nil {
		return err
	}
	if statusCode < 200 || statusCode >= 300 {
		return fmt.Errorf("webhook returned HTTP %d", statusCode)
	}
	return nil
}

// postWebhookJSON sends an HTTP POST with JSON payload using the SSRF-safe client and reads a bounded response body.
func postWebhookJSON(ctx context.Context, client *http.Client, endpoint string, body []byte, headers map[string]string, reqErrMsg, sendErrPrefix string) (int, []byte, error) {
	if client == nil {
		client = feishu.NewSafeHTTPClient(defaultChannelHTTPTimeout)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return 0, nil, errors.New(reqErrMsg)
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("%s: %w", sendErrPrefix, unwrapURLError(err))
	}
	defer func() { _ = resp.Body.Close() }()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, maxChannelRespBodyBytes))
	return resp.StatusCode, respBody, nil
}
