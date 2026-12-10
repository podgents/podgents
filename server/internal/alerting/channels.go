package alerting

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/podgents/podgents/server/internal/feishu"
	"github.com/podgents/podgents/server/internal/notification"
)

const (
	ChannelTypeInApp   = "in_app"
	ChannelTypeFeishu  = "feishu"
	ChannelTypeWeCom   = "wecom"
	ChannelTypeSMS     = "sms"
	ChannelTypeVoice   = "voice"
	ChannelTypeWebhook = "webhook"
)

// ChannelField describes one configurable input for an alert notification channel.
type ChannelField struct {
	Key         string            `json:"key"`
	Type        string            `json:"type"` // string, secret, boolean
	Required    bool              `json:"required,omitempty"`
	Placeholder string            `json:"placeholder,omitempty"`
	Label       map[string]string `json:"label"`
}

// ChannelDescriptor advertises a channel type's metadata and availability to the UI and API.
type ChannelDescriptor struct {
	Type      string            `json:"type"`
	Name      map[string]string `json:"name"`
	Available bool              `json:"available"`
	BuiltIn   bool              `json:"built_in"`
	Fields    []ChannelField    `json:"fields,omitempty"`
}

// DispatchPayload carries alert notification context delivered through a ChannelProvider.
type DispatchPayload struct {
	WorkspaceID string
	Event       Event
	Resolved    bool
	Recipients  []string
	Summary     string
	ValueText   string
	Link        string
}

// ChannelProvider implements delivery for one notification channel type.
type ChannelProvider interface {
	Descriptor() ChannelDescriptor
	ValidateConfig(cfg map[string]any) error
	Send(ctx context.Context, channel Channel, payload DispatchPayload) error
}

// ChannelSecretValidator is optionally implemented by providers that validate encrypted secret fields.
type ChannelSecretValidator interface {
	ValidateWithSecrets(cfg map[string]any, secrets map[string]string) error
}

// ChannelRegistry holds all registered alert notification providers.
type ChannelRegistry struct {
	order     []string
	providers map[string]ChannelProvider
}

// NewChannelRegistry builds the default channel registry with in-app and Feishu notifications
// enabled alongside extensible stubs for upcoming enterprise channels.
func NewChannelRegistry(notifier *notification.Service) *ChannelRegistry {
	return NewChannelRegistryWithOptions(notifier, "", nil)
}

// NewChannelRegistryWithOptions constructs a channel registry with an optional public URL and HTTP client.
func NewChannelRegistryWithOptions(notifier *notification.Service, publicURL string, httpClient *http.Client) *ChannelRegistry {
	r := &ChannelRegistry{
		providers: map[string]ChannelProvider{},
	}
	r.Register(&inAppChannelProvider{notifier: notifier})
	r.Register(&feishuChannelProvider{publicURL: strings.TrimRight(strings.TrimSpace(publicURL), "/"), httpClient: httpClient})
	r.Register(plannedChannelProvider{desc: ChannelDescriptor{
		Type:      ChannelTypeWeCom,
		Name:      map[string]string{"zh-CN": "企业微信", "en": "WeCom"},
		Available: false,
		Fields: []ChannelField{
			{Key: "webhook_url", Type: "secret", Required: true, Placeholder: "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=...", Label: map[string]string{"zh-CN": "群机器人 Webhook", "en": "Bot Webhook URL"}},
		},
	}})
	r.Register(plannedChannelProvider{desc: ChannelDescriptor{
		Type:      ChannelTypeSMS,
		Name:      map[string]string{"zh-CN": "短信", "en": "SMS"},
		Available: false,
		Fields: []ChannelField{
			{Key: "provider", Type: "string", Required: true, Placeholder: "aliyun / tencent / twilio", Label: map[string]string{"zh-CN": "服务商", "en": "Provider"}},
			{Key: "api_key", Type: "secret", Required: true, Label: map[string]string{"zh-CN": "API 密钥", "en": "API Key"}},
		},
	}})
	r.Register(plannedChannelProvider{desc: ChannelDescriptor{
		Type:      ChannelTypeVoice,
		Name:      map[string]string{"zh-CN": "电话语音", "en": "Voice Call"},
		Available: false,
		Fields: []ChannelField{
			{Key: "provider", Type: "string", Required: true, Placeholder: "aliyun / twilio", Label: map[string]string{"zh-CN": "服务商", "en": "Provider"}},
			{Key: "api_key", Type: "secret", Required: true, Label: map[string]string{"zh-CN": "API 密钥", "en": "API Key"}},
		},
	}})
	r.Register(plannedChannelProvider{desc: ChannelDescriptor{
		Type:      ChannelTypeWebhook,
		Name:      map[string]string{"zh-CN": "Webhook", "en": "Webhook"},
		Available: false,
		Fields: []ChannelField{
			{Key: "url", Type: "string", Required: true, Placeholder: "https://hooks.example.com/alerts", Label: map[string]string{"zh-CN": "回调地址", "en": "Endpoint URL"}},
			{Key: "secret", Type: "secret", Label: map[string]string{"zh-CN": "鉴权密钥", "en": "Auth Secret"}},
		},
	}})
	return r
}

