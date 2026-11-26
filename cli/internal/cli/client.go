package cli

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// Client is the CLI's control-plane client. The CLI does not implement business rules: all validation happens in the control plane;
// this layer only handles auth headers, stable error-code decoding and structured output.
type Client struct {
	BaseURL string
	Token   string
	HTTP    *http.Client
	// OperationID is the retry credential for a single privilege escalation (--operation-id): retry the same operation with it after approval.
	// Empty means no escalation; the server binds it to the target and request digest, rejecting a different target or body.
	OperationID string
}

// setOperationHeader sets the escalation ID request header when in use.
func (c *Client) setOperationHeader(request *http.Request) {
	if id := strings.TrimSpace(c.OperationID); id != "" {
		request.Header.Set("X-PodGents-Operation-Id", id)
	}
}

// NewClient constructs a client.
func NewClient(baseURL, token string) *Client {
	return &Client{
		BaseURL: strings.TrimRight(baseURL, "/"),
		Token:   token,
		HTTP:    &http.Client{Timeout: 20 * time.Second},
	}
}

// WithNoTimeout returns a copy without an overall timeout, for SSE following and large downloads:
// their duration depends on data size or the user, so a fixed overall timeout would break long connections.
func (c *Client) WithNoTimeout() *Client {
	clone := *c
	clone.HTTP = &http.Client{}
	return &clone
}

// httpClientFor returns the HTTP client used for this request.
//
// When the caller sets a context deadline (e.g. the CLI's --timeout), http.Client.Timeout is not applied on top:
// the fixed 20s default would fire before the user's explicit limit, making a valid explicit timeout useless.
// Calls without a deadline keep the default cap to avoid hanging forever.
func (c *Client) httpClientFor(ctx context.Context) *http.Client {
	if _, ok := ctx.Deadline(); ok && c.HTTP != nil && c.HTTP.Timeout > 0 {
		clone := *c.HTTP
		clone.Timeout = 0
		return &clone
	}
	return c.HTTP
}

// ServerError is a contract error returned by the control plane. Fields map one-to-one to APIError;
// no extra `http_status` is invented (the contract has no such field; exit codes map from status, see ExitCodeFor).
type ServerError struct {
	Status     int
	Code       v1.ErrorCode
	MessageKey string
	Retryable  bool
	RequestID  string
	TraceID    string
	Details    map[string]any
}

// Error keeps the code and status as the first two facts and appends the server's stable reason
// when it sent one: `forbidden` alone does not say which rule rejected the call.
func (e *ServerError) Error() string {
	if e.Code == "" {
		return fmt.Sprintf("server error (http %d)", e.Status)
	}
	if reason := e.Reason(); reason != "" {
		return fmt.Sprintf("server error %s (http %d): %s", e.Code, e.Status, reason)
	}
	return fmt.Sprintf("server error %s (http %d)", e.Code, e.Status)
}

// APIError converts the server error into an error document identical to the API's.
func (e *ServerError) APIError() v1.APIError {
	code := e.Code
	if code == "" {
		code = v1.ErrUnavailable
	}
	apiErr := v1.NewAPIError(code, e.Details)
	apiErr.MessageKey = e.MessageKey
	apiErr.Retryable = e.Retryable
	apiErr.RequestID = e.RequestID
	apiErr.TraceID = e.TraceID
	return apiErr
}

// Reason returns details.reason, the server's stable reason code, for tests and scripts.
func (e *ServerError) Reason() string {
	reason, _ := e.Details["reason"].(string)
	return reason
}

// Meta is instance metadata.
type Meta struct {
	Product       string          `json:"product"`
	APIVersion    string          `json:"api_version"`
	SchemaVersion string          `json:"schema_version"`
	InstanceMode  string          `json:"instance_mode"`
	Locales       []string        `json:"locales"`
	DefaultLocale string          `json:"default_locale"`
	Features      map[string]bool `json:"features"`
}

// FetchMeta fetches instance metadata.
func (c *Client) FetchMeta(ctx context.Context) (Meta, error) {
	var meta Meta
	err := c.get(ctx, "/api/v1/meta", &meta)
	return meta, err
}

// Workspace is a workspace summary.
type Workspace struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Role        string `json:"role"`
	MemberCount int    `json:"member_count"`
}

