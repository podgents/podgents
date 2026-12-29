package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/podgents/podgents/cli/internal/cli"
	v1 "github.com/podgents/podgents/contracts/go/v1"
)

func adminWorkspaceCommands() []command {
	const wsBase = "/api/v1/workspaces/{ws}"
	roleParams := []param{
		bParam(fReq("name", "role name"), fieldSpec{flag: "name"}),
		bStr("description", "", "role description"),
		bParam(fReq("points", "comma list of permission points"), fieldSpec{flag: "points", key: "permission_points", kind: fkCSV}),
	}
	return []command{
		cmdGet("workspace get", "show one workspace", v1.PermWorkspaceSettings, wsBase, ""),
		cmdAct("workspace create", "create a workspace (creator becomes superadmin)", "", http.MethodPost, "/api/v1/workspaces", "", bStrReq("name", "", "workspace name")).noWS(),
		cmdAct("workspace update", "update workspace name or settings", v1.PermWorkspaceSettings, http.MethodPatch, wsBase, "",
			bStrCh("name", "", "new workspace name"), pFlag(fInt("log-retention-days", "unified log retention days (1-90, default 7)"))).
			postBody(postWorkspaceUpdateBody).requireAny(),
		cmdGet("workspace deletion-impact", "summarize what deleting the workspace affects", v1.PermWorkspaceDelete, wsBase+"/deletion-impact", ""),
		cmdAct("workspace delete", "request workspace deletion (name confirmation required)", v1.PermWorkspaceDelete, http.MethodDelete, wsBase, "",
			pFlag(fReq("confirm-name", "must equal the workspace name"))).scope("destructive").confirmYes().
			buildBody(func(inv *invocation, _ string) (any, error) {
				if confirm := strings.TrimSpace(inv.flags.String("confirm-name")); confirm != "" {
					return map[string]any{"confirm_name": confirm}, nil
				}
				return nil, &cli.UsageError{Code: "cli.confirmation_required", Reason: "confirmation_required", Details: map[string]any{"command": "workspace delete", "flag": "--confirm-name"}}
			}),
		cmdGet("workspace deletion", "show the latest deletion record", v1.PermWorkspaceDelete, wsBase+"/deletion", ""),
		cmdCustom("workspace leave", "leave the workspace (removes your own membership)", v1.PermMemberRemove, "destructive", "single", 0, runWorkspaceLeave).destructive(),
		cmdList("workspace links", "list public links saved in the workspace", v1.PermProjectRead, wsBase+"/links", false, "url created_at", ""),
		cmdList("repo list", "list workspace repositories and cache summaries", v1.PermRepoRead, wsBase+"/repos", false,
			"id name url default_branch worktree_count cache_count machine_count last_used_at", ""),

		cmdList("member list", "list workspace members", v1.PermMemberInvite, wsBase+"/members", false,
			"user_id display_name email role role_name role_id app_ids version", ""),
		cmdAct("member update", "change a member's app authorizations", v1.PermMemberGrantApp, http.MethodPatch, wsBase+"/members/{0}", "user-id",
			bParam(fReq("apps", "comma list of app ids, or none to clear"), fieldSpec{flag: "apps", key: "app_ids", kind: fkCSV})),
		cmdAct("member role", "change a member's built-in or custom role", v1.PermMemberRole, http.MethodPut, wsBase+"/members/{0}/role", "user-id",
			bParam(fReq("role", "member or admin"), fieldSpec{flag: "role"}),
			bStr("role-id", "", "custom role id; omit for a built-in role")).staticBody(map[string]any{"role": ""}),
		cmdDel("member remove", "remove a member from the workspace", v1.PermMemberRemove, wsBase+"/members/{0}", "user-id"),
		cmdAct("member transfer-superadmin", "transfer the superadmin role", v1.PermRoleTransfer, http.MethodPost, wsBase+"/transfer-superadmin", "user-id").
			scope("destructive").confirmYes().extraBody(fieldSpec{key: "user_id", kind: fkArg, argIndex: 0, label: "user-id"}),

		cmdList("invitation list", "list pending invitations", v1.PermMemberInvite, wsBase+"/invitations", false,
			"id email role role_name role_id state invited_by expires_at", ""),
		cmdCustom("invitation create", "invite someone (accept token shown once)", v1.PermMemberInvite, "write", "single", 0, runInvitationCreate,
			fReq("email", "invitee email"), fReq("role", "member or admin"),
			fStr("role-id", "custom role id; omit for a built-in role"), fStr("out-file", "write the accept token to this file with mode 0600")).secret(),
		cmdList("role list", "list built-in and custom roles", v1.PermMemberRole, wsBase+"/roles", false,
			"id name builtin tier permission_points member_count version", ""),
		cmdAct("role create", "create a custom role from permission points", v1.PermRoleManage, http.MethodPost, wsBase+"/roles", "", roleParams...).
			staticBody(map[string]any{"name": "", "description": ""}),
		cmdAct("role update", "replace a custom role", v1.PermRoleManage, http.MethodPut, wsBase+"/roles/{0}", "role-id", roleParams...).
			staticBody(map[string]any{"name": "", "description": ""}),
		cmdDel("role delete", "delete an unused custom role", v1.PermRoleManage, wsBase+"/roles/{0}", "role-id"),
		cmdDel("invitation revoke", "revoke a pending invitation", v1.PermMemberInvite, wsBase+"/invitations/{0}", "invitation-id"),

		cmdList("connection list", "list public connections (metadata only)", v1.PermConnectionManage, wsBase+"/connections", false,
			"id kind name endpoint secret_configured secret_version version", ""),
		cmdCustom("connection get", "show one connection (secret never returned)", v1.PermConnectionManage, "read", "single", 1, runConnectionGet),
		cmdAct("connection create", "create a connection (secret is write-only)", v1.PermConnectionManage, http.MethodPost, wsBase+"/connections", "",
			bParam(fReq("type", "git, registry, mcp or smtp"), fieldSpec{flag: "type", key: "kind"}),
			bParam(fReq("name", "connection name"), fieldSpec{flag: "name"}),
			bStr("endpoint", "", "endpoint url"), bKV("option", "config", "repeatable key=value connection config")).
			scope("secrets").secret().reqFlags("type/name").staticBody(map[string]any{"endpoint": ""}).
			extraBody(fieldSpec{key: "secret", kind: fkSecretOpt, label: "secret"}),
		cmdAct("connection update", "update a connection or its secret", v1.PermConnectionManage, http.MethodPatch, wsBase+"/connections/{0}", "connection-id",
			bStrCh("name", "", "connection name"), bStrCh("endpoint", "", "endpoint url"),
			bKV("option", "config", "repeatable key=value connection config"), pFlag(fBool("clear-secret", "remove the stored secret"))).
			scope("secrets").secret().postBody(postConnectionUpdateBody),
		cmdDel("connection delete", "delete a connection and its secret version", v1.PermConnectionManage, wsBase+"/connections/{0}", "connection-id"),

		cmdList("field list", "list extension field definitions", v1.PermFieldDefine, wsBase+"/fields", false,
			"id resource_kind key label field_type required options version", ""),
		cmdAct("field create", "define an extension field", v1.PermFieldDefine, http.MethodPost, wsBase+"/fields", "",
			bParam(fReq("key", "field key (a-z0-9_)"), fieldSpec{flag: "key"}),
			bParam(fReq("label", "display label"), fieldSpec{flag: "label"}),
			bParam(fReq("type", "text, number, date or select"), fieldSpec{flag: "type", key: "field_type"}),
			bStrDef("resource-kind", "", "topic", "topic, subtopic, app, machine or project"),
			bBool("required", "", "value is required for the resource"), bCSV("options", "", "comma list of select options", false)).reqFlags("key/label/type"),
		cmdAct("field update", "update an extension field definition", v1.PermFieldDefine, http.MethodPatch, wsBase+"/fields/{0}", "field-id",
			bStrCh("label", "", "display label"), bStrCh("type", "field_type", "text, number, date or select"),
			bBoolCh("required", "", "value is required for the resource"), bCSV("options", "", "comma list of select options", true)).requireAny(),
		cmdDel("field delete", "remove an extension field definition", v1.PermFieldDefine, wsBase+"/fields/{0}", "field-id"),

		cmdList("skill list", "list skills", v1.PermSkillManage, wsBase+"/skills", false, "id name version description updated_at", ""),
		cmdGet("skill get", "show one skill with its current content", v1.PermSkillManage, wsBase+"/skills/{0}", "skill-id"),
		cmdAct("skill import", "import a skill from a repository or a machine runtime", v1.PermSkillManage, http.MethodPost, wsBase+"/skills/import", "",
			bParam(fReq("source", "repo or runtime"), fieldSpec{flag: "source"}),
			bStr("url", "", "GitHub file, directory or raw URL (source=repo)"), bStr("machine", "machine_id", "machine id (source=runtime)"),
			bStr("path", "", "runtime skill path (source=runtime)"), bStr("on-conflict", "", "fail (default), overwrite, rename or skip")).
			staticBody(map[string]any{"source": ""}),
		cmdAct("skill create", "create a skill from a content file", v1.PermSkillManage, http.MethodPost, wsBase+"/skills", "",
			bStrReq("name", "", "skill name"), bParam(fStr("description", "short description"), fieldSpec{flag: "description", kind: fkStrRaw}),
			bFileText("content-file", "content", "file with the skill content (- for stdin)", "content", true, false)),
		cmdAct("skill update", "update a skill (any change creates a new version)", v1.PermSkillManage, http.MethodPatch, wsBase+"/skills/{0}", "skill-id",
			bStrCh("name", "", "skill name"), bStrRawCh("description", "", "short description"),
			bFileText("content-file", "content", "file with the new content (- for stdin)", "content", false, true)).requireAny(),
		cmdDel("skill delete", "delete a skill", v1.PermSkillManage, wsBase+"/skills/{0}", "skill-id"),
		cmdAct("skill check-updates", "check all source-backed skills for upstream updates", v1.PermSkillManage, http.MethodPost, wsBase+"/skills/check-updates", ""),
		cmdAct("skill check-update", "check one skill against its upstream source for updates", v1.PermSkillManage, http.MethodPost, wsBase+"/skills/{0}/check-update", "skill-id"),
		cmdAct("skill apply-update", "pull the latest upstream content for a skill", v1.PermSkillManage, http.MethodPost, wsBase+"/skills/{0}/update", "skill-id"),
		cmdAct("skill link-source", "link or clear the upstream source URL of a skill", v1.PermSkillManage, http.MethodPut, wsBase+"/skills/{0}/source", "skill-id",
			bStr("url", "", "upstream repository or raw skill URL (empty clears)"), bBoolTrue("allow-custom", "", "allow replacing locally customized content")).
			staticBody(map[string]any{"url": ""}),

		cmdGet("model-service get", "show the workspace official runtime model service", v1.PermAgentManageAny, wsBase+"/model-service", ""),
		cmdAct("model-service set", "configure the workspace official runtime model service", v1.PermWorkspaceSettings, http.MethodPut, wsBase+"/model-service", "",
			pFlag(fReq("file", "model service JSON file (- for stdin)"))).scope("secrets").secret().buildBody(buildModelServiceBody),
		cmdAct("model-service test", "probe the workspace model service endpoint", v1.PermWorkspaceSettings, http.MethodPost, wsBase+"/model-service/test", "",
			pFlag(fReq("file", "model service JSON file (- for stdin)"))).scope("secrets").secret().buildBody(buildModelServiceBody),
		cmdGet("direct-model get", "show workspace direct-model chat configuration", v1.PermTopicCreate, wsBase+"/direct-models", ""),
		cmdAct("direct-model set", "configure workspace direct-model chat defaults and selectable models", v1.PermWorkspaceSettings, http.MethodPut, wsBase+"/direct-models", "",
			pFlag(fReq("file", "direct-model config JSON file (- for stdin)"))).fileBody("file", "direct-model config JSON", false, ""),
		cmdGet("model-quota get", "show official model rolling usage and quota policy", v1.PermWorkspaceSettings, wsBase+"/model-usage", ""),
		cmdAct("model-quota set", "update the official model quota policy", v1.PermWorkspaceSettings, http.MethodPut, wsBase+"/model-quota", "",
			pFlag(fReq("file", "model quota JSON file (- for stdin)"))).fileBody("file", "model quota JSON", false, ""),
	}
}

