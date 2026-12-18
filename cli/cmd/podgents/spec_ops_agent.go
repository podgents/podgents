package main

import (
	"encoding/json"
	"net/http"
	"net/url"

	"github.com/podgents/podgents/cli/internal/cli"
	v1 "github.com/podgents/podgents/contracts/go/v1"
)

func integrationCommands() []command {
	const base = "/api/v1/workspaces/{ws}/agents/{0}/integrations"
	return []command{
		cmdGet("integration catalog", "list available and planned agent integration providers", v1.PermTopicMessage, "/api/v1/workspaces/{ws}/integrations/catalog", ""),
		cmdList("integration list", "list external integrations configured on an agent", v1.PermTopicMessage, base, true,
			"id provider name enabled connection_mode status external_name thread_count updated_at", "agent").singleShot(false),
		cmdGet("integration get", "show one external integration on an agent", v1.PermTopicMessage, base+"/{1}", "agent integration-id"),
		cmdAct("integration create", "create an external integration on an agent", v1.PermAgentManageAny, http.MethodPost, base, "agent",
			pFlag(fStr("file", "JSON payload file (- for stdin)")), bStr("provider", "", "provider id (e.g. feishu)"),
			bStrCh("name", "", "integration display name"), bStrCh("mode", "connection_mode", "connection mode: websocket or webhook"),
			bFileJSON("config-file", "config", "provider config JSON file (- for stdin)", "integration config JSON", false, true),
			bFileStrMap("secrets-file", "secrets", "write-only provider secrets JSON file (- for stdin)", "integration secrets JSON", true),
			bStrCh("delegated-by", "", "delegated workspace user id for fallback identity"),
			bToggle("enable", "disable", "enabled", "enable immediately (default)", "create disabled"),
			bBoolTrue("skip-verify", "", "skip initial remote bot credential check")).
			scope("secrets").secret().fileBody("file", "integration JSON", false, "").reqFlags("provider"),
		cmdAct("integration update", "update an external integration on an agent", v1.PermAgentManageAny, http.MethodPatch, base+"/{1}", "agent integration-id",
			pFlag(fStr("file", "JSON payload file (- for stdin)")), bStrCh("name", "", "integration display name"),
			bStrCh("mode", "connection_mode", "connection mode: websocket or webhook"),
			bFileJSON("config-file", "config", "provider config JSON file (- for stdin)", "integration config JSON", false, true),
			bFileStrMap("secrets-file", "secrets", "write-only provider secrets JSON file (- for stdin)", "integration secrets JSON", true),
			pFlag(fStr("clear-secrets", "comma list of secret keys to clear")),
			bStrCh("delegated-by", "", "delegated workspace user id"),
			bToggle("enable", "disable", "enabled", "enable the integration", "disable the integration"),
			bBoolTrue("skip-verify", "", "skip remote credential verification")).
			scope("secrets").secret().fileBody("file", "integration JSON", false, "").
			postBody(func(inv *invocation, _ string, body map[string]any) error {
				applySecretClearFlags(inv, body)
				if len(body) == 0 {
					return usageErr("missing_flag", map[string]any{"detail": "at least one update flag or --file is required"})
				}
				return nil
			}),
		cmdDel("integration delete", "delete an external integration from an agent", v1.PermAgentManageAny, base+"/{1}", "agent integration-id"),
		cmdAct("integration test", "test an integration's credentials and optionally send a probe message", v1.PermAgentManageAny, http.MethodPost, base+"/{1}/test", "agent integration-id",
			bStr("receive-id-type", "", "optional target id type: chat_id or open_id"), bStr("receive-id", "", "optional target chat_id or open_id"),
			bStr("text", "", "optional test message text")).emptyBody(),
		cmdAct("integration reconnect", "trigger an immediate reconnect for a long-connection integration", v1.PermAgentManageAny, http.MethodPost, base+"/{1}/reconnect", "agent integration-id"),
		cmdAct("integration send", "send a proactive message through an agent integration (use agent=self during runs)", v1.PermTopicMessage, http.MethodPost, base+"/{1}/send", "agent integration-id",
			bStr("receive-id-type", "", "target id type: chat_id or open_id"), bStr("receive-id", "", "target chat_id or open_id (defaults to latest active thread)"),
			bStr("format", "", "card or text"), bStr("title", "", "optional card header title"),
			bInlineFile("text", "text-file", "text", "inline message markdown or text", "file containing message text (- for stdin)", "message text", true, false, true),
			bStr("link", "", "optional action button URL")),
		cmdList("integration threads", "list external chats and threads bound to an agent integration", v1.PermTopicMessage, base+"/{1}/threads", true,
			"id chat_type chat_name external_chat_id topic_id topic_title active last_activity_at", "agent integration-id").singleShot(false),
		cmdAct("integration unbind-thread", "unbind an external thread from its PodGents topic", v1.PermAgentManageAny, http.MethodDelete, base+"/{1}/threads/{2}", "agent integration-id thread-id").out("none").nilRecord(),
	}
}

