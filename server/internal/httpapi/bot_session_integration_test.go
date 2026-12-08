package httpapi_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

func decodeLease(t *testing.T, resp response) *v1.RunLease {
	t.Helper()
	var claim v1.RunClaimResponse
	if err := json.Unmarshal(resp.raw, &claim); err != nil {
		t.Fatalf("decode claim from %s: %v", string(resp.raw), err)
	}
	if claim.Lease == nil {
		t.Fatalf("expected non-nil lease, got reason=%q", claim.Reason)
	}
	return claim.Lease
}

// TestBotSeamlessSessionContinuity exercises zero-config delta ResumePrompt continuation,
// selective MEMORY.md/todo delta injection, invisible config-drift renewal, and immediate
// overflow/stale-session recovery.
func TestBotSeamlessSessionContinuity(t *testing.T) {
	env := newBotTestEnv(t, "test_bot_session_continuity")
	token, _ := env.registerUser("sess-owner@example.com", "Owner")
	wsResp := env.request(http.MethodPost, "/api/v1/workspaces", token, map[string]any{"name": "Session WS"})
	expectStatus(t, wsResp, http.StatusCreated, "create workspace")
	wsID := str(wsResp.body, "id")
	machineID, machineToken := env.enrollDualToolMachine(token, wsID, 2)
	agentID := env.createDualSlotAgent(token, wsID, machineID, "SessionBot", "private")

	enableResp := env.request(http.MethodPost, "/api/v1/workspaces/"+wsID+"/agents/"+agentID+"/bot/enable", token, map[string]any{})
	expectStatus(t, enableResp, http.StatusOK, "enable bot")
	homeTopicID := str(enableResp.body, "home_topic_id")
	if homeTopicID == "" {
		t.Fatal("missing home_topic_id")
	}

	memResp := env.request(http.MethodPut, "/api/v1/workspaces/"+wsID+"/agents/"+agentID+"/bot/memory", token, map[string]any{
		"content": "Always respond concisely in Chinese.",
	})
	expectStatus(t, memResp, http.StatusOK, "set initial memory")

	sendAndClaim := func(body string) *v1.RunLease {
		t.Helper()
		msgResp := env.request(http.MethodPost, "/api/v1/workspaces/"+wsID+"/topics/"+homeTopicID+"/messages", token, map[string]any{
			"body": body,
		})
		expectStatus(t, msgResp, http.StatusOK, "post home message")
		claimResp := env.request(http.MethodPost, "/api/v1/machines/runs/claim", machineToken, map[string]any{
			"daemon_instance": "daemon-sess", "capacity": 2,
		})
		expectStatus(t, claimResp, http.StatusOK, "claim run")
		return decodeLease(t, claimResp)
	}

	startAndFinish := func(lease *v1.RunLease, reuse, dirReuse, gap, sessionRef, reply string, inputTok, cacheRead int64) {
		t.Helper()
		startResp := env.request(http.MethodPost, "/api/v1/machines/runs/"+lease.RunID+"/started", machineToken, map[string]any{
			"attempt_id":      lease.AttemptID,
			"daemon_instance": "daemon-sess",
			"tool":            lease.Tool,
			"tool_version":    "2.1.0",
			"model":           lease.Model,
			"session_reuse":   reuse,
			"dir_reuse":       dirReuse,
			"session_ref":     sessionRef,
			"dir_ref":         lease.DirRef,
			"context_gap":     gap,
			"started_at":      env.now().UTC().Format(time.RFC3339),
		})
		expectStatus(t, startResp, http.StatusOK, "start attempt")
		resResp := env.request(http.MethodPost, "/api/v1/machines/runs/"+lease.RunID+"/result", machineToken, map[string]any{
			"attempt_id":      lease.AttemptID,
			"daemon_instance": "daemon-sess",
			"state":           "succeeded",
			"outcome":         "replied",
			"reply":           map[string]any{"body_format": "markdown", "body": reply},
			"duration_ms":     500,
			"session_ref":     sessionRef,
			"dir_ref":         lease.DirRef,
			"usage": map[string]any{
				"input_tokens":      inputTok,
				"output_tokens":     200,
				"cache_read_tokens": cacheRead,
				"completeness":      "complete",
			},
		})
		expectStatus(t, resResp, http.StatusOK, "report result")
	}

	// Turn 1: Fresh session bootstrap with full DynamicContext and MEMORY.md.
	lease1 := sendAndClaim("Let's inspect server/internal/run/context.go")
	if lease1.SessionAvailable || lease1.ResumePrompt != "" || lease1.ForceNewSession {
		t.Fatalf("turn 1 should be fresh bootstrap: avail=%v force=%v resumeLen=%d",
			lease1.SessionAvailable, lease1.ForceNewSession, len(lease1.ResumePrompt))
	}
	if !strings.Contains(lease1.DynamicContext, "Always respond concisely in Chinese.") {
		t.Fatalf("turn 1 bootstrap missing MEMORY.md")
	}
	startAndFinish(lease1, "new", "new", "", "sess-live-1", "Inspecting context.go now.", 4000, 0)

	// Turn 2: Even after long idle time and high token counts, the runtime session is seamlessly
	// resumed with a lean delta ResumePrompt so native runtime compaction and prompt cache stay intact.
	env.advance(3 * time.Hour)
	lease2 := sendAndClaim("Also check the daemon tests please")
	if !lease2.SessionAvailable || lease2.SessionRef != "sess-live-1" || lease2.ForceNewSession {
		t.Fatalf("turn 2 should resume sess-live-1 without forced rotation: avail=%v ref=%q force=%v",
			lease2.SessionAvailable, lease2.SessionRef, lease2.ForceNewSession)
	}
	if lease2.ResumePrompt == "" {
		t.Fatal("turn 2 must provide lean ResumePrompt")
	}
	if strings.Contains(lease2.ResumePrompt, "Always respond concisely in Chinese.") {
		t.Fatalf("turn 2 ResumePrompt should not repeat unchanged MEMORY.md: %s", lease2.ResumePrompt)
	}
	if strings.Contains(lease2.ResumePrompt, "context.go") {
		t.Fatalf("turn 2 ResumePrompt should not repeat already-synced turn 1 message: %s", lease2.ResumePrompt)
	}
	if !strings.Contains(lease2.ResumePrompt, "Also check the daemon tests please") {
		t.Fatalf("turn 2 ResumePrompt missing new delta message: %s", lease2.ResumePrompt)
	}
	startAndFinish(lease2, "resumed", "resumed", "", "sess-live-1", "Daemon tests look green.", 150000, 140000)

	// Turn 3: When MEMORY.md changes, only the updated memory snapshot is sent in ResumePrompt.
	env.advance(2 * time.Minute)
	expectStatus(t, env.request(http.MethodPut, "/api/v1/workspaces/"+wsID+"/agents/"+agentID+"/bot/memory", token, map[string]any{
		"content": "Always respond concisely in Chinese. Prefer Go table tests.",
	}), http.StatusOK, "update memory")
	lease3 := sendAndClaim("Continue with the next check")
	if !lease3.SessionAvailable || lease3.SessionRef != "sess-live-1" || lease3.ForceNewSession {
		t.Fatalf("turn 3 should still resume sess-live-1: avail=%v ref=%q force=%v",
			lease3.SessionAvailable, lease3.SessionRef, lease3.ForceNewSession)
	}
	if !strings.Contains(lease3.ResumePrompt, "Prefer Go table tests.") {
		t.Fatalf("turn 3 ResumePrompt missing updated MEMORY.md: %s", lease3.ResumePrompt)
	}
	startAndFinish(lease3, "resumed", "resumed", "", "sess-live-1", "All checks done.", 155000, 148000)

	// Turn 4: Stale/overflow runtime failure -> immediate 0-backoff retry forces a clean new session.
	env.advance(1 * time.Minute)
	lease4 := sendAndClaim("Inspect this massive file")
	startResp4 := env.request(http.MethodPost, "/api/v1/machines/runs/"+lease4.RunID+"/started", machineToken, map[string]any{
		"attempt_id": lease4.AttemptID, "daemon_instance": "daemon-sess", "tool": lease4.Tool,
		"tool_version": "2.1.0", "model": lease4.Model, "session_reuse": "resumed", "dir_reuse": "resumed",
		"session_ref": "sess-live-1", "dir_ref": lease4.DirRef, "started_at": env.now().UTC().Format(time.RFC3339),
	})
	expectStatus(t, startResp4, http.StatusOK, "start turn 4")
	failResp4 := env.request(http.MethodPost, "/api/v1/machines/runs/"+lease4.RunID+"/result", machineToken, map[string]any{
		"attempt_id": lease4.AttemptID, "daemon_instance": "daemon-sess", "state": "failed",
		"duration_ms": 100, "dir_ref": lease4.DirRef,
		"failure": map[string]any{
			"stage": "context", "reason": "context_overflow", "retryable": true, "continue_key": "rotate_session",
			"detail": "prompt is too long",
		},
	})
	expectStatus(t, failResp4, http.StatusOK, "report overflow failure")

	retryClaim := env.request(http.MethodPost, "/api/v1/machines/runs/claim", machineToken, map[string]any{
		"daemon_instance": "daemon-sess", "capacity": 2,
	})
	expectStatus(t, retryClaim, http.StatusOK, "claim overflow retry")
	lease4Retry := decodeLease(t, retryClaim)
	if !lease4Retry.ForceNewSession || lease4Retry.RotationReason != "overflow_recovery" {
		t.Fatalf("overflow retry must ForceNewSession with overflow_recovery, got force=%v reason=%q",
			lease4Retry.ForceNewSession, lease4Retry.RotationReason)
	}
	if lease4Retry.SessionAvailable || lease4Retry.SessionRef != "" || lease4Retry.ResumePrompt != "" {
		t.Fatalf("recovered lease should start fresh: avail=%v ref=%q resumeLen=%d",
			lease4Retry.SessionAvailable, lease4Retry.SessionRef, len(lease4Retry.ResumePrompt))
	}
	startAndFinish(lease4Retry, "rebuilt", "resumed", "session_rotated:overflow_recovery", "sess-live-2", "Recovered smoothly!", 4200, 0)

	// Turn 5: Agent role/config change seamlessly renews the session on config_drift.
	env.advance(1 * time.Minute)
	getAgentResp := env.request(http.MethodGet, "/api/v1/workspaces/"+wsID+"/agents/"+agentID, token, nil)
	expectStatus(t, getAgentResp, http.StatusOK, "get agent before config update")
	updateBody := map[string]any{
		"name":         getAgentResp.body["name"],
		"visibility":   getAgentResp.body["visibility"],
		"role_prompt":  "Updated specialist instructions for continuous bot work.",
		"runtime_pool": getAgentResp.body["runtime_pool"],
	}
	putResp := env.requestWithHeaders(http.MethodPut, "/api/v1/workspaces/"+wsID+"/agents/"+agentID, token, updateBody, map[string]string{"If-Match": "1"})
	expectStatus(t, putResp, http.StatusOK, "update agent config")
	lease5 := sendAndClaim("Apply the new specialist guidelines")
	if !lease5.ForceNewSession || lease5.RotationReason != "config_drift" {
		t.Fatalf("config update should trigger config_drift fresh session, got force=%v reason=%q",
			lease5.ForceNewSession, lease5.RotationReason)
	}
	startAndFinish(lease5, "rebuilt", "resumed", "session_rotated:config_drift", "sess-live-3", "Applied updated guidelines.", 4100, 0)
}

