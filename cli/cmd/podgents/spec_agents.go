package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/podgents/podgents/cli/internal/cli"
	v1 "github.com/podgents/podgents/contracts/go/v1"
)

func adminAgentCommands() []command {
	const wsBase = "/api/v1/workspaces/{ws}"
	wgParams := func(reqName bool) []param {
		nf := bStrCh("name", "", "work group name")
		if reqName {
			nf = bParam(fReq("name", "work group name"), fieldSpec{flag: "name", changed: true})
		}
		return []param{
			nf, bStrRawCh("description", "", "description"),
			bFileText("group-prompt-file", "group_prompt", "file with the group prompt (- for stdin)", "group_prompt", false, true),
			bCSV("members", "", "comma list of agent ids on the roster", true),
			bStrCh("first-handler", "first_handler_agent_id", "agent id that handles the first message"),
			pFlag(fStr("rules-file", "JSON file with the ordered routing rules (- for stdin)")),
			bStrCh("avatar", "", "avatar value (empty clears)"),
		}
	}
	wgPost := func(inv *invocation, _ string, body map[string]any) error {
		if inv.flags.Changed("rules-file") {
			rules, err := readJSONFlag[[]map[string]any](inv, "rules-file", "routing_rules")
			if err != nil {
				return err
			}
			body["routing_rules"] = rules
		}
		return nil
	}
	return []command{
		cmdCustom("agent list", "list visible agents (--visibility/--q filter locally)", v1.PermAgentManageAny, "read", "list", 0, runAgentList,
			fStr("visibility", "local filter: public or private"), fStr("q", "local filter: name contains"), fBool("archived", "list archived agents instead of agents in use")),
		cmdGet("agent get", "show one agent configuration", v1.PermAgentManageAny, wsBase+"/agents/{0}", "agent-id"),
		cmdAct("agent create", "create your agent", v1.PermAgentManageAny, http.MethodPost, wsBase+"/agents", "",
			bParam(fReq("name", "agent name"), fieldSpec{flag: "name"}), bParam(fReq("machine", "machine id that runs this agent"), fieldSpec{flag: "machine", key: "machine_id"}),
			bParam(fReq("tool", "claude-code, codex or pi"), fieldSpec{flag: "tool"}), bParam(fReq("visibility", "private or public"), fieldSpec{flag: "visibility"}),
			bStr("model", "", "model id reported by the machine's tool (requires tool capability)"), bStr("thinking-level", "", "thinking level supported by the selected model"),
			bBool("fast-mode", "", "use the model's faster tier when the tool reports one"),
			bRepeat("launch-arg", "launch_args", "repeatable extra CLI argument appended to the tool command", false, false),
			bFileText("role-prompt-file", "role_prompt", "file with the role prompt (- for stdin)", "role_prompt", false, true),
			bStr("work-dir", "", "workspace-relative working directory"), bCSV("skills", "", "comma list of skill ids", true),
			bCSV("mcp", "mcp_servers", "comma list of MCP connection ids", false),
			pRep(fStr("var", "repeatable KEY=value|@file|-|keep|clear (non-secret)")), pRep(fStr("secret-var", "repeatable KEY=@file|- (write-only secret variable)")),
			bBoolTrue("enable", "enabled", "enable the agent after saving")).
			scope("secrets").secret().reqFlags("name/machine/tool/visibility").
			staticBody(map[string]any{"model": "", "thinking_level": "", "role_prompt": "", "work_dir": ""}).
			postBody(func(inv *invocation, _ string, body map[string]any) error {
				if vars, err := inv.agentVariables(nil); err != nil {
					return err
				} else if len(vars) > 0 {
					body["variables"] = vars
				}
				return nil
			}),
		cmdAct("agent update", "update an agent configuration (unset fields keep current values)", v1.PermAgentManageAny, http.MethodPut, wsBase+"/agents/{0}", "agent-id",
			bStrCh("name", "", "agent name"), bStrCh("model", "", "model id reported by the machine's tool"),
			bStrCh("thinking-level", "", "thinking level supported by the selected model"), bBoolCh("fast-mode", "", "use the model's faster tier when the tool reports one"),
			bRepeat("launch-arg", "launch_args", "repeatable extra CLI argument appended to the tool command", false, true),
			bFileText("role-prompt-file", "role_prompt", "file with the role prompt (- for stdin)", "role_prompt", false, true),
			bStrCh("work-dir", "", "workspace-relative working directory"), pFlag(fStr("skills", "comma list of skill ids")),
			bCSV("mcp", "mcp_servers", "comma list of MCP connection ids", true),
			pRep(fStr("var", "repeatable KEY=value|@file|-|keep|clear (non-secret)")), pRep(fStr("secret-var", "repeatable KEY=@file|- (write-only secret variable)")),
			bToggle("enable", "disable", "enabled", "enable the agent", "disable the agent")).
			scope("secrets").secret().before(func(inv *invocation) error {
				if inv.flags.Bool("enable") && inv.flags.Bool("disable") {
					return usageErr("conflicting_flags", map[string]any{"flags": "--enable/--disable"})
				}
				return nil
			}).initBody(initAgentUpdateBody),
		cmdAct("agent archive", "archive an agent, or restore it with --restore", v1.PermAgentManageAny, http.MethodPatch, wsBase+"/agents/{0}", "agent-id",
			bBoolInv("restore", "archived", "restore an archived agent instead of archiving")),
		cmdCustom("agent permissions", "show or replace your own permission grant on an agent", "", "write", "single", 1, runAgentPermissions,
			fStr("permissions", "comma list of permission points; omit to read")),
		cmdList("agent versions", "show an agent's config version history", v1.PermAgentManageAny, wsBase+"/agents/{0}/versions", false,
			"version current created_by created_at restored_from changes", "agent-id"),
		cmdAct("agent duplicate", "duplicate an agent configuration", v1.PermAgentManageAny, http.MethodPost, wsBase+"/agents/{0}/duplicate", "agent-id"),

		cmdList("work-group list", "list work groups", v1.PermWorkGroupManage, wsBase+"/work-groups", false,
			"id name first_handler_agent_id routing_rules archived_at version", "", qBool("archived", "", "list archived work groups instead of groups in use")),
		cmdGet("work-group get", "show one work group", v1.PermWorkGroupManage, wsBase+"/work-groups/{0}", "group-id"),
		cmdAct("work-group create", "create a work group", v1.PermWorkGroupManage, http.MethodPost, wsBase+"/work-groups", "", wgParams(true)...).
			reqFlags("name").initBody(func(_ *invocation, _ string) (map[string]any, error) { return workGroupSeed(nil), nil }).postBody(wgPost),
		cmdAct("work-group update", "replace a work group configuration", v1.PermWorkGroupManage, http.MethodPut, wsBase+"/work-groups/{0}", "group-id", wgParams(false)...).
			initBody(func(inv *invocation, ws string) (map[string]any, error) {
				cur, err := inv.currentRecord("/api/v1/workspaces/" + url.PathEscape(ws) + "/work-groups/" + url.PathEscape(strings.TrimSpace(inv.args[0])))
				if err != nil {
					return nil, err
				}
				return workGroupSeed(cur), nil
			}).postBody(wgPost),
		cmdDel("work-group delete", "delete a work group", v1.PermWorkGroupManage, wsBase+"/work-groups/{0}", "group-id"),
		cmdAct("work-group archive", "archive a work group, or restore it with --restore", v1.PermWorkGroupManage, http.MethodPatch, wsBase+"/work-groups/{0}/archive", "group-id",
			bBoolInv("restore", "archived", "restore an archived work group instead of archiving")),
		cmdAct("work-group duplicate", "duplicate a work group", v1.PermWorkGroupManage, http.MethodPost, wsBase+"/work-groups/{0}/duplicate", "group-id"),

		cmdList("project list", "list projects", v1.PermProjectRead, wsBase+"/projects", false,
			"id name description apps archived_at version", "", qBool("archived", "", "list archived projects instead of projects in use")),
		cmdGet("project get", "show one project with linked apps and topics", v1.PermProjectRead, wsBase+"/projects/{0}", "project-id"),
		cmdAct("project create", "create a project", v1.PermProjectManage, http.MethodPost, wsBase+"/projects", "",
			bStrReq("name", "", "project name"), bParam(fStr("description", "project description"), fieldSpec{flag: "description", kind: fkStrRaw}),
			bStr("avatar", "", "avatar value (empty clears)")).staticBody(map[string]any{"avatar": ""}),
		cmdAct("project update", "update a project", v1.PermProjectManage, http.MethodPatch, wsBase+"/projects/{0}", "project-id",
			bParam(fReq("name", "project name"), fieldSpec{flag: "name", changed: true}), bStrRawCh("description", "", "project description"),
			bStrCh("avatar", "", "avatar value (empty clears)")).initBody(func(inv *invocation, ws string) (map[string]any, error) {
				cur, err := inv.currentRecord("/api/v1/workspaces/" + url.PathEscape(ws) + "/projects/" + url.PathEscape(strings.TrimSpace(inv.args[0])))
				if err != nil {
					return nil, err
				}
				body := map[string]any{}
				copyMapKeys(body, cur, "name", "description", "avatar")
				return body, nil
			}),
		cmdDel("project delete", "delete a project association", v1.PermProjectManage, wsBase+"/projects/{0}", "project-id"),
		cmdAct("project archive", "archive a project, or restore it with --restore", v1.PermProjectManage, http.MethodPatch, wsBase+"/projects/{0}/archive", "project-id",
			bBoolInv("restore", "archived", "restore an archived project instead of archiving")),
		cmdAct("project link-app", "link an application to a project", v1.PermProjectManage, http.MethodPut, wsBase+"/projects/{0}/apps/{1}", "project-id app-id"),
		cmdAct("project unlink-app", "unlink an application from a project", v1.PermProjectManage, http.MethodDelete, wsBase+"/projects/{0}/apps/{1}", "project-id app-id").scope("destructive").destructive(),
	}
}

