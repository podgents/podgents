// Package feishu implements Feishu / Lark Open Platform REST, webhook, card,
// event callback, QR app registration, and WebSocket long-connection protocols.
package feishu

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	RegionFeishu = "feishu"
	RegionLark   = "lark"

	defaultFeishuBaseURL    = "https://open.feishu.cn"
	defaultLarkBaseURL      = "https://open.larksuite.com"
	defaultFeishuAccountURL = "https://accounts.feishu.cn"
	defaultLarkAccountURL   = "https://accounts.larksuite.com"

	defaultHTTPTimeout   = 15 * time.Second
	maxResponseBodyBytes = 4 << 20
	maxResourceBytes     = 25 << 20
	tokenRefreshSkew     = 5 * time.Minute
	maxCardContentRunes  = 28000

	errCodeTokenInvalid = 99991663
	errCodeTokenExpired = 99991664
)

// NormalizeRegion normalizes a region string to "feishu" (CN) or "lark" (global).
func NormalizeRegion(region string) string {
	if strings.EqualFold(strings.TrimSpace(region), RegionLark) {
		return RegionLark
	}
	return RegionFeishu
}

// OpenAPIBaseURL returns the Open Platform API origin for a region.
func OpenAPIBaseURL(region string) string {
	if NormalizeRegion(region) == RegionLark {
		return defaultLarkBaseURL
	}
	return defaultFeishuBaseURL
}

// AccountBaseURL returns the OAuth/registration origin for a region.
func AccountBaseURL(region string) string {
	if NormalizeRegion(region) == RegionLark {
		return defaultLarkAccountURL
	}
	return defaultFeishuAccountURL
}

// APIError represents a non-zero code returned by a Feishu/Lark Open API endpoint.
type APIError struct {
	HTTPStatus int
	Code       int
	Msg        string
}

func (e *APIError) Error() string {
	if e.Code != 0 {
		return fmt.Sprintf("feishu api error %d: %s", e.Code, e.Msg)
	}
	return fmt.Sprintf("feishu http %d: %s", e.HTTPStatus, e.Msg)
}

// BotInfo describes an authenticated Feishu/Lark application bot.
type BotInfo struct {
	AppName        string `json:"app_name"`
	AvatarURL      string `json:"avatar_url"`
	OpenID         string `json:"open_id"`
	ActivateStatus int    `json:"activate_status"`
}

// ChatInfo holds basic metadata for a Feishu chat.
type ChatInfo struct {
	ChatID   string `json:"chat_id"`
	Name     string `json:"name"`
	ChatMode string `json:"chat_mode"`
	ChatType string `json:"chat_type"`
}

// UserProfile holds minimal display metadata for a Feishu user.
type UserProfile struct {
	OpenID    string `json:"open_id"`
	UnionID   string `json:"union_id"`
	Name      string `json:"name"`
	AvatarURL string `json:"avatar_url"`
}

// Client calls Feishu/Lark Open Platform APIs for a single application credential pair.
type Client struct {
	appID     string
	appSecret string
	baseURL   string
	http      *http.Client

	mu          sync.Mutex
	cachedToken string
	tokenExpiry time.Time
}

// ClientOptions configures optional HTTP transport and base URL overrides.
type ClientOptions struct {
	Region     string
	BaseURL    string
	HTTPClient *http.Client
}

// NewClient creates a Feishu/Lark API client for an App ID and App Secret.
func NewClient(appID, appSecret string, opts ClientOptions) *Client {
	base := strings.TrimRight(strings.TrimSpace(opts.BaseURL), "/")
	if base == "" {
		base = OpenAPIBaseURL(opts.Region)
	}
	hc := opts.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: defaultHTTPTimeout}
	}
	return &Client{
		appID:     strings.TrimSpace(appID),
		appSecret: strings.TrimSpace(appSecret),
		baseURL:   base,
		http:      hc,
	}
}

