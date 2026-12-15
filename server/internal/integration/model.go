// Package integration implements the extensible Agent Integrations Hub (starting with full
// bidirectional Feishu / Lark support), external identity binding, and personal push channels.
package integration

import (
	"time"

	"github.com/podgents/podgents/server/internal/identity"
)

// RequestMeta carries correlation identifiers for auditing and emitted events.
type RequestMeta = identity.RequestMeta

// Supported and planned external integration provider identifiers.
const (
	ProviderFeishu   = "feishu"
	ProviderSlack    = "slack"
	ProviderWeCom    = "wecom"
	ProviderDingTalk = "dingtalk"
	ProviderTelegram = "telegram"
	ProviderDiscord  = "discord"
)

// Connection transport modes supported by agent integrations.
const (
	ConnModeWebSocket = "websocket"
	ConnModeWebhook   = "webhook"
	ConnModePolling   = "polling"
)

// Connection runtime statuses persisted on agent_integrations.
const (
	StatusDisconnected = "disconnected"
	StatusConnecting   = "connecting"
	StatusConnected    = "connected"
	StatusError        = "error"
)

// Feishu-specific behavioral configuration defaults.
const (
	SessionModePerChat = "per_chat"
	SessionModeBotHome = "bot_home"

	GroupPolicyMentionOnly = "mention_only"
	GroupPolicyAll         = "all"

	ReplyFormatCard = "card"
	ReplyFormatText = "text"

	IdentityModeDelegatedFallback = "delegated_fallback"
	IdentityModeBoundOnly         = "bound_only"

	PushModeWebhook = "webhook"
	PushModeDM      = "dm"

	MaxIntegrationsPerAgent = 16
	MaxIntegrationNameRunes = 80
	PathTokenPrefix         = "intg_"
	BindTokenTTL            = 15 * time.Minute
	DeliveryRetention       = 24 * time.Hour
)

// Actor identifies who invoked an integration read or write operation.
type Actor struct {
	Kind       string // "user" | "agent" | "system"
	ID         string
	UserID     string
	RunID      string
	ManagesAny bool
	Provenance string
}

// UserActor constructs a human actor.
func UserActor(userID string, managesAny bool) Actor {
	return Actor{Kind: "user", ID: userID, UserID: userID, ManagesAny: managesAny}
}

// ProviderDescriptor advertises one integration provider in the extensible catalog.
type ProviderDescriptor struct {
	Provider        string            `json:"provider"`
	Category        string            `json:"category"` // "messaging"
	Name            map[string]string `json:"name"`
	Available       bool              `json:"available"`
	SupportsQR      bool              `json:"supports_qr,omitempty"`
	ConnectionModes []string          `json:"connection_modes,omitempty"`
	Capabilities    []string          `json:"capabilities,omitempty"`
}

// DefaultCatalog returns the built-in extensible provider catalog shown by the Agent Integrations Hub.
func DefaultCatalog() []ProviderDescriptor {
	return []ProviderDescriptor{
		{
			Provider:        ProviderFeishu,
			Category:        "messaging",
			Name:            map[string]string{"zh-CN": "飞书 / Lark", "en": "Feishu / Lark"},
			Available:       true,
			SupportsQR:      true,
			ConnectionModes: []string{ConnModeWebSocket, ConnModeWebhook},
			Capabilities:    []string{"dm", "group", "threads", "cards", "approvals", "files", "proactive_send"},
		},
		{
			Provider:        ProviderSlack,
			Category:        "messaging",
			Name:            map[string]string{"zh-CN": "Slack", "en": "Slack"},
			Available:       false,
			ConnectionModes: []string{ConnModeWebSocket, ConnModeWebhook},
			Capabilities:    []string{"dm", "group", "threads"},
		},
		{
			Provider:        ProviderWeCom,
			Category:        "messaging",
			Name:            map[string]string{"zh-CN": "企业微信", "en": "WeCom"},
			Available:       false,
			ConnectionModes: []string{ConnModeWebhook},
			Capabilities:    []string{"dm", "group"},
		},
		{
			Provider:        ProviderDingTalk,
			Category:        "messaging",
			Name:            map[string]string{"zh-CN": "钉钉", "en": "DingTalk"},
			Available:       false,
			ConnectionModes: []string{ConnModeWebSocket, ConnModeWebhook},
			Capabilities:    []string{"dm", "group"},
		},
		{
			Provider:        ProviderTelegram,
			Category:        "messaging",
			Name:            map[string]string{"zh-CN": "Telegram", "en": "Telegram"},
			Available:       false,
			ConnectionModes: []string{ConnModePolling, ConnModeWebhook},
			Capabilities:    []string{"dm", "group"},
		},
		{
			Provider:        ProviderDiscord,
			Category:        "messaging",
			Name:            map[string]string{"zh-CN": "Discord", "en": "Discord"},
			Available:       false,
			ConnectionModes: []string{ConnModeWebSocket},
			Capabilities:    []string{"dm", "group", "threads"},
		},
	}
}

