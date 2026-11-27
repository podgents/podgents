package main

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/podgents/podgents/cli/internal/cli"
)

// Config, workspace, and machine commands all go through *invocation so output,
// exit codes, and pagination envelopes stay consistent.

func runConfigShow(inv *invocation) int {
	if err := inv.requireConfig(); err != nil {
		return inv.out.Error(err)
	}
	configured := inv.endpoint.URL != "" || inv.endpoint.Token != ""
	if inv.out.Format == "json" {
		payload := inv.cfg.Redacted()
		payload["configured"] = configured
		payload["config_path"] = inv.configPath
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
	for _, workspace := range workspaces {
		inv.out.TextLine("%-36s %-10s %s", workspace.ID, workspace.Role, workspace.Name)
	}
	return cli.ExitOK
}

func runMachineList(inv *invocation) int {
	if err := inv.requireEndpoint(); err != nil {
		return inv.out.Error(err)
	}
	workspaceID, err := inv.resolveWorkspace()
	if err != nil {
		return inv.out.Error(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), inv.timeout())
	defer cancel()
	machines, err := inv.client().ListMachines(ctx, workspaceID)
	if err != nil {
		return inv.out.Error(err)
	}
	// `--include-revoked` is a local filter: the server machine list has no
	// revoked filter yet, so help text must not claim server-side filtering.
	if !inv.flags.Bool("include-revoked") {
		filtered := machines[:0]
		for _, machine := range machines {
			if machine.DaemonState == "revoked" {
				continue
			}
			filtered = append(filtered, machine)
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
	for _, machine := range machines {
		lastSeen := "-"
		if machine.LastSeenAt != nil {
			lastSeen = machine.LastSeenAt.UTC().Format(time.RFC3339)
		}
		inv.out.TextLine("%s  %-20s %-8s %-8s %-9s last_seen=%s",
			machine.ID, machine.Name, machine.OS, machine.Arch, machine.DaemonState, lastSeen)
		for _, tool := range machine.Tools {
			auth := "unknown"
			if tool.Authenticated != nil {
				if *tool.Authenticated {
					auth = "yes"
				} else {
					auth = "no"
				}
			}
			inv.out.TextLine("  tool=%s installed=%v version=%s authenticated=%s",
				tool.Tool, tool.Installed, tool.Version, auth)
		}
	}
	return cli.ExitOK
}

// runMachineConnectToken creates a one-time connect token: the plaintext value is
// shown once and marked with contains_secret.
func runMachineConnectToken(inv *invocation) int {
	if err := inv.requireEndpoint(); err != nil {
		return inv.out.Error(err)
	}
	workspaceID, err := inv.resolveWorkspace()
	if err != nil {
		return inv.out.Error(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), inv.timeout())
	defer cancel()
	token, err := inv.client().CreateConnectToken(ctx, workspaceID)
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
		payload := map[string]any{
			"workspace_id": workspaceID, "contains_secret": true,
			"expires_at": token.ExpiresAt.UTC(), "install_command": token.InstallCommand,
		}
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
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "machine_id_required",
			Message: inv.messages.Msg("cli.machine.revoke.usage")})
	}
	if !inv.flags.Bool("yes") {
		return inv.out.ConfirmationError("machine revoke", "--yes")
	}
	workspaceID, err := inv.resolveWorkspace()
	if err != nil {
		return inv.out.Error(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), inv.timeout())
	defer cancel()
	result, err := inv.client().RevokeMachine(ctx, workspaceID, inv.args[0])
	if err != nil {
		return inv.out.Error(err)
	}
	if inv.out.Format == "json" {
		inv.out.JSON(map[string]any{"workspace_id": workspaceID, "result": result})
		return cli.ExitOK
	}
	state, _ := result["state"].(string)
	inv.out.TextLine(inv.messages.Msg("cli.machine.revoke.done", inv.args[0], state))
	return cli.ExitOK
}

// runMachineRename changes the display name of one machine; the hostname stays read-only.
func runMachineRename(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	machineID, err := inv.arg(0, "machine-id")
	if err != nil {
		return inv.out.Error(err)
	}
	name, err := inv.requireFlag("name", "--name")
	if err != nil {
		return inv.out.Error(err)
	}
	raw, _, err := inv.call(http.MethodPatch,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/machines/"+url.PathEscape(machineID),
		nil, map[string]any{"name": name})
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

// runMachineUpdate writes the desired daemon version for the selected machines and prints the
// per-machine outcome, so a batch never reports a vague overall success.
func runMachineUpdate(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	all := inv.flags.Bool("all-machines")
	if !all && len(inv.args) == 0 {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "missing_argument",
			Details: map[string]any{"argument": "machine-id"}})
	}
	if !inv.flags.Bool("yes") {
		return inv.out.ConfirmationError("machine update", "--yes")
	}
	body := map[string]any{"all": all}
	if len(inv.args) > 0 {
		body["machine_ids"] = inv.args
	}
	if version := strings.TrimSpace(inv.flags.String("version")); version != "" {
		body["target_version"] = version
	}
	if inv.flags.Bool("force") {
		body["force"] = true
	}
	raw, _, err := inv.call(http.MethodPost,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/machines/updates", nil, body)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

// runMachineUpdateStatus shows one daemon update operation and its per-machine progress.
func runMachineUpdateStatus(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	operationID, err := inv.arg(0, "operation-id")
	if err != nil {
		return inv.out.Error(err)
	}
	raw, _, err := inv.call(http.MethodGet,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/machines/updates/"+url.PathEscape(operationID),
		nil, nil)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

// runMachineUpdateCancel withdraws targets that have not started; started machines are kept as is.
func runMachineUpdateCancel(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	operationID, err := inv.arg(0, "operation-id")
	if err != nil {
		return inv.out.Error(err)
	}
	if !inv.flags.Bool("yes") {
		return inv.out.ConfirmationError("machine update cancel", "--yes")
	}
	raw, _, err := inv.call(http.MethodPost,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/machines/updates/"+url.PathEscape(operationID)+"/cancel",
		nil, nil)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runMachineRestore(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	machineID, err := inv.arg(0, "machine-id")
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodPost,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/machines/"+url.PathEscape(machineID)+"/restore",
		nil, nil)
}

func runMachineUpdateTarget(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodGet,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/machines/update-target", nil, nil)
}

func runMachineRuntimeSkills(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	machineID, err := inv.arg(0, "machine-id")
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.runList(listSpec{
		path:    "/api/v1/workspaces/" + url.PathEscape(workspaceID) + "/machines/" + url.PathEscape(machineID) + "/runtime-skills",
		columns: []string{"tool", "name", "path", "source_url", "updated_at"},
	}, nil)
}

func runMachineRuntimeMCP(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	machineID, err := inv.arg(0, "machine-id")
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.runList(listSpec{
		path:    "/api/v1/workspaces/" + url.PathEscape(workspaceID) + "/machines/" + url.PathEscape(machineID) + "/runtime-mcp-servers",
		columns: []string{"tool", "name", "transport", "source"},
	}, nil)
}

func runMachineToolProbe(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	machineID, err := inv.arg(0, "machine-id")
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodPost,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/machines/"+url.PathEscape(machineID)+"/tool-probe",
		nil, nil)
}

// maskToken keeps only identifying fragments and never outputs the full token.
func maskToken(token string) string {
	if token == "" {
		return ""
	}
	if len(token) <= 6 {
		return "***"
	}
	return token[:3] + "***" + token[len(token)-2:]
}
