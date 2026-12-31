package main

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/podgents/podgents/cli/internal/cli"
	v1 "github.com/podgents/podgents/contracts/go/v1"
)

func projectCommands() []command {
	const wsBase = "/api/v1/workspaces/{ws}"
	return []command{
		cmdList("project list", "list projects", v1.PermProjectRead, wsBase+"/projects", false,
			"id key name status lead_agent_name dispatch_mode version", "",
			qBool("archived", "", "list archived projects instead of projects in use")),
		cmdGet("project get", "show one project with lead config, team, tasks summary, apps and topics", v1.PermProjectRead, wsBase+"/projects/{0}", "project-id"),
		cmdAct("project create", "create a project", v1.PermProjectManage, http.MethodPost, wsBase+"/projects", "",
			bStrReq("name", "", "project name"),
			bParam(fStr("description", "project description"), fieldSpec{flag: "description", kind: fkStrRaw}),
			bStr("key", "", "short project key prefix for task IDs (e.g. PG)"),
			bStr("status", "", "planned, active, paused, completed or cancelled"),
			bStr("lead", "lead_agent_id", "lead agent id"),
			bStr("dispatch-mode", "", "review_before_dispatch or autonomous"),
			bFileText("brief-file", "brief", "file with project brief markdown (- for stdin)", "brief", false, false),
			bIntCh("max-parallel", "max_parallel_tasks", "maximum concurrent dispatched tasks (1-16)"),
			pRep(fStr("repo", "repeatable repository url (optionally url@branch)")),
			pRep(fStr("member", "repeatable team agent (<agent-id> or <agent-id>:worker|reviewer)")),
			bStr("avatar", "", "avatar value (empty clears)")).
			staticBody(map[string]any{"avatar": ""}).
			postBody(projectExtrasPost),
		cmdAct("project update", "update a project", v1.PermProjectManage, http.MethodPatch, wsBase+"/projects/{0}", "project-id",
			bParam(fStr("name", "project name"), fieldSpec{flag: "name", changed: true}),
			bStrRawCh("description", "", "project description"),
			bStrCh("key", "", "short project key prefix (empty clears)"),
			bStrCh("status", "", "planned, active, paused, completed or cancelled"),
			bStrCh("lead", "lead_agent_id", "lead agent id (none clears)"),
			bStrCh("dispatch-mode", "", "review_before_dispatch or autonomous"),
			bFileText("brief-file", "brief", "file with project brief markdown (- for stdin)", "brief", false, true),
			bIntCh("max-parallel", "max_parallel_tasks", "maximum concurrent dispatched tasks (1-16)"),
			pRep(fStr("repo", "repeatable repository url; replaces the full list")),
			pRep(fStr("member", "repeatable team agent (<agent-id> or <agent-id>:worker|reviewer); replaces the full list")),
			bStrCh("avatar", "", "avatar value (empty clears)")).
			initBody(func(inv *invocation, ws string) (map[string]any, error) {
				cur, err := inv.currentRecord("/api/v1/workspaces/" + url.PathEscape(ws) + "/projects/" + url.PathEscape(strings.TrimSpace(inv.args[0])))
				if err != nil {
					return nil, err
				}
				body := map[string]any{}
				copyMapKeys(body, cur, "name", "description", "avatar")
				return body, nil
			}).postBody(projectExtrasPost),
		cmdDel("project delete", "delete a project association", v1.PermProjectManage, wsBase+"/projects/{0}", "project-id"),
		cmdAct("project archive", "archive a project, or restore it with --restore", v1.PermProjectManage, http.MethodPatch, wsBase+"/projects/{0}/archive", "project-id",
			bBoolInv("restore", "archived", "restore an archived project instead of archiving")),
		cmdAct("project link-app", "link an application to a project", v1.PermProjectManage, http.MethodPut, wsBase+"/projects/{0}/apps/{1}", "project-id app-id"),
		cmdAct("project unlink-app", "unlink an application from a project", v1.PermProjectManage, http.MethodDelete, wsBase+"/projects/{0}/apps/{1}", "project-id app-id").scope("destructive").destructive(),

		cmdList("project task list", "list tasks of a project", v1.PermProjectRead, wsBase+"/projects/{0}/tasks", false,
			"id key title status priority ready blocked_by_count topic_id", "project-id",
			qStr("status", "", "backlog, todo, in_progress, in_review, blocked, done or cancelled"),
			qStr("priority", "", "urgent, high, medium or low"),
			qStr("assignee", "assignee_id", "filter by assignee id"),
			qBool("ready", "", "only show tasks whose dependencies are all done")),
		cmdGet("project task get", "show one project task", v1.PermProjectRead, wsBase+"/projects/{0}/tasks/{1}", "project-id task-id"),
		cmdAct("project task create", "create a task in a project", v1.PermProjectManage, http.MethodPost, wsBase+"/projects/{0}/tasks", "project-id",
			bStrReq("title", "", "task title"),
			bInlineFile("spec", "spec-file", "spec", "task specification", "file with task specification (- for stdin)", "spec", false, false, false),
			bStr("status", "", "backlog, todo, in_progress, in_review, blocked, done or cancelled"),
			bStr("priority", "", "urgent, high, medium or low"),
			bStr("parent", "parent_task_id", "parent task id"),
			pFlag(fStr("assignee", "agent:<id> or user:<id>")),
			pFlag(fStr("reviewer", "agent:<id> or user:<id>")),
			pRep(fStr("depends-on", "repeatable prerequisite task id")),
			bIntCh("position", "", "ordering position within the column")).
			postBody(projectTaskWritePost),
		cmdAct("project task update", "update a project task", v1.PermProjectManage, http.MethodPatch, wsBase+"/projects/{0}/tasks/{1}", "project-id task-id",
			bStrCh("title", "", "task title"),
			bInlineFile("spec", "spec-file", "spec", "task specification", "file with task specification (- for stdin)", "spec", false, true, false),
			bStrCh("status", "", "backlog, todo, in_progress, in_review, blocked, done or cancelled"),
			bStrCh("priority", "", "urgent, high, medium or low"),
			bStrCh("parent", "parent_task_id", "parent task id (none clears)"),
			pFlag(fStr("assignee", "agent:<id>, user:<id>, or none to clear")),
			pFlag(fStr("reviewer", "agent:<id>, user:<id>, or none to clear")),
			pRep(fStr("depends-on", "repeatable prerequisite task id (use none to clear)")),
			bStrCh("branch", "", "git branch name"),
			bStrCh("pr-url", "", "pull request URL"),
			bInlineFile("summary", "summary-file", "result_summary", "result summary", "file with result summary (- for stdin)", "result_summary", false, true, false),
			bStrCh("blocked-reason", "", "blocker explanation"),
			bIntCh("position", "", "ordering position within the column")).
			postBody(projectTaskUpdatePost),
		cmdAct("project task report", "report progress, deliverables, or blockers on an assigned task", v1.PermTopicMessage, http.MethodPost, wsBase+"/projects/{0}/tasks/{1}/report", "project-id task-id",
			bStrCh("status", "", "in_progress, in_review, blocked or done"),
			bStrCh("branch", "", "git branch name"),
			bStrCh("pr-url", "", "pull request URL"),
			bInlineFile("summary", "summary-file", "result_summary", "result summary", "file with result summary (- for stdin)", "result_summary", false, true, false),
			bStrCh("blocked-reason", "", "blocker explanation")).requireAny(),
		cmdDel("project task delete", "delete a project task", v1.PermProjectManage, wsBase+"/projects/{0}/tasks/{1}", "project-id task-id"),
		cmdAct("project task dispatch", "dispatch a task to its isolated execution topic", v1.PermProjectManage, http.MethodPost, wsBase+"/projects/{0}/tasks/{1}/dispatch", "project-id task-id",
			bInlineFile("instruction", "instruction-file", "instruction", "optional kickoff or revision instruction", "file with instruction (- for stdin)", "instruction", false, false, false),
			bBool("force", "", "bypass dependency and concurrency checks")).emptyBody(),
		cmdAct("project task dispatch-ready", "dispatch ready todo tasks up to the project's parallel limit", v1.PermProjectManage, http.MethodPost, wsBase+"/projects/{0}/tasks/dispatch-ready", "project-id").emptyBody(),
	}
}