// ListWorkspaces lists workspaces visible to the current user.
func (c *Client) ListWorkspaces(ctx context.Context) ([]Workspace, error) {
	var payload struct {
		Items []Workspace `json:"items"`
	}
	if err := c.get(ctx, "/api/v1/workspaces", &payload); err != nil {
		return nil, err
	}
	return payload.Items, nil
}

// User is the current session user.
type User struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name"`
	Email       string `json:"email"`
	Locale      string `json:"locale"`
	Timezone    string `json:"timezone"`
}

// Session is the response of /auth/session.
type Session struct {
	User       User        `json:"user"`
	Workspaces []Workspace `json:"workspaces"`
}

// Session returns the current identity and visible workspaces; session state is authoritative on the server.
func (c *Client) Session(ctx context.Context) (Session, error) {
	var session Session
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/auth/session", nil, "", &session)
	return session, err
}

// Machine is a machine registration summary; it contains no credentials.
type Machine struct {
	ID            string     `json:"id"`
	Name          string     `json:"name"`
	OS            string     `json:"os"`
	Arch          string     `json:"arch"`
	DaemonVersion string     `json:"daemon_version"`
	DaemonState   string     `json:"daemon_state"`
	LastSeenAt    *time.Time `json:"last_seen_at,omitempty"`
	Tools         []struct {
		Tool             string `json:"tool"`
		Installed        bool   `json:"installed"`
		Version          string `json:"version"`
		Authenticated    *bool  `json:"authenticated,omitempty"`
		VersionSupported *bool  `json:"version_supported,omitempty"`
		Reason           string `json:"reason"`
		Capabilities     []struct {
			Name   string `json:"name"`
			Status string `json:"status"`
			Note   string `json:"note"`
		} `json:"capabilities"`
	} `json:"tools"`
	Registrations []struct {
		WorkspaceID string `json:"workspace_id"`
		State       string `json:"state"`
	} `json:"registrations"`
}

// ListMachines lists machine registrations in a workspace.
func (c *Client) ListMachines(ctx context.Context, workspaceID string) ([]Machine, error) {
	var items []Machine
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/machines", nil, "", &items)
	return items, err
}

// ConnectToken is a one-time onboarding instruction; Token appears only in this response.
type ConnectToken struct {
	Token          string    `json:"token"`
	ExpiresAt      time.Time `json:"expires_at"`
	InstallCommand string    `json:"install_command"`
}

// CreateConnectToken creates a time-limited, workspace-bound onboarding instruction.
func (c *Client) CreateConnectToken(ctx context.Context, workspaceID string) (ConnectToken, error) {
	var token ConnectToken
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/machines/connect-tokens",
		nil, newIdempotencyKey(), &token)
	return token, err
}

// RevokeMachine removes the platform binding; it does not destroy the real machine.
func (c *Client) RevokeMachine(ctx context.Context, workspaceID, machineID string) (map[string]any, error) {
	var result map[string]any
	err := c.doJSON(ctx, http.MethodDelete,
		"/api/v1/workspaces/"+workspaceID+"/machines/"+machineID, nil, newIdempotencyKey(), &result)
	return result, err
}

// StatsQuery holds query-string parameters for a stats query; times must be absolute UTC instants.
type StatsQuery struct {
	WorkspaceID   string
	From          time.Time
	To            time.Time
	ProjectID     string
	TopicID       string
	AgentID       string
	Tool          string
	AppID         string
	EnvironmentID string
	Timezone      string
	Language      string
	Dimension     string
	Bucket        string
	Dataset       string
	Limit         int
	Cursor        string
}

// Values encodes the query parameters; empty values are omitted.
func (q StatsQuery) Values() string {
	values := url.Values{}
	values.Set("from", q.From.UTC().Format(time.RFC3339Nano))
	values.Set("to", q.To.UTC().Format(time.RFC3339Nano))
	pairs := map[string]string{
		"project_id": q.ProjectID, "topic_id": q.TopicID, "agent_id": q.AgentID,
		"tool": q.Tool, "app_id": q.AppID, "environment_id": q.EnvironmentID,
		"tz": q.Timezone, "lang": q.Language, "dimension": q.Dimension,
		"bucket": q.Bucket, "dataset": q.Dataset, "cursor": q.Cursor,
	}
	for key, value := range pairs {
		if value != "" {
			values.Set(key, value)
		}
	}
	if q.Limit > 0 {
		values.Set("limit", strconv.Itoa(q.Limit))
	}
	return values.Encode()
}