// Integration is the externally visible view of one Agent external integration.
// Secret values are never serialized; only configured markers and field names are returned.
type Integration struct {
	ID               string         `json:"id"`
	WorkspaceID      string         `json:"workspace_id"`
	AgentID          string         `json:"agent_id"`
	AgentName        string         `json:"agent_name,omitempty"`
	Provider         string         `json:"provider"`
	Name             string         `json:"name"`
	Enabled          bool           `json:"enabled"`
	ConnectionMode   string         `json:"connection_mode"`
	Config           map[string]any `json:"config"`
	SecretConfigured bool           `json:"secret_configured"`
	SecretVersion    int            `json:"secret_version"`
	SecretFields     []string       `json:"secret_fields,omitempty"`
	CallbackPath     string         `json:"callback_path,omitempty"`
	CallbackURL      string         `json:"callback_url,omitempty"`
	DelegatedBy      string         `json:"delegated_by,omitempty"`
	ExternalID       string         `json:"external_id,omitempty"`
	ExternalName     string         `json:"external_name,omitempty"`
	ExternalAvatar   string         `json:"external_avatar,omitempty"`
	Status           string         `json:"status"`
	StatusMessage    string         `json:"status_message,omitempty"`
	LastConnectedAt  *time.Time     `json:"last_connected_at,omitempty"`
	LastEventAt      *time.Time     `json:"last_event_at,omitempty"`
	LastErrorAt      *time.Time     `json:"last_error_at,omitempty"`
	InboundCount     int64          `json:"inbound_count"`
	OutboundCount    int64          `json:"outbound_count"`
	ThreadCount      int            `json:"thread_count"`
	CreatedBy        string         `json:"created_by,omitempty"`
	Version          int            `json:"version"`
	CreatedAt        time.Time      `json:"created_at"`
	UpdatedAt        time.Time      `json:"updated_at"`
}

// CreateInput creates a new Agent integration.
type CreateInput struct {
	Provider       string            `json:"provider"`
	Name           string            `json:"name"`
	Enabled        *bool             `json:"enabled,omitempty"`
	ConnectionMode string            `json:"connection_mode,omitempty"`
	Config         map[string]any    `json:"config,omitempty"`
	Secrets        map[string]string `json:"secrets,omitempty"`
	DelegatedBy    string            `json:"delegated_by,omitempty"`
	SkipVerify     bool              `json:"skip_verify,omitempty"`
}

// UpdateInput partially updates an existing Agent integration.
type UpdateInput struct {
	Name            *string           `json:"name,omitempty"`
	Enabled         *bool             `json:"enabled,omitempty"`
	ConnectionMode  *string           `json:"connection_mode,omitempty"`
	Config          map[string]any    `json:"config,omitempty"`
	Secrets         map[string]string `json:"secrets,omitempty"`
	ClearSecrets    []string          `json:"clear_secrets,omitempty"`
	SecretOperation string            `json:"secret_operation,omitempty"` // keep, set, clear
	DelegatedBy     *string           `json:"delegated_by,omitempty"`
	SkipVerify      bool              `json:"skip_verify,omitempty"`
	IfMatch         *int              `json:"-"`
}

// TestResult reports the outcome of testing an integration's credentials and optional message push.
type TestResult struct {
	OK             bool   `json:"ok"`
	ExternalID     string `json:"external_id,omitempty"`
	ExternalName   string `json:"external_name,omitempty"`
	ExternalAvatar string `json:"external_avatar,omitempty"`
	MessageID      string `json:"message_id,omitempty"`
	Detail         string `json:"detail,omitempty"`
}

// TestInput optionally sends a test message to a chat_id or open_id in addition to verifying bot info.
type TestInput struct {
	ReceiveIDType string `json:"receive_id_type,omitempty"`
	ReceiveID     string `json:"receive_id,omitempty"`
	Text          string `json:"text,omitempty"`
}

// SendInput sends a proactive text or interactive card message through an Agent integration.
type SendInput struct {
	ReceiveIDType string `json:"receive_id_type,omitempty"` // chat_id, open_id
	ReceiveID     string `json:"receive_id,omitempty"`      // defaults to most recent active thread chat_id
	Format        string `json:"format,omitempty"`          // card, text
	Title         string `json:"title,omitempty"`
	Text          string `json:"text"`
	Link          string `json:"link,omitempty"`
}

// SendResult reports a delivered proactive outbound message.
type SendResult struct {
	MessageID     string `json:"message_id"`
	ReceiveIDType string `json:"receive_id_type"`
	ReceiveID     string `json:"receive_id"`
}

