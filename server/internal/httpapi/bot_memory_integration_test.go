package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/podgents/podgents/server/internal/llm"
)

// TestBotLongTermMemoryLifecycleRecallConsolidateAndPrompt verifies structured long-term memory
// CRUD, supersede chains, bilingual lexical and hybrid vector recall, spacing-effect reinforcement,
// decay/dedup consolidation, automatic associative prompt injection, and public bot write guards.
func TestBotLongTermMemoryLifecycleRecallConsolidateAndPrompt(t *testing.T) {
	env := newBotTestEnv(t, "podgents_bot_mem_it")
	ownerToken, _ := env.registerUser("mem-owner@example.dev", "Owner")
	memberToken, memberID := env.registerUser("mem-member@example.dev", "Member")

	wsResp := env.request(http.MethodPost, "/api/v1/workspaces", ownerToken, map[string]any{"name": "Memory Space"})
	expectStatus(t, wsResp, http.StatusCreated, "create workspace")
	wsID := str(wsResp.body, "id")
	base := "/api/v1/workspaces/" + wsID

	// Add member to workspace.
	invResp := env.request(http.MethodPost, base+"/members", ownerToken, map[string]any{
		"email": "mem-member@example.dev",
		"role":  "member",
	})
	if invResp.status != http.StatusCreated && invResp.status != http.StatusOK {
		_, err := env.pool.Exec(context.Background(), `
			INSERT INTO workspace_members (workspace_id, user_id, role)
			VALUES ($1, $2, 'member') ON CONFLICT DO NOTHING`, wsID, memberID)
		if err != nil {
			t.Fatalf("add workspace member: %v", err)
		}
	}

	machineID, machineToken := env.enrollMachine(ownerToken, wsID, 2)
	agentID := env.createPrivateRunAgent(ownerToken, wsID, machineID, "RecallBot")
	enableResp := env.request(http.MethodPost, base+"/agents/"+agentID+"/bot/enable", ownerToken, nil)
	expectStatus(t, enableResp, http.StatusOK, "enable bot")
	homeTopicID := str(enableResp.body, "home_topic_id")

	// 1. Create semantic, procedural, and episodic entries.
	e1 := env.request(http.MethodPost, base+"/agents/"+agentID+"/bot/memory/entries", ownerToken, map[string]any{
		"kind":       "semantic",
		"summary":    "生产发布窗口在周三晚上",
		"content":    "核心服务默认在每周三 21:00 进行变更发布。",
		"tags":       []string{"Release", "Ops"},
		"importance": 4,
	})
	expectStatus(t, e1, http.StatusCreated, "create semantic entry")
	e1ID := str(e1.body, "id")

	e2 := env.request(http.MethodPost, base+"/agents/"+agentID+"/bot/memory/entries", ownerToken, map[string]any{
		"kind":       "procedural",
		"summary":    "Redis 延迟升高排查步骤",
		"content":    "先检查 slowlog 和大 key，再核对连接池是否打满。",
		"tags":       []string{"redis", "oncall"},
		"importance": 5,
		"pinned":     true,
	})
	expectStatus(t, e2, http.StatusCreated, "create procedural entry")
	e2ID := str(e2.body, "id")

	// Regular member cannot see or mutate another user's private bot memory.
	expectStatus(t, env.request(http.MethodGet, base+"/agents/"+agentID+"/bot/memory/entries", memberToken, nil),
		http.StatusNotFound, "member hidden from private bot memory entries")
	expectStatus(t, env.request(http.MethodPost, base+"/agents/"+agentID+"/bot/memory/entries", memberToken, map[string]any{
		"kind":    "semantic",
		"summary": "Unauthorized note",
		"content": "Should be rejected",
	}), http.StatusNotFound, "member cannot create private bot memory")

	// 2. Supersede e1 with updated release window fact.
	e3 := env.request(http.MethodPost, base+"/agents/"+agentID+"/bot/memory/entries", ownerToken, map[string]any{
		"kind":          "semantic",
		"summary":       "生产发布窗口改到周四晚上",
		"content":       "核心服务改为每周四 20:00 发布，周五禁止生产变更。",
		"tags":          []string{"release", "ops"},
		"importance":    5,
		"supersedes_id": e1ID,
	})
	expectStatus(t, e3, http.StatusCreated, "supersede e1")
	e3ID := str(e3.body, "id")

	// Active list should contain e2 and e3, not superseded e1.
	activeResp := env.request(http.MethodGet, base+"/agents/"+agentID+"/bot/memory/entries?status=active", ownerToken, nil)
	expectStatus(t, activeResp, http.StatusOK, "list active entries")
	var activeEntries []map[string]any
	if err := json.Unmarshal([]byte(activeResp.raw), &activeEntries); err != nil {
		t.Fatalf("decode active entries: %v", err)
	}
	if len(activeEntries) != 2 {
		t.Fatalf("active entries = %d, want 2", len(activeEntries))
	}
	supResp := env.request(http.MethodGet, base+"/agents/"+agentID+"/bot/memory/entries?status=superseded", ownerToken, nil)
	expectStatus(t, supResp, http.StatusOK, "list superseded entries")
	var supEntries []map[string]any
	if err := json.Unmarshal([]byte(supResp.raw), &supEntries); err != nil {
		t.Fatalf("decode superseded entries: %v", err)
	}
	if len(supEntries) != 1 || str(supEntries[0], "id") != e1ID || str(supEntries[0], "superseded_by") != e3ID {
		t.Fatalf("superseded chain mismatch: %+v", supEntries)
	}

	// Bot status reports active memory_entry_count.
	botView := env.request(http.MethodGet, base+"/agents/"+agentID+"/bot", ownerToken, nil)
	expectStatus(t, botView, http.StatusOK, "get bot view")
	statusObj, _ := botView.body["status"].(map[string]any)
	if int(statusObj["memory_entry_count"].(float64)) != 2 {
		t.Fatalf("memory_entry_count = %v, want 2", statusObj["memory_entry_count"])
	}

	// 3. Optimistic lock update.
	stalePatch := env.requestWithHeaders(http.MethodPatch, base+"/agents/"+agentID+"/bot/memory/entries/"+e3ID, ownerToken,
		map[string]any{"pinned": true}, map[string]string{"If-Match": `"99"`})
	expectStatus(t, stalePatch, http.StatusPreconditionFailed, "stale If-Match on memory entry")

	okPatch := env.requestWithHeaders(http.MethodPatch, base+"/agents/"+agentID+"/bot/memory/entries/"+e3ID, ownerToken,
		map[string]any{"pinned": true}, map[string]string{"If-Match": `"1"`})
	expectStatus(t, okPatch, http.StatusOK, "valid If-Match update")
	if okPatch.body["pinned"] != true || int(okPatch.body["version"].(float64)) != 2 {
		t.Fatalf("unexpected patched entry: %s", okPatch.raw)
	}

	// 4. Lexical recall with reinforce=false vs reinforce=true.
	noReinf := env.request(http.MethodPost, base+"/agents/"+agentID+"/bot/memory/recall", ownerToken, map[string]any{
		"query":     "周四发布窗口",
		"reinforce": false,
	})
	expectStatus(t, noReinf, http.StatusOK, "recall without reinforcement")
	if str(noReinf.body, "mode") != "lexical" {
		t.Fatalf("mode = %q, want lexical", str(noReinf.body, "mode"))
	}
	recalledItems, _ := noReinf.body["items"].([]any)
	if len(recalledItems) == 0 {
		t.Fatalf("expected recalled items for 周四发布窗口, got empty: %s", noReinf.raw)
	}
	firstItem := recalledItems[0].(map[string]any)["entry"].(map[string]any)
	if str(firstItem, "id") != e3ID {
		t.Fatalf("top recalled id = %s, want %s (superseded e1 must not win)", str(firstItem, "id"), e3ID)
	}
	if int(firstItem["recall_count"].(float64)) != 0 {
		t.Fatalf("reinforce=false must not increment recall_count, got %v", firstItem["recall_count"])
	}

	withReinf := env.request(http.MethodPost, base+"/agents/"+agentID+"/bot/memory/recall", ownerToken, map[string]any{
		"query": "周四发布窗口",
	})
	expectStatus(t, withReinf, http.StatusOK, "recall with reinforcement")
	firstReinf := withReinf.body["items"].([]any)[0].(map[string]any)["entry"].(map[string]any)
	if int(firstReinf["recall_count"].(float64)) != 1 {
		t.Fatalf("recall_count = %v, want 1", firstReinf["recall_count"])
	}

	// 5. Automatic associative recall inside prompt context when user messages bot_home.
	postResp := env.request(http.MethodPost, base+"/topics/"+homeTopicID+"/messages", ownerToken, map[string]any{
		"body_format": "markdown",
		"body":        "线上 Redis 延迟升高了，按我们平时的步骤怎么排查？",
	})
	expectStatus(t, postResp, http.StatusOK, "post home message")
	lease := leaseOf(t, env.claim(machineToken), "claim run with associative recall")
	dynamicPrompt := str(lease, "dynamic_context")
	if !strings.Contains(dynamicPrompt, "相关回忆（自动联想") || !strings.Contains(dynamicPrompt, "Redis 延迟升高排查步骤") {
		t.Fatalf("prompt dynamic missing associative recall for Redis lesson:\n%s", dynamicPrompt)
	}
	// Pinned entries also survive prompt injection even when unrelated to the current message.
	if !strings.Contains(dynamicPrompt, "生产发布窗口改到周四晚上") {
		t.Fatalf("prompt dynamic missing pinned memory anchor:\n%s", dynamicPrompt)
	}
	// Explicit recall search still enforces relevance and excludes unrelated pinned entries.
	unrelatedRecall := env.request(http.MethodPost, base+"/agents/"+agentID+"/bot/memory/recall", ownerToken, map[string]any{
		"query":     "咖啡拿铁偏好",
		"reinforce": false,
	})
	expectStatus(t, unrelatedRecall, http.StatusOK, "explicit recall excludes unrelated pinned")
	if items, _ := unrelatedRecall.body["items"].([]any); len(items) != 0 {
		t.Fatalf("explicit recall should not return unrelated pinned entries, got %s", unrelatedRecall.raw)
	}
	_ = env.startRun(machineToken, str(lease, "run_id"), str(lease, "attempt_id"), map[string]any{
		"session_reuse": "new", "dir_reuse": "new", "dir_ref": dirRef(wsID, homeTopicID, agentID),
	})
	_ = env.reportResult(machineToken, str(lease, "run_id"), map[string]any{
		"attempt_id": str(lease, "attempt_id"), "daemon_instance": "daemon-test-1",
		"state": "succeeded", "outcome": "replied", "duration_ms": 20,
		"reply": map[string]any{"body_format": "markdown", "body": "已按 slowlog 步骤排查。"},
	})

	// 6. Hybrid vector recall + optional LLM distillation using a local mock OpenAI server.
	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/embeddings") {
			var req struct {
				Input string `json:"input"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			vec := []float32{0.0, 1.0}
			if strings.Contains(strings.ToLower(req.Input), "canary") || strings.Contains(req.Input, "灰度") {
				vec = []float32{1.0, 0.0}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]any{{"embedding": vec}},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{
				"message": map[string]any{
					"content": `[{"kind":"procedural","summary":"灰度放量前先检查告警","content":"多次经历表明先核对核心指标再放量最稳妥。","tags":["canary"],"importance":4}]`,
				},
			}},
		})
	}))
	defer mockLLM.Close()
	env.bots.SetLLM(llm.New(llm.Config{
		APIKey:         "test-key",
		BaseURL:        mockLLM.URL,
		DefaultModel:   "mock-chat",
		EmbeddingModel: "mock-embed",
	}))

	// Store an English memory about canary rollouts, then recall it using a Chinese synonym ("灰度") via vector similarity!
	eCanary := env.request(http.MethodPost, base+"/agents/"+agentID+"/bot/memory/entries", ownerToken, map[string]any{
		"kind":       "procedural",
		"summary":    "Canary rollout checks",
		"content":    "Always verify error rate at 5% traffic before expanding canary.",
		"tags":       []string{"rollout"},
		"importance": 4,
	})
	expectStatus(t, eCanary, http.StatusCreated, "create embedded entry")
	if eCanary.body["has_embedding"] != true {
		t.Fatalf("expected has_embedding=true, got %s", eCanary.raw)
	}
	eCanaryID := str(eCanary.body, "id")

	hybrid := env.request(http.MethodPost, base+"/agents/"+agentID+"/bot/memory/recall", ownerToken, map[string]any{
		"query":     "灰度放量注意什么",
		"reinforce": false,
	})
	expectStatus(t, hybrid, http.StatusOK, "hybrid semantic recall")
	if str(hybrid.body, "mode") != "hybrid" {
		t.Fatalf("mode = %q, want hybrid", str(hybrid.body, "mode"))
	}
	hybridItems := hybrid.body["items"].([]any)
	if len(hybridItems) == 0 || str(hybridItems[0].(map[string]any)["entry"].(map[string]any), "id") != eCanaryID {
		t.Fatalf("expected hybrid recall to surface canary entry via vector match, got %s", hybrid.raw)
	}

	// Updating text while embeddings are unavailable must clear the stale vector immediately.
	env.bots.SetLLM(nil)
	clearedEmb := env.request(http.MethodPatch, base+"/agents/"+agentID+"/bot/memory/entries/"+eCanaryID, ownerToken, map[string]any{
		"summary": "Canary rollout checks (revised)",
	})
	expectStatus(t, clearedEmb, http.StatusOK, "update entry text clears stale embedding")
	if clearedEmb.body["has_embedding"] != false {
		t.Fatalf("expected stale embedding to be cleared on text edit, got %s", clearedEmb.raw)
	}

	// Post-run distillation runs automatically in standard topics too, includes existing memories,
	// and supports superseding an outdated entry in place.
	var chatCalls atomic.Int32
	var sawExistingMemories atomic.Bool
	distillMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		chatCalls.Add(1)
		var req struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		if json.NewDecoder(r.Body).Decode(&req) == nil {
			for _, m := range req.Messages {
				if m.Role == "user" && strings.Contains(m.Content, "EXISTING MEMORIES") && strings.Contains(m.Content, eCanaryID) {
					sawExistingMemories.Store(true)
				}
			}
		}
		w.Header().Set("Content-Type", "application/json")
		respJSON, _ := json.Marshal([]map[string]any{
			{
				"action":     "create",
				"kind":       "semantic",
				"summary":    "标准话题里提炼的长期偏好",
				"content":    "用户要求每次发布前先跑集成回归并附截图。",
				"tags":       []string{"distill"},
				"importance": 4,
			},
			{
				"action":        "supersede",
				"supersedes_id": eCanaryID,
				"kind":          "procedural",
				"summary":       "灰度检查增加错误率与截图核对",
				"content":       "灰度放量前先在 5% 流量核对错误率并附页面截图。",
				"tags":          []string{"rollout"},
				"importance":    4,
			},
		})
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{
				"message": map[string]any{
					"content": string(respJSON),
				},
			}},
		})
	}))
	defer distillMock.Close()
	env.bots.SetLLM(llm.New(llm.Config{
		APIKey:       "test-key",
		BaseURL:      distillMock.URL,
		DefaultModel: "mock-chat",
	}))

	stdTopic := env.createMentionTopic(ownerToken, wsID, agentID, "Release Review", "以后每次发版前都先跑集成测试再附截图。")
	stdTopicID := str(stdTopic, "id")
	stdLease := leaseOf(t, env.claim(machineToken), "claim standard topic run for distillation")
	expectStatus(t, env.startRun(machineToken, str(stdLease, "run_id"), str(stdLease, "attempt_id"), map[string]any{
		"session_reuse": "new", "dir_reuse": "new", "dir_ref": dirRef(wsID, stdTopicID, agentID),
	}), http.StatusOK, "start standard topic run for distillation")
	expectStatus(t, env.reportResult(machineToken, str(stdLease, "run_id"), map[string]any{
		"attempt_id": str(stdLease, "attempt_id"), "daemon_instance": "daemon-test-1",
		"state": "succeeded", "outcome": "replied", "duration_ms": 15,
		"reply": map[string]any{"body_format": "markdown", "body": "好的，后续每次发版前都会先跑完集成回归并附上截图校验。"},
	}), http.StatusOK, "report standard topic run result for distillation")
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if chatCalls.Load() > 0 {
			var srcTopic string
			var oldStatus string
			err1 := env.pool.QueryRow(context.Background(), `
				SELECT coalesce(source_topic_id::text, '')
				FROM agent_bot_memory_entries
				WHERE workspace_id = $1 AND agent_id = $2 AND summary = '标准话题里提炼的长期偏好'
				LIMIT 1`, wsID, agentID).Scan(&srcTopic)
			err2 := env.pool.QueryRow(context.Background(), `
				SELECT status FROM agent_bot_memory_entries
				WHERE workspace_id = $1 AND agent_id = $2 AND id = $3`,
				wsID, agentID, eCanaryID).Scan(&oldStatus)
			if err1 == nil && srcTopic == stdTopicID && err2 == nil && oldStatus == "superseded" {
				break
			}
		}
		time.Sleep(30 * time.Millisecond)
	}
	if !sawExistingMemories.Load() {
		t.Fatalf("expected distillation request to include existing memory context with ID %s", eCanaryID)
	}
	var distilledSourceTopic string
	if err := env.pool.QueryRow(context.Background(), `
		SELECT coalesce(source_topic_id::text, '')
		FROM agent_bot_memory_entries
		WHERE workspace_id = $1 AND agent_id = $2 AND summary = '标准话题里提炼的长期偏好'
		LIMIT 1`, wsID, agentID).Scan(&distilledSourceTopic); err != nil || distilledSourceTopic != stdTopicID {
		t.Fatalf("expected auto-distilled memory from standard topic %s, got (%q, err=%v, calls=%d)",
			stdTopicID, distilledSourceTopic, err, chatCalls.Load())
	}
	var canaryStatus string
	if err := env.pool.QueryRow(context.Background(), `
		SELECT status FROM agent_bot_memory_entries
		WHERE workspace_id = $1 AND agent_id = $2 AND id = $3`,
		wsID, agentID, eCanaryID).Scan(&canaryStatus); err != nil || canaryStatus != "superseded" {
		t.Fatalf("expected distillation to supersede %s, got status=%q err=%v", eCanaryID, canaryStatus, err)
	}
	env.bots.SetLLM(nil)

	// 7. Consolidation: create near-duplicate + aged faded episodic entries, advance clock, and consolidate.
	_ = env.request(http.MethodPost, base+"/agents/"+agentID+"/bot/memory/entries", ownerToken, map[string]any{
		"kind":       "episodic",
		"summary":    "周二值班处理了缓存抖动",
		"content":    "重启缓存节点后恢复正常。",
		"importance": 2,
	})
	_ = env.request(http.MethodPost, base+"/agents/"+agentID+"/bot/memory/entries", ownerToken, map[string]any{
		"kind":       "episodic",
		"summary":    "周二值班处理了缓存抖动",
		"content":    "重启缓存节点后恢复正常",
		"importance": 2,
	})
	// Advance clock by 60 days so unpinned low-importance episodic entry decays below cutoff.
	env.advance(60 * 24 * time.Hour)

	cons := env.request(http.MethodPost, base+"/agents/"+agentID+"/bot/memory/consolidate", ownerToken, map[string]any{
		"distill": false,
	})
	expectStatus(t, cons, http.StatusOK, "consolidate memory")
	if int(cons.body["superseded_count"].(float64)) < 1 {
		t.Fatalf("expected at least 1 duplicate superseded, got %s", cons.raw)
	}
	if int(cons.body["archived_count"].(float64)) < 1 {
		t.Fatalf("expected at least 1 faded episodic entry archived, got %s", cons.raw)
	}

	// Verify permanent deletion.
	expectStatus(t, env.request(http.MethodDelete, base+"/agents/"+agentID+"/bot/memory/entries/"+e2ID, ownerToken, nil),
		http.StatusNoContent, "delete memory entry")
	expectStatus(t, env.request(http.MethodDelete, base+"/agents/"+agentID+"/bot/memory/entries/"+e2ID, ownerToken, nil),
		http.StatusNotFound, "delete already deleted memory entry")
}
