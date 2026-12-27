package httpapi

import (
	"fmt"
	"net/http"
	"strings"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/auth"
	"github.com/podgents/podgents/server/internal/config"
	"github.com/podgents/podgents/server/internal/identity"
)

type loginProvidersResponse struct {
	Providers            []string          `json:"providers"`
	ForgotPassword       bool              `json:"forgot_password"`
	Registration         bool              `json:"registration"`
	InvitationAcceptance bool              `json:"invitation_acceptance"`
	OAuth                []oauthDescriptor `json:"oauth"`
}

// oauthDescriptor is the minimal public info needed to start third-party login.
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
	s.respondJSON(w, r, http.StatusOK, loginProvidersResponse{
		Providers:            providers,
		ForgotPassword:       s.Config.Auth.ForgotPassword && s.Mailer != nil && s.Mailer.Configured(),
		Registration:         s.Identity != nil && s.Identity.AllowRegistration(),
		InvitationAcceptance: true,
		OAuth:                oauth,
	})
}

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

func (s *Server) oauthRedirectURI(provider string) string {
	return strings.TrimSuffix(s.Config.HTTP.PublicURL, "/") + "/login/oauth/" + provider
}

// handleRegister creates an account (not a workspace).
func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Identity != nil) {
		return
	}
	type registerBody struct {
		Email       string `json:"email"`
		Password    string `json:"password"`
		DisplayName string `json:"display_name"`
		Locale      string `json:"locale"`
		Timezone    string `json:"timezone"`
	}
	body, ok := decodeJSON[registerBody](s, w, r)
	if !ok {
		return
	}
	user, session, err := s.Identity.Register(r.Context(), body.Email, body.Password, body.DisplayName,
		body.Locale, body.Timezone, requestMeta(r))
	s.respondCreated(w, r, authSessionResponse(user, session), err)
}

// handleLogin supports password, email code, and OAuth authorization code sign-in.
func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Identity != nil) {
		return
	}
	type loginBody struct {
		Provider    string `json:"provider"`
		Email       string `json:"email"`
		Password    string `json:"password"`
		Code        string `json:"code"`
		DisplayName string `json:"display_name"`
		Locale      string `json:"locale"`
		Timezone    string `json:"timezone"`
	}
	body, ok := decodeJSON[loginBody](s, w, r)
	if !ok {
		return
	}
	if !s.providerConfigured(body.Provider) {
		s.failAPIError(w, r, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "provider", "reason": "login_provider_not_enabled",
		}))
		return
	}
	var (
		user    identity.User
		session identity.Session
		err     error
	)
	meta := s.authRequestMeta(r)
	switch body.Provider {
	case "password":
		user, session, err = s.Identity.LoginPassword(r.Context(), body.Email, body.Password, meta)
	case "github", "gitlab", "google":
		user, session, err = s.Identity.LoginOAuth(r.Context(), body.Provider, body.Code, s.oauthRedirectURI(body.Provider), meta)
	case "email":
		user, session, err = s.Identity.LoginEmail(r.Context(), body.Email, body.Code, body.DisplayName, body.Locale, body.Timezone, meta)
	default:
		err = v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "provider"})
	}
	s.respondOK(w, r, authSessionResponse(user, session), err)
}

// handleSession returns the current user and visible workspaces.
func (s *Server) handleSession(w http.ResponseWriter, r *http.Request) {
	principal, ok := s.guardPrincipal(w, r, s.Identity != nil && s.Team != nil)
	if !ok {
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
	s.respondJSON(w, r, http.StatusOK, map[string]any{"user": user, "workspaces": boundWorkspaces(principal, workspaces)})
}

// handleRequestEmailCode issues a one-time sign-in code.
func (s *Server) handleRequestEmailCode(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Identity != nil) {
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
	type emailBody struct {
		Email string `json:"email"`
	}
	body, ok := decodeJSON[emailBody](s, w, r)
	if !ok {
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
	s.respondJSON(w, r, http.StatusAccepted, map[string]any{
		"accepted":             true,
		"expires_in_seconds":   issued.ExpiresIn,
		"resend_after_seconds": issued.ResendAfter,
	})
}

// handleLogout revokes the current interactive session token.
func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Identity != nil) {
		return
	}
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
	s.respondNoContent(w, r, s.Identity.Logout(r.Context(), token))
}

