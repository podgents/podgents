package httpapi_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

type stubArchiveLLM struct {
	mu       sync.Mutex
	calls    int
	response string
}

func (s *stubArchiveLLM) Enabled() bool { return true }

func (s *stubArchiveLLM) GenerateText(_ context.Context, _, _ string) (string, error) {
	s.mu.Lock()
	s.calls++
	resp := s.response
	s.mu.Unlock()
	return resp, nil
}

// TestBotCacheAwareSessionRotationAndArchive exercises provider cache TTL tier sensing,
// cache-expired rotation above the live context threshold, invisible extractive archiving,
// compact anchor selection on fresh bootstrap, archive/message traceback endpoints,
// authorization isolation, and asynchronous LLM summary upgrade.
func TestBotCacheAwareSessionRotationAndArchive(t *testing.T) {
	env := newBotTestEnv(t, "test_bot_cache_rotation")
	env.runs.SetClock(env.now)
	ownerToken, _ := env.registerUser("cache-owner@example.com", "Owner")
	otherToken, otherID := env.registerUser("cache-other@example.com", "Other")
	wsResp := env.request(http.MethodPost, "/api/v1/workspaces", ownerToken, map[string]any{"name": "Cache WS"})
	expectStatus(t, wsResp, http.StatusCreated, "create workspace")
	wsID := str(wsResp.body, "id")
	if _, err := env.pool.Exec(context.Background(),
		`INSERT INTO workspace_members (workspace_id, user_id, role) VALUES ($1, $2, 'member')`,
		wsID, otherID); err != nil {
		t.Fatalf("add workspace member: %v", err)
	}

	machineID, machineToken := env.enrollDualToolMachine(ownerToken, wsID, 2)
	agentID := env.createDualSlotAgent(ownerToken, wsID, machineID, "CacheBot", "private")

	enableResp := env.request(http.MethodPost, "/api/v1/workspaces/"+wsID+"/agents/"+agentID+"/bot/enable", ownerToken, map[string]any{})
	expectStatus(t, enableResp, http.StatusOK, "enable bot")
	homeTopicID := str(enableResp.body, "home_topic_id")

	sendAndClaim := func(body string) *v1.RunLease {
		t.Helper()
		expectStatus(t, env.request(http.MethodPost, "/api/v1/workspaces/"+wsID+"/topics/"+homeTopicID+"/messages", ownerToken, map[string]any{
			"body": body,
		}), http.StatusOK, "post home message")
		claimResp := env.request(http.MethodPost, "/api/v1/machines/runs/claim", machineToken, map[string]any{
			"daemon_instance": "daemon-cache", "capacity": 2,
		})
		expectStatus(t, claimResp, http.StatusOK, "claim run")
		return decodeLease(t, claimResp)
	}

	finish := func(lease *v1.RunLease, reuse, dirReuse, gap, sessionRef, reply string, usage map[string]any) {
		t.Helper()
		expectStatus(t, env.request(http.MethodPost, "/api/v1/machines/runs/"+lease.RunID+"/started", machineToken, map[string]any{
			"attempt_id":      lease.AttemptID,
			"daemon_instance": "daemon-cache",
			"tool":            lease.Tool,
			"tool_version":    "2.1.0",
			"model":           lease.Model,
			"session_reuse":   reuse,
			"dir_reuse":       dirReuse,
			"session_ref":     sessionRef,
			"dir_ref":         lease.DirRef,
			"context_gap":     gap,
			"started_at":      env.now().UTC().Format(time.RFC3339),
		}), http.StatusOK, "start run")
		expectStatus(t, env.request(http.MethodPost, "/api/v1/machines/runs/"+lease.RunID+"/result", machineToken, map[string]any{
			"attempt_id":      lease.AttemptID,
			"daemon_instance": "daemon-cache",
			"state":           "succeeded",
			"outcome":         "replied",
			"reply":           map[string]any{"body_format": "markdown", "body": reply},
			"duration_ms":     400,
			"session_ref":     sessionRef,
			"dir_ref":         lease.DirRef,
			"usage":           usage,
		}), http.StatusOK, "finish run")
	}

	// Build 5 quick turns (10 messages total) reporting explicit 1h cache tier.
	lease1 := sendAndClaim("Milestone 1: inspect server/internal/run/bot_cache.go on feat/cache-opt")
	finish(lease1, "new", "new", "", "sess-1", "Reviewed bot_cache.go layout.", map[string]any{
		"input_tokens":              12000,
		"output_tokens":             120,
		"cache_creation_tokens":     11500,
		"context_tokens":            12000,
		"initial_input_tokens":      12000,
		"initial_cache_read_tokens": 0,
		"cache_ttl_seconds":         3600,
		"completeness":              "complete",
	})

	advance := func(d time.Duration) {
		t.Helper()
		env.advance(d)
		if _, err := env.pool.Exec(context.Background(),
			`UPDATE machines SET last_seen_at = $2 WHERE id = $1`, machineID, env.now().UTC()); err != nil {
			t.Fatalf("refresh machine heartbeat: %v", err)
		}
	}

	// Even past 1h idle, a small live context (12k < 32k) resumes seamlessly without rotating.
	advance(90 * time.Minute)
	lease2 := sendAndClaim("Milestone 2: special_token_alpha check")
	if lease2.ForceNewSession || lease2.SessionRef != "sess-1" {
		t.Fatalf("small context should resume instead of rotating: force=%v reason=%q ref=%q",
			lease2.ForceNewSession, lease2.RotationReason, lease2.SessionRef)
	}
	finish(lease2, "resumed", "resumed", "", "sess-1", "Confirmed special_token_alpha.", map[string]any{
		"input_tokens":              16000,
		"output_tokens":             100,
		"context_tokens":            16000,
		"initial_input_tokens":      16000,
		"initial_cache_read_tokens": 0,
		"cache_ttl_seconds":         3600,
		"completeness":              "complete",
	})

	for i := 3; i <= 5; i++ {
		advance(1 * time.Minute)
		l := sendAndClaim(fmt.Sprintf("Milestone %d: incremental step", i))
		if l.ForceNewSession {
			t.Fatalf("warm turn %d should resume, got reason=%q", i, l.RotationReason)
		}
		ctxTok := int64(20000 + i*12000) // Turn 5 reaches 80k live context.
		finish(l, "resumed", "resumed", "", "sess-1", fmt.Sprintf("Completed milestone %d.", i), map[string]any{
			"input_tokens":              ctxTok * 2,
			"output_tokens":             120,
			"cache_read_tokens":         ctxTok,
			"context_tokens":            ctxTok,
			"initial_input_tokens":      ctxTok - 2000,
			"initial_cache_read_tokens": ctxTok - 4000,
			"cache_ttl_seconds":         3600,
			"completeness":              "complete",
		})
	}

	// At 30m idle under an explicit 1h tier (effective 55m), 80k context is still warm -> resume.
	advance(30 * time.Minute)
	lease6 := sendAndClaim("Milestone 6: check within 1h cache tier")
	if lease6.ForceNewSession || lease6.SessionRef != "sess-1" {
		t.Fatalf("1h tier at 30m should stay warm and resume: force=%v reason=%q",
			lease6.ForceNewSession, lease6.RotationReason)
	}
	finish(lease6, "resumed", "resumed", "", "sess-1", "Still warm on epoch 1.", map[string]any{
		"input_tokens":              86000,
		"output_tokens":             100,
		"cache_read_tokens":         80000,
		"context_tokens":            86000,
		"initial_input_tokens":      86000,
		"initial_cache_read_tokens": 80000,
		"cache_ttl_seconds":         3600,
		"completeness":              "complete",
	})

	// Past 55m effective TTL with 86k live context -> rotate silently and archive epoch 1 (#1..#12).
	advance(56 * time.Minute)
	lease7 := sendAndClaim("Milestone 7: continue after long break")
	if !lease7.ForceNewSession || lease7.RotationReason != "cache_expired" {
		t.Fatalf("expected cache_expired rotation, got force=%v reason=%q",
			lease7.ForceNewSession, lease7.RotationReason)
	}
	if lease7.SessionAvailable || lease7.SessionRef != "" || lease7.ResumePrompt != "" {
		t.Fatalf("rotated lease must start fresh: avail=%v ref=%q resumeLen=%d",
			lease7.SessionAvailable, lease7.SessionRef, len(lease7.ResumePrompt))
	}
	if !strings.Contains(lease7.DynamicContext, "历史阶段摘要") || !strings.Contains(lease7.DynamicContext, "不要向用户提及会话切换或归档机制") {
		t.Fatalf("fresh bootstrap missing archive handoff section:\n%s", lease7.DynamicContext)
	}
	if !strings.Contains(lease7.DynamicContext, "Milestone 7: continue after long break") {
		t.Fatalf("fresh bootstrap missing new message")
	}
	// Earlier archived message #1 should be omitted from raw history (capped to 6 warm anchors out of 12).
	if len(lease7.Sources) > 7 {
		t.Fatalf("expected at most 7 raw messages (1 uncovered + 6 anchors), got %d", len(lease7.Sources))
	}

	// Verify zero system notice messages leaked into bot_home and zero memory entries were polluted.
	allMsgsResp := env.request(http.MethodGet, "/api/v1/workspaces/"+wsID+"/topics/"+homeTopicID+"/messages?limit=50", ownerToken, nil)
	expectStatus(t, allMsgsResp, http.StatusOK, "list all home messages")
	var msgList struct {
		Items []struct {
			Sequence   int64  `json:"sequence"`
			AuthorKind string `json:"author_kind"`
			Body       string `json:"body"`
		} `json:"items"`
	}
	if err := json.Unmarshal(allMsgsResp.raw, &msgList); err != nil {
		t.Fatalf("decode messages: %v", err)
	}
	for _, m := range msgList.Items {
		if m.AuthorKind == "system" {
			t.Fatalf("rotation must stay invisible to user, found system message #%d: %q", m.Sequence, m.Body)
		}
	}
	memEntriesResp := env.request(http.MethodGet, "/api/v1/workspaces/"+wsID+"/agents/"+agentID+"/bot/memory/entries", ownerToken, nil)
	expectStatus(t, memEntriesResp, http.StatusOK, "list memory entries")
	if strings.TrimSpace(string(memEntriesResp.raw)) != "[]" && !strings.Contains(string(memEntriesResp.raw), `"items":[]`) {
		t.Fatalf("archive must not pollute user-visible memory entries, got %s", string(memEntriesResp.raw))
	}

	// Verify archive list, search, and exact message traceback endpoints + private bot isolation.
	archResp := env.request(http.MethodGet, "/api/v1/workspaces/"+wsID+"/agents/"+agentID+"/bot/archives", ownerToken, nil)
	expectStatus(t, archResp, http.StatusOK, "list archives")
	var archives []struct {
		SessionEpoch  int    `json:"session_epoch"`
		StartSequence int64  `json:"start_sequence"`
		EndSequence   int64  `json:"end_sequence"`
		SummaryKind   string `json:"summary_kind"`
		Summary       string `json:"summary"`
	}
	if err := json.Unmarshal(archResp.raw, &archives); err != nil {
		t.Fatalf("decode archives: %v", err)
	}
	if len(archives) != 1 || archives[0].SessionEpoch != 1 || archives[0].StartSequence != 1 || archives[0].EndSequence != 12 || archives[0].SummaryKind != "extractive" {
		t.Fatalf("unexpected archives: %+v", archives)
	}

	searchResp := env.request(http.MethodGet, "/api/v1/workspaces/"+wsID+"/agents/"+agentID+"/bot/archives?query=bot_cache", ownerToken, nil)
	expectStatus(t, searchResp, http.StatusOK, "search archives")
	if !strings.Contains(string(searchResp.raw), "bot_cache.go") {
		t.Fatalf("archive search missing match: %s", string(searchResp.raw))
	}

	archMsgsResp := env.request(http.MethodGet, "/api/v1/workspaces/"+wsID+"/agents/"+agentID+"/bot/archives/1/messages?query=special_token_alpha", ownerToken, nil)
	expectStatus(t, archMsgsResp, http.StatusOK, "archive messages")
	if !strings.Contains(string(archMsgsResp.raw), "special_token_alpha") || strings.Contains(string(archMsgsResp.raw), "Milestone 7") {
		t.Fatalf("archive messages not properly bounded/filtered: %s", string(archMsgsResp.raw))
	}

	topicFilterResp := env.request(http.MethodGet, "/api/v1/workspaces/"+wsID+"/topics/"+homeTopicID+"/messages?after_sequence=2&to_sequence=4&query=alpha", ownerToken, nil)
	expectStatus(t, topicFilterResp, http.StatusOK, "topic filtered messages")
	if !strings.Contains(string(topicFilterResp.raw), "special_token_alpha") {
		t.Fatalf("topic filtered messages missing expected item: %s", string(topicFilterResp.raw))
	}

	// Non-owner cannot read private bot archives.
	forbiddenArch := env.request(http.MethodGet, "/api/v1/workspaces/"+wsID+"/agents/"+agentID+"/bot/archives", otherToken, nil)
	if forbiddenArch.status == http.StatusOK {
		t.Fatalf("non-owner must not read private bot archives, got %d %s", forbiddenArch.status, string(forbiddenArch.raw))
	}

	// Enable optional helper LLM and verify epoch 2 rotation upgrades asynchronously to summary_kind=llm.
	llmStub := &stubArchiveLLM{
		response: `{"title":"第二阶段交接","summary":"目标：验证异步 LLM 归档升级。\n结论：已通过。"}`,
	}
	env.runs.SetLLM(llmStub)
	finish(lease7, "rebuilt", "resumed", "session_rotated:cache_expired", "sess-2", "Continued on epoch 2.", map[string]any{
		"input_tokens":              70000,
		"output_tokens":             150,
		"context_tokens":            70000,
		"initial_input_tokens":      70000,
		"initial_cache_read_tokens": 0,
		"cache_ttl_seconds":         300,
		"completeness":              "complete",
	})
	advance(6 * time.Minute)
	lease8 := sendAndClaim("Milestone 8: trigger epoch 2 archive with helper LLM")
	if !lease8.ForceNewSession || lease8.RotationReason != "cache_expired" {
		t.Fatalf("expected epoch 2 rotation under 5m tier, got force=%v reason=%q",
			lease8.ForceNewSession, lease8.RotationReason)
	}

	deadline := time.Now().Add(5 * time.Second)
	upgraded := false
	for time.Now().Before(deadline) {
		resp := env.request(http.MethodGet, "/api/v1/workspaces/"+wsID+"/agents/"+agentID+"/bot/archives", ownerToken, nil)
		if resp.status == http.StatusOK && strings.Contains(string(resp.raw), `"summary_kind":"llm"`) && strings.Contains(string(resp.raw), "第二阶段交接") {
			upgraded = true
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !upgraded {
		resp := env.request(http.MethodGet, "/api/v1/workspaces/"+wsID+"/agents/"+agentID+"/bot/archives", ownerToken, nil)
		t.Fatalf("expected async LLM archive upgrade, got %s", string(resp.raw))
	}
}

// TestBotAdaptiveTTLMissDoesNotThrashWarmCache verifies that a first-step cache miss shrinks the
// learned TTL for future long idle gaps without forcing an immediate rotation while the cache
// just paid for is still warm.
func TestBotAdaptiveTTLMissDoesNotThrashWarmCache(t *testing.T) {
	env := newBotTestEnv(t, "test_bot_cache_adaptive_ttl")
	env.runs.SetClock(env.now)
	token, _ := env.registerUser("ttl-owner@example.com", "Owner")
	wsResp := env.request(http.MethodPost, "/api/v1/workspaces", token, map[string]any{"name": "TTL WS"})
	expectStatus(t, wsResp, http.StatusCreated, "create workspace")
	wsID := str(wsResp.body, "id")
	machineID, machineToken := env.enrollDualToolMachine(token, wsID, 2)

	// Create a codex agent whose initial default TTL is 12h (43200s).
	agentResp := env.request(http.MethodPost, "/api/v1/workspaces/"+wsID+"/agents", token, map[string]any{
		"name":         "CodexTTLBot",
		"visibility":   "private",
		"machine_id":   machineID,
		"tool":         "codex",
		"tool_version": "0.170.0",
		"model":        "gpt-5.3-codex",
		"role_prompt":  "Assist cleanly.",
	})
	expectStatus(t, agentResp, http.StatusCreated, "create codex agent")
	agentID := str(agentResp.body, "id")
	enableResp := env.request(http.MethodPost, "/api/v1/workspaces/"+wsID+"/agents/"+agentID+"/bot/enable", token, map[string]any{})
	expectStatus(t, enableResp, http.StatusOK, "enable bot")
	homeTopicID := str(enableResp.body, "home_topic_id")

	sendClaimFinish := func(body, reuse, dirReuse, gap, sessRef string, ctxTok, initIn, initRead int64) *v1.RunLease {
		t.Helper()
		expectStatus(t, env.request(http.MethodPost, "/api/v1/workspaces/"+wsID+"/topics/"+homeTopicID+"/messages", token, map[string]any{
			"body": body,
		}), http.StatusOK, "post message")
		claimResp := env.request(http.MethodPost, "/api/v1/machines/runs/claim", machineToken, map[string]any{
			"daemon_instance": "daemon-ttl", "capacity": 2,
		})
		expectStatus(t, claimResp, http.StatusOK, "claim")
		lease := decodeLease(t, claimResp)
		expectStatus(t, env.request(http.MethodPost, "/api/v1/machines/runs/"+lease.RunID+"/started", machineToken, map[string]any{
			"attempt_id": lease.AttemptID, "daemon_instance": "daemon-ttl", "tool": lease.Tool,
			"tool_version": "0.170.0", "model": lease.Model, "session_reuse": reuse, "dir_reuse": dirReuse,
			"session_ref": sessRef, "dir_ref": lease.DirRef, "context_gap": gap,
			"started_at": env.now().UTC().Format(time.RFC3339),
		}), http.StatusOK, "start")
		expectStatus(t, env.request(http.MethodPost, "/api/v1/machines/runs/"+lease.RunID+"/result", machineToken, map[string]any{
			"attempt_id": lease.AttemptID, "daemon_instance": "daemon-ttl", "state": "succeeded",
			"outcome": "replied", "reply": map[string]any{"body_format": "markdown", "body": "ok"},
			"duration_ms": 200, "session_ref": sessRef, "dir_ref": lease.DirRef,
			"usage": map[string]any{
				"input_tokens":              ctxTok * 3,
				"output_tokens":             100,
				"cache_read_tokens":         ctxTok * 2, // Multi-step hits mask step-1 miss if cumulative were used.
				"context_tokens":            ctxTok,
				"initial_input_tokens":      initIn,
				"initial_cache_read_tokens": initRead,
				"completeness":              "complete",
			},
		}), http.StatusOK, "result")
		return lease
	}

	advanceTTL := func(d time.Duration) {
		t.Helper()
		env.advance(d)
		if _, err := env.pool.Exec(context.Background(),
			`UPDATE machines SET last_seen_at = $2 WHERE id = $1`, machineID, env.now().UTC()); err != nil {
			t.Fatalf("refresh machine heartbeat: %v", err)
		}
	}

	sendClaimFinish("Turn 1", "new", "new", "", "cx-1", 60000, 60000, 0)

	// After 15m idle (below 12h initial default), Turn 2 resumes and reports a step-1 cache miss (0 cached).
	advanceTTL(15 * time.Minute)
	l2 := sendClaimFinish("Turn 2", "resumed", "resumed", "", "cx-1", 65000, 62000, 0)
	if l2.ForceNewSession {
		t.Fatalf("turn 2 should resume under initial 12h default before learning ZDR miss")
	}

	// 1m later the cache we just warmed on Turn 2 is still hot -> MUST resume, not thrash.
	advanceTTL(1 * time.Minute)
	l3 := sendClaimFinish("Turn 3", "resumed", "resumed", "", "cx-1", 68000, 66000, 64000)
	if l3.ForceNewSession {
		t.Fatalf("turn 3 should keep reusing freshly warmed cache, got reason=%q", l3.RotationReason)
	}

	// After another 15m idle, learned TTL (~630s, safety margin ~567s) has expired -> rotate cleanly!
	advanceTTL(15 * time.Minute)
	expectStatus(t, env.request(http.MethodPost, "/api/v1/workspaces/"+wsID+"/topics/"+homeTopicID+"/messages", token, map[string]any{
		"body": "Turn 4 after ZDR expiry",
	}), http.StatusOK, "post turn 4")
	claim4 := env.request(http.MethodPost, "/api/v1/machines/runs/claim", machineToken, map[string]any{
		"daemon_instance": "daemon-ttl", "capacity": 2,
	})
	expectStatus(t, claim4, http.StatusOK, "claim turn 4")
	l4 := decodeLease(t, claim4)
	if !l4.ForceNewSession || l4.RotationReason != "cache_expired" {
		t.Fatalf("turn 4 should rotate using learned TTL, got force=%v reason=%q",
			l4.ForceNewSession, l4.RotationReason)
	}
}

// TestStandardTopicIgnoresCacheExpiryRotation confirms that cache-expiry rotation and session
// archiving apply strictly to bot_home conversations and leave standard topics unaffected.
func TestStandardTopicIgnoresCacheExpiryRotation(t *testing.T) {
	env := newBotTestEnv(t, "test_standard_topic_no_cache_rot")
	env.runs.SetClock(env.now)
	token, _ := env.registerUser("std-cache@example.com", "Owner")
	wsResp := env.request(http.MethodPost, "/api/v1/workspaces", token, map[string]any{"name": "Std WS"})
	expectStatus(t, wsResp, http.StatusCreated, "create workspace")
	wsID := str(wsResp.body, "id")
	machineID, machineToken := env.enrollDualToolMachine(token, wsID, 2)
	agentID := env.createDualSlotAgent(token, wsID, machineID, "StdBot", "private")
	expectStatus(t, env.request(http.MethodPost, "/api/v1/workspaces/"+wsID+"/agents/"+agentID+"/bot/enable", token, map[string]any{}), http.StatusOK, "enable bot")

	topicResp := env.request(http.MethodPost, "/api/v1/workspaces/"+wsID+"/topics", token, map[string]any{
		"title":        "Regular Topic",
		"visibility":   "public",
		"mode":         "directed",
		"participants": []map[string]any{{"kind": "agent", "id": agentID}},
		"first_message": map[string]any{
			"body_format": "markdown",
			"body":        "Turn 1 on standard topic",
			"mentions":    []string{agentID},
		},
	})
	expectStatus(t, topicResp, http.StatusCreated, "create standard topic")
	topicID := str(topicResp.body, "id")

	claim1 := env.request(http.MethodPost, "/api/v1/machines/runs/claim", machineToken, map[string]any{
		"daemon_instance": "daemon-std", "capacity": 2,
	})
	expectStatus(t, claim1, http.StatusOK, "claim 1")
	l1 := decodeLease(t, claim1)
	expectStatus(t, env.request(http.MethodPost, "/api/v1/machines/runs/"+l1.RunID+"/started", machineToken, map[string]any{
		"attempt_id": l1.AttemptID, "daemon_instance": "daemon-std", "tool": l1.Tool,
		"tool_version": "2.1.0", "model": l1.Model, "session_reuse": "new", "dir_reuse": "new",
		"session_ref": "std-sess-1", "dir_ref": l1.DirRef, "started_at": env.now().UTC().Format(time.RFC3339),
	}), http.StatusOK, "start 1")
	expectStatus(t, env.request(http.MethodPost, "/api/v1/machines/runs/"+l1.RunID+"/result", machineToken, map[string]any{
		"attempt_id": l1.AttemptID, "daemon_instance": "daemon-std", "state": "succeeded",
		"outcome": "replied", "reply": map[string]any{"body_format": "markdown", "body": "done"},
		"duration_ms": 200, "session_ref": "std-sess-1", "dir_ref": l1.DirRef,
		"usage": map[string]any{
			"input_tokens": 90000, "output_tokens": 100, "context_tokens": 90000,
			"cache_ttl_seconds": 300, "completeness": "complete",
		},
	}), http.StatusOK, "result 1")

	// Even after 2h idle with 90k context, standard topic keeps resuming.
	env.advance(2 * time.Hour)
	if _, err := env.pool.Exec(context.Background(),
		`UPDATE machines SET last_seen_at = $2 WHERE id = $1`, machineID, env.now().UTC()); err != nil {
		t.Fatalf("refresh machine heartbeat: %v", err)
	}
	expectStatus(t, env.request(http.MethodPost, "/api/v1/workspaces/"+wsID+"/topics/"+topicID+"/messages", token, map[string]any{
		"body_format": "markdown", "body": "Turn 2 on standard topic", "mentions": []string{agentID},
	}), http.StatusOK, "post turn 2")
	claim2 := env.request(http.MethodPost, "/api/v1/machines/runs/claim", machineToken, map[string]any{
		"daemon_instance": "daemon-std", "capacity": 2,
	})
	expectStatus(t, claim2, http.StatusOK, "claim 2")
	l2 := decodeLease(t, claim2)
	if l2.ForceNewSession || l2.SessionRef != "std-sess-1" {
		t.Fatalf("standard topic must not cache-rotate: force=%v reason=%q ref=%q",
			l2.ForceNewSession, l2.RotationReason, l2.SessionRef)
	}
	var archCount int
	if err := env.pool.QueryRow(context.Background(),
		`SELECT count(*) FROM agent_bot_session_archives WHERE workspace_id = $1`, wsID).Scan(&archCount); err != nil {
		t.Fatalf("count archives: %v", err)
	}
	if archCount != 0 {
		t.Fatalf("expected 0 archives for standard topic, got %d", archCount)
	}
}