func workGroupSeed(cur map[string]any) map[string]any {
	body := map[string]any{"members": stringSlice(cur, "members", "id")}
	for _, k := range []string{"name", "description", "group_prompt", "first_handler_agent_id", "routing_rules", "avatar"} {
		body[k] = cur[k]
	}
	return body
}

func runAgentList(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	visibility, keyword := strings.TrimSpace(inv.flags.String("visibility")), strings.ToLower(strings.TrimSpace(inv.flags.String("q")))
	var filter func(json.RawMessage) bool
	if visibility != "" || keyword != "" {
		filter = func(item json.RawMessage) bool {
			var rec struct{ Name, Visibility string }
			return json.Unmarshal(item, &rec) == nil && (visibility == "" || rec.Visibility == visibility) && (keyword == "" || strings.Contains(strings.ToLower(rec.Name), keyword))
		}
	}
	cols, base := []string{"id", "name", "tool", "visibility", "enabled", "config_version", "machine_id"}, url.Values(nil)
	if inv.flags.Bool("archived") {
		cols, base = []string{"id", "name", "tool", "visibility", "enabled", "archived_at", "config_version", "machine_id"}, url.Values{"archived": {"true"}}
	}
	return inv.runList(listSpec{path: "/api/v1/workspaces/" + url.PathEscape(ws) + "/agents", columns: cols, localFilter: filter}, base)
}

