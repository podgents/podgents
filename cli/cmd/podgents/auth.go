package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/podgents/podgents/cli/internal/cli"
)

// Auth, preferences, and delegated-credential commands.
//
// Key constraints:
//   - Passwords/PATs/reset tokens only travel via stdin/file/env or a no-echo TTY, never argv.
//   - Login defaults to browser pairing (loopback callback + PKCE + one-time state check).
//   - `logout` revokes the server session by default; delegated credentials cannot be claimed
//     revoked, so only clear locally and point to token revoke.

const (
	pairingCallbackPath = "/callback"
	pairingStateBytes   = 32
	pairingVerifierSize = 32
)

// runLogin handles the four `login` entry points: --list-providers / existing token / --password / browser pairing.
func runLogin(inv *invocation) int {
	server := strings.TrimRight(strings.TrimSpace(inv.endpoint.URL), "/")
	if server == "" {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "server_required",
			Message: "--server or PODGENTS_SERVER is required (or configure it once with podgents login)"})
	}
	ctx, cancel := context.WithTimeout(context.Background(), inv.timeout())
	defer cancel()
	client := cli.NewClient(server, "")

	if inv.flags.Bool("list-providers") {
		return loginListProviders(inv, ctx, client, server)
	}
	if inv.flags.Bool("token-stdin") {
		return loginWithToken(inv, ctx, client, server)
	}
	if inv.flags.Bool("password") {
		return loginWithPassword(inv, ctx, client, server)
	}
	return loginWithPairing(inv, client, server)
}

func loginListProviders(inv *invocation, ctx context.Context, client *cli.Client, server string) int {
	providers, err := client.Providers(ctx)
	if err != nil {
		return inv.out.Error(err)
	}
	if inv.out.Format == "json" {
		inv.out.JSON(map[string]any{
			"server": server, "providers": providers.Providers,
			"forgot_password": providers.ForgotPassword, "registration": providers.Registration,
			"invitation_acceptance": providers.InvitationAcceptance, "oauth": providers.OAuth,
		})
		return cli.ExitOK
	}
	inv.out.TextLine("server: %s", server)
	inv.out.TextLine("providers: %s", strings.Join(providers.Providers, ", "))
	inv.out.TextLine("registration: %t · forgot password: %t · invitation acceptance: %t",
		providers.Registration, providers.ForgotPassword, providers.InvitationAcceptance)
	for _, provider := range providers.OAuth {
		inv.out.TextLine("oauth %s: %s (redirect %s)", provider.Provider, provider.AuthorizeURL, provider.RedirectPath)
	}
	return cli.ExitOK
}

// loginWithToken signs in with an existing session token (CI/migration): the token is read from stdin only.
func loginWithToken(inv *invocation, ctx context.Context, client *cli.Client, server string) int {
	if !inv.flags.Bool("token-stdin") {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "token_channel_required"})
	}
	data, err := readAllStdin(inv)
	if err != nil {
		return inv.out.Error(err)
	}
	token := strings.TrimSpace(data)
	if token == "" {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "token_empty",
			Details: map[string]any{"field": "token"}})
	}
	authenticated := cli.NewClient(server, token)
	session, err := authenticated.Session(ctx)
	if err != nil {
		return inv.out.Error(err)
	}
	if err := inv.saveSession(server, token); err != nil {
		return inv.out.Error(err)
	}
	return loginSaved(inv, server, session, "token")
}

func loginWithPassword(inv *invocation, ctx context.Context, client *cli.Client, server string) int {
	email := strings.TrimSpace(inv.flags.String("email"))
	if email == "" {
		value, err := inv.prompt("email")
		if err != nil {
			return inv.out.Error(err)
		}
		email = value
	}
	password, err := inv.readSecret("password", "password")
	if err != nil {
		return inv.out.Error(err)
	}
	session, token, err := client.LoginPassword(ctx, email, password)
	if err != nil {
		return inv.out.Error(err)
	}
	if err := inv.saveSession(server, token); err != nil {
		return inv.out.Error(err)
	}
	return loginSaved(inv, server, session, "password")
}

