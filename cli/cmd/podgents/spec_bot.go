package main

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

func botBasePath(workspaceID, agentID string) string {
	return "/api/v1/workspaces/" + url.PathEscape(workspaceID) + "/agents/" + url.PathEscape(agentID) + "/bot"
}

func botCommands() []command {
	const base = "/api/v1/workspaces/{ws}/agents/{0}/bot"
	cfgParams := []param{
		bStrCh("delegated-by", "", "delegated user id for autonomous wakeups"), bStrCh("slot", "wake_slot_id", "preferred runtime pool slot id for autonomous wakeups"),
		bIntCh("daily-wake-limit", "", "maximum autonomous wakeups per day (0 disables)"), pFlag(fStr("daily-token-budget", "maximum tokens per day (0 uses workspace model quota only)")),
		bIntCh("min-wake-interval", "min_wake_interval_seconds", "minimum seconds between autonomous wakeups"), pFlag(fBool("quiet-enable", "enable quiet hours for autonomous wakeups")),
		pFlag(fBool("quiet-disable", "disable quiet hours")), pFlag(fStr("quiet-start", "quiet hours start time (HH:MM)")),
		pFlag(fStr("quiet-end", "quiet hours end time (HH:MM)")), pFlag(fStr("quiet-tz", "IANA timezone for quiet hours and daily reset")),
		bToggleReason("heartbeat-enable", "heartbeat-disable", "heartbeat_enabled", "enable periodic heartbeat checks", "disable periodic heartbeat checks", "conflicting_flags"),
		bIntCh("heartbeat-interval", "heartbeat_interval_minutes", "heartbeat interval in minutes (minimum 5)"), bStrCh("heartbeat-prompt", "", "prompt sent on periodic heartbeat wakeups"),
		bStrCh("desktop-preference", "", "desktop routing preference: host_first, virtual_first or virtual_only"),
		bStrCh("desktop-source", "", "virtual desktop source: auto, local or pool"),
		bStrCh("desktop-machine", "desktop_machine_id", "pinned remote virtual desktop host machine id (empty clears to auto-schedule)"),
	}
	const archiveCols = "session_epoch tool start_sequence end_sequence message_count summary_kind title ended_at"
	return []command{
		cmdGet("bot get", "show bot configuration and derived status for an agent", v1.PermTopicMessage, base, "agent"),
		cmdAct("bot enable", "enable always-on bot mode for an agent", v1.PermAgentManageAny, http.MethodPost, base+"/enable", "agent", cfgParams...).
			postBody(func(inv *invocation, _ string, body map[string]any) error { return postBotConfigBody(inv, body, false) }),
		cmdAct("bot update", "update bot configuration for an agent", v1.PermAgentManageAny, http.MethodPatch, base, "agent", cfgParams...).
			postBody(func(inv *invocation, _ string, body map[string]any) error { return postBotConfigBody(inv, body, true) }),
		cmdAct("bot disable", "disable bot mode while preserving home topic, memory and todos", v1.PermAgentManageAny, http.MethodPost, base+"/disable", "agent"),
		cmdAct("bot pause", "pause autonomous bot wakeups", v1.PermAgentManageAny, http.MethodPost, base+"/pause", "agent"),
		cmdAct("bot resume", "resume autonomous bot wakeups", v1.PermAgentManageAny, http.MethodPost, base+"/resume", "agent"),
		cmdAct("bot wake", "trigger an immediate manual wakeup in the bot home topic", v1.PermTopicMessage, http.MethodPost, base+"/wake", "agent",
			bInlineFile("prompt", "prompt-file", "prompt", "inline wake instruction", "file containing wake instruction (- for stdin)", "prompt", false, false, true),
			bStr("slot", "slot_id", "optional runtime pool slot id override")).emptyBody(),
		cmdList("bot wakeups", "list recent bot wakeup records", v1.PermTopicMessage, base+"/wakeups", false,
			"id source status scheduled_at finished_at run_id reason", "agent",
			qStr("source", "", "followup, routine, heartbeat, alert, manual_wake, watcher, webhook, takeover or all"), qStr("status", "", "filter by wakeup status")),
		cmdGet("bot memory get", "read the bot persistent MEMORY.md document", v1.PermTopicMessage, base+"/memory", "agent"),
		cmdAct("bot memory set", "replace the bot persistent MEMORY.md document", v1.PermTopicMessage, http.MethodPut, base+"/memory", "agent",
			bInlineFile("content", "file", "content", "inline Markdown content", "file containing Markdown content (- for stdin)", "content", true, false, false)),
		cmdAct("bot memory append", "append text to the bot persistent MEMORY.md document", v1.PermTopicMessage, http.MethodPost, base+"/memory/append", "agent",
			bInlineFile("content", "file", "content", "inline Markdown text to append", "file containing Markdown text to append (- for stdin)", "content", true, false, false)),
		cmdAct("bot memory clear", "clear the bot persistent MEMORY.md document", v1.PermTopicMessage, http.MethodDelete, base+"/memory", "agent").scope("destructive").confirmYes(),
		cmdList("bot memory list", "list structured long-term memory entries for a bot", v1.PermTopicMessage, base+"/memory/entries", false,
			"id kind status importance pinned retention recall_count summary updated_at", "agent",
			qStr("kind", "", "semantic, episodic, procedural or all"), qStr("status", "", "active (default), archived, superseded or all"),
			qStr("tag", "", "filter by tag"), qBool("pinned", "", "show pinned entries only"), qStr("query", "q", "substring filter across summary and content")),
		cmdAct("bot memory remember", "store an atomic long-term memory entry for a bot", v1.PermTopicMessage, http.MethodPost, base+"/memory/entries", "agent",
			bStr("kind", "", "semantic (default), episodic, or procedural"), bStrReq("summary", "", "concise summary of the memory"),
			bInlineFile("content", "content-file", "content", "detailed memory content", "file containing memory content (- for stdin)", "content", true, false, false),
			bIntCh("importance", "", "importance rating from 1 to 5 (default 3)"), bRepeat("tag", "tags", "repeatable tag", false, true),
			bBoolTrue("pin", "pinned", "pin memory so it never decays"), bStr("supersedes", "supersedes_id", "existing entry id superseded by this memory")),
		cmdAct("bot memory recall", "recall relevant long-term memories using hybrid search, decay, and MMR", v1.PermTopicMessage, http.MethodPost, base+"/memory/recall", "agent",
			bStr("query", "", "natural language recall cue"), bStr("kind", "", "semantic, episodic, procedural or all"),
			bRepeat("tag", "tags", "repeatable tag filter", false, true), bIntCh("limit", "", "maximum memories to return (default 8)"),
			bBoolTrue("include-archived", "", "include archived faded memories"), bBoolFalse("no-reinforce", "reinforce", "do not reinforce recall count or timestamp")).
			scope("read").emptyBody(),
		cmdAct("bot memory update", "update a bot long-term memory entry", v1.PermTopicMessage, http.MethodPatch, base+"/memory/entries/{1}", "agent entry-id",
			bStrCh("kind", "", "semantic, episodic, or procedural"), bStrCh("summary", "", "updated concise summary"),
			bInlineFile("content", "content-file", "content", "updated detailed content", "file containing updated content (- for stdin)", "content", false, true, false),
			bIntCh("importance", "", "updated importance rating (1-5)"), bRepeatClear("tag", "clear-tags", "tags", "replace tags (repeatable)", "clear all tags"),
			bToggleReason("pin", "unpin", "pinned", "pin memory against decay", "unpin memory", "conflicting_flags"),
			bToggleVals("archive", "restore", "status", "archive memory", "restore archived memory to active", "archived", "active", false, "conflicting_flags")).emptyBody(),
		cmdDel("bot memory forget", "permanently delete a bot long-term memory entry", v1.PermTopicMessage, base+"/memory/entries/{1}", "agent entry-id"),
		cmdAct("bot memory consolidate", "archive faded memories, deduplicate overlaps, and optionally distill episodes", v1.PermTopicMessage, http.MethodPost, base+"/memory/consolidate", "agent",
			bBoolTrue("distill", "", "distill older episodic entries when helper LLM is configured")).emptyBody(),
		cmdList("bot archive list", "list archived bot session summaries", v1.PermTopicMessage, base+"/archives", false, archiveCols, "agent"),
		cmdList("bot archive search", "search archived bot session summaries by keyword", v1.PermTopicMessage, base+"/archives", false, archiveCols, "agent",
			qParam(fReq("query", "keyword query"), fieldSpec{flag: "query"})).reqFlags("query"),
		cmdCustom("bot archive messages", "read original messages covered by one archived bot session epoch", v1.PermTopicMessage, "read", "list", 1, runBotArchiveMessages,
			fIntReq("epoch", "archived session epoch number"), fStr("tool", "optional execution tool name when epochs overlap across tools"),
			fInt("after-sequence", "return messages after this sequence within the archive"), fStr("query", "filter messages containing this text")),
		cmdList("bot todo list", "list open-work todos for a bot", v1.PermTopicMessage, base+"/todos", false,
			"id status title due_at follow_up_at version updated_at", "agent", qStr("status", "", "open, done, cancelled or all")),
		cmdAct("bot todo add", "add an open-work todo for a bot", v1.PermTopicMessage, http.MethodPost, base+"/todos", "agent",
			bStrReq("title", "", "short todo title"), bStr("note", "", "optional details"),
			bRFC3339("due-at", "", "optional RFC3339 due time"), bRFC3339("follow-up-at", "", "optional RFC3339 follow-up time")),
		cmdAct("bot todo done", "mark a bot open-work todo as done", v1.PermTopicMessage, http.MethodPatch, base+"/todos/{1}", "agent todo-id").staticBody(map[string]any{"status": "done"}),
		cmdDel("bot todo remove", "remove a bot open-work todo", v1.PermTopicMessage, base+"/todos/{1}", "agent todo-id"),
		cmdList("bot followup list", "list delayed followup wakeups for a bot", v1.PermTopicMessage, base+"/followups", false,
			"id status scheduled_at todo_id prompt reason", "agent", qStr("status", "", "scheduled (default), all, or any wakeup status")),
		cmdAct("bot followup add", "schedule a delayed one-time followup wakeup for a bot", v1.PermTopicMessage, http.MethodPost, base+"/followups", "agent",
			bInlineFile("prompt", "prompt-file", "prompt", "inline wakeup instruction", "file containing wakeup instruction (- for stdin)", "prompt", true, false, true),
			pFlag(fDur("in", "delay from now (e.g. 20m, 2h)")), pFlag(fStr("at", "exact RFC3339 scheduled time")),
			bStr("todo", "todo_id", "optional open-work todo id to link"), bStr("slot", "slot_id", "optional runtime pool slot id override")).
			postBody(postBotFollowupAddBody),
		cmdAct("bot followup cancel", "cancel a scheduled followup wakeup", v1.PermTopicMessage, http.MethodDelete, base+"/followups/{1}", "agent followup-id"),
	}
}