// TestBotSessionConcurrentMessagePreservedAcrossReply verifies that a user message posted while
// a bot run is executing is never skipped when the in-flight run posts its reply at a higher sequence.
func TestBotSessionConcurrentMessagePreservedAcrossReply(t *testing.T) {
	env := newBotTestEnv(t, "test_bot_session_concurrent_msg")
	token, _ := env.registerUser("sess-race-owner@example.com", "Owner")
	wsResp := env.request(http.MethodPost, "/api/v1/workspaces", token, map[string]any{"name": "Session Race WS"})
	expectStatus(t, wsResp, http.StatusCreated, "create workspace")
	wsID := str(wsResp.body, "id")
	machineID, machineToken := env.enrollDualToolMachine(token, wsID, 2)
	agentID := env.createDualSlotAgent(token, wsID, machineID, "RaceBot", "private")

	enableResp := env.request(http.MethodPost, "/api/v1/workspaces/"+wsID+"/agents/"+agentID+"/bot/enable", token, map[string]any{})
	expectStatus(t, enableResp, http.StatusOK, "enable bot")
	homeTopicID := str(enableResp.body, "home_topic_id")

	claimNext := func() *v1.RunLease {
		t.Helper()
		claimResp := env.request(http.MethodPost, "/api/v1/machines/runs/claim", machineToken, map[string]any{
			"daemon_instance": "daemon-race", "capacity": 2,
		})
		expectStatus(t, claimResp, http.StatusOK, "claim run")
		return decodeLease(t, claimResp)
	}
	startRun := func(lease *v1.RunLease, reuse, dirReuse, sessionRef string) {
		t.Helper()
		startResp := env.request(http.MethodPost, "/api/v1/machines/runs/"+lease.RunID+"/started", machineToken, map[string]any{
			"attempt_id": lease.AttemptID, "daemon_instance": "daemon-race", "tool": lease.Tool,
			"tool_version": "2.1.0", "model": lease.Model, "session_reuse": reuse, "dir_reuse": dirReuse,
			"session_ref": sessionRef, "dir_ref": lease.DirRef, "started_at": env.now().UTC().Format(time.RFC3339),
		})
		expectStatus(t, startResp, http.StatusOK, "start run")
	}
	finishRun := func(lease *v1.RunLease, sessionRef, reply string, tokens int64) {
		t.Helper()
		resResp := env.request(http.MethodPost, "/api/v1/machines/runs/"+lease.RunID+"/result", machineToken, map[string]any{
			"attempt_id": lease.AttemptID, "daemon_instance": "daemon-race", "state": "succeeded",
			"outcome": "replied", "reply": map[string]any{"body_format": "markdown", "body": reply},
			"duration_ms": 300, "session_ref": sessionRef, "dir_ref": lease.DirRef,
			"usage": map[string]any{
				"input_tokens": tokens, "output_tokens": 120, "cache_read_tokens": tokens / 2,
				"completeness": "complete",
			},
		})
		expectStatus(t, resResp, http.StatusOK, "finish run")
	}

	// Turn 1 establishes session sess-race-1.
	expectStatus(t, env.request(http.MethodPost, "/api/v1/workspaces/"+wsID+"/topics/"+homeTopicID+"/messages", token, map[string]any{
		"body": "Initial task setup",
	}), http.StatusOK, "post turn 1")
	lease1 := claimNext()
	startRun(lease1, "new", "new", "sess-race-1")
	finishRun(lease1, "sess-race-1", "Initial setup complete.", 3000)

	// Turn 2 starts executing.
	env.advance(1 * time.Minute)
	expectStatus(t, env.request(http.MethodPost, "/api/v1/workspaces/"+wsID+"/topics/"+homeTopicID+"/messages", token, map[string]any{
		"body": "First question while busy",
	}), http.StatusOK, "post turn 2")
	lease2 := claimNext()
	startRun(lease2, "resumed", "resumed", "sess-race-1")

	// While Turn 2 is still running, user sends an intervening message before Turn 2 posts its reply.
	expectStatus(t, env.request(http.MethodPost, "/api/v1/workspaces/"+wsID+"/topics/"+homeTopicID+"/messages", token, map[string]any{
		"body": "CRITICAL_INTERVENING_DETAIL_42",
	}), http.StatusOK, "post concurrent message")

	// Turn 2 finishes and posts its reply at a higher sequence than the concurrent user message.
	finishRun(lease2, "sess-race-1", "Answered first question.", 5000)

	// Claim the follow-up run and verify CRITICAL_INTERVENING_DETAIL_42 was NOT skipped.
	env.advance(1 * time.Minute)
	claimResp3 := env.request(http.MethodPost, "/api/v1/machines/runs/claim", machineToken, map[string]any{
		"daemon_instance": "daemon-race", "capacity": 2,
	})
	expectStatus(t, claimResp3, http.StatusOK, "claim follow-up")
	var claim3 v1.RunClaimResponse
	if err := json.Unmarshal(claimResp3.raw, &claim3); err != nil {
		t.Fatalf("decode claim3: %v", err)
	}
	var lease3 *v1.RunLease
	if claim3.Lease != nil {
		lease3 = claim3.Lease
	} else {
		expectStatus(t, env.request(http.MethodPost, "/api/v1/workspaces/"+wsID+"/topics/"+homeTopicID+"/messages", token, map[string]any{
			"body": "Ping after concurrent message",
		}), http.StatusOK, "post turn 3")
		lease3 = claimNext()
	}
	if !lease3.SessionAvailable || lease3.SessionRef != "sess-race-1" {
		t.Fatalf("expected resumed sess-race-1, got avail=%v ref=%q", lease3.SessionAvailable, lease3.SessionRef)
	}
	if !strings.Contains(lease3.ResumePrompt, "CRITICAL_INTERVENING_DETAIL_42") {
		t.Fatalf("intervening user message was skipped from ResumePrompt:\n%s", lease3.ResumePrompt)
	}
}

