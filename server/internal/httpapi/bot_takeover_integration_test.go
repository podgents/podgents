package httpapi_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/bot"
	"github.com/podgents/podgents/server/internal/notification"
)

func sampleJPEGBytes(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 160, 90))
	for y := 0; y < 90; y++ {
		for x := 0; x < 160; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 25, G: 145, B: 112, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 80}); err != nil {
		t.Fatalf("encode jpeg: %v", err)
	}
	return buf.Bytes()
}

func dialStageWS(t *testing.T, serverURL, wsPath, ticket string) *websocket.Conn {
	t.Helper()
	wsURL := "ws" + strings.TrimPrefix(serverURL, "http") + wsPath + "?ticket=" + ticket
	header := http.Header{"Origin": {serverURL}}
	conn, resp, err := websocket.DefaultDialer.Dial(wsURL, header)
	if err != nil {
		status := 0
		if resp != nil {
			status = resp.StatusCode
		}
		t.Fatalf("dial stage ws (status=%d): %v", status, err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func readWSUntil(t *testing.T, conn *websocket.Conn, timeout time.Duration, match func(map[string]any) bool) map[string]any {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		_ = conn.SetReadDeadline(deadline)
		_, raw, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("read ws waiting for matching message: %v", err)
		}
		var msg map[string]any
		if json.Unmarshal(raw, &msg) != nil {
			continue
		}
		if match(msg) {
			return msg
		}
	}
}

// TestBotTakeoverWorkflowMutexWakeupAndExpiry exercises agent self-request, notification delivery,
// non-blocking chat, derived needs_you status, human-only guards, single-controller mutex,
// complete/skip auto-resume wakeups with provenance fields, and scheduler expiration.
func TestBotTakeoverWorkflowMutexWakeupAndExpiry(t *testing.T) {
	env := newBotTestEnv(t, "podgents_bot_takeover_it")
	env.setNow(time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC))

	ownerToken, ownerID := env.registerUser("tk-owner@example.dev", "Owner")
	memberAToken, memberAID := env.registerUser("tk-a@example.dev", "Alice")
	memberBToken, memberBID := env.registerUser("tk-b@example.dev", "Bob")
	outsiderToken, _ := env.registerUser("tk-out@example.dev", "Outsider")

	wsID := str(env.request(http.MethodPost, "/api/v1/workspaces", ownerToken, map[string]any{"name": "Takeover WS"}).body, "id")
	base := "/api/v1/workspaces/" + wsID

	for _, uid := range []string{memberAID, memberBID} {
		if _, err := env.pool.Exec(context.Background(),
			`INSERT INTO workspace_members (workspace_id, user_id, role) VALUES ($1, $2, 'member')`,
			wsID, uid); err != nil {
			t.Fatal(err)
		}
	}

	machineID, machineToken := env.enrollDualToolMachine(ownerToken, wsID, 2)
	pubBotID := env.createDualSlotAgent(ownerToken, wsID, machineID, "OpsBot", "public")
	privBotID := env.createDualSlotAgent(ownerToken, wsID, machineID, "PrivateBot", "private")

	enResp := env.request(http.MethodPost, base+"/agents/"+pubBotID+"/bot/enable", ownerToken, map[string]any{})
	expectStatus(t, enResp, http.StatusOK, "enable public bot")
	homeTopicID := str(enResp.body, "home_topic_id")

	expectStatus(t, env.request(http.MethodPost, base+"/agents/"+privBotID+"/bot/enable", ownerToken, map[string]any{}), http.StatusOK, "enable private bot")
	env.grantAgentPermissions(ownerToken, wsID, pubBotID, []v1.PermissionPoint{v1.PermTopicMessage})
	env.grantAgentPermissions(memberAToken, wsID, pubBotID, []v1.PermissionPoint{v1.PermTopicMessage})
	env.grantAgentPermissions(memberBToken, wsID, pubBotID, []v1.PermissionPoint{v1.PermTopicMessage})

	// Wake the bot once to obtain a live agent run token.
	expectStatus(t, env.request(http.MethodPost, base+"/agents/"+pubBotID+"/bot/wake", ownerToken, map[string]any{"prompt": "Open console"}), http.StatusAccepted, "wake bot")
	lease := leaseOf(t, env.claim(machineToken), "claim wake run")
	runID := str(lease, "run_id")
	attemptID := str(lease, "attempt_id")
	runToken := str(lease, "run_token")
	_ = env.startRun(machineToken, runID, attemptID, map[string]any{
		"session_reuse": "new", "dir_reuse": "new", "dir_ref": dirRef(wsID, homeTopicID, pubBotID),
	})

	// Validation checks reject unsafe URLs and traversal session names.
	expectStatus(t, env.request(http.MethodPost, base+"/agents/self/bot/takeovers", runToken, map[string]any{
		"reason": "Login", "target_url": "javascript:alert(1)",
	}), http.StatusBadRequest, "reject javascript url")
	expectStatus(t, env.request(http.MethodPost, base+"/agents/self/bot/takeovers", runToken, map[string]any{
		"reason": "Login", "target_url": "https://user:pass@example.com",
	}), http.StatusBadRequest, "reject url userinfo")
	expectStatus(t, env.request(http.MethodPost, base+"/agents/self/bot/takeovers", runToken, map[string]any{
		"reason": "Login", "session_name": "../escape",
	}), http.StatusBadRequest, "reject bad session name")

	// Agent requests a takeover via `/agents/self/bot/takeovers`.
	createResp := env.request(http.MethodPost, base+"/agents/self/bot/takeovers", runToken, map[string]any{
		"reason":             "Complete SSO + 2FA login",
		"target_url":         "https://sso.example.com/login",
		"expires_in_seconds": 3600,
	})
	expectStatus(t, createResp, http.StatusCreated, "agent requests takeover via self")
	tk1ID := str(createResp.body, "id")
	if str(createResp.body, "run_id") != runID || str(createResp.body, "message_id") == "" {
		t.Fatalf("expected run_id and message_id populated, got %#v", createResp.body)
	}
	if str(createResp.body, "session_name") != bot.BrowserSessionName(pubBotID) {
		t.Fatalf("expected default bot browser session, got %q", str(createResp.body, "session_name"))
	}

	// Finish the active run so derived state reflects pending takeover (needs_you).
	repResp := env.reportResult(machineToken, runID, map[string]any{
		"attempt_id": attemptID, "daemon_instance": "daemon-test-1",
		"state": "succeeded", "outcome": "no_reply", "duration_ms": 10,
	})
	expectStatus(t, repResp, http.StatusOK, "report run finished")

	botView := env.request(http.MethodGet, base+"/agents/"+pubBotID+"/bot", ownerToken, nil)
	expectStatus(t, botView, http.StatusOK, "get bot view")
	statusObj, _ := botView.body["status"].(map[string]any)
	if str(statusObj, "state") != bot.StateNeedsYou || statusObj["pending_takeover_count"] != float64(1) {
		t.Fatalf("expected needs_you with pending_takeover_count=1, got %#v", statusObj)
	}

	// Notification emitted for delegator.
	var notifCount int
	if err := env.pool.QueryRow(context.Background(), `
		SELECT count(*) FROM notifications
		WHERE workspace_id = $1 AND recipient_user_id = $2 AND type = $3`,
		wsID, ownerID, notification.TypeBotTakeoverRequested).Scan(&notifCount); err != nil {
		t.Fatal(err)
	}
	if notifCount != 1 {
		t.Fatalf("expected 1 takeover notification, got %d", notifCount)
	}

	// Non-triggering system message was posted in home topic.
	var metaType string
	if err := env.pool.QueryRow(context.Background(), `
		SELECT meta ->> 'type' FROM topic_messages WHERE id = $1`,
		str(createResp.body, "message_id")).Scan(&metaType); err != nil {
		t.Fatal(err)
	}
	if metaType != "bot_takeover" {
		t.Fatalf("expected bot_takeover system message, got %q", metaType)
	}

	// Cross-workspace outsider & non-creator on private bot are rejected.
	expectStatus(t, env.request(http.MethodGet, base+"/agents/"+pubBotID+"/bot/takeovers", outsiderToken, nil), http.StatusForbidden, "outsider forbidden")
	expectStatus(t, env.request(http.MethodPost, base+"/agents/"+privBotID+"/bot/takeovers", memberAToken, map[string]any{"reason": "No access"}), http.StatusNotFound, "private bot hidden from non-creator")

	// Second takeover card while first is pending, to verify single-controller mutex across cards.
	tk2Resp := env.request(http.MethodPost, base+"/agents/"+pubBotID+"/bot/takeovers", ownerToken, map[string]any{
		"reason":             "Confirm billing CAPTCHA",
		"expires_in_seconds": 3600,
	})
	expectStatus(t, tk2Resp, http.StatusCreated, "create second takeover")
	tk2ID := str(tk2Resp.body, "id")

	// Alice acquires exclusive control on tk1.
	startA := env.request(http.MethodPost, base+"/agents/"+pubBotID+"/bot/takeovers/"+tk1ID+"/start", memberAToken, nil)
	expectStatus(t, startA, http.StatusOK, "alice starts takeover")
	if str(startA.body, "status") != bot.TakeoverInControl || str(startA.body, "controller_user_id") != memberAID {
		t.Fatalf("unexpected start response: %#v", startA.body)
	}

	// Bob cannot start tk1 OR tk2 while Alice controls tk1, nor release/complete tk1.
	expectStatus(t, env.request(http.MethodPost, base+"/agents/"+pubBotID+"/bot/takeovers/"+tk1ID+"/start", memberBToken, nil), http.StatusConflict, "bob blocked on same takeover")
	expectStatus(t, env.request(http.MethodPost, base+"/agents/"+pubBotID+"/bot/takeovers/"+tk2ID+"/start", memberBToken, nil), http.StatusConflict, "bob blocked on sibling takeover")
	expectStatus(t, env.request(http.MethodPost, base+"/agents/"+pubBotID+"/bot/takeovers/"+tk1ID+"/release", memberBToken, nil), http.StatusConflict, "bob cannot release alice")
	expectStatus(t, env.request(http.MethodPost, base+"/agents/"+pubBotID+"/bot/takeovers/"+tk1ID+"/complete", memberBToken, map[string]any{"note": "hijack"}), http.StatusConflict, "bob cannot complete alice")

	// Ordinary chat message in home topic is NOT blocked while takeover is active.
	chatResp := env.request(http.MethodPost, base+"/topics/"+homeTopicID+"/messages", memberBToken, map[string]any{
		"body": "Still chatting normally",
	})
	expectStatus(t, chatResp, http.StatusOK, "normal chat remains unblocked")

	// Complete tk1 as Alice with a note -> creates resume wakeup with PR #76 provenance columns.
	completeResp := env.request(http.MethodPost, base+"/agents/"+pubBotID+"/bot/takeovers/"+tk1ID+"/complete", memberAToken, map[string]any{
		"note": "SSO signed in, stay logged in checked",
	})
	expectStatus(t, completeResp, http.StatusOK, "alice completes takeover")
	wakeup1ID := str(completeResp.body, "resume_wakeup_id")
	if str(completeResp.body, "status") != bot.TakeoverCompleted || wakeup1ID == "" {
		t.Fatalf("expected completed takeover with resume_wakeup_id, got %#v", completeResp.body)
	}

	var wSource, wCreatedKind, wCreatedID, wOriginUser, wPrompt, wStatus, wProv string
	if err := env.pool.QueryRow(context.Background(), `
		SELECT source, created_by_kind, created_by_id, coalesce(origin_user_id::text, ''), prompt, status, provenance
		FROM agent_bot_wakeups WHERE id = $1`, wakeup1ID).Scan(
		&wSource, &wCreatedKind, &wCreatedID, &wOriginUser, &wPrompt, &wStatus, &wProv); err != nil {
		t.Fatal(err)
	}
	if wSource != bot.SourceTakeover || wCreatedKind != "user" || wCreatedID != memberAID || wOriginUser != memberAID || wStatus != bot.WakeupQueued || wProv != "human" {
		t.Fatalf("unexpected resume wakeup fields: src=%s kind=%s by=%s origin=%s status=%s prov=%s",
			wSource, wCreatedKind, wCreatedID, wOriginUser, wStatus, wProv)
	}
	if !strings.Contains(wPrompt, "SSO signed in") || !strings.Contains(wPrompt, "Complete SSO + 2FA login") {
		t.Fatalf("resume prompt missing note/reason: %q", wPrompt)
	}

	// Skip tk2 as Bob -> queues another resume wakeup marked skipped.
	skipResp := env.request(http.MethodPost, base+"/agents/"+pubBotID+"/bot/takeovers/"+tk2ID+"/skip", memberBToken, map[string]any{
		"note": "Use API key fallback instead",
	})
	expectStatus(t, skipResp, http.StatusOK, "bob skips tk2")
	wakeup2ID := str(skipResp.body, "resume_wakeup_id")
	if str(skipResp.body, "status") != bot.TakeoverSkipped || wakeup2ID == "" {
		t.Fatalf("expected skipped takeover with resume_wakeup_id, got %#v", skipResp.body)
	}

	// Human-only guards block agent run tokens from start/release/complete/skip; agent can cancel pending.
	tk3Resp := env.request(http.MethodPost, base+"/agents/"+pubBotID+"/bot/takeovers", ownerToken, map[string]any{
		"reason":             "Short lived check",
		"expires_in_seconds": 120,
	})
	expectStatus(t, tk3Resp, http.StatusCreated, "create tk3")
	tk3ID := str(tk3Resp.body, "id")

	// Advance and run scheduler ScanDue -> tk3 expires automatically.
	env.advance(5 * time.Minute)
	if err := env.bots.ScanDue(context.Background()); err != nil {
		t.Fatalf("ScanDue: %v", err)
	}
	var tk3Status string
	if err := env.pool.QueryRow(context.Background(), `SELECT status FROM agent_bot_takeovers WHERE id = $1`, tk3ID).Scan(&tk3Status); err != nil {
		t.Fatal(err)
	}
	if tk3Status != bot.TakeoverExpired {
		t.Fatalf("expected tk3 expired after ScanDue, got %q", tk3Status)
	}

	// Verify agent run token is blocked from human-only takeover actions, but can cancel pending.
	lease2 := leaseOf(t, env.claim(machineToken), "claim resumed run")
	run2Token := str(lease2, "run_token")
	_ = env.startRun(machineToken, str(lease2, "run_id"), str(lease2, "attempt_id"), map[string]any{
		"session_reuse": "new", "dir_reuse": "new", "dir_ref": dirRef(wsID, homeTopicID, pubBotID),
	})
	tk4Resp := env.request(http.MethodPost, base+"/agents/self/bot/takeovers", run2Token, map[string]any{
		"reason": "Need temporary verification",
	})
	expectStatus(t, tk4Resp, http.StatusCreated, "create tk4")
	tk4ID := str(tk4Resp.body, "id")
	expectStatus(t, env.request(http.MethodPost, base+"/agents/"+pubBotID+"/bot/takeovers/"+tk4ID+"/start", run2Token, nil), http.StatusForbidden, "agent blocked from start")
	expectStatus(t, env.request(http.MethodPost, base+"/agents/"+pubBotID+"/bot/takeovers/"+tk4ID+"/complete", run2Token, nil), http.StatusForbidden, "agent blocked from complete")
	expectStatus(t, env.request(http.MethodPost, base+"/agents/"+pubBotID+"/bot/takeovers/"+tk4ID+"/skip", run2Token, nil), http.StatusForbidden, "agent blocked from skip")
	expectStatus(t, env.request(http.MethodPost, base+"/agents/"+pubBotID+"/bot/takeovers/"+tk4ID+"/release", run2Token, nil), http.StatusForbidden, "agent blocked from release")
	// Agent cannot cancel while human holds control.
	expectStatus(t, env.request(http.MethodPost, base+"/agents/"+pubBotID+"/bot/takeovers/"+tk4ID+"/start", memberAToken, nil), http.StatusOK, "alice starts tk4")
	expectStatus(t, env.request(http.MethodPost, base+"/agents/self/bot/takeovers/"+tk4ID+"/cancel", run2Token, nil), http.StatusConflict, "agent cannot cancel while controlled")
	// Owner (manager) can release Alice's control; then agent can cancel pending tk4.
	expectStatus(t, env.request(http.MethodPost, base+"/agents/"+pubBotID+"/bot/takeovers/"+tk4ID+"/release", ownerToken, nil), http.StatusOK, "manager releases alice")
	expectStatus(t, env.request(http.MethodPost, base+"/agents/self/bot/takeovers/"+tk4ID+"/cancel", run2Token, nil), http.StatusOK, "agent cancels pending tk4")

	// External-provenance takeover preserves provenance on its resume wakeup (no provenance laundering).
	run2ID := str(lease2, "run_id")
	if _, err := env.pool.Exec(context.Background(), `UPDATE runs SET provenance = 'watcher' WHERE id = $1`, run2ID); err != nil {
		t.Fatal(err)
	}
	tkExtResp := env.request(http.MethodPost, base+"/agents/self/bot/takeovers", run2Token, map[string]any{
		"reason": "Re-authenticate watcher feed",
	})
	expectStatus(t, tkExtResp, http.StatusCreated, "create external-provenance takeover")
	tkExtID := str(tkExtResp.body, "id")
	tkExtDone := env.request(http.MethodPost, base+"/agents/"+pubBotID+"/bot/takeovers/"+tkExtID+"/complete", ownerToken, map[string]any{"note": "Signed in"})
	expectStatus(t, tkExtDone, http.StatusOK, "complete external-provenance takeover")
	var resumedProv string
	if err := env.pool.QueryRow(context.Background(), `
		SELECT provenance FROM agent_bot_wakeups WHERE id = $1`,
		str(tkExtDone.body, "resume_wakeup_id")).Scan(&resumedProv); err != nil {
		t.Fatal(err)
	}
	if resumedProv != "watcher" {
		t.Fatalf("expected resume wakeup provenance 'watcher', got %q", resumedProv)
	}

	// Lazy expiry check on ReleaseTakeover and CancelTakeover before ScanDue runs.
	tkExpRel := env.request(http.MethodPost, base+"/agents/"+pubBotID+"/bot/takeovers", ownerToken, map[string]any{
		"reason":             "Expiring while controlled",
		"expires_in_seconds": 60,
	})
	expectStatus(t, tkExpRel, http.StatusCreated, "create expiring controlled takeover")
	tkExpRelID := str(tkExpRel.body, "id")
	expectStatus(t, env.request(http.MethodPost, base+"/agents/"+pubBotID+"/bot/takeovers/"+tkExpRelID+"/start", ownerToken, nil), http.StatusOK, "start expiring takeover")
	tkExpCan := env.request(http.MethodPost, base+"/agents/"+pubBotID+"/bot/takeovers", ownerToken, map[string]any{
		"reason":             "Expiring pending takeover",
		"expires_in_seconds": 60,
	})
	expectStatus(t, tkExpCan, http.StatusCreated, "create expiring pending takeover")
	tkExpCanID := str(tkExpCan.body, "id")

	env.advance(2 * time.Minute)
	relExpResp := env.request(http.MethodPost, base+"/agents/"+pubBotID+"/bot/takeovers/"+tkExpRelID+"/release", ownerToken, nil)
	expectStatus(t, relExpResp, http.StatusConflict, "release expired takeover returns conflict")
	canExpResp := env.request(http.MethodPost, base+"/agents/"+pubBotID+"/bot/takeovers/"+tkExpCanID+"/cancel", ownerToken, nil)
	expectStatus(t, canExpResp, http.StatusConflict, "cancel expired takeover returns conflict")
	for _, id := range []string{tkExpRelID, tkExpCanID} {
		var st string
		if err := env.pool.QueryRow(context.Background(), `SELECT status FROM agent_bot_takeovers WHERE id = $1`, id).Scan(&st); err != nil {
			t.Fatal(err)
		}
		if st != bot.TakeoverExpired {
			t.Fatalf("expected takeover %s lazily marked expired, got %q", id, st)
		}
	}
}

