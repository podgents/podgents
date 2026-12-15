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
	netmail "net/mail"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/podgents/podgents/server/internal/feishu"
	"github.com/podgents/podgents/server/internal/mail"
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
	linkURL := buildAlertDeepLink(p.publicURL, payload.Link)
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

func (p *wecomChannelProvider) ValidateConfig(_ map[string]any) error {
	return nil
}

func (p *wecomChannelProvider) ValidateWithSecrets(_ map[string]any, secrets map[string]string) error {
	webhookURL := strings.TrimSpace(secrets["webhook_url"])
	if webhookURL == "" {
		return errors.New("webhook_url is required")
	}
	if _, err := feishu.ValidateWebhookURL(webhookURL); err != nil {
		return err
	}
	return nil
}

func (p *wecomChannelProvider) Send(ctx context.Context, channel Channel, payload DispatchPayload) error {
	webhookURL := strings.TrimSpace(channel.secretPlaintext["webhook_url"])
	if webhookURL == "" {
		return errors.New("wecom webhook_url is not configured")
	}
	if _, err := feishu.ValidateWebhookURL(webhookURL); err != nil {
		return err
	}

	statusLabel := "告警触发"
	color := "warning"
	if payload.Resolved {
		statusLabel = "告警恢复"
		color = "info"
	} else if payload.Event.Severity == SeverityCritical {
		color = "warning"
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
	client := p.httpClient
	if client == nil {
		client = feishu.NewSafeHTTPClient(defaultChannelHTTPTimeout)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, webhookURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return errors.New("invalid wecom webhook request")
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("wecom webhook request failed: %w", unwrapURLError(err))
	}
	defer func() { _ = resp.Body.Close() }()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, maxChannelRespBodyBytes))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("wecom webhook returned HTTP %d", resp.StatusCode)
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
	if _, err := feishu.ValidateWebhookURL(endpoint); err != nil {
		return err
	}
	return nil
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
	eventBody := map[string]any{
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
	}
	bodyBytes, err := json.Marshal(eventBody)
	if err != nil {
		return err
	}

	client := p.httpClient
	if client == nil {
		client = feishu.NewSafeHTTPClient(defaultChannelHTTPTimeout)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return errors.New("invalid webhook request")
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.Header.Set("User-Agent", "PodGents-Alerting/1.0")
	req.Header.Set("X-PodGents-Event", "alert."+status)
	if secret := strings.TrimSpace(channel.secretPlaintext["secret"]); secret != "" {
		ts := strconv.FormatInt(time.Now().UTC().Unix(), 10)
		mac := hmac.New(sha256.New, []byte(secret))
		_, _ = mac.Write([]byte(ts))
		_, _ = mac.Write([]byte("."))
		_, _ = mac.Write(bodyBytes)
		req.Header.Set("X-PodGents-Timestamp", ts)
		req.Header.Set("X-PodGents-Signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	}

	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("webhook delivery failed: %w", unwrapURLError(err))
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxChannelRespBodyBytes))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("webhook returned HTTP %d", resp.StatusCode)
	}
	return nil
}

type emailChannelProvider struct {
	publicURL string
	mailer    mail.Sender
	pool      *pgxpool.Pool
}

func (p *emailChannelProvider) Descriptor() ChannelDescriptor {
	return ChannelDescriptor{
		Type:      ChannelTypeEmail,
		Name:      map[string]string{"zh-CN": "邮件", "en": "Email"},
		Available: true,
		BuiltIn:   false,
		Fields: []ChannelField{
			{
				Key:         "recipients",
				Type:        "string",
				Required:    false,
				Placeholder: "oncall@example.com, ops@example.com",
				Label:       map[string]string{"zh-CN": "固定收件人（可选，逗号分隔）", "en": "Recipients (optional, comma-separated)"},
			},
		},
	}
}

func (p *emailChannelProvider) ValidateConfig(cfg map[string]any) error {
	if _, err := parseEmailRecipients(cfg); err != nil {
		return err
	}
	return nil
}

func (p *emailChannelProvider) ValidateWithSecrets(cfg map[string]any, _ map[string]string) error {
	if err := p.ValidateConfig(cfg); err != nil {
		return err
	}
	if p.mailer == nil || !p.mailer.Configured() {
		return errors.New("email_not_configured")
	}
	return nil
}