// BaseURL returns the Open API base URL used by this client.
func (c *Client) BaseURL() string { return c.baseURL }

// AppID returns the configured application ID.
func (c *Client) AppID() string { return c.appID }

// TenantAccessToken returns a valid tenant_access_token, refreshing from Feishu when needed.
func (c *Client) TenantAccessToken(ctx context.Context) (string, error) {
	if c.appID == "" || c.appSecret == "" {
		return "", errors.New("feishu app_id and app_secret are required")
	}
	c.mu.Lock()
	if c.cachedToken != "" && time.Now().Add(tokenRefreshSkew).Before(c.tokenExpiry) {
		token := c.cachedToken
		c.mu.Unlock()
		return token, nil
	}
	c.mu.Unlock()

	payload := map[string]string{
		"app_id":     c.appID,
		"app_secret": c.appSecret,
	}
	raw, err := c.doJSON(ctx, http.MethodPost, "/open-apis/auth/v3/tenant_access_token/internal", "", payload)
	if err != nil {
		return "", err
	}
	var resp struct {
		apiStatus
		TenantAccessToken string `json:"tenant_access_token"`
		Expire            int    `json:"expire"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return "", fmt.Errorf("decode tenant_access_token: %w", err)
	}
	if resp.Code != 0 {
		return "", &APIError{Code: resp.Code, Msg: resp.Msg}
	}
	if resp.TenantAccessToken == "" {
		return "", errors.New("feishu returned empty tenant_access_token")
	}
	ttl := time.Duration(resp.Expire) * time.Second
	if ttl <= 0 {
		ttl = time.Hour
	}
	c.mu.Lock()
	c.cachedToken = resp.TenantAccessToken
	c.tokenExpiry = time.Now().Add(ttl)
	c.mu.Unlock()
	return resp.TenantAccessToken, nil
}

// GetBotInfo verifies credentials and fetches the bot's display name, avatar, and open_id.
func (c *Client) GetBotInfo(ctx context.Context) (BotInfo, error) {
	type botInfoResp struct {
		apiStatus
		Bot BotInfo `json:"bot"`
	}
	resp, err := callAuthed[botInfoResp](c, ctx, http.MethodGet, "/open-apis/bot/v3/info", nil, "decode bot info")
	if err != nil {
		return BotInfo{}, err
	}
	return resp.Bot, nil
}

// GetChatInfo resolves chat name and type metadata.
func (c *Client) GetChatInfo(ctx context.Context, chatID string) (ChatInfo, error) {
	type chatInfoResp struct {
		apiStatus
		Data struct {
			Name     string `json:"name"`
			ChatMode string `json:"chat_mode"`
			ChatType string `json:"chat_type"`
		} `json:"data"`
	}
	path := "/open-apis/im/v1/chats/" + url.PathEscape(chatID)
	resp, err := callAuthed[chatInfoResp](c, ctx, http.MethodGet, path, nil, "")
	if err != nil {
		return ChatInfo{}, err
	}
	return ChatInfo{
		ChatID:   chatID,
		Name:     resp.Data.Name,
		ChatMode: resp.Data.ChatMode,
		ChatType: resp.Data.ChatType,
	}, nil
}

// GetUserProfile fetches basic profile fields for a Feishu user by open_id.
func (c *Client) GetUserProfile(ctx context.Context, openID string) (UserProfile, error) {
	type userProfileResp struct {
		apiStatus
		Data struct {
			User struct {
				OpenID  string `json:"open_id"`
				UnionID string `json:"union_id"`
				Name    string `json:"name"`
				Avatar  struct {
					Avatar72 string `json:"avatar_72"`
				} `json:"avatar"`
			} `json:"user"`
		} `json:"data"`
	}
	path := "/open-apis/contact/v3/users/" + url.PathEscape(openID) + "?user_id_type=open_id"
	resp, err := callAuthed[userProfileResp](c, ctx, http.MethodGet, path, nil, "")
	if err != nil {
		return UserProfile{}, err
	}
	u := resp.Data.User
	return UserProfile{
		OpenID:    u.OpenID,
		UnionID:   u.UnionID,
		Name:      u.Name,
		AvatarURL: u.Avatar.Avatar72,
	}, nil
}

type apiStatus struct {
	Code int    `json:"code"`
	Msg  string `json:"msg"`
}

func (s apiStatus) status() apiStatus { return s }

// callAuthed sends an authenticated JSON API call, decodes the response once on the
// happy path, and retries once after refreshing the token if Feishu reports token expiry.
func callAuthed[R interface{ status() apiStatus }](c *Client, ctx context.Context, method, path string, body any, decodePrefix string) (R, error) {
	var zero R
	token, err := c.TenantAccessToken(ctx)
	if err != nil {
		return zero, err
	}
	raw, err := c.doJSON(ctx, method, path, token, body)
	if err != nil {
		if !isTokenInvalidErr(err) {
			return zero, err
		}
		c.invalidateToken(token)
		fresh, tErr := c.TenantAccessToken(ctx)
		if tErr != nil {
			return zero, err
		}
		raw, err = c.doJSON(ctx, method, path, fresh, body)
		if err != nil {
			return zero, err
		}
		token = fresh
	}

	out, err := decodeAPIResponse[R](raw, decodePrefix)
	if err != nil {
		return zero, err
	}
	st := out.status()
	// Feishu Open API may return HTTP 200 with a JSON error code for an invalidated token.
	if isTokenInvalidCode(st.Code) {
		c.invalidateToken(token)
		if fresh, tErr := c.TenantAccessToken(ctx); tErr == nil {
			raw2, err2 := c.doJSON(ctx, method, path, fresh, body)
			if err2 != nil {
				return zero, err2
			}
			out, err = decodeAPIResponse[R](raw2, decodePrefix)
			if err != nil {
				return zero, err
			}
			st = out.status()
		}
	}
	if st.Code != 0 {
		return zero, &APIError{Code: st.Code, Msg: st.Msg}
	}
	return out, nil
}

func decodeAPIResponse[R any](raw []byte, prefix string) (R, error) {
	var out R
	if err := json.Unmarshal(raw, &out); err != nil {
		var zero R
		if prefix != "" {
			return zero, fmt.Errorf("%s: %w", prefix, err)
		}
		return zero, err
	}
	return out, nil
}

// invalidateToken clears the cached tenant_access_token if it still matches staleToken.
func (c *Client) invalidateToken(staleToken string) {
	c.mu.Lock()
	if staleToken == "" || c.cachedToken == staleToken {
		c.cachedToken = ""
		c.tokenExpiry = time.Time{}
	}
	c.mu.Unlock()
}

func isTokenInvalidCode(code int) bool {
	return code == errCodeTokenInvalid || code == errCodeTokenExpired
}

func isTokenInvalidErr(err error) bool {
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		return false
	}
	return apiErr.HTTPStatus == http.StatusUnauthorized || isTokenInvalidCode(apiErr.Code)
}

func (c *Client) doJSON(ctx context.Context, method, path, bearerToken string, body any) ([]byte, error) {
	var bodyReader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		bodyReader = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, bodyReader)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json; charset=utf-8")
	}
	if bearerToken != "" {
		req.Header.Set("Authorization", "Bearer "+bearerToken)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBodyBytes))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, parseHTTPAPIError(resp.StatusCode, raw)
	}
	return raw, nil
}

func parseHTTPAPIError(status int, raw []byte) *APIError {
	var apiErr apiStatus
	if json.Unmarshal(raw, &apiErr) == nil && apiErr.Code != 0 {
		return &APIError{HTTPStatus: status, Code: apiErr.Code, Msg: apiErr.Msg}
	}
	return &APIError{HTTPStatus: status, Msg: strings.TrimSpace(string(raw))}
}
