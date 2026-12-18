package httpapi_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/podgents/podgents/server/internal/agent"
	"github.com/podgents/podgents/server/internal/alerting"
	"github.com/podgents/podgents/server/internal/auth"
	"github.com/podgents/podgents/server/internal/config"
	"github.com/podgents/podgents/server/internal/connection"
	"github.com/podgents/podgents/server/internal/events"
	"github.com/podgents/podgents/server/internal/field"
	"github.com/podgents/podgents/server/internal/file"
	"github.com/podgents/podgents/server/internal/httpapi"
	"github.com/podgents/podgents/server/internal/idempotency"
	"github.com/podgents/podgents/server/internal/identity"
	"github.com/podgents/podgents/server/internal/machine"
	"github.com/podgents/podgents/server/internal/monitoring"
	"github.com/podgents/podgents/server/internal/notification"
	"github.com/podgents/podgents/server/internal/ops"
	"github.com/podgents/podgents/server/internal/pgtest"
	"github.com/podgents/podgents/server/internal/run"
	"github.com/podgents/podgents/server/internal/skill"
	"github.com/podgents/podgents/server/internal/store"
	"github.com/podgents/podgents/server/internal/team"
	"github.com/podgents/podgents/server/internal/topic"
	"github.com/podgents/podgents/server/internal/vault"
)

