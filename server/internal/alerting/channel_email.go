package alerting

import (
	"context"
	"errors"
	"fmt"
	netmail "net/mail"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/podgents/podgents/server/internal/mail"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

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
	_, err := parseEmailRecipients(cfg)
	return err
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
			trimmed := strings.TrimSpace(uid)
			if _, parseErr := uuid.Parse(trimmed); parseErr == nil {
				userIDs = append(userIDs, trimmed)
			}
		}
		if len(userIDs) > 0 {
			if emails, qErr := sqlkit.QueryScalars[string](ctx, p.pool, `
				SELECT email FROM users
				WHERE id = ANY($1::uuid[]) AND disabled_at IS NULL AND coalesce(email, '') <> ''`, userIDs); qErr == nil {
				for _, email := range emails {
					addAddr(email)
				}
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