// ThreadBinding maps one external chat/thread to a PodGents topic.
type ThreadBinding struct {
	ID                    string    `json:"id"`
	IntegrationID         string    `json:"integration_id"`
	AgentID               string    `json:"agent_id"`
	ExternalChatID        string    `json:"external_chat_id"`
	ExternalThreadKey     string    `json:"external_thread_key,omitempty"`
	ChatType              string    `json:"chat_type"`
	ChatName              string    `json:"chat_name,omitempty"`
	TopicID               string    `json:"topic_id"`
	TopicTitle            string    `json:"topic_title,omitempty"`
	LastExternalMessageID string    `json:"last_external_message_id,omitempty"`
	LastActivityAt        time.Time `json:"last_activity_at"`
	Active                bool      `json:"active"`
	CreatedAt             time.Time `json:"created_at"`
}

// ExternalIdentity links a workspace user to an external platform account (e.g. Feishu open_id).
type ExternalIdentity struct {
	ID                string    `json:"id"`
	WorkspaceID       string    `json:"workspace_id"`
	UserID            string    `json:"user_id"`
	Provider          string    `json:"provider"`
	ExternalUserID    string    `json:"external_user_id"`
	ExternalUnionID   string    `json:"external_union_id,omitempty"`
	ExternalTenantKey string    `json:"external_tenant_key,omitempty"`
	DisplayName       string    `json:"display_name,omitempty"`
	AvatarURL         string    `json:"avatar_url,omitempty"`
	CreatedAt         time.Time `json:"created_at"`
	UpdatedAt         time.Time `json:"updated_at"`
}

// BindTokenPreview describes an unconsumed account-binding token before confirmation.
type BindTokenPreview struct {
	Provider       string    `json:"provider"`
	WorkspaceID    string    `json:"workspace_id"`
	WorkspaceName  string    `json:"workspace_name"`
	AgentName      string    `json:"agent_name,omitempty"`
	ExternalUserID string    `json:"external_user_id"`
	DisplayName    string    `json:"display_name,omitempty"`
	ExpiresAt      time.Time `json:"expires_at"`
}

// UserPushChannel is a user's personal external push notification setting (e.g. Feishu push).
type UserPushChannel struct {
	ID                    string              `json:"id,omitempty"`
	WorkspaceID           string              `json:"workspace_id"`
	UserID                string              `json:"user_id"`
	Provider              string              `json:"provider"`
	Name                  string              `json:"name"`
	Enabled               bool                `json:"enabled"`
	Mode                  string              `json:"mode"` // webhook | dm
	Config                map[string]any      `json:"config"`
	SecretConfigured      bool                `json:"secret_configured"`
	SecretFields          []string            `json:"secret_fields,omitempty"`
	LastDeliveredAt       *time.Time          `json:"last_delivered_at,omitempty"`
	LastError             string              `json:"last_error,omitempty"`
	BoundIdentity         *ExternalIdentity   `json:"bound_identity,omitempty"`
	AvailableIntegrations []IntegrationOption `json:"available_integrations,omitempty"`
	UpdatedAt             *time.Time          `json:"updated_at,omitempty"`
}

// IntegrationOption is a minimal workspace Feishu App reference offered when choosing personal DM push.
type IntegrationOption struct {
	ID           string `json:"id"`
	AgentID      string `json:"agent_id"`
	AgentName    string `json:"agent_name"`
	Name         string `json:"name"`
	ExternalName string `json:"external_name,omitempty"`
	Status       string `json:"status"`
}

// UserPushChannelInput updates a user's personal external push channel.
type UserPushChannelInput struct {
	Name            string            `json:"name,omitempty"`
	Enabled         bool              `json:"enabled"`
	Mode            string            `json:"mode"` // webhook | dm
	Config          map[string]any    `json:"config,omitempty"`
	Secrets         map[string]string `json:"secrets,omitempty"`
	ClearSecrets    []string          `json:"clear_secrets,omitempty"`
	SecretOperation string            `json:"secret_operation,omitempty"` // keep, set, clear
}

// QRBeginInput starts a Feishu QR code app provisioning session.
type QRBeginInput struct {
	Region string `json:"region,omitempty"`
}

// QRPollInput polls a Feishu QR code app provisioning session and optionally auto-creates the integration.
type QRPollInput struct {
	Region        string `json:"region,omitempty"`
	DeviceCode    string `json:"device_code"`
	Name          string `json:"name,omitempty"`
	SessionMode   string `json:"session_mode,omitempty"`
	GroupPolicy   string `json:"group_policy,omitempty"`
	ReplyFormat   string `json:"reply_format,omitempty"`
	ReplyInThread *bool  `json:"reply_in_thread,omitempty"`
	IdentityMode  string `json:"identity_mode,omitempty"`
	AutoCreate    *bool  `json:"auto_create,omitempty"`
}

// QRPollResponse returns the poll status and created integration once approved.
type QRPollResponse struct {
	Status      string       `json:"status"` // pending, approved, expired, denied
	Error       string       `json:"error,omitempty"`
	Integration *Integration `json:"integration,omitempty"`
}
