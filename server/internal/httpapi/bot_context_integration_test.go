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

// TestBotSeamlessContextLifecycle exercises delta ResumePrompt, cache-preserving continuation,
// idle/pressure rotation with rolling compaction, overflow recovery, and manual compact/reset APIs.
func TestBotSeamlessContextLifecycle(t *testing.T) {
	env := newBotTestEnv(t, "test_bot_context_lifecycle")
	token, _ := env.registerUser("ctx-owner@example.com", "Owner")
	wsResp := env.request(http.MethodPost, "/api/v1/workspaces", token, map[string]any{"name": "Context WS"})
	expectStatus(t, wsResp, http.StatusCreated, "create workspace")
	wsID := str(wsResp.body, "id")
	machineID, machineToken := env.enrollDualToolMachine(token, wsID, 2)
	agentID := env.createDualSlotAgent(token, wsID, machineID, "ContextBot", "private")

	// Enable bot mode with a tight soft limit (20k) so auto-rotation can be exercised deterministically.
	enableResp := env.request(http.MethodPost, "/api/v1/workspaces/"+wsID+"/agents/"+agentID+"/bot/enable", token, map[string]any{
		"context_auto_compact":         true,
		"context_soft_limit_tokens":    20000,
		"context_idle_refresh_minutes": 45,
	})
	expectStatus(t, enableResp, http.StatusOK, "enable bot")
	homeTopicID := str(enableResp.body, "home_topic_id")
	if homeTopicID == "" {
		t.Fatal("missing home_topic_id")
	}

	// Seed MEMORY.md before turn 1.
	memResp := env.request(http.MethodPut, "/api/v1/workspaces/"+wsID+"/agents/"+agentID+"/bot/memory", token, map[string]any{
		"content": "Always respond concisely in Chinese.",
	})
	expectStatus(t, memResp, http.StatusOK, "set initial memory")

	// Helper to post a message in home_topic and claim the resulting run lease.
	sendAndClaim := func(body string) *v1.RunLease {
		t.Helper()
		msgResp := env.request(http.MethodPost, "/api/v1/workspaces/"+wsID+"/topics/"+homeTopicID+"/messages", token, map[string]any{
			"body": body,
		})
		expectStatus(t, msgResp, http.StatusOK, "post home message")
		claimResp := env.request(http.MethodPost, "/api/v1/machines/runs/claim", machineToken, map[string]any{
			"daemon_instance": "daemon-ctx", "capacity": 2,
		})
		expectStatus(t, claimResp, http.StatusOK, "claim run")
		return decodeLease(t, claimResp)
	}

	startAndFinish := func(lease *v1.RunLease, reuse, dirReuse, gap, sessionRef, reply string, inputTok, cacheRead, ctxTok int64) {
		t.Helper()
		startResp := env.request(http.MethodPost, "/api/v1/machines/runs/"+lease.RunID+"/started", machineToken, map[string]any{
			"attempt_id":      lease.AttemptID,
			"daemon_instance": "daemon-ctx",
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
			"daemon_instance": "daemon-ctx",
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
				"context_tokens":    ctxTok,
				"completeness":      "complete",
			},
		})
		expectStatus(t, resResp, http.StatusOK, "report result")
	}

	// Turn 1: Fresh session bootstrap (no ResumePrompt, full DynamicContext with MEMORY.md).
	lease1 := sendAndClaim("Let's work on branch feat/bot-context and PR #91 in server/internal/run/context.go")
	if lease1.SessionAvailable || lease1.ResumePrompt != "" || lease1.ForceNewSession {
		t.Fatalf("turn 1 should be fresh bootstrap: avail=%v force=%v resumeLen=%d",
			lease1.SessionAvailable, lease1.ForceNewSession, len(lease1.ResumePrompt))
	}
	if !strings.Contains(lease1.DynamicContext, "Always respond concisely in Chinese.") {
		t.Fatalf("turn 1 bootstrap missing MEMORY.md")
	}
	startAndFinish(lease1, "new", "new", "", "sess-epoch-1", "On it, inspecting PR #91 now.", 4000, 0, 4000)

	// Turn 2: Resumed session within soft limit -> must carry lean delta ResumePrompt without repeating MEMORY.md or turn 1 history!
	env.advance(2 * time.Minute)
	lease2 := sendAndClaim("Also check the daemon tests please")
	if !lease2.SessionAvailable || lease2.SessionRef != "sess-epoch-1" || lease2.ForceNewSession {
		t.Fatalf("turn 2 should resume sess-epoch-1: avail=%v ref=%q force=%v",
			lease2.SessionAvailable, lease2.SessionRef, lease2.ForceNewSession)
	}
	if lease2.ResumePrompt == "" {
		t.Fatal("turn 2 must provide lean ResumePrompt")
	}
	if strings.Contains(lease2.ResumePrompt, "Always respond concisely in Chinese.") {
		t.Fatalf("turn 2 ResumePrompt should not repeat unchanged MEMORY.md: %s", lease2.ResumePrompt)
	}
	if strings.Contains(lease2.ResumePrompt, "PR #91") {
		t.Fatalf("turn 2 ResumePrompt should not repeat already-synced turn 1 message: %s", lease2.ResumePrompt)
	}
	if !strings.Contains(lease2.ResumePrompt, "Also check the daemon tests please") {
		t.Fatalf("turn 2 ResumePrompt missing new delta message: %s", lease2.ResumePrompt)
	}
	// Report high context_tokens (22000 >= 20000 soft limit) and strong cache hit ratio (90%).
	startAndFinish(lease2, "resumed", "resumed", "", "sess-epoch-1", "Daemon tests look green.", 22000, 19800, 22000)

	// Inspect live Bot context status via GET /bot and GET /bot/context.
	ctxResp := env.request(http.MethodGet, "/api/v1/workspaces/"+wsID+"/agents/"+agentID+"/bot/context", token, nil)
	expectStatus(t, ctxResp, http.StatusOK, "get bot context")
	if int(ctxResp.body["context_tokens"].(float64)) != 22000 {
		t.Fatalf("context_tokens = %v, want 22000", ctxResp.body["context_tokens"])
	}
	if int(ctxResp.body["turn_count"].(float64)) != 2 {
		t.Fatalf("turn_count = %v, want 2", ctxResp.body["turn_count"])
	}
	if ratio := ctxResp.body["cache_hit_ratio"].(float64); ratio < 0.89 || ratio > 0.91 {
		t.Fatalf("cache_hit_ratio = %v, want ~0.9", ratio)
	}

	// Turn 3: Context hit soft limit on turn 2 -> server must auto-rotate seamlessly with ForceNewSession=true!
	env.advance(1 * time.Minute)
	lease3 := sendAndClaim("Great, now wrap up the summary")
	if !lease3.ForceNewSession || lease3.RotationReason != "context_pressure" {
		t.Fatalf("turn 3 should auto-rotate for context_pressure, got force=%v reason=%q",
			lease3.ForceNewSession, lease3.RotationReason)
	}
	if lease3.SessionAvailable || lease3.SessionRef != "" || lease3.ResumePrompt != "" {
		t.Fatalf("rotated lease should start fresh without ResumePrompt: avail=%v ref=%q",
			lease3.SessionAvailable, lease3.SessionRef)
	}
	startAndFinish(lease3, "rebuilt", "resumed", "session_rotated:context_pressure", "sess-epoch-2", "Summary wrapped up!", 5000, 0, 5000)

	// Verify epoch incremented to 2 and total_rotations == 1.
	ctxResp2 := env.request(http.MethodGet, "/api/v1/workspaces/"+wsID+"/agents/"+agentID+"/bot/context", token, nil)
	expectStatus(t, ctxResp2, http.StatusOK, "get bot context after rotation")
	if int(ctxResp2.body["session_epoch"].(float64)) != 2 {
		t.Fatalf("session_epoch = %v, want 2", ctxResp2.body["session_epoch"])
	}
	if int(ctxResp2.body["total_rotations"].(float64)) != 1 {
		t.Fatalf("total_rotations = %v, want 1", ctxResp2.body["total_rotations"])
	}

	// Overflow recovery: simulate a context_overflow failure on turn 4 -> immediate retry must ForceNewSession!
	env.advance(1 * time.Minute)
	lease4 := sendAndClaim("Inspect this massive file")
	startResp4 := env.request(http.MethodPost, "/api/v1/machines/runs/"+lease4.RunID+"/started", machineToken, map[string]any{
		"attempt_id": lease4.AttemptID, "daemon_instance": "daemon-ctx", "tool": lease4.Tool,
		"tool_version": "2.1.0", "model": lease4.Model, "session_reuse": "resumed", "dir_reuse": "resumed",
		"session_ref": "sess-epoch-2", "dir_ref": lease4.DirRef, "started_at": env.now().UTC().Format(time.RFC3339),
	})
	expectStatus(t, startResp4, http.StatusOK, "start turn 4")
	failResp4 := env.request(http.MethodPost, "/api/v1/machines/runs/"+lease4.RunID+"/result", machineToken, map[string]any{
		"attempt_id": lease4.AttemptID, "daemon_instance": "daemon-ctx", "state": "failed",
		"duration_ms": 100, "dir_ref": lease4.DirRef,
		"failure": map[string]any{
			"stage": "context", "reason": "context_overflow", "retryable": true, "continue_key": "rotate_session",
			"detail": "prompt is too long",
		},
	})
	expectStatus(t, failResp4, http.StatusOK, "report overflow failure")

	// Re-claim immediately (no backoff) -> must rotate with overflow_recovery!
	retryClaim := env.request(http.MethodPost, "/api/v1/machines/runs/claim", machineToken, map[string]any{
		"daemon_instance": "daemon-ctx", "capacity": 2,
	})
	expectStatus(t, retryClaim, http.StatusOK, "claim overflow retry")
	lease4Retry := decodeLease(t, retryClaim)
	if !lease4Retry.ForceNewSession || lease4Retry.RotationReason != "overflow_recovery" {
		t.Fatalf("overflow retry must ForceNewSession with overflow_recovery, got force=%v reason=%q",
			lease4Retry.ForceNewSession, lease4Retry.RotationReason)
	}
	startAndFinish(lease4Retry, "rebuilt", "resumed", "session_rotated:overflow_recovery", "sess-epoch-3", "Recovered smoothly!", 4200, 0, 4200)

	// Manual Compact API: compacts uncovered messages into rolling summary and schedules seamless rotation.
	compactResp := env.request(http.MethodPost, "/api/v1/workspaces/"+wsID+"/agents/"+agentID+"/bot/context/compact", token, map[string]any{})
	expectStatus(t, compactResp, http.StatusOK, "manual compact")
	if compactResp.body["summary_present"] != true || strings.TrimSpace(str(compactResp.body, "summary")) == "" {
		t.Fatalf("expected non-empty summary after manual compact: %+v", compactResp.body)
	}
	if str(compactResp.body, "pending_rotation_reason") != "manual_compact" {
		t.Fatalf("pending_rotation_reason = %q, want manual_compact", str(compactResp.body, "pending_rotation_reason"))
	}

	// Manual Reset API: clears rolling summary, advances history floor, posts hairline marker, and isolates old chat.
	resetResp := env.request(http.MethodPost, "/api/v1/workspaces/"+wsID+"/agents/"+agentID+"/bot/context/reset", token, map[string]any{})
	expectStatus(t, resetResp, http.StatusOK, "manual reset")
	if resetResp.body["summary_present"] != false {
		t.Fatalf("expected empty summary after manual reset: %+v", resetResp.body)
	}
	if int(resetResp.body["history_floor_sequence"].(float64)) <= 0 {
		t.Fatalf("expected positive history_floor_sequence after reset: %+v", resetResp.body)
	}

	// Next turn after manual reset must NOT include old chat messages before reset, while still keeping MEMORY.md!
	env.advance(1 * time.Minute)
	lease5 := sendAndClaim("Brand new unrelated question")
	if strings.Contains(lease5.DynamicContext, "PR #91") {
		t.Fatalf("post-reset DynamicContext should exclude pre-reset history: %s", lease5.DynamicContext)
	}
	if !strings.Contains(lease5.DynamicContext, "Always respond concisely in Chinese.") {
		t.Fatalf("post-reset DynamicContext must preserve MEMORY.md")
	}
}

