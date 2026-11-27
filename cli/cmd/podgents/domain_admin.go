package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/podgents/podgents/cli/internal/cli"
	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// This file is the shared execution layer for domain commands: identity/workspace/member/invitation/connection/field/skill/Agent/work-group/project.
// The collaboration domain (topics/messages/runs/approvals/files/events) lives in domain_collab.go in the same directory.
//
// Design constraints:
//   - Every command binds to an existing domain endpoint; no generic HTTP passthrough.
//   - The CLI does no authorization inference; permissions/visibility/validation are decided by the control plane.
//   - `--output json` returns server object fields as-is (no renaming, no trimming); tables show only a summary.
//   - Lists always use `{items,next_cursor,truncated}`; pagination uses server cursors/response headers, never faking a full set.

// ---------- Requests and output ----------

func (inv *invocation) client() *cli.Client {
	client := cli.NewClient(inv.endpoint.URL, inv.endpoint.Token)
	// One-shot elevation: an approved retry carries --operation-id, matching the server's target+digest binding.
	client.OperationID = strings.TrimSpace(inv.flags.String("operation-id"))
	return client
}

// requestKey returns the idempotency key for this write: explicit --idempotency-key wins, otherwise one is generated.
func (inv *invocation) requestKey() string {
	if key := strings.TrimSpace(inv.flags.String("idempotency-key")); key != "" {
		return key
	}
	return cli.NewIdempotencyKey()
}

// call performs one non-streaming request and returns the raw JSON and response headers.
func (inv *invocation) call(method, path string, query url.Values, body any) (json.RawMessage, cli.Response, error) {
	ctx, cancel := context.WithTimeout(context.Background(), inv.timeout())
	defer cancel()
	return inv.callWith(ctx, method, path, query, body)
}

func (inv *invocation) callWith(ctx context.Context, method, path string, query url.Values, body any) (json.RawMessage, cli.Response, error) {
	request := cli.Request{Method: method, Path: path, Query: query, Body: body}
	if method != http.MethodGet {
		request.IdempotencyKey = inv.requestKey()
	}
	request.IfMatch = inv.ifMatch
	if inv.flags != nil {
		if version := inv.flags.Int("if-version"); version != 0 {
			request.IfMatch = version
		}
	}
	var raw json.RawMessage
	response, err := inv.client().Do(ctx, request, &raw)
	return raw, response, err
}

// ws returns the current workspace ID (requires login and a resolved workspace).
func (inv *invocation) ws() (string, error) {
	if err := inv.requireEndpoint(); err != nil {
		return "", err
	}
	return inv.resolveWorkspace()
}

// arg reads the positional argument at index (arguments after the command path).
func (inv *invocation) arg(index int, name string) (string, error) {
	if index < len(inv.args) {
		if value := strings.TrimSpace(inv.args[index]); value != "" {
			return value, nil
		}
	}
	return "", &cli.UsageError{Code: "cli.usage", Reason: "missing_argument",
		Details: map[string]any{"argument": name}}
}

// requireYes requires --yes for destructive commands; no request is sent without it.
func (inv *invocation) requireYes(command string) error {
	if inv.flags.Bool("yes") {
		return nil
	}
	return &cli.UsageError{Code: "cli.confirmation_required", Reason: "confirmation_required",
		Details: map[string]any{"command": command, "flag": "--yes"}}
}

// requireNameConfirm requires --confirm-name to match the target resource name (the server validates again).
func (inv *invocation) requireNameConfirm(command, expected string) error {
	provided := strings.TrimSpace(inv.flags.String("confirm-name"))
	if provided == "" {
		return &cli.UsageError{Code: "cli.confirmation_required", Reason: "confirmation_required",
			Details: map[string]any{"command": command, "flag": "--confirm-name"}}
	}
	if provided != expected {
		return &cli.UsageError{Code: "cli.usage", Reason: "confirm_name_mismatch",
			Details: map[string]any{"command": command, "flag": "--confirm-name"}}
	}
	return nil
}