func postWorkspaceUpdateBody(inv *invocation, ws string, body map[string]any) error {
	if !inv.flags.Changed("log-retention-days") {
		return nil
	}
	days := inv.flags.Int("log-retention-days")
	if days < 1 || days > 90 {
		return usageErr("invalid_value", map[string]any{"flag": "--log-retention-days", "min": 1, "max": 90})
	}
	settings := map[string]any{}
	if raw, _, err := inv.call(http.MethodGet, "/api/v1/workspaces/"+url.PathEscape(ws), nil, nil); err == nil {
		var cur struct {
			Settings map[string]any `json:"settings"`
		}
		if json.Unmarshal(raw, &cur) == nil {
			for k, v := range cur.Settings {
				settings[k] = v
			}
		}
	}
	settings["log_retention_days"] = days
	body["settings"] = settings
	return nil
}

func runWorkspaceLeave(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	if err := inv.requireYes("workspace leave"); err != nil {
		return inv.out.Error(err)
	}
	raw, _, err := inv.call(http.MethodGet, "/api/v1/auth/session", nil, nil)
	if err != nil {
		return inv.out.Error(err)
	}
	var session struct {
		User struct {
			ID string `json:"id"`
		} `json:"user"`
	}
	if err := json.Unmarshal(raw, &session); err != nil || session.User.ID == "" {
		return inv.out.Error(&cli.LocalError{Err: errors.New("cannot resolve current user")})
	}
	if _, _, err := inv.call(http.MethodDelete, "/api/v1/workspaces/"+url.PathEscape(ws)+"/members/"+url.PathEscape(session.User.ID), nil, nil); err != nil {
		return inv.out.Error(err)
	}
	if inv.out.Format == "json" {
		inv.out.JSON(map[string]any{"left": true, "workspace_id": ws})
		return cli.ExitOK
	}
	inv.out.TextLine("已退出空间 %s。", ws)
	return cli.ExitOK
}