// TestBotContextConcurrentMessagePreservedAcrossReply verifies that a user message posted while
// a bot run is executing is never skipped when the in-flight run posts its reply at a higher sequence.
func TestBotContextConcurrentMessagePreservedAcrossReply(t *testing.T) {
	env := newBotTestEnv(t, "test_bot_context_concurrent_msg")
	token, _ := env.registerUser("ctx-race-owner@example.com", "Owner")
	wsResp := env.request(http.MethodPost, "/api/v1/workspaces", token, map[string]any{"name": "Context Race WS"})
	expectStatus(t, wsResp, http.StatusCreated, "create workspace")
	wsID := str(wsResp.body, "id")
	machineID, machineToken := env.enrollDualToolMachine(token, wsID, 2)
	agentID := env.createDualSlotAgent(token, wsID, machineID, "RaceBot", "private")

	enableResp := env.request(http.MethodPost, "/api/v1/workspaces/"+wsID+"/agents/"+agentID+"/bot/enable", token, map[string]any{
		"context_auto_compact":      true,
		"context_soft_limit_tokens": 80000,
	})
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
				"context_tokens": tokens, "completeness": "complete",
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

	// Now Turn 2 finishes and posts its reply at a higher sequence than the concurrent user message.
	finishRun(lease2, "sess-race-1", "Answered first question.", 5000)

	// Claim the follow-up run (triggered by the concurrent message or another message) and verify
	// CRITICAL_INTERVENING_DETAIL_42 was NOT skipped by synced_message_sequence.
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

// TestBotContextInFlightRunPreservesConcurrentCompactAndReset verifies that an in-flight run
// reporting Started/Result cannot overwrite a concurrent manual CompactContext pending rotation
// or a concurrent ResetContext session epoch bump.
func TestBotContextInFlightRunPreservesConcurrentCompactAndReset(t *testing.T) {
	env := newBotTestEnv(t, "test_bot_context_epoch_guard")
	token, _ := env.registerUser("ctx-epoch-owner@example.com", "Owner")
	wsResp := env.request(http.MethodPost, "/api/v1/workspaces", token, map[string]any{"name": "Context Epoch WS"})
	expectStatus(t, wsResp, http.StatusCreated, "create workspace")
	wsID := str(wsResp.body, "id")
	machineID, machineToken := env.enrollDualToolMachine(token, wsID, 2)
	agentID := env.createDualSlotAgent(token, wsID, machineID, "EpochBot", "private")

	enableResp := env.request(http.MethodPost, "/api/v1/workspaces/"+wsID+"/agents/"+agentID+"/bot/enable", token, map[string]any{
		"context_auto_compact":      true,
		"context_soft_limit_tokens": 80000,
	})
	expectStatus(t, enableResp, http.StatusOK, "enable bot")
	homeTopicID := str(enableResp.body, "home_topic_id")

	sendAndClaim := func(body string) *v1.RunLease {
		t.Helper()
		expectStatus(t, env.request(http.MethodPost, "/api/v1/workspaces/"+wsID+"/topics/"+homeTopicID+"/messages", token, map[string]any{
			"body": body,
		}), http.StatusOK, "post home message")
		claimResp := env.request(http.MethodPost, "/api/v1/machines/runs/claim", machineToken, map[string]any{
			"daemon_instance": "daemon-epoch", "capacity": 2,
		})
		expectStatus(t, claimResp, http.StatusOK, "claim run")
		return decodeLease(t, claimResp)
	}
	startRun := func(lease *v1.RunLease, reuse, dirReuse, sessionRef string) {
		t.Helper()
		startResp := env.request(http.MethodPost, "/api/v1/machines/runs/"+lease.RunID+"/started", machineToken, map[string]any{
			"attempt_id": lease.AttemptID, "daemon_instance": "daemon-epoch", "tool": lease.Tool,
			"tool_version": "2.1.0", "model": lease.Model, "session_reuse": reuse, "dir_reuse": dirReuse,
			"session_ref": sessionRef, "dir_ref": lease.DirRef, "started_at": env.now().UTC().Format(time.RFC3339),
		})
		expectStatus(t, startResp, http.StatusOK, "start run")
	}
	finishRun := func(lease *v1.RunLease, sessionRef, reply string, tokens int64) {
		t.Helper()
		resResp := env.request(http.MethodPost, "/api/v1/machines/runs/"+lease.RunID+"/result", machineToken, map[string]any{
			"attempt_id": lease.AttemptID, "daemon_instance": "daemon-epoch", "state": "succeeded",
			"outcome": "replied", "reply": map[string]any{"body_format": "markdown", "body": reply},
			"duration_ms": 300, "session_ref": sessionRef, "dir_ref": lease.DirRef,
			"usage": map[string]any{
				"input_tokens": tokens, "output_tokens": 120, "cache_read_tokens": tokens / 2,
				"context_tokens": tokens, "completeness": "complete",
			},
		})
		expectStatus(t, resResp, http.StatusOK, "finish run")
	}

	// Turn 1 completes on epoch 1.
	lease1 := sendAndClaim("PRE_RESET_MARKER_ALPHA start work")
	startRun(lease1, "new", "new", "sess-ep-1")
	finishRun(lease1, "sess-ep-1", "Started work on epoch 1.", 4000)

	// Turn 2 starts on epoch 1.
	env.advance(1 * time.Minute)
	lease2 := sendAndClaim("Long running turn 2")
	startRun(lease2, "resumed", "resumed", "sess-ep-1")

	// While Turn 2 is in flight, trigger manual CompactContext.
	compactResp := env.request(http.MethodPost, "/api/v1/workspaces/"+wsID+"/agents/"+agentID+"/bot/context/compact", token, map[string]any{})
	expectStatus(t, compactResp, http.StatusOK, "compact while in-flight")
	if str(compactResp.body, "pending_rotation_reason") != "manual_compact" {
		t.Fatalf("pending_rotation_reason = %q, want manual_compact", str(compactResp.body, "pending_rotation_reason"))
	}

	// Turn 2 finishes: ReportResult MUST preserve pending_rotation_reason="manual_compact".
	finishRun(lease2, "sess-ep-1", "Turn 2 finished.", 7000)
	ctxAfterCompactFinish := env.request(http.MethodGet, "/api/v1/workspaces/"+wsID+"/agents/"+agentID+"/bot/context", token, nil)
	expectStatus(t, ctxAfterCompactFinish, http.StatusOK, "get context after in-flight finish")
	if str(ctxAfterCompactFinish.body, "pending_rotation_reason") != "manual_compact" {
		t.Fatalf("in-flight run clobbered pending_rotation_reason: got %q, want manual_compact",
			str(ctxAfterCompactFinish.body, "pending_rotation_reason"))
	}

	// Turn 3 must honor the preserved manual_compact rotation and bump to epoch 2.
	env.advance(1 * time.Minute)
	lease3 := sendAndClaim("Turn 3 after concurrent compact")
	if !lease3.ForceNewSession || lease3.RotationReason != "manual_compact" {
		t.Fatalf("expected ForceNewSession with manual_compact, got force=%v reason=%q",
			lease3.ForceNewSession, lease3.RotationReason)
	}
	startRun(lease3, "rebuilt", "resumed", "sess-ep-2")
	finishRun(lease3, "sess-ep-2", "Turn 3 rotated to epoch 2.", 4500)

	// Turn 4 starts on epoch 2.
	env.advance(1 * time.Minute)
	lease4 := sendAndClaim("Turn 4 before concurrent reset")
	startRun(lease4, "resumed", "resumed", "sess-ep-2")

	// While Turn 4 is in flight, trigger manual ResetContext (bumps epoch 2 -> 3, clears session_ref & tokens).
	resetResp := env.request(http.MethodPost, "/api/v1/workspaces/"+wsID+"/agents/"+agentID+"/bot/context/reset", token, map[string]any{})
	expectStatus(t, resetResp, http.StatusOK, "reset while in-flight")
	if int(resetResp.body["session_epoch"].(float64)) != 3 {
		t.Fatalf("session_epoch after reset = %v, want 3", resetResp.body["session_epoch"])
	}

	// Stale Turn 4 (epoch 2) finishes: ReportResult MUST NOT overwrite epoch 3's cleared session/tokens!
	finishRun(lease4, "sess-ep-2", "Stale turn 4 reply.", 18000)
	ctxAfterResetFinish := env.request(http.MethodGet, "/api/v1/workspaces/"+wsID+"/agents/"+agentID+"/bot/context", token, nil)
	expectStatus(t, ctxAfterResetFinish, http.StatusOK, "get context after stale finish")
	if int(ctxAfterResetFinish.body["session_epoch"].(float64)) != 3 {
		t.Fatalf("stale finish clobbered session_epoch: got %v, want 3", ctxAfterResetFinish.body["session_epoch"])
	}
	if ctxAfterResetFinish.body["session_active"] != false {
		t.Fatalf("stale finish revived cleared session: session_active=%v", ctxAfterResetFinish.body["session_active"])
	}
	if int(ctxAfterResetFinish.body["context_tokens"].(float64)) != 0 {
		t.Fatalf("stale finish overwrote context_tokens: got %v, want 0", ctxAfterResetFinish.body["context_tokens"])
	}

	// Turn 5 must start completely fresh on epoch 3 without resuming sess-ep-2 or leaking pre-reset history.
	env.advance(1 * time.Minute)
	lease5 := sendAndClaim("Fresh turn after concurrent reset")
	if lease5.SessionAvailable || lease5.SessionRef != "" || lease5.ResumePrompt != "" {
		t.Fatalf("post-reset turn 5 should start fresh, got avail=%v ref=%q resumeLen=%d",
			lease5.SessionAvailable, lease5.SessionRef, len(lease5.ResumePrompt))
	}
	if strings.Contains(lease5.DynamicContext, "PRE_RESET_MARKER_ALPHA") {
		t.Fatalf("post-reset turn 5 leaked pre-reset history:\n%s", lease5.DynamicContext)
	}
}