func TestResponsibleAgentEndToEndAlertDispatchPatrolAndActionAudit(t *testing.T) {
	const schema = "podgents_ops_it"
	dsn := pgtest.DSN(t, schema)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	t.Cleanup(cancel)

	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect admin pool: %v", err)
	}
	_, _ = admin.Exec(ctx, "DROP SCHEMA IF EXISTS "+schema+" CASCADE")
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatalf("create test schema: %v", err)
	}
	admin.Close()

	poolCfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("parse dsn: %v", err)
	}
	poolCfg.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		_, err := conn.Exec(ctx, "SET search_path TO "+schema)
		return err
	}
	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		t.Fatalf("connect pool: %v", err)
	}
	t.Cleanup(pool.Close)

	db := store.New(pool)
	if _, err := db.MigrateUp(ctx); err != nil {
		t.Fatalf("migrate test schema: %v", err)
	}

	cfg := config.Default()
	cfg.InstanceMode = config.ModeHosted
	cfg.HTTP.PublicURL = "https://podgents.test"
	cfg.Agent.ElevationTTL = 30 * time.Minute
	cfg.Limits.RunHeartbeatTimeout = 45 * time.Second
	cfg.Limits.RunRetryMaxAttempts = 2

	secretVault, err := vault.New(cfg.Secrets.EncryptionKey, cfg.Secrets.KeyVersion)
	if err != nil {
		t.Fatal(err)
	}
	fileSvc, err := file.New(pool, t.TempDir(), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	logBuf := &syncBuffer{}
	logger := slog.New(slog.NewTextHandler(logBuf, &slog.HandlerOptions{Level: slog.LevelError}))
	identitySvc := identity.New(pool, cfg.Auth, cfg.I18N.Locales, cfg.I18N.DefaultLocale)
	monStore := monitoring.NewPGStore(pool, logger)
	monSvc := monitoring.New(pool, monStore, secretVault, logger)
	notifSvc := notification.New(pool, logger)
	hub := events.NewHub()
	pub := &events.Publisher{Journal: db, Hub: hub, Observers: []events.Observer{notifSvc}, SyncObservers: true}
	skillSvc := skill.New(pool)
	agentSvc := agent.New(pool, secretVault, skillSvc, pub, agent.Options{ElevationTTL: cfg.Agent.ElevationTTL, Logger: logger})
	topicSvc := topic.New(pool, agentSvc, pub, topic.Options{Logger: logger})
	runSvc := run.New(pool, topicSvc, agentSvc, pub, run.Options{
		Logger: logger, RetryMaxAttempts: 2, HeartbeatTimeout: 45 * time.Second,
		ReconcileTimeout: 45 * time.Second, ContextBudgetTokens: 8000, RetryBackoffBase: time.Millisecond,
	})
	agentSvc.SetRunVisibility(topicSvc.NewRunVisibility(runSvc))
	machineSvc := machine.New(pool, machine.Options{Installer: testInstaller(t, cfg)})
	alertSvc := alerting.New(pool, monStore, notifSvc, secretVault, logger)
	engine := alerting.NewEngine(alertSvc, logger)
	opsSvc := ops.New(pool, topicSvc, agentSvc, notifSvc, logger)
	pub.Observers = append(pub.Observers, opsSvc)
	alertSvc.SetAlertHooks(
		func(ctx context.Context, ev alerting.Event, rule alerting.Rule) {
			opsSvc.HandleAlertFiring(ctx, ops.AlertSnapshot{
				WorkspaceID:  ev.WorkspaceID,
				EventID:      ev.ID,
				RuleID:       ev.RuleID,
				RuleName:     ev.RuleName,
				ScopeKind:    ev.ScopeKind,
				ScopeID:      ev.ScopeID,
				TargetName:   ev.TargetName,
				Severity:     ev.Severity,
				MetricName:   ev.MetricName,
				TriggerExpr:  ev.TriggerExpr,
				TriggerValue: ev.TriggerValue,
				Threshold:    ev.Threshold,
				Operator:     ev.Operator,
				Summary:      ev.Annotations["summary"],
				Labels:       ev.Labels,
			})
		},
		func(ctx context.Context, ev alerting.Event, rule alerting.Rule) {
			opsSvc.HandleAlertResolved(ctx, ops.AlertSnapshot{
				WorkspaceID: ev.WorkspaceID,
				EventID:     ev.ID,
				RuleID:      ev.RuleID,
				RuleName:    ev.RuleName,
				ScopeKind:   ev.ScopeKind,
				ScopeID:     ev.ScopeID,
				TargetName:  ev.TargetName,
				Severity:    ev.Severity,
			})
		},
	)

	reapers := team.NewRegistry(team.CoreReaper{}, machine.Reaper{}, agent.Reaper{}, topic.Reaper{}, run.Reaper{})
	teamSvc := team.New(pool, time.Hour, reapers)
	teamSvc.SetBlobCleaner(fileSvc)

	srv := httpapi.New(cfg, db, hub, auth.Chain{identitySvc}, logger)
	srv.Identity = identitySvc
	srv.Team = teamSvc
	srv.Connections = connection.New(pool, secretVault)
	srv.Files = fileSvc
	srv.Fields = field.New(pool)
	srv.Machines = machineSvc
	srv.Agents = agentSvc
	srv.Skills = skillSvc
	srv.Topics = topicSvc
	srv.Runs = runSvc
	srv.Monitoring = monSvc
	srv.Notifications = notifSvc
	srv.Alerting = alertSvc
	srv.Ops = opsSvc
	srv.FileVisibility = topicSvc
	srv.Idempotency = idempotency.New(pool, 24*time.Hour)
	srv.Mailer = &captureMailer{}

	httpSrv := httptest.NewServer(srv.Routes())
	t.Cleanup(httpSrv.Close)
	e := &t02Env{t: t, server: httpSrv, pool: pool, store: db, identity: identitySvc, logs: logBuf}

	// 1. Register owner, create workspace, enroll a machine, and create a responsible agent.
	ownerAcc := e.request(http.MethodPost, "/api/v1/auth/register", "", authBody("ops-owner@example.test", "correct horse battery", "Ops Owner"))
	expectStatus(t, ownerAcc, http.StatusCreated, "register owner")
	ownerToken := str(ownerAcc.body, "token")
	ownerSession := e.request(http.MethodGet, "/api/v1/auth/session", ownerToken, nil)
	expectStatus(t, ownerSession, http.StatusOK, "owner session")
	ownerID := str(ownerSession.body["user"].(map[string]any), "id")

	space := e.request(http.MethodPost, "/api/v1/workspaces", ownerToken, map[string]any{"name": "Ops Lab"})
	expectStatus(t, space, http.StatusCreated, "create workspace")
	ws := str(space.body, "id")

	connect := e.request(http.MethodPost, "/api/v1/workspaces/"+ws+"/machines/connect-tokens", ownerToken, nil)
	expectStatus(t, connect, http.StatusCreated, "connect token")
	enrolled := e.request(http.MethodPost, "/api/v1/machines/enroll", "", map[string]any{
		"token": str(connect.body, "token"), "name": "edge-node-01", "os": "linux", "arch": "amd64",
		"daemon_version": "0.1.0", "capacity": 2,
	})
	expectStatus(t, enrolled, http.StatusCreated, "enroll machine")
	machineID := str(enrolled.body, "machine_id")
	machineToken := str(enrolled.body, "machine_token")

	hb := e.request(http.MethodPost, "/api/v1/machines/heartbeat", machineToken, map[string]any{
		"daemon_version": "0.1.0", "daemon_state": "online", "capacity": 2,
		"tools": []map[string]any{{
			"tool": "claude-code", "installed": true, "version": "2.1.0",
			"authenticated": true, "version_supported": true,
		}},
	})
	expectStatus(t, hb, http.StatusOK, "heartbeat")

	agentResp := e.request(http.MethodPost, "/api/v1/workspaces/"+ws+"/agents", ownerToken, map[string]any{
		"name": "Sentinel SRE", "tool": "claude-code", "machine_id": machineID,
		"visibility": "public", "role_prompt": "Autonomous infrastructure SRE",
	})
	expectStatus(t, agentResp, http.StatusCreated, "create agent")
	agentID := str(agentResp.body, "id")

	grantResp := e.request(http.MethodPut, "/api/v1/workspaces/"+ws+"/agents/"+agentID+"/permissions", ownerToken, map[string]any{
		"permission_points": []string{"infra.read", "infra.machine.rename", "collab.topic.message", "collab.project.manage"},
	})
	expectStatus(t, grantResp, http.StatusOK, "grant agent permissions")

	// 2. Assign the agent as Responsible Agent for the machine.
	assignResp := e.request(http.MethodPut, "/api/v1/workspaces/"+ws+"/ops/assignments", ownerToken, map[string]any{
		"object_kind":      "machine",
		"object_id":        machineID,
		"agent_id":         agentID,
		"autonomy_mode":    "auto",
		"alert_severities": []string{"critical", "warning"},
		"cooldown_seconds": 0,
		"notify_on_action": true,
		"note":             "Inspect CPU spikes and stabilize services.",
	})
	expectStatus(t, assignResp, http.StatusOK, "assign responsible agent")
	if str(assignResp.body, "agent_id") != agentID {
		t.Fatalf("expected agent_id %s, got %v", agentID, assignResp.body)
	}

	// 3. Create an alert rule for the machine, ingest a high-CPU sample, and evaluate -> triggers autonomous incident.
	ruleResp := e.request(http.MethodPost, "/api/v1/workspaces/"+ws+"/alerting/rules", ownerToken, map[string]any{
		"name": "High CPU", "scope_kind": "machine", "scope_id": machineID,
		"severity": "critical", "query_mode": "visual", "metric_name": "cpu_usage_active",
		"aggregation": "avg", "window_seconds": 300, "operator": ">", "threshold": 80,
		"for_seconds": 0, "eval_interval_seconds": 30,
	})
	expectStatus(t, ruleResp, http.StatusCreated, "create alert rule")

	now := time.Now().UTC().Truncate(time.Second)
	if _, err := monStore.Ingest(context.Background(), ws, []monitoring.IngestSample{{
		Timestamp:  now.Add(-30 * time.Second),
		TargetKind: "machine",
		TargetID:   machineID,
		Plugin:     "cpu",
		MetricName: "cpu_usage_active",
		Labels:     map[string]string{"cpu": "cpu-total"},
		Value:      96.5,
	}}); err != nil {
		t.Fatalf("ingest sample: %v", err)
	}
	ruleObj, err := alertSvc.GetRule(context.Background(), ws, str(ruleResp.body, "id"))
	if err != nil {
		t.Fatalf("get alert rule: %v", err)
	}
	if err := engine.EvaluateRule(context.Background(), ruleObj, now); err != nil {
		t.Fatalf("evaluate rule: %v", err)
	}
	engine.WaitHooks()

	incListResp := e.request(http.MethodGet, "/api/v1/workspaces/"+ws+"/ops/incidents?object_kind=machine&object_id="+machineID, ownerToken, nil)
	expectStatus(t, incListResp, http.StatusOK, "list incidents")
	var incidents []map[string]any
	if err := json.Unmarshal(incListResp.raw, &incidents); err != nil || len(incidents) != 1 {
		t.Fatalf("expected 1 auto-dispatched incident, got err=%v body=%s", err, incListResp.raw)
	}
	incidentID := str(incidents[0], "id")
	alertEventID := str(incidents[0], "alert_event_id")
	incidentTopicID := str(incidents[0], "topic_id")

	// 3b. Re-dispatching the same active alert returns the existing incident without spawning duplicates.
	dupResp := e.request(http.MethodPost, "/api/v1/workspaces/"+ws+"/ops/alerts/"+alertEventID+"/dispatch", ownerToken, nil)
	expectStatus(t, dupResp, http.StatusCreated, "duplicate alert dispatch deduplicates")
	if str(dupResp.body, "id") != incidentID {
		t.Fatalf("expected deduplicated incident %s, got %#v", incidentID, dupResp.body)
	}
	var incCount int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM agent_ops_incidents WHERE workspace_id = $1 AND alert_event_id = $2`, ws, alertEventID).Scan(&incCount); err != nil || incCount != 1 {
		t.Fatalf("expected exactly 1 incident for alert %s, got count=%d err=%v", alertEventID, incCount, err)
	}
	var hiddenTopics int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM topics WHERE workspace_id = $1 AND hidden = true`, ws).Scan(&hiddenTopics); err != nil || hiddenTopics != 1 {
		t.Fatalf("expected exactly 1 hidden topic for deduplicated alert, got count=%d err=%v", hiddenTopics, err)
	}

	// 3c. Alert auto-recovery posts a system-authored notice to the incident topic.
	opsSvc.HandleAlertResolved(ctx, ops.AlertSnapshot{
		WorkspaceID: ws,
		EventID:     alertEventID,
		RuleName:    "High CPU",
		ScopeKind:   "machine",
		ScopeID:     machineID,
		TargetName:  "edge-node-01",
	})
	var sysAuthorKind, sysAuthorID string
	if err := pool.QueryRow(ctx, `
		SELECT author_kind, author_id FROM topic_messages
		WHERE topic_id = $1 AND meta->>'type' = 'ops_alert_resolved'
		ORDER BY sequence DESC LIMIT 1`, incidentTopicID).Scan(&sysAuthorKind, &sysAuthorID); err != nil {
		t.Fatalf("expected system recovery message in topic %s: %v", incidentTopicID, err)
	}
	if sysAuthorKind != "system" || sysAuthorID != "system" {
		t.Fatalf("expected system author, got kind=%q id=%q", sysAuthorKind, sysAuthorID)
	}

	// 4. Claim the run as the daemon -> receive a run_token -> execute an authorized mutation without confirmation.
	// Enable the action receipt so the active-incident suppression is observable.
	if err := notifSvc.SavePreferences(ctx, ws, ownerID, []notification.PreferenceUpdate{
		{Type: notification.TypeOpsActionCompleted, Enabled: true},
	}); err != nil {
		t.Fatalf("enable action receipts: %v", err)
	}
	claim := e.request(http.MethodPost, "/api/v1/machines/runs/claim", machineToken, map[string]any{
		"machine_id": machineID, "daemon_instance": "d-1", "capacity": 1,
	})
	expectStatus(t, claim, http.StatusOK, "claim run")
	lease, _ := claim.body["lease"].(map[string]any)
	runToken := str(lease, "run_token")
	runID := str(lease, "run_id")
	attemptID := str(lease, "attempt_id")
	if runToken == "" || runID == "" {
		t.Fatalf("expected run_token and run_id in lease, got %#v", claim.body)
	}

	started := e.request(http.MethodPost, "/api/v1/machines/runs/"+runID+"/started", machineToken, map[string]any{
		"attempt_id": attemptID, "daemon_instance": "d-1", "dir_ref": str(lease, "dir_ref"),
		"tool": "claude-code", "tool_version": "2.1.0", "model": "sonnet",
		"session_reuse": "new", "dir_reuse": "new",
	})
	expectStatus(t, started, http.StatusOK, "start run")

	rename := e.request(http.MethodPatch, "/api/v1/workspaces/"+ws+"/machines/"+machineID, runToken, map[string]any{
		"name": "edge-node-01-mitigated",
	})
	expectStatus(t, rename, http.StatusOK, "autonomous agent rename machine")

	// A reply in the incident topic is collaboration: it must neither appear as an executed ops
	// action nor inflate the incident's action count.
	incidentDetail := e.request(http.MethodGet, "/api/v1/workspaces/"+ws+"/ops/incidents/"+incidentID, ownerToken, nil)
	expectStatus(t, incidentDetail, http.StatusOK, "get active incident")
	posted := e.request(http.MethodPost, "/api/v1/workspaces/"+ws+"/topics/"+incidentTopicID+"/messages", runToken, map[string]any{
		"body_format": "markdown", "body": "Investigating the CPU spike.",
	})
	expectStatus(t, posted, http.StatusOK, "post in incident topic")

	actionsResp := e.request(http.MethodGet, "/api/v1/workspaces/"+ws+"/ops/actions?agent_id="+agentID, ownerToken, nil)
	expectStatus(t, actionsResp, http.StatusOK, "list agent actions")
	var actions []map[string]any
	if err := json.Unmarshal(actionsResp.raw, &actions); err != nil || len(actions) != 1 {
		t.Fatalf("expected only the machine rename as an ops action, got err=%v body=%s", err, actionsResp.raw)
	}
	if str(actions[0], "auth_mode") != "pregranted" || str(actions[0], "outcome") != "succeeded" || str(actions[0], "incident_id") != incidentID {
		t.Fatalf("unexpected action record: %#v", actions[0])
	}

	incidentDetail = e.request(http.MethodGet, "/api/v1/workspaces/"+ws+"/ops/incidents/"+incidentID, ownerToken, nil)
	if incidentDetail.body["actions_count"] != float64(1) {
		t.Fatalf("a chat reply must not count as an executed action: %#v", incidentDetail.body)
	}

	// Project management is ops work even though its permission point lives in the collab namespace.
	project := e.request(http.MethodPost, "/api/v1/workspaces/"+ws+"/projects", ownerToken, map[string]any{"name": "Payments"})
	expectStatus(t, project, http.StatusCreated, "create project")
	projectID := str(project.body, "id")
	updated := e.request(http.MethodPatch, "/api/v1/workspaces/"+ws+"/projects/"+projectID, runToken, map[string]any{"name": "Payments API"})
	expectStatus(t, updated, http.StatusOK, "agent updates project")

	actionsResp = e.request(http.MethodGet, "/api/v1/workspaces/"+ws+"/ops/actions?agent_id="+agentID, ownerToken, nil)
	expectStatus(t, actionsResp, http.StatusOK, "list agent actions after project update")
	if err := json.Unmarshal(actionsResp.raw, &actions); err != nil || len(actions) != 2 {
		t.Fatalf("expected machine rename and project update as ops actions, got err=%v body=%s", err, actionsResp.raw)
	}
	if str(actions[0], "permission_point") != "collab.project.manage" || str(actions[0], "object_kind") != "project" || str(actions[0], "object_id") != projectID {
		t.Fatalf("unexpected project action record: %#v", actions[0])
	}

	notifsResp := e.request(http.MethodGet, "/api/v1/workspaces/"+ws+"/notifications", ownerToken, nil)
	expectStatus(t, notifsResp, http.StatusOK, "list notifications")
	items, _ := notifsResp.body["items"].([]any)
	for _, raw := range items {
		m, _ := raw.(map[string]any)
		if str(m, "type") == notification.TypeOpsActionCompleted {
			t.Fatalf("an active incident action should not notify: %s", notifsResp.raw)
		}
	}

	// 5. Complete the run -> incident transitions to resolved and overview reflects activity.
	done := e.request(http.MethodPost, "/api/v1/machines/runs/"+runID+"/result", machineToken, map[string]any{
		"attempt_id": attemptID, "daemon_instance": "d-1", "state": "succeeded", "outcome": "replied", "duration_ms": 1200,
		"reply": map[string]any{"body_format": "markdown", "body": "Mitigated CPU spike by isolating workload."},
	})
	expectStatus(t, done, http.StatusOK, "finish run")

	detailResp := e.request(http.MethodGet, "/api/v1/workspaces/"+ws+"/ops/incidents/"+incidentID, ownerToken, nil)
	expectStatus(t, detailResp, http.StatusOK, "get incident detail")
	if str(detailResp.body, "state") != "resolved" {
		t.Fatalf("expected incident resolved, got %#v", detailResp.body)
	}

	notifsResp = e.request(http.MethodGet, "/api/v1/workspaces/"+ws+"/notifications", ownerToken, nil)
	expectStatus(t, notifsResp, http.StatusOK, "list incident notifications")
	items, _ = notifsResp.body["items"].([]any)
	foundIncidentNotif := false
	for _, raw := range items {
		m, _ := raw.(map[string]any)
		if str(m, "type") == notification.TypeOpsIncidentCompleted {
			foundIncidentNotif = true
			break
		}
	}
	if !foundIncidentNotif {
		t.Fatalf("expected ops.incident_completed notification in %s", notifsResp.raw)
	}

	// 6. Trigger an on-demand patrol and inspect object detail & workspace overview.
	patrolResp := e.request(http.MethodPost, "/api/v1/workspaces/"+ws+"/ops/objects/machine/"+machineID+"/patrol", ownerToken, map[string]any{
		"note": "Verify disk and memory headroom",
	})
	expectStatus(t, patrolResp, http.StatusCreated, "trigger manual patrol")
	if str(patrolResp.body, "trigger_kind") != "manual_check" {
		t.Fatalf("expected manual_check trigger, got %#v", patrolResp.body)
	}

	objDetailResp := e.request(http.MethodGet, "/api/v1/workspaces/"+ws+"/ops/objects/machine/"+machineID, ownerToken, nil)
	expectStatus(t, objDetailResp, http.StatusOK, "get object ops detail")

	overviewResp := e.request(http.MethodGet, "/api/v1/workspaces/"+ws+"/ops/overview", ownerToken, nil)
	expectStatus(t, overviewResp, http.StatusOK, "get ops overview")
	if overviewResp.body["assigned_objects"] != float64(1) {
		t.Fatalf("expected assigned_objects=1, got %#v", overviewResp.body)
	}
}
