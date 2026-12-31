package main

import (
	"net/http"
	"strings"

	"github.com/podgents/podgents/cli/internal/cli"
	v1 "github.com/podgents/podgents/contracts/go/v1"
)

func collabCommands() []command {
	const wsBase = "/api/v1/workspaces/{ws}"
	return []command{
		cmdList("topic list", "list visible topics", v1.PermTopicMessage, wsBase+"/topics", true,
			"id title status visibility mode watermark updated_at", "",
			qStr("q", "", "search text"), qStr("kind", "", "standard (default), bot_home or all"),
			qStr("status", "", "todo, in_progress, awaiting_feedback, done or cancelled"),
			qStr("project", "project_id", "project id"), qStr("participant", "participant_id", "participant id"),
			qStr("parent", "parent_topic_id", "parent topic id (list subtopics)")),
		cmdGet("topic get", "show one topic", v1.PermTopicMessage, wsBase+"/topics/{0}", "topic-id"),
		cmdAct("topic create", "create a topic with its first message", v1.PermTopicCreate, http.MethodPost, wsBase+"/topics", "",
			pFlag(fStr("title", "topic title (generated from the first message when omitted)")),
			pFlag(fReq("body-file", "file with the first message body (- for stdin)")),
			pFlag(fStr("body-format", "markdown, code or attachment_only (default markdown)")),
			pFlag(fReq("visibility", "public or private")), pFlag(fReq("mode", "directed or free")),
			pFlag(fStr("owner", "user:<id> or agent:<id>")), pRep(fStr("participant", "repeatable user:<id> or agent:<id>")),
			pRep(fStr("mention", "repeatable mention (user id or agent id)")), pFlag(fStr("project", "project id")),
			pFlag(fStr("group", "work group id")), pRep(fStr("field", "repeatable key=value extension field")),
			pFlag(fStr("direct-model-preset", "workspace direct-model preset id")),
			pFlag(fStr("direct-model", "direct-model id override")),
			pFlag(fStr("direct-runtime-kind", "machine, official or local")),
			pFlag(fStr("direct-machine", "direct-model machine id override")),
			pFlag(fStr("direct-tool", "direct-model runtime tool override")),
			pFlag(fStr("direct-thinking", "direct-model thinking level override")),
			pFlag(fBool("direct-fast", "enable fast mode for direct-model chat"))).
			reqFlags("visibility/mode").buildBody(buildTopicCreateBody),
		cmdAct("topic update", "update topic status, people, visibility or fields", v1.PermTopicManage, http.MethodPatch, wsBase+"/topics/{0}", "topic-id",
			pFlag(fStr("title", "topic title")), pFlag(fStr("status", "todo, in_progress, awaiting_feedback, done or cancelled")),
			pFlag(fStr("mode", "directed or free")), pFlag(fStr("visibility", "public or private")),
			pFlag(fStr("owner", "user:<id> or agent:<id>")), pRep(fStr("participant", "repeatable participant; replaces the full list")),
			pFlag(fStr("project", "project id, or none to clear")), pRep(fStr("field", "repeatable key=value extension field")),
			pFlag(fStr("direct-model-preset", "workspace direct-model preset id")),
			pFlag(fStr("direct-model", "direct-model id override")),
			pFlag(fStr("direct-runtime-kind", "machine, official or local")),
			pFlag(fStr("direct-machine", "direct-model machine id override")),
			pFlag(fStr("direct-tool", "direct-model runtime tool override")),
			pFlag(fStr("direct-thinking", "direct-model thinking level override")),
			pFlag(fBool("direct-fast", "enable fast mode for direct-model chat"))).
			buildBody(buildTopicUpdateBody),
		cmdCustom("topic message list", "read topic messages (--latest for the newest window)", v1.PermTopicMessage, "read", "list", 1, runMessageList,
			fInt("after-sequence", "return messages after this sequence"), fInt("to-sequence", "return messages up to and including this sequence"),
			fStr("query", "filter messages containing this text"), fInt("latest", "return the newest N messages using the topic watermark")),
		cmdList("topic attachments", "list attachments of a topic", v1.PermTopicMessage, wsBase+"/topics/{0}/attachments", false,
			"file_id name content_type size_bytes status uploaded_by created_at", "topic-id"),
		cmdGet("topic resources", "list workspace resources referenced in a topic", v1.PermTopicMessage, wsBase+"/topics/{0}/resources", "topic-id"),
		cmdAct("topic handoff", "hand off work using the work group routing rules", v1.PermTopicMessage, http.MethodPost, wsBase+"/topics/{0}/handoffs", "topic-id",
			bStr("from", "from_agent_id", "source agent id (defaults to the run's agent)"), bStr("to", "to_agent_id", "target agent id; only for a choose rule"),
			bStr("outcome", "", "declared handoff outcome"),
			bInlineFile("note", "note-file", "note", "handoff note", "file with the handoff note (- for stdin)", "note", false, false, false),
			bStr("source-run", "source_run_id", "run that produced the work (defaults to the current run)"), bStr("dedupe-key", "", "idempotency key for retries")).emptyBody(),
		cmdCustom("topic message post", "post a message (optionally with attachments, console cards, forms, or rich blocks)", v1.PermTopicMessage, "write", "single", 1, runMessagePost,
			fStr("body-file", "file with the message body (- for stdin)"), fStr("body-format", "markdown, code or attachment_only (default markdown)"),
			fStr("blocks-file", "JSON file with rich message blocks array or single block object (- for stdin)"),
			fStr("form-file", "JSON file defining an interactive form block (- for stdin)"), fStr("card", "repeatable console entity card: <kind>:<id>[:compact|standard]"),
			fStr("mention", "repeatable mention (user id or agent id)"), fStr("attach", "repeatable local file to upload and attach"),
			fStr("client-message-id", "client idempotency id for cross-key retries")).repeatable("card mention attach"),
		cmdCustom("topic round end", "end the current round of automatic replies", v1.PermTopicMessage, "write", "single", 1, runRoundEnd,
			fStr("round", "round id (default: the open round)")),
		cmdAct("topic cancel", "request cancellation of all current work in a topic", v1.PermTopicMessage, http.MethodPost, wsBase+"/topics/{0}/cancel", "topic-id").confirmYes(),
		cmdAct("topic subtopic create", "create a subtopic under a topic", v1.PermSubtopicCreate, http.MethodPost, wsBase+"/topics/{0}/subtopics", "topic-id",
			pFlag(fStr("title", "subtopic title (generated from the first message when omitted)")),
			pFlag(fReq("body-file", "file with the first message body (- for stdin)")), pFlag(fStr("body-format", "markdown, code or attachment_only")),
			pFlag(fStr("mode", "directed or free")), pFlag(fReq("owner", "user:<id> or agent:<id>")), pRep(fStr("participant", "repeatable participant")),
			pRep(fStr("mention", "repeatable mention (user id or agent id)")), pFlag(fStr("background-file", "file with background text (- for stdin)")),
			pRep(fStr("field", "repeatable key=value extension field"))).buildBody(buildSubtopicCreateBody),
		cmdAct("topic start", "start a dormant subtopic", v1.PermTopicMessage, http.MethodPost, wsBase+"/topics/{0}/start", "topic-id").emptyBody(),
		cmdAct("topic conclusion post", "post a subtopic conclusion to the parent topic", v1.PermTopicManage, http.MethodPost, wsBase+"/topics/{0}/conclusions", "topic-id",
			bFileText("body-file", "body", "file with the conclusion body (- for stdin)", "body", true, false)),
		cmdList("topic work-item list", "list trigger work items of a topic", v1.PermTopicMessage, wsBase+"/topics/{0}/work-items", false,
			"id agent_id state outcome triggers input_watermark created_at", "topic-id"),
		cmdList("topic run list", "list runs of a topic (newest first)", v1.PermTopicMessage, wsBase+"/topics/{0}/runs", false,
			"id state agent_id attempt_count result_outcome created_at", "topic-id").singleShot(false).extraQuery(fieldSpec{flag: "limit", kind: fkIntPos}),

		cmdGet("run get", "show one run with attempts and usage", v1.PermTopicMessage, wsBase+"/runs/{0}", "run-id"),
		cmdList("run operations", "list elevation requests of a run", v1.PermTopicMessage, wsBase+"/runs/{0}/operations", false,
			"id permission_point state can_decide decision_blocked_reason target_resource params_digest requested_at expires_at", "run-id"),
		cmdCustom("run logs", "read a run's runtime log page", v1.PermTopicMessage, "read", "single", 1, runRunLogs,
			fInt("after", "return chunks after this chunk id"), fBool("tail", "return the newest chunks instead of the first page")),
		cmdAct("run cancel", "request cancellation of a run", v1.PermTopicMessage, http.MethodPost, wsBase+"/runs/{0}/cancel", "run-id").confirmYes(),
		cmdAct("run retry", "queue a failed or unverified run again", v1.PermTopicMessage, http.MethodPost, wsBase+"/runs/{0}/retry", "run-id"),
		cmdAct("operation decide", "approve or reject an elevation request (interactive session only)", "", http.MethodPost, wsBase+"/operations/{0}/decision", "operation-id",
			pFlag(fBool("approve", "approve this request")), pFlag(fBool("reject", "reject this request")),
			pFlag(fReq("digest", "params digest read from run operations")), pFlag(fStr("note", "decision note"))).
			scope("destructive").destructive().buildBody(buildOperationDecideBody),

		cmdCustom("file upload", "upload a file (server deduplicates by sha256)", v1.PermFileUpload, "write", "single", 0, runFileUpload,
			fReq("file", "local file path"), fStr("name", "display name (default: file name)"), fStr("content-type", "content type override")),
		cmdGet("file get", "show file metadata", v1.PermFileDownload, wsBase+"/files/{0}", "file-id"),
		cmdCustom("file download", "download a file and verify its checksum", v1.PermFileDownload, "read", "single", 1, runFileDownload,
			fReq("out", "destination path (- for raw stdout)"), fBool("overwrite", "overwrite an existing file")),

		cmdCustom("event list", "read events from a sequence", v1.PermEventRead, "read", "list", 0, runEventList, fInt("after", "return events after this sequence")),
		cmdCustom("event watch", "follow events as NDJSON with cursor recovery", v1.PermEventRead, "read", "stream", 0, runEventWatch,
			fInt("after", "resume after this sequence"), fIntDef("reconnect", "5", "max reconnect attempts")),
	}
}

