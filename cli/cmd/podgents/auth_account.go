package main

import (
	"context"
	"strings"

	"github.com/podgents/podgents/cli/internal/cli"
)

// Account registration, identity, password reset, invitation acceptance, and user preference handlers.

func (inv *invocation) requireServer() (string, error) {
	if server := strings.TrimRight(strings.TrimSpace(inv.endpoint.URL), "/"); server != "" {
		return server, nil
	}
	return "", usageErr("server_required", nil)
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
	for _, ws := range session.Workspaces {
		inv.out.TextLine("  %s  %-10s %s", ws.ID, ws.Role, ws.Name)
	}
	return cli.ExitOK
}

func runRegister(inv *invocation) int {
	server, err := inv.requireServer()
	if err != nil {
		return inv.out.Error(err)
	}
	email, err := promptIfEmpty(inv, "email", "email")
	if err != nil {
		return inv.out.Error(err)
	}
	name, err := promptIfEmpty(inv, "name", "display name")
	if err != nil {
		return inv.out.Error(err)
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
	server, err := inv.requireServer()
	if err != nil {
		return inv.out.Error(err)
	}
	email, err := promptIfEmpty(inv, "email", "email")
	if err != nil {
		return inv.out.Error(err)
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
	server, err := inv.requireServer()
	if err != nil {
		return inv.out.Error(err)
	}
	token, err := readTokenStdin(inv)
	if err != nil {
		return inv.out.Error(err)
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
	token, err := readTokenStdin(inv)
	if err != nil {
		return inv.out.Error(err)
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
	for flag, key := range map[string]string{"display-name": "display_name", "locale": "locale", "timezone": "timezone"} {
		if inv.flags.Changed(flag) {
			patch[key] = inv.flags.String(flag)
		}
	}
	if len(patch) == 0 {
		return inv.out.Error(usageErr("nothing_to_update", nil))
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

func promptIfEmpty(inv *invocation, flag, label string) (string, error) {
	if v := strings.TrimSpace(inv.flags.String(flag)); v != "" {
		return v, nil
	}
	return inv.prompt(label)
}

func readTokenStdin(inv *invocation) (string, error) {
	if !inv.flags.Bool("token-stdin") {
		return "", usageErr("token_channel_required", map[string]any{"field": "token"})
	}
	data, err := readAllStdin(inv)
	if err != nil {
		return "", err
	}
	if token := strings.TrimSpace(data); token != "" {
		return token, nil
	}
	return "", usageErr("token_empty", nil)
}
