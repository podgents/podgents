package httpapi_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/notification"
)

// TestBotUnifiedCapabilitiesInStandardTopic verifies that an enabled Bot invited into a standard
// topic keeps its unified Bot identity, shared browser session, shared virtual desktop pool stage
// routing, cross-topic active run status, and topic-scoped human takeovers.
func TestBotUnifiedCapabilitiesInStandardTopic(t *testing.T) {
	env := newBotTestEnv(t, "podgents_bot_unified_topic_it")
	env.setNow(time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC))
	env.runs.SetClock(env.now)

	ownerToken, ownerID := env.registerUser("unified-owner@example.dev", "Owner")
	wsID := str(env.request(http.MethodPost, "/api/v1/workspaces", ownerToken, map[string]any{"name": "Unified Bot WS"}).body, "id")
	base := "/api/v1/workspaces/" + wsID

	machineID, machineToken := env.enrollDualToolMachine(ownerToken, wsID, 4)
	if _, err := env.pool.Exec(context.Background(), `UPDATE machines SET last_seen_at = $2 WHERE id = $1`, machineID, env.now()); err != nil {
		t.Fatal(err)
	}
	botID := env.createDualSlotAgent(ownerToken, wsID, machineID, "UnifiedBot", "private")
	env.grantAgentPermissions(ownerToken, wsID, botID, []v1.PermissionPoint{v1.PermTopicMessage})

	enResp := env.request(http.MethodPost, base+"/agents/"+botID+"/bot/enable", ownerToken, map[string]any{})
	expectStatus(t, enResp, http.StatusOK, "enable unified bot")
	homeTopicID := str(enResp.body, "home_topic_id")

	// Seed Bot memory and todo so standard topic runs receive full Bot context.
	expectStatus(t, env.request(http.MethodPut, base+"/agents/"+botID+"/bot/memory", ownerToken, map[string]any{
		"content": "Always run visual check before shipping.",
	}), http.StatusOK, "set bot memory")
	expectStatus(t, env.request(http.MethodPost, base+"/agents/"+botID+"/bot/todos", ownerToken, map[string]any{
		"title": "Verify staging dashboard",
	}), http.StatusCreated, "create bot todo")

	// Create a standard topic containing the Bot and verify participant is_bot=true on GET and list.
	stdTopic := env.createMentionTopic(ownerToken, wsID, botID, "Release Check", "请检查预发环境并登录控制台。")
	stdTopicID := str(stdTopic, "id")

	verifyParticipantIsBot := func(label string, topicObj map[string]any) {
		t.Helper()
		parts, _ := topicObj["participants"].([]any)
		for _, raw := range parts {
			p, _ := raw.(map[string]any)
			if str(p, "kind") == "agent" && str(p, "id") == botID {
				if p["is_bot"] != true {
					t.Fatalf("%s: expected participant is_bot=true, got %#v", label, p)
				}
				return
			}
		}
		t.Fatalf("%s: bot participant %s not found in %#v", label, botID, parts)
	}
	verifyParticipantIsBot("GET topic", stdTopic)
	listedTopics := decodeItems(t, env.request(http.MethodGet, base+"/topics", ownerToken, nil))
	if len(listedTopics) != 1 {
		t.Fatalf("expected 1 standard topic, got %d", len(listedTopics))
	}
	verifyParticipantIsBot("LIST topics", listedTopics[0])

	// Claim run in standard topic: verify Bot browser session, Bot identity prefix, Bot roster & context.
	lease := leaseOf(t, env.claim(machineToken), "claim standard topic bot run")
	runID := str(lease, "run_id")
	attemptID := str(lease, "attempt_id")
	runToken := str(lease, "run_token")
	wantSession := v1.BotBrowserSessionName(botID)
	if str(lease, "browser_session") != wantSession {
		t.Fatalf("standard topic bot browser_session = %q, want %q", str(lease, "browser_session"), wantSession)
	}
	prefix := str(lease, "prompt_prefix")
	if !strings.Contains(prefix, "你是 PodGents 空间内的 Bot「UnifiedBot」") {
		t.Fatalf("expected Bot identity in prompt_prefix, got:\n%s", prefix)
	}
	dyn := str(lease, "dynamic_context")
	for _, want := range []string{
		"UnifiedBot（Bot，你",
		"## Bot 上下文",
		"Always run visual check before shipping.",
		"Verify staging dashboard",
		"podgents bot archive list|search|messages " + botID,
	} {
		if !strings.Contains(dyn, want) {
			t.Fatalf("standard topic dynamic_context missing %q:\n%s", want, dyn)
		}
	}

	_ = env.startRun(machineToken, runID, attemptID, map[string]any{
		"session_reuse": "new", "dir_reuse": "new", "dir_ref": dirRef(wsID, stdTopicID, botID),
	})

	// While running in a standard topic, Bot status exposes active_run_topic_id and active_run_topic_title.
	botView := env.request(http.MethodGet, base+"/agents/"+botID+"/bot", ownerToken, nil)
	expectStatus(t, botView, http.StatusOK, "get bot view during standard topic run")
	stObj, _ := botView.body["status"].(map[string]any)
	if str(stObj, "active_run_id") != runID || str(stObj, "active_run_topic_id") != stdTopicID || str(stObj, "active_run_topic_title") != "Release Check" {
		t.Fatalf("unexpected active run topic metadata: %#v", stObj)
	}

	// Standard topic stage status defaults to the Bot's shared browser session.
	stageStatus := env.request(http.MethodGet, base+"/topics/"+stdTopicID+"/stage?agent_id="+botID, ownerToken, nil)
	expectStatus(t, stageStatus, http.StatusOK, "get standard topic stage status for bot")
	if stageStatus.body["supported"] != true || str(stageStatus.body, "session_name") != wantSession {
		t.Fatalf("expected topic stage to use bot browser session %q, got %#v", wantSession, stageStatus.body)
	}

	// Requesting takeover from the standard topic run posts card in stdTopicID (not homeTopicID).
	tkResp := env.request(http.MethodPost, base+"/agents/self/bot/takeovers", runToken, map[string]any{
		"reason":     "Complete staging SSO login",
		"target_url": "https://staging.example.dev/login",
	})
	expectStatus(t, tkResp, http.StatusCreated, "request takeover from standard topic run")
	tkID := str(tkResp.body, "id")
	if str(tkResp.body, "topic_id") != stdTopicID || str(tkResp.body, "topic_id") == homeTopicID {
		t.Fatalf("takeover topic_id = %q, want standard topic %q", str(tkResp.body, "topic_id"), stdTopicID)
	}
	if str(tkResp.body, "session_name") != wantSession {
		t.Fatalf("takeover session_name = %q, want %q", str(tkResp.body, "session_name"), wantSession)
	}

	// Notification links directly to the originating standard topic.
	var notifLink string
	if err := env.pool.QueryRow(context.Background(), `
		SELECT link FROM notifications
		WHERE workspace_id = $1 AND recipient_user_id = $2 AND type = $3
		ORDER BY created_at DESC LIMIT 1`,
		wsID, ownerID, notification.TypeBotTakeoverRequested).Scan(&notifLink); err != nil {
		t.Fatalf("query takeover notification link: %v", err)
	}
	if notifLink != "topics/"+stdTopicID {
		t.Fatalf("takeover notification link = %q, want %q", notifLink, "topics/"+stdTopicID)
	}

	// Topic-scoped takeover listing returns the card.
	topicTakeovers := decodeArray(t, env.request(http.MethodGet, base+"/topics/"+stdTopicID+"/takeovers", ownerToken, nil))
	if len(topicTakeovers) != 1 || str(topicTakeovers[0], "id") != tkID {
		t.Fatalf("expected 1 topic takeover matching %s, got %#v", tkID, topicTakeovers)
	}

	// Topic stage ticket accepts takeover_id and preserves Bot session & takeover binding.
	ticketResp := env.request(http.MethodPost, base+"/topics/"+stdTopicID+"/stage/tickets", ownerToken, map[string]any{
		"agent_id":    botID,
		"takeover_id": tkID,
	})
	expectStatus(t, ticketResp, http.StatusOK, "issue topic stage ticket with takeover_id")
	if str(ticketResp.body, "session_name") != wantSession || str(ticketResp.body, "takeover_id") != tkID {
		t.Fatalf("unexpected topic stage ticket: %#v", ticketResp.body)
	}

	// Finish initial run, then complete takeover -> resume wakeup enqueues work in stdTopicID!
	expectStatus(t, env.reportResult(machineToken, runID, map[string]any{
		"attempt_id": attemptID, "daemon_instance": "daemon-test-1",
		"state": "succeeded", "outcome": "no_reply", "duration_ms": 20,
	}), http.StatusOK, "finish initial run")

	doneResp := env.request(http.MethodPost, base+"/agents/"+botID+"/bot/takeovers/"+tkID+"/complete", ownerToken, map[string]any{
		"note": "SSO complete",
	})
	expectStatus(t, doneResp, http.StatusOK, "complete standard topic takeover")
	resumeLease := leaseOf(t, env.claim(machineToken), "claim takeover resume run")
	if str(resumeLease, "topic_id") != stdTopicID {
		t.Fatalf("takeover resume topic_id = %q, want standard topic %q", str(resumeLease, "topic_id"), stdTopicID)
	}
	_ = env.startRun(machineToken, str(resumeLease, "run_id"), str(resumeLease, "attempt_id"), map[string]any{
		"session_reuse": "new", "dir_reuse": "new", "dir_ref": dirRef(wsID, stdTopicID, botID),
	})
	expectStatus(t, env.reportResult(machineToken, str(resumeLease, "run_id"), map[string]any{
		"attempt_id": str(resumeLease, "attempt_id"), "daemon_instance": "daemon-test-1",
		"state": "succeeded", "outcome": "no_reply", "duration_ms": 15,
	}), http.StatusOK, "finish takeover resume run")

	// Topic stage routes session_name=vdesktop to the Bot's pooled virtual desktop host.
	poolHost, poolToken := env.enrollDualToolMachine(ownerToken, wsID, 2)
	expectStatus(t, env.request(http.MethodPut, base+"/machines/"+poolHost+"/virtual-desktop-pool", ownerToken, map[string]any{
		"enabled": true, "max_instances": 1, "cpus_per_desktop": 2, "memory_mib_per_desktop": 2048,
		"resolution": "1280x800", "idle_sleep_minutes": 15, "revision": 0,
	}), http.StatusOK, "enable vdesktop pool on poolHost")
	expectStatus(t, env.request(http.MethodPost, "/api/v1/machines/heartbeat", poolToken, map[string]any{
		"daemon_version": "0.1.0", "daemon_state": "online", "capacity": 2,
		"tools": []any{},
		"virtual_desktop_pool": map[string]any{
			"revision": 1, "docker_available": true, "running_count": 0,
		},
	}), http.StatusOK, "heartbeat poolHost")
	if _, err := env.pool.Exec(context.Background(), `UPDATE machines SET last_seen_at = $2 WHERE id = $1`, poolHost, env.now()); err != nil {
		t.Fatal(err)
	}

	var leaseID string
	if err := env.pool.QueryRow(context.Background(), `
		INSERT INTO virtual_desktop_instances (
			id, workspace_id, machine_id, agent_id, backend, state,
			cpus, memory_mib, shm_size_mib, pids_limit, resolution, image, idle_sleep_minutes, last_activity_at
		) VALUES (gen_random_uuid(), $1, $2, $3, 'docker', 'running', 2, 2048, 512, 512, '1280x800', 'img:latest', 15, $4)
		RETURNING id::text`, wsID, poolHost, botID, env.now()).Scan(&leaseID); err != nil {
		t.Fatalf("seed pooled virtual desktop instance: %v", err)
	}
	vdStage := env.request(http.MethodGet, base+"/topics/"+stdTopicID+"/stage?agent_id="+botID+"&session_name=vdesktop", ownerToken, nil)
	expectStatus(t, vdStage, http.StatusOK, "topic stage routes vdesktop to pooled host")
	if vdStage.body["supported"] != true || str(vdStage.body, "machine_id") != poolHost ||
		str(vdStage.body, "session_name") != v1.VirtualDesktopInstanceStageSession(leaseID) {
		t.Fatalf("unexpected pooled vdesktop topic stage: %#v", vdStage.body)
	}
}