func (inv *invocation) firstMessage(bodyFlag string) (map[string]any, error) {
	body, err := inv.readInput(bodyFlag, "body")
	if err != nil {
		return nil, err
	}
	format := strings.TrimSpace(inv.flags.String("body-format"))
	if format == "" {
		format = "markdown"
	}
	msg := map[string]any{"body": body, "body_format": format}
	if m := inv.mentions("mention"); len(m) > 0 {
		msg["mentions"] = m
	}
	return msg, nil
}

func buildTopicCreateBody(inv *invocation, ws string) (any, error) {
	first, err := inv.firstMessage("body-file")
	if err != nil {
		return nil, err
	}
	fields, err := inv.fieldValues(ws, "topic")
	if err != nil {
		return nil, err
	}
	body := map[string]any{"visibility": strings.TrimSpace(inv.flags.String("visibility")), "mode": strings.TrimSpace(inv.flags.String("mode")), "first_message": first}
	for _, f := range []fieldSpec{{flag: "title"}, {flag: "project", key: "project_id"}, {flag: "group", key: "group_id"}} {
		_ = applyBodyField(inv, body, f)
	}
	if owner := inv.participant("owner", "user"); owner != nil {
		body["owner"] = owner
	}
	if p := inv.participants("participant"); len(p) > 0 {
		body["participants"] = p
	}
	if dm := inv.directModelPayload(); dm != nil {
		body["direct_model"] = dm
	}
	if len(fields) > 0 {
		body["fields"] = fields
	}
	return body, nil
}