func postBotConfigBody(inv *invocation, body map[string]any, requireNonEmpty bool) error {
	if inv.flags.Bool("quiet-enable") && inv.flags.Bool("quiet-disable") {
		return conflictFlagsErr("quiet-enable", "quiet-disable")
	}
	if inv.flags.Changed("daily-token-budget") {
		parsed, err := strconv.ParseInt(strings.TrimSpace(inv.flags.String("daily-token-budget")), 10, 64)
		if err != nil || parsed < 0 {
			return usageErr("invalid_value", map[string]any{"flag": "--daily-token-budget", "reason": "non_negative_integer_required"})
		}
		body["daily_token_budget"] = parsed
	}
	if inv.anyChanged([]string{"quiet-enable", "quiet-disable", "quiet-start", "quiet-end", "quiet-tz"}) {
		body["quiet_hours"] = map[string]any{
			"enabled": inv.flags.Bool("quiet-enable") && !inv.flags.Bool("quiet-disable"),
			"start":   strings.TrimSpace(inv.flags.String("quiet-start")), "end": strings.TrimSpace(inv.flags.String("quiet-end")),
			"timezone": strings.TrimSpace(inv.flags.String("quiet-tz")),
		}
	}
	if requireNonEmpty && len(body) == 0 {
		return usageErr("missing_flag", map[string]any{"detail": "at least one configuration flag is required"})
	}
	return nil
}