func runInvitationCreate(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	if err := checkRequiredFlagGroup(inv, "email/role"); err != nil {
		return inv.out.Error(err)
	}
	email, role := strings.TrimSpace(inv.flags.String("email")), strings.TrimSpace(inv.flags.String("role"))
	body := map[string]any{"email": email, "role": role}
	if roleID := strings.TrimSpace(inv.flags.String("role-id")); roleID != "" {
		body["role_id"] = roleID
	}
	raw, _, err := inv.call(http.MethodPost, "/api/v1/workspaces/"+url.PathEscape(ws)+"/invitations", nil, body)
	if err != nil {
		return inv.out.Error(err)
	}
	var invitation map[string]any
	if err := json.Unmarshal(raw, &invitation); err != nil {
		return inv.out.Error(&cli.LocalError{Err: err})
	}
	token, _ := invitation["token"].(string)
	delete(invitation, "token")
	outFile := strings.TrimSpace(inv.flags.String("out-file"))
	if outFile != "" && token != "" {
		if err := writeSecretFile(outFile, token); err != nil {
			return inv.out.Error(err)
		}
	}
	if inv.out.Format == "json" {
		payload := map[string]any{"contains_secret": true, "invitation": invitation}
		if token != "" {
			if outFile == "" {
				payload["token"] = token
			} else {
				payload["token_file"] = outFile
			}
		}
		inv.out.JSON(payload)
		return cli.ExitOK
	}
	inv.out.TextLine("已创建邀请 %s（%s，角色 %s）", invitation["id"], email, role)
	if p, ok := invitation["accept_path"].(string); ok && p != "" {
		inv.out.TextLine("接受路径：%s", p)
	}
	if token != "" {
		if outFile == "" {
			inv.out.TextLine("邀请令牌（只显示一次）：%s", token)
		} else {
			inv.out.TextLine("邀请令牌已写入 %s（0600），只显示一次", outFile)
		}
	}
	return cli.ExitOK
}