// StatsOverview fetches the stats overview; returns the raw contract structure, the CLI does not recompute business metrics.
func (c *Client) StatsOverview(ctx context.Context, workspaceID string, query StatsQuery) (map[string]any, error) {
	var payload map[string]any
	err := c.get(ctx, "/api/v1/workspaces/"+workspaceID+"/stats/overview?"+query.Values(), &payload)
	return payload, err
}

// StatsExport downloads CSV plus response headers (display language and timezone are declared in headers).
func (c *Client) StatsExport(ctx context.Context, workspaceID string, query StatsQuery) ([]byte, http.Header, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet,
		c.BaseURL+"/api/v1/workspaces/"+workspaceID+"/stats/export?"+query.Values(), nil)
	if err != nil {
		return nil, nil, err
	}
	request.Header.Set("Accept", "text/csv")
	if c.Token != "" {
		request.Header.Set("Authorization", "Bearer "+c.Token)
	}
	c.setOperationHeader(request)
	response, err := c.httpClientFor(ctx).Do(request)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = response.Body.Close() }()
	payload, err := io.ReadAll(io.LimitReader(response.Body, 16<<20))
	if err != nil {
		return nil, nil, err
	}
	if response.StatusCode >= 400 {
		return nil, response.Header, decodeServerError(response.StatusCode, payload)
	}
	return payload, response.Header, nil
}

func (c *Client) get(ctx context.Context, path string, target any) error {
	return c.doJSON(ctx, http.MethodGet, path, nil, "", target)
}

func (c *Client) doJSON(ctx context.Context, method, path string, body []byte, idempotencyKey string, target any) error {
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	request, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, reader)
	if err != nil {
		return err
	}
	request.Header.Set("Accept", "application/json")
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if idempotencyKey != "" {
		request.Header.Set("Idempotency-Key", idempotencyKey)
	}
	if c.Token != "" {
		request.Header.Set("Authorization", "Bearer "+c.Token)
	}
	c.setOperationHeader(request)
	response, err := c.httpClientFor(ctx).Do(request)
	if err != nil {
		return err
	}
	defer func() { _ = response.Body.Close() }()
	payload, err := io.ReadAll(io.LimitReader(response.Body, 8<<20))
	if err != nil {
		return err
	}
	if response.StatusCode >= 400 {
		return decodeServerError(response.StatusCode, payload)
	}
	if target != nil && len(payload) > 0 {
		if err := json.Unmarshal(payload, target); err != nil {
			return fmt.Errorf("decode response: %w", err)
		}
	}
	return nil
}

// NewIdempotencyKey generates an idempotency key for one write request. The command layer reuses the same key on retry,
// so the server can tell a replay of the same request from a new request.
func NewIdempotencyKey() string { return newIdempotencyKey() }

func newIdempotencyKey() string {
	buffer := make([]byte, 16)
	if _, err := rand.Read(buffer); err != nil {
		return fmt.Sprintf("cli-%d", time.Now().UnixNano())
	}
	return "cli-" + hex.EncodeToString(buffer)
}