func (p *emailChannelProvider) Send(ctx context.Context, channel Channel, payload DispatchPayload) error {
	if p.mailer == nil || !p.mailer.Configured() {
		return errors.New("email_not_configured")
	}
	configured, err := parseEmailRecipients(channel.Config)
	if err != nil {
		return err
	}

	seen := make(map[string]bool, len(configured)+len(payload.Recipients))
	addrs := make([]string, 0, len(configured)+len(payload.Recipients))
	addAddr := func(raw string) {
		addr, parseErr := netmail.ParseAddress(strings.TrimSpace(raw))
		if parseErr != nil || addr == nil {
			return
		}
		clean := sanitizeHeaderValue(addr.Address)
		if clean == "" {
			return
		}
		key := strings.ToLower(clean)
		if seen[key] {
			return
		}
		seen[key] = true
		addrs = append(addrs, clean)
	}
	for _, addr := range configured {
		addAddr(addr)
	}

	if p.pool != nil && len(payload.Recipients) > 0 {
		userIDs := make([]string, 0, len(payload.Recipients))
		for _, uid := range payload.Recipients {
			if _, parseErr := uuid.Parse(strings.TrimSpace(uid)); parseErr == nil {
				userIDs = append(userIDs, strings.TrimSpace(uid))
			}
		}
		if len(userIDs) > 0 {
			rows, qErr := p.pool.Query(ctx, `
				SELECT email FROM users
				WHERE id = ANY($1::uuid[]) AND disabled_at IS NULL AND coalesce(email, '') <> ''`, userIDs)
			if qErr == nil {
				for rows.Next() {
					var email string
					if rows.Scan(&email) == nil {
						addAddr(email)
					}
				}
				rows.Close()
			}
		}
	}
	if len(addrs) == 0 {
		return errors.New("no valid email recipients configured or resolved")
	}

	tag := strings.ToUpper(strings.TrimSpace(payload.Event.Severity))
	if tag == "" {
		tag = "ALERT"
	}
	if payload.Resolved {
		tag = "RESOLVED"
	}
	subject := sanitizeHeaderValue(fmt.Sprintf("[PodGents][%s] %s", tag, strings.TrimSpace(payload.Event.RuleName)))

	var body strings.Builder
	if payload.Resolved {
		fmt.Fprintf(&body, "Status: RESOLVED\n")
	} else {
		fmt.Fprintf(&body, "Status: FIRING (%s)\n", strings.ToUpper(payload.Event.Severity))
	}
	fmt.Fprintf(&body, "Rule: %s\n", strings.TrimSpace(payload.Event.RuleName))
	if target := strings.TrimSpace(payload.Event.TargetName); target != "" {
		fmt.Fprintf(&body, "Target: %s (%s)\n", target, payload.Event.ScopeKind)
	}
	if val := strings.TrimSpace(payload.ValueText); val != "" {
		fmt.Fprintf(&body, "Value: %s\n", val)
	}
	if summary := strings.TrimSpace(payload.Summary); summary != "" {
		fmt.Fprintf(&body, "Summary: %s\n", summary)
	}
	if linkURL := buildAlertDeepLink(p.publicURL, payload.Link); linkURL != "" {
		fmt.Fprintf(&body, "\nView details: %s\n", linkURL)
	}
	bodyText := body.String()

	var sendErrs []string
	succeeded := 0
	for _, to := range addrs {
		if err := p.mailer.Send(ctx, to, subject, bodyText); err != nil {
			sendErrs = append(sendErrs, err.Error())
		} else {
			succeeded++
		}
	}
	if len(sendErrs) > 0 {
		err := fmt.Errorf("email delivery failed: %s", strings.Join(sendErrs, "; "))
		if succeeded > 0 {
			return &PartialDeliveryError{Succeeded: succeeded, Failed: len(sendErrs), Err: err}
		}
		return err
	}
	return nil
}

func parseEmailRecipients(cfg map[string]any) ([]string, error) {
	if cfg == nil {
		return nil, nil
	}
	raw, exists := cfg["recipients"]
	if !exists || raw == nil {
		return nil, nil
	}
	var parts []string
	switch v := raw.(type) {
	case string:
		fields := strings.FieldsFunc(v, func(r rune) bool {
			return r == ',' || r == ';' || r == '\n' || r == '\r'
		})
		parts = append(parts, fields...)
	case []string:
		parts = append(parts, v...)
	case []any:
		for _, item := range v {
			if s, ok := item.(string); ok {
				parts = append(parts, s)
			}
		}
	default:
		return nil, errors.New("recipients must be a string or list of email addresses")
	}

	out := make([]string, 0, len(parts))
	seen := make(map[string]bool, len(parts))
	for _, part := range parts {
		trimmed := strings.TrimSpace(part)
		if trimmed == "" {
			continue
		}
		if strings.ContainsAny(trimmed, "\r\n") {
			return nil, fmt.Errorf("invalid email recipient %q", trimmed)
		}
		parsed, err := netmail.ParseAddress(trimmed)
		if err != nil || parsed == nil || strings.TrimSpace(parsed.Address) == "" {
			return nil, fmt.Errorf("invalid email recipient %q", trimmed)
		}
		key := strings.ToLower(parsed.Address)
		if !seen[key] {
			seen[key] = true
			out = append(out, parsed.Address)
		}
	}
	if len(out) > 50 {
		return nil, errors.New("too many email recipients (max 50)")
	}
	return out, nil
}

func sanitizeHeaderValue(raw string) string {
	return strings.TrimSpace(strings.NewReplacer("\r", " ", "\n", " ").Replace(raw))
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