// loginWithPairing uses browser pairing: a one-time loopback callback on this machine with PKCE + state checks.
// Before the browser page exists, any signed-in session can complete the same protocol via
// POST /auth/cli/sessions; this command does not depend on that page.
func loginWithPairing(inv *invocation, client *cli.Client, server string) int {
	verifier, challenge, err := newPKCE()
	if err != nil {
		return inv.out.Error(&cli.LocalError{Err: err})
	}
	state, err := randomURLToken()
	if err != nil {
		return inv.out.Error(&cli.LocalError{Err: err})
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return inv.out.Error(&cli.LocalError{Err: fmt.Errorf("start loopback listener: %w", err)})
	}
	defer func() { _ = listener.Close() }()
	redirect := "http://" + listener.Addr().String() + pairingCallbackPath
	pairURL := fmt.Sprintf("%s/#/cli-login?state=%s&redirect_uri=%s&challenge=%s",
		server, state, urlQueryEscape(redirect), challenge)

	// JSON mode requires stdout to hold a single document, so prompts go to stderr; table mode writes for humans.
	if inv.out.Format == "json" {
		_, _ = fmt.Fprintf(inv.stderr, "open this URL in your browser to continue: %s\n", pairURL)
	} else {
		inv.out.TextLine("open this URL in your browser to continue: %s", pairURL)
	}
	if !inv.flags.Bool("no-browser") {
		if err := openBrowser(pairURL); err != nil {
			_, _ = fmt.Fprintf(inv.stderr, "could not open a browser automatically: %v\n", err)
		}
	}

	codeChannel := make(chan string, 1)
	errorChannel := make(chan error, 1)
	serverHTTP := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != pairingCallbackPath {
			http.NotFound(w, r)
			return
		}
		gotState := r.URL.Query().Get("state")
		code := r.URL.Query().Get("code")
		if gotState != state {
			http.Error(w, "state mismatch", http.StatusBadRequest)
			select {
			case errorChannel <- &cli.UsageError{Code: "cli.usage", Reason: "pairing_state_mismatch"}:
			default:
			}
			return
		}
		if code == "" {
			http.Error(w, "missing code", http.StatusBadRequest)
			select {
			case errorChannel <- &cli.UsageError{Code: "cli.usage", Reason: "pairing_code_missing"}:
			default:
			}
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("podgents CLI paired. You can close this tab.\n"))
		select {
		case codeChannel <- code:
		default:
		}
	})}
	go func() { _ = serverHTTP.Serve(listener) }()
	defer func() { _ = serverHTTP.Close() }()

	// Pairing uses its own budget (default 5m) so it cannot be cut off by the normal request
	// timeout (--timeout, default 30s), which would fail any slightly slow browser interaction.
	pairTimeout := 5 * time.Minute
	if value := inv.flags.Duration("pair-timeout"); value > 0 {
		pairTimeout = value
	}
	waitCtx, cancel := context.WithTimeout(context.Background(), pairTimeout)
	defer cancel()
	var code string
	select {
	case code = <-codeChannel:
	case err := <-errorChannel:
		return inv.out.Error(err)
	case <-waitCtx.Done():
		return inv.out.Error(&cli.LocalError{Err: errors.New("timed out waiting for the browser pairing callback")})
	}
	if err := serverHTTP.Close(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		_ = err
	}
	exchangeCtx, exchangeCancel := context.WithTimeout(context.Background(), inv.timeout())
	defer exchangeCancel()
	token, expiresAt, err := client.ExchangeCLIPairingCode(exchangeCtx, code, verifier, redirect)
	if err != nil {
		return inv.out.Error(err)
	}
	if err := inv.saveSession(server, token); err != nil {
		return inv.out.Error(err)
	}
	authenticated := cli.NewClient(server, token)
	session, err := authenticated.Session(context.Background())
	if err != nil {
		return inv.out.Error(err)
	}
	if inv.out.Format == "json" {
		inv.out.JSON(map[string]any{
			"saved": true, "server": server, "method": "browser_pairing",
			"session_expires_at": expiresAt.UTC(), "user": session.User,
			"workspaces": session.Workspaces, "config": inv.cfg.Redacted(),
		})
		return cli.ExitOK
	}
	inv.out.TextLine(inv.messages.Msg("cli.login.saved"))
	inv.out.TextLine("user: %s <%s>", session.User.DisplayName, session.User.Email)
	return cli.ExitOK
}

