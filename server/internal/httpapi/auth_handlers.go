package httpapi

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/contracts/go/v1/authz"
	"github.com/podgents/podgents/server/internal/auth"
	"github.com/podgents/podgents/server/internal/config"
	"github.com/podgents/podgents/server/internal/identity"
)

// maxJSONBody limits the JSON request body; secrets and file content do not use this path.
const maxJSONBody = 1 << 20

func (s *Server) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func requestMeta(r *http.Request) identity.RequestMeta {
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err != nil {
		host = strings.TrimSpace(r.RemoteAddr)
	}
	return identity.RequestMeta{
		RequestID: requestID(r.Context()),
		TraceID:   traceID(r.Context()),
		ClientIP:  host,
	}
}

// decodeBody decodes the JSON request body; failures return invalid_argument without leaking parse details.
func decodeBody(r *http.Request, dst any) error {
	decoder := json.NewDecoder(io.LimitReader(r.Body, maxJSONBody))
	if err := decoder.Decode(dst); err != nil {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "invalid_json_body"})
	}
	if decoder.More() {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "invalid_json_body"})
	}
	return nil
}

// decodeOptionalBody decodes an optional JSON request body; an empty body leaves dst untouched while malformed JSON fails.
func decodeOptionalBody(r *http.Request, dst any) error {
	if r.Body == nil || r.ContentLength == 0 {
		return nil
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxJSONBody))
	if err != nil {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "invalid_json_body"})
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return nil
	}
	decoder := json.NewDecoder(strings.NewReader(trimmed))
	if err := decoder.Decode(dst); err != nil {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "invalid_json_body"})
	}
	if decoder.More() {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "invalid_json_body"})
	}
	return nil
}

// membershipFrom reads the membership placed in context by requireWorkspace.
func membershipFrom(r *http.Request) (auth.Membership, bool) {
	value, ok := r.Context().Value(contextKeyMembership).(auth.Membership)
	return value, ok
}

// authorize is the unified authorization entry for all business endpoints.
// API, CLI and tool proxy requests all go through here; no separate rules.
func (s *Server) authorize(r *http.Request, point v1.PermissionPoint, appID string) error {
	principal, ok := principalFrom(r.Context())
	if !ok {
		return v1.NewAPIError(v1.ErrUnauthorized, nil)
	}
	// Run credential checks are already done by agentRouteGuard (same permission point + single escalation),
	// so skip them here to avoid two requests for the same operation.
	if principal.Run != nil {
		return nil
	}
	membership, ok := membershipFrom(r)
	if !ok {
		return v1.NewAPIError(v1.ErrWorkspaceScope, nil)
	}
	actor := authz.Actor{
		Kind:        authz.ActorUser,
		ID:          principal.UserID,
		WorkspaceID: membership.WorkspaceID,
		Role:        membership.Role,
		Permissions: membership.Permissions,
		AppIDs:      membership.AppIDs,
	}
	decision := authz.Decide(actor, authz.Request{
		WorkspaceID: membership.WorkspaceID,
		Point:       point,
		AppID:       appID,
	}, s.now())
	if decision.Allowed {
		return nil
	}
	details := map[string]any{"permission_point": string(point)}
	if apiErr := v1.NewAPIError(decision.Code, details); decision.Code != "" {
		return apiErr
	}
	return v1.NewAPIError(v1.ErrForbidden, details)
}

// can is the non-blocking version of authorize: it only reports whether the caller has the permission point now,
// without writing a response or building errors. Used to trim fields per permission point in a response (e.g. resource sampling),
// with the same rules as authorize; no separate implementation.
func (s *Server) can(r *http.Request, point v1.PermissionPoint, appID string) bool {
	principal, ok := principalFrom(r.Context())
	if !ok {
		return false
	}
	if principal.Run != nil {
		return s.agentHasPoint(r.Context(), principal.Run, point, appID)
	}
	membership, ok := membershipFrom(r)
	if !ok {
		return false
	}
	decision := authz.Decide(authz.Actor{
		Kind:        authz.ActorUser,
		ID:          principal.UserID,
		WorkspaceID: membership.WorkspaceID,
		Role:        membership.Role,
		Permissions: membership.Permissions,
		AppIDs:      membership.AppIDs,
	}, authz.Request{
		WorkspaceID: membership.WorkspaceID,
		Point:       point,
		AppID:       appID,
	}, s.now())
	return decision.Allowed
}

// canAny reports whether the caller holds at least one of the points.
func (s *Server) canAny(r *http.Request, points ...v1.PermissionPoint) bool {
	for _, point := range points {
		if s.can(r, point, "") {
			return true
		}
	}
	return false
}