func decodeServerError(status int, body []byte) error {
	var envelope struct {
		Error struct {
			Code       v1.ErrorCode   `json:"code"`
			MessageKey string         `json:"message_key"`
			Retryable  bool           `json:"retryable"`
			RequestID  string         `json:"request_id"`
			TraceID    string         `json:"trace_id"`
			Details    map[string]any `json:"details"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil || envelope.Error.Code == "" {
		return &ServerError{Status: status, Code: v1.ErrUnavailable}
	}
	return &ServerError{
		Status:     status,
		Code:       envelope.Error.Code,
		MessageKey: envelope.Error.MessageKey,
		Retryable:  envelope.Error.Retryable,
		RequestID:  envelope.Error.RequestID,
		TraceID:    envelope.Error.TraceID,
		Details:    envelope.Error.Details,
	}
}

// AuthProviders lists the login methods actually available on the instance (no client_secret).
type AuthProviders struct {
	Providers            []string `json:"providers"`
	ForgotPassword       bool     `json:"forgot_password"`
	Registration         bool     `json:"registration"`
	InvitationAcceptance bool     `json:"invitation_acceptance"`
	OAuth                []struct {
		Provider     string   `json:"provider"`
		AuthorizeURL string   `json:"authorize_url"`
		ClientID     string   `json:"client_id"`
		Scopes       []string `json:"scopes"`
		RedirectPath string   `json:"redirect_path"`
	} `json:"oauth"`
}

// Providers fetches login method discovery (unauthenticated).
func (c *Client) Providers(ctx context.Context) (AuthProviders, error) {
	var providers AuthProviders
	err := c.get(ctx, "/api/v1/auth/login/providers", &providers)
	return providers, err
}

// LoginPassword establishes a session with email and password. The password stays in the body, never in URL or logs.
func (c *Client) LoginPassword(ctx context.Context, email, password string) (Session, string, error) {
	body, err := json.Marshal(map[string]any{"provider": "password", "email": email, "password": password})
	if err != nil {
		return Session{}, "", err
	}
	var payload struct {
		Token string `json:"token"`
		User  User   `json:"user"`
	}
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/auth/login", body, newIdempotencyKey(), &payload); err != nil {
		return Session{}, "", err
	}
	return Session{User: payload.User}, payload.Token, nil
}

// Register creates an account and establishes a session.
func (c *Client) Register(ctx context.Context, email, password, displayName, locale string) (Session, string, error) {
	body, err := json.Marshal(map[string]any{
		"email": email, "password": password, "display_name": displayName, "locale": locale,
	})
	if err != nil {
		return Session{}, "", err
	}
	var payload struct {
		Token string `json:"token"`
		User  User   `json:"user"`
	}
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/auth/register", body, newIdempotencyKey(), &payload); err != nil {
		return Session{}, "", err
	}
	return Session{User: payload.User}, payload.Token, nil
}

// ForgotPassword triggers recovery; the server does not reveal whether the account exists.
func (c *Client) ForgotPassword(ctx context.Context, email string) error {
	body, err := json.Marshal(map[string]any{"email": email})
	if err != nil {
		return err
	}
	return c.doJSON(ctx, http.MethodPost, "/api/v1/auth/password/forgot", body, newIdempotencyKey(), nil)
}

// ResetPassword sets a new password using a one-time token.
func (c *Client) ResetPassword(ctx context.Context, token, password string) error {
	body, err := json.Marshal(map[string]any{"token": token, "password": password})
	if err != nil {
		return err
	}
	return c.doJSON(ctx, http.MethodPost, "/api/v1/auth/password/reset", body, newIdempotencyKey(), nil)
}

// AcceptInvitation joins a workspace with an invitation token.
func (c *Client) AcceptInvitation(ctx context.Context, token string) (map[string]any, error) {
	body, err := json.Marshal(map[string]any{"token": token})
	if err != nil {
		return nil, err
	}
	var member map[string]any
	err = c.doJSON(ctx, http.MethodPost, "/api/v1/auth/invitations/accept", body, newIdempotencyKey(), &member)
	return member, err
}

// UpdateProfile updates the user's display name, locale and timezone; nil means unchanged.
func (c *Client) UpdateProfile(ctx context.Context, patch map[string]any) (User, error) {
	body, err := json.Marshal(patch)
	if err != nil {
		return User{}, err
	}
	var user User
	err = c.doJSON(ctx, http.MethodPatch, "/api/v1/me", body, newIdempotencyKey(), &user)
	return user, err
}

// Logout revokes the current session; repeated calls are idempotent on the server.
func (c *Client) Logout(ctx context.Context) error {
	return c.doJSON(ctx, http.MethodDelete, "/api/v1/auth/session", nil, newIdempotencyKey(), nil)
}

// AutomationToken is delegation credential metadata; it never contains the plaintext.
type AutomationToken struct {
	ID          string     `json:"id"`
	Label       string     `json:"label"`
	WorkspaceID string     `json:"workspace_id"`
	Scopes      []string   `json:"scopes"`
	CreatedAt   time.Time  `json:"created_at"`
	ExpiresAt   time.Time  `json:"expires_at"`
	LastUsedAt  *time.Time `json:"last_used_at,omitempty"`
	RevokedAt   *time.Time `json:"revoked_at,omitempty"`
	TokenHint   string     `json:"token_hint"`
}

// CreatedAutomationToken is the creation response; Token appears once and the CLI never logs it.
type CreatedAutomationToken struct {
	AutomationToken
	Token string `json:"token"`
}

// CreateAutomationToken creates a delegation credential (interactive sessions only).
func (c *Client) CreateAutomationToken(ctx context.Context, label, workspaceID string, scopes []string, expiresIn string) (CreatedAutomationToken, error) {
	payload := map[string]any{"label": label, "workspace_id": workspaceID, "scopes": scopes}
	if expiresIn != "" {
		payload["expires_in"] = expiresIn
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return CreatedAutomationToken{}, err
	}
	var created CreatedAutomationToken
	err = c.doJSON(ctx, http.MethodPost, "/api/v1/automation-tokens", body, newIdempotencyKey(), &created)
	return created, err
}

// ListAutomationTokens lists the user's own credential metadata.
func (c *Client) ListAutomationTokens(ctx context.Context) ([]AutomationToken, error) {
	var payload struct {
		Items []AutomationToken `json:"items"`
	}
	if err := c.get(ctx, "/api/v1/automation-tokens", &payload); err != nil {
		return nil, err
	}
	return payload.Items, nil
}

// RevokeAutomationToken revokes the given credential; already revoked stays idempotent.
func (c *Client) RevokeAutomationToken(ctx context.Context, tokenID string) error {
	return c.doJSON(ctx, http.MethodDelete, "/api/v1/automation-tokens/"+url.PathEscape(tokenID), nil, newIdempotencyKey(), nil)
}

// CreateCLIPairingCode exchanges a browser session for a 60-second one-time pairing code.
func (c *Client) CreateCLIPairingCode(ctx context.Context, challenge, redirectURI string) (string, time.Time, error) {
	body, err := json.Marshal(map[string]any{"challenge": challenge, "redirect_uri": redirectURI})
	if err != nil {
		return "", time.Time{}, err
	}
	var payload struct {
		Code      string    `json:"code"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	err = c.doJSON(ctx, http.MethodPost, "/api/v1/auth/cli/sessions", body, newIdempotencyKey(), &payload)
	return payload.Code, payload.ExpiresAt, err
}

// ExchangeCLIPairingCode exchanges the pairing code and PKCE verifier for a session token.
func (c *Client) ExchangeCLIPairingCode(ctx context.Context, code, verifier, redirectURI string) (string, time.Time, error) {
	body, err := json.Marshal(map[string]any{"code": code, "verifier": verifier, "redirect_uri": redirectURI})
	if err != nil {
		return "", time.Time{}, err
	}
	var payload struct {
		Token     string    `json:"token"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	err = c.doJSON(ctx, http.MethodPost, "/api/v1/auth/cli/sessions/exchange", body, newIdempotencyKey(), &payload)
	return payload.Token, payload.ExpiresAt, err
}

// Request is a control-plane request for a domain command.
//
// The CLI does not implement business rules: path, parameters and body come from the command definition;
// permissions, visibility and validation are all decided by the control plane. This layer only handles
// auth headers, idempotency keys, conditional requests and decoding.
type Request struct {
	Method         string
	Path           string // starts with /api/v1
	Query          url.Values
	Body           any
	IdempotencyKey string
	// IfMatch maps to If-Match when non-zero, for optimistic concurrency on mutable resources.
	IfMatch int
	// Accept is for endpoints needing a non-JSON response (e.g. CSV export).
	Accept string
}

// Response keeps the status code and headers: pagination (X-PodGents-Has-More/Next-Cursor) and
// truncation (X-PodGents-Export-*) are header contracts and must not be dropped.
type Response struct {
	Status int
	Header http.Header
	Body   []byte
}

// URL builds the full request path including the query string.
func (r Request) URL() string {
	if len(r.Query) == 0 {
		return r.Path
	}
	return r.Path + "?" + r.Query.Encode()
}

// Do executes the request and decodes the JSON response into target (body ignored when target is nil).
func (c *Client) Do(ctx context.Context, req Request, target any) (Response, error) {
	var reader io.Reader
	if req.Body != nil {
		payload, err := json.Marshal(req.Body)
		if err != nil {
			return Response{}, err
		}
		reader = bytes.NewReader(payload)
	}
	httpReq, err := http.NewRequestWithContext(ctx, req.Method, c.BaseURL+req.URL(), reader)
	if err != nil {
		return Response{}, err
	}
	httpReq.Header.Set("Accept", "application/json")
	if req.Accept != "" {
		httpReq.Header.Set("Accept", req.Accept)
	}
	if req.Body != nil {
		httpReq.Header.Set("Content-Type", "application/json")
	}
	if req.IdempotencyKey != "" {
		httpReq.Header.Set("Idempotency-Key", req.IdempotencyKey)
	}
	if req.IfMatch > 0 {
		httpReq.Header.Set("If-Match", strconv.Itoa(req.IfMatch))
	}
	if c.Token != "" {
		httpReq.Header.Set("Authorization", "Bearer "+c.Token)
	}
	c.setOperationHeader(httpReq)
	response, err := c.httpClientFor(ctx).Do(httpReq)
	if err != nil {
		return Response{}, err
	}
	defer func() { _ = response.Body.Close() }()
	payload, err := io.ReadAll(io.LimitReader(response.Body, 32<<20))
	if err != nil {
		return Response{}, err
	}
	result := Response{Status: response.StatusCode, Header: response.Header, Body: payload}
	if response.StatusCode >= 400 {
		return result, decodeServerError(response.StatusCode, payload)
	}
	if target != nil && len(payload) > 0 {
		if err := json.Unmarshal(payload, target); err != nil {
			return result, fmt.Errorf("decode response: %w", err)
		}
	}
	return result, nil
}

// DoStream executes the request and returns the unread response body, for SSE following and large downloads.
// The caller must close Body; 4xx/5xx are converted to ServerError (the body is already read).
func (c *Client) DoStream(ctx context.Context, req Request) (*http.Response, error) {
	httpReq, err := http.NewRequestWithContext(ctx, req.Method, c.BaseURL+req.URL(), nil)
	if err != nil {
		return nil, err
	}
	if req.Accept != "" {
		httpReq.Header.Set("Accept", req.Accept)
	} else {
		httpReq.Header.Set("Accept", "application/json")
	}
	if c.Token != "" {
		httpReq.Header.Set("Authorization", "Bearer "+c.Token)
	}
	c.setOperationHeader(httpReq)
	response, err := c.httpClientFor(ctx).Do(httpReq)
	if err != nil {
		return nil, err
	}
	if response.StatusCode >= 400 {
		defer func() { _ = response.Body.Close() }()
		payload, _ := io.ReadAll(io.LimitReader(response.Body, 1<<20))
		return response, decodeServerError(response.StatusCode, payload)
	}
	return response, nil
}

// UploadFile uploads one file as multipart and returns server-side file metadata.
// Repeated uploads of the same content are deduplicated server-side by sha256; the CLI keeps no local cache.
func (c *Client) UploadFile(ctx context.Context, workspaceID, filePath, name, contentType string) (map[string]any, error) {
	handle, err := os.Open(filePath)
	if err != nil {
		return nil, err
	}
	defer func() { _ = handle.Close() }()
	var buffer bytes.Buffer
	writer := multipart.NewWriter(&buffer)
	field := name
	if strings.TrimSpace(field) == "" {
		field = filepath.Base(filePath)
	}
	part, err := writer.CreateFormFile("file", field)
	if err != nil {
		return nil, err
	}
	if _, err := io.Copy(part, handle); err != nil {
		return nil, err
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost,
		c.BaseURL+"/api/v1/workspaces/"+workspaceID+"/files", &buffer)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", writer.FormDataContentType())
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Idempotency-Key", newIdempotencyKey())
	if contentType != "" {
		// Content-Type is carried by the multipart part; do not override the whole request type here.
		request.Header.Set("X-PodGents-File-Content-Type", contentType)
	}
	if c.Token != "" {
		request.Header.Set("Authorization", "Bearer "+c.Token)
	}
	c.setOperationHeader(request)
	response, err := c.httpClientFor(ctx).Do(request)
	if err != nil {
		return nil, err
	}
	defer func() { _ = response.Body.Close() }()
	payload, err := io.ReadAll(io.LimitReader(response.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	if response.StatusCode >= 400 {
		return nil, decodeServerError(response.StatusCode, payload)
	}
	var meta map[string]any
	if err := json.Unmarshal(payload, &meta); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	return meta, nil
}

// OpenFile opens the file content stream; the caller must close the response body.
func (c *Client) OpenFile(ctx context.Context, workspaceID, fileID string) (*http.Response, error) {
	return c.DoStream(ctx, Request{
		Method: http.MethodGet,
		Path:   "/api/v1/workspaces/" + workspaceID + "/files/" + url.PathEscape(fileID) + "/content",
		Accept: "application/octet-stream",
	})
}
