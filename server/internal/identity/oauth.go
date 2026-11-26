package identity

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/podgents/podgents/server/internal/config"
)

// OAuthIdentity is the minimal identity returned by an external login provider.
type OAuthIdentity struct {
	Subject     string
	Email       string
	DisplayName string
	Login       string
}

// OAuthClient exchanges GitHub/GitLab authorization codes for an identity.
type OAuthClient struct {
	Kind   string
	Config config.OAuthProvider
	HTTP   *http.Client
}

func defaultOAuthHTTPClient() *http.Client {
	return &http.Client{Timeout: 10 * time.Second}
}

// NewOAuthClient returns a fully configured client; returns nil when
// client_id/secret are unset, meaning the login method is disabled and neither
// advertised nor attempted.
func NewOAuthClient(kind string, cfg config.OAuthProvider, client *http.Client) *OAuthClient {
	if strings.TrimSpace(cfg.ClientID) == "" || strings.TrimSpace(cfg.ClientSecret) == "" {
		return nil
	}
	if cfg.TokenURL == "" || cfg.UserInfoURL == "" {
		return nil
	}
	if client == nil {
		client = defaultOAuthHTTPClient()
	}
	return &OAuthClient{Kind: kind, Config: cfg, HTTP: client}
}

// FetchIdentity exchanges the authorization code for an access token, then
// reads the user info. No account is created on failure.
func (c *OAuthClient) FetchIdentity(ctx context.Context, code, redirectURI string) (OAuthIdentity, error) {
	token, err := c.exchange(ctx, code, redirectURI)
	if err != nil {
		return OAuthIdentity{}, err
	}
	identity, err := c.userInfo(ctx, token)
	if err != nil {
		return OAuthIdentity{}, err
	}
	if strings.TrimSpace(identity.Email) == "" {
		// GitHub does not return private emails by default; fetch it with user:email scope.
		if c.Kind == "github" {
			if email, err := c.githubPrimaryEmail(ctx, token); err == nil {
				identity.Email = email
			}
		}
	}
	if identity.Subject == "" {
		return OAuthIdentity{}, errors.New("oauth provider returned no subject")
	}
	return identity, nil
}

func (c *OAuthClient) exchange(ctx context.Context, code, redirectURI string) (string, error) {
	form := url.Values{}
	form.Set("client_id", c.Config.ClientID)
	form.Set("client_secret", c.Config.ClientSecret)
	form.Set("code", code)
	form.Set("grant_type", "authorization_code")
	// Google requires the same redirect URI at the token endpoint; GitHub and GitLab accept it too.
	if redirectURI != "" {
		form.Set("redirect_uri", redirectURI)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.Config.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Accept", "application/json")
	response, err := c.HTTP.Do(request)
	if err != nil {
		return "", err
	}
	defer func() { _ = response.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return "", err
	}
	if response.StatusCode < 200 || response.StatusCode > 299 {
		return "", fmt.Errorf("oauth token endpoint returned %d", response.StatusCode)
	}
	var payload struct {
		AccessToken string `json:"access_token"`
		Error       string `json:"error"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		// Some GitLab deployments return form encoding; fail explicitly instead of guessing.
		return "", fmt.Errorf("oauth token response is not JSON")
	}
	if payload.Error != "" || payload.AccessToken == "" {
		return "", errors.New("oauth token exchange failed")
	}
	return payload.AccessToken, nil
}

func (c *OAuthClient) userInfo(ctx context.Context, token string) (OAuthIdentity, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, c.Config.UserInfoURL, nil)
	if err != nil {
		return OAuthIdentity{}, err
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Accept", "application/json")
	response, err := c.HTTP.Do(request)
	if err != nil {
		return OAuthIdentity{}, err
	}
	defer func() { _ = response.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return OAuthIdentity{}, err
	}
	if response.StatusCode < 200 || response.StatusCode > 299 {
		return OAuthIdentity{}, fmt.Errorf("oauth user endpoint returned %d", response.StatusCode)
	}
	var payload struct {
		Sub           string `json:"sub"`
		ID            int64  `json:"id"`
		Login         string `json:"login"`
		Username      string `json:"username"`
		Name          string `json:"name"`
		Email         string `json:"email"`
		EmailVerified *bool  `json:"email_verified"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return OAuthIdentity{}, fmt.Errorf("decode oauth user: %w", err)
	}
	// OpenID providers report a subject string; GitHub and GitLab use a numeric id.
	subject := strings.TrimSpace(payload.Sub)
	if subject == "" {
		subject = fmt.Sprintf("%d", payload.ID)
	}
	if subject == "0" || subject == "" {
		return OAuthIdentity{}, errors.New("oauth provider returned no subject")
	}
	// A provider-verified address is required when the provider marks verification explicitly.
	if c.Kind == "google" && payload.EmailVerified != nil && !*payload.EmailVerified {
		return OAuthIdentity{}, errors.New("oauth provider returned an unverified email")
	}
	login := payload.Login
	if login == "" {
		login = payload.Username
	}
	displayName := strings.TrimSpace(payload.Name)
	if displayName == "" {
		displayName = login
	}
	return OAuthIdentity{
		Subject:     subject,
		Email:       payload.Email,
		DisplayName: displayName,
		Login:       login,
	}, nil
}

func (c *OAuthClient) githubPrimaryEmail(ctx context.Context, token string) (string, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(c.Config.UserInfoURL, "/")+"/emails", nil)
	if err != nil {
		return "", err
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Accept", "application/json")
	response, err := c.HTTP.Do(request)
	if err != nil {
		return "", err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("github emails endpoint returned %d", response.StatusCode)
	}
	var emails []struct {
		Email    string `json:"email"`
		Primary  bool   `json:"primary"`
		Verified bool   `json:"verified"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&emails); err != nil {
		return "", err
	}
	for _, entry := range emails {
		if entry.Primary && entry.Verified {
			return entry.Email, nil
		}
	}
	for _, entry := range emails {
		if entry.Verified {
			return entry.Email, nil
		}
	}
	return "", errors.New("no verified email")
}