func (inv *invocation) directModelPayload() map[string]any {
	flags := []string{
		"direct-model-preset", "direct-model", "direct-runtime-kind",
		"direct-machine", "direct-tool", "direct-thinking", "direct-fast",
	}
	anySet := false
	for _, name := range flags {
		if inv.flags.Changed(name) {
			anySet = true
			break
		}
	}
	if !anySet {
		return nil
	}
	dm := map[string]any{}
	if v := strings.TrimSpace(inv.flags.String("direct-model-preset")); v != "" {
		dm["preset_id"] = v
	}
	if v := strings.TrimSpace(inv.flags.String("direct-model")); v != "" {
		dm["model"] = v
	}
	if v := strings.TrimSpace(inv.flags.String("direct-runtime-kind")); v != "" {
		dm["runtime_kind"] = v
	}
	if v := strings.TrimSpace(inv.flags.String("direct-machine")); v != "" {
		dm["machine_id"] = v
	}
	if v := strings.TrimSpace(inv.flags.String("direct-tool")); v != "" {
		dm["tool"] = v
	}
	if inv.flags.Changed("direct-thinking") {
		dm["thinking_level"] = strings.TrimSpace(inv.flags.String("direct-thinking"))
	}
	if inv.flags.Changed("direct-fast") {
		dm["fast_mode"] = inv.flags.Bool("direct-fast")
	}
	return dm
}