func loginSaved(inv *invocation, server string, session cli.Session, method string) int {
	if inv.out.Format == "json" {
		inv.out.JSON(map[string]any{
			"saved": true, "server": server, "method": method,
			"user": session.User, "config": inv.cfg.Redacted(),
		})
		return cli.ExitOK
	}
	inv.out.TextLine(inv.messages.Msg("cli.login.saved"))
	inv.out.TextLine("user: %s <%s>", session.User.DisplayName, session.User.Email)
	return cli.ExitOK
}

// runLogout revokes the server session by default; `--local-only` clears local state only.
//
// The server decides the credential kind: DELETE /auth/session returns
// forbidden(reason=automation_credential_requires_token_revoke) for delegated credentials.
// In that case only local state is cleared and `token revoke` is suggested; never claim the
// server revoked it.
func runLogout(inv *invocation) int {
	token := inv.endpoint.Token
	credentialKind := "session"
	revoked := false
	localOnly := inv.flags.Bool("local-only")
	if !localOnly && token != "" && inv.endpoint.URL != "" {
		ctx, cancel := context.WithTimeout(context.Background(), inv.timeout())
		defer cancel()
		err := cli.NewClient(inv.endpoint.URL, token).Logout(ctx)
		switch {
		case err == nil:
			revoked = true
		case isAutomationLogout(err):
			credentialKind = "automation"
		case isExpiredCredential(err):
			// The session is already invalid, which is equivalent to being signed out; a 401 must not block local cleanup.
			revoked = true
		default:
			// A failed revoke must not silently clear the local token, or the user believes they
			// signed out while the server session stays valid.
			return inv.out.Error(err)
		}
	}
	inv.cfg.Token = ""
	if err := cli.SaveConfig(inv.configPath, inv.cfg); err != nil {
		return inv.out.Error(err)
	}
	hint := ""
	if credentialKind == "automation" {
		hint = "这个令牌是自动化委托凭据，不是 Web 会话；服务端未撤销。请用交互式会话执行 podgents token revoke <id>。"
	}
	if inv.out.Format == "json" {
		payload := map[string]any{
			"logout": true, "local_cleared": true, "server_revoked": revoked,
			"credential_kind": credentialKind, "local_only": localOnly,
		}
		if hint != "" {
			payload["hint"] = hint
		}
		inv.out.JSON(payload)
		return cli.ExitOK
	}
	inv.out.TextLine(inv.messages.Msg("cli.logout.done"))
	if hint != "" {
		inv.out.TextLine("%s", hint)
	} else if !revoked {
		inv.out.TextLine("服务器会话未撤销（--local-only）")
	}
	return cli.ExitOK
}

// isAutomationLogout reports whether the server refused logout because the credential is not a session.
func isAutomationLogout(err error) bool {
	var serverErr *cli.ServerError
	if !errors.As(err, &serverErr) {
		return false
	}
	return serverErr.Reason() == "automation_credential_requires_token_revoke"
}

// isExpiredCredential reports that the token is no longer valid (revoked/expired/member removed), so local cleanup is enough.
func isExpiredCredential(err error) bool {
	var serverErr *cli.ServerError
	if !errors.As(err, &serverErr) {
		return false
	}
	return serverErr.Code == "session_expired" || serverErr.Code == "unauthorized"
}

func runWhoAmI(inv *invocation) int {
	if err := inv.requireEndpoint(); err != nil {
		return inv.out.Error(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), inv.timeout())
	defer cancel()
	session, err := inv.client().Session(ctx)
	if err != nil {
		return inv.out.Error(err)
	}
	if inv.out.Format == "json" {
		inv.out.JSON(session)
		return cli.ExitOK
	}
	inv.out.TextLine(inv.messages.Msg("cli.whoami.title"))
	inv.out.TextLine("user_id: %s", session.User.ID)
	inv.out.TextLine("display_name: %s", session.User.DisplayName)
	inv.out.TextLine("email: %s", session.User.Email)
	inv.out.TextLine("locale: %s", session.User.Locale)
	for _, workspace := range session.Workspaces {
		inv.out.TextLine("  %s  %-10s %s", workspace.ID, workspace.Role, workspace.Name)
	}
	return cli.ExitOK
}

