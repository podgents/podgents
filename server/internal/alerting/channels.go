package alerting

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/podgents/podgents/server/internal/feishu"
	"github.com/podgents/podgents/server/internal/notification"
)

const (
	ChannelTypeInApp   = "in_app"
	ChannelTypeFeishu  = "feishu"
	ChannelTypeWeCom   = "wecom"
	ChannelTypeWebhook = "webhook"
	ChannelTypeEmail   = "email"
	ChannelTypeSMS     = "sms"
	ChannelTypeVoice   = "voice"

	defaultChannelHTTPTimeout = 15 * time.Second
	maxChannelRespBodyBytes   = 4096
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

// NewChannelRegistry builds the default channel registry with in-app, Feishu, WeCom,
// Webhook, and Email channels enabled alongside planned stubs for SMS and voice.
func NewChannelRegistry(notifier *notification.Service) *ChannelRegistry {
	return NewChannelRegistryWithOptions(notifier, "", nil)
}

// PartialDeliveryError indicates a multi-recipient channel delivered to at least one
// recipient while failing for one or more remaining recipients.
type PartialDeliveryError struct {
	Succeeded int
	Failed    int
	Err       error
}

func (e *PartialDeliveryError) Error() string {
	if e == nil || e.Err == nil {
		return "partial delivery failure"
	}
	return e.Err.Error()
}

func (e *PartialDeliveryError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// NewChannelRegistryWithOptions constructs a channel registry with an optional public URL and HTTP client.
func NewChannelRegistryWithOptions(notifier *notification.Service, publicURL string, httpClient *http.Client) *ChannelRegistry {
	trimmedPublic := strings.TrimRight(strings.TrimSpace(publicURL), "/")
	if httpClient == nil {
		httpClient = feishu.NewSafeHTTPClient(defaultChannelHTTPTimeout)
	}
	r := &ChannelRegistry{
		providers: map[string]ChannelProvider{},
	}
	r.Register(&inAppChannelProvider{notifier: notifier})
	r.Register(&feishuChannelProvider{publicURL: trimmedPublic, httpClient: httpClient})
	r.Register(&wecomChannelProvider{publicURL: trimmedPublic, httpClient: httpClient})
	r.Register(&webhookChannelProvider{publicURL: trimmedPublic, httpClient: httpClient})
	r.Register(&emailChannelProvider{publicURL: trimmedPublic})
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

func (p *inAppChannelProvider) ValidateConfig(_ map[string]any) error { return nil }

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

func buildAlertDeepLink(publicURL, link string) string {
	base := strings.TrimRight(strings.TrimSpace(publicURL), "/")
	rel := strings.TrimSpace(link)
	if base == "" || rel == "" {
		return ""
	}
	rel = strings.TrimLeft(rel, "/")
	rel = strings.TrimPrefix(rel, "#/")
	rel = strings.TrimPrefix(rel, "#")
	rel = strings.TrimLeft(rel, "/")
	if rel == "" {
		return base
	}
	return base + "/#/" + rel
}

func unwrapURLError(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) && ue.Err != nil {
		return ue.Err
	}
	return err
}

func truncateUTF8Bytes(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	end := maxBytes
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end]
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
