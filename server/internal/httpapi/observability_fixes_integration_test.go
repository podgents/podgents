package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/jackc/pgx/v5/pgxpool"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/agent"
	"github.com/podgents/podgents/server/internal/alerting"
	"github.com/podgents/podgents/server/internal/auth"
	"github.com/podgents/podgents/server/internal/config"
	"github.com/podgents/podgents/server/internal/events"
	"github.com/podgents/podgents/server/internal/identity"
	"github.com/podgents/podgents/server/internal/logstore"
	"github.com/podgents/podgents/server/internal/monitoring"
	"github.com/podgents/podgents/server/internal/ops"
	"github.com/podgents/podgents/server/internal/pgtest"
	"github.com/podgents/podgents/server/internal/run"
	"github.com/podgents/podgents/server/internal/runtoken"
	"github.com/podgents/podgents/server/internal/shell"
	"github.com/podgents/podgents/server/internal/skill"
	"github.com/podgents/podgents/server/internal/store"
	"github.com/podgents/podgents/server/internal/topic"
	"github.com/podgents/podgents/server/internal/vault"
)

func TestAppResponsibleAgentCanQueryAppMonitoringAndAlertingWithoutInfraRead(t *testing.T) {
	dsn := pgtest.DSN(t, "podgents_app_agent_obs_it")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)
	db := store.New(pool)
	if _, err := db.MigrateUp(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	wsID := uuid.NewString()
	userID := uuid.NewString()
	appAllowed := uuid.NewString()
	appDenied := uuid.NewString()
	agentID := uuid.NewString()
	topicID := uuid.NewString()
	roundID := uuid.NewString()
	workItemID := uuid.NewString()
	runID := uuid.NewString()
	attemptID := uuid.NewString()
	machineID := uuid.NewString()

	if _, err := pool.Exec(ctx, `INSERT INTO workspaces (id, name) VALUES ($1, 'ws')`, wsID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO users (id, email, display_name) VALUES ($1, 'owner@example.test', 'Owner')`, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO workspace_members (workspace_id, user_id, role, app_ids)
		VALUES ($1, $2, 'member', ARRAY[$3]::text[])`, wsID, userID, appAllowed); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO apps (id, workspace_id, name, owner_id, source, created_by)
		VALUES ($1, $3, 'orders', $4, 'git', $4), ($2, $3, 'billing', $4, 'git', $4)`,
		appAllowed, appDenied, wsID, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO machines (id, workspace_id, name, os, arch) VALUES ($1, $2, 'm1', 'linux', 'amd64')`, machineID, wsID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO agents (id, workspace_id, name, visibility, tool, enabled, created_by)
		VALUES ($1, $2, 'app-bot', 'public', 'pi', true, $3)`, agentID, wsID, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO topics (id, workspace_id, title, visibility, mode, owner_kind, owner_id, creator_id, created_by)
		VALUES ($1, $2, 't', 'public', 'directed', 'user', $3, $3, $3)`, topicID, wsID, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO topic_rounds (id, workspace_id, topic_id, state, mode)
		VALUES ($1, $2, $3, 'open', 'directed')`, roundID, wsID, topicID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO topic_work_items (id, workspace_id, topic_id, round_id, agent_id, source_event_key, input_watermark, origin_user_id)
		VALUES ($1, $2, $3, $4, $5, $6, 1, $7)`, workItemID, wsID, topicID, roundID, agentID, "ev-"+workItemID, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO runs (id, workspace_id, topic_id, round_id, agent_id, work_item_id, correlation_id, trigger, input_watermark, origin_user_id, config_version, state, current_attempt_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, 'mention', 1, $8, 1, 'running', $9)`,
		runID, wsID, topicID, roundID, agentID, workItemID, "corr-"+runID, userID, attemptID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO run_attempts (id, workspace_id, run_id, attempt_no, state, daemon_instance, machine_id, tool, config_version, lease_expires_at)
		VALUES ($1, $2, $3, 1, 'running', 'daemon-1', $4, 'pi', 1, now() + interval '10 minutes')`,
		attemptID, wsID, runID, machineID); err != nil {
		t.Fatal(err)
	}
	// Grant ONLY app.read and app.metrics.read (explicitly NOT infra.read).
	if _, err := pool.Exec(ctx, `
		INSERT INTO agent_permission_grants (workspace_id, agent_id, user_id, permission_points)
		VALUES ($1, $2, $3, ARRAY['app.read', 'app.metrics.read']::text[])`, wsID, agentID, userID); err != nil {
		t.Fatal(err)
	}

	cfg := config.Default()
	v, err := vault.New(cfg.Secrets.EncryptionKey, cfg.Secrets.KeyVersion)
	if err != nil {
		t.Fatal(err)
	}
	hub := events.NewHub()
	pub := &events.Publisher{Journal: db, Hub: hub}
	skillSvc := skill.New(pool)
	agentSvc := agent.New(pool, v, skillSvc, pub, agent.Options{})
	topicSvc := topic.New(pool, agentSvc, pub, topic.Options{})
	runSvc := run.New(pool, topicSvc, agentSvc, pub, run.Options{})
	monStore := monitoring.NewPGStore(pool, nil)
	monSvc := monitoring.New(pool, monStore, v, nil)
	alertSvc := alerting.New(pool, monStore, nil, v, nil)
	opsSvc := ops.New(pool, topicSvc, agentSvc, nil, nil)

	now := time.Now().UTC()
	if err := monStore.EnsurePartitions(ctx, now); err != nil {
		t.Fatal(err)
	}
	if _, err := monStore.Ingest(ctx, wsID, []monitoring.IngestSample{
		{Timestamp: now, MetricName: "app_cpu_millicores", TargetKind: "app", TargetID: appAllowed, Value: 120},
		{Timestamp: now, MetricName: "app_cpu_millicores", TargetKind: "app", TargetID: appDenied, Value: 999},
	}); err != nil {
		t.Fatal(err)
	}

	enabled := true
	ruleAllowed, err := alertSvc.CreateRule(ctx, wsID, "user", userID, alerting.RuleInput{
		Name: "Orders CPU", ScopeKind: alerting.ScopeApp, ScopeID: appAllowed, Enabled: &enabled,
		Severity: alerting.SeverityWarning, QueryMode: alerting.QueryModeVisual,
		MetricName: "app_cpu_millicores", Aggregation: "last", WindowSeconds: 300, Operator: ">=", Threshold: 100,
	}, alerting.RequestMeta{})
	if err != nil {
		t.Fatal(err)
	}
	ruleDenied, err := alertSvc.CreateRule(ctx, wsID, "user", userID, alerting.RuleInput{
		Name: "Billing CPU", ScopeKind: alerting.ScopeApp, ScopeID: appDenied, Enabled: &enabled,
		Severity: alerting.SeverityWarning, QueryMode: alerting.QueryModeVisual,
		MetricName: "app_cpu_millicores", Aggregation: "last", WindowSeconds: 300, Operator: ">=", Threshold: 100,
	}, alerting.RequestMeta{})
	if err != nil {
		t.Fatal(err)
	}
	deniedEventID := uuid.NewString()
	if _, err := pool.Exec(ctx, `
		INSERT INTO alert_events (id, workspace_id, rule_id, fingerprint, rule_name, scope_kind, scope_id, severity, state, started_at, last_eval_at)
		VALUES ($1, $2, $3, 'fp-denied', 'Billing CPU', 'app', $4, 'warning', 'firing', now(), now())`,
		deniedEventID, wsID, ruleDenied.ID, appDenied); err != nil {
		t.Fatal(err)
	}

	const memberTok = "member-limited-app-tok"
	srv := New(cfg, db, hub, auth.NewStaticResolver([]auth.TokenEntry{{
		Token: memberTok, UserID: userID, WorkspaceID: wsID, Role: "member", AppIDs: []string{appAllowed},
	}}), nil)
	srv.Agents = agentSvc
	srv.Runs = runSvc
	srv.Topics = topicSvc
	srv.Monitoring = monSvc
	srv.Alerting = alertSvc
	srv.Ops = opsSvc
	srv.LogStore = logstore.NewPGStore(pool, nil)
	ts := httptest.NewServer(srv.Routes())
	defer ts.Close()

	runTok := runtoken.Sign(srv.runTokenSecret(), runtoken.Claims{
		RunID: runID, AttemptID: attemptID, AgentID: agentID, WorkspaceID: wsID, OriginUserID: userID,
		ExpiresAt: time.Now().Add(time.Hour).Unix(),
	})

	doReq := func(path string) *http.Response {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, ts.URL+path, nil)
		req.Header.Set("Authorization", "Bearer "+runTok)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		return resp
	}

	// 1. Allowed app monitoring query succeeds without infra.read.
	resp := doReq("/api/v1/workspaces/" + wsID + "/monitoring/query?metric=app_cpu_millicores&target_kind=app&target_id=" + appAllowed)
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("authorized app monitoring query status = %d, want 200", resp.StatusCode)
	}

	// 2. Unauthorized app & machine monitoring queries are denied (403).
	respDeniedApp := doReq("/api/v1/workspaces/" + wsID + "/monitoring/query?metric=app_cpu_millicores&target_kind=app&target_id=" + appDenied)
	_ = respDeniedApp.Body.Close()
	if respDeniedApp.StatusCode != http.StatusForbidden {
		t.Fatalf("unauthorized app monitoring query status = %d, want 403", respDeniedApp.StatusCode)
	}
	respDeniedMachine := doReq("/api/v1/workspaces/" + wsID + "/monitoring/query?metric=cpu_usage_active&target_kind=machine&target_id=" + machineID)
	_ = respDeniedMachine.Body.Close()
	if respDeniedMachine.StatusCode != http.StatusForbidden {
		t.Fatalf("machine monitoring query without infra.read status = %d, want 403", respDeniedMachine.StatusCode)
	}

	// 3. Alerting rules list returns ONLY rules for the authorized app.
	respRules := doReq("/api/v1/workspaces/" + wsID + "/alerting/rules")
	defer func() { _ = respRules.Body.Close() }()
	if respRules.StatusCode != http.StatusOK {
		t.Fatalf("alerting rules status = %d, want 200", respRules.StatusCode)
	}
	var rules []alerting.Rule
	if err := json.NewDecoder(respRules.Body).Decode(&rules); err != nil {
		t.Fatal(err)
	}
	foundAllowed := false
	for _, r := range rules {
		if r.ScopeKind != alerting.ScopeApp || r.ScopeID != appAllowed {
			t.Fatalf("app-scoped agent saw unauthorized rule: %s (%s/%s)", r.Name, r.ScopeKind, r.ScopeID)
		}
		if r.ID == ruleAllowed.ID {
			foundAllowed = true
		}
	}
	if !foundAllowed {
		t.Fatalf("expected authorized custom rule %s in %+v", ruleAllowed.ID, rules)
	}

	// 4. Agent SSH action recording persists http_method = 'SSH'.
	srv.RecordAgentSSH(ctx, auth.Principal{
		UserID: userID,
		Run:    &auth.RunActor{RunID: runID, AttemptID: attemptID, AgentID: agentID, WorkspaceID: wsID, OriginUserID: userID},
	}, shell.Target{
		Kind: shell.KindMachine, WorkspaceID: wsID, MachineID: machineID, MachineName: "m1",
	}, "sess-1", "uptime", "127.0.0.1:9999", ops.OutcomeSucceeded, http.StatusOK, nil)
	var sshActions int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM agent_action_records WHERE workspace_id = $1 AND http_method = 'SSH' AND permission_point = $2`,
		wsID, string(v1.PermMachineShell)).Scan(&sshActions); err != nil {
		t.Fatal(err)
	}
	if sshActions != 1 {
		t.Fatalf("SSH action records = %d, want 1", sshActions)
	}

	// 5. inferOpsTarget recognizes ingresses and certificates.
	if kind, id := inferOpsTarget("/workspaces/" + wsID + "/ingresses/ing-1"); kind != ops.ObjectIngress || id != "ing-1" {
		t.Fatalf("inferOpsTarget ingress = (%q, %q)", kind, id)
	}
	if kind, id := inferOpsTarget("/workspaces/" + wsID + "/certificates/cert-1"); kind != ops.ObjectCertificate || id != "cert-1" {
		t.Fatalf("inferOpsTarget cert = (%q, %q)", kind, id)
	}

	// 6. Member with default infra.read + alert.respond but limited app_ids cannot dispatch an unauthorized app alert.
	dispatchReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/workspaces/"+wsID+"/ops/alerts/"+deniedEventID+"/dispatch", nil)
	dispatchReq.Header.Set("Authorization", "Bearer "+memberTok)
	dispatchReq.Header.Set("Idempotency-Key", uuid.NewString())
	dispatchResp, err := http.DefaultClient.Do(dispatchReq)
	if err != nil {
		t.Fatalf("POST dispatch alert: %v", err)
	}
	_ = dispatchResp.Body.Close()
	if dispatchResp.StatusCode != http.StatusForbidden {
		t.Fatalf("unauthorized app alert dispatch status = %d, want 403", dispatchResp.StatusCode)
	}
}

func TestWebShellTicketReplayRevocationOver64FramesAndBadLogUUID(t *testing.T) {
	dsn := pgtest.DSN(t, "podgents_webshell_fixes_it")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)
	if _, err := store.New(pool).MigrateUp(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	wsID := uuid.NewString()
	userID := uuid.NewString()
	machineID := uuid.NewString()
	if _, err := pool.Exec(ctx, `INSERT INTO workspaces (id, name) VALUES ($1, 'ws')`, wsID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO users (id, email, display_name) VALUES ($1, 'u@example.test', 'U')`, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO workspace_members (workspace_id, user_id, role) VALUES ($1, $2, 'admin')`, wsID, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO machines (id, workspace_id, name, os, arch, daemon_state, last_seen_at)
		VALUES ($1, $2, 'box', 'linux', 'amd64', 'online', now())`, machineID, wsID); err != nil {
		t.Fatal(err)
	}

	cfg := config.Default()
	const token = "admin-tok"
	srv := New(cfg, nil, nil, auth.NewStaticResolver([]auth.TokenEntry{{
		Token: token, UserID: userID, WorkspaceID: wsID, Role: "admin",
	}}), nil)
	srv.Identity = identity.New(pool, cfg.Auth, cfg.I18N.Locales, cfg.I18N.DefaultLocale)
	srv.Shell = shell.New(pool, shell.Options{OfflineAfter: time.Minute})
	srv.LogStore = logstore.NewPGStore(pool, nil)
	httpSrv := httptest.NewServer(srv.Routes())
	defer httpSrv.Close()

	// 1. Unified logs invalid UUID returns 400 (not 503).
	badLogReq, _ := http.NewRequest(http.MethodGet, httpSrv.URL+"/api/v1/workspaces/"+wsID+"/logs?cluster_id=bad-uuid", nil)
	badLogReq.Header.Set("Authorization", "Bearer "+token)
	badLogResp, err := http.DefaultClient.Do(badLogReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = badLogResp.Body.Close()
	if badLogResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid UUID logs status = %d, want 400", badLogResp.StatusCode)
	}

	createTicket := func() string {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"target": "machine/box", "cols": 80, "rows": 24})
		req, _ := http.NewRequest(http.MethodPost, httpSrv.URL+"/api/v1/workspaces/"+wsID+"/shell/tickets", bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", uuid.NewString())
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("create ticket status = %d", resp.StatusCode)
		}
		var out struct {
			Ticket string `json:"ticket"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		return out.Ticket
	}

	// 2. Drain >64 frames (80 frames) on fast-exiting session + reject ticket replay.
	t1 := createTicket()
	claimCh := make(chan *shell.Claim, 1)
	go func() {
		for {
			c, err := srv.Shell.Claim(ctx, machineID, wsID, 500*time.Millisecond)
			if err == nil && c != nil {
				claimCh <- c
				return
			}
			if ctx.Err() != nil {
				return
			}
		}
	}()
	wsURL := "ws" + strings.TrimPrefix(httpSrv.URL, "http") + "/api/v1/shell/web?ticket=" + t1
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("dial ws: %v", err)
	}
	defer func() { _ = conn.Close() }()

	// Replaying the same ticket must be rejected with 401.
	_, replayResp, replayErr := websocket.DefaultDialer.Dial(wsURL, nil)
	if replayErr == nil || replayResp == nil || replayResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("ticket replay expected 401, got resp=%v err=%v", replayResp, replayErr)
	}

	var claim *shell.Claim
	select {
	case claim = <-claimCh:
	case <-time.After(5 * time.Second):
		t.Fatal("daemon did not claim session")
	}

	// Emit 80 frames (two batches) and immediately exit.
	for batchIdx := 0; batchIdx < 2; batchIdx++ {
		frames := make([]shell.InputFrame, 40)
		for i := range frames {
			frames[i] = shell.InputFrame{Stream: "stdout", Payload: []byte("x")}
		}
		if _, err := srv.Shell.AppendOutput(ctx, machineID, claim.Session.ID, frames); err != nil {
			t.Fatalf("append batch %d: %v", batchIdx, err)
		}
	}
	if err := srv.Shell.Exit(ctx, machineID, claim.Session.ID, 0, "", ""); err != nil {
		t.Fatalf("exit: %v", err)
	}

	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	receivedBytes := 0
	gotExit := false
	for {
		mt, payload, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("read ws after %d bytes: %v", receivedBytes, err)
		}
		if mt == websocket.BinaryMessage {
			receivedBytes += len(payload)
			continue
		}
		var ctrl map[string]any
		if json.Unmarshal(payload, &ctrl) == nil && ctrl["type"] == "exit" {
			gotExit = true
			break
		}
	}
	if !gotExit || receivedBytes != 80 {
		t.Fatalf("fast-exit drain gotExit=%v bytes=%d, want true and 80", gotExit, receivedBytes)
	}

	// 3. Removing workspace membership invalidates an already-issued ticket before WS upgrade.
	t2 := createTicket()
	if _, err := pool.Exec(ctx, `UPDATE workspace_members SET removed_at = now() WHERE workspace_id = $1 AND user_id = $2`, wsID, userID); err != nil {
		t.Fatal(err)
	}
	_, revokedResp, revokedErr := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(httpSrv.URL, "http")+"/api/v1/shell/web?ticket="+t2, nil)
	if revokedErr == nil || revokedResp == nil || (revokedResp.StatusCode != http.StatusForbidden && revokedResp.StatusCode != http.StatusUnauthorized) {
		t.Fatalf("removed member ticket expected 401/403, got resp=%v err=%v", revokedResp, revokedErr)
	}
}