func runRegister(inv *invocation) int {
	server := strings.TrimRight(strings.TrimSpace(inv.endpoint.URL), "/")
	if server == "" {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "server_required"})
	}
	email := strings.TrimSpace(inv.flags.String("email"))
	if email == "" {
		value, err := inv.prompt("email")
		if err != nil {
			return inv.out.Error(err)
		}
		email = value
	}
	name := strings.TrimSpace(inv.flags.String("name"))
	if name == "" {
		value, err := inv.prompt("display name")
		if err != nil {
			return inv.out.Error(err)
		}
		name = value
	}
	password, err := inv.readSecret("password", "password")
	if err != nil {
		return inv.out.Error(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), inv.timeout())
	defer cancel()
	session, token, err := cli.NewClient(server, "").Register(ctx, email, password, name, inv.flags.String("locale"))
	if err != nil {
		return inv.out.Error(err)
	}
	if err := inv.saveSession(server, token); err != nil {
		return inv.out.Error(err)
	}
	return loginSaved(inv, server, session, "register")
}

func runPasswordForgot(inv *invocation) int {
	server := strings.TrimRight(strings.TrimSpace(inv.endpoint.URL), "/")
	if server == "" {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "server_required"})
	}
	email := strings.TrimSpace(inv.flags.String("email"))
	if email == "" {
		value, err := inv.prompt("email")
		if err != nil {
			return inv.out.Error(err)
		}
		email = value
	}
	ctx, cancel := context.WithTimeout(context.Background(), inv.timeout())
	defer cancel()
	if err := cli.NewClient(server, "").ForgotPassword(ctx, email); err != nil {
		return inv.out.Error(err)
	}
	if inv.out.Format == "json" {
		inv.out.JSON(map[string]any{"requested": true, "email": email})
		return cli.ExitOK
	}
	inv.out.TextLine("如果该邮箱存在账号，重置邮件已发送；请用 podgents password reset --token-stdin 设置新密码。")
	return cli.ExitOK
}

func runPasswordReset(inv *invocation) int {
	server := strings.TrimRight(strings.TrimSpace(inv.endpoint.URL), "/")
	if server == "" {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "server_required"})
	}
	if !inv.flags.Bool("token-stdin") {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "token_channel_required",
			Details: map[string]any{"field": "token"}})
	}
	data, err := readAllStdin(inv)
	if err != nil {
		return inv.out.Error(err)
	}
	token := strings.TrimSpace(data)
	if token == "" {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "token_empty"})
	}
	password, err := inv.readSecret("password", "new password")
	if err != nil {
		return inv.out.Error(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), inv.timeout())
	defer cancel()
	if err := cli.NewClient(server, "").ResetPassword(ctx, token, password); err != nil {
		return inv.out.Error(err)
	}
	if inv.out.Format == "json" {
		inv.out.JSON(map[string]any{"updated": true})
		return cli.ExitOK
	}
	inv.out.TextLine("密码已重置；该账号的旧会话已全部失效，请重新登录。")
	return cli.ExitOK
}

func runInvitationAccept(inv *invocation) int {
	if err := inv.requireEndpoint(); err != nil {
		return inv.out.Error(err)
	}
	if !inv.flags.Bool("token-stdin") {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "token_channel_required",
			Details: map[string]any{"field": "token"}})
	}
	data, err := readAllStdin(inv)
	if err != nil {
		return inv.out.Error(err)
	}
	token := strings.TrimSpace(data)
	if token == "" {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "token_empty"})
	}
	ctx, cancel := context.WithTimeout(context.Background(), inv.timeout())
	defer cancel()
	member, err := inv.client().AcceptInvitation(ctx, token)
	if err != nil {
		return inv.out.Error(err)
	}
	if inv.out.Format == "json" {
		inv.out.JSON(member)
		return cli.ExitOK
	}
	inv.out.TextLine("已加入空间：%v", member["workspace_id"])
	return cli.ExitOK
}

func runPreferencesGet(inv *invocation) int {
	if err := inv.requireEndpoint(); err != nil {
		return inv.out.Error(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), inv.timeout())
	defer cancel()
	session, err := inv.client().Session(ctx)
	if err != nil {
		return inv.out.Error(err)
	}
	if inv.out.Format == "json" {
		inv.out.JSON(map[string]any{"user": session.User})
		return cli.ExitOK
	}
	inv.out.TextLine("display_name: %s", session.User.DisplayName)
	inv.out.TextLine("locale: %s", session.User.Locale)
	inv.out.TextLine("timezone: %s", session.User.Timezone)
	return cli.ExitOK
}

