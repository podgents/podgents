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
	"mime/multipart"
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
		Code              int    `json:"code"`
		Msg               string `json:"msg"`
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

// invalidateToken clears the cached tenant_access_token if it still matches staleToken.
func (c *Client) invalidateToken(staleToken string) {
	c.mu.Lock()
	if staleToken == "" || c.cachedToken == staleToken {
		c.cachedToken = ""
		c.tokenExpiry = time.Time{}
	}
	c.mu.Unlock()
}

func isTokenInvalidErr(err error) bool {
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		return false
	}
	return apiErr.HTTPStatus == http.StatusUnauthorized || apiErr.Code == 99991663 || apiErr.Code == 99991664
}

func (c *Client) doAuthedJSON(ctx context.Context, method, path string, body any) ([]byte, error) {
	token, err := c.TenantAccessToken(ctx)
	if err != nil {
		return nil, err
	}
	raw, err := c.doJSON(ctx, method, path, token, body)
	if err != nil {
		if isTokenInvalidErr(err) {
			c.invalidateToken(token)
			fresh, tErr := c.TenantAccessToken(ctx)
			if tErr != nil {
				return nil, err
			}
			return c.doJSON(ctx, method, path, fresh, body)
		}
		return nil, err
	}
	// Feishu Open API may return HTTP 200 with a JSON error code for an invalidated token.
	var probe struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
	}
	if json.Unmarshal(raw, &probe) == nil && (probe.Code == 99991663 || probe.Code == 99991664) {
		c.invalidateToken(token)
		fresh, tErr := c.TenantAccessToken(ctx)
		if tErr != nil {
			return raw, nil
		}
		return c.doJSON(ctx, method, path, fresh, body)
	}
	return raw, nil
}

// GetBotInfo verifies credentials and fetches the bot's display name, avatar, and open_id.
func (c *Client) GetBotInfo(ctx context.Context) (BotInfo, error) {
	raw, err := c.doAuthedJSON(ctx, http.MethodGet, "/open-apis/bot/v3/info", nil)
	if err != nil {
		return BotInfo{}, err
	}
	var resp struct {
		Code int     `json:"code"`
		Msg  string  `json:"msg"`
		Bot  BotInfo `json:"bot"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return BotInfo{}, fmt.Errorf("decode bot info: %w", err)
	}
	if resp.Code != 0 {
		return BotInfo{}, &APIError{Code: resp.Code, Msg: resp.Msg}
	}
	return resp.Bot, nil
}

// SendMessage sends a message to a chat_id, open_id, user_id, or email and returns its message_id.
func (c *Client) SendMessage(ctx context.Context, receiveIDType, receiveID, msgType, contentJSON string) (string, error) {
	if receiveIDType == "" {
		receiveIDType = "chat_id"
	}
	path := "/open-apis/im/v1/messages?receive_id_type=" + url.QueryEscape(receiveIDType)
	body := map[string]any{
		"receive_id": receiveID,
		"msg_type":   msgType,
		"content":    contentJSON,
	}
	raw, err := c.doAuthedJSON(ctx, http.MethodPost, path, body)
	if err != nil {
		return "", err
	}
	var resp struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
		Data struct {
			MessageID string `json:"message_id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return "", fmt.Errorf("decode send message response: %w", err)
	}
	if resp.Code != 0 {
		return "", &APIError{Code: resp.Code, Msg: resp.Msg}
	}
	return resp.Data.MessageID, nil
}