func postBotFollowupAddBody(inv *invocation, _ string, body map[string]any) error {
	if p, _ := body["prompt"].(string); p == "" {
		return missingFlagErr("--prompt/--prompt-file")
	}
	hasIn, hasAt := inv.flags.Changed("in"), inv.flags.Changed("at")
	if hasIn && hasAt {
		return conflictFlagsErr("in", "at")
	}
	if !hasIn && !hasAt {
		return missingFlagErr("--in/--at")
	}
	if hasIn {
		secs := int(inv.flags.Duration("in") / time.Second)
		if secs <= 0 {
			return usageErr("invalid_value", map[string]any{"flag": "--in", "reason": "positive_duration_required"})
		}
		body["in_seconds"] = secs
		return nil
	}
	parsed, err := time.Parse(time.RFC3339, strings.TrimSpace(inv.flags.String("at")))
	if err != nil {
		return usageErr("invalid_value", map[string]any{"flag": "--at", "reason": "invalid_rfc3339"})
	}
	body["scheduled_at"] = parsed.UTC().Format(time.RFC3339)
	return nil
}

func runBotArchiveMessages(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	agentID, err := inv.arg(0, "agent")
	if err != nil {
		return inv.out.Error(err)
	}
	epoch := inv.flags.Int("epoch")
	if epoch < 1 {
		return inv.out.Error(usageErr("invalid_value", map[string]any{"flag": "--epoch", "reason": "positive_integer_required"}))
	}
	base, _ := buildQueryFromSpecs(inv, []fieldSpec{{flag: "tool"}, {flag: "query"}})
	return inv.runMessagePages(botBasePath(ws, agentID)+"/archives/"+strconv.Itoa(epoch)+"/messages", base, int64(inv.flags.Int("after-sequence")))
}