func runPreferencesSet(inv *invocation) int {
	if err := inv.requireEndpoint(); err != nil {
		return inv.out.Error(err)
	}
	patch := map[string]any{}
	if inv.flags.Changed("display-name") {
		patch["display_name"] = inv.flags.String("display-name")
	}
	if inv.flags.Changed("locale") {
		patch["locale"] = inv.flags.String("locale")
	}
	if inv.flags.Changed("timezone") {
		patch["timezone"] = inv.flags.String("timezone")
	}
	if len(patch) == 0 {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "nothing_to_update"})
	}
	ctx, cancel := context.WithTimeout(context.Background(), inv.timeout())
	defer cancel()
	user, err := inv.client().UpdateProfile(ctx, patch)
	if err != nil {
		return inv.out.Error(err)
	}
	if inv.out.Format == "json" {
		inv.out.JSON(map[string]any{"user": user})
		return cli.ExitOK
	}
	inv.out.TextLine("已更新：display_name=%s locale=%s timezone=%s", user.DisplayName, user.Locale, user.Timezone)
	return cli.ExitOK
}

// runTokenCreate creates a delegated credential. The plaintext is shown only once: human mode
// prints it to stdout, JSON mode sets contains_secret; `--out-file` writes a 0600 file.
func runTokenCreate(inv *invocation) int {
	if err := inv.requireEndpoint(); err != nil {
		return inv.out.Error(err)
	}
	label := strings.TrimSpace(inv.flags.String("label"))
	if label == "" {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "label_required",
			Details: map[string]any{"field": "label"}})
	}
	scopes := strings.Split(inv.flags.String("scopes"), ",")
	workspaceID, err := inv.resolveWorkspace()
	if err != nil {
		return inv.out.Error(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), inv.timeout())
	defer cancel()
	created, err := inv.client().
		CreateAutomationToken(ctx, label, workspaceID, scopes, inv.flags.Duration("expires-in").String())
	if err != nil {
		return inv.out.Error(err)
	}
	outFile := strings.TrimSpace(inv.flags.String("out-file"))
	if outFile != "" {
		if err := writeSecretFile(outFile, created.Token); err != nil {
			return inv.out.Error(err)
		}
	}
	if inv.out.Format == "json" {
		payload := map[string]any{"contains_secret": true, "credential": created.AutomationToken}
		if outFile == "" {
			payload["token"] = created.Token
		} else {
			payload["token_file"] = outFile
		}
		inv.out.JSON(payload)
		return cli.ExitOK
	}
	inv.out.TextLine("已创建凭据 %s（label=%s, workspace=%s, scopes=%s）", created.ID, created.Label,
		created.WorkspaceID, strings.Join(created.Scopes, ","))
	inv.out.TextLine("expires_at: %s", created.ExpiresAt.UTC().Format(time.RFC3339))
	inv.out.TextLine("token_hint: %s", created.TokenHint)
	if outFile == "" {
		inv.out.TextLine("token（只显示一次，请立即保存）：%s", created.Token)
	} else {
		inv.out.TextLine("token 已写入 %s（0600），只显示一次", outFile)
	}
	return cli.ExitOK
}

func runTokenList(inv *invocation) int {
	if err := inv.requireEndpoint(); err != nil {
		return inv.out.Error(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), inv.timeout())
	defer cancel()
	items, err := inv.client().ListAutomationTokens(ctx)
	if err != nil {
		return inv.out.Error(err)
	}
	if inv.out.Format == "json" {
		inv.out.List(items, "", false)
		return cli.ExitOK
	}
	if len(items) == 0 {
		inv.out.TextLine("没有委托凭据。")
		return cli.ExitOK
	}
	for _, item := range items {
		state := "active"
		if item.RevokedAt != nil {
			state = "revoked"
		} else if !item.ExpiresAt.After(time.Now()) {
			state = "expired"
		}
		inv.out.TextLine("%s  %-20s %-10s %-24s %s", item.ID, item.Label, state,
			strings.Join(item.Scopes, ","), item.TokenHint)
	}
	return cli.ExitOK
}

func runTokenRevoke(inv *invocation) int {
	if err := inv.requireEndpoint(); err != nil {
		return inv.out.Error(err)
	}
	if len(inv.args) == 0 {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "token_id_required"})
	}
	if !inv.flags.Bool("yes") {
		return inv.out.ConfirmationError("token revoke", "--yes")
	}
	ctx, cancel := context.WithTimeout(context.Background(), inv.timeout())
	defer cancel()
	if err := inv.client().RevokeAutomationToken(ctx, inv.args[0]); err != nil {
		return inv.out.Error(err)
	}
	if inv.out.Format == "json" {
		inv.out.JSON(map[string]any{"revoked": true, "id": inv.args[0]})
		return cli.ExitOK
	}
	inv.out.TextLine("已撤销凭据 %s", inv.args[0])
	return cli.ExitOK
}