func (s *Server) serviceUnavailable() error {
	return v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "service_not_configured"})
}

// requireIdentity/Team etc. ensure a missing dependency is not reported as success.
func (s *Server) requireIdentity() error {
	if s.Identity == nil {
		return s.serviceUnavailable()
	}
	return nil
}

func (s *Server) requireTeam() error {
	if s.Team == nil {
		return s.serviceUnavailable()
	}
	return nil
}

type loginProvidersResponse struct {
	Providers            []string          `json:"providers"`
	ForgotPassword       bool              `json:"forgot_password"`
	Registration         bool              `json:"registration"`
	InvitationAcceptance bool              `json:"invitation_acceptance"`
	OAuth                []oauthDescriptor `json:"oauth"`
}

// oauthDescriptor is the minimal public info needed to start third-party login: authorize URL, public client_id,
// scopes and redirect path. client_secret is never sent; the redirect path is fixed to prevent open redirects.
type oauthDescriptor struct {
	Provider     string   `json:"provider"`
	AuthorizeURL string   `json:"authorize_url"`
	ClientID     string   `json:"client_id"`
	Scopes       []string `json:"scopes"`
	RedirectPath string   `json:"redirect_path"`
}

// handleLoginProviders advertises only the methods actually available on this instance.
func (s *Server) handleLoginProviders(w http.ResponseWriter, r *http.Request) {
	providers := make([]string, 0, len(s.Config.Auth.Providers))
	oauth := make([]oauthDescriptor, 0, 2)
	for _, provider := range s.Config.Auth.Providers {
		switch provider {
		case "password":
			providers = append(providers, provider)
		case "email":
			// Codes are useless without a transport, so the method stays hidden until mail is configured.
			if s.Mailer != nil && s.Mailer.Configured() {
				providers = append(providers, provider)
			}
		case "github", "gitlab", "google":
			if s.Identity != nil && s.Identity.ProviderEnabled(provider) {
				providers = append(providers, provider)
				if descriptor, ok := oauthDescriptorFor(provider, s.Config); ok {
					oauth = append(oauth, descriptor)
				}
			}
		}
	}
	forgot := s.Config.Auth.ForgotPassword && s.Mailer != nil && s.Mailer.Configured()
	response := loginProvidersResponse{
		Providers:            providers,
		ForgotPassword:       forgot,
		Registration:         s.Identity != nil && s.Identity.AllowRegistration(),
		InvitationAcceptance: true,
		OAuth:                oauth,
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, response)
}

// oauthDescriptorFor reads the configured OAuth app parameters. It returns nothing when the authorize URL is missing,
// so the client can show that third-party login is not configured instead of a dead button.
func oauthDescriptorFor(provider string, cfg config.Config) (oauthDescriptor, bool) {
	var item config.OAuthProvider
	switch provider {
	case "github":
		item = cfg.Auth.GitHub
	case "gitlab":
		item = cfg.Auth.GitLab
	case "google":
		item = cfg.Auth.Google
	default:
		return oauthDescriptor{}, false
	}
	if item.AuthorizeURL == "" || item.ClientID == "" {
		return oauthDescriptor{}, false
	}
	scopes := item.Scopes
	if len(scopes) == 0 {
		// OpenID providers require these scopes to return a verified email.
		if provider == "google" {
			scopes = []string{"openid", "email", "profile"}
		} else {
			scopes = []string{"read_user"}
		}
	}
	return oauthDescriptor{
		Provider:     provider,
		AuthorizeURL: item.AuthorizeURL,
		ClientID:     item.ClientID,
		Scopes:       scopes,
		RedirectPath: "/login/oauth/" + provider,
	}, true
}

// oauthRedirectURI is the callback the client used for this provider; token exchange must repeat it.
func (s *Server) oauthRedirectURI(provider string) string {
	return strings.TrimSuffix(s.Config.HTTP.PublicURL, "/") + "/login/oauth/" + provider
}

// handleRegister creates an account (not a workspace).
func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	if err := s.requireIdentity(); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body struct {
		Email       string `json:"email"`
		Password    string `json:"password"`
		DisplayName string `json:"display_name"`
		Locale      string `json:"locale"`
		Timezone    string `json:"timezone"`
	}
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	user, session, err := s.Identity.Register(r.Context(), body.Email, body.Password, body.DisplayName,
		body.Locale, body.Timezone, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusCreated, authSessionResponse(user, session))
}