// Register adds or replaces a channel provider in the registry.
func (r *ChannelRegistry) Register(p ChannelProvider) {
	t := p.Descriptor().Type
	if _, exists := r.providers[t]; !exists {
		r.order = append(r.order, t)
	}
	r.providers[t] = p
}

// Get retrieves a provider by channel type.
func (r *ChannelRegistry) Get(channelType string) (ChannelProvider, bool) {
	p, ok := r.providers[channelType]
	return p, ok
}

// Catalog returns all channel descriptors in display order.
func (r *ChannelRegistry) Catalog() []ChannelDescriptor {
	out := make([]ChannelDescriptor, 0, len(r.order))
	for _, k := range r.order {
		out = append(out, r.providers[k].Descriptor())
	}
	return out
}

type inAppChannelProvider struct {
	notifier *notification.Service
}

func (p *inAppChannelProvider) Descriptor() ChannelDescriptor {
	return ChannelDescriptor{
		Type:      ChannelTypeInApp,
		Name:      map[string]string{"zh-CN": "站内信", "en": "In-App Inbox"},
		Available: true,
		BuiltIn:   true,
	}
}

func (p *inAppChannelProvider) ValidateConfig(_ map[string]any) error {
	return nil
}

func (p *inAppChannelProvider) Send(ctx context.Context, _ Channel, payload DispatchPayload) error {
	if p.notifier == nil || len(payload.Recipients) == 0 {
		return nil
	}
	notifType := notification.TypeAlertFiring
	sev := mapAlertSeverityToNotif(payload.Event.Severity)
	if payload.Resolved {
		notifType = notification.TypeAlertResolved
		sev = "success"
	}
	return p.notifier.Publish(ctx, notification.Input{
		WorkspaceID: payload.WorkspaceID,
		Category:    "alert",
		Type:        notifType,
		Severity:    sev,
		Link:        payload.Link,
		Recipients:  payload.Recipients,
		Metadata: map[string]any{
			"event_id":      payload.Event.ID,
			"rule_id":       payload.Event.RuleID,
			"rule_name":     payload.Event.RuleName,
			"scope_kind":    payload.Event.ScopeKind,
			"scope_id":      payload.Event.ScopeID,
			"target_name":   payload.Event.TargetName,
			"severity":      payload.Event.Severity,
			"metric_name":   payload.Event.MetricName,
			"trigger_value": payload.Event.TriggerValue,
			"threshold":     payload.Event.Threshold,
			"summary":       strings.TrimSpace(payload.Summary),
			"value_text":    strings.TrimSpace(payload.ValueText),
		},
	})
}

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
		appID := strings.TrimSpace(stringField(cfg, "app_id"))
		chatID := strings.TrimSpace(stringField(cfg, "chat_id"))
		if appID == "" {
			return errors.New("app_id is required for Feishu app alert channel")
		}
		if chatID == "" {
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
		if _, err := feishu.ValidateWebhookURL(webhookURL); err != nil {
			return err
		}
		return nil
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
	linkURL := ""
	if p.publicURL != "" && strings.TrimSpace(payload.Link) != "" {
		linkURL = p.publicURL + "/#/" + strings.TrimLeft(strings.TrimSpace(payload.Link), "/")
	}
	card := feishu.BuildAlertCard(feishu.AlertCardInput{
		Severity:   payload.Event.Severity,
		Resolved:   payload.Resolved,
		RuleName:   payload.Event.RuleName,
		TargetName: payload.Event.TargetName,
		ScopeKind:  payload.Event.ScopeKind,
		MetricName: payload.Event.MetricName,
		Summary:    payload.Summary,
		ValueText:  payload.ValueText,
		LinkURL:    linkURL,
	})

	mode := feishuChannelMode(channel.Config)
	if mode == "app" {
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

func feishuChannelMode(cfg map[string]any) string {
	mode := strings.ToLower(strings.TrimSpace(stringField(cfg, "mode")))
	if mode == "" {
		return "webhook"
	}
	return mode
}

func stringField(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	if v, ok := m[key].(string); ok {
		return v
	}
	return ""
}

func mapAlertSeverityToNotif(severity string) string {
	switch severity {
	case SeverityCritical:
		return "error"
	case SeverityWarning:
		return "warning"
	default:
		return "info"
	}
}

type plannedChannelProvider struct {
	desc ChannelDescriptor
}

func (p plannedChannelProvider) Descriptor() ChannelDescriptor { return p.desc }

func (p plannedChannelProvider) ValidateConfig(_ map[string]any) error {
	return fmt.Errorf("channel type %q is not yet enabled", p.desc.Type)
}

func (p plannedChannelProvider) Send(_ context.Context, _ Channel, _ DispatchPayload) error {
	return fmt.Errorf("channel type %q is not yet enabled", p.desc.Type)
}