func (inv *invocation) agentVariables(previous map[string]any) ([]map[string]any, error) {
	out := make([]map[string]any, 0, 4)
	if values, ok := previous["variables"].([]any); ok {
		mentioned := map[string]bool{}
		for _, flag := range []string{"var", "secret-var"} {
			for _, pair := range inv.flags.Strings(flag) {
				if key, _, ok := strings.Cut(pair, "="); ok {
					mentioned[strings.TrimSpace(key)] = true
				}
			}
		}
		for _, v := range values {
			rec, _ := v.(map[string]any)
			if key, _ := rec["key"].(string); key != "" && !mentioned[key] {
				secret, _ := rec["secret"].(bool)
				out = append(out, map[string]any{"key": key, "secret": secret, "operation": "keep"})
			}
		}
	}
	for _, entry := range []struct {
		flag   string
		secret bool
	}{{"var", false}, {"secret-var", true}} {
		for _, pair := range inv.flags.Strings(entry.flag) {
			key, value, ok := strings.Cut(pair, "=")
			if key = strings.TrimSpace(key); !ok || key == "" {
				return nil, usageErr("invalid_value", map[string]any{"flag": "--" + entry.flag, "reason": "expected_key_value"})
			}
			if value == "keep" || value == "clear" {
				out = append(out, map[string]any{"key": key, "secret": entry.secret, "operation": value})
				continue
			}
			resolved, err := inv.resolveVarValue(value)
			if err != nil {
				return nil, err
			}
			out = append(out, map[string]any{"key": key, "secret": entry.secret, "operation": "set", "value": resolved})
		}
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

func (inv *invocation) resolveVarValue(value string) (string, error) {
	var data []byte
	var err error
	switch {
	case value == "-":
		if data, err = io.ReadAll(inv.stdin); err != nil {
			return "", &cli.LocalError{Err: err}
		}
	case strings.HasPrefix(value, "@"):
		if data, err = readLocalFile(value[1:]); err != nil {
			return "", err
		}
	default:
		return value, nil
	}
	return strings.TrimRight(string(data), "\r\n"), nil
}

func initAgentUpdateBody(inv *invocation, ws string) (map[string]any, error) {
	current, err := inv.currentRecord("/api/v1/workspaces/" + url.PathEscape(ws) + "/agents/" + url.PathEscape(strings.TrimSpace(inv.args[0])))
	if err != nil {
		return nil, err
	}
	skills := stringSlice(current, "skills", "id")
	if inv.flags.Changed("skills") {
		skills = splitList(inv.flags.String("skills"))
	}
	body := map[string]any{
		"launch_args": stringSlice(current, "launch_args", ""), "skills": skills,
		"follow_latest_skills": followLatestSkillIDs(current, skills),
		"mcp_servers": stringSlice(current, "mcp_servers", "connection_id"),
	}
	copyMapKeys(body, current, "name", "visibility", "machine_id", "tool", "model", "thinking_level", "fast_mode", "role_prompt", "work_dir", "runtime_skills", "enabled", "avatar")
	if vars, err := inv.agentVariables(current); err != nil {
		return nil, err
	} else if len(vars) > 0 {
		body["variables"] = vars
	}
	return body, nil
}

func followLatestSkillIDs(record map[string]any, allowed []string) []string {
	set := make(map[string]bool, len(allowed))
	for _, id := range allowed {
		set[id] = true
	}
	values, _ := record["skills"].([]any)
	out := make([]string, 0, len(values))
	for _, v := range values {
		item, _ := v.(map[string]any)
		if follow, _ := item["follow_latest"].(bool); follow {
			if id, _ := item["id"].(string); set[id] {
				out = append(out, id)
			}
		}
	}
	return out
}

func runAgentPermissions(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	id, err := inv.arg(0, "agent-id")
	if err != nil {
		return inv.out.Error(err)
	}
	path := "/api/v1/workspaces/" + url.PathEscape(ws) + "/agents/" + url.PathEscape(id) + "/permissions"
	if !inv.flags.Changed("permissions") {
		return inv.record(http.MethodGet, path, nil, nil)
	}
	return inv.record(http.MethodPut, path, nil, map[string]any{"permission_points": splitList(inv.flags.String("permissions"))})
}