// readInput reads the command's text input; `-` means stdin.
func (inv *invocation) readInput(flagName, label string) (string, error) {
	path := strings.TrimSpace(inv.flags.String(flagName))
	if path == "" {
		return "", &cli.UsageError{Code: "cli.usage", Reason: "missing_flag",
			Details: map[string]any{"flag": "--" + flagName, "field": label}}
	}
	if path == "-" {
		data, err := io.ReadAll(inv.stdin)
		if err != nil {
			return "", &cli.LocalError{Err: err}
		}
		return string(data), nil
	}
	data, err := readLocalFile(path)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// optionalSecret reads an optional secret: empty string when no secret source is given, otherwise reads via that source.
func (inv *invocation) optionalSecret(label string) (string, error) {
	if inv.secretSources().Count() == 0 {
		return "", nil
	}
	return inv.readSecret(label, label)
}

// keyValuePairs parses repeatable `k=v` arguments.
func (inv *invocation) keyValuePairs(flagName string) (map[string]string, error) {
	values := inv.flags.Strings(flagName)
	if len(values) == 0 {
		return nil, nil
	}
	out := make(map[string]string, len(values))
	for _, pair := range values {
		key, value, ok := strings.Cut(pair, "=")
		key = strings.TrimSpace(key)
		if !ok || key == "" {
			return nil, &cli.UsageError{Code: "cli.usage", Reason: "invalid_value",
				Details: map[string]any{"flag": "--" + flagName, "reason": "expected_key_value"}}
		}
		out[key] = value
	}
	return out, nil
}

// fieldValues converts `--field key=value` into extended-field writes.
//
// The server keys field values by definition ID, not by key, so keys are resolved to IDs:
// look up resource_kind + key in the workspace field definitions; a raw ID is passed through.
// Unknown keys fail with a usage error before the request is sent.
// Values that are valid JSON are interpreted as JSON (number/bool/array); otherwise they are written as strings.
func (inv *invocation) fieldValues(workspaceID, resourceKind string) (map[string]json.RawMessage, error) {
	pairs, err := inv.keyValuePairs("field")
	if err != nil || len(pairs) == 0 {
		return nil, err
	}
	definitions := map[string]string{}
	loaded := false
	out := make(map[string]json.RawMessage, len(pairs))
	for key, value := range pairs {
		fieldID := key
		if !isUUID(key) {
			if !loaded {
				raw, _, err := inv.call(http.MethodGet,
					"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/fields", nil, nil)
				if err != nil {
					return nil, err
				}
				var items []struct {
					ID           string `json:"id"`
					ResourceKind string `json:"resource_kind"`
					Key          string `json:"key"`
				}
				if err := json.Unmarshal(raw, &items); err != nil {
					return nil, &cli.LocalError{Err: err}
				}
				for _, item := range items {
					if item.ResourceKind == resourceKind {
						definitions[item.Key] = item.ID
					}
				}
				loaded = true
			}
			resolved, ok := definitions[key]
			if !ok {
				return nil, &cli.UsageError{Code: "cli.usage", Reason: "unknown_field",
					Details: map[string]any{"field": key, "resource_kind": resourceKind}}
			}
			fieldID = resolved
		}
		if json.Valid([]byte(value)) {
			out[fieldID] = json.RawMessage(value)
			continue
		}
		encoded, _ := json.Marshal(value)
		out[fieldID] = json.RawMessage(encoded)
	}
	return out, nil
}

// isUUID reports whether the string is already a UUID (for passing field IDs through directly).
func isUUID(value string) bool {
	if len(value) != 36 {
		return false
	}
	for index, char := range value {
		switch index {
		case 8, 13, 18, 23:
			if char != '-' {
				return false
			}
		default:
			if !((char >= '0' && char <= '9') || (char >= 'a' && char <= 'f') || (char >= 'A' && char <= 'F')) {
				return false
			}
		}
	}
	return true
}

// participants converts `user:<id>` / `agent:<id>` into participant writes; a bare id is treated as a user.
func (inv *invocation) participants(flagName string) []map[string]any {
	values := inv.flags.Strings(flagName)
	out := make([]map[string]any, 0, len(values))
	for _, value := range values {
		kind, id, ok := strings.Cut(strings.TrimSpace(value), ":")
		if !ok {
			out = append(out, map[string]any{"kind": "user", "id": value})
			continue
		}
		out = append(out, map[string]any{"kind": kind, "id": id})
	}
	return out
}

// participant parses a single participant (owner).
func (inv *invocation) participant(flagName, defaultKind string) map[string]any {
	value := strings.TrimSpace(inv.flags.String(flagName))
	if value == "" {
		return nil
	}
	kind, id, ok := strings.Cut(value, ":")
	if !ok {
		return map[string]any{"kind": defaultKind, "id": value}
	}
	return map[string]any{"kind": kind, "id": id}
}

// mentions parses @ targets; accepts a bare id or a `user:`/`agent:` prefix.
func (inv *invocation) mentions(flagName string) []string {
	values := inv.flags.Strings(flagName)
	out := make([]string, 0, len(values))
	for _, value := range values {
		if _, id, ok := strings.Cut(strings.TrimSpace(value), ":"); ok {
			out = append(out, id)
			continue
		}
		out = append(out, strings.TrimSpace(value))
	}
	return out
}

// outputRecord prints a single resource: JSON returns the server object as-is, the table prints a top-level summary.
func (inv *invocation) outputRecord(raw json.RawMessage) int {
	if len(raw) == 0 {
		if inv.out.Format == "json" {
			inv.out.JSON(map[string]any{"ok": true})
			return cli.ExitOK
		}
		inv.out.TextLine("已完成。")
		return cli.ExitOK
	}
	if inv.out.Format == "json" {
		inv.out.JSON(raw)
		return cli.ExitOK
	}
	var record map[string]any
	if err := json.Unmarshal(raw, &record); err != nil {
		inv.out.TextLine("%s", string(raw))
		return cli.ExitOK
	}
	keys := make([]string, 0, len(record))
	for key, value := range record {
		if value == nil {
			continue
		}
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		inv.out.TextLine("%-24s %s", key+":", renderValue(record[key]))
	}
	return cli.ExitOK
}

// printRecords prints a human-readable table: header plus one row per item; missing columns show `-`.
func (inv *invocation) printRecords(items []json.RawMessage, columns []string) {
	if len(items) == 0 {
		inv.out.TextLine("没有记录。")
		return
	}
	inv.out.TextLine("%s", strings.Join(columns, "\t"))
	for _, item := range items {
		var record map[string]any
		if err := json.Unmarshal(item, &record); err != nil {
			inv.out.TextLine("%s", string(item))
			continue
		}
		values := make([]string, 0, len(columns))
		for _, column := range columns {
			value, ok := record[column]
			if !ok || value == nil {
				values = append(values, "-")
				continue
			}
			values = append(values, renderValue(value))
		}
		inv.out.TextLine("%s", strings.Join(values, "\t"))
	}
}

// renderValue flattens a JSON value to one human-readable line; objects/arrays keep their JSON form without trimming fields.
func renderValue(value any) string {
	switch typed := value.(type) {
	case nil:
		return "-"
	case string:
		if typed == "" {
			return "-"
		}
		return typed
	case bool:
		if typed {
			return "true"
		}
		return "false"
	case float64:
		if typed == float64(int64(typed)) {
			return strconv.FormatInt(int64(typed), 10)
		}
		return strconv.FormatFloat(typed, 'f', -1, 64)
	case []any:
		parts := make([]string, 0, len(typed))
		for _, item := range typed {
			if scalar, ok := item.(string); ok {
				parts = append(parts, scalar)
				continue
			}
			parts = append(parts, compactJSON(item))
		}
		if len(parts) == 0 {
			return "-"
		}
		return strings.Join(parts, ",")
	default:
		return compactJSON(typed)
	}
}

func compactJSON(value any) string {
	encoded, err := json.Marshal(value)
	if err != nil {
		return "-"
	}
	text := string(encoded)
	if len(text) > 120 {
		return text[:117] + "..."
	}
	return text
}

// outputList prints a list: JSON uses `{items,next_cursor,truncated}`, the table shows a summary.
func (inv *invocation) outputList(items []json.RawMessage, next string, truncated bool, columns []string) int {
	if inv.out.Format == "json" {
		inv.out.List(items, next, truncated)
		return inv.out.Truncated(truncated && inv.flags.Bool("fail-on-truncated"))
	}
	inv.printRecords(items, columns)
	if truncated {
		if next != "" {
			inv.out.TextLine("已截断：还有更多结果，用 --cursor %s 或 --all 继续。", next)
		} else {
			inv.out.TextLine("已截断：还有更多结果。")
		}
	}
	return inv.out.Truncated(truncated && inv.flags.Bool("fail-on-truncated"))
}

// listSpec describes a single list read.
type listSpec struct {
	path string
	// envelope means the response is `{items:[...]}`; otherwise it is a bare array.
	envelope bool
	columns  []string
	// localFilter filters the fetched set locally (must be documented when the server has no matching query parameter).
	localFilter func(item json.RawMessage) bool
}

func (inv *invocation) pageQuery(base url.Values) url.Values {
	query := url.Values{}
	for key, values := range base {
		query[key] = values
	}
	return query
}

// fetchList reads one page.
func (inv *invocation) fetchList(spec listSpec, query url.Values) ([]json.RawMessage, string, bool, error) {
	raw, response, err := inv.call(http.MethodGet, spec.path, query, nil)
	if err != nil {
		return nil, "", false, err
	}
	if spec.envelope {
		var payload struct {
			Items      []json.RawMessage `json:"items"`
			NextCursor string            `json:"next_cursor"`
			HasMore    *bool             `json:"has_more"`
		}
		if err := json.Unmarshal(raw, &payload); err != nil {
			return nil, "", false, &cli.LocalError{Err: err}
		}
		hasMore := headerHasMore(response.Header)
		if payload.HasMore != nil {
			hasMore = *payload.HasMore
		}
		return payload.Items, payload.NextCursor, hasMore, nil
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, "", false, &cli.LocalError{Err: err}
	}
	return items, response.Header.Get("X-PodGents-Next-Cursor"), headerHasMore(response.Header), nil
}

func headerHasMore(header http.Header) bool {
	return strings.EqualFold(strings.TrimSpace(header.Get("X-PodGents-Has-More")), "true")
}

// runList reads a list: by default one read (the server returns the full set without explicit paging);
// `--all` pages until the end or `--max-items`, marking truncation explicitly with `truncated` + `next_cursor`.
func (inv *invocation) runList(spec listSpec, base url.Values) int {
	all := inv.flags.Bool("all")
	limit := inv.flags.Int("limit")
	maxItems := inv.flags.Int("max-items")
	if maxItems <= 0 {
		maxItems = 5000
	}
	if limit == 0 && all {
		limit = 200
	}
	cursor := strings.TrimSpace(inv.flags.String("cursor"))
	items := make([]json.RawMessage, 0, 16)
	truncated := false
	for {
		query := inv.pageQuery(base)
		if limit > 0 {
			query.Set("limit", strconv.Itoa(limit))
		}
		if cursor != "" {
			query.Set("cursor", cursor)
		}
		page, next, hasMore, err := inv.fetchList(spec, query)
		if err != nil {
			return inv.out.Error(err)
		}
		items = append(items, page...)
		if !all {
			cursor, truncated = next, hasMore
			break
		}
		if next == "" {
			cursor, truncated = "", false
			break
		}
		if !hasMore {
			// Stats drill-downs (stats runs/releases) provide next_cursor only in the body, with no paging headers;
			// a continuation position means there is more, so --all must not end early because of it.
			hasMore = true
		}
		if len(items) >= maxItems {
			// Safety cap reached: stop requesting but still report the continuation position (no silent truncation).
			cursor, truncated = next, true
			break
		}
		cursor = next
	}
	if spec.localFilter != nil {
		filtered := make([]json.RawMessage, 0, len(items))
		for _, item := range items {
			if spec.localFilter(item) {
				filtered = append(filtered, item)
			}
		}
		items = filtered
	}
	return inv.outputList(items, cursor, truncated, spec.columns)
}

// currentRecord reads a single resource for read-then-merge whole-replacement updates (PUT).
func (inv *invocation) currentRecord(path string) (map[string]any, error) {
	raw, _, err := inv.call(http.MethodGet, path, nil, nil)
	if err != nil {
		return nil, err
	}
	var record map[string]any
	if err := json.Unmarshal(raw, &record); err != nil {
		return nil, &cli.LocalError{Err: err}
	}
	return record, nil
}

// stringSlice extracts a string array from a read record (e.g. an Agent's skill IDs).
func stringSlice(record map[string]any, key, itemKey string) []string {
	values, _ := record[key].([]any)
	out := make([]string, 0, len(values))
	for _, value := range values {
		switch typed := value.(type) {
		case string:
			out = append(out, typed)
		case map[string]any:
			if id, ok := typed[itemKey].(string); ok {
				out = append(out, id)
			}
		}
	}
	return out
}

// followLatestSkillIDs extracts skill IDs with follow_latest=true that remain in allowed.
func followLatestSkillIDs(record map[string]any, allowed []string) []string {
	allowedSet := make(map[string]bool, len(allowed))
	for _, id := range allowed {
		allowedSet[id] = true
	}
	values, _ := record["skills"].([]any)
	out := make([]string, 0, len(values))
	for _, value := range values {
		item, ok := value.(map[string]any)
		if !ok {
			continue
		}
		follow, _ := item["follow_latest"].(bool)
		if !follow {
			continue
		}
		if id, ok := item["id"].(string); ok && allowedSet[id] {
			out = append(out, id)
		}
	}
	return out
}

// splitList parses a comma-separated argument; `none` means an explicit empty set.
func splitList(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.EqualFold(raw, "none") {
		return []string{}
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

// ---------- Workspace ----------

func runWorkspaceGet(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	raw, _, err := inv.call(http.MethodGet, "/api/v1/workspaces/"+url.PathEscape(workspaceID), nil, nil)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runWorkspaceCreate(inv *invocation) int {
	// Creating a workspace needs no existing workspace: only the control-plane URL and credentials.
	if err := inv.requireEndpoint(); err != nil {
		return inv.out.Error(err)
	}
	name := strings.TrimSpace(inv.flags.String("name"))
	if name == "" {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "missing_flag",
			Details: map[string]any{"flag": "--name"}})
	}
	raw, _, err := inv.call(http.MethodPost, "/api/v1/workspaces", nil, map[string]any{"name": name})
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runWorkspaceUpdate(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	body := map[string]any{}
	if inv.flags.Changed("name") {
		body["name"] = strings.TrimSpace(inv.flags.String("name"))
	}
	if inv.flags.Changed("log-retention-days") {
		days := inv.flags.Int("log-retention-days")
		if days < 1 || days > 90 {
			return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "invalid_value",
				Details: map[string]any{"flag": "--log-retention-days", "min": 1, "max": 90}})
		}
		settings := map[string]any{}
		if currentRaw, _, getErr := inv.call(http.MethodGet, "/api/v1/workspaces/"+url.PathEscape(workspaceID), nil, nil); getErr == nil {
			var ws struct {
				Settings map[string]any `json:"settings"`
			}
			if json.Unmarshal(currentRaw, &ws) == nil && ws.Settings != nil {
				for k, v := range ws.Settings {
					settings[k] = v
				}
			}
		}
		settings["log_retention_days"] = days
		body["settings"] = settings
	}
	if len(body) == 0 {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "nothing_to_update"})
	}
	raw, _, err := inv.call(http.MethodPatch, "/api/v1/workspaces/"+url.PathEscape(workspaceID), nil, body)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runWorkspaceDeletionImpact(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	raw, _, err := inv.call(http.MethodGet,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/deletion-impact", nil, nil)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runWorkspaceDelete(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	if err := inv.requireYes("workspace delete"); err != nil {
		return inv.out.Error(err)
	}
	confirm := strings.TrimSpace(inv.flags.String("confirm-name"))
	if confirm == "" {
		return inv.out.Error(&cli.UsageError{Code: "cli.confirmation_required", Reason: "confirmation_required",
			Details: map[string]any{"command": "workspace delete", "flag": "--confirm-name"}})
	}
	raw, _, err := inv.call(http.MethodDelete, "/api/v1/workspaces/"+url.PathEscape(workspaceID), nil,
		map[string]any{"confirm_name": confirm})
	if err != nil {
		return inv.out.Error(err)
	}
	if len(raw) == 0 {
		return inv.outputRecord(nil)
	}
	return inv.outputRecord(raw)
}