// resolveWorkspace picks the workspace for this command: explicit --workspace, then the run's own
// workspace from PODGENTS_WORKSPACE, and only then the interactive session lookup. Run credentials
// are scoped to one workspace and may not read the session endpoint, so they resolve it from the
// environment the daemon injects.
func (inv *invocation) resolveWorkspace() (string, error) {
	if explicit := strings.TrimSpace(inv.flags.String("workspace")); explicit != "" {
		return explicit, nil
	}
	if inv.env != nil {
		if scoped := strings.TrimSpace(inv.env("PODGENTS_WORKSPACE")); scoped != "" {
			return scoped, nil
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), inv.timeout())
	defer cancel()
	session, err := inv.client().Session(ctx)
	if err != nil {
		return "", err
	}
	switch len(session.Workspaces) {
	case 0:
		return "", &cli.UsageError{Code: "cli.usage", Reason: "no_workspace",
			Message: inv.messages.Msg("cli.workspace.none")}
	case 1:
		return session.Workspaces[0].ID, nil
	default:
		names := make([]string, 0, len(session.Workspaces))
		for _, workspace := range session.Workspaces {
			names = append(names, workspace.ID+" ("+workspace.Name+")")
		}
		return "", &cli.UsageError{Code: "cli.usage", Reason: "workspace_required",
			Message: inv.messages.Msg("cli.workspace.select") + ": " + strings.Join(names, ", "),
			Details: map[string]any{"workspaces": session.Workspaces}}
	}
}

// --- helpers ---

func readAllStdin(inv *invocation) (string, error) {
	data, err := io.ReadAll(io.LimitReader(inv.stdin, 8<<10))
	if err != nil {
		return "", &cli.LocalError{Err: err}
	}
	return string(data), nil
}

// writeSecretFile writes a one-time secret with mode 0600.
//
// The Lstat precheck only produces a readable reason; the real symlink guard is openNoFollow
// (O_NOFOLLOW): if the path is swapped for a symlink between check and write, open fails
// outright (ELOOP), so there is no TOCTOU window.
func writeSecretFile(path, value string) error {
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return &cli.UsageError{Code: "cli.usage", Reason: "secret_file_symlink",
				Details: map[string]any{"path": path}}
		}
		if !info.Mode().IsRegular() {
			return &cli.UsageError{Code: "cli.usage", Reason: "secret_file_not_regular",
				Details: map[string]any{"path": path}}
		}
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC|openNoFollow, 0o600)
	if err != nil {
		return &cli.LocalError{Err: err}
	}
	// An existing file may have wider permissions: normalize to 0600 after writing.
	if err := file.Chmod(0o600); err != nil {
		_ = file.Close()
		return &cli.LocalError{Err: err}
	}
	if _, err := file.WriteString(value + "\n"); err != nil {
		_ = file.Close()
		return &cli.LocalError{Err: err}
	}
	if err := file.Close(); err != nil {
		return &cli.LocalError{Err: err}
	}
	return nil
}

// newPKCE generates an S256 verifier/challenge (RFC 7636).
func newPKCE() (verifier, challenge string, err error) {
	buffer := make([]byte, pairingVerifierSize)
	if _, err := rand.Read(buffer); err != nil {
		return "", "", err
	}
	verifier = base64.RawURLEncoding.EncodeToString(buffer)
	sum := sha256.Sum256([]byte(verifier))
	return verifier, base64.RawURLEncoding.EncodeToString(sum[:]), nil
}

func randomURLToken() (string, error) {
	buffer := make([]byte, pairingStateBytes)
	if _, err := rand.Read(buffer); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buffer), nil
}

// urlQueryEscape escapes only characters that would break the query string, keeping the loopback address readable.
func urlQueryEscape(value string) string {
	replacer := strings.NewReplacer(
		" ", "%20", "\"", "%22", "#", "%23", "&", "%26", "?", "%3F", "+", "%2B", "=", "%3D",
	)
	return replacer.Replace(value)
}
