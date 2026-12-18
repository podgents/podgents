package main

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/podgents/podgents/cli/internal/cli"
)

// Bespoke system, workspace-list, and machine command handlers that require custom output formatting.

func runConfigShow(inv *invocation) int {
	if err := inv.requireConfig(); err != nil {
		return inv.out.Error(err)
	}
	configured := inv.endpoint.URL != "" || inv.endpoint.Token != ""
	if inv.out.Format == "json" {
		payload := inv.cfg.Redacted()
		payload["configured"], payload["config_path"] = configured, inv.configPath
		inv.out.JSON(payload)
		return cli.ExitOK
	}
	if !configured {
		inv.out.TextLine(inv.messages.Msg("cli.config.missing"))
		return cli.ExitOK
	}
	inv.out.TextLine(inv.messages.Msg("cli.config.show"))
	inv.out.TextLine("config_path: %s", inv.configPath)
	inv.out.TextLine("control_plane_url: %s", inv.endpoint.URL)
	inv.out.TextLine("token: %s", maskToken(inv.endpoint.Token))
	inv.out.TextLine("language: %s", inv.cfg.Language)
	return cli.ExitOK
}

func runWorkspaceList(inv *invocation) int {
	if err := inv.requireEndpoint(); err != nil {
		return inv.out.Error(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), inv.timeout())
	defer cancel()
	workspaces, err := inv.client().ListWorkspaces(ctx)
	if err != nil {
		return inv.out.Error(err)
	}
	if inv.out.Format == "json" {
		inv.out.List(workspaces, "", false)
		return cli.ExitOK
	}
	if len(workspaces) == 0 {
		inv.out.TextLine(inv.messages.Msg("cli.workspace.empty"))
		return cli.ExitOK
	}
	inv.out.TextLine(inv.messages.Msg("cli.workspace.list"))
	for _, ws := range workspaces {
		inv.out.TextLine("%-36s %-10s %s", ws.ID, ws.Role, ws.Name)
	}
	return cli.ExitOK
}

func runMachineList(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), inv.timeout())
	defer cancel()
	machines, err := inv.client().ListMachines(ctx, ws)
	if err != nil {
		return inv.out.Error(err)
	}
	if !inv.flags.Bool("include-revoked") {
		filtered := machines[:0]
		for _, m := range machines {
			if m.DaemonState != "revoked" {
				filtered = append(filtered, m)
			}
		}
		machines = filtered
	}
	if inv.out.Format == "json" {
		inv.out.List(machines, "", false)
		return cli.ExitOK
	}
	if len(machines) == 0 {
		inv.out.TextLine(inv.messages.Msg("cli.machine.empty"))
		return cli.ExitOK
	}
	inv.out.TextLine(inv.messages.Msg("cli.machine.list"))
	for _, m := range machines {
		lastSeen := "-"
		if m.LastSeenAt != nil {
			lastSeen = m.LastSeenAt.UTC().Format(time.RFC3339)
		}
		inv.out.TextLine("%s  %-20s %-8s %-8s %-9s last_seen=%s", m.ID, m.Name, m.OS, m.Arch, m.DaemonState, lastSeen)
		for _, tool := range m.Tools {
			auth := "unknown"
			if tool.Authenticated != nil {
				if *tool.Authenticated {
					auth = "yes"
				} else {
					auth = "no"
				}
			}
			inv.out.TextLine("  tool=%s installed=%v version=%s authenticated=%s", tool.Tool, tool.Installed, tool.Version, auth)
		}
	}
	return cli.ExitOK
}

func runMachineConnectToken(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), inv.timeout())
	defer cancel()
	token, err := inv.client().CreateConnectToken(ctx, ws)
	if err != nil {
		return inv.out.Error(err)
	}
	outFile := strings.TrimSpace(inv.flags.String("out-file"))
	if outFile != "" {
		if err := writeSecretFile(outFile, token.Token); err != nil {
			return inv.out.Error(err)
		}
	}
	if inv.out.Format == "json" {
		payload := map[string]any{"workspace_id": ws, "contains_secret": true, "expires_at": token.ExpiresAt.UTC(), "install_command": token.InstallCommand}
		if outFile == "" {
			payload["token"] = token.Token
		} else {
			payload["token_file"] = outFile
		}
		inv.out.JSON(payload)
		return cli.ExitOK
	}
	inv.out.TextLine(inv.messages.Msg("cli.machine.connect.created", token.ExpiresAt.UTC().Format(time.RFC3339)))
	inv.out.TextLine(inv.messages.Msg("cli.machine.connect.warning"))
	if outFile == "" {
		inv.out.TextLine("token: %s", token.Token)
	} else {
		inv.out.TextLine("token 已写入 %s（0600），只显示一次", outFile)
	}
	inv.out.TextLine("command: %s", token.InstallCommand)
	return cli.ExitOK
}

func runMachineRevoke(inv *invocation) int {
	if err := inv.requireEndpoint(); err != nil {
		return inv.out.Error(err)
	}
	if len(inv.args) == 0 {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "machine_id_required", Message: inv.messages.Msg("cli.machine.revoke.usage")})
	}
	if !inv.flags.Bool("yes") {
		return inv.out.ConfirmationError("machine revoke", "--yes")
	}
	ws, err := inv.resolveWorkspace()
	if err != nil {
		return inv.out.Error(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), inv.timeout())
	defer cancel()
	result, err := inv.client().RevokeMachine(ctx, ws, inv.args[0])
	if err != nil {
		return inv.out.Error(err)
	}
	if inv.out.Format == "json" {
		inv.out.JSON(map[string]any{"workspace_id": ws, "result": result})
		return cli.ExitOK
	}
	state, _ := result["state"].(string)
	inv.out.TextLine(inv.messages.Msg("cli.machine.revoke.done", inv.args[0], state))
	return cli.ExitOK
}

func runMachineUpdate(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	all := inv.flags.Bool("all-machines")
	if !all && len(inv.args) == 0 {
		return inv.out.Error(usageErr("missing_argument", map[string]any{"argument": "machine-id"}))
	}
	if !inv.flags.Bool("yes") {
		return inv.out.ConfirmationError("machine update", "--yes")
	}
	body := map[string]any{"all": all}
	if len(inv.args) > 0 {
		body["machine_ids"] = inv.args
	}
	_ = inv.applyBodySpecs(body, fieldSpec{flag: "version", key: "target_version"}, fieldSpec{flag: "force", kind: fkBoolTrue})
	return inv.record(http.MethodPost, "/api/v1/workspaces/"+url.PathEscape(ws)+"/machines/updates", nil, body)
}

func maskToken(token string) string {
	if len(token) == 0 {
		return ""
	}
	if len(token) <= 6 {
		return "***"
	}
	return token[:3] + "***" + token[len(token)-2:]
}