func buildTopicUpdateBody(inv *invocation, ws string) (any, error) {
	body := map[string]any{}
	for _, f := range []fieldSpec{{flag: "title", changed: true}, {flag: "status", changed: true}, {flag: "mode", changed: true}, {flag: "visibility", changed: true}} {
		_ = applyBodyField(inv, body, f)
	}
	if inv.flags.Changed("owner") {
		body["owner"] = inv.participant("owner", "user")
	}
	if inv.flags.Changed("participant") {
		body["participants"] = inv.participants("participant")
	}
	if inv.flags.Changed("project") {
		p := strings.TrimSpace(inv.flags.String("project"))
		if p == "none" {
			p = ""
		}
		body["project_id"] = p
	}
	if dm := inv.directModelPayload(); dm != nil {
		body["direct_model"] = dm
	}
	if fields, err := inv.fieldValues(ws, "topic"); err != nil {
		return nil, err
	} else if len(fields) > 0 {
		body["fields"] = fields
	}
	if len(body) == 0 {
		return nil, &cli.UsageError{Code: "cli.usage", Reason: "nothing_to_update"}
	}
	return body, nil
}

func buildSubtopicCreateBody(inv *invocation, ws string) (any, error) {
	owner := inv.participant("owner", "user")
	if owner == nil {
		return nil, &cli.UsageError{Code: "cli.usage", Reason: "missing_flag", Details: map[string]any{"flag": "--owner"}}
	}
	first, err := inv.firstMessage("body-file")
	if err != nil {
		return nil, err
	}
	body := map[string]any{"owner": owner, "first_message": first}
	for _, f := range []fieldSpec{{flag: "title"}, {flag: "mode"}, {flag: "background-file", key: "background", kind: fkFileText, changed: true, label: "background"}} {
		if err := applyBodyField(inv, body, f); err != nil {
			return nil, err
		}
	}
	if p := inv.participants("participant"); len(p) > 0 {
		body["participants"] = p
	}
	if fields, err := inv.fieldValues(ws, "subtopic"); err != nil {
		return nil, err
	} else if len(fields) > 0 {
		body["fields"] = fields
	}
	return body, nil
}

func buildOperationDecideBody(inv *invocation, _ string) (any, error) {
	approve, reject := inv.flags.Bool("approve"), inv.flags.Bool("reject")
	if approve == reject {
		return nil, &cli.UsageError{Code: "cli.usage", Reason: "conflicting_flags", Details: map[string]any{"flags": "--approve/--reject"}}
	}
	digest := strings.TrimSpace(inv.flags.String("digest"))
	if digest == "" {
		return nil, &cli.UsageError{Code: "cli.confirmation_required", Reason: "missing_digest", Details: map[string]any{"flag": "--digest", "command": "operation decide"}}
	}
	decision := "approved"
	if reject {
		decision = "rejected"
	}
	body := map[string]any{"decision": decision, "params_digest": digest}
	if note := strings.TrimSpace(inv.flags.String("note")); note != "" {
		body["note"] = note
	}
	return body, nil
}
