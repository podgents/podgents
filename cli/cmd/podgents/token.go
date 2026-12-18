package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"io"
	"os"
	"strings"
	"time"

	"github.com/podgents/podgents/cli/internal/cli"
)

func runTokenCreate(inv *invocation) int {
	if err := inv.requireEndpoint(); err != nil {
		return inv.out.Error(err)
	}
	label := strings.TrimSpace(inv.flags.String("label"))
	if label == "" {
		return inv.out.Error(usageErr("label_required", map[string]any{"field": "label"}))
	}
	workspaceID, err := inv.resolveWorkspace()
	if err != nil {
		return inv.out.Error(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), inv.timeout())
	defer cancel()
	created, err := inv.client().CreateAutomationToken(ctx, label, workspaceID, strings.Split(inv.flags.String("scopes"), ","), inv.flags.Duration("expires-in").String())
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
	inv.out.TextLine("已创建凭据 %s（label=%s, workspace=%s, scopes=%s）", created.ID, created.Label, created.WorkspaceID, strings.Join(created.Scopes, ","))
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
		inv.out.TextLine("%s  %-20s %-10s %-24s %s", item.ID, item.Label, state, strings.Join(item.Scopes, ","), item.TokenHint)
	}
	return cli.ExitOK
}

func runTokenRevoke(inv *invocation) int {
	if err := inv.requireEndpoint(); err != nil {
		return inv.out.Error(err)
	}
	if len(inv.args) == 0 {
		return inv.out.Error(usageErr("token_id_required", nil))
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
		return "", &cli.UsageError{Code: "cli.usage", Reason: "no_workspace", Message: inv.messages.Msg("cli.workspace.none")}
	case 1:
		return session.Workspaces[0].ID, nil
	default:
		names := make([]string, len(session.Workspaces))
		for i, ws := range session.Workspaces {
			names[i] = ws.ID + " (" + ws.Name + ")"
		}
		return "", &cli.UsageError{Code: "cli.usage", Reason: "workspace_required",
			Message: inv.messages.Msg("cli.workspace.select") + ": " + strings.Join(names, ", "),
			Details: map[string]any{"workspaces": session.Workspaces}}
	}
}

func readAllStdin(inv *invocation) (string, error) {
	data, err := io.ReadAll(io.LimitReader(inv.stdin, 8<<10))
	if err != nil {
		return "", &cli.LocalError{Err: err}
	}
	return string(data), nil
}

func writeSecretFile(path, value string) error {
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return usageErr("secret_file_symlink", map[string]any{"path": path})
		}
		if !info.Mode().IsRegular() {
			return usageErr("secret_file_not_regular", map[string]any{"path": path})
		}
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC|openNoFollow, 0o600)
	if err != nil {
		return &cli.LocalError{Err: err}
	}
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

func newPKCE() (verifier, challenge string, err error) {
	verifier, err = randomURLToken()
	if err != nil {
		return "", "", err
	}
	sum := sha256.Sum256([]byte(verifier))
	return verifier, base64.RawURLEncoding.EncodeToString(sum[:]), nil
}

func randomURLToken() (string, error) {
	var buf [32]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf[:]), nil
}

func urlQueryEscape(value string) string {
	return strings.NewReplacer(" ", "%20", "\"", "%22", "#", "%23", "&", "%26", "?", "%3F", "+", "%2B", "=", "%3D").Replace(value)
}
