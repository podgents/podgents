package cli

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

type Workspace struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Role        string `json:"role"`
	MemberCount int    `json:"member_count"`
}

type User struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name"`
	Email       string `json:"email"`
	Locale      string `json:"locale"`
	Timezone    string `json:"timezone"`
}

type Session struct {
	User       User        `json:"user"`
	Workspaces []Workspace `json:"workspaces"`
}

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

type ConnectToken struct {
	Token          string    `json:"token"`
	ExpiresAt      time.Time `json:"expires_at"`
	InstallCommand string    `json:"install_command"`
}

type StatsQuery struct {
	WorkspaceID, ProjectID, TopicID, AgentID, Tool, AppID, EnvironmentID string
	Timezone, Language, Dimension, Bucket, Dataset, Cursor               string
	From, To                                                             time.Time
	Limit                                                                int
}

func (q StatsQuery) Values() string {
	values := url.Values{"from": {q.From.UTC().Format(time.RFC3339Nano)}, "to": {q.To.UTC().Format(time.RFC3339Nano)}}
	for _, p := range [][2]string{
		{"project_id", q.ProjectID}, {"topic_id", q.TopicID}, {"agent_id", q.AgentID}, {"tool", q.Tool},
		{"app_id", q.AppID}, {"environment_id", q.EnvironmentID}, {"tz", q.Timezone}, {"lang", q.Language},
		{"dimension", q.Dimension}, {"bucket", q.Bucket}, {"dataset", q.Dataset}, {"cursor", q.Cursor},
	} {
		if p[1] != "" {
			values.Set(p[0], p[1])
		}
	}
	if q.Limit > 0 {
		values.Set("limit", strconv.Itoa(q.Limit))
	}
	return values.Encode()
}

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

type CreatedAutomationToken struct {
	AutomationToken
	Token string `json:"token"`
}

type authTokenResp struct {
	Token string `json:"token"`
	User  User   `json:"user"`
}

func (c *Client) doTyped(ctx context.Context, method, path string, body, target any) error {
	idem := ""
	if method != http.MethodGet {
		idem = newIdempotencyKey()
	}
	_, err := c.Do(ctx, Request{Method: method, Path: path, Body: body, IdempotencyKey: idem}, target)
	return err
}

func (c *Client) ListWorkspaces(ctx context.Context) ([]Workspace, error) {
	var p struct {
		Items []Workspace `json:"items"`
	}
	return p.Items, c.doTyped(ctx, http.MethodGet, "/api/v1/workspaces", nil, &p)
}
func (c *Client) Session(ctx context.Context) (Session, error) {
	var s Session
	return s, c.doTyped(ctx, http.MethodGet, "/api/v1/auth/session", nil, &s)
}
func (c *Client) ListMachines(ctx context.Context, workspaceID string) ([]Machine, error) {
	var items []Machine
	return items, c.doTyped(ctx, http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/machines", nil, &items)
}
func (c *Client) CreateConnectToken(ctx context.Context, workspaceID string) (ConnectToken, error) {
	var t ConnectToken
	return t, c.doTyped(ctx, http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/machines/connect-tokens", nil, &t)
}
func (c *Client) RevokeMachine(ctx context.Context, workspaceID, machineID string) (map[string]any, error) {
	var res map[string]any
	return res, c.doTyped(ctx, http.MethodDelete, "/api/v1/workspaces/"+workspaceID+"/machines/"+machineID, nil, &res)
}
func (c *Client) StatsOverview(ctx context.Context, workspaceID string, query StatsQuery) (map[string]any, error) {
	var payload map[string]any
	return payload, c.doTyped(ctx, http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/stats/overview?"+query.Values(), nil, &payload)
}
func (c *Client) StatsExport(ctx context.Context, workspaceID string, query StatsQuery) ([]byte, http.Header, error) {
	resp, err := c.Do(ctx, Request{Method: http.MethodGet, Path: "/api/v1/workspaces/" + workspaceID + "/stats/export?" + query.Values(), Accept: "text/csv"}, nil)
	return resp.Body, resp.Header, err
}
func (c *Client) Providers(ctx context.Context) (AuthProviders, error) {
	var p AuthProviders
	return p, c.doTyped(ctx, http.MethodGet, "/api/v1/auth/login/providers", nil, &p)
}
func (c *Client) LoginPassword(ctx context.Context, email, password string) (Session, string, error) {
	var p authTokenResp
	err := c.doTyped(ctx, http.MethodPost, "/api/v1/auth/login", map[string]any{"provider": "password", "email": email, "password": password}, &p)
	return Session{User: p.User}, p.Token, err
}
func (c *Client) Register(ctx context.Context, email, password, displayName, locale string) (Session, string, error) {
	var p authTokenResp
	err := c.doTyped(ctx, http.MethodPost, "/api/v1/auth/register", map[string]any{"email": email, "password": password, "display_name": displayName, "locale": locale}, &p)
	return Session{User: p.User}, p.Token, err
}
func (c *Client) ForgotPassword(ctx context.Context, email string) error {
	return c.doTyped(ctx, http.MethodPost, "/api/v1/auth/password/forgot", map[string]any{"email": email}, nil)
}
func (c *Client) ResetPassword(ctx context.Context, token, password string) error {
	return c.doTyped(ctx, http.MethodPost, "/api/v1/auth/password/reset", map[string]any{"token": token, "password": password}, nil)
}
func (c *Client) AcceptInvitation(ctx context.Context, token string) (map[string]any, error) {
	var member map[string]any
	return member, c.doTyped(ctx, http.MethodPost, "/api/v1/auth/invitations/accept", map[string]any{"token": token}, &member)
}
func (c *Client) UpdateProfile(ctx context.Context, patch map[string]any) (User, error) {
	var user User
	return user, c.doTyped(ctx, http.MethodPatch, "/api/v1/me", patch, &user)
}
func (c *Client) Logout(ctx context.Context) error {
	return c.doTyped(ctx, http.MethodDelete, "/api/v1/auth/session", nil, nil)
}
func (c *Client) CreateAutomationToken(ctx context.Context, label, workspaceID string, scopes []string, expiresIn string) (CreatedAutomationToken, error) {
	payload := map[string]any{"label": label, "workspace_id": workspaceID, "scopes": scopes}
	if expiresIn != "" {
		payload["expires_in"] = expiresIn
	}
	var created CreatedAutomationToken
	return created, c.doTyped(ctx, http.MethodPost, "/api/v1/automation-tokens", payload, &created)
}
func (c *Client) ListAutomationTokens(ctx context.Context) ([]AutomationToken, error) {
	var p struct {
		Items []AutomationToken `json:"items"`
	}
	return p.Items, c.doTyped(ctx, http.MethodGet, "/api/v1/automation-tokens", nil, &p)
}
func (c *Client) RevokeAutomationToken(ctx context.Context, tokenID string) error {
	return c.doTyped(ctx, http.MethodDelete, "/api/v1/automation-tokens/"+url.PathEscape(tokenID), nil, nil)
}
func (c *Client) ExchangeCLIPairingCode(ctx context.Context, code, verifier, redirectURI string) (string, time.Time, error) {
	var p struct {
		Token     string    `json:"token"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	err := c.doTyped(ctx, http.MethodPost, "/api/v1/auth/cli/sessions/exchange", map[string]any{"code": code, "verifier": verifier, "redirect_uri": redirectURI}, &p)
	return p.Token, p.ExpiresAt, err
}
