package httpapi_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// TestTopicRemoteStageAuthRelayAndScreenshot verifies topic-scoped stage status, ticket auth,
// private topic / desktop owner / session isolation guards, live WebSocket relay for non-bot
// agents, interactive control handoff, and JPEG screenshot capture.
func TestTopicRemoteStageAuthRelayAndScreenshot(t *testing.T) {
	env := newBotTestEnv(t, "podgents_topic_stage_it")
	env.setNow(time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC))

	ownerToken, ownerID := env.registerUser("ts-owner@example.dev", "Owner")
	memberToken, memberID := env.registerUser("ts-member@example.dev", "Member")
	outsiderToken, _ := env.registerUser("ts-out@example.dev", "Outsider")

	wsID := str(env.request(http.MethodPost, "/api/v1/workspaces", ownerToken, map[string]any{"name": "Topic Stage WS"}).body, "id")
	base := "/api/v1/workspaces/" + wsID

	if _, err := env.pool.Exec(context.Background(),
		`INSERT INTO workspace_members (workspace_id, user_id, role) VALUES ($1, $2, 'member')`,
		wsID, memberID); err != nil {
		t.Fatal(err)
	}

	machineID, machineToken := env.enrollDualToolMachine(ownerToken, wsID, 2)
	agentID := env.createDualSlotAgent(ownerToken, wsID, machineID, "TopicRunner", "public")
	otherAgentID := env.createDualSlotAgent(ownerToken, wsID, machineID, "UnrelatedAgent", "public")

	pubTopicResp := env.request(http.MethodPost, base+"/topics", ownerToken, map[string]any{
		"title":      "Release Verification",
		"visibility": "public",
		"agent_ids":  []string{agentID},
	})
	expectStatus(t, pubTopicResp, http.StatusCreated, "create public topic")
	pubTopicID := str(pubTopicResp.body, "id")

	privTopicResp := env.request(http.MethodPost, base+"/topics", ownerToken, map[string]any{
		"title":      "Private Ops",
		"visibility": "private",
		"agent_ids":  []string{agentID},
	})
	expectStatus(t, privTopicResp, http.StatusCreated, "create private topic")
	privTopicID := str(privTopicResp.body, "id")

	// Authz guards: missing agent_id, outsider, non-participant on private topic, unrelated agent, custom session.
	expectStatus(t, env.request(http.MethodGet, base+"/topics/"+pubTopicID+"/stage", ownerToken, nil), http.StatusBadRequest, "missing agent_id")
	expectStatus(t, env.request(http.MethodPost, base+"/topics/"+pubTopicID+"/stage/tickets", outsiderToken, map[string]any{"agent_id": agentID}), http.StatusForbidden, "outsider denied")
	expectStatus(t, env.request(http.MethodPost, base+"/topics/"+privTopicID+"/stage/tickets", memberToken, map[string]any{"agent_id": agentID}), http.StatusNotFound, "non-participant denied private topic")
	expectStatus(t, env.request(http.MethodPost, base+"/topics/"+pubTopicID+"/stage/tickets", ownerToken, map[string]any{"agent_id": otherAgentID}), http.StatusNotFound, "non-participating agent denied")
	expectStatus(t, env.request(http.MethodPost, base+"/topics/"+pubTopicID+"/stage/tickets", memberToken, map[string]any{"agent_id": agentID, "session_name": "foreign-session"}), http.StatusForbidden, "non-manager denied arbitrary session")

	// Desktop machine is accessible only to its owner, including for host desktop relay sessions.
	if _, err := env.pool.Exec(context.Background(), `UPDATE machines SET kind = 'desktop', owner_user_id = $2 WHERE id = $1`, machineID, ownerID); err != nil {
		t.Fatal(err)
	}
	expectStatus(t, env.request(http.MethodPost, base+"/topics/"+pubTopicID+"/stage/tickets", memberToken, map[string]any{"agent_id": agentID}), http.StatusForbidden, "non-owner refused desktop machine")
	expectStatus(t, env.request(http.MethodPost, base+"/topics/"+pubTopicID+"/stage/tickets", memberToken, map[string]any{"agent_id": agentID, "session_name": v1.HostDesktopStageSession}), http.StatusForbidden, "non-owner refused host desktop relay on desktop machine")
	expectStatus(t, env.request(http.MethodPost, base+"/topics/"+pubTopicID+"/stage/tickets", ownerToken, map[string]any{"agent_id": agentID}), http.StatusOK, "owner allowed desktop machine")
	ownerDesktopTicket := env.request(http.MethodPost, base+"/topics/"+pubTopicID+"/stage/tickets", ownerToken, map[string]any{"agent_id": agentID, "session_name": v1.HostDesktopStageSession})
	expectStatus(t, ownerDesktopTicket, http.StatusOK, "owner allowed host desktop relay")
	if str(ownerDesktopTicket.body, "session_name") != v1.HostDesktopStageSession {
		t.Fatalf("expected host desktop session_name %q, got %#v", v1.HostDesktopStageSession, ownerDesktopTicket.body)
	}

	// Restore shared user machine for multi-viewer relay checks, including non-manager host desktop access.
	if _, err := env.pool.Exec(context.Background(), `UPDATE machines SET kind = 'user', owner_user_id = NULL, last_seen_at = $2 WHERE id = $1`, machineID, env.now()); err != nil {
		t.Fatal(err)
	}
	memberDesktopTicket := env.request(http.MethodPost, base+"/topics/"+pubTopicID+"/stage/tickets", memberToken, map[string]any{"agent_id": agentID, "session_name": v1.HostDesktopStageSession})
	expectStatus(t, memberDesktopTicket, http.StatusOK, "member allowed host desktop relay on shared user machine")
	if str(memberDesktopTicket.body, "session_name") != v1.HostDesktopStageSession {
		t.Fatalf("expected member host desktop session_name %q, got %#v", v1.HostDesktopStageSession, memberDesktopTicket.body)
	}

	expectedSession := v1.TopicBrowserSessionName(pubTopicID, agentID)
	statusResp := env.request(http.MethodGet, base+"/topics/"+pubTopicID+"/stage?agent_id="+agentID, ownerToken, nil)
	expectStatus(t, statusResp, http.StatusOK, "get topic stage status")
	if statusResp.body["supported"] != true || str(statusResp.body, "session_name") != expectedSession || str(statusResp.body, "topic_title") != "Release Verification" {
		t.Fatalf("unexpected topic stage status: %#v", statusResp.body)
	}

	tOwner := env.request(http.MethodPost, base+"/topics/"+pubTopicID+"/stage/tickets", ownerToken, map[string]any{"agent_id": agentID, "max_fps": 6})
	expectStatus(t, tOwner, http.StatusOK, "issue owner topic stage ticket")
	if str(tOwner.body, "session_name") != expectedSession || str(tOwner.body, "topic_id") != pubTopicID || str(tOwner.body, "agent_name") != "TopicRunner" {
		t.Fatalf("unexpected topic stage ticket payload: %#v", tOwner.body)
	}
	tMember := env.request(http.MethodPost, base+"/topics/"+pubTopicID+"/stage/tickets", memberToken, map[string]any{"agent_id": agentID, "max_fps": 4})
	expectStatus(t, tMember, http.StatusOK, "issue member topic stage ticket")

	wsOwner := dialStageWS(t, env.server.URL, str(tOwner.body, "websocket_path"), str(tOwner.body, "ticket"))
	wsMember := dialStageWS(t, env.server.URL, str(tMember.body, "websocket_path"), str(tMember.body, "ticket"))

	claimResp := env.request(http.MethodPost, "/api/v1/machines/bot-stage/claim", machineToken, map[string]any{"wait_seconds": 0})
	expectStatus(t, claimResp, http.StatusOK, "claim topic stage session")
	sessObj, _ := claimResp.body["session"].(map[string]any)
	sessionID := str(sessObj, "id")
	if sessionID == "" || str(sessObj, "session_name") != expectedSession {
		t.Fatalf("unexpected claimed session: %#v", sessObj)
	}

	jpegBytes := sampleJPEGBytes(t)
	jpegB64 := base64.StdEncoding.EncodeToString(jpegBytes)
	ackResp := env.request(http.MethodPost, "/api/v1/machines/bot-stage/"+sessionID+"/frame", machineToken, map[string]any{
		"status": "live", "content_type": "image/jpeg", "data_base64": jpegB64,
		"width": 1280, "height": 720, "url": "https://app.example.dev/dashboard", "source": "stream",
	})
	expectStatus(t, ackResp, http.StatusOK, "push topic stage frame")

	fOwner := readWSUntil(t, wsOwner, 3*time.Second, func(m map[string]any) bool { return m["type"] == "frame" })
	fMember := readWSUntil(t, wsMember, 3*time.Second, func(m map[string]any) bool { return m["type"] == "frame" })
	if str(fOwner, "data") != jpegB64 || str(fMember, "url") != "https://app.example.dev/dashboard" {
		t.Fatalf("unexpected relayed frames: owner=%v member=%v", fOwner["url"], fMember["url"])
	}

	// Owner acquires interactive control; member cannot steal it.
	if err := wsOwner.WriteJSON(map[string]any{"type": "control_acquire"}); err != nil {
		t.Fatal(err)
	}
	ctrlOK := readWSUntil(t, wsOwner, 3*time.Second, func(m map[string]any) bool {
		return m["type"] == "control_result" && m["action"] == "acquire"
	})
	if ctrlOK["ok"] != true {
		t.Fatalf("expected owner control acquire ok=true, got %#v", ctrlOK)
	}
	if err := wsMember.WriteJSON(map[string]any{"type": "control_acquire"}); err != nil {
		t.Fatal(err)
	}
	ctrlDenied := readWSUntil(t, wsMember, 3*time.Second, func(m map[string]any) bool {
		return m["type"] == "control_result" && m["action"] == "acquire"
	})
	if ctrlDenied["ok"] != false {
		t.Fatalf("expected member control acquire denied, got %#v", ctrlDenied)
	}

	// Topic screenshot endpoint returns the cached JPEG frame.
	shotReq, _ := http.NewRequest(http.MethodPost, env.server.URL+base+"/topics/"+pubTopicID+"/stage/screenshot",
		strings.NewReader(`{"agent_id":"`+agentID+`"}`))
	shotReq.Header.Set("Authorization", "Bearer "+ownerToken)
	shotReq.Header.Set("Content-Type", "application/json")
	shotResp, err := http.DefaultClient.Do(shotReq)
	if err != nil {
		t.Fatal(err)
	}
	shotData, _ := io.ReadAll(shotResp.Body)
	shotResp.Body.Close()
	if shotResp.StatusCode != http.StatusOK || shotResp.Header.Get("Content-Type") != "image/jpeg" || !bytes.Equal(shotData, jpegBytes) {
		t.Fatalf("unexpected screenshot response: status=%d ct=%s len=%d", shotResp.StatusCode, shotResp.Header.Get("Content-Type"), len(shotData))
	}

	// Ticket re-verification rejects a removed workspace member before WebSocket upgrade.
	revokedTicket := env.request(http.MethodPost, base+"/topics/"+pubTopicID+"/stage/tickets", memberToken, map[string]any{"agent_id": agentID})
	expectStatus(t, revokedTicket, http.StatusOK, "issue ticket before removal")
	if _, err := env.pool.Exec(context.Background(), `UPDATE workspace_members SET removed_at = now() WHERE workspace_id = $1 AND user_id = $2`, wsID, memberID); err != nil {
		t.Fatal(err)
	}
	wsURL := "ws" + strings.TrimPrefix(env.server.URL, "http") + str(revokedTicket.body, "websocket_path") + "?ticket=" + str(revokedTicket.body, "ticket")
	_, upgradeResp, dialErr := websocket.DefaultDialer.Dial(wsURL, http.Header{"Origin": {env.server.URL}})
	if dialErr == nil || (upgradeResp != nil && upgradeResp.StatusCode == http.StatusSwitchingProtocols) {
		t.Fatalf("expected removed member ticket upgrade rejected, got err=%v resp=%v", dialErr, upgradeResp)
	}

	// Soft-deleted topics are rejected for stage ticket issuance.
	if _, err := env.pool.Exec(context.Background(), `UPDATE topics SET deleted_at = now() WHERE workspace_id = $1 AND id = $2`, wsID, pubTopicID); err != nil {
		t.Fatal(err)
	}
	expectStatus(t, env.request(http.MethodPost, base+"/topics/"+pubTopicID+"/stage/tickets", ownerToken, map[string]any{"agent_id": agentID}), http.StatusNotFound, "soft-deleted topic denied")
}