func opsAgentCommands() []command {
	const base = "/api/v1/workspaces/{ws}/ops"
	return []command{
		cmdGet("ops overview", "show autonomous ops overview and on-duty agents", v1.PermInfraRead, base+"/overview", ""),
		cmdList("ops assignment list", "list responsible-agent assignments", v1.PermInfraRead, base+"/assignments", false,
			"id object_kind object_name agent_name autonomy_mode cooldown_seconds updated_at", "",
			qStr("object-kind", "", "filter by object kind: machine, cluster, environment, app or project"),
			qStr("object-id", "", "filter by object id"), qStr("agent", "agent_id", "filter by agent id")),
		cmdAct("ops assignment set", "assign or update a responsible agent for an object (interactive session only)", "", http.MethodPut, base+"/assignments", "",
			pFlag(fStr("file", "JSON payload file (- for stdin)")), pFlag(fStr("object-kind", "machine, cluster, environment, app or project")),
			pFlag(fStr("object-id", "target object id")), pFlag(fStr("agent", "responsible agent id")),
			bStrCh("autonomy", "autonomy_mode", "auto or observe"), bCSV("severities", "alert_severities", "comma list: critical,warning,info", true),
			bIntCh("cooldown", "cooldown_seconds", "cooldown seconds between autonomous incidents"),
			bToggle("notify", "no-notify", "notify_on_action", "notify on autonomous actions", "do not notify on standalone autonomous actions"),
			bStrRawCh("note", "", "runbook or guardrail note")).
			fileBody("file", "ops assignment JSON", false, "").initBody(initOpsAssignmentBody),
		cmdDel("ops assignment delete", "remove a responsible-agent assignment (interactive session only)", "", base+"/assignments/{0}/{1}", "object-kind object-id"),
		cmdGet("ops object get", "show effective responsible agent, incidents and actions for an object", v1.PermInfraRead, base+"/objects/{0}/{1}", "object-kind object-id"),
		cmdAct("ops patrol", "trigger an on-demand patrol on an object (interactive session only)", "", http.MethodPost, base+"/objects/{0}/{1}/patrol", "object-kind object-id",
			bStr("note", "", "focus note for the patrol")).emptyBody(),
		cmdAct("ops dispatch", "dispatch an alert event to its responsible agent (interactive session only)", "", http.MethodPost, base+"/alerts/{0}/dispatch", "event-id"),
		cmdList("ops incident list", "list autonomous ops incidents", v1.PermInfraRead, base+"/incidents", false,
			"id trigger_kind object_kind object_name agent_name state actions_count started_at", "",
			qStr("object-kind", "", "filter by object kind"), qStr("object-id", "", "filter by object id"),
			qStr("agent", "agent_id", "filter by agent id"), qStr("event", "alert_event_id", "filter by alert event id"),
			qStr("state", "", "filter by incident state"), qIntPos("limit", "", "max incidents to return")),
		cmdGet("ops incident get", "show one autonomous ops incident with recorded actions", v1.PermInfraRead, base+"/incidents/{0}", "incident-id"),
		cmdList("ops action list", "list audited autonomous agent platform actions", v1.PermInfraRead, base+"/actions", false,
			"id agent_name permission_point http_method auth_mode outcome status_code created_at", "",
			qStr("agent", "agent_id", "filter by agent id"), qStr("object-kind", "", "filter by object kind"),
			qStr("object-id", "", "filter by object id"), qStr("incident", "incident_id", "filter by incident id"),
			qStr("auth-mode", "", "pregranted or elevated"), qStr("outcome", "", "succeeded, failed, denied or awaiting_approval"),
			qIntPos("limit", "", "max actions to return")),
	}
}

func initOpsAssignmentBody(inv *invocation, ws string) (map[string]any, error) {
	objectKind, err := inv.requireFlag("object-kind", "--object-kind")
	if err != nil {
		return nil, err
	}
	objectID, err := inv.requireFlag("object-id", "--object-id")
	if err != nil {
		return nil, err
	}
	agentID, err := inv.requireFlag("agent", "--agent")
	if err != nil {
		return nil, err
	}
	raw, _, err := inv.call(http.MethodGet, "/api/v1/workspaces/"+url.PathEscape(ws)+"/ops/assignments",
		url.Values{"object_kind": {objectKind}, "object_id": {objectID}}, nil)
	if err != nil {
		return nil, err
	}
	var items []map[string]any
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, &cli.LocalError{Err: err}
	}
	body := map[string]any{"object_kind": objectKind, "object_id": objectID, "agent_id": agentID}
	if len(items) > 0 {
		copyMapKeys(body, items[0], "autonomy_mode", "alert_severities", "cooldown_seconds", "notify_on_action", "note")
	}
	return body, nil
}