// ReplyMessage replies to an existing Feishu message, optionally inside its thread.
func (c *Client) ReplyMessage(ctx context.Context, parentMessageID, msgType, contentJSON string, replyInThread bool) (string, error) {
	path := "/open-apis/im/v1/messages/" + url.PathEscape(parentMessageID) + "/reply"
	body := map[string]any{
		"msg_type": msgType,
		"content":  contentJSON,
	}
	if replyInThread {
		body["reply_in_thread"] = true
	}
	raw, err := c.doAuthedJSON(ctx, http.MethodPost, path, body)
	if err != nil {
		return "", err
	}
	var resp struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
		Data struct {
			MessageID string `json:"message_id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return "", fmt.Errorf("decode reply message response: %w", err)
	}
	if resp.Code != 0 {
		return "", &APIError{Code: resp.Code, Msg: resp.Msg}
	}
	return resp.Data.MessageID, nil
}

// UpdateCard updates an interactive card message in place.
func (c *Client) UpdateCard(ctx context.Context, messageID, cardJSON string) error {
	path := "/open-apis/im/v1/messages/" + url.PathEscape(messageID)
	raw, err := c.doAuthedJSON(ctx, http.MethodPatch, path, map[string]any{
		"content": cardJSON,
	})
	if err != nil {
		return err
	}
	var resp struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return err
	}
	if resp.Code != 0 {
		return &APIError{Code: resp.Code, Msg: resp.Msg}
	}
	return nil
}

// AddReaction adds an emoji reaction (e.g. "THINKING", "Typing", "DONE") to a message.
func (c *Client) AddReaction(ctx context.Context, messageID, emojiType string) (string, error) {
	path := "/open-apis/im/v1/messages/" + url.PathEscape(messageID) + "/reactions"
	raw, err := c.doAuthedJSON(ctx, http.MethodPost, path, map[string]any{
		"reaction_type": map[string]string{"emoji_type": emojiType},
	})
	if err != nil {
		return "", err
	}
	var resp struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
		Data struct {
			ReactionID string `json:"reaction_id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return "", err
	}
	if resp.Code != 0 {
		return "", &APIError{Code: resp.Code, Msg: resp.Msg}
	}
	return resp.Data.ReactionID, nil
}

// DeleteReaction removes a previously added emoji reaction from a message.
func (c *Client) DeleteReaction(ctx context.Context, messageID, reactionID string) error {
	if strings.TrimSpace(reactionID) == "" {
		return nil
	}
	path := "/open-apis/im/v1/messages/" + url.PathEscape(messageID) + "/reactions/" + url.PathEscape(reactionID)
	raw, err := c.doAuthedJSON(ctx, http.MethodDelete, path, nil)
	if err != nil {
		return err
	}
	var resp struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return err
	}
	if resp.Code != 0 {
		return &APIError{Code: resp.Code, Msg: resp.Msg}
	}
	return nil
}

// GetChatInfo resolves chat name and type metadata.
func (c *Client) GetChatInfo(ctx context.Context, chatID string) (ChatInfo, error) {
	path := "/open-apis/im/v1/chats/" + url.PathEscape(chatID)
	raw, err := c.doAuthedJSON(ctx, http.MethodGet, path, nil)
	if err != nil {
		return ChatInfo{}, err
	}
	var resp struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
		Data struct {
			Name     string `json:"name"`
			ChatMode string `json:"chat_mode"`
			ChatType string `json:"chat_type"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return ChatInfo{}, err
	}
	if resp.Code != 0 {
		return ChatInfo{}, &APIError{Code: resp.Code, Msg: resp.Msg}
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
	path := "/open-apis/contact/v3/users/" + url.PathEscape(openID) + "?user_id_type=open_id"
	raw, err := c.doAuthedJSON(ctx, http.MethodGet, path, nil)
	if err != nil {
		return UserProfile{}, err
	}
	var resp struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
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
	if err := json.Unmarshal(raw, &resp); err != nil {
		return UserProfile{}, err
	}
	if resp.Code != 0 {
		return UserProfile{}, &APIError{Code: resp.Code, Msg: resp.Msg}
	}
	u := resp.Data.User
	return UserProfile{
		OpenID:    u.OpenID,
		UnionID:   u.UnionID,
		Name:      u.Name,
		AvatarURL: u.Avatar.Avatar72,
	}, nil
}

// DownloadMessageResource downloads an image or file attachment referenced by an inbound message.
func (c *Client) DownloadMessageResource(ctx context.Context, messageID, fileKey, resourceType string, maxBytes int64) ([]byte, string, error) {
	token, err := c.TenantAccessToken(ctx)
	if err != nil {
		return nil, "", err
	}
	if resourceType == "" {
		resourceType = "file"
	}
	if maxBytes <= 0 || maxBytes > maxResourceBytes {
		maxBytes = maxResourceBytes
	}
	endpoint := c.baseURL + "/open-apis/im/v1/messages/" + url.PathEscape(messageID) + "/resources/" + url.PathEscape(fileKey) + "?type=" + url.QueryEscape(resourceType)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		apiErr := parseHTTPAPIError(resp.StatusCode, snippet)
		if isTokenInvalidErr(apiErr) {
			c.invalidateToken(token)
		}
		return nil, "", apiErr
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, "", err
	}
	if int64(len(data)) > maxBytes {
		return nil, "", fmt.Errorf("feishu resource exceeds %d bytes", maxBytes)
	}
	return data, resp.Header.Get("Content-Type"), nil
}

// UploadImage uploads an image for sending in IM messages and returns its image_key.
func (c *Client) UploadImage(ctx context.Context, filename string, data []byte) (string, error) {
	token, err := c.TenantAccessToken(ctx)
	if err != nil {
		return "", err
	}
	if filename == "" {
		filename = "image.png"
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("image_type", "message")
	part, err := mw.CreateFormFile("image", filename)
	if err != nil {
		return "", err
	}
	if _, err := part.Write(data); err != nil {
		return "", err
	}
	if err := mw.Close(); err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/open-apis/im/v1/images", &buf)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := c.http.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBodyBytes))
	if err != nil {
		return "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		apiErr := parseHTTPAPIError(resp.StatusCode, raw)
		if isTokenInvalidErr(apiErr) {
			c.invalidateToken(token)
		}
		return "", apiErr
	}
	var parsed struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
		Data struct {
			ImageKey string `json:"image_key"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", err
	}
	if parsed.Code != 0 {
		apiErr := &APIError{Code: parsed.Code, Msg: parsed.Msg}
		if isTokenInvalidErr(apiErr) {
			c.invalidateToken(token)
		}
		return "", apiErr
	}
	return parsed.Data.ImageKey, nil
}

