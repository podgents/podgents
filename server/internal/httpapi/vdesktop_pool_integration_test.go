package httpapi_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// TestVirtualDesktopPoolDynamicSchedulingRelayAndStageRouting exercises:
//   - configuring multi-instance Docker virtual desktop pools on enrolled machines (including capacity=0 dedicated hosts)
//   - heartbeat Docker availability reporting and active instance reconciliation
//   - dynamic least-loaded scheduling and capacity enforcement across hosts
//   - Official Runtime Bot and machine Bot acquiring, executing, copying files, streaming stage via pool host, and releasing
//   - strict self-run enforcement on exec/copy endpoints
//   - idle reaper respecting active runs and open takeovers before reclaiming idle leases
func TestVirtualDesktopPoolDynamicSchedulingRelayAndStageRouting(t *testing.T) {
	env := newBotTestEnv(t, "podgents_vdesktop_pool_it")

	ownerToken, _ := env.registerUser("vdp-owner@example.dev", "Owner")
	memberToken, memberID := env.registerUser("vdp-member@example.dev", "Member")

	wsID := str(env.request(http.MethodPost, "/api/v1/workspaces", ownerToken, map[string]any{"name": "Pool WS"}).body, "id")
	base := "/api/v1/workspaces/" + wsID

	if _, err := env.pool.Exec(context.Background(),
		`INSERT INTO workspace_members (workspace_id, user_id, role) VALUES ($1, $2, 'member')`,
		wsID, memberID); err != nil {
		t.Fatal(err)
	}

	// Enroll a dual-tool host, a dedicated capacity=0 virtual desktop host, and a third host later marked official.
	hostA, tokenA := env.enrollDualToolMachine(ownerToken, wsID, 2)
	hostB, tokenB := env.enrollDualToolMachine(ownerToken, wsID, 0)
	officialHost, officialToken := env.enrollDualToolMachine(ownerToken, wsID, 2)

	dualTools := []map[string]any{
		{
			"tool": "claude-code", "installed": true, "version": "2.1.0",
			"authenticated": true, "version_supported": true,
			"capabilities": []map[string]any{{"name": "model_select", "status": "supported"}},
		},
		{
			"tool": "codex", "installed": true, "version": "1.0.0",
			"authenticated": true, "version_supported": true,
			"capabilities": []map[string]any{{"name": "model_select", "status": "supported"}},
		},
	}

	// Regular member cannot configure machine virtual desktop pool.
	expectStatus(t, env.request(http.MethodPut, base+"/machines/"+hostA+"/virtual-desktop-pool", memberToken, map[string]any{
		"enabled": true, "max_instances": 2, "cpus_per_desktop": 2, "memory_mib_per_desktop": 2048,
		"resolution": "1280x800", "idle_sleep_minutes": 30, "revision": 0,
	}), http.StatusForbidden, "member denied pool save")

	// Owner enables pool on hostA (capacity 1) and dedicated hostB (capacity 1, run capacity 0).
	saveA := env.request(http.MethodPut, base+"/machines/"+hostA+"/virtual-desktop-pool", ownerToken, map[string]any{
		"enabled": true, "max_instances": 1, "cpus_per_desktop": 2, "memory_mib_per_desktop": 2048,
		"shm_size_mib": 512, "pids_limit": 512, "resolution": "1280x800", "idle_sleep_minutes": 15, "revision": 0,
	})
	expectStatus(t, saveA, http.StatusOK, "save pool A")
	// Stale revision is rejected with 409.
	expectStatus(t, env.request(http.MethodPut, base+"/machines/"+hostA+"/virtual-desktop-pool", ownerToken, map[string]any{
		"enabled": true, "max_instances": 2, "cpus_per_desktop": 2, "memory_mib_per_desktop": 2048,
		"resolution": "1280x800", "idle_sleep_minutes": 30, "revision": 0,
	}), http.StatusConflict, "stale revision rejected")

	saveB := env.request(http.MethodPut, base+"/machines/"+hostB+"/virtual-desktop-pool", ownerToken, map[string]any{
		"enabled": true, "max_instances": 1, "cpus_per_desktop": 4, "memory_mib_per_desktop": 4096,
		"shm_size_mib": 1024, "pids_limit": 1024, "resolution": "1440x900", "idle_sleep_minutes": 15, "revision": 0,
	})
	expectStatus(t, saveB, http.StatusOK, "save pool B")

	// Heartbeat reports Docker available on both hosts and receives desired pool config.
	hbA := env.request(http.MethodPost, "/api/v1/machines/heartbeat", tokenA, map[string]any{
		"daemon_version": "0.1.0",
		"daemon_state":   "online",
		"capacity":       2,
		"tools":          dualTools,
		"virtual_desktop_pool": map[string]any{
			"revision":         1,
			"docker_available": true,
			"running_count":    0,
		},
	})
	expectStatus(t, hbA, http.StatusOK, "heartbeat A")
	if hbPool, ok := hbA.body["virtual_desktop_pool"].(map[string]any); !ok || hbPool["enabled"] != true {
		t.Fatalf("expected heartbeat A to return desired pool config, got %#v", hbA.body["virtual_desktop_pool"])
	}
	expectStatus(t, env.request(http.MethodPost, "/api/v1/machines/heartbeat", tokenB, map[string]any{
		"daemon_version": "0.1.0",
		"daemon_state":   "online",
		"capacity":       0,
		"tools":          []any{},
		"virtual_desktop_pool": map[string]any{
			"revision":         1,
			"docker_available": true,
			"running_count":    0,
		},
	}), http.StatusOK, "heartbeat B capacity=0")

	// Machine list reflects virtual_desktop_pool summary.
	machinesResp := env.request(http.MethodGet, base+"/machines", ownerToken, nil)
	expectStatus(t, machinesResp, http.StatusOK, "list machines")

	// Create Bot on hostA with desktop_source='pool' and grant topic message permission.
	botID := env.createDualSlotAgent(ownerToken, wsID, hostA, "PoolBot", "private")
	enResp := env.request(http.MethodPost, base+"/agents/"+botID+"/bot/enable", ownerToken, map[string]any{
		"desktop_preference": "virtual_only",
		"desktop_source":     "pool",
	})
	expectStatus(t, enResp, http.StatusOK, "enable bot")
	if str(enResp.body, "desktop_source") != "pool" {
		t.Fatalf("expected desktop_source=pool, got %#v", enResp.body["desktop_source"])
	}
	env.grantAgentPermissions(ownerToken, wsID, botID, []v1.PermissionPoint{v1.PermTopicMessage})

	// Create an Official Runtime Bot with desktop_source='auto' (must resolve to remote pool).
	officialBotID := env.createDualSlotAgent(ownerToken, wsID, officialHost, "OfficialPoolBot", "private")
	if _, err := env.pool.Exec(context.Background(), `UPDATE machines SET kind = 'official' WHERE id = $1`, officialHost); err != nil {
		t.Fatal(err)
	}
	expectStatus(t, env.request(http.MethodPost, base+"/agents/"+officialBotID+"/bot/enable", ownerToken, map[string]any{
		"desktop_preference": "virtual_only",
		"desktop_source":     "auto",
	}), http.StatusOK, "enable official bot")
	env.grantAgentPermissions(ownerToken, wsID, officialBotID, []v1.PermissionPoint{v1.PermTopicMessage})

	// Create a third Bot to test capacity exhaustion across the 2 total pool slots.
	thirdBotID := env.createDualSlotAgent(ownerToken, wsID, hostA, "OverflowBot", "private")
	expectStatus(t, env.request(http.MethodPost, base+"/agents/"+thirdBotID+"/bot/enable", ownerToken, map[string]any{
		"desktop_preference": "virtual_only",
		"desktop_source":     "pool",
	}), http.StatusOK, "enable third bot")

	// Wake machine bot and verify RunLease includes RunExecution.VirtualDesktop with mode="remote".
	expectStatus(t, env.request(http.MethodPost, base+"/agents/"+botID+"/bot/wake", ownerToken, map[string]any{"prompt": "Open app"}), http.StatusAccepted, "wake bot")
	lease := leaseOf(t, env.claim(tokenA), "claim run")
	runID := str(lease, "run_id")
	runToken := str(lease, "run_token")
	execMap, _ := lease["execution"].(map[string]any)
	vdMap, _ := execMap["virtual_desktop"].(map[string]any)
	if vdMap == nil || vdMap["mode"] != "remote" || vdMap["pool_ready"] != true {
		t.Fatalf("expected remote RunVirtualDesktop in lease, got %#v", vdMap)
	}

	// Interactive user cannot call /exec directly (strictly Bot self-run only).
	expectStatus(t, env.request(http.MethodPost, base+"/agents/"+botID+"/bot/virtual-desktop/exec", ownerToken, map[string]any{
		"argv": []string{"echo", "hi"},
	}), http.StatusForbidden, "human denied bot exec")

	// Spin up simulated pool daemon loops for hostA and hostB.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var filesMu sync.Mutex
	storedFiles := map[string][]byte{}
	var startGateMu sync.Mutex
	var startClaimedCh chan struct{}
	var startReleaseCh chan struct{}
	runDaemon := func(tok string) {
		for ctx.Err() == nil {
			claimResp := env.request(http.MethodPost, "/api/v1/machines/vdesktop/commands/claim", tok, map[string]any{"wait_seconds": 1})
			if claimResp.status != http.StatusOK {
				time.Sleep(50 * time.Millisecond)
				continue
			}
			cmd, _ := claimResp.body["command"].(map[string]any)
			if cmd == nil {
				continue
			}
			cmdID := str(cmd, "id")
			action := str(cmd, "action")
			switch action {
			case v1.VirtualDesktopCmdEnsureStarted:
				startGateMu.Lock()
				claimed := startClaimedCh
				release := startReleaseCh
				startClaimedCh = nil
				startReleaseCh = nil
				startGateMu.Unlock()
				if claimed != nil {
					close(claimed)
				}
				if release != nil {
					select {
					case <-release:
					case <-ctx.Done():
					}
				}
				_ = env.request(http.MethodPost, "/api/v1/machines/vdesktop/commands/"+cmdID+"/result", tok, map[string]any{
					"ok": true, "exit_code": 0, "state": "running",
				})
			case v1.VirtualDesktopCmdExec:
				_ = env.request(http.MethodPost, "/api/v1/machines/vdesktop/commands/"+cmdID+"/result", tok, map[string]any{
					"ok":            true,
					"exit_code":     0,
					"state":         "running",
					"stdout_base64": base64.StdEncoding.EncodeToString([]byte("remote-ok")),
				})
			case v1.VirtualDesktopCmdCopyIn:
				req, _ := http.NewRequestWithContext(ctx, http.MethodGet, env.server.URL+"/api/v1/machines/vdesktop/commands/"+cmdID+"/payload", nil)
				req.Header.Set("Authorization", "Bearer "+tok)
				resp, err := http.DefaultClient.Do(req)
				if err == nil {
					raw, _ := io.ReadAll(resp.Body)
					_ = resp.Body.Close()
					filesMu.Lock()
					storedFiles[str(cmd, "guest_path")] = raw
					filesMu.Unlock()
					_ = env.request(http.MethodPost, "/api/v1/machines/vdesktop/commands/"+cmdID+"/result", tok, map[string]any{
						"ok": true, "exit_code": 0, "state": "running", "size_bytes": len(raw),
					})
				}
			case v1.VirtualDesktopCmdCopyOut:
				filesMu.Lock()
				data := storedFiles[str(cmd, "guest_path")]
				filesMu.Unlock()
				req, _ := http.NewRequestWithContext(ctx, http.MethodPost, env.server.URL+"/api/v1/machines/vdesktop/commands/"+cmdID+"/payload", bytes.NewReader(data))
				req.Header.Set("Authorization", "Bearer "+tok)
				req.Header.Set("Content-Type", "application/octet-stream")
				resp, err := http.DefaultClient.Do(req)
				if err == nil {
					_ = resp.Body.Close()
					_ = env.request(http.MethodPost, "/api/v1/machines/vdesktop/commands/"+cmdID+"/result", tok, map[string]any{
						"ok": true, "exit_code": 0, "state": "running", "size_bytes": len(data),
					})
				}
			case v1.VirtualDesktopCmdRemove, v1.VirtualDesktopCmdStop, v1.VirtualDesktopCmdReset:
				_ = env.request(http.MethodPost, "/api/v1/machines/vdesktop/commands/"+cmdID+"/result", tok, map[string]any{
					"ok": true, "exit_code": 0, "state": "sleeping",
				})
			}
		}
	}
	go runDaemon(tokenA)
	go runDaemon(tokenB)

	// Bot executes command -> auto-acquires desktop from pool and returns stdout.
	execResp := env.request(http.MethodPost, base+"/agents/"+botID+"/bot/virtual-desktop/exec", runToken, map[string]any{
		"argv": []string{"agent-desktop", "status"},
	})
	expectStatus(t, execResp, http.StatusOK, "bot exec on pooled desktop")
	desktopID := str(execResp.body, "desktop_id")
	leasedMachineID := str(execResp.body, "machine_id")
	if desktopID == "" || leasedMachineID == "" {
		t.Fatalf("expected desktop_id and machine_id, got %#v", execResp.body)
	}
	decodedOut, _ := base64.StdEncoding.DecodeString(str(execResp.body, "stdout_base64"))
	if string(decodedOut) != "remote-ok" {
		t.Fatalf("stdout = %q, want remote-ok", string(decodedOut))
	}

	// Copy-in and copy-out round-trip binary bytes through the relay.
	copyInReq, _ := http.NewRequest(http.MethodPost, env.server.URL+base+"/agents/"+botID+"/bot/virtual-desktop/copy-in?guest_path=/home/podgents/hello.txt", strings.NewReader("pool-payload"))
	copyInReq.Header.Set("Authorization", "Bearer "+runToken)
	copyInHTTP, err := http.DefaultClient.Do(copyInReq)
	if err != nil || copyInHTTP.StatusCode != http.StatusOK {
		t.Fatalf("copy-in failed: err=%v resp=%v", err, copyInHTTP)
	}
	_ = copyInHTTP.Body.Close()

	copyOutReq, _ := http.NewRequest(http.MethodGet, env.server.URL+base+"/agents/"+botID+"/bot/virtual-desktop/copy-out?guest_path=/home/podgents/hello.txt", nil)
	copyOutReq.Header.Set("Authorization", "Bearer "+runToken)
	copyOutHTTP, err := http.DefaultClient.Do(copyOutReq)
	if err != nil || copyOutHTTP.StatusCode != http.StatusOK {
		t.Fatalf("copy-out failed: err=%v resp=%v", err, copyOutHTTP)
	}
	copiedOut, _ := io.ReadAll(copyOutHTTP.Body)
	_ = copyOutHTTP.Body.Close()
	if string(copiedOut) != "pool-payload" {
		t.Fatalf("copy-out bytes = %q, want pool-payload", string(copiedOut))
	}

	// Stage status for session_name=vdesktop routes directly to the leased pool host machine and vdesktop-<id>.
	stageResp := env.request(http.MethodGet, base+"/agents/"+botID+"/bot/stage?session_name=vdesktop", ownerToken, nil)
	expectStatus(t, stageResp, http.StatusOK, "stage status routed to pool host")
	if stageResp.body["supported"] != true || str(stageResp.body, "machine_id") != leasedMachineID {
		t.Fatalf("expected stage routed to leased machine %s, got %#v", leasedMachineID, stageResp.body)
	}
	wantStageSession := v1.VirtualDesktopInstanceStageSession(desktopID)
	if str(stageResp.body, "session_name") != wantStageSession {
		t.Fatalf("stage session = %q, want %q", str(stageResp.body, "session_name"), wantStageSession)
	}

	// Official Runtime Bot wakes, gets remote virtual desktop config, acquires the second slot (on the other host),
	// and can preview/takeover its remote pooled virtual desktop even though its runtime host is kind='official'.
	expectStatus(t, env.request(http.MethodPost, base+"/agents/"+officialBotID+"/bot/wake", ownerToken, map[string]any{"prompt": "Check browser"}), http.StatusAccepted, "wake official bot")
	officialLease := leaseOf(t, env.claim(officialToken), "claim official bot run")
	officialRunToken := str(officialLease, "run_token")
	officialExecMap, _ := officialLease["execution"].(map[string]any)
	officialVdMap, _ := officialExecMap["virtual_desktop"].(map[string]any)
	if officialVdMap == nil || officialVdMap["mode"] != "remote" || officialVdMap["pool_ready"] != true {
		t.Fatalf("expected remote RunVirtualDesktop for official bot, got %#v", officialVdMap)
	}

	officialExec := env.request(http.MethodPost, base+"/agents/"+officialBotID+"/bot/virtual-desktop/exec", officialRunToken, map[string]any{
		"argv": []string{"agent-desktop", "status"},
	})
	expectStatus(t, officialExec, http.StatusOK, "official bot exec on pooled desktop")
	officialDesktopID := str(officialExec.body, "desktop_id")
	officialPoolHost := str(officialExec.body, "machine_id")
	if officialPoolHost == leasedMachineID {
		t.Fatalf("expected least-loaded scheduler to place official bot on second host, both got %s", leasedMachineID)
	}

	// Official Runtime Bot stage for local session is still forbidden, while vdesktop routes to remote pool host!
	expectStatus(t, env.request(http.MethodPost, base+"/agents/"+officialBotID+"/bot/stage/tickets", ownerToken, map[string]any{
		"session_name": "default",
	}), http.StatusPreconditionFailed, "official bot local stage still blocked")
	officialStage := env.request(http.MethodGet, base+"/agents/"+officialBotID+"/bot/stage?session_name=vdesktop", ownerToken, nil)
	expectStatus(t, officialStage, http.StatusOK, "official bot remote vdesktop stage allowed")
	if officialStage.body["supported"] != true || str(officialStage.body, "machine_id") != officialPoolHost ||
		str(officialStage.body, "session_name") != v1.VirtualDesktopInstanceStageSession(officialDesktopID) {
		t.Fatalf("unexpected official bot vdesktop stage: %#v", officialStage.body)
	}

	// Both pool slots (hostA: 1 + hostB: 1 = 2) are now occupied -> third Bot hits 409 capacity exhausted.
	overflowResp := env.request(http.MethodPost, base+"/agents/"+thirdBotID+"/bot/virtual-desktop/acquire", ownerToken, map[string]any{})
	expectStatus(t, overflowResp, http.StatusConflict, "pool capacity exhausted")

	// Idle reaper skips botID's desktop while run is active even when last_activity_at is backdated.
	if _, err := env.pool.Exec(context.Background(),
		`UPDATE virtual_desktop_instances SET last_activity_at = now() - interval '2 hours' WHERE id = $1`,
		desktopID); err != nil {
		t.Fatal(err)
	}
	if reaped := env.vdesktopPool.ReapIdle(context.Background()); reaped != 0 {
		t.Fatalf("expected 0 reaped while bot run active, got %d", reaped)
	}

	// Mark botID's run finished, but open a pending takeover -> reaper must still skip it.
	if _, err := env.pool.Exec(context.Background(),
		`UPDATE runs SET state = 'succeeded' WHERE id = $1`, runID); err != nil {
		t.Fatal(err)
	}
	takeoverID := uuid.NewString()
	if _, err := env.pool.Exec(context.Background(), `
		INSERT INTO agent_bot_takeovers (
			id, workspace_id, agent_id, topic_id, reason, session_name, status, provenance,
			created_by_kind, created_by_id, version, expires_at, created_at, updated_at
		) VALUES ($1, $2, $3, (SELECT topic_id FROM runs WHERE id = $5), 'login', 'vdesktop', 'pending', 'manual_wake', 'agent', $4, 1, now() + interval '10 minutes', now(), now())`,
		takeoverID, wsID, botID, botID, runID); err != nil {
		t.Fatal(err)
	}
	if reaped := env.vdesktopPool.ReapIdle(context.Background()); reaped != 0 {
		t.Fatalf("expected 0 reaped while open takeover exists, got %d", reaped)
	}

	// Resolve takeover -> reaper reclaims the idle desktop and frees the slot for thirdBotID.
	if _, err := env.pool.Exec(context.Background(),
		`UPDATE agent_bot_takeovers SET status = 'completed', resolved_at = now() WHERE id = $1`, takeoverID); err != nil {
		t.Fatal(err)
	}
	if reaped := env.vdesktopPool.ReapIdle(context.Background()); reaped != 1 {
		t.Fatalf("expected 1 reaped after idle & no run/takeover, got %d", reaped)
	}

	// Now thirdBotID can acquire the freed slot!
	thirdStart := env.request(http.MethodPost, base+"/agents/"+thirdBotID+"/bot/virtual-desktop/acquire", ownerToken, map[string]any{})
	expectStatus(t, thirdStart, http.StatusOK, "third bot acquires freed slot")
	thirdInst, _ := thirdStart.body["instance"].(map[string]any)
	thirdDesktopID := str(thirdInst, "id")
	if thirdDesktopID == "" {
		t.Fatalf("expected instance.id in acquire response, got %#v", thirdStart.body)
	}

	// Waking an expired sleeping desktop marks it 'starting' and refreshes last_activity_at before
	// EnsureStarted completes, so a concurrent ReapIdle cannot destroy it mid-flight.
	if _, err := env.pool.Exec(context.Background(),
		`UPDATE virtual_desktop_instances SET state = 'sleeping', last_activity_at = now() - interval '2 hours' WHERE id = $1`,
		thirdDesktopID); err != nil {
		t.Fatal(err)
	}
	claimedCh := make(chan struct{})
	releaseCh := make(chan struct{})
	startGateMu.Lock()
	startClaimedCh = claimedCh
	startReleaseCh = releaseCh
	startGateMu.Unlock()

	wakeDone := make(chan response, 1)
	go func() {
		wakeDone <- env.request(http.MethodPost, base+"/agents/"+thirdBotID+"/bot/virtual-desktop/acquire", ownerToken, map[string]any{})
	}()
	select {
	case <-claimedCh:
	case <-time.After(5 * time.Second):
		close(releaseCh)
		t.Fatal("timed out waiting for EnsureStarted command during sleeping wakeup")
	}
	var wakingState string
	if err := env.pool.QueryRow(context.Background(), `SELECT state FROM virtual_desktop_instances WHERE id = $1`, thirdDesktopID).Scan(&wakingState); err != nil {
		close(releaseCh)
		t.Fatal(err)
	}
	if wakingState != v1.VirtualDesktopStateStarting {
		close(releaseCh)
		t.Fatalf("expected state='starting' during wakeup, got %q", wakingState)
	}
	if reaped := env.vdesktopPool.ReapIdle(context.Background()); reaped != 0 {
		close(releaseCh)
		t.Fatalf("expected 0 reaped while sleeping desktop is waking, got %d", reaped)
	}
	close(releaseCh)
	expectStatus(t, <-wakeDone, http.StatusOK, "third bot wakeup completes")

	// Upgrading a running pooled desktop dispatches EnsureStarted with force_pull and updates the recorded image.
	upgradeResp := env.request(http.MethodPost, base+"/virtual-desktops/"+thirdDesktopID+"/upgrade", ownerToken, map[string]any{
		"image":      "ghcr.io/podgents/podgents-vdesktop:0.2.0",
		"force_pull": true,
	})
	expectStatus(t, upgradeResp, http.StatusOK, "upgrade pooled desktop image")
	if str(upgradeResp.body, "image") != "ghcr.io/podgents/podgents-vdesktop:0.2.0" {
		t.Fatalf("upgraded image = %q, want 0.2.0", str(upgradeResp.body, "image"))
	}

	// Release remaining instances and verify overview returns to 0 active with total capacity 2.
	expectStatus(t, env.request(http.MethodPost, base+"/agents/"+thirdBotID+"/bot/virtual-desktop/release", ownerToken, map[string]any{}), http.StatusOK, "release third bot desktop")
	expectStatus(t, env.request(http.MethodPost, base+"/agents/"+officialBotID+"/bot/virtual-desktop/release", officialRunToken, map[string]any{}), http.StatusOK, "release official bot desktop")

	ovResp := env.request(http.MethodGet, base+"/virtual-desktops", ownerToken, nil)
	expectStatus(t, ovResp, http.StatusOK, "list workspace virtual desktops")
	var ov v1.WorkspaceVirtualDesktopPoolOverview
	rawOv, _ := json.Marshal(ovResp.body)
	_ = json.Unmarshal(rawOv, &ov)
	if ov.ReadyMachines != 2 || ov.TotalCapacity != 2 || ov.ActiveInstances != 0 {
		t.Fatalf("unexpected overview: %+v", ov)
	}
}

