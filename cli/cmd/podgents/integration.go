package main

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"

	"github.com/podgents/podgents/cli/internal/cli"
)

// Agent external integrations CLI commands: provider catalog, CRUD, connectivity test,
// WebSocket reconnect, proactive message delivery, and bound conversation threads.

func integrationBasePath(workspaceID, agentID string) string {
	return "/api/v1/workspaces/" + url.PathEscape(workspaceID) +
		"/agents/" + url.PathEscape(agentID) + "/integrations"
}

func runIntegrationCatalog(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodGet, "/api/v1/workspaces/"+url.PathEscape(ws)+"/integrations/catalog", nil, nil)
}

func runIntegrationList(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	agentID, err := inv.arg(0, "agent")
	if err != nil {
		return inv.out.Error(err)
	}
	raw, _, err := inv.call(http.MethodGet, integrationBasePath(ws, agentID), nil, nil)
	if err != nil {
		return inv.out.Error(err)
	}
	var env struct {
		Items []json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return inv.out.Error(&cli.LocalError{Err: err})
	}
	if env.Items == nil {
		env.Items = []json.RawMessage{}
	}
	if inv.out.Format == "json" {
		inv.out.List(env.Items, "", false)
		return cli.ExitOK
	}
	inv.printRecords(env.Items, []string{"id", "provider", "name", "enabled", "connection_mode", "status", "external_name", "thread_count", "updated_at"})
	return cli.ExitOK
}

func runIntegrationGet(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	agentID, err := inv.arg(0, "agent")
	if err != nil {
		return inv.out.Error(err)
	}
	integrationID, err := inv.arg(1, "integration-id")
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodGet, integrationBasePath(ws, agentID)+"/"+url.PathEscape(integrationID), nil, nil)
}

func runIntegrationCreate(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	agentID, err := inv.arg(0, "agent")
	if err != nil {
		return inv.out.Error(err)
	}
	body, err := buildIntegrationBody(inv, true)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodPost, integrationBasePath(ws, agentID), nil, body)
}

func runIntegrationUpdate(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	agentID, err := inv.arg(0, "agent")
	if err != nil {
		return inv.out.Error(err)
	}
	integrationID, err := inv.arg(1, "integration-id")
	if err != nil {
		return inv.out.Error(err)
	}
	body, err := buildIntegrationBody(inv, false)
	if err != nil {
		return inv.out.Error(err)
	}
	if len(body) == 0 {
		return inv.out.Error(&cli.UsageError{
			Code:    "cli.usage",
			Reason:  "missing_flag",
			Details: map[string]any{"detail": "at least one update flag or --file is required"},
		})
	}
	return inv.record(http.MethodPatch, integrationBasePath(ws, agentID)+"/"+url.PathEscape(integrationID), nil, body)
}

func runIntegrationDelete(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	agentID, err := inv.arg(0, "agent")
	if err != nil {
		return inv.out.Error(err)
	}
	integrationID, err := inv.arg(1, "integration-id")
	if err != nil {
		return inv.out.Error(err)
	}
	if err := inv.requireYes("integration delete"); err != nil {
		return inv.out.Error(err)
	}
	if _, _, err := inv.call(http.MethodDelete, integrationBasePath(ws, agentID)+"/"+url.PathEscape(integrationID), nil, nil); err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(nil)
}

func runIntegrationTest(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	agentID, err := inv.arg(0, "agent")
	if err != nil {
		return inv.out.Error(err)
	}
	integrationID, err := inv.arg(1, "integration-id")
	if err != nil {
		return inv.out.Error(err)
	}
	body := map[string]any{}
	if v := strings.TrimSpace(inv.flags.String("receive-id-type")); v != "" {
		body["receive_id_type"] = v
	}
	if v := strings.TrimSpace(inv.flags.String("receive-id")); v != "" {
		body["receive_id"] = v
	}
	if v := strings.TrimSpace(inv.flags.String("text")); v != "" {
		body["text"] = v
	}
	return inv.record(http.MethodPost, integrationBasePath(ws, agentID)+"/"+url.PathEscape(integrationID)+"/test", nil, body)
}

func runIntegrationReconnect(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	agentID, err := inv.arg(0, "agent")
	if err != nil {
		return inv.out.Error(err)
	}
	integrationID, err := inv.arg(1, "integration-id")
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodPost, integrationBasePath(ws, agentID)+"/"+url.PathEscape(integrationID)+"/reconnect", nil, nil)
}