// UploadFile uploads a file attachment for sending in IM messages and returns its file_key.
func (c *Client) UploadFile(ctx context.Context, filename string, data []byte) (string, error) {
	token, err := c.TenantAccessToken(ctx)
	if err != nil {
		return "", err
	}
	if filename == "" {
		filename = "attachment.bin"
	}
	fileType := inferFeishuFileType(filename)
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("file_type", fileType)
	_ = mw.WriteField("file_name", filename)
	part, err := mw.CreateFormFile("file", filename)
	if err != nil {
		return "", err
	}
	if _, err := part.Write(data); err != nil {
		return "", err
	}
	if err := mw.Close(); err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/open-apis/im/v1/files", &buf)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := c.http.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBodyBytes))
	if err != nil {
		return "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		apiErr := parseHTTPAPIError(resp.StatusCode, raw)
		if isTokenInvalidErr(apiErr) {
			c.invalidateToken(token)
		}
		return "", apiErr
	}
	var parsed struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
		Data struct {
			FileKey string `json:"file_key"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", err
	}
	if parsed.Code != 0 {
		apiErr := &APIError{Code: parsed.Code, Msg: parsed.Msg}
		if isTokenInvalidErr(apiErr) {
			c.invalidateToken(token)
		}
		return "", apiErr
	}
	return parsed.Data.FileKey, nil
}

func inferFeishuFileType(filename string) string {
	lower := strings.ToLower(filename)
	switch {
	case strings.HasSuffix(lower, ".pdf"):
		return "pdf"
	case strings.HasSuffix(lower, ".doc"), strings.HasSuffix(lower, ".docx"):
		return "doc"
	case strings.HasSuffix(lower, ".xls"), strings.HasSuffix(lower, ".xlsx"):
		return "xls"
	case strings.HasSuffix(lower, ".ppt"), strings.HasSuffix(lower, ".pptx"):
		return "ppt"
	case strings.HasSuffix(lower, ".mp4"):
		return "mp4"
	case strings.HasSuffix(lower, ".opus"):
		return "opus"
	default:
		return "stream"
	}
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
	var apiErr struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
	}
	if json.Unmarshal(raw, &apiErr) == nil && apiErr.Code != 0 {
		return &APIError{HTTPStatus: status, Code: apiErr.Code, Msg: apiErr.Msg}
	}
	return &APIError{HTTPStatus: status, Msg: strings.TrimSpace(string(raw))}
}