// TestVirtualDesktopPoolPinnedHostScheduling exercises pinning a Bot's remote virtual desktop
// to a specific pool host, config validation, strict no-drift failure modes, and lease migration.
func TestVirtualDesktopPoolPinnedHostScheduling(t *testing.T) {
	env := newBotTestEnv(t, "podgents_vdesktop_pinned_it")

	ownerToken, _ := env.registerUser("vdp-pin-owner@example.dev", "Owner")
	wsID := str(env.request(http.MethodPost, "/api/v1/workspaces", ownerToken, map[string]any{"name": "Pin WS"}).body, "id")
	otherWsID := str(env.request(http.MethodPost, "/api/v1/workspaces", ownerToken, map[string]any{"name": "Other WS"}).body, "id")
	base := "/api/v1/workspaces/" + wsID

	hostA, tokenA := env.enrollDualToolMachine(ownerToken, wsID, 2)
	hostB, tokenB := env.enrollDualToolMachine(ownerToken, wsID, 2)
	disabledHost, _ := env.enrollDualToolMachine(ownerToken, wsID, 2)
	revokedHost, _ := env.enrollDualToolMachine(ownerToken, wsID, 2)
	officialHost, _ := env.enrollDualToolMachine(ownerToken, wsID, 2)
	otherWsHost, _ := env.enrollDualToolMachine(ownerToken, otherWsID, 2)

	if _, err := env.pool.Exec(context.Background(), `UPDATE machines SET kind = 'official' WHERE id = $1`, officialHost); err != nil {
		t.Fatal(err)
	}

	// Enable pools on hostA (cap 2), hostB (cap 1), revokedHost (cap 1), and otherWsHost (cap 1).
	for _, item := range []struct {
		ws     string
		host   string
		maxIns int
	}{
		{wsID, hostA, 2},
		{wsID, hostB, 1},
		{wsID, revokedHost, 1},
		{otherWsID, otherWsHost, 1},
	} {
		resp := env.request(http.MethodPut, "/api/v1/workspaces/"+item.ws+"/machines/"+item.host+"/virtual-desktop-pool", ownerToken, map[string]any{
			"enabled": true, "max_instances": item.maxIns, "cpus_per_desktop": 2, "memory_mib_per_desktop": 2048,
			"resolution": "1280x800", "idle_sleep_minutes": 15, "revision": 0,
		})
		expectStatus(t, resp, http.StatusOK, "save pool")
	}

	if _, err := env.pool.Exec(context.Background(), `UPDATE machines SET revoked_at = now() WHERE id = $1`, revokedHost); err != nil {
		t.Fatal(err)
	}

	dualTools := []map[string]any{
		{
			"tool": "claude-code", "installed": true, "version": "2.1.0",
			"authenticated": true, "version_supported": true,
			"capabilities": []map[string]any{{"name": "model_select", "status": "supported"}},
		},
		{
			"tool": "codex", "installed": true, "version": "1.0.0",
			"authenticated": true, "version_supported": true,
			"capabilities": []map[string]any{{"name": "model_select", "status": "supported"}},
		},
	}

	heartbeat := func(tok string, dockerOK bool) {
		resp := env.request(http.MethodPost, "/api/v1/machines/heartbeat", tok, map[string]any{
			"daemon_version": "0.1.0",
			"daemon_state":   "online",
			"capacity":       2,
			"tools":          dualTools,
			"virtual_desktop_pool": map[string]any{
				"revision":         1,
				"docker_available": dockerOK,
				"running_count":    0,
			},
		})
		expectStatus(t, resp, http.StatusOK, "heartbeat")
	}
	heartbeat(tokenA, true)
	heartbeat(tokenB, true)

	bot1 := env.createDualSlotAgent(ownerToken, wsID, hostA, "PinnedBot", "private")
	bot2 := env.createDualSlotAgent(ownerToken, wsID, hostA, "SecondBot", "private")

	// Config validation failures on enable.
	for _, tc := range []struct {
		name string
		body map[string]any
	}{
		{"invalid_uuid", map[string]any{"desktop_source": "pool", "desktop_machine_id": "not-a-uuid"}},
		{"local_with_machine", map[string]any{"desktop_source": "local", "desktop_machine_id": hostB}},
		{"pool_disabled_host", map[string]any{"desktop_source": "pool", "desktop_machine_id": disabledHost}},
		{"revoked_host", map[string]any{"desktop_source": "pool", "desktop_machine_id": revokedHost}},
		{"official_host", map[string]any{"desktop_source": "pool", "desktop_machine_id": officialHost}},
		{"other_workspace_host", map[string]any{"desktop_source": "pool", "desktop_machine_id": otherWsHost}},
	} {
		resp := env.request(http.MethodPost, base+"/agents/"+bot1+"/bot/enable", ownerToken, tc.body)
		expectStatus(t, resp, http.StatusBadRequest, tc.name)
	}

	// Enable bot1 pinned to hostB.
	en1 := env.request(http.MethodPost, base+"/agents/"+bot1+"/bot/enable", ownerToken, map[string]any{
		"desktop_preference": "virtual_only",
		"desktop_source":     "pool",
		"desktop_machine_id": hostB,
	})
	expectStatus(t, en1, http.StatusOK, "enable bot1 pinned to hostB")
	if str(en1.body, "desktop_machine_id") != hostB {
		t.Fatalf("desktop_machine_id = %q, want %q", str(en1.body, "desktop_machine_id"), hostB)
	}
	statusMap, _ := en1.body["status"].(map[string]any)
	vdSummary, _ := statusMap["virtual_desktop"].(map[string]any)
	if str(vdSummary, "pinned_machine_id") != hostB || vdSummary["pinned_machine_ready"] != true || vdSummary["pool_capacity"] != float64(1) {
		t.Fatalf("unexpected virtual_desktop summary: %#v", vdSummary)
	}

	// Enable bot2 also pinned to hostB (capacity 1) with desktop_source='auto' even when its own runtime host
	// (hostA) has a local virtual desktop enabled: pinning must consistently resolve to remote across BotSummary,
	// stage routing, and RunExecution.VirtualDesktop.
	if _, err := env.pool.Exec(context.Background(),
		`UPDATE machines SET virtual_desktop_status = '{"enabled":true,"state":"running"}'::jsonb WHERE id = $1`, hostA); err != nil {
		t.Fatal(err)
	}
	en2 := env.request(http.MethodPost, base+"/agents/"+bot2+"/bot/enable", ownerToken, map[string]any{
		"desktop_preference": "virtual_only",
		"desktop_source":     "auto",
		"desktop_machine_id": hostB,
	})
	expectStatus(t, en2, http.StatusOK, "enable bot2 pinned to hostB")
	statusMap2, _ := en2.body["status"].(map[string]any)
	vdSummary2, _ := statusMap2["virtual_desktop"].(map[string]any)
	if str(vdSummary2, "mode") != "remote" || vdSummary2["available"] != true || str(vdSummary2, "pinned_machine_id") != hostB {
		t.Fatalf("expected pinned auto bot2 summary mode=remote even with local vdesktop enabled, got %#v", vdSummary2)
	}
	// Before leasing, vdesktop stage must report vdesktop_not_leased instead of falling back to local hostA.
	stageBeforeLease := env.request(http.MethodGet, base+"/agents/"+bot2+"/bot/stage?session_name=vdesktop", ownerToken, nil)
	expectStatus(t, stageBeforeLease, http.StatusOK, "pinned auto bot2 stage status")
	if stageBeforeLease.body["supported"] != false || str(stageBeforeLease.body, "reason") != "vdesktop_not_leased" {
		t.Fatalf("expected supported=false reason=vdesktop_not_leased, got %#v", stageBeforeLease.body)
	}
	// Waking bot2 must deliver RunVirtualDesktop.Mode == "remote" so the executor never falls back to local desktop.
	expectStatus(t, env.request(http.MethodPost, base+"/agents/"+bot2+"/bot/wake", ownerToken, map[string]any{"prompt": "Check pinned desktop"}), http.StatusAccepted, "wake bot2")
	lease2 := leaseOf(t, env.claim(tokenA), "claim bot2 run")
	execMap2, _ := lease2["execution"].(map[string]any)
	vdExec2, _ := execMap2["virtual_desktop"].(map[string]any)
	if vdExec2 == nil || str(vdExec2, "mode") != "remote" || vdExec2["pool_ready"] != true {
		t.Fatalf("expected remote RunVirtualDesktop for pinned auto bot2, got %#v", vdExec2)
	}
	if _, err := env.pool.Exec(context.Background(), `UPDATE runs SET state = 'succeeded' WHERE id = $1`, str(lease2, "run_id")); err != nil {
		t.Fatal(err)
	}

	// Start simulated pool daemons on both hosts.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runSimpleDaemon := func(tok string) {
		for ctx.Err() == nil {
			claimResp := env.request(http.MethodPost, "/api/v1/machines/vdesktop/commands/claim", tok, map[string]any{"wait_seconds": 1})
			if claimResp.status != http.StatusOK {
				time.Sleep(50 * time.Millisecond)
				continue
			}
			cmd, _ := claimResp.body["command"].(map[string]any)
			if cmd == nil {
				continue
			}
			cmdID := str(cmd, "id")
			state := "running"
			if str(cmd, "action") != v1.VirtualDesktopCmdEnsureStarted {
				state = "sleeping"
			}
			_ = env.request(http.MethodPost, "/api/v1/machines/vdesktop/commands/"+cmdID+"/result", tok, map[string]any{
				"ok": true, "exit_code": 0, "state": state,
			})
		}
	}
	go runSimpleDaemon(tokenA)
	go runSimpleDaemon(tokenB)

	// bot1 acquires -> must land on pinned hostB even though hostA has more free capacity (2 vs 1).
	acq1 := env.request(http.MethodPost, base+"/agents/"+bot1+"/bot/virtual-desktop/acquire", ownerToken, map[string]any{})
	expectStatus(t, acq1, http.StatusOK, "bot1 acquire pinned hostB")
	inst1, _ := acq1.body["instance"].(map[string]any)
	if str(inst1, "machine_id") != hostB {
		t.Fatalf("bot1 landed on %q, want pinned hostB %q", str(inst1, "machine_id"), hostB)
	}
	desktop1ID := str(inst1, "id")

	// Re-acquiring bot1 with unchanged pinned host reuses the exact same instance.
	acq1Again := env.request(http.MethodPost, base+"/agents/"+bot1+"/bot/virtual-desktop/acquire", ownerToken, map[string]any{})
	expectStatus(t, acq1Again, http.StatusOK, "bot1 reuse pinned lease")
	inst1Again, _ := acq1Again.body["instance"].(map[string]any)
	if str(inst1Again, "id") != desktop1ID {
		t.Fatalf("reused desktop id = %q, want %q", str(inst1Again, "id"), desktop1ID)
	}

	// bot2 is also pinned to hostB (which is now 1/1 full while hostA has 2 free slots).
	// Acquire must fail with 409 vdesktop_pinned_machine_full instead of drifting to hostA.
	acq2Full := env.request(http.MethodPost, base+"/agents/"+bot2+"/bot/virtual-desktop/acquire", ownerToken, map[string]any{})
	expectStatus(t, acq2Full, http.StatusConflict, "bot2 blocked by full pinned hostB")
	if errObj, _ := acq2Full.body["error"].(map[string]any); errObj != nil {
		details, _ := errObj["details"].(map[string]any)
		if str(details, "reason") != "vdesktop_pinned_machine_full" {
			t.Fatalf("expected vdesktop_pinned_machine_full, got %#v", acq2Full.body)
		}
	}

	// Changing bot1's pinned host to hostA while an instance is still leased on hostB:
	// config save succeeds, and acquiring refuses to silently drop hostB's instance until released.
	expectStatus(t, env.request(http.MethodPatch, base+"/agents/"+bot1+"/bot", ownerToken, map[string]any{
		"desktop_machine_id": hostA,
	}), http.StatusOK, "re-pin bot1 to hostA")

	acqMismatch := env.request(http.MethodPost, base+"/agents/"+bot1+"/bot/virtual-desktop/acquire", ownerToken, map[string]any{})
	expectStatus(t, acqMismatch, http.StatusConflict, "acquire blocked until old lease released")
	if errObj, _ := acqMismatch.body["error"].(map[string]any); errObj != nil {
		details, _ := errObj["details"].(map[string]any)
		if str(details, "reason") != "vdesktop_pinned_machine_mismatch" || str(details, "machine_id") != hostB || str(details, "pinned_machine_id") != hostA {
			t.Fatalf("unexpected mismatch error: %#v", acqMismatch.body)
		}
	}

	// Releasing old lease on hostB lets bot1 allocate on the newly pinned hostA.
	expectStatus(t, env.request(http.MethodPost, base+"/agents/"+bot1+"/bot/virtual-desktop/release", ownerToken, map[string]any{}), http.StatusOK, "release old hostB lease")
	acq1Moved := env.request(http.MethodPost, base+"/agents/"+bot1+"/bot/virtual-desktop/acquire", ownerToken, map[string]any{})
	expectStatus(t, acq1Moved, http.StatusOK, "bot1 acquires on newly pinned hostA")
	inst1Moved, _ := acq1Moved.body["instance"].(map[string]any)
	if str(inst1Moved, "machine_id") != hostA {
		t.Fatalf("bot1 moved to %q, want hostA %q", str(inst1Moved, "machine_id"), hostA)
	}

	// Clearing desktop_machine_id back to auto keeps reusing the existing hostA lease.
	clearResp := env.request(http.MethodPatch, base+"/agents/"+bot1+"/bot", ownerToken, map[string]any{
		"desktop_machine_id": "",
	})
	expectStatus(t, clearResp, http.StatusOK, "clear pinned host back to auto")
	if str(clearResp.body, "desktop_machine_id") != "" {
		t.Fatalf("expected empty desktop_machine_id after clear, got %q", str(clearResp.body, "desktop_machine_id"))
	}
	acq1AutoReuse := env.request(http.MethodPost, base+"/agents/"+bot1+"/bot/virtual-desktop/acquire", ownerToken, map[string]any{})
	expectStatus(t, acq1AutoReuse, http.StatusOK, "bot1 reuses lease after clearing pin")
	inst1AutoReuse, _ := acq1AutoReuse.body["instance"].(map[string]any)
	if str(inst1AutoReuse, "id") != str(inst1Moved, "id") {
		t.Fatalf("expected reuse after clearing pin")
	}

	// Switching desktop_source to local auto-clears desktop_machine_id, and pinning while local is rejected.
	expectStatus(t, env.request(http.MethodPatch, base+"/agents/"+bot1+"/bot", ownerToken, map[string]any{
		"desktop_machine_id": hostA,
	}), http.StatusOK, "re-pin bot1 to hostA before local switch")
	localSwitch := env.request(http.MethodPatch, base+"/agents/"+bot1+"/bot", ownerToken, map[string]any{
		"desktop_source": "local",
	})
	expectStatus(t, localSwitch, http.StatusOK, "switch bot1 to local")
	if str(localSwitch.body, "desktop_machine_id") != "" {
		t.Fatalf("expected desktop_machine_id cleared on local switch, got %q", str(localSwitch.body, "desktop_machine_id"))
	}
	expectStatus(t, env.request(http.MethodPatch, base+"/agents/"+bot1+"/bot", ownerToken, map[string]any{
		"desktop_machine_id": hostA,
	}), http.StatusBadRequest, "pinning while local rejected")

	// Offline, Docker-unavailable, and pool-disabled failure modes on pinned hostB (for bot2, which has no lease yet).
	heartbeat(tokenB, false)
	acq2NoDocker := env.request(http.MethodPost, base+"/agents/"+bot2+"/bot/virtual-desktop/acquire", ownerToken, map[string]any{})
	expectStatus(t, acq2NoDocker, http.StatusServiceUnavailable, "pinned host docker unavailable")
	if errObj, _ := acq2NoDocker.body["error"].(map[string]any); errObj != nil {
		details, _ := errObj["details"].(map[string]any)
		if str(details, "reason") != "vdesktop_pinned_docker_unavailable" {
			t.Fatalf("expected vdesktop_pinned_docker_unavailable, got %#v", acq2NoDocker.body)
		}
	}

	if _, err := env.pool.Exec(context.Background(), `UPDATE machines SET last_seen_at = now() - interval '10 minutes' WHERE id = $1`, hostB); err != nil {
		t.Fatal(err)
	}
	// When the pinned host is offline with no lease, BotSummary must NOT silently fall back to local desktop.
	sumOffline := env.request(http.MethodGet, base+"/agents/"+bot2+"/bot/virtual-desktop", ownerToken, nil)
	expectStatus(t, sumOffline, http.StatusOK, "bot2 summary while pinned host offline")
	if str(sumOffline.body, "mode") != "none" || sumOffline.body["available"] != false || str(sumOffline.body, "pinned_machine_id") != hostB {
		t.Fatalf("expected mode=none available=false when pinned host offline, got %#v", sumOffline.body)
	}
	acq2Offline := env.request(http.MethodPost, base+"/agents/"+bot2+"/bot/virtual-desktop/acquire", ownerToken, map[string]any{})
	expectStatus(t, acq2Offline, http.StatusServiceUnavailable, "pinned host offline")
	if errObj, _ := acq2Offline.body["error"].(map[string]any); errObj != nil {
		details, _ := errObj["details"].(map[string]any)
		if str(details, "reason") != "vdesktop_pinned_machine_offline" {
			t.Fatalf("expected vdesktop_pinned_machine_offline, got %#v", acq2Offline.body)
		}
	}

	expectStatus(t, env.request(http.MethodPut, base+"/machines/"+hostB+"/virtual-desktop-pool", ownerToken, map[string]any{
		"enabled": false, "max_instances": 1, "cpus_per_desktop": 2, "memory_mib_per_desktop": 2048,
		"resolution": "1280x800", "idle_sleep_minutes": 15, "revision": 1,
	}), http.StatusOK, "disable pool on hostB")
	acq2Disabled := env.request(http.MethodPost, base+"/agents/"+bot2+"/bot/virtual-desktop/acquire", ownerToken, map[string]any{})
	expectStatus(t, acq2Disabled, http.StatusPreconditionFailed, "pinned host pool disabled")
	if errObj, _ := acq2Disabled.body["error"].(map[string]any); errObj != nil {
		details, _ := errObj["details"].(map[string]any)
		if str(details, "reason") != "vdesktop_pinned_pool_disabled" {
			t.Fatalf("expected vdesktop_pinned_pool_disabled, got %#v", acq2Disabled.body)
		}
	}
}