func projectExtrasPost(inv *invocation, _ string, body map[string]any) error {
	if inv.flags.Changed("lead") {
		if strings.EqualFold(strings.TrimSpace(inv.flags.String("lead")), "none") {
			body["lead_agent_id"] = ""
		}
	}
	if inv.flags.Changed("repo") {
		rawRepos := inv.flags.Strings("repo")
		repos := make([]map[string]any, 0, len(rawRepos))
		for _, spec := range rawRepos {
			spec = strings.TrimSpace(spec)
			if spec == "" || strings.EqualFold(spec, "none") {
				continue
			}
			entry := map[string]any{"url": spec}
			if idx := strings.LastIndex(spec, "@"); idx > 0 && (!strings.HasPrefix(spec, "git@") || idx > 3) {
				entry["url"] = strings.TrimSpace(spec[:idx])
				entry["default_branch"] = strings.TrimSpace(spec[idx+1:])
			}
			repos = append(repos, entry)
		}
		body["repositories"] = repos
	}
	if inv.flags.Changed("member") {
		rawMembers := inv.flags.Strings("member")
		members := make([]map[string]any, 0, len(rawMembers))
		for _, spec := range rawMembers {
			spec = strings.TrimSpace(spec)
			if spec == "" || strings.EqualFold(spec, "none") {
				continue
			}
			id, role, ok := strings.Cut(spec, ":")
			entry := map[string]any{"agent_id": strings.TrimSpace(id)}
			if ok && strings.TrimSpace(role) != "" {
				entry["role"] = strings.TrimSpace(role)
			}
			members = append(members, entry)
		}
		body["members"] = members
	}
	return nil
}