// TestBotRemoteStageRelayAuthMutexScreenshotAndDisconnect verifies WebSocket ticket auth,
// workspace/visibility/desktop-owner/official-host guards, live frame relay, single-controller
// mutex + DB takeover synchronization, input forwarding without logging raw typed text,
// JPEG screenshot download, and auto-stop on last viewer disconnect.
func TestBotRemoteStageRelayAuthMutexScreenshotAndDisconnect(t *testing.T) {
	env := newBotTestEnv(t, "podgents_bot_stage_it")
	env.setNow(time.Date(2026, 12, 7, 11, 0, 0, 0, time.UTC))

	ownerToken, ownerID := env.registerUser("st-owner@example.dev", "Owner")
	memberToken, memberID := env.registerUser("st-member@example.dev", "Member")
	outsiderToken, _ := env.registerUser("st-out@example.dev", "Outsider")

	wsID := str(env.request(http.MethodPost, "/api/v1/workspaces", ownerToken, map[string]any{"name": "Stage WS"}).body, "id")
	base := "/api/v1/workspaces/" + wsID

	if _, err := env.pool.Exec(context.Background(),
		`INSERT INTO workspace_members (workspace_id, user_id, role) VALUES ($1, $2, 'member')`,
		wsID, memberID); err != nil {
		t.Fatal(err)
	}

	machineID, machineToken := env.enrollDualToolMachine(ownerToken, wsID, 2)
	otherMachineID, otherMachineToken := env.enrollDualToolMachine(ownerToken, wsID, 1)
	_ = otherMachineID

	pubBotID := env.createDualSlotAgent(ownerToken, wsID, machineID, "StageBot", "public")
	privBotID := env.createDualSlotAgent(ownerToken, wsID, machineID, "SecretBot", "private")

	expectStatus(t, env.request(http.MethodPost, base+"/agents/"+pubBotID+"/bot/enable", ownerToken, map[string]any{}), http.StatusOK, "enable pub bot")
	expectStatus(t, env.request(http.MethodPost, base+"/agents/"+privBotID+"/bot/enable", ownerToken, map[string]any{}), http.StatusOK, "enable priv bot")

	// Authz guards: outsider, non-creator on private bot, unauthorized custom session for non-manager.
	expectStatus(t, env.request(http.MethodPost, base+"/agents/"+pubBotID+"/bot/stage/tickets", outsiderToken, map[string]any{}), http.StatusForbidden, "outsider denied ticket")
	expectStatus(t, env.request(http.MethodPost, base+"/agents/"+privBotID+"/bot/stage/tickets", memberToken, map[string]any{}), http.StatusNotFound, "member denied private bot ticket")
	expectStatus(t, env.request(http.MethodPost, base+"/agents/"+pubBotID+"/bot/stage/tickets", memberToken, map[string]any{"session_name": "other-bot-session"}), http.StatusForbidden, "non-manager denied arbitrary session")

	// Official runtime machine is refused with precondition failed.
	if _, err := env.pool.Exec(context.Background(), `UPDATE machines SET kind = 'official' WHERE id = $1`, machineID); err != nil {
		t.Fatal(err)
	}
	expectStatus(t, env.request(http.MethodPost, base+"/agents/"+pubBotID+"/bot/stage/tickets", ownerToken, map[string]any{}), http.StatusPreconditionFailed, "official host refused")
	// Personal desktop machine is accessible only to its owner.
	if _, err := env.pool.Exec(context.Background(), `UPDATE machines SET kind = 'desktop', owner_user_id = $2 WHERE id = $1`, machineID, ownerID); err != nil {
		t.Fatal(err)
	}
	expectStatus(t, env.request(http.MethodPost, base+"/agents/"+pubBotID+"/bot/stage/tickets", memberToken, map[string]any{}), http.StatusForbidden, "non-owner refused desktop machine")
	expectStatus(t, env.request(http.MethodPost, base+"/agents/"+pubBotID+"/bot/stage/tickets", ownerToken, map[string]any{}), http.StatusOK, "owner allowed own desktop machine")
	// Restore shared user machine for multi-viewer mutex testing.
	if _, err := env.pool.Exec(context.Background(), `UPDATE machines SET kind = 'user', owner_user_id = NULL, last_seen_at = $2 WHERE id = $1`, machineID, env.now()); err != nil {
		t.Fatal(err)
	}

	// Create a takeover card tied to pubBotID.
	tkID := str(env.request(http.MethodPost, base+"/agents/"+pubBotID+"/bot/takeovers", ownerToken, map[string]any{
		"reason": "Enter MFA code",
	}).body, "id")

	// Idle daemon claim returns session=null immediately.
	idleClaim := env.request(http.MethodPost, "/api/v1/machines/bot-stage/claim", machineToken, map[string]any{"wait_seconds": 0})
	expectStatus(t, idleClaim, http.StatusOK, "idle claim")
	if idleClaim.body["session"] != nil {
		t.Fatalf("expected nil session when idle, got %#v", idleClaim.body)
	}

	// Issue short-lived tickets for owner and member.
	tOwner := env.request(http.MethodPost, base+"/agents/"+pubBotID+"/bot/stage/tickets", ownerToken, map[string]any{"takeover_id": tkID, "max_fps": 6})
	expectStatus(t, tOwner, http.StatusOK, "owner ticket")
	tMember := env.request(http.MethodPost, base+"/agents/"+pubBotID+"/bot/stage/tickets", memberToken, map[string]any{"takeover_id": tkID, "max_fps": 4})
	expectStatus(t, tMember, http.StatusOK, "member ticket")

	// Connect both WebSockets.
	wsOwner := dialStageWS(t, env.server.URL, str(tOwner.body, "websocket_path"), str(tOwner.body, "ticket"))
	wsMember := dialStageWS(t, env.server.URL, str(tMember.body, "websocket_path"), str(tMember.body, "ticket"))

	// Wrong machine gets nil claim; owning machine receives the active subscription.
	wrongClaim := env.request(http.MethodPost, "/api/v1/machines/bot-stage/claim", otherMachineToken, map[string]any{"wait_seconds": 0})
	expectStatus(t, wrongClaim, http.StatusOK, "other machine claim")
	if wrongClaim.body["session"] != nil {
		t.Fatalf("other machine must not claim pubBot session, got %#v", wrongClaim.body)
	}
	claimResp := env.request(http.MethodPost, "/api/v1/machines/bot-stage/claim", machineToken, map[string]any{"wait_seconds": 0})
	expectStatus(t, claimResp, http.StatusOK, "owning machine claim")
	sessObj, _ := claimResp.body["session"].(map[string]any)
	sessionID := str(sessObj, "id")
	if sessionID == "" || sessObj["max_fps"] != float64(6) {
		t.Fatalf("unexpected claimed stage session: %#v", sessObj)
	}

	// Other machine cannot push frames to this session.
	jpegBytes := sampleJPEGBytes(t)
	jpegB64 := base64.StdEncoding.EncodeToString(jpegBytes)
	expectStatus(t, env.request(http.MethodPost, "/api/v1/machines/bot-stage/"+sessionID+"/frame", otherMachineToken, map[string]any{
		"data_base64": jpegB64, "width": 160, "height": 90,
	}), http.StatusNotFound, "wrong machine rejected on frame upload")

	// Owning machine uploads one frame -> both viewers receive it.
	ackResp := env.request(http.MethodPost, "/api/v1/machines/bot-stage/"+sessionID+"/frame", machineToken, map[string]any{
		"status": "live", "content_type": "image/jpeg", "data_base64": jpegB64,
		"width": 1280, "height": 720, "url": "https://portal.example.com/mfa", "source": "stream",
	})
	expectStatus(t, ackResp, http.StatusOK, "push frame")
	if ackResp.body["viewer_count"] != float64(2) {
		t.Fatalf("expected viewer_count=2, got %#v", ackResp.body)
	}
	fOwner := readWSUntil(t, wsOwner, 3*time.Second, func(m map[string]any) bool { return m["type"] == "frame" })
	fMember := readWSUntil(t, wsMember, 3*time.Second, func(m map[string]any) bool { return m["type"] == "frame" })
	if str(fOwner, "data") != jpegB64 || str(fMember, "url") != "https://portal.example.com/mfa" {
		t.Fatalf("unexpected relayed frames: owner=%v member=%v", fOwner["url"], fMember["url"])
	}

	// Owner acquires exclusive control linked to takeover -> takeover moves to in_control.
	if err := wsOwner.WriteJSON(map[string]any{"type": "control_acquire", "takeover_id": tkID}); err != nil {
		t.Fatal(err)
	}
	ctrlOK := readWSUntil(t, wsOwner, 3*time.Second, func(m map[string]any) bool {
		return m["type"] == "control_result" && m["action"] == "acquire"
	})
	if ctrlOK["ok"] != true {
		t.Fatalf("expected owner control acquire ok=true, got %#v", ctrlOK)
	}
	var tkStatus string
	if err := env.pool.QueryRow(context.Background(), `SELECT status FROM agent_bot_takeovers WHERE id = $1`, tkID).Scan(&tkStatus); err != nil {
		t.Fatal(err)
	}
	if tkStatus != bot.TakeoverInControl {
		t.Fatalf("expected takeover status in_control, got %q", tkStatus)
	}

	// Same user's second browser tab fails control_acquire with stage_control_occupied
	// without resetting the active DB takeover lock held by the first tab.
	ownerTab2Ticket := env.request(http.MethodPost, base+"/agents/"+pubBotID+"/bot/stage/tickets", ownerToken, map[string]any{})
	expectStatus(t, ownerTab2Ticket, http.StatusOK, "issue owner tab2 ticket")
	wsOwnerTab2 := dialStageWS(t, env.server.URL, str(ownerTab2Ticket.body, "websocket_path"), str(ownerTab2Ticket.body, "ticket"))
	defer wsOwnerTab2.Close()
	if err := wsOwnerTab2.WriteJSON(map[string]any{"type": "control_acquire", "takeover_id": tkID}); err != nil {
		t.Fatal(err)
	}
	tab2Denied := readWSUntil(t, wsOwnerTab2, 3*time.Second, func(m map[string]any) bool {
		return m["type"] == "control_result" && m["action"] == "acquire"
	})
	if tab2Denied["ok"] != false || str(tab2Denied, "reason") != "stage_control_occupied" {
		t.Fatalf("expected same-user second tab denied with stage_control_occupied, got %#v", tab2Denied)
	}
	var statusAfterTab2 string
	if err := env.pool.QueryRow(context.Background(), `SELECT status FROM agent_bot_takeovers WHERE id = $1`, tkID).Scan(&statusAfterTab2); err != nil {
		t.Fatal(err)
	}
	if statusAfterTab2 != bot.TakeoverInControl {
		t.Fatalf("same-user second tab corrupted DB takeover status to %q", statusAfterTab2)
	}
	_ = wsOwnerTab2.Close()
	time.Sleep(40 * time.Millisecond)

	// Member cannot acquire control nor send input while owner holds lock.
	if err := wsMember.WriteJSON(map[string]any{"type": "control_acquire", "takeover_id": tkID}); err != nil {
		t.Fatal(err)
	}
	ctrlDenied := readWSUntil(t, wsMember, 3*time.Second, func(m map[string]any) bool {
		return m["type"] == "control_result" && m["action"] == "acquire"
	})
	if ctrlDenied["ok"] != false {
		t.Fatalf("expected member control acquire denied, got %#v", ctrlDenied)
	}
	if err := wsMember.WriteJSON(map[string]any{"type": "input_keyboard", "event_type": "char", "text": "hijack"}); err != nil {
		t.Fatal(err)
	}
	inpErr := readWSUntil(t, wsMember, 3*time.Second, func(m map[string]any) bool { return m["type"] == "error" })
	if str(inpErr, "code") != "stage_control_required" {
		t.Fatalf("expected stage_control_required, got %#v", inpErr)
	}

	// Owner sends click + sensitive OTP text; Daemon receives them, audit log never contains the typed code.
	typedCode := "984321-771122"
	_ = wsOwner.WriteJSON(map[string]any{"type": "input_mouse", "event_type": "mousePressed", "x": 512, "y": 300, "button": "left"})
	_ = wsOwner.WriteJSON(map[string]any{"type": "input_keyboard", "event_type": "char", "text": typedCode})
	cmdsResp := env.request(http.MethodGet, "/api/v1/machines/bot-stage/"+sessionID+"/commands?wait=2", machineToken, nil)
	expectStatus(t, cmdsResp, http.StatusOK, "poll daemon commands")
	rawInputs, _ := cmdsResp.body["inputs"].([]any)
	if len(rawInputs) < 1 {
		t.Fatalf("expected forwarded inputs, got %#v", cmdsResp.body)
	}

	// Save screenshot returns raw JPEG bytes and logs an audit entry.
	shotReq, _ := http.NewRequest(http.MethodPost, env.server.URL+base+"/agents/"+pubBotID+"/bot/stage/screenshot", strings.NewReader(`{}`))
	shotReq.Header.Set("Authorization", "Bearer "+ownerToken)
	shotReq.Header.Set("Content-Type", "application/json")
	shotHTTPResp, err := http.DefaultClient.Do(shotReq)
	if err != nil {
		t.Fatal(err)
	}
	shotData, _ := io.ReadAll(shotHTTPResp.Body)
	shotHTTPResp.Body.Close()
	if shotHTTPResp.StatusCode != http.StatusOK || shotHTTPResp.Header.Get("Content-Type") != "image/jpeg" || !bytes.Equal(shotData, jpegBytes) {
		t.Fatalf("unexpected screenshot response: status=%d ct=%s len=%d", shotHTTPResp.StatusCode, shotHTTPResp.Header.Get("Content-Type"), len(shotData))
	}

	// Disconnect owner -> control automatically releases and takeover returns to pending.
	_ = wsOwner.Close()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		_ = env.pool.QueryRow(context.Background(), `SELECT status FROM agent_bot_takeovers WHERE id = $1`, tkID).Scan(&tkStatus)
		if tkStatus == bot.TakeoverPending {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if tkStatus != bot.TakeoverPending {
		t.Fatalf("expected takeover reverted to pending on controller disconnect, got %q", tkStatus)
	}

	// Verify audit records exist and never leak raw typed text.
	for _, action := range []string{"bot.stage.control_acquired", "bot.stage.control_released", "bot.stage.screenshot_saved"} {
		var count int
		if err := env.pool.QueryRow(context.Background(), `
			SELECT count(*) FROM audit_log
			WHERE workspace_id = $1 AND action = $2`, wsID, action).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count < 1 {
			t.Fatalf("expected at least 1 audit_log row for %s, got %d", action, count)
		}
	}
	var leakCount int
	if err := env.pool.QueryRow(context.Background(), `
		SELECT count(*) FROM audit_log
		WHERE workspace_id = $1 AND details::text LIKE $2`, wsID, "%"+typedCode+"%").Scan(&leakCount); err != nil {
		t.Fatal(err)
	}
	if leakCount != 0 {
		t.Fatalf("audit_log leaked typed input (%d rows)", leakCount)
	}

	// Disconnect last viewer (member) -> Daemon immediately observes state=closed/no_viewers.
	_ = wsMember.Close()
	time.Sleep(60 * time.Millisecond)
	finalAck := env.request(http.MethodPost, "/api/v1/machines/bot-stage/"+sessionID+"/frame", machineToken, map[string]any{"status": "live"})
	expectStatus(t, finalAck, http.StatusOK, "frame after all viewers closed")
	if str(finalAck.body, "state") != "closed" || str(finalAck.body, "close_reason") != "no_viewers" {
		t.Fatalf("expected closed/no_viewers, got %#v", finalAck.body)
	}

	// Ticket re-verification rejects a removed workspace member before WebSocket upgrade.
	revokedTicket := env.request(http.MethodPost, base+"/agents/"+pubBotID+"/bot/stage/tickets", memberToken, map[string]any{})
	expectStatus(t, revokedTicket, http.StatusOK, "issue ticket before removal")
	if _, err := env.pool.Exec(context.Background(), `UPDATE workspace_members SET removed_at = now() WHERE workspace_id = $1 AND user_id = $2`, wsID, memberID); err != nil {
		t.Fatal(err)
	}
	wsURL := "ws" + strings.TrimPrefix(env.server.URL, "http") + str(revokedTicket.body, "websocket_path") + "?ticket=" + str(revokedTicket.body, "ticket")
	_, upgradeResp, dialErr := websocket.DefaultDialer.Dial(wsURL, http.Header{"Origin": {env.server.URL}})
	if dialErr == nil || (upgradeResp != nil && upgradeResp.StatusCode == http.StatusSwitchingProtocols) {
		t.Fatalf("expected removed member ticket upgrade rejected, got err=%v resp=%v", dialErr, upgradeResp)
	}
}