// handleLogin supports password and OAuth authorization code; both use the same session entry.
func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if err := s.requireIdentity(); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body struct {
		Provider    string `json:"provider"`
		Email       string `json:"email"`
		Password    string `json:"password"`
		Code        string `json:"code"`
		DisplayName string `json:"display_name"`
		Locale      string `json:"locale"`
		Timezone    string `json:"timezone"`
	}
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	var (
		user    identity.User
		session identity.Session
		err     error
	)
	if !s.providerConfigured(body.Provider) {
		s.failAPIError(w, r, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "provider", "reason": "login_provider_not_enabled",
		}))
		return
	}
	switch body.Provider {
	case "password":
		user, session, err = s.Identity.LoginPassword(r.Context(), body.Email, body.Password, requestMeta(r))
	case "github", "gitlab", "google":
		user, session, err = s.Identity.LoginOAuth(r.Context(), body.Provider, body.Code, s.oauthRedirectURI(body.Provider), requestMeta(r))
	case "email":
		user, session, err = s.Identity.LoginEmail(r.Context(), body.Email, body.Code, body.DisplayName, body.Locale, body.Timezone, requestMeta(r))
	default:
		err = v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "provider"})
	}
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, authSessionResponse(user, session))
}

// handleSession returns the current user and visible workspaces; membership comes from a live query in this request.
func (s *Server) handleSession(w http.ResponseWriter, r *http.Request) {
	if err := s.requireIdentity(); err != nil {
		s.failErr(w, r, err)
		return
	}
	if err := s.requireTeam(); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, ok := principalFrom(r.Context())
	if !ok {
		s.fail(w, r, codeUnauthorized, nil)
		return
	}
	user, err := s.Identity.Me(r.Context(), principal.UserID)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	workspaces, err := s.Team.List(r.Context(), principal.UserID)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"user": user, "workspaces": boundWorkspaces(principal, workspaces)})
}

// handleRequestEmailCode issues a one-time sign-in code. The response is the same whether
// or not the address has an account; when mail is unconfigured it reports unsupported instead
// of pretending to send.
func (s *Server) handleRequestEmailCode(w http.ResponseWriter, r *http.Request) {
	if err := s.requireIdentity(); err != nil {
		s.failErr(w, r, err)
		return
	}
	if !s.providerConfigured("email") {
		s.failAPIError(w, r, v1.NewAPIError(v1.ErrUnsupported, map[string]any{
			"reason":       v1.DetailsReasonProviderNotConfigured,
			"operation_id": operationID(r),
		}))
		return
	}
	if s.Mailer == nil || !s.Mailer.Configured() {
		s.failAPIError(w, r, v1.NewAPIError(v1.ErrUnsupported, map[string]any{
			"reason":       v1.DetailsReasonEmailNotConfigured,
			"operation_id": operationID(r),
		}))
		return
	}
	var body struct {
		Email string `json:"email"`
	}
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	issued, err := s.Identity.IssueEmailCode(r.Context(), body.Email)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	if issued.ShouldSend {
		minutes := issued.ExpiresIn / 60
		text := fmt.Sprintf("PodGents 登录验证码 / Sign-in code\n\n验证码：%s\n%d 分钟内有效，仅可使用一次。若非本人操作，请忽略本邮件。\n\nVerification code: %s\nValid for %d minutes, single use. Ignore this message if you did not request it.",
			issued.Code, minutes, issued.Code, minutes)
		if sendErr := s.Mailer.Send(r.Context(), strings.TrimSpace(body.Email), "PodGents 登录验证码 / Sign-in code", text); sendErr != nil {
			s.Logger.Error("email_code_mail_failed", "error_kind", "delivery",
				"request_id", requestID(r.Context()), "trace_id", traceID(r.Context()))
		}
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusAccepted, map[string]any{
		"accepted":             true,
		"expires_in_seconds":   issued.ExpiresIn,
		"resend_after_seconds": issued.ResendAfter,
	})
}

// handleLogout revokes the current token; repeated logout is idempotent and returns 204.
func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if err := s.requireIdentity(); err != nil {
		s.failErr(w, r, err)
		return
	}
	// Delegated credentials are not sessions: DELETE /auth/session must not "log out" them, which would falsely report revocation.
	// They can only be revoked by an interactive session via DELETE /automation-tokens/{id}.
	if principal, ok := principalFrom(r.Context()); ok && principal.IsAutomation() {
		s.fail(w, r, codeForbidden, map[string]any{
			"reason": "automation_credential_requires_token_revoke",
		})
		return
	}
	token, ok := auth.BearerToken(r.Header.Get("Authorization"))
	if !ok {
		s.fail(w, r, codeUnauthorized, nil)
		return
	}
	if err := s.Identity.Logout(r.Context(), token); err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	w.WriteHeader(http.StatusNoContent)
}

