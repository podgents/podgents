package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/podgents/podgents/cli/internal/cli"
	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// Collaboration-domain commands: topics, messages, rounds, subtopics, conclusions, work items, runs, approvals, files and event streams.
//
// Same constraints as the shared execution layer in domain_admin.go: domain commands only map existing endpoints
// and add no permission inference; JSON output keeps server fields, streaming output is NDJSON with explicit reset/truncated markers.

// ---------- Topics ----------

func topicListQuery(inv *invocation) url.Values {
	query := url.Values{}
	values := map[string]string{
		"q":               inv.flags.String("q"),
		"kind":            inv.flags.String("kind"),
		"status":          inv.flags.String("status"),
		"project_id":      inv.flags.String("project"),
		"participant_id":  inv.flags.String("participant"),
		"parent_topic_id": inv.flags.String("parent"),
	}
	for key, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			query.Set(key, trimmed)
		}
	}
	return query
}

func runTopicList(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.runList(listSpec{
		path:     "/api/v1/workspaces/" + url.PathEscape(workspaceID) + "/topics",
		envelope: true,
		columns:  []string{"id", "title", "status", "visibility", "mode", "watermark", "updated_at"},
	}, topicListQuery(inv))
}

func runTopicGet(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	topicID, err := inv.arg(0, "topic-id")
	if err != nil {
		return inv.out.Error(err)
	}
	raw, _, err := inv.call(http.MethodGet,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/topics/"+url.PathEscape(topicID), nil, nil)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runTopicResources(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	topicID, err := inv.arg(0, "topic-id")
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodGet,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/topics/"+url.PathEscape(topicID)+"/resources", nil, nil)
}

// firstMessage assembles the first message (the CLI reads --body-file as the body instead of passing it via argv).
func (inv *invocation) firstMessage(bodyFlag string) (map[string]any, error) {
	body, err := inv.readInput(bodyFlag, "body")
	if err != nil {
		return nil, err
	}
	format := strings.TrimSpace(inv.flags.String("body-format"))
	if format == "" {
		format = "markdown"
	}
	message := map[string]any{"body": body, "body_format": format}
	if mentions := inv.mentions("mention"); len(mentions) > 0 {
		message["mentions"] = mentions
	}
	return message, nil
}

func runTopicCreate(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	title := strings.TrimSpace(inv.flags.String("title"))
	visibility := strings.TrimSpace(inv.flags.String("visibility"))
	mode := strings.TrimSpace(inv.flags.String("mode"))
	if visibility == "" || mode == "" {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "missing_flag",
			Details: map[string]any{"flag": "--visibility/--mode"}})
	}
	first, err := inv.firstMessage("body-file")
	if err != nil {
		return inv.out.Error(err)
	}
	fields, err := inv.fieldValues(workspaceID, "topic")
	if err != nil {
		return inv.out.Error(err)
	}
	body := map[string]any{
		"visibility": visibility, "mode": mode,
		"first_message": first,
	}
	if title != "" {
		body["title"] = title
	}
	if owner := inv.participant("owner", "user"); owner != nil {
		body["owner"] = owner
	}
	if participants := inv.participants("participant"); len(participants) > 0 {
		body["participants"] = participants
	}
	if projectID := strings.TrimSpace(inv.flags.String("project")); projectID != "" {
		body["project_id"] = projectID
	}
	if groupID := strings.TrimSpace(inv.flags.String("group")); groupID != "" {
		body["group_id"] = groupID
	}
	if len(fields) > 0 {
		body["fields"] = fields
	}
	raw, _, err := inv.call(http.MethodPost,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/topics", nil, body)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runTopicUpdate(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	topicID, err := inv.arg(0, "topic-id")
	if err != nil {
		return inv.out.Error(err)
	}
	body := map[string]any{}
	if inv.flags.Changed("title") {
		body["title"] = strings.TrimSpace(inv.flags.String("title"))
	}
	if inv.flags.Changed("status") {
		body["status"] = strings.TrimSpace(inv.flags.String("status"))
	}
	if inv.flags.Changed("mode") {
		body["mode"] = strings.TrimSpace(inv.flags.String("mode"))
	}
	if inv.flags.Changed("visibility") {
		body["visibility"] = strings.TrimSpace(inv.flags.String("visibility"))
	}
	if inv.flags.Changed("owner") {
		body["owner"] = inv.participant("owner", "user")
	}
	if inv.flags.Changed("participant") {
		body["participants"] = inv.participants("participant")
	}
	if inv.flags.Changed("project") {
		projectID := strings.TrimSpace(inv.flags.String("project"))
		if projectID == "none" {
			projectID = ""
		}
		body["project_id"] = projectID
	}
	fields, err := inv.fieldValues(workspaceID, "topic")
	if err != nil {
		return inv.out.Error(err)
	}
	if len(fields) > 0 {
		body["fields"] = fields
	}
	if len(body) == 0 {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "nothing_to_update"})
	}
	raw, _, err := inv.call(http.MethodPatch,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/topics/"+url.PathEscape(topicID), nil, body)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

// ---------- Messages ----------

func runMessageList(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	topicID, err := inv.arg(0, "topic-id")
	if err != nil {
		return inv.out.Error(err)
	}
	path := "/api/v1/workspaces/" + url.PathEscape(workspaceID) + "/topics/" + url.PathEscape(topicID) + "/messages"
	after := int64(0)
	if inv.flags.Changed("after-sequence") {
		after = int64(inv.flags.Int("after-sequence"))
	}
	toSeq := int64(0)
	if inv.flags.Changed("to-sequence") {
		toSeq = int64(inv.flags.Int("to-sequence"))
		if toSeq < 0 {
			return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "invalid_value",
				Details: map[string]any{"flag": "--to-sequence"}})
		}
	}
	queryText := strings.TrimSpace(inv.flags.String("query"))
	if inv.flags.Changed("latest") {
		// Contract: derive the latest-window start from topic.watermark so loading forward from 0 does not return only the oldest messages.
		latest := inv.flags.Int("latest")
		if latest <= 0 {
			return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "invalid_value",
				Details: map[string]any{"flag": "--latest"}})
		}
		topicRaw, _, err := inv.call(http.MethodGet,
			"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/topics/"+url.PathEscape(topicID), nil, nil)
		if err != nil {
			return inv.out.Error(err)
		}
		var topic struct {
			Watermark int64 `json:"watermark"`
		}
		if err := json.Unmarshal(topicRaw, &topic); err != nil {
			return inv.out.Error(&cli.LocalError{Err: err})
		}
		after = topic.Watermark - int64(latest)
		if after < 0 {
			after = 0
		}
		inv.flags.SetInt("limit", latest)
	}
	limit := inv.flags.Int("limit")
	items := make([]json.RawMessage, 0, 16)
	truncated := false
	for {
		query := url.Values{}
		if after > 0 {
			query.Set("after_sequence", strconv.FormatInt(after, 10))
		}
		if toSeq > 0 {
			query.Set("to_sequence", strconv.FormatInt(toSeq, 10))
		}
		if queryText != "" {
			query.Set("query", queryText)
		}
		if limit > 0 {
			query.Set("limit", strconv.Itoa(limit))
		}
		page, hasMore, last, err := inv.fetchMessages(path, query)
		if err != nil {
			return inv.out.Error(err)
		}
		items = append(items, page...)
		if last > after {
			after = last
		}
		if !inv.flags.Bool("all") || !hasMore {
			truncated = hasMore
			break
		}
	}
	next := ""
	if truncated {
		next = strconv.FormatInt(after, 10)
	}
	return inv.outputList(items, next, truncated,
		[]string{"sequence", "author_kind", "author_id", "state", "body_format", "created_at"})
}