func runConnectionGet(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	id, err := inv.arg(0, "connection-id")
	if err != nil {
		return inv.out.Error(err)
	}
	raw, _, err := inv.call(http.MethodGet, "/api/v1/workspaces/"+url.PathEscape(ws)+"/connections", nil, nil)
	if err != nil {
		return inv.out.Error(err)
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return inv.out.Error(&cli.LocalError{Err: err})
	}
	for _, item := range items {
		var rec struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(item, &rec) == nil && rec.ID == id {
			return inv.outputRecord(item)
		}
	}
	return inv.out.Error(&cli.ServerError{Status: http.StatusNotFound, Code: v1.ErrNotFound})
}

func postConnectionUpdateBody(inv *invocation, _ string, body map[string]any) error {
	secret, err := inv.optionalSecret("secret")
	if err != nil {
		return err
	}
	switch {
	case inv.flags.Bool("clear-secret") && secret != "":
		return usageErr("conflicting_flags", map[string]any{"flags": "--clear-secret/--secret-*"})
	case inv.flags.Bool("clear-secret"):
		body["secret_operation"] = "clear"
	case secret != "":
		body["secret_operation"], body["secret"] = "set", secret
	default:
		body["secret_operation"] = "keep"
	}
	return nil
}

func buildModelServiceBody(inv *invocation, _ string) (any, error) {
	body, err := readJSONObjectFlag(inv, "file", "model service JSON")
	if err != nil {
		return nil, err
	}
	if apiKey, err := inv.optionalSecret("api-key"); err != nil {
		return nil, err
	} else if apiKey != "" {
		body["api_key"] = apiKey
	}
	return body, nil
}
