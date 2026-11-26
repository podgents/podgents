package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/podgents/podgents/server/internal/alerting"
	"github.com/podgents/podgents/server/internal/monitoring"
	"github.com/podgents/podgents/server/internal/notification"
	"github.com/podgents/podgents/server/internal/vault"
)

func TestAlertingEndToEndRulesEvaluationSilencesSubscriptionsAndDrilldown(t *testing.T) {
	e := newT04Env(t)
	testVault, err := vault.New("MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=", 1)
	if err != nil {
		t.Fatalf("create test vault: %v", err)
	}
	monStore := monitoring.NewPGStore(e.pool, nil)
	monSvc := monitoring.New(e.pool, monStore, testVault, nil)
	notifSvc := notification.New(e.pool, nil)
	alertSvc := alerting.New(e.pool, monStore, notifSvc, testVault, nil)
	engine := alerting.NewEngine(alertSvc, nil)

	e.api.Monitoring = monSvc
	e.api.Notifications = notifSvc
	e.api.Alerting = alertSvc
	e.machines.SetAlertProvisioner(alertSvc.ProvisionTarget)

	// Register owner and second member to verify default creator routing + subscription routing.
	ownerAcc := e.request(http.MethodPost, "/api/v1/auth/register", "", authBody("alert-owner@example.test", "correct horse battery", "Alert Owner"))
	expectStatus(t, ownerAcc, http.StatusCreated, "register owner")
	ownerToken := str(ownerAcc.body, "token")

	subAcc := e.request(http.MethodPost, "/api/v1/auth/register", "", authBody("alert-sub@example.test", "correct horse battery", "Alert Subscriber"))
	expectStatus(t, subAcc, http.StatusCreated, "register subscriber")
	subToken := str(subAcc.body, "token")
	subUser, _ := subAcc.body["user"].(map[string]any)
	subUserID := str(subUser, "id")

	space := e.request(http.MethodPost, "/api/v1/workspaces", ownerToken, map[string]any{"name": "Alerting Lab"})
	expectStatus(t, space, http.StatusCreated, "create workspace")
	ws := str(space.body, "id")

	// Add second user directly as workspace member.
	if _, err := e.pool.Exec(context.Background(), `
		INSERT INTO workspace_members (workspace_id, user_id, role) VALUES ($1, $2, 'member')`, ws, subUserID); err != nil {
		t.Fatalf("add workspace member: %v", err)
	}

	// Enroll a machine -> triggers automatic built-in rule provisioning!
	connect := e.request(http.MethodPost, "/api/v1/workspaces/"+ws+"/machines/connect-tokens", ownerToken, nil)
	expectStatus(t, connect, http.StatusCreated, "connect token")
	enrolled := e.request(http.MethodPost, "/api/v1/machines/enroll", "", map[string]any{
		"token": str(connect.body, "token"), "name": "prod-node-1", "os": "linux", "arch": "amd64",
	})
	expectStatus(t, enrolled, http.StatusCreated, "enroll machine")
	machineID := str(enrolled.body, "machine_id")

	// 1. Verify built-in rules were provisioned automatically for the machine and system scope.
	rulesResp := e.request(http.MethodGet, "/api/v1/workspaces/"+ws+"/alerting/rules?scope_kind=machine&scope_id="+machineID, ownerToken, nil)
	expectStatus(t, rulesResp, http.StatusOK, "list machine rules")
	var machineRules []map[string]any
	if err := json.Unmarshal(rulesResp.raw, &machineRules); err != nil {
		t.Fatalf("unmarshal machine rules: %v", err)
	}
	if len(machineRules) < 4 {
		t.Fatalf("expected >=4 built-in machine rules, got %d: %s", len(machineRules), rulesResp.raw)
	}

	var cpuRuleID string
	for _, r := range machineRules {
		if str(r, "builtin_key") == "machine.cpu_high" {
			cpuRuleID = str(r, "id")
			break
		}
	}
	if cpuRuleID == "" {
		t.Fatalf("missing machine.cpu_high built-in rule: %s", rulesResp.raw)
	}

	// 2. Built-in rules cannot be deleted, but can be toggled off and back on.
	delBuiltin := e.request(http.MethodDelete, "/api/v1/workspaces/"+ws+"/alerting/rules/"+cpuRuleID, ownerToken, nil)
	if delBuiltin.status != http.StatusPreconditionFailed && delBuiltin.status != http.StatusConflict && delBuiltin.status != http.StatusBadRequest {
		t.Fatalf("expected builtin delete rejection, got %d: %s", delBuiltin.status, delBuiltin.raw)
	}
	toggleOff := e.request(http.MethodPost, "/api/v1/workspaces/"+ws+"/alerting/rules/"+cpuRuleID+"/toggle", ownerToken, map[string]any{"enabled": false})
	expectStatus(t, toggleOff, http.StatusOK, "toggle builtin off")
	if toggleOff.body["enabled"] != false {
		t.Fatalf("expected enabled=false, got: %s", toggleOff.raw)
	}
	toggleOn := e.request(http.MethodPost, "/api/v1/workspaces/"+ws+"/alerting/rules/"+cpuRuleID+"/toggle", ownerToken, map[string]any{"enabled": true})
	expectStatus(t, toggleOn, http.StatusOK, "toggle builtin on")

	// 3. Create a custom visual rule with for_seconds=0 so we can test immediate firing, notification, ack, silence, drilldown, resolve, close.
	customRule := e.request(http.MethodPost, "/api/v1/workspaces/"+ws+"/alerting/rules", ownerToken, map[string]any{
		"name":              "Custom High CPU Alert",
		"scope_kind":        "machine",
		"scope_id":          machineID,
		"severity":          "critical",
		"query_mode":        "visual",
		"metric_name":       "cpu_usage_active",
		"aggregation":       "avg",
		"window_seconds":    300,
		"operator":          ">=",
		"threshold":         80,
		"for_seconds":       0,
		"notify_on_resolve": true,
	})
	expectStatus(t, customRule, http.StatusCreated, "create custom visual rule")
	customRuleID := str(customRule.body, "id")

	// Also verify PromQL custom rule creation.
	promRule := e.request(http.MethodPost, "/api/v1/workspaces/"+ws+"/alerting/rules", ownerToken, map[string]any{
		"name":        "PromQL Memory Pressure",
		"scope_kind":  "machine",
		"scope_id":    machineID,
		"severity":    "warning",
		"query_mode":  "promql",
		"promql_expr": "avg_over_time(mem_used_percent[5m]) > 85",
		"for_seconds": 0,
	})
	expectStatus(t, promRule, http.StatusCreated, "create promql rule")

	// 4. Second user batch-subscribes to the entire machine object!
	batchSub := e.request(http.MethodPost, "/api/v1/workspaces/"+ws+"/alerting/subscriptions/batch", subToken, map[string]any{
		"action": "subscribe",
		"items": []map[string]any{
			{"target_type": "object", "scope_kind": "machine", "scope_id": machineID},
		},
	})
	expectStatus(t, batchSub, http.StatusOK, "batch subscribe object")

	// 5. Ingest high CPU samples and test Live Preview + Engine evaluation.
	now := time.Now().UTC().Truncate(time.Second)
	if _, err := monStore.Ingest(context.Background(), ws, []monitoring.IngestSample{
		{MetricName: "cpu_usage_active", TargetKind: "machine", TargetID: machineID, Plugin: "cpu", Labels: map[string]string{"cpu": "cpu-total"}, Timestamp: now.Add(-60 * time.Second), Value: 92.5},
		{MetricName: "cpu_usage_active", TargetKind: "machine", TargetID: machineID, Plugin: "cpu", Labels: map[string]string{"cpu": "cpu-total"}, Timestamp: now, Value: 96.0},
		{MetricName: "mem_used_percent", TargetKind: "machine", TargetID: machineID, Plugin: "mem", Labels: map[string]string{}, Timestamp: now, Value: 60.0},
	}); err != nil {
		t.Fatalf("ingest high cpu samples: %v", err)
	}

	preview := e.request(http.MethodPost, "/api/v1/workspaces/"+ws+"/alerting/rules/preview", ownerToken, map[string]any{
		"scope_kind":     "machine",
		"scope_id":       machineID,
		"query_mode":     "visual",
		"metric_name":    "cpu_usage_active",
		"aggregation":    "avg",
		"window_seconds": 300,
		"operator":       ">=",
		"threshold":      80,
	})
	expectStatus(t, preview, http.StatusOK, "preview rule")
	if preview.body["valid"] != true || preview.body["firing_count"] != float64(1) {
		t.Fatalf("expected valid preview with firing_count=1, got: %s", preview.raw)
	}

	// Evaluate the custom rule via engine.
	ruleObj, err := alertSvc.GetRule(context.Background(), ws, customRuleID)
	if err != nil {
		t.Fatalf("get custom rule: %v", err)
	}
	if err := engine.EvaluateRule(context.Background(), ruleObj, now); err != nil {
		t.Fatalf("evaluate custom rule: %v", err)
	}

	// 6. Verify firing event exists and BOTH owner (creator) and subscriber received in-app notifications!
	eventsResp := e.request(http.MethodGet, "/api/v1/workspaces/"+ws+"/alerting/events?status=active", ownerToken, nil)
	expectStatus(t, eventsResp, http.StatusOK, "list active events")
	var events []map[string]any
	if err := json.Unmarshal(eventsResp.raw, &events); err != nil {
		t.Fatalf("unmarshal events: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("expected 1 active alert event, got %d: %s", len(events), eventsResp.raw)
	}
	eventID := str(events[0], "id")
	if str(events[0], "state") != "firing" {
		t.Fatalf("expected state=firing, got: %s", eventsResp.raw)
	}

	ownerNotifs := e.request(http.MethodGet, "/api/v1/workspaces/"+ws+"/notifications", ownerToken, nil)
	expectStatus(t, ownerNotifs, http.StatusOK, "owner notifications")
	subNotifs := e.request(http.MethodGet, "/api/v1/workspaces/"+ws+"/notifications", subToken, nil)
	expectStatus(t, subNotifs, http.StatusOK, "subscriber notifications")
	ownerItems, _ := ownerNotifs.body["items"].([]any)
	subItems, _ := subNotifs.body["items"].([]any)
	if len(ownerItems) == 0 || len(subItems) == 0 {
		t.Fatalf("expected notifications for both owner (%d) and subscriber (%d)", len(ownerItems), len(subItems))
	}

	// 7. Metric drilldown returns time series around the alert window.
	drilldown := e.request(http.MethodGet, "/api/v1/workspaces/"+ws+"/alerting/events/"+eventID+"/metrics?pad_minutes=30", ownerToken, nil)
	expectStatus(t, drilldown, http.StatusOK, "event drilldown metrics")
	primary, _ := drilldown.body["primary"].(map[string]any)
	if primary == nil || str(primary, "metric_name") != "cpu_usage_active" {
		t.Fatalf("unexpected drilldown primary: %s", drilldown.raw)
	}

	// 8. State closure: ack -> comment -> silence -> resolve -> close!
	ack := e.request(http.MethodPost, "/api/v1/workspaces/"+ws+"/alerting/events/"+eventID+"/ack", ownerToken, map[string]any{"note": "investigating load spike"})
	expectStatus(t, ack, http.StatusOK, "ack event")
	ackEv, _ := ack.body["event"].(map[string]any)
	if str(ackEv, "state") != "acknowledged" {
		t.Fatalf("expected acknowledged, got: %s", ack.raw)
	}

	sil := e.request(http.MethodPost, "/api/v1/workspaces/"+ws+"/alerting/silences", ownerToken, map[string]any{
		"event_id":         eventID,
		"duration_minutes": 60,
		"comment":          "scheduled load test",
	})
	expectStatus(t, sil, http.StatusCreated, "create silence")
	silenceID := str(sil.body, "id")

	res := e.request(http.MethodPost, "/api/v1/workspaces/"+ws+"/alerting/events/"+eventID+"/resolve", ownerToken, map[string]any{"note": "killed runaway process"})
	expectStatus(t, res, http.StatusOK, "resolve event")
	cls := e.request(http.MethodPost, "/api/v1/workspaces/"+ws+"/alerting/events/"+eventID+"/close", ownerToken, map[string]any{"note": "post-mortem complete"})
	expectStatus(t, cls, http.StatusOK, "close event")

	expSil := e.request(http.MethodDelete, "/api/v1/workspaces/"+ws+"/alerting/silences/"+silenceID, ownerToken, nil)
	expectStatus(t, expSil, http.StatusNoContent, "expire silence")

	// 9. Channels list returns built-in in-app channel + extensible future channel catalog.
	chResp := e.request(http.MethodGet, "/api/v1/workspaces/"+ws+"/alerting/channels", ownerToken, nil)
	expectStatus(t, chResp, http.StatusOK, "list channels")
	catalog, _ := chResp.body["catalog"].([]any)
	if len(catalog) < 5 {
		t.Fatalf("expected channel catalog with upcoming providers, got: %s", chResp.raw)
	}

	// 10. Non-privileged member cannot create silences (aligned with collector write permission).
	memberSil := e.request(http.MethodPost, "/api/v1/workspaces/"+ws+"/alerting/silences", subToken, map[string]any{
		"scope_kind":       "machine",
		"duration_minutes": 30,
	})
	if memberSil.status != http.StatusForbidden {
		t.Fatalf("expected 403 for member creating silence, got %d: %s", memberSil.status, memberSil.raw)
	}

	// 11. Disabling or deleting a rule auto-resolves its active alert events so counters never stay stuck.
	reEvalRule, err := alertSvc.GetRule(context.Background(), ws, customRuleID)
	if err != nil {
		t.Fatalf("reload custom rule: %v", err)
	}
	if err := engine.EvaluateRule(context.Background(), reEvalRule, now.Add(2*time.Minute)); err != nil {
		t.Fatalf("re-evaluate custom rule: %v", err)
	}
	toggleDisable := e.request(http.MethodPost, "/api/v1/workspaces/"+ws+"/alerting/rules/"+customRuleID+"/toggle", ownerToken, map[string]any{"enabled": false})
	expectStatus(t, toggleDisable, http.StatusOK, "disable rule with firing alert")

	afterDisable := e.request(http.MethodGet, "/api/v1/workspaces/"+ws+"/alerting/events?status=active&rule_id="+customRuleID, ownerToken, nil)
	expectStatus(t, afterDisable, http.StatusOK, "list active after disable")
	var remainingAfterDisable []map[string]any
	if err := json.Unmarshal(afterDisable.raw, &remainingAfterDisable); err != nil || len(remainingAfterDisable) != 0 {
		t.Fatalf("expected 0 active events after disabling rule, got: %s", afterDisable.raw)
	}

	// Re-enable, fire again, then delete custom rule -> active event must auto-resolve as rule_deleted.
	reEnable := e.request(http.MethodPost, "/api/v1/workspaces/"+ws+"/alerting/rules/"+customRuleID+"/toggle", ownerToken, map[string]any{"enabled": true})
	expectStatus(t, reEnable, http.StatusOK, "re-enable custom rule")
	reEvalRule, _ = alertSvc.GetRule(context.Background(), ws, customRuleID)
	if err := engine.EvaluateRule(context.Background(), reEvalRule, now.Add(3*time.Minute)); err != nil {
		t.Fatalf("evaluate re-enabled custom rule: %v", err)
	}
	delCustom := e.request(http.MethodDelete, "/api/v1/workspaces/"+ws+"/alerting/rules/"+customRuleID, ownerToken, nil)
	expectStatus(t, delCustom, http.StatusNoContent, "delete custom rule with firing alert")

	afterDelete := e.request(http.MethodGet, "/api/v1/workspaces/"+ws+"/alerting/events?status=active", ownerToken, nil)
	expectStatus(t, afterDelete, http.StatusOK, "list active after delete")
	var remainingAfterDelete []map[string]any
	if err := json.Unmarshal(afterDelete.raw, &remainingAfterDelete); err != nil || len(remainingAfterDelete) != 0 {
		t.Fatalf("expected 0 active events after deleting rule, got: %s", afterDelete.raw)
	}

	// 12. Verify subscription channel_ids filter prevents delivery on unselected channels.
	subOnlyAcc := e.request(http.MethodPost, "/api/v1/auth/register", "", authBody("alert-filtered@example.test", "correct horse battery", "Filtered Subscriber"))
	expectStatus(t, subOnlyAcc, http.StatusCreated, "register filtered subscriber")
	filteredToken := str(subOnlyAcc.body, "token")
	filteredUser, _ := subOnlyAcc.body["user"].(map[string]any)
	filteredUserID := str(filteredUser, "id")
	if _, err := e.pool.Exec(context.Background(), `
		INSERT INTO workspace_members (workspace_id, user_id, role) VALUES ($1, $2, 'member')`, ws, filteredUserID); err != nil {
		t.Fatalf("add filtered member: %v", err)
	}
	subFiltered := e.request(http.MethodPost, "/api/v1/workspaces/"+ws+"/alerting/subscriptions", filteredToken, map[string]any{
		"target_type": "object",
		"scope_kind":  "machine",
		"scope_id":    machineID,
		"channel_ids": []string{"11111111-1111-1111-1111-111111111111"},
	})
	expectStatus(t, subFiltered, http.StatusOK, "create channel-filtered subscription")

	// Fire a fresh rule and ensure filteredUser does NOT get in_app notification.
	chRule := e.request(http.MethodPost, "/api/v1/workspaces/"+ws+"/alerting/rules", ownerToken, map[string]any{
		"name":           "Channel Filter Check",
		"scope_kind":     "machine",
		"scope_id":       machineID,
		"severity":       "critical",
		"query_mode":     "visual",
		"metric_name":    "cpu_usage_active",
		"aggregation":    "avg",
		"window_seconds": 300,
		"operator":       ">=",
		"threshold":      80,
		"for_seconds":    0,
	})
	expectStatus(t, chRule, http.StatusCreated, "create channel filter rule")
	chRuleObj, _ := alertSvc.GetRule(context.Background(), ws, str(chRule.body, "id"))
	if err := engine.EvaluateRule(context.Background(), chRuleObj, now.Add(4*time.Minute)); err != nil {
		t.Fatalf("evaluate channel filter rule: %v", err)
	}
	filteredNotifs := e.request(http.MethodGet, "/api/v1/workspaces/"+ws+"/notifications", filteredToken, nil)
	expectStatus(t, filteredNotifs, http.StatusOK, "filtered subscriber notifications")
	filteredItems, _ := filteredNotifs.body["items"].([]any)
	if len(filteredItems) != 0 {
		t.Fatalf("expected 0 in_app notifications when channel_ids excludes in_app, got %d", len(filteredItems))
	}
}

// TestAlertingBuiltinRulesPlatformScopeAndDiskFilter verifies that default machine rules only exist
// for Linux hosts and that the built-in disk rule ignores virtual and read-only filesystems.
func TestAlertingBuiltinRulesPlatformScopeAndDiskFilter(t *testing.T) {
	e := newT04Env(t)
	testVault, err := vault.New("MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=", 1)
	if err != nil {
		t.Fatalf("create test vault: %v", err)
	}
	monStore := monitoring.NewPGStore(e.pool, nil)
	monSvc := monitoring.New(e.pool, monStore, testVault, nil)
	notifSvc := notification.New(e.pool, nil)
	alertSvc := alerting.New(e.pool, monStore, notifSvc, testVault, nil)
	engine := alerting.NewEngine(alertSvc, nil)

	e.api.Monitoring = monSvc
	e.api.Notifications = notifSvc
	e.api.Alerting = alertSvc
	e.machines.SetAlertProvisioner(alertSvc.ProvisionTarget)

	ownerAcc := e.request(http.MethodPost, "/api/v1/auth/register", "", authBody("platform-owner@example.test", "correct horse battery", "Platform Owner"))
	expectStatus(t, ownerAcc, http.StatusCreated, "register owner")
	ownerToken := str(ownerAcc.body, "token")

	space := e.request(http.MethodPost, "/api/v1/workspaces", ownerToken, map[string]any{"name": "Platform Lab"})
	expectStatus(t, space, http.StatusCreated, "create workspace")
	ws := str(space.body, "id")

	enroll := func(name, osName, kind string) string {
		if kind == "desktop" {
			const devID = "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
			ct := e.request(http.MethodPost, "/api/v1/workspaces/"+ws+"/machines/local-runtime/connect-tokens", ownerToken, map[string]any{"device_id": devID})
			expectStatus(t, ct, http.StatusCreated, "desktop token "+name)
			res := e.request(http.MethodPost, "/api/v1/machines/enroll", "", map[string]any{
				"token": str(ct.body, "token"), "name": name, "os": osName, "arch": "amd64", "device_id": devID,
			})
			expectStatus(t, res, http.StatusCreated, "enroll desktop "+name)
			return str(res.body, "machine_id")
		}
		ct := e.request(http.MethodPost, "/api/v1/workspaces/"+ws+"/machines/connect-tokens", ownerToken, nil)
		expectStatus(t, ct, http.StatusCreated, "connect token "+name)
		res := e.request(http.MethodPost, "/api/v1/machines/enroll", "", map[string]any{
			"token": str(ct.body, "token"), "name": name, "os": osName, "arch": "amd64",
		})
		expectStatus(t, res, http.StatusCreated, "enroll "+name)
		return str(res.body, "machine_id")
	}

	linuxID := enroll("linux-node", "linux", "user")
	macID := enroll("mac-node", "darwin", "user")
	winID := enroll("win-node", "windows", "user")
	desktopID := enroll("linux-desktop", "linux", "desktop")

	if err := alertSvc.EnsureWorkspaceDefaults(context.Background(), ws); err != nil {
		t.Fatalf("ensure defaults: %v", err)
	}

	listMachineRules := func(machineID string) []map[string]any {
		resp := e.request(http.MethodGet, "/api/v1/workspaces/"+ws+"/alerting/rules?scope_kind=machine&scope_id="+machineID, ownerToken, nil)
		expectStatus(t, resp, http.StatusOK, "list rules "+machineID)
		var rules []map[string]any
		if err := json.Unmarshal(resp.raw, &rules); err != nil {
			t.Fatalf("unmarshal rules: %v", err)
		}
		return rules
	}

	if rules := listMachineRules(linuxID); len(rules) < 4 {
		t.Fatalf("expected built-in rules for the Linux server machine, got %d", len(rules))
	}
	for _, excluded := range []string{macID, winID, desktopID} {
		if rules := listMachineRules(excluded); len(rules) != 0 {
			t.Fatalf("expected no built-in rules for excluded machine %s, got %d", excluded, len(rules))
		}
	}

	// A machine re-imaged with another platform loses its untouched defaults; a tuned rule stays.
	if _, err := e.pool.Exec(context.Background(), `
		UPDATE alert_rules SET threshold = 80, updated_at = now()
		WHERE workspace_id = $1 AND builtin_key = 'machine.mem_high'`, ws); err != nil {
		t.Fatalf("tune built-in rule: %v", err)
	}
	if _, err := e.pool.Exec(context.Background(), `UPDATE machines SET os = 'windows' WHERE id = $1`, linuxID); err != nil {
		t.Fatalf("switch machine platform: %v", err)
	}
	if err := alertSvc.EnsureWorkspaceDefaults(context.Background(), ws); err != nil {
		t.Fatalf("ensure defaults after platform switch: %v", err)
	}
	if rules := listMachineRules(linuxID); len(rules) != 1 || str(rules[0], "builtin_key") != "machine.mem_high" {
		t.Fatalf("expected only the tuned rule to survive the platform switch, got %d rules", len(rules))
	}
	if _, err := e.pool.Exec(context.Background(), `UPDATE machines SET os = 'linux' WHERE id = $1`, linuxID); err != nil {
		t.Fatalf("restore machine platform: %v", err)
	}
	if err := alertSvc.EnsureWorkspaceDefaults(context.Background(), ws); err != nil {
		t.Fatalf("ensure defaults after restoring platform: %v", err)
	}
	if rules := listMachineRules(linuxID); len(rules) != 5 {
		t.Fatalf("expected default rules to return after restoring the platform, got %d", len(rules))
	}

	// Virtual and read-only mounts at 100% do not alert, even when the writable root is fine.
	if _, err := e.pool.Exec(context.Background(), `
		UPDATE alert_rules SET enabled = true, for_seconds = 0 WHERE workspace_id = $1 AND builtin_key = 'machine.disk_high'`, ws); err != nil {
		t.Fatalf("enable and shorten disk rule pending window: %v", err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	if _, err := monStore.Ingest(context.Background(), ws, []monitoring.IngestSample{
		{MetricName: "disk_used_percent", TargetKind: "machine", TargetID: linuxID, Plugin: "disk", Labels: map[string]string{"fstype": "squashfs", "mode": "ro", "path": "/snap/core/1"}, Timestamp: now, Value: 100},
		{MetricName: "disk_used_percent", TargetKind: "machine", TargetID: linuxID, Plugin: "disk", Labels: map[string]string{"fstype": "devfs", "mode": "rw", "path": "/dev"}, Timestamp: now, Value: 100},
		{MetricName: "disk_used_percent", TargetKind: "machine", TargetID: linuxID, Plugin: "disk", Labels: map[string]string{"fstype": "ext4", "mode": "rw", "path": "/"}, Timestamp: now, Value: 70},
	}); err != nil {
		t.Fatalf("ingest disk samples: %v", err)
	}
	evaluateDiskHigh := func(at time.Time) {
		for _, r := range listMachineRules(linuxID) {
			if str(r, "builtin_key") != "machine.disk_high" {
				continue
			}
			rule, err := alertSvc.GetRule(context.Background(), ws, str(r, "id"))
			if err != nil {
				t.Fatalf("get disk rule: %v", err)
			}
			if err := engine.EvaluateRule(context.Background(), rule, at); err != nil {
				t.Fatalf("evaluate disk rule: %v", err)
			}
		}
	}
	evaluateDiskHigh(now)
	active := e.request(http.MethodGet, "/api/v1/workspaces/"+ws+"/alerting/events?status=active&scope_kind=machine&scope_id="+linuxID, ownerToken, nil)
	var activeEvents []map[string]any
	_ = json.Unmarshal(active.raw, &activeEvents)
	if len(activeEvents) != 0 {
		t.Fatalf("expected no disk alert for virtual or read-only mounts, got: %s", active.raw)
	}

	// A writable data partition above the threshold still alerts.
	if _, err := monStore.Ingest(context.Background(), ws, []monitoring.IngestSample{
		{MetricName: "disk_used_percent", TargetKind: "machine", TargetID: linuxID, Plugin: "disk", Labels: map[string]string{"fstype": "ext4", "mode": "rw", "path": "/data"}, Timestamp: now.Add(time.Second), Value: 93},
	}); err != nil {
		t.Fatalf("ingest high data disk: %v", err)
	}
	evaluateDiskHigh(now.Add(2 * time.Second))
	active = e.request(http.MethodGet, "/api/v1/workspaces/"+ws+"/alerting/events?status=active&scope_kind=machine&scope_id="+linuxID, ownerToken, nil)
	activeEvents = nil
	_ = json.Unmarshal(active.raw, &activeEvents)
	if len(activeEvents) != 1 {
		t.Fatalf("expected one disk alert for the full data partition, got: %s", active.raw)
	}
	if labels, _ := activeEvents[0]["labels"].(map[string]any); str(labels, "path") != "/data" {
		t.Fatalf("expected the alert to carry the data partition label, got: %s", active.raw)
	}
}

func TestAlertingBuiltinAppPodsNonOverlapAndDesktopExclusion(t *testing.T) {
	e := newT04Env(t)
	testVault, err := vault.New("MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=", 1)
	if err != nil {
		t.Fatalf("create test vault: %v", err)
	}
	monStore := monitoring.NewPGStore(e.pool, nil)
	monSvc := monitoring.New(e.pool, monStore, testVault, nil)
	notifSvc := notification.New(e.pool, nil)
	alertSvc := alerting.New(e.pool, monStore, notifSvc, testVault, nil)
	engine := alerting.NewEngine(alertSvc, nil)

	e.api.Monitoring = monSvc
	e.api.Notifications = notifSvc
	e.api.Alerting = alertSvc

	ownerAcc := e.request(http.MethodPost, "/api/v1/auth/register", "", authBody("app-alert-owner@example.test", "correct horse battery", "App Owner"))
	expectStatus(t, ownerAcc, http.StatusCreated, "register owner")
	ownerToken := str(ownerAcc.body, "token")
	ownerUser, _ := ownerAcc.body["user"].(map[string]any)
	ownerID := str(ownerUser, "id")

	space := e.request(http.MethodPost, "/api/v1/workspaces", ownerToken, map[string]any{"name": "App Alert Lab"})
	expectStatus(t, space, http.StatusCreated, "create workspace")
	ws := str(space.body, "id")

	// Create an app directly and provision its built-in rules.
	var appID string
	if err := e.pool.QueryRow(context.Background(), `
		INSERT INTO apps (workspace_id, name, owner_id, source, created_by)
		VALUES ($1, 'orders-api', $2, 'image', $2) RETURNING id::text`, ws, ownerID).Scan(&appID); err != nil {
		t.Fatalf("insert app: %v", err)
	}
	if err := alertSvc.EnsureWorkspaceDefaults(context.Background(), ws); err != nil {
		t.Fatalf("ensure defaults: %v", err)
	}

	// Shorten for_seconds on pod rules to evaluate immediately.
	if _, err := e.pool.Exec(context.Background(), `
		UPDATE alert_rules SET for_seconds = 0
		WHERE workspace_id = $1 AND scope_kind = 'app' AND scope_id = $2
		  AND builtin_key IN ('app.pods_unavailable', 'app.pods_degraded')`, ws, appID); err != nil {
		t.Fatalf("shorten app pod for_seconds: %v", err)
	}

	rules, err := alertSvc.ListRules(context.Background(), ws, alerting.RuleFilter{ScopeKind: "app", ScopeID: appID})
	if err != nil {
		t.Fatalf("list app rules: %v", err)
	}
	byKey := map[string]alerting.Rule{}
	for _, r := range rules {
		byKey[r.BuiltinKey] = r
	}
	if byKey["app.cpu_high"].Enabled || byKey["app.mem_high"].Enabled {
		t.Fatalf("expected app.cpu_high and app.mem_high disabled by default")
	}
	if !byKey["app.pods_unavailable"].Enabled || !byKey["app.pods_degraded"].Enabled {
		t.Fatalf("expected app pod availability rules enabled by default")
	}

	now := time.Now().UTC().Truncate(time.Second)
	// When 0 pods are ready, only app.pods_unavailable should fire (not app.pods_degraded).
	if _, err := monStore.Ingest(context.Background(), ws, []monitoring.IngestSample{
		{MetricName: "app_pods_total", TargetKind: "app", TargetID: appID, Plugin: "kubernetes", Labels: map[string]string{"app_name": "orders-api"}, Timestamp: now, Value: 2},
		{MetricName: "app_pods_ready", TargetKind: "app", TargetID: appID, Plugin: "kubernetes", Labels: map[string]string{"app_name": "orders-api"}, Timestamp: now, Value: 0},
	}); err != nil {
		t.Fatalf("ingest zero ready pods: %v", err)
	}
	for _, k := range []string{"app.pods_unavailable", "app.pods_degraded"} {
		if err := engine.EvaluateRule(context.Background(), byKey[k], now); err != nil {
			t.Fatalf("evaluate %s: %v", k, err)
		}
	}
	events, err := alertSvc.ListEvents(context.Background(), ws, alerting.EventFilter{Status: "active", ScopeKind: "app", ScopeID: appID})
	if err != nil {
		t.Fatalf("list active app events: %v", err)
	}
	if len(events) != 1 || events[0].RuleID != byKey["app.pods_unavailable"].ID {
		t.Fatalf("expected only app.pods_unavailable when ready=0, got %+v", events)
	}

	// When 1 of 2 pods is ready, pods_unavailable resolves and only pods_degraded fires.
	t2 := now.Add(30 * time.Second)
	if _, err := monStore.Ingest(context.Background(), ws, []monitoring.IngestSample{
		{MetricName: "app_pods_total", TargetKind: "app", TargetID: appID, Plugin: "kubernetes", Labels: map[string]string{"app_name": "orders-api"}, Timestamp: t2, Value: 2},
		{MetricName: "app_pods_ready", TargetKind: "app", TargetID: appID, Plugin: "kubernetes", Labels: map[string]string{"app_name": "orders-api"}, Timestamp: t2, Value: 1},
	}); err != nil {
		t.Fatalf("ingest degraded pods: %v", err)
	}
	for _, k := range []string{"app.pods_unavailable", "app.pods_degraded"} {
		if err := engine.EvaluateRule(context.Background(), byKey[k], t2); err != nil {
			t.Fatalf("evaluate %s at t2: %v", k, err)
		}
	}
	events, err = alertSvc.ListEvents(context.Background(), ws, alerting.EventFilter{Status: "active", ScopeKind: "app", ScopeID: appID})
	if err != nil {
		t.Fatalf("list active app events at t2: %v", err)
	}
	if len(events) != 1 || events[0].RuleID != byKey["app.pods_degraded"].ID {
		t.Fatalf("expected only app.pods_degraded when ready=1/2, got %+v", events)
	}
}