func runWorkspaceDeletion(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	raw, _, err := inv.call(http.MethodGet,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/deletion", nil, nil)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runWorkspaceLeave(inv *invocation) int {
	workspaceID, err := inv.ws()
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
	if _, _, err := inv.call(http.MethodDelete,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/members/"+url.PathEscape(session.User.ID),
		nil, nil); err != nil {
		return inv.out.Error(err)
	}
	if inv.out.Format == "json" {
		inv.out.JSON(map[string]any{"left": true, "workspace_id": workspaceID})
		return cli.ExitOK
	}
	inv.out.TextLine("已退出空间 %s。", workspaceID)
	return cli.ExitOK
}

// ---------- Members and invitations ----------

func runMemberList(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.runList(listSpec{
		path:    "/api/v1/workspaces/" + url.PathEscape(workspaceID) + "/members",
		columns: []string{"user_id", "display_name", "email", "role", "role_name", "role_id", "app_ids", "version"},
	}, nil)
}

func runMemberUpdate(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	userID, err := inv.arg(0, "user-id")
	if err != nil {
		return inv.out.Error(err)
	}
	raw, _, err := inv.call(http.MethodPatch,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/members/"+url.PathEscape(userID), nil,
		map[string]any{"app_ids": splitList(inv.flags.String("apps"))})
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runMemberRole(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	userID, err := inv.arg(0, "user-id")
	if err != nil {
		return inv.out.Error(err)
	}
	body := map[string]any{"role": strings.TrimSpace(inv.flags.String("role"))}
	if roleID := strings.TrimSpace(inv.flags.String("role-id")); roleID != "" {
		body["role_id"] = roleID
	}
	raw, _, err := inv.call(http.MethodPut,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/members/"+url.PathEscape(userID)+"/role", nil, body)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runMemberRemove(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	userID, err := inv.arg(0, "user-id")
	if err != nil {
		return inv.out.Error(err)
	}
	if err := inv.requireYes("member remove"); err != nil {
		return inv.out.Error(err)
	}
	_, _, err = inv.call(http.MethodDelete,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/members/"+url.PathEscape(userID), nil, nil)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(nil)
}

func runMemberTransferSuperAdmin(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	userID, err := inv.arg(0, "user-id")
	if err != nil {
		return inv.out.Error(err)
	}
	if err := inv.requireYes("member transfer-superadmin"); err != nil {
		return inv.out.Error(err)
	}
	raw, _, err := inv.call(http.MethodPost,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/transfer-superadmin", nil,
		map[string]any{"user_id": userID})
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runInvitationList(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.runList(listSpec{
		path:    "/api/v1/workspaces/" + url.PathEscape(workspaceID) + "/invitations",
		columns: []string{"id", "email", "role", "role_name", "role_id", "state", "invited_by", "expires_at"},
	}, nil)
}

func runRoleList(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.runList(listSpec{
		path:    "/api/v1/workspaces/" + url.PathEscape(workspaceID) + "/roles",
		columns: []string{"id", "name", "builtin", "tier", "permission_points", "member_count", "version"},
	}, nil)
}

func runRoleCreate(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	body := map[string]any{
		"name":              strings.TrimSpace(inv.flags.String("name")),
		"description":       strings.TrimSpace(inv.flags.String("description")),
		"permission_points": splitList(inv.flags.String("points")),
	}
	raw, _, err := inv.call(http.MethodPost,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/roles", nil, body)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runRoleUpdate(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	roleID, err := inv.arg(0, "role-id")
	if err != nil {
		return inv.out.Error(err)
	}
	body := map[string]any{
		"name":              strings.TrimSpace(inv.flags.String("name")),
		"description":       strings.TrimSpace(inv.flags.String("description")),
		"permission_points": splitList(inv.flags.String("points")),
	}
	raw, _, err := inv.call(http.MethodPut,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/roles/"+url.PathEscape(roleID), nil, body)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runRoleDelete(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	roleID, err := inv.arg(0, "role-id")
	if err != nil {
		return inv.out.Error(err)
	}
	if err := inv.requireYes("role delete"); err != nil {
		return inv.out.Error(err)
	}
	_, _, err = inv.call(http.MethodDelete,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/roles/"+url.PathEscape(roleID), nil, nil)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(nil)
}

func runInvitationCreate(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	email := strings.TrimSpace(inv.flags.String("email"))
	role := strings.TrimSpace(inv.flags.String("role"))
	if email == "" || role == "" {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "missing_flag",
			Details: map[string]any{"flag": "--email/--role"}})
	}
	body := map[string]any{"email": email, "role": role}
	if roleID := strings.TrimSpace(inv.flags.String("role-id")); roleID != "" {
		body["role_id"] = roleID
	}
	raw, _, err := inv.call(http.MethodPost,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/invitations", nil, body)
	if err != nil {
		return inv.out.Error(err)
	}
	// The invitation token appears only in this response: default output marks contains_secret, `--out-file` writes it with 0600.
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
	if acceptPath, ok := invitation["accept_path"].(string); ok && acceptPath != "" {
		inv.out.TextLine("接受路径：%s", acceptPath)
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

func runInvitationRevoke(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	invitationID, err := inv.arg(0, "invitation-id")
	if err != nil {
		return inv.out.Error(err)
	}
	if err := inv.requireYes("invitation revoke"); err != nil {
		return inv.out.Error(err)
	}
	_, _, err = inv.call(http.MethodDelete,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/invitations/"+url.PathEscape(invitationID), nil, nil)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(nil)
}

// ---------- Shared connections ----------

func runConnectionList(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.runList(listSpec{
		path:    "/api/v1/workspaces/" + url.PathEscape(workspaceID) + "/connections",
		columns: []string{"id", "kind", "name", "endpoint", "secret_configured", "secret_version", "version"},
	}, nil)
}

func runConnectionGet(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	connectionID, err := inv.arg(0, "connection-id")
	if err != nil {
		return inv.out.Error(err)
	}
	// Contract: no narrower single-resource endpoint exists, so filter the list by id; not found is equivalent to not_found.
	raw, _, err := inv.call(http.MethodGet,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/connections", nil, nil)
	if err != nil {
		return inv.out.Error(err)
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return inv.out.Error(&cli.LocalError{Err: err})
	}
	for _, item := range items {
		var record struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(item, &record); err != nil {
			continue
		}
		if record.ID == connectionID {
			return inv.outputRecord(item)
		}
	}
	return inv.out.Error(&cli.ServerError{Status: http.StatusNotFound, Code: v1.ErrNotFound})
}

func runConnectionCreate(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	kind := strings.TrimSpace(inv.flags.String("type"))
	name := strings.TrimSpace(inv.flags.String("name"))
	if kind == "" || name == "" {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "missing_flag",
			Details: map[string]any{"flag": "--type/--name"}})
	}
	secret, err := inv.optionalSecret("secret")
	if err != nil {
		return inv.out.Error(err)
	}
	config, err := inv.keyValuePairs("option")
	if err != nil {
		return inv.out.Error(err)
	}
	body := map[string]any{"kind": kind, "name": name, "endpoint": strings.TrimSpace(inv.flags.String("endpoint"))}
	if secret != "" {
		body["secret"] = secret
	}
	if len(config) > 0 {
		body["config"] = config
	}
	raw, _, err := inv.call(http.MethodPost,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/connections", nil, body)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runConnectionUpdate(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	connectionID, err := inv.arg(0, "connection-id")
	if err != nil {
		return inv.out.Error(err)
	}
	body := map[string]any{}
	if inv.flags.Changed("name") {
		body["name"] = strings.TrimSpace(inv.flags.String("name"))
	}
	if inv.flags.Changed("endpoint") {
		body["endpoint"] = strings.TrimSpace(inv.flags.String("endpoint"))
	}
	config, err := inv.keyValuePairs("option")
	if err != nil {
		return inv.out.Error(err)
	}
	if len(config) > 0 {
		body["config"] = config
	}
	secret, err := inv.optionalSecret("secret")
	if err != nil {
		return inv.out.Error(err)
	}
	switch {
	case inv.flags.Bool("clear-secret") && secret != "":
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "conflicting_flags",
			Details: map[string]any{"flags": "--clear-secret/--secret-*"}})
	case inv.flags.Bool("clear-secret"):
		body["secret_operation"] = "clear"
	case secret != "":
		body["secret_operation"] = "set"
		body["secret"] = secret
	default:
		body["secret_operation"] = "keep"
	}
	raw, _, err := inv.call(http.MethodPatch,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/connections/"+url.PathEscape(connectionID), nil, body)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runConnectionDelete(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	connectionID, err := inv.arg(0, "connection-id")
	if err != nil {
		return inv.out.Error(err)
	}
	if err := inv.requireYes("connection delete"); err != nil {
		return inv.out.Error(err)
	}
	_, _, err = inv.call(http.MethodDelete,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/connections/"+url.PathEscape(connectionID), nil, nil)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(nil)
}

// ---------- Extended fields ----------

func runFieldList(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.runList(listSpec{
		path:    "/api/v1/workspaces/" + url.PathEscape(workspaceID) + "/fields",
		columns: []string{"id", "resource_kind", "key", "label", "field_type", "required", "options", "version"},
	}, nil)
}

func runFieldCreate(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	key := strings.TrimSpace(inv.flags.String("key"))
	label := strings.TrimSpace(inv.flags.String("label"))
	fieldType := strings.TrimSpace(inv.flags.String("type"))
	if key == "" || label == "" || fieldType == "" {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "missing_flag",
			Details: map[string]any{"flag": "--key/--label/--type"}})
	}
	resourceKind := strings.TrimSpace(inv.flags.String("resource-kind"))
	if resourceKind == "" {
		resourceKind = "topic"
	}
	body := map[string]any{
		"resource_kind": resourceKind,
		"key":           key, "label": label, "field_type": fieldType,
		"required": inv.flags.Bool("required"), "options": splitList(inv.flags.String("options")),
	}
	raw, _, err := inv.call(http.MethodPost,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/fields", nil, body)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runFieldUpdate(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	fieldID, err := inv.arg(0, "field-id")
	if err != nil {
		return inv.out.Error(err)
	}
	body := map[string]any{}
	if inv.flags.Changed("label") {
		body["label"] = strings.TrimSpace(inv.flags.String("label"))
	}
	if inv.flags.Changed("type") {
		body["field_type"] = strings.TrimSpace(inv.flags.String("type"))
	}
	if inv.flags.Changed("options") {
		body["options"] = splitList(inv.flags.String("options"))
	}
	if inv.flags.Changed("required") {
		body["required"] = inv.flags.Bool("required")
	}
	if len(body) == 0 {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "nothing_to_update"})
	}
	raw, _, err := inv.call(http.MethodPatch,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/fields/"+url.PathEscape(fieldID), nil, body)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runFieldDelete(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	fieldID, err := inv.arg(0, "field-id")
	if err != nil {
		return inv.out.Error(err)
	}
	if err := inv.requireYes("field delete"); err != nil {
		return inv.out.Error(err)
	}
	if _, _, err := inv.call(http.MethodDelete,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/fields/"+url.PathEscape(fieldID),
		nil, nil); err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(nil)
}

// ---------- Skills ----------

func runSkillList(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.runList(listSpec{
		path:    "/api/v1/workspaces/" + url.PathEscape(workspaceID) + "/skills",
		columns: []string{"id", "name", "version", "description", "updated_at"},
	}, nil)
}

func runSkillGet(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	skillID, err := inv.arg(0, "skill-id")
	if err != nil {
		return inv.out.Error(err)
	}
	raw, _, err := inv.call(http.MethodGet,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/skills/"+url.PathEscape(skillID), nil, nil)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runSkillImport(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	body := map[string]any{"source": strings.TrimSpace(inv.flags.String("source"))}
	if value := strings.TrimSpace(inv.flags.String("url")); value != "" {
		body["url"] = value
	}
	if value := strings.TrimSpace(inv.flags.String("machine")); value != "" {
		body["machine_id"] = value
	}
	if value := strings.TrimSpace(inv.flags.String("path")); value != "" {
		body["path"] = value
	}
	if value := strings.TrimSpace(inv.flags.String("on-conflict")); value != "" {
		body["on_conflict"] = value
	}
	raw, _, err := inv.call(http.MethodPost,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/skills/import", nil, body)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runSkillCreate(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	name := strings.TrimSpace(inv.flags.String("name"))
	if name == "" {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "missing_flag",
			Details: map[string]any{"flag": "--name"}})
	}
	content, err := inv.readInput("content-file", "content")
	if err != nil {
		return inv.out.Error(err)
	}
	raw, _, err := inv.call(http.MethodPost,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/skills", nil,
		map[string]any{"name": name, "description": inv.flags.String("description"), "content": content})
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runSkillUpdate(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	skillID, err := inv.arg(0, "skill-id")
	if err != nil {
		return inv.out.Error(err)
	}
	body := map[string]any{}
	if inv.flags.Changed("name") {
		body["name"] = strings.TrimSpace(inv.flags.String("name"))
	}
	if inv.flags.Changed("description") {
		body["description"] = inv.flags.String("description")
	}
	if inv.flags.Changed("content-file") {
		content, err := inv.readInput("content-file", "content")
		if err != nil {
			return inv.out.Error(err)
		}
		body["content"] = content
	}
	if len(body) == 0 {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "nothing_to_update"})
	}
	raw, _, err := inv.call(http.MethodPatch,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/skills/"+url.PathEscape(skillID), nil, body)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runSkillDelete(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	skillID, err := inv.arg(0, "skill-id")
	if err != nil {
		return inv.out.Error(err)
	}
	if err := inv.requireYes("skill delete"); err != nil {
		return inv.out.Error(err)
	}
	if _, _, err := inv.call(http.MethodDelete,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/skills/"+url.PathEscape(skillID),
		nil, nil); err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(nil)
}

func runSkillCheckUpdates(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodPost,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/skills/check-updates", nil, nil)
}

func runSkillCheckUpdate(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	skillID, err := inv.arg(0, "skill-id")
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodPost,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/skills/"+url.PathEscape(skillID)+"/check-update", nil, nil)
}

func runSkillApplyUpdate(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	skillID, err := inv.arg(0, "skill-id")
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodPost,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/skills/"+url.PathEscape(skillID)+"/update", nil, nil)
}

func runSkillLinkSource(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	skillID, err := inv.arg(0, "skill-id")
	if err != nil {
		return inv.out.Error(err)
	}
	body := map[string]any{
		"url": strings.TrimSpace(inv.flags.String("url")),
	}
	if inv.flags.Bool("allow-custom") {
		body["allow_custom"] = true
	}
	return inv.record(http.MethodPut,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/skills/"+url.PathEscape(skillID)+"/source", nil, body)
}

// ---------- Agent ----------

func runAgentList(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	visibility := strings.TrimSpace(inv.flags.String("visibility"))
	keyword := strings.ToLower(strings.TrimSpace(inv.flags.String("q")))
	var filter func(json.RawMessage) bool
	if visibility != "" || keyword != "" {
		// The server has no visibility/name query parameter: filter locally (full set only with --all); noted in help.
		filter = func(item json.RawMessage) bool {
			var record struct {
				Name       string `json:"name"`
				Visibility string `json:"visibility"`
			}
			if err := json.Unmarshal(item, &record); err != nil {
				return false
			}
			if visibility != "" && record.Visibility != visibility {
				return false
			}
			if keyword != "" && !strings.Contains(strings.ToLower(record.Name), keyword) {
				return false
			}
			return true
		}
	}
	// The archived view is a query parameter, not part of the path: paging appends its own
	// `limit`/`cursor`, and a path-built query would swallow them.
	columns := []string{"id", "name", "tool", "visibility", "enabled", "config_version", "machine_id"}
	var base url.Values
	if inv.flags.Bool("archived") {
		columns = []string{"id", "name", "tool", "visibility", "enabled", "archived_at", "config_version", "machine_id"}
		base = url.Values{"archived": []string{"true"}}
	}
	return inv.runList(listSpec{
		path:        "/api/v1/workspaces/" + url.PathEscape(workspaceID) + "/agents",
		columns:     columns,
		localFilter: filter,
	}, base)
}

func runAgentGet(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	agentID, err := inv.arg(0, "agent-id")
	if err != nil {
		return inv.out.Error(err)
	}
	raw, _, err := inv.call(http.MethodGet,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/agents/"+url.PathEscape(agentID), nil, nil)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

// agentVariables parses `--var KEY=value|@file|-|keep|clear` and `--secret-var KEY=@file|-`.
// Sensitive values are read only from files/stdin, never plaintext argv.
func (inv *invocation) agentVariables(previous map[string]any) ([]map[string]any, error) {
	out := make([]map[string]any, 0, 4)
	// First carry over keep entries from the old config so replacement does not drop unmentioned variables.
	if values, ok := previous["variables"].([]any); ok {
		mentioned := map[string]bool{}
		for _, pair := range inv.flags.Strings("var") {
			key, _, ok := strings.Cut(pair, "=")
			if ok {
				mentioned[strings.TrimSpace(key)] = true
			}
		}
		for _, pair := range inv.flags.Strings("secret-var") {
			key, _, ok := strings.Cut(pair, "=")
			if ok {
				mentioned[strings.TrimSpace(key)] = true
			}
		}
		for _, value := range values {
			record, ok := value.(map[string]any)
			if !ok {
				continue
			}
			key, _ := record["key"].(string)
			if key == "" || mentioned[key] {
				continue
			}
			secret, _ := record["secret"].(bool)
			out = append(out, map[string]any{"key": key, "secret": secret, "operation": "keep"})
		}
	}
	for _, pair := range inv.flags.Strings("var") {
		key, value, ok := strings.Cut(pair, "=")
		key = strings.TrimSpace(key)
		if !ok || key == "" {
			return nil, &cli.UsageError{Code: "cli.usage", Reason: "invalid_value",
				Details: map[string]any{"flag": "--var", "reason": "expected_key_value"}}
		}
		switch {
		case value == "keep":
			out = append(out, map[string]any{"key": key, "secret": false, "operation": "keep"})
		case value == "clear":
			out = append(out, map[string]any{"key": key, "secret": false, "operation": "clear"})
		default:
			resolved, err := inv.resolveVarValue(value)
			if err != nil {
				return nil, err
			}
			out = append(out, map[string]any{"key": key, "secret": false, "operation": "set", "value": resolved})
		}
	}
	for _, pair := range inv.flags.Strings("secret-var") {
		key, value, ok := strings.Cut(pair, "=")
		key = strings.TrimSpace(key)
		if !ok || key == "" {
			return nil, &cli.UsageError{Code: "cli.usage", Reason: "invalid_value",
				Details: map[string]any{"flag": "--secret-var", "reason": "expected_key_value"}}
		}
		switch {
		case value == "keep":
			out = append(out, map[string]any{"key": key, "secret": true, "operation": "keep"})
		case value == "clear":
			out = append(out, map[string]any{"key": key, "secret": true, "operation": "clear"})
		default:
			resolved, err := inv.resolveVarValue(value)
			if err != nil {
				return nil, err
			}
			out = append(out, map[string]any{"key": key, "secret": true, "operation": "set", "value": resolved})
		}
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

// resolveVarValue resolves a variable source: `@file` reads a file, `-` reads stdin, anything else is literal.
func (inv *invocation) resolveVarValue(value string) (string, error) {
	switch {
	case value == "-":
		data, err := io.ReadAll(inv.stdin)
		if err != nil {
			return "", &cli.LocalError{Err: err}
		}
		return strings.TrimRight(string(data), "\r\n"), nil
	case strings.HasPrefix(value, "@"):
		data, err := readLocalFile(strings.TrimPrefix(value, "@"))
		if err != nil {
			return "", err
		}
		return strings.TrimRight(string(data), "\r\n"), nil
	default:
		return value, nil
	}
}

func runAgentCreate(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	name := strings.TrimSpace(inv.flags.String("name"))
	machineID := strings.TrimSpace(inv.flags.String("machine"))
	tool := strings.TrimSpace(inv.flags.String("tool"))
	visibility := strings.TrimSpace(inv.flags.String("visibility"))
	if name == "" || machineID == "" || tool == "" || visibility == "" {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "missing_flag",
			Details: map[string]any{"flag": "--name/--machine/--tool/--visibility"}})
	}
	rolePrompt := ""
	if inv.flags.Changed("role-prompt-file") {
		rolePrompt, err = inv.readInput("role-prompt-file", "role_prompt")
		if err != nil {
			return inv.out.Error(err)
		}
	}
	variables, err := inv.agentVariables(nil)
	if err != nil {
		return inv.out.Error(err)
	}
	body := map[string]any{
		"name": name, "machine_id": machineID, "tool": tool, "visibility": visibility,
		"model":          strings.TrimSpace(inv.flags.String("model")),
		"thinking_level": strings.TrimSpace(inv.flags.String("thinking-level")),
		"fast_mode":      inv.flags.Bool("fast-mode"),
		"launch_args":    inv.flags.Strings("launch-arg"),
		"role_prompt":    rolePrompt,
		"work_dir":       strings.TrimSpace(inv.flags.String("work-dir")),
		"mcp_servers":    splitList(inv.flags.String("mcp")),
	}
	if inv.flags.Changed("skills") {
		body["skills"] = splitList(inv.flags.String("skills"))
	}
	if len(variables) > 0 {
		body["variables"] = variables
	}
	if inv.flags.Bool("enable") {
		body["enabled"] = true
	}
	raw, _, err := inv.call(http.MethodPost,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/agents", nil, body)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runAgentUpdate(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	agentID, err := inv.arg(0, "agent-id")
	if err != nil {
		return inv.out.Error(err)
	}
	if inv.flags.Bool("enable") && inv.flags.Bool("disable") {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "conflicting_flags",
			Details: map[string]any{"flags": "--enable/--disable"}})
	}
	// PUT replaces wholesale: read the current config and merge so unmentioned fields are not cleared.
	path := "/api/v1/workspaces/" + url.PathEscape(workspaceID) + "/agents/" + url.PathEscape(agentID)
	current, err := inv.currentRecord(path)
	if err != nil {
		return inv.out.Error(err)
	}
	skills := stringSlice(current, "skills", "id")
	if inv.flags.Changed("skills") {
		skills = splitList(inv.flags.String("skills"))
	}
	body := map[string]any{
		"name":                 current["name"],
		"visibility":           current["visibility"],
		"machine_id":           current["machine_id"],
		"tool":                 current["tool"],
		"model":                current["model"],
		"thinking_level":       current["thinking_level"],
		"fast_mode":            current["fast_mode"],
		"launch_args":          stringSlice(current, "launch_args", ""),
		"role_prompt":          current["role_prompt"],
		"work_dir":             current["work_dir"],
		"skills":               skills,
		"follow_latest_skills": followLatestSkillIDs(current, skills),
		"runtime_skills":       current["runtime_skills"],
		"mcp_servers":          stringSlice(current, "mcp_servers", "connection_id"),
		"enabled":              current["enabled"],
		"avatar":               current["avatar"],
	}
	if inv.flags.Changed("name") {
		body["name"] = strings.TrimSpace(inv.flags.String("name"))
	}
	if inv.flags.Changed("model") {
		body["model"] = strings.TrimSpace(inv.flags.String("model"))
	}
	if inv.flags.Changed("thinking-level") {
		body["thinking_level"] = strings.TrimSpace(inv.flags.String("thinking-level"))
	}
	if inv.flags.Changed("fast-mode") {
		body["fast_mode"] = inv.flags.Bool("fast-mode")
	}
	if inv.flags.Changed("launch-arg") {
		body["launch_args"] = inv.flags.Strings("launch-arg")
	}
	if inv.flags.Changed("work-dir") {
		body["work_dir"] = strings.TrimSpace(inv.flags.String("work-dir"))
	}
	if inv.flags.Changed("role-prompt-file") {
		rolePrompt, err := inv.readInput("role-prompt-file", "role_prompt")
		if err != nil {
			return inv.out.Error(err)
		}
		body["role_prompt"] = rolePrompt
	}
	if inv.flags.Changed("mcp") {
		body["mcp_servers"] = splitList(inv.flags.String("mcp"))
	}
	if inv.flags.Bool("enable") {
		body["enabled"] = true
	}
	if inv.flags.Bool("disable") {
		body["enabled"] = false
	}
	variables, err := inv.agentVariables(current)
	if err != nil {
		return inv.out.Error(err)
	}
	if len(variables) > 0 {
		body["variables"] = variables
	}
	raw, _, err := inv.call(http.MethodPut, path, nil, body)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

// runAgentPermissions reads or writes **the caller's own** permissions for an Agent (ADR-0010).
//
// Permissions no longer belong to the Agent config: each user has their own per Agent, and the creator's are not shared.
// Without --permissions it is read-only; with it, the caller's entry is replaced wholesale.
func runAgentPermissions(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	agentID, err := inv.arg(0, "agent-id")
	if err != nil {
		return inv.out.Error(err)
	}
	path := "/api/v1/workspaces/" + url.PathEscape(workspaceID) + "/agents/" + url.PathEscape(agentID) + "/permissions"
	if !inv.flags.Changed("permissions") {
		raw, _, err := inv.call(http.MethodGet, path, nil, nil)
		if err != nil {
			return inv.out.Error(err)
		}
		return inv.outputRecord(raw)
	}
	raw, _, err := inv.call(http.MethodPut, path, nil, map[string]any{
		"permission_points": splitList(inv.flags.String("permissions")),
	})
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

// Archiving only records the marker: configuration, versions and grants stay, so a restore brings
// the same agent back. --restore clears the marker again.
func runAgentArchive(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	agentID, err := inv.arg(0, "agent-id")
	if err != nil {
		return inv.out.Error(err)
	}
	raw, _, err := inv.call(http.MethodPatch,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/agents/"+url.PathEscape(agentID), nil,
		map[string]any{"archived": !inv.flags.Bool("restore")})
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

// ---------- Work groups and projects ----------

func runWorkGroupList(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	query := url.Values{}
	if inv.flags.Bool("archived") {
		query.Set("archived", "true")
	}
	return inv.runList(listSpec{
		path:    "/api/v1/workspaces/" + url.PathEscape(workspaceID) + "/work-groups",
		columns: []string{"id", "name", "first_handler_agent_id", "routing_rules", "archived_at", "version"},
	}, query)
}

func runWorkGroupGet(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	groupID, err := inv.arg(0, "group-id")
	if err != nil {
		return inv.out.Error(err)
	}
	raw, _, err := inv.call(http.MethodGet,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/work-groups/"+url.PathEscape(groupID), nil, nil)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

// workGroupBody builds a work-group write (PUT replaces wholesale; omitted fields fall back to current values).
func (inv *invocation) workGroupBody(current map[string]any) (map[string]any, error) {
	body := map[string]any{
		"name":                   current["name"],
		"description":            current["description"],
		"group_prompt":           current["group_prompt"],
		"members":                stringSlice(current, "members", "id"),
		"first_handler_agent_id": current["first_handler_agent_id"],
		"routing_rules":          current["routing_rules"],
		"avatar":                 current["avatar"],
	}
	if inv.flags.Changed("name") {
		body["name"] = strings.TrimSpace(inv.flags.String("name"))
	}
	if inv.flags.Changed("description") {
		body["description"] = inv.flags.String("description")
	}
	if inv.flags.Changed("group-prompt-file") {
		prompt, err := inv.readInput("group-prompt-file", "group_prompt")
		if err != nil {
			return nil, err
		}
		body["group_prompt"] = prompt
	}
	if inv.flags.Changed("members") {
		body["members"] = splitList(inv.flags.String("members"))
	}
	if inv.flags.Changed("first-handler") {
		body["first_handler_agent_id"] = strings.TrimSpace(inv.flags.String("first-handler"))
	}
	if inv.flags.Changed("rules-file") {
		raw, err := inv.readInput("rules-file", "routing_rules")
		if err != nil {
			return nil, err
		}
		var rules []map[string]any
		if err := json.Unmarshal([]byte(raw), &rules); err != nil {
			return nil, &cli.UsageError{Code: "cli.usage", Reason: "invalid_json",
				Details: map[string]any{"flag": "--rules-file"}}
		}
		body["routing_rules"] = rules
	}
	if inv.flags.Changed("avatar") {
		body["avatar"] = strings.TrimSpace(inv.flags.String("avatar"))
	}
	return body, nil
}

func runWorkGroupCreate(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	name := strings.TrimSpace(inv.flags.String("name"))
	if name == "" {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "missing_flag",
			Details: map[string]any{"flag": "--name"}})
	}
	body, err := inv.workGroupBody(nil)
	if err != nil {
		return inv.out.Error(err)
	}
	raw, _, err := inv.call(http.MethodPost,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/work-groups", nil, body)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runWorkGroupUpdate(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	groupID, err := inv.arg(0, "group-id")
	if err != nil {
		return inv.out.Error(err)
	}
	path := "/api/v1/workspaces/" + url.PathEscape(workspaceID) + "/work-groups/" + url.PathEscape(groupID)
	current, err := inv.currentRecord(path)
	if err != nil {
		return inv.out.Error(err)
	}
	body, err := inv.workGroupBody(current)
	if err != nil {
		return inv.out.Error(err)
	}
	raw, _, err := inv.call(http.MethodPut, path, nil, body)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runWorkGroupDelete(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	groupID, err := inv.arg(0, "group-id")
	if err != nil {
		return inv.out.Error(err)
	}
	if err := inv.requireYes("work-group delete"); err != nil {
		return inv.out.Error(err)
	}
	if _, _, err := inv.call(http.MethodDelete,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/work-groups/"+url.PathEscape(groupID),
		nil, nil); err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(nil)
}

// Archiving a work group only records the marker: roster, rules and topics stay; --restore clears it.
func runWorkGroupArchive(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	groupID, err := inv.arg(0, "group-id")
	if err != nil {
		return inv.out.Error(err)
	}
	raw, _, err := inv.call(http.MethodPatch,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/work-groups/"+url.PathEscape(groupID)+"/archive", nil,
		map[string]any{"archived": !inv.flags.Bool("restore")})
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runProjectList(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	query := url.Values{}
	if inv.flags.Bool("archived") {
		query.Set("archived", "true")
	}
	return inv.runList(listSpec{
		path:    "/api/v1/workspaces/" + url.PathEscape(workspaceID) + "/projects",
		columns: []string{"id", "name", "description", "apps", "archived_at", "version"},
	}, query)
}

func runProjectGet(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	projectID, err := inv.arg(0, "project-id")
	if err != nil {
		return inv.out.Error(err)
	}
	raw, _, err := inv.call(http.MethodGet,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/projects/"+url.PathEscape(projectID), nil, nil)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runProjectCreate(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	name := strings.TrimSpace(inv.flags.String("name"))
	if name == "" {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "missing_flag",
			Details: map[string]any{"flag": "--name"}})
	}
	body := map[string]any{
		"name": name, "description": inv.flags.String("description"),
		"avatar": strings.TrimSpace(inv.flags.String("avatar")),
	}
	raw, _, err := inv.call(http.MethodPost,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/projects", nil, body)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runProjectUpdate(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	projectID, err := inv.arg(0, "project-id")
	if err != nil {
		return inv.out.Error(err)
	}
	path := "/api/v1/workspaces/" + url.PathEscape(workspaceID) + "/projects/" + url.PathEscape(projectID)
	current, err := inv.currentRecord(path)
	if err != nil {
		return inv.out.Error(err)
	}
	body := map[string]any{
		"name":        current["name"],
		"description": current["description"],
		"avatar":      current["avatar"],
	}
	if inv.flags.Changed("name") {
		body["name"] = strings.TrimSpace(inv.flags.String("name"))
	}
	if inv.flags.Changed("description") {
		body["description"] = inv.flags.String("description")
	}
	if inv.flags.Changed("avatar") {
		body["avatar"] = strings.TrimSpace(inv.flags.String("avatar"))
	}
	raw, _, err := inv.call(http.MethodPatch, path, nil, body)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

// Archiving a project only records the marker: linked apps and topics stay; --restore clears it.
func runProjectArchive(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	projectID, err := inv.arg(0, "project-id")
	if err != nil {
		return inv.out.Error(err)
	}
	raw, _, err := inv.call(http.MethodPatch,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/projects/"+url.PathEscape(projectID)+"/archive", nil,
		map[string]any{"archived": !inv.flags.Bool("restore")})
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runProjectDelete(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	projectID, err := inv.arg(0, "project-id")
	if err != nil {
		return inv.out.Error(err)
	}
	if err := inv.requireYes("project delete"); err != nil {
		return inv.out.Error(err)
	}
	if _, _, err := inv.call(http.MethodDelete,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/projects/"+url.PathEscape(projectID),
		nil, nil); err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(nil)
}

func runProjectLinkApp(inv *invocation) int {
	return inv.projectAppLink(http.MethodPut)
}

func runProjectUnlinkApp(inv *invocation) int {
	return inv.projectAppLink(http.MethodDelete)
}

func (inv *invocation) projectAppLink(method string) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	projectID, err := inv.arg(0, "project-id")
	if err != nil {
		return inv.out.Error(err)
	}
	appID, err := inv.arg(1, "app-id")
	if err != nil {
		return inv.out.Error(err)
	}
	raw, _, err := inv.call(method,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/projects/"+url.PathEscape(projectID)+
			"/apps/"+url.PathEscape(appID), nil, nil)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

// ---------- Repository catalog, agent version history and workspace links ----------

func runRepoList(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.runList(listSpec{
		path: "/api/v1/workspaces/" + url.PathEscape(workspaceID) + "/repos",
		columns: []string{"id", "name", "url", "default_branch", "worktree_count", "cache_count",
			"machine_count", "last_used_at"},
	}, nil)
}

func runAgentVersions(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	agentID, err := inv.arg(0, "agent-id")
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.runList(listSpec{
		path:    "/api/v1/workspaces/" + url.PathEscape(workspaceID) + "/agents/" + url.PathEscape(agentID) + "/versions",
		columns: []string{"version", "current", "created_by", "created_at", "restored_from", "changes"},
	}, nil)
}

func runWorkspaceLinks(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.runList(listSpec{
		path:    "/api/v1/workspaces/" + url.PathEscape(workspaceID) + "/links",
		columns: []string{"url", "created_at"},
	}, nil)
}

func runAgentDuplicate(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	agentID, err := inv.arg(0, "agent-id")
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodPost,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/agents/"+url.PathEscape(agentID)+"/duplicate", nil, nil)
}

func runWorkGroupDuplicate(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	groupID, err := inv.arg(0, "group-id")
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodPost,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/work-groups/"+url.PathEscape(groupID)+"/duplicate", nil, nil)
}

func runModelServiceGet(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodGet,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/model-service", nil, nil)
}

func runModelServiceSet(inv *invocation) int {
	return runModelServiceWrite(inv, http.MethodPut, "/model-service")
}

func runModelServiceTest(inv *invocation) int {
	return runModelServiceWrite(inv, http.MethodPost, "/model-service/test")
}

func runModelServiceWrite(inv *invocation, method, suffix string) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	body, err := readJSONObjectFlag(inv, "file", "model service JSON")
	if err != nil {
		return inv.out.Error(err)
	}
	apiKey, err := inv.optionalSecret("api-key")
	if err != nil {
		return inv.out.Error(err)
	}
	if apiKey != "" {
		body["api_key"] = apiKey
	}
	return inv.record(method,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+suffix, nil, body)
}

func runModelQuotaGet(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodGet,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/model-usage", nil, nil)
}

func runModelQuotaSet(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	body, err := readJSONObjectFlag(inv, "file", "model quota JSON")
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodPut,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/model-quota", nil, body)
}

// readLocalFile reads a local input file (request body template, skill content, role prompt, etc.) with a size cap.
func readLocalFile(path string) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, &cli.LocalError{Err: err}
	}
	defer func() { _ = file.Close() }()
	data, err := io.ReadAll(io.LimitReader(file, 8<<20))
	if err != nil {
		return nil, &cli.LocalError{Err: err}
	}
	return data, nil
}