// handleForgotPassword issues a password reset email when mail is configured.
func (s *Server) handleForgotPassword(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Identity != nil) {
		return
	}
	if s.Mailer == nil || !s.Mailer.Configured() {
		s.failAPIError(w, r, v1.NewAPIError(v1.ErrUnsupported, map[string]any{
			"reason":       v1.DetailsReasonEmailNotConfigured,
			"operation_id": operationID(r),
		}))
		return
	}
	type forgotBody struct {
		Email string `json:"email"`
	}
	body, ok := decodeJSON[forgotBody](s, w, r)
	if !ok {
		return
	}
	token, user, found, err := s.Identity.CreatePasswordReset(r.Context(), body.Email, s.authRequestMeta(r))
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
	s.respondJSON(w, r, http.StatusAccepted, map[string]any{"accepted": true})
}

// handleResetPassword resets the password with a one-time token and revokes all user sessions.
func (s *Server) handleResetPassword(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Identity != nil) {
		return
	}
	type resetBody struct {
		Token    string `json:"token"`
		Password string `json:"password"`
	}
	body, ok := decodeJSON[resetBody](s, w, r)
	if !ok {
		return
	}
	s.respondNoContent(w, r, s.Identity.ResetPassword(r.Context(), body.Token, body.Password, requestMeta(r)))
}

// handleMe returns the caller's account and preferences.
func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	principal, ok := s.guardPrincipal(w, r, s.Identity != nil)
	if !ok {
		return
	}
	user, err := s.Identity.Me(r.Context(), principal.UserID)
	s.respondOK(w, r, user, err)
}

// handleUpdateMe updates the caller's own profile preferences.
func (s *Server) handleUpdateMe(w http.ResponseWriter, r *http.Request) {
	principal, ok := s.guardPrincipal(w, r, s.Identity != nil)
	if !ok {
		return
	}
	type patchBody struct {
		DisplayName *string `json:"display_name"`
		Locale      *string `json:"locale"`
		Timezone    *string `json:"timezone"`
		Avatar      *string `json:"avatar"`
	}
	body, ok := decodeJSON[patchBody](s, w, r)
	if !ok {
		return
	}
	user, err := s.Identity.UpdateProfile(r.Context(), principal.UserID, identity.ProfilePatch{
		DisplayName: body.DisplayName,
		Locale:      body.Locale,
		Timezone:    body.Timezone,
		Avatar:      body.Avatar,
	}, requestMeta(r))
	s.respondOK(w, r, user, err)
}

// handlePreviewInvitation describes an invitation before joining.
func (s *Server) handlePreviewInvitation(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r, s.Team != nil) {
		return
	}
	preview, err := s.Team.PreviewInvitation(r.Context(), r.URL.Query().Get("token"))
	s.respondOK(w, r, preview, err)
}

// handleAcceptInvitation accepts a workspace invitation and invalidates the caller's auth cache.
func (s *Server) handleAcceptInvitation(w http.ResponseWriter, r *http.Request) {
	principal, ok := s.guardPrincipal(w, r, s.Team != nil)
	if !ok {
		return
	}
	type acceptBody struct {
		Token string `json:"token"`
	}
	body, ok := decodeJSON[acceptBody](s, w, r)
	if !ok {
		return
	}
	member, err := s.Team.AcceptInvitation(r.Context(), body.Token, principal.UserID, reqMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	s.invalidateAuthUser(principal.UserID)
	s.respondJSON(w, r, http.StatusCreated, member)
}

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
