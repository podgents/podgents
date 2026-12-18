package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/podgents/podgents/cli/internal/cli"
)

const pairingCallbackPath = "/callback"

func runLogin(inv *invocation) int {
	server := strings.TrimRight(strings.TrimSpace(inv.endpoint.URL), "/")
	if server == "" {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "server_required",
			Message: "--server or PODGENTS_SERVER is required (or configure it once with podgents login)"})
	}
	ctx, cancel := context.WithTimeout(context.Background(), inv.timeout())
	defer cancel()
	client := cli.NewClient(server, "")
	switch {
	case inv.flags.Bool("list-providers"):
		return loginListProviders(inv, ctx, client, server)
	case inv.flags.Bool("token-stdin"):
		return loginWithToken(inv, ctx, server)
	case inv.flags.Bool("password"):
		return loginWithPassword(inv, ctx, client, server)
	default:
		return loginWithPairing(inv, client, server)
	}
}

func loginListProviders(inv *invocation, ctx context.Context, client *cli.Client, server string) int {
	providers, err := client.Providers(ctx)
	if err != nil {
		return inv.out.Error(err)
	}
	if inv.out.Format == "json" {
		inv.out.JSON(map[string]any{
			"server": server, "providers": providers.Providers, "forgot_password": providers.ForgotPassword,
			"registration": providers.Registration, "invitation_acceptance": providers.InvitationAcceptance, "oauth": providers.OAuth,
		})
		return cli.ExitOK
	}
	inv.out.TextLine("server: %s", server)
	inv.out.TextLine("providers: %s", strings.Join(providers.Providers, ", "))
	inv.out.TextLine("registration: %t · forgot password: %t · invitation acceptance: %t", providers.Registration, providers.ForgotPassword, providers.InvitationAcceptance)
	for _, p := range providers.OAuth {
		inv.out.TextLine("oauth %s: %s (redirect %s)", p.Provider, p.AuthorizeURL, p.RedirectPath)
	}
	return cli.ExitOK
}

func loginWithToken(inv *invocation, ctx context.Context, server string) int {
	data, err := readAllStdin(inv)
	if err != nil {
		return inv.out.Error(err)
	}
	token := strings.TrimSpace(data)
	if token == "" {
		return inv.out.Error(usageErr("token_empty", map[string]any{"field": "token"}))
	}
	session, err := cli.NewClient(server, token).Session(ctx)
	if err != nil {
		return inv.out.Error(err)
	}
	if err := inv.saveSession(server, token); err != nil {
		return inv.out.Error(err)
	}
	return loginSaved(inv, server, session, "token")
}

func loginWithPassword(inv *invocation, ctx context.Context, client *cli.Client, server string) int {
	email, err := promptIfEmpty(inv, "email", "email")
	if err != nil {
		return inv.out.Error(err)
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
	pairURL := fmt.Sprintf("%s/#/cli-login?state=%s&redirect_uri=%s&challenge=%s", server, state, urlQueryEscape(redirect), challenge)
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
	codeCh, errCh := make(chan string, 1), make(chan error, 1)
	sendErr := func(w http.ResponseWriter, msg, reason string) {
		http.Error(w, msg, http.StatusBadRequest)
		select {
		case errCh <- usageErr(reason, nil):
		default:
		}
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != pairingCallbackPath {
			http.NotFound(w, r)
			return
		}
		if r.URL.Query().Get("state") != state {
			sendErr(w, "state mismatch", "pairing_state_mismatch")
			return
		}
		code := r.URL.Query().Get("code")
		if code == "" {
			sendErr(w, "missing code", "pairing_code_missing")
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("podgents CLI paired. You can close this tab.\n"))
		select {
		case codeCh <- code:
		default:
		}
	})}
	go func() { _ = srv.Serve(listener) }()
	defer func() { _ = srv.Close() }()

	pairTimeout := 5 * time.Minute
	if v := inv.flags.Duration("pair-timeout"); v > 0 {
		pairTimeout = v
	}
	waitCtx, cancel := context.WithTimeout(context.Background(), pairTimeout)
	defer cancel()
	var code string
	select {
	case code = <-codeCh:
	case err := <-errCh:
		return inv.out.Error(err)
	case <-waitCtx.Done():
		return inv.out.Error(&cli.LocalError{Err: errors.New("timed out waiting for the browser pairing callback")})
	}
	_ = srv.Close()

	exCtx, exCancel := context.WithTimeout(context.Background(), inv.timeout())
	defer exCancel()
	token, expiresAt, err := client.ExchangeCLIPairingCode(exCtx, code, verifier, redirect)
	if err != nil {
		return inv.out.Error(err)
	}
	if err := inv.saveSession(server, token); err != nil {
		return inv.out.Error(err)
	}
	session, err := cli.NewClient(server, token).Session(context.Background())
	if err != nil {
		return inv.out.Error(err)
	}
	if inv.out.Format == "json" {
		inv.out.JSON(map[string]any{
			"saved": true, "server": server, "method": "browser_pairing", "session_expires_at": expiresAt.UTC(),
			"user": session.User, "workspaces": session.Workspaces, "config": inv.cfg.Redacted(),
		})
		return cli.ExitOK
	}
	inv.out.TextLine(inv.messages.Msg("cli.login.saved"))
	inv.out.TextLine("user: %s <%s>", session.User.DisplayName, session.User.Email)
	return cli.ExitOK
}

func loginSaved(inv *invocation, server string, session cli.Session, method string) int {
	if inv.out.Format == "json" {
		inv.out.JSON(map[string]any{"saved": true, "server": server, "method": method, "user": session.User, "config": inv.cfg.Redacted()})
		return cli.ExitOK
	}
	inv.out.TextLine(inv.messages.Msg("cli.login.saved"))
	inv.out.TextLine("user: %s <%s>", session.User.DisplayName, session.User.Email)
	return cli.ExitOK
}

func runLogout(inv *invocation) int {
	token, credentialKind, revoked, localOnly := inv.endpoint.Token, "session", false, inv.flags.Bool("local-only")
	if !localOnly && token != "" && inv.endpoint.URL != "" {
		ctx, cancel := context.WithTimeout(context.Background(), inv.timeout())
		defer cancel()
		err := cli.NewClient(inv.endpoint.URL, token).Logout(ctx)
		var s *cli.ServerError
		switch {
		case err == nil:
			revoked = true
		case errors.As(err, &s) && s.Reason() == "automation_credential_requires_token_revoke":
			credentialKind = "automation"
		case errors.As(err, &s) && (s.Code == "session_expired" || s.Code == "unauthorized"):
			revoked = true
		default:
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
		payload := map[string]any{"logout": true, "local_cleared": true, "server_revoked": revoked, "credential_kind": credentialKind, "local_only": localOnly}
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