func projectTaskWritePost(inv *invocation, _ string, body map[string]any) error {
	if p := inv.participant("assignee", "agent"); p != nil {
		body["assignee_kind"] = p["kind"]
		body["assignee_id"] = p["id"]
	}
	if p := inv.participant("reviewer", "agent"); p != nil {
		body["reviewer_kind"] = p["kind"]
		body["reviewer_id"] = p["id"]
	}
	if deps := inv.flags.Strings("depends-on"); len(deps) > 0 {
		body["depends_on"] = deps
	}
	return nil
}

func projectTaskUpdatePost(inv *invocation, _ string, body map[string]any) error {
	if inv.flags.Changed("parent") && strings.EqualFold(strings.TrimSpace(inv.flags.String("parent")), "none") {
		body["parent_task_id"] = ""
	}
	if inv.flags.Changed("assignee") {
		raw := strings.TrimSpace(inv.flags.String("assignee"))
		if raw == "" || strings.EqualFold(raw, "none") {
			body["assignee_kind"] = ""
			body["assignee_id"] = ""
		} else {
			k, id := parseTypedID(raw, "agent")
			body["assignee_kind"] = k
			body["assignee_id"] = id
		}
	}
	if inv.flags.Changed("reviewer") {
		raw := strings.TrimSpace(inv.flags.String("reviewer"))
		if raw == "" || strings.EqualFold(raw, "none") {
			body["reviewer_kind"] = ""
			body["reviewer_id"] = ""
		} else {
			k, id := parseTypedID(raw, "agent")
			body["reviewer_kind"] = k
			body["reviewer_id"] = id
		}
	}
	if inv.flags.Changed("depends-on") {
		raw := inv.flags.Strings("depends-on")
		deps := make([]string, 0, len(raw))
		for _, item := range raw {
			item = strings.TrimSpace(item)
			if item == "" || strings.EqualFold(item, "none") {
				continue
			}
			deps = append(deps, item)
		}
		body["depends_on"] = deps
	}
	if len(body) == 0 {
		return &cli.UsageError{Code: "cli.usage", Reason: "nothing_to_update"}
	}
	return nil
}