func runIntegrationSend(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	agentID, err := inv.arg(0, "agent")
	if err != nil {
		return inv.out.Error(err)
	}
	integrationID, err := inv.arg(1, "integration-id")
	if err != nil {
		return inv.out.Error(err)
	}
	text, err := inv.readInlineOrFile("text", "text-file", "message text", true)
	if err != nil {
		return inv.out.Error(err)
	}
	body := map[string]any{
		"text": strings.TrimSpace(text),
	}
	if v := strings.TrimSpace(inv.flags.String("receive-id-type")); v != "" {
		body["receive_id_type"] = v
	}
	if v := strings.TrimSpace(inv.flags.String("receive-id")); v != "" {
		body["receive_id"] = v
	}
	if v := strings.TrimSpace(inv.flags.String("format")); v != "" {
		body["format"] = v
	}
	if v := strings.TrimSpace(inv.flags.String("title")); v != "" {
		body["title"] = v
	}
	if v := strings.TrimSpace(inv.flags.String("link")); v != "" {
		body["link"] = v
	}
	return inv.record(http.MethodPost, integrationBasePath(ws, agentID)+"/"+url.PathEscape(integrationID)+"/send", nil, body)
}

func runIntegrationThreads(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	agentID, err := inv.arg(0, "agent")
	if err != nil {
		return inv.out.Error(err)
	}
	integrationID, err := inv.arg(1, "integration-id")
	if err != nil {
		return inv.out.Error(err)
	}
	raw, _, err := inv.call(http.MethodGet, integrationBasePath(ws, agentID)+"/"+url.PathEscape(integrationID)+"/threads", nil, nil)
	if err != nil {
		return inv.out.Error(err)
	}
	var env struct {
		Items []json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return inv.out.Error(&cli.LocalError{Err: err})
	}
	if env.Items == nil {
		env.Items = []json.RawMessage{}
	}
	if inv.out.Format == "json" {
		inv.out.List(env.Items, "", false)
		return cli.ExitOK
	}
	inv.printRecords(env.Items, []string{"id", "chat_type", "chat_name", "external_chat_id", "topic_id", "topic_title", "active", "last_activity_at"})
	return cli.ExitOK
}

func runIntegrationUnbindThread(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	agentID, err := inv.arg(0, "agent")
	if err != nil {
		return inv.out.Error(err)
	}
	integrationID, err := inv.arg(1, "integration-id")
	if err != nil {
		return inv.out.Error(err)
	}
	threadID, err := inv.arg(2, "thread-id")
	if err != nil {
		return inv.out.Error(err)
	}
	if _, _, err := inv.call(http.MethodDelete, integrationBasePath(ws, agentID)+"/"+url.PathEscape(integrationID)+"/threads/"+url.PathEscape(threadID), nil, nil); err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(nil)
}

func buildIntegrationBody(inv *invocation, create bool) (map[string]any, error) {
	if inv.flags.Changed("file") {
		return readJSONObjectFlag(inv, "file", "integration JSON")
	}
	if inv.flags.Bool("enable") && inv.flags.Bool("disable") {
		return nil, &cli.UsageError{
			Code:    "cli.usage",
			Reason:  "flag_conflict",
			Details: map[string]any{"flags": []string{"--enable", "--disable"}},
		}
	}
	body := map[string]any{}
	if create {
		provider := strings.TrimSpace(inv.flags.String("provider"))
		if provider == "" {
			return nil, &cli.UsageError{
				Code:    "cli.usage",
				Reason:  "missing_flag",
				Details: map[string]any{"flag": "--provider"},
			}
		}
		body["provider"] = provider
	}
	if inv.flags.Changed("name") {
		body["name"] = strings.TrimSpace(inv.flags.String("name"))
	}
	if inv.flags.Changed("mode") {
		body["connection_mode"] = strings.TrimSpace(inv.flags.String("mode"))
	}
	if inv.flags.Changed("delegated-by") {
		body["delegated_by"] = strings.TrimSpace(inv.flags.String("delegated-by"))
	}
	if inv.flags.Bool("enable") {
		body["enabled"] = true
	} else if inv.flags.Bool("disable") {
		body["enabled"] = false
	}
	if inv.flags.Bool("skip-verify") {
		body["skip_verify"] = true
	}
	if inv.flags.Changed("config-file") {
		cfg, err := readJSONObjectFlag(inv, "config-file", "integration config JSON")
		if err != nil {
			return nil, err
		}
		body["config"] = cfg
	}
	if inv.flags.Changed("secrets-file") {
		sec, err := readStringMapFlag(inv, "secrets-file", "integration secrets JSON")
		if err != nil {
			return nil, err
		}
		body["secrets"] = sec
		if !create {
			body["secret_operation"] = "set"
		}
	}
	if !create && inv.flags.Changed("clear-secrets") {
		keys := splitList(inv.flags.String("clear-secrets"))
		if len(keys) > 0 {
			body["clear_secrets"] = keys
		}
	}
	return body, nil
}

func readStringMapFlag(inv *invocation, flagName, label string) (map[string]string, error) {
	rawIn, err := inv.readInput(flagName, label)
	if err != nil {
		return nil, err
	}
	var out map[string]string
	if err := json.Unmarshal([]byte(rawIn), &out); err != nil {
		return nil, &cli.UsageError{
			Code:    "cli.usage",
			Reason:  "invalid_json",
			Details: map[string]any{"flag": "--" + flagName},
		}
	}
	return out, nil
}