// fetchMessages reads one page of messages and returns the records, whether more exist, and the last sequence.
func (inv *invocation) fetchMessages(path string, query url.Values) ([]json.RawMessage, bool, int64, error) {
	raw, _, err := inv.call(http.MethodGet, path, query, nil)
	if err != nil {
		return nil, false, 0, err
	}
	var payload struct {
		Items   []json.RawMessage `json:"items"`
		HasMore bool              `json:"has_more"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, false, 0, &cli.LocalError{Err: err}
	}
	var last int64
	for _, item := range payload.Items {
		var record struct {
			Sequence int64 `json:"sequence"`
		}
		if err := json.Unmarshal(item, &record); err == nil && record.Sequence > last {
			last = record.Sequence
		}
	}
	return payload.Items, payload.HasMore, last, nil
}

func runMessagePost(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	topicID, err := inv.arg(0, "topic-id")
	if err != nil {
		return inv.out.Error(err)
	}
	body := ""
	if inv.flags.Changed("body-file") {
		body, err = inv.readInput("body-file", "body")
		if err != nil {
			return inv.out.Error(err)
		}
	}
	blocks, err := parseMessageBlocksFlags(inv)
	if err != nil {
		return inv.out.Error(err)
	}
	attachments := inv.flags.Strings("attach")
	if strings.TrimSpace(body) == "" && len(blocks) == 0 && len(attachments) == 0 {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "missing_flag",
			Details: map[string]any{"flag": "--body-file/--blocks-file/--form-file/--card/--attach"}})
	}
	format := strings.TrimSpace(inv.flags.String("body-format"))
	if format == "" {
		format = "markdown"
	}
	payload := map[string]any{"body": body, "body_format": format}
	if len(blocks) > 0 {
		payload["blocks"] = blocks
	}
	if mentions := inv.mentions("mention"); len(mentions) > 0 {
		payload["mentions"] = mentions
	}
	if clientMessageID := strings.TrimSpace(inv.flags.String("client-message-id")); clientMessageID != "" {
		payload["client_message_id"] = clientMessageID
	}
	if len(attachments) > 0 {
		ids := make([]string, 0, len(attachments))
		for _, path := range attachments {
			meta, err := inv.client().UploadFile(context.Background(), workspaceID, path, "", "")
			if err != nil {
				return inv.out.Error(err)
			}
			id, _ := meta["id"].(string)
			if id == "" {
				return inv.out.Error(&cli.LocalError{Err: errors.New("upload returned no file id")})
			}
			ids = append(ids, id)
		}
		payload["attachment_ids"] = ids
	}
	raw, _, err := inv.call(http.MethodPost,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/topics/"+url.PathEscape(topicID)+"/messages", nil, payload)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

// parseMessageBlocksFlags collects rich message blocks from --blocks-file, --form-file, and --card flags.
func parseMessageBlocksFlags(inv *invocation) ([]map[string]any, error) {
	var blocks []map[string]any
	if inv.flags.Changed("blocks-file") {
		raw, err := inv.readInput("blocks-file", "blocks")
		if err != nil {
			return nil, err
		}
		trimmed := strings.TrimSpace(raw)
		if strings.HasPrefix(trimmed, "[") {
			var list []map[string]any
			if err := json.Unmarshal([]byte(trimmed), &list); err != nil {
				return nil, &cli.UsageError{Code: "cli.usage", Reason: "invalid_json",
					Details: map[string]any{"flag": "--blocks-file", "error": err.Error()}}
			}
			blocks = append(blocks, list...)
		} else {
			var single map[string]any
			if err := json.Unmarshal([]byte(trimmed), &single); err != nil {
				return nil, &cli.UsageError{Code: "cli.usage", Reason: "invalid_json",
					Details: map[string]any{"flag": "--blocks-file", "error": err.Error()}}
			}
			blocks = append(blocks, single)
		}
	}
	if inv.flags.Changed("form-file") {
		raw, err := inv.readInput("form-file", "form")
		if err != nil {
			return nil, err
		}
		var form map[string]any
		if err := json.Unmarshal([]byte(strings.TrimSpace(raw)), &form); err != nil {
			return nil, &cli.UsageError{Code: "cli.usage", Reason: "invalid_json",
				Details: map[string]any{"flag": "--form-file", "error": err.Error()}}
		}
		if _, hasType := form["type"]; !hasType {
			form["type"] = "form"
		}
		blocks = append(blocks, form)
	}
	for _, spec := range inv.flags.Strings("card") {
		parts := strings.Split(strings.TrimSpace(spec), ":")
		if len(parts) < 2 || len(parts) > 3 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" {
			return nil, &cli.UsageError{Code: "cli.usage", Reason: "invalid_value",
				Details: map[string]any{"flag": "--card", "value": spec, "expected": "<kind>:<id>[:compact|standard]"}}
		}
		card := map[string]any{
			"type":      "entity_card",
			"kind":      strings.TrimSpace(parts[0]),
			"target_id": strings.TrimSpace(parts[1]),
		}
		if len(parts) == 3 && strings.TrimSpace(parts[2]) != "" {
			card["size"] = strings.TrimSpace(parts[2])
		}
		blocks = append(blocks, card)
	}
	return blocks, nil
}

// runTopicHandoff asks the server to evaluate the group's routing rules and
// create the next work item. The note is read from a file so it can be long.
func runTopicHandoff(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	topicID, err := inv.arg(0, "topic-id")
	if err != nil {
		return inv.out.Error(err)
	}
	payload := map[string]any{}
	if value := strings.TrimSpace(inv.flags.String("from")); value != "" {
		payload["from_agent_id"] = value
	}
	if value := strings.TrimSpace(inv.flags.String("to")); value != "" {
		payload["to_agent_id"] = value
	}
	if value := strings.TrimSpace(inv.flags.String("outcome")); value != "" {
		payload["outcome"] = value
	}
	if value := strings.TrimSpace(inv.flags.String("source-run")); value != "" {
		payload["source_run_id"] = value
	}
	if value := strings.TrimSpace(inv.flags.String("dedupe-key")); value != "" {
		payload["dedupe_key"] = value
	}
	if inv.flags.Changed("note-file") {
		note, err := inv.readInput("note-file", "note")
		if err != nil {
			return inv.out.Error(err)
		}
		payload["note"] = note
	} else if value := strings.TrimSpace(inv.flags.String("note")); value != "" {
		payload["note"] = value
	}
	raw, _, err := inv.call(http.MethodPost,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/topics/"+url.PathEscape(topicID)+"/handoffs", nil, payload)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runRoundEnd(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	topicID, err := inv.arg(0, "topic-id")
	if err != nil {
		return inv.out.Error(err)
	}
	roundID := strings.TrimSpace(inv.flags.String("round"))
	if roundID == "" {
		topicRaw, _, err := inv.call(http.MethodGet,
			"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/topics/"+url.PathEscape(topicID), nil, nil)
		if err != nil {
			return inv.out.Error(err)
		}
		var topic struct {
			Round *struct {
				ID string `json:"id"`
			} `json:"round"`
		}
		if err := json.Unmarshal(topicRaw, &topic); err != nil {
			return inv.out.Error(&cli.LocalError{Err: err})
		}
		if topic.Round == nil || topic.Round.ID == "" {
			return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "no_open_round",
				Details: map[string]any{"topic_id": topicID}})
		}
		roundID = topic.Round.ID
	}
	raw, _, err := inv.call(http.MethodPost,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/topics/"+url.PathEscape(topicID)+
			"/rounds/"+url.PathEscape(roundID)+"/end", nil, map[string]any{})
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runSubtopicCreate(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	topicID, err := inv.arg(0, "topic-id")
	if err != nil {
		return inv.out.Error(err)
	}
	title := strings.TrimSpace(inv.flags.String("title"))
	owner := inv.participant("owner", "user")
	if owner == nil {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "missing_flag",
			Details: map[string]any{"flag": "--owner"}})
	}
	first, err := inv.firstMessage("body-file")
	if err != nil {
		return inv.out.Error(err)
	}
	body := map[string]any{"owner": owner, "first_message": first}
	if title != "" {
		body["title"] = title
	}
	if mode := strings.TrimSpace(inv.flags.String("mode")); mode != "" {
		body["mode"] = mode
	}
	if participants := inv.participants("participant"); len(participants) > 0 {
		body["participants"] = participants
	}
	if inv.flags.Changed("background-file") {
		background, err := inv.readInput("background-file", "background")
		if err != nil {
			return inv.out.Error(err)
		}
		body["background"] = background
	}
	fields, err := inv.fieldValues(workspaceID, "subtopic")
	if err != nil {
		return inv.out.Error(err)
	}
	if len(fields) > 0 {
		body["fields"] = fields
	}
	raw, _, err := inv.call(http.MethodPost,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/topics/"+url.PathEscape(topicID)+"/subtopics", nil, body)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runSubtopicStart(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	topicID, err := inv.arg(0, "topic-id")
	if err != nil {
		return inv.out.Error(err)
	}
	raw, _, err := inv.call(http.MethodPost,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/topics/"+url.PathEscape(topicID)+"/start", nil,
		map[string]any{})
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runConclusionPost(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	topicID, err := inv.arg(0, "topic-id")
	if err != nil {
		return inv.out.Error(err)
	}
	body, err := inv.readInput("body-file", "body")
	if err != nil {
		return inv.out.Error(err)
	}
	raw, _, err := inv.call(http.MethodPost,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/topics/"+url.PathEscape(topicID)+"/conclusions", nil,
		map[string]any{"body": body})
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runWorkItemList(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	topicID, err := inv.arg(0, "topic-id")
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.runList(listSpec{
		path: "/api/v1/workspaces/" + url.PathEscape(workspaceID) + "/topics/" +
			url.PathEscape(topicID) + "/work-items",
		columns: []string{"id", "agent_id", "state", "outcome", "triggers", "input_watermark", "created_at"},
	}, nil)
}

func runTopicRunList(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	topicID, err := inv.arg(0, "topic-id")
	if err != nil {
		return inv.out.Error(err)
	}
	query := url.Values{}
	if limit := inv.flags.Int("limit"); limit > 0 {
		query.Set("limit", strconv.Itoa(limit))
	}
	raw, _, err := inv.call(http.MethodGet,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/topics/"+url.PathEscape(topicID)+"/runs", query, nil)
	if err != nil {
		return inv.out.Error(err)
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return inv.out.Error(&cli.LocalError{Err: err})
	}
	return inv.outputList(items, "", false,
		[]string{"id", "state", "agent_id", "attempt_count", "result_outcome", "created_at"})
}

// ---------- Runs and approvals ----------

func runRunGet(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	runID, err := inv.arg(0, "run-id")
	if err != nil {
		return inv.out.Error(err)
	}
	raw, _, err := inv.call(http.MethodGet,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/runs/"+url.PathEscape(runID), nil, nil)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runRunOperations(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	runID, err := inv.arg(0, "run-id")
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.runList(listSpec{
		path: "/api/v1/workspaces/" + url.PathEscape(workspaceID) + "/runs/" + url.PathEscape(runID) + "/operations",
		columns: []string{"id", "permission_point", "state", "can_decide", "decision_blocked_reason",
			"target_resource", "params_digest", "requested_at", "expires_at"},
	}, nil)
}

func runOperationDecide(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	operationID, err := inv.arg(0, "operation-id")
	if err != nil {
		return inv.out.Error(err)
	}
	approve := inv.flags.Bool("approve")
	reject := inv.flags.Bool("reject")
	if approve == reject {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "conflicting_flags",
			Details: map[string]any{"flags": "--approve/--reject"}})
	}
	digest := strings.TrimSpace(inv.flags.String("digest"))
	if digest == "" {
		// Reject before sending the request when the params digest is missing, so UIs or scripts cannot apply a decision to the wrong request.
		return inv.out.Error(&cli.UsageError{Code: "cli.confirmation_required", Reason: "missing_digest",
			Details: map[string]any{"flag": "--digest", "command": "operation decide"}})
	}
	decision := "approved"
	if reject {
		decision = "rejected"
	}
	body := map[string]any{"decision": decision, "params_digest": digest}
	if note := strings.TrimSpace(inv.flags.String("note")); note != "" {
		body["note"] = note
	}
	raw, _, err := inv.call(http.MethodPost,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/operations/"+url.PathEscape(operationID)+"/decision",
		nil, body)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

// ---------- Files ----------

func runFileUpload(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	path := strings.TrimSpace(inv.flags.String("file"))
	if path == "" {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "missing_flag",
			Details: map[string]any{"flag": "--file"}})
	}
	ctx, cancel := context.WithTimeout(context.Background(), inv.timeout())
	defer cancel()
	meta, err := inv.client().UploadFile(ctx, workspaceID, path,
		strings.TrimSpace(inv.flags.String("name")), strings.TrimSpace(inv.flags.String("content-type")))
	if err != nil {
		return inv.out.Error(err)
	}
	encoded, err := json.Marshal(meta)
	if err != nil {
		return inv.out.Error(&cli.LocalError{Err: err})
	}
	return inv.outputRecord(encoded)
}

func runFileGet(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	fileID, err := inv.arg(0, "file-id")
	if err != nil {
		return inv.out.Error(err)
	}
	raw, _, err := inv.call(http.MethodGet,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/files/"+url.PathEscape(fileID), nil, nil)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runFileDownload(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	fileID, err := inv.arg(0, "file-id")
	if err != nil {
		return inv.out.Error(err)
	}
	out := strings.TrimSpace(inv.flags.String("out"))
	if out == "" {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "missing_flag",
			Details: map[string]any{"flag": "--out"}})
	}
	if out == "-" && inv.out.Format == "json" {
		// stdout can carry only one payload: raw bytes and a JSON document are mutually exclusive.
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "conflicting_output",
			Details: map[string]any{"flags": "--out -/--output json"}})
	}
	// Use server metadata before and after the download: a sha256 mismatch leaves no partial file.
	metaRaw, _, err := inv.call(http.MethodGet,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/files/"+url.PathEscape(fileID), nil, nil)
	if err != nil {
		return inv.out.Error(err)
	}
	var meta struct {
		Name     string `json:"name"`
		Checksum string `json:"checksum"`
	}
	if err := json.Unmarshal(metaRaw, &meta); err != nil {
		return inv.out.Error(&cli.LocalError{Err: err})
	}
	response, err := inv.client().WithNoTimeout().OpenFile(context.Background(), workspaceID, fileID)
	if err != nil {
		return inv.out.Error(err)
	}
	defer func() { _ = response.Body.Close() }()
	hasher := sha256.New()
	var target io.Writer
	var tempPath string
	if out == "-" {
		target = io.MultiWriter(inv.stdout, hasher)
	} else {
		if !inv.flags.Bool("overwrite") {
			if _, statErr := os.Stat(out); statErr == nil {
				return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "file_exists",
					Details: map[string]any{"path": out, "flag": "--overwrite"}})
			}
		}
		directory := filepath.Dir(out)
		file, createErr := os.CreateTemp(directory, ".podgents-download-*")
		if createErr != nil {
			return inv.out.Error(&cli.LocalError{Err: createErr})
		}
		tempPath = file.Name()
		defer func() {
			if tempPath != "" {
				_ = os.Remove(tempPath)
			}
		}()
		target = io.MultiWriter(file, hasher)
		defer func() { _ = file.Close() }()
	}
	if _, err := io.Copy(target, response.Body); err != nil {
		return inv.out.Error(&cli.LocalError{Err: err})
	}
	sum := hex.EncodeToString(hasher.Sum(nil))
	if meta.Checksum != "" && !strings.EqualFold(sum, meta.Checksum) {
		return inv.out.Error(&cli.LocalError{Err: fmt.Errorf("checksum mismatch: expected %s, got %s", meta.Checksum, sum)})
	}
	if tempPath != "" {
		if err := os.Rename(tempPath, out); err != nil {
			return inv.out.Error(&cli.LocalError{Err: err})
		}
		tempPath = ""
	}
	if out == "-" {
		return cli.ExitOK
	}
	if inv.out.Format == "json" {
		inv.out.JSON(map[string]any{"saved": true, "path": out, "checksum": meta.Checksum, "name": meta.Name})
		return cli.ExitOK
	}
	inv.out.TextLine("已保存 %s（sha256 %s）", out, meta.Checksum)
	return cli.ExitOK
}

// ---------- Events ----------

func runEventList(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	path := "/api/v1/workspaces/" + url.PathEscape(workspaceID) + "/events"
	cursor := int64(0)
	if inv.flags.Changed("after") {
		cursor = int64(inv.flags.Int("after"))
	}
	limit := inv.flags.Int("limit")
	maxItems := inv.flags.Int("max-items")
	if maxItems <= 0 {
		maxItems = 5000
	}
	items := make([]json.RawMessage, 0, 64)
	truncated := false
	for {
		query := url.Values{}
		if cursor > 0 {
			query.Set("after_sequence", strconv.FormatInt(cursor, 10))
		}
		if limit > 0 {
			query.Set("limit", strconv.Itoa(limit))
		}
		raw, _, err := inv.call(http.MethodGet, path, query, nil)
		if err != nil {
			return inv.out.Error(err)
		}
		var payload struct {
			Items  []json.RawMessage `json:"items"`
			Cursor struct {
				AfterSequence int64 `json:"after_sequence"`
				HasMore       bool  `json:"has_more"`
			} `json:"cursor"`
		}
		if err := json.Unmarshal(raw, &payload); err != nil {
			return inv.out.Error(&cli.LocalError{Err: err})
		}
		items = append(items, payload.Items...)
		if payload.Cursor.AfterSequence > cursor {
			cursor = payload.Cursor.AfterSequence
		}
		if !inv.flags.Bool("all") || !payload.Cursor.HasMore {
			truncated = payload.Cursor.HasMore
			break
		}
		if len(items) >= maxItems {
			truncated = true
			break
		}
	}
	next := ""
	if truncated {
		next = strconv.FormatInt(cursor, 10)
	}
	return inv.outputList(items, next, truncated, []string{"sequence", "type", "occurred_at"})
}

func runEventWatch(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	after := int64(0)
	if inv.flags.Changed("after") {
		after = int64(inv.flags.Int("after"))
	}
	reconnectMax := inv.flags.Int("reconnect")
	if reconnectMax < 0 {
		reconnectMax = 0
	}
	idle := 60 * time.Second
	if inv.flags.Changed("timeout") {
		idle = inv.timeout()
	}
	backoff := time.Second
	attempts := 0
	emitted := 0
	for {
		next, frames, err := inv.watchOnce(workspaceID, after, idle)
		emitted += frames
		if next > after {
			after = next
		}
		if err == nil {
			// Server requested a rebuild (stream.reset): resume from the latest sequence without counting it as a reconnect.
			attempts = 0
			continue
		}
		if errors.Is(err, errStreamClosed) {
			return cli.ExitOK
		}
		var serverErr *cli.ServerError
		if errors.As(err, &serverErr) && serverErr.Status < 500 {
			// 4xx is not transient: reconnecting would only be rejected again.
			return inv.streamFail(err, serverErr.Status, emitted)
		}
		if attempts >= reconnectMax {
			if emitted > 0 {
				return inv.streamFail(&cli.UsageError{Code: "cli.stream_interrupted",
					Reason:  "reconnect_exhausted",
					Details: map[string]any{"attempts": attempts, "after_sequence": after},
					Message: err.Error()}, 0, emitted)
			}
			return inv.out.Error(&cli.UsageError{Code: "cli.stream_interrupted", Reason: "reconnect_exhausted",
				Details: map[string]any{"attempts": attempts, "after_sequence": after}, Message: err.Error()})
		}
		attempts++
		fmt.Fprintf(inv.stderr, "podgents: 事件流中断（%v），%s 后第 %d 次重连\n", err, backoff, attempts)
		time.Sleep(backoff)
		backoff *= 2
	}
}

// streamFail handles failures after streaming records have already been emitted: stdout must stay pure NDJSON,
// so errors go only to stderr while exit codes keep the stable mapping scripts rely on.
func (inv *invocation) streamFail(err error, status, emitted int) int {
	fmt.Fprintf(inv.stderr, "podgents: %v\n", err)
	if status > 0 {
		return cli.ExitCodeFor(status)
	}
	return cli.ExitLocal
}

// errStreamClosed indicates the server ended the stream normally.
var errStreamClosed = errors.New("event stream closed")

// watchOnce connects to the event stream once and outputs NDJSON; returns the last processed sequence.
func (inv *invocation) watchOnce(workspaceID string, after int64, idle time.Duration) (int64, int, error) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	request := cli.Request{
		Method: http.MethodGet,
		Path:   "/api/v1/workspaces/" + url.PathEscape(workspaceID) + "/events/stream",
		Accept: "text/event-stream",
	}
	if after > 0 {
		request.Query = url.Values{"after_sequence": []string{strconv.FormatInt(after, 10)}}
	}
	response, err := inv.client().WithNoTimeout().DoStream(ctx, request)
	if err != nil {
		return after, 0, err
	}
	defer func() { _ = response.Body.Close() }()

	var idleTimer *time.Timer
	if idle > 0 {
		idleTimer = time.AfterFunc(idle, cancel)
		defer idleTimer.Stop()
	}
	reader := bufio.NewReaderSize(response.Body, 64<<10)
	frame, id, data := "", "", ""
	last := after
	frames := 0
	for {
		line, readErr := reader.ReadString('\n')
		if idleTimer != nil {
			idleTimer.Reset(idle)
		}
		if readErr != nil {
			if errors.Is(ctx.Err(), context.Canceled) {
				return last, frames, fmt.Errorf("idle timeout after %s", idle)
			}
			if errors.Is(readErr, io.EOF) {
				return last, frames, io.EOF
			}
			return last, frames, readErr
		}
		trimmed := strings.TrimRight(line, "\r\n")
		switch {
		case trimmed == "":
			// End of a frame: dispatch it.
			if data != "" {
				var payload any
				if err := json.Unmarshal([]byte(data), &payload); err != nil {
					fmt.Fprintf(inv.stderr, "podgents: 无法解析事件数据: %v\n", err)
				} else {
					switch frame {
					case "stream.reset":
						reason, _ := payload.(map[string]any)["reason"].(string)
						latest := toInt64(payload.(map[string]any)["latest_sequence"])
						inv.emitStream(map[string]any{"type": "reset", "reason": reason, "latest_sequence": latest})
						return latest, frames + 1, nil
					case "heartbeat":
						latest := toInt64(payload.(map[string]any)["latest_sequence"])
						if inv.out.Format == "json" {
							inv.emitStream(map[string]any{"type": "heartbeat", "latest_sequence": latest})
							frames++
						}
					default:
						sequence := int64(0)
						if parsed, err := strconv.ParseInt(id, 10, 64); err == nil {
							sequence = parsed
						}
						if sequence > last {
							last = sequence
						}
						inv.emitStream(map[string]any{"type": "event", "sequence": sequence, "event": payload})
						frames++
					}
				}
			}
			frame, id, data = "", "", ""
		case strings.HasPrefix(trimmed, "event:"):
			frame = strings.TrimSpace(strings.TrimPrefix(trimmed, "event:"))
		case strings.HasPrefix(trimmed, "id:"):
			id = strings.TrimSpace(strings.TrimPrefix(trimmed, "id:"))
		case strings.HasPrefix(trimmed, "data:"):
			if data != "" {
				data += "\n"
			}
			data += strings.TrimSpace(strings.TrimPrefix(trimmed, "data:"))
		}
	}
}

// emitStream writes one NDJSON line (the only output form for streaming commands).
func (inv *invocation) emitStream(payload map[string]any) {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return
	}
	fmt.Fprintln(inv.stdout, string(encoded))
}

// ---------- Run logs, cancellation and topic attachments ----------

func runRunLogs(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	runID, err := inv.arg(0, "run-id")
	if err != nil {
		return inv.out.Error(err)
	}
	query := url.Values{}
	if inv.flags.Changed("after") {
		query.Set("after", strconv.FormatInt(int64(inv.flags.Int("after")), 10))
	}
	if inv.flags.Bool("tail") {
		query.Set("tail", "1")
	}
	if limit := inv.flags.Int("limit"); limit > 0 {
		query.Set("limit", strconv.Itoa(limit))
	}
	raw, _, err := inv.call(http.MethodGet,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/runs/"+url.PathEscape(runID)+"/logs", query, nil)
	if err != nil {
		return inv.out.Error(err)
	}
	if inv.out.Format == "json" {
		inv.out.JSON(raw)
		return cli.ExitOK
	}
	var page struct {
		Items   []json.RawMessage `json:"items"`
		LastID  int64             `json:"last_id"`
		HasMore bool              `json:"has_more"`
	}
	if err := json.Unmarshal(raw, &page); err != nil {
		return inv.out.Error(&cli.LocalError{Err: err})
	}
	inv.printRecords(page.Items, []string{"id", "stream", "content", "created_at"})
	if page.HasMore {
		inv.out.TextLine("... 更多日志：用 --after %d 继续。", page.LastID)
	}
	return cli.ExitOK
}

func runRunCancel(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	runID, err := inv.arg(0, "run-id")
	if err != nil {
		return inv.out.Error(err)
	}
	if err := inv.requireYes("run cancel"); err != nil {
		return inv.out.Error(err)
	}
	raw, _, err := inv.call(http.MethodPost,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/runs/"+url.PathEscape(runID)+"/cancel", nil, nil)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

// runRunRetry queues a finished failed or unverified run again under the same logical work.
func runRunRetry(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	runID, err := inv.arg(0, "run-id")
	if err != nil {
		return inv.out.Error(err)
	}
	raw, _, err := inv.call(http.MethodPost,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/runs/"+url.PathEscape(runID)+"/retry", nil, nil)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runTopicCancel(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	topicID, err := inv.arg(0, "topic-id")
	if err != nil {
		return inv.out.Error(err)
	}
	if err := inv.requireYes("topic cancel"); err != nil {
		return inv.out.Error(err)
	}
	raw, _, err := inv.call(http.MethodPost,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/topics/"+url.PathEscape(topicID)+"/cancel", nil, nil)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func runTopicAttachments(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	topicID, err := inv.arg(0, "topic-id")
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.runList(listSpec{
		path:    "/api/v1/workspaces/" + url.PathEscape(workspaceID) + "/topics/" + url.PathEscape(topicID) + "/attachments",
		columns: []string{"file_id", "name", "content_type", "size_bytes", "status", "uploaded_by", "created_at"},
	}, nil)
}

func toInt64(value any) int64 {
	switch typed := value.(type) {
	case float64:
		return int64(typed)
	case int64:
		return typed
	case string:
		parsed, _ := strconv.ParseInt(typed, 10, 64)
		return parsed
	}
	return 0
}

// Reference contract error codes so semantics like "not found" are not written as string literals in the CLI.
var _ = v1.ErrNotFound