// handleForgotPassword always returns accepted; it returns unsupported when the mail channel is not configured.
func (s *Server) handleForgotPassword(w http.ResponseWriter, r *http.Request) {
	if err := s.requireIdentity(); err != nil {
		s.failErr(w, r, err)
		return
	}
	if s.Mailer == nil || !s.Mailer.Configured() {
		s.failAPIError(w, r, v1.NewAPIError(v1.ErrUnsupported, map[string]any{
			"reason":       v1.DetailsReasonEmailNotConfigured,
			"operation_id": operationID(r),
		}))
		return
	}
	var body struct {
		Email string `json:"email"`
	}
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	token, user, found, err := s.Identity.CreatePasswordReset(r.Context(), body.Email, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	if found {
		link := strings.TrimSuffix(s.Config.HTTP.PublicURL, "/") + "/reset-password?token=" + token
		if sendErr := s.Mailer.Send(r.Context(), user.Email, "PodGents 密码重置 / Password reset",
			"使用以下链接设置新密码（"+s.Config.Auth.ResetTTL.String()+" 内有效）：\n"+link+
				"\n\n如果这不是你的操作，请忽略本邮件。"); sendErr != nil {
			s.Logger.Error("password_reset_mail_failed", "error_kind", "delivery",
				"user_id", user.ID, "request_id", requestID(r.Context()), "trace_id", traceID(r.Context()))
		}
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusAccepted, map[string]any{"accepted": true})
}

// handleResetPassword resets the password with a one-time token and revokes all sessions of the user.
func (s *Server) handleResetPassword(w http.ResponseWriter, r *http.Request) {
	if err := s.requireIdentity(); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body struct {
		Token    string `json:"token"`
		Password string `json:"password"`
	}
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	if err := s.Identity.ResetPassword(r.Context(), body.Token, body.Password, requestMeta(r)); err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	w.WriteHeader(http.StatusNoContent)
}

// handleMe returns the caller's account and preferences.
func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	if err := s.requireIdentity(); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, ok := principalFrom(r.Context())
	if !ok {
		s.fail(w, r, codeUnauthorized, nil)
		return
	}
	user, err := s.Identity.Me(r.Context(), principal.UserID)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, user)
}

// handleUpdateMe only updates the caller's own preferences, not other users or shared config.
func (s *Server) handleUpdateMe(w http.ResponseWriter, r *http.Request) {
	if err := s.requireIdentity(); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, ok := principalFrom(r.Context())
	if !ok {
		s.fail(w, r, codeUnauthorized, nil)
		return
	}
	var body struct {
		DisplayName *string `json:"display_name"`
		Locale      *string `json:"locale"`
		Timezone    *string `json:"timezone"`
		Avatar      *string `json:"avatar"`
	}
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	user, err := s.Identity.UpdateProfile(r.Context(), principal.UserID, identity.ProfilePatch{
		DisplayName: body.DisplayName,
		Locale:      body.Locale,
		Timezone:    body.Timezone,
		Avatar:      body.Avatar,
	}, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, user)
}

// handlePreviewInvitation describes an invitation to a visitor before joining. The token is the credential.
func (s *Server) handlePreviewInvitation(w http.ResponseWriter, r *http.Request) {
	if err := s.requireTeam(); err != nil {
		s.failErr(w, r, err)
		return
	}
	preview, err := s.Team.PreviewInvitation(r.Context(), r.URL.Query().Get("token"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, preview)
}

// handleAcceptInvitation accepts an invitation; an email invitation also requires the same account email.
func (s *Server) handleAcceptInvitation(w http.ResponseWriter, r *http.Request) {
	if err := s.requireTeam(); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, ok := principalFrom(r.Context())
	if !ok {
		s.fail(w, r, codeUnauthorized, nil)
		return
	}
	var body struct {
		Token string `json:"token"`
	}
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	member, err := s.Team.AcceptInvitation(r.Context(), body.Token, principal.UserID, identity.RequestMeta{
		RequestID: requestID(r.Context()), TraceID: traceID(r.Context()),
	})
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusCreated, member)
}

// providerConfigured ensures disabled login methods cannot bypass the login page via direct requests.
func (s *Server) providerConfigured(provider string) bool {
	for _, configured := range s.Config.Auth.Providers {
		if configured == provider {
			return true
		}
	}
	return false
}

func authSessionResponse(user identity.User, session identity.Session) map[string]any {
	return map[string]any{
		"token":      session.Token,
		"expires_at": session.ExpiresAt,
		"user":       user,
	}
}

// pathParam reads a path parameter so handlers don't each import chi.
func pathParam(r *http.Request, name string) string { return chi.URLParam(r, name) }