// TestStandardTopicIncrementalSessionResume verifies standard topics reuse sessions with compact
// delta ResumePrompts, advance sync watermarks across no-reply turns, emit topic metadata diffs
// only when metadata changes, and rotate sessions on config drift or overflow recovery.
func TestStandardTopicIncrementalSessionResume(t *testing.T) {
	env := newBotTestEnv(t, "test_std_topic_session_resume")
	token, _ := env.registerUser("std-sess@example.com", "Owner")
	wsResp := env.request(http.MethodPost, "/api/v1/workspaces", token, map[string]any{"name": "Standard Session WS"})
	expectStatus(t, wsResp, http.StatusCreated, "create workspace")
	wsID := str(wsResp.body, "id")
	machineID, machineToken := env.enrollDualToolMachine(token, wsID, 2)
	agentID := env.createDualSlotAgent(token, wsID, machineID, "DevAgent", "private")

	topicResp := env.request(http.MethodPost, "/api/v1/workspaces/"+wsID+"/topics", token, map[string]any{
		"title":         "Token Optimization",
		"visibility":    "public",
		"mode":          "free",
		"participants":  []map[string]any{{"kind": "agent", "id": agentID}},
		"first_message": map[string]any{"body": "FIRST_TURN_UNIQUE_MARKER"},
	})
	expectStatus(t, topicResp, http.StatusCreated, "create standard topic")
	topicID := str(topicResp.body, "id")

	claimNext := func() *v1.RunLease {
		t.Helper()
		claimResp := env.request(http.MethodPost, "/api/v1/machines/runs/claim", machineToken, map[string]any{
			"daemon_instance": "daemon-std", "capacity": 2,
		})
		expectStatus(t, claimResp, http.StatusOK, "claim run")
		return decodeLease(t, claimResp)
	}

	sendAndClaim := func(body string) *v1.RunLease {
		t.Helper()
		msgResp := env.request(http.MethodPost, "/api/v1/workspaces/"+wsID+"/topics/"+topicID+"/messages", token, map[string]any{
			"body": body,
		})
		expectStatus(t, msgResp, http.StatusOK, "post topic message")
		return claimNext()
	}

	startAndFinish := func(lease *v1.RunLease, reuse, dirReuse, gap, sessionRef, outcome, reply string) {
		t.Helper()
		startResp := env.request(http.MethodPost, "/api/v1/machines/runs/"+lease.RunID+"/started", machineToken, map[string]any{
			"attempt_id":      lease.AttemptID,
			"daemon_instance": "daemon-std",
			"tool":            lease.Tool,
			"tool_version":    "2.1.0",
			"model":           lease.Model,
			"session_reuse":   reuse,
			"dir_reuse":       dirReuse,
			"session_ref":     sessionRef,
			"dir_ref":         lease.DirRef,
			"context_gap":     gap,
			"started_at":      env.now().UTC().Format(time.RFC3339),
		})
		expectStatus(t, startResp, http.StatusOK, "start attempt")
		resultBody := map[string]any{
			"attempt_id":      lease.AttemptID,
			"daemon_instance": "daemon-std",
			"state":           "succeeded",
			"outcome":         outcome,
			"duration_ms":     400,
			"session_ref":     sessionRef,
			"dir_ref":         lease.DirRef,
		}
		if outcome == "replied" {
			resultBody["reply"] = map[string]any{"body_format": "markdown", "body": reply}
		}
		resResp := env.request(http.MethodPost, "/api/v1/machines/runs/"+lease.RunID+"/result", machineToken, resultBody)
		expectStatus(t, resResp, http.StatusOK, "report result")
	}

	// Turn 1: Fresh standard topic bootstrap carries full DynamicContext and no ResumePrompt.
	lease1 := claimNext()
	if lease1.SessionAvailable || lease1.ResumePrompt != "" || lease1.ForceNewSession {
		t.Fatalf("turn 1 must be fresh bootstrap: avail=%v force=%v resumeLen=%d",
			lease1.SessionAvailable, lease1.ForceNewSession, len(lease1.ResumePrompt))
	}
	if !strings.Contains(lease1.DynamicContext, "FIRST_TURN_UNIQUE_MARKER") || !strings.Contains(lease1.DynamicContext, "## 成员") {
		t.Fatalf("turn 1 bootstrap missing initial message or roster")
	}
	startAndFinish(lease1, "new", "new", "", "sess-std-1", "replied", "First turn reply.")

	// Turn 2: Resumed standard topic emits compact delta ResumePrompt without repeating turn 1 or roster.
	env.advance(1 * time.Minute)
	lease2 := sendAndClaim("SECOND_TURN_DELTA_MARKER")
	if !lease2.SessionAvailable || lease2.SessionRef != "sess-std-1" || lease2.ForceNewSession {
		t.Fatalf("turn 2 should resume sess-std-1: avail=%v ref=%q force=%v",
			lease2.SessionAvailable, lease2.SessionRef, lease2.ForceNewSession)
	}
	if lease2.ResumePrompt == "" {
		t.Fatal("turn 2 must provide compact ResumePrompt")
	}
	if strings.Contains(lease2.ResumePrompt, "FIRST_TURN_UNIQUE_MARKER") ||
		strings.Contains(lease2.ResumePrompt, "### 话题上下文已更新") ||
		strings.Contains(lease2.ResumePrompt, "#### 成员") {
		t.Fatalf("turn 2 ResumePrompt should not repeat synced history or unchanged metadata:\n%s", lease2.ResumePrompt)
	}
	if !strings.Contains(lease2.ResumePrompt, "SECOND_TURN_DELTA_MARKER") {
		t.Fatalf("turn 2 ResumePrompt missing new message:\n%s", lease2.ResumePrompt)
	}
	// Agent stays silent with no_reply; sync watermark must still advance cleanly.
	startAndFinish(lease2, "resumed", "resumed", "", "sess-std-1", "no_reply", "")

	// Turn 3: Next turn after no_reply omits Turn 2 message and surfaces topic metadata changes when updated.
	env.advance(1 * time.Minute)
	expectStatus(t, env.requestWithHeaders(http.MethodPatch, "/api/v1/workspaces/"+wsID+"/topics/"+topicID, token, map[string]any{
		"title": "Token Optimization v2",
	}, map[string]string{"If-Match": "1"}), http.StatusOK, "update topic metadata")
	lease3 := sendAndClaim("THIRD_TURN_AFTER_NOREPLY")
	if !lease3.SessionAvailable || lease3.SessionRef != "sess-std-1" || lease3.ForceNewSession {
		t.Fatalf("turn 3 should still resume sess-std-1: avail=%v ref=%q force=%v",
			lease3.SessionAvailable, lease3.SessionRef, lease3.ForceNewSession)
	}
	if strings.Contains(lease3.ResumePrompt, "SECOND_TURN_DELTA_MARKER") {
		t.Fatalf("turn 3 ResumePrompt should not repeat already-synced no_reply turn:\n%s", lease3.ResumePrompt)
	}
	if !strings.Contains(lease3.ResumePrompt, "### 话题上下文已更新") ||
		!strings.Contains(lease3.ResumePrompt, "Token Optimization v2") ||
		!strings.Contains(lease3.ResumePrompt, "THIRD_TURN_AFTER_NOREPLY") {
		t.Fatalf("turn 3 ResumePrompt missing metadata diff or new message:\n%s", lease3.ResumePrompt)
	}
	startAndFinish(lease3, "resumed", "resumed", "", "sess-std-1", "replied", "Handled turn 3.")

	// Turn 4: Agent config change rotates standard topic session cleanly via config_drift.
	env.advance(1 * time.Minute)
	getAgentResp := env.request(http.MethodGet, "/api/v1/workspaces/"+wsID+"/agents/"+agentID, token, nil)
	expectStatus(t, getAgentResp, http.StatusOK, "get agent before update")
	putResp := env.requestWithHeaders(http.MethodPut, "/api/v1/workspaces/"+wsID+"/agents/"+agentID, token, map[string]any{
		"name":         getAgentResp.body["name"],
		"visibility":   getAgentResp.body["visibility"],
		"role_prompt":  "Updated dev prompt v2.",
		"runtime_pool": getAgentResp.body["runtime_pool"],
	}, map[string]string{"If-Match": "1"})
	expectStatus(t, putResp, http.StatusOK, "update agent config")

	lease4 := sendAndClaim("FOURTH_TURN_CONFIG_DRIFT")
	if !lease4.ForceNewSession || lease4.RotationReason != "config_drift" || lease4.ResumePrompt != "" {
		t.Fatalf("config drift must rotate standard topic session: force=%v reason=%q resumeLen=%d",
			lease4.ForceNewSession, lease4.RotationReason, len(lease4.ResumePrompt))
	}
	startAndFinish(lease4, "rebuilt", "resumed", "session_rotated:config_drift", "sess-std-2", "replied", "Rotated on config drift.")
}
