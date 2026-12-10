package monitoring

import (
	"context"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/podgents/podgents/server/internal/pgtest"
	"github.com/podgents/podgents/server/internal/store"
)

func openMonitoringTestPool(t *testing.T, schema string) *pgxpool.Pool {
	t.Helper()
	dsn := pgtest.DSN(t, schema)
	ctx := context.Background()
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("parse dsn: %v", err)
	}
	cfg.ConnConfig.RuntimeParams["TimeZone"] = "UTC"
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)
	if _, err := store.New(pool).MigrateUp(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return pool
}

func TestPurgeExpiredMultiTenantRespectsDefaultWorkspaceAndSchema(t *testing.T) {
	pool := openMonitoringTestPool(t, "podgents_mon_purge_mt_it")
	ctx := context.Background()
	st := NewPGStore(pool, nil)
	now := time.Now().UTC().Truncate(time.Minute)

	wsShort := uuid.NewString()
	wsDefault := uuid.NewString()
	for _, ws := range []string{wsShort, wsDefault} {
		if _, err := pool.Exec(ctx, `INSERT INTO workspaces (id, name) VALUES ($1, $2)`, ws, "ws-"+ws[:6]); err != nil {
			t.Fatalf("seed workspace: %v", err)
		}
	}
	// Only wsShort sets 1-day retention; wsDefault has no monitoring_settings row (defaults to 15 days).
	if _, err := pool.Exec(ctx, `INSERT INTO monitoring_settings (workspace_id, retention_days) VALUES ($1, 1)`, wsShort); err != nil {
		t.Fatalf("seed settings: %v", err)
	}

	fiveDaysAgo := now.AddDate(0, 0, -5)
	if err := st.EnsurePartitions(ctx, fiveDaysAgo); err != nil {
		t.Fatalf("ensure partitions: %v", err)
	}
	if _, err := st.Ingest(ctx, wsShort, []IngestSample{{
		Timestamp: fiveDaysAgo, MetricName: "cpu_usage_active", TargetKind: "machine", TargetID: "m-short", Value: 50,
	}}); err != nil {
		t.Fatalf("ingest short: %v", err)
	}
	if _, err := st.Ingest(ctx, wsDefault, []IngestSample{{
		Timestamp: fiveDaysAgo, MetricName: "cpu_usage_active", TargetKind: "machine", TargetID: "m-def", Value: 60,
	}}); err != nil {
		t.Fatalf("ingest default: %v", err)
	}

	if err := st.PurgeExpired(ctx, now); err != nil {
		t.Fatalf("purge expired: %v", err)
	}

	var shortCount, defaultCount int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM metric_samples WHERE workspace_id = $1`, wsShort).Scan(&shortCount); err != nil {
		t.Fatalf("count short: %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM metric_samples WHERE workspace_id = $1`, wsDefault).Scan(&defaultCount); err != nil {
		t.Fatalf("count default: %v", err)
	}
	if shortCount != 0 {
		t.Fatalf("wsShort samples after 1d purge = %d, want 0", shortCount)
	}
	if defaultCount != 1 {
		t.Fatalf("wsDefault samples must survive 15d default retention, got %d", defaultCount)
	}
}

func TestAuthorizeMachineSamplesBlocksSpoofingAndNormalizesRemoteProbe(t *testing.T) {
	pool := openMonitoringTestPool(t, "podgents_mon_authz_it")
	ctx := context.Background()
	svc := New(pool, NewPGStore(pool, nil), nil, nil)

	wsID := uuid.NewString()
	userID := uuid.NewString()
	m1 := uuid.NewString()
	m2 := uuid.NewString()
	if _, err := pool.Exec(ctx, `INSERT INTO workspaces (id, name) VALUES ($1, 'ws')`, wsID); err != nil {
		t.Fatalf("seed ws: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO users (id, email, display_name) VALUES ($1, 'u@example.test', 'U')`, userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	for _, m := range []struct{ id, name string }{{m1, "m1"}, {m2, "m2"}} {
		if _, err := pool.Exec(ctx, `
			INSERT INTO machines (id, workspace_id, name, os, arch, daemon_state, last_seen_at)
			VALUES ($1, $2, $3, 'linux', 'amd64', 'online', now())`, m.id, wsID, m.name); err != nil {
			t.Fatalf("seed machine %s: %v", m.name, err)
		}
	}

	enabled := true
	cfg, err := svc.CreateConfig(ctx, wsID, "user", userID, ConfigInput{
		Name:            "API Probe",
		ScopeKind:       "workspace",
		Plugin:          "http_response",
		Mode:            "form",
		Enabled:         &enabled,
		IntervalSeconds: 30,
		FormValues:      map[string]any{"targets": []string{"https://example.com"}},
	}, RequestMeta{})
	if err != nil {
		t.Fatalf("create remote probe config: %v", err)
	}

	// Determine which machine is the assigned executor for this workspace probe.
	executorID := m1
	otherID := m2
	bundle1, err := svc.EffectiveMachineCollector(ctx, wsID, m1, nil)
	if err != nil {
		t.Fatalf("effective collector: %v", err)
	}
	if len(bundle1.Plugins) == 0 {
		executorID = m2
		otherID = m1
	}

	now := time.Now().UTC()
	// Spoofed samples must be rejected with ErrForbidden.
	spoofCases := []struct {
		name   string
		sample IngestSample
	}{
		{"other_machine", IngestSample{Timestamp: now, MetricName: "cpu_usage_active", TargetKind: "machine", TargetID: otherID, Plugin: "cpu", Value: 99}},
		{"system_kind", IngestSample{Timestamp: now, MetricName: "podgents_api_up", TargetKind: "system", TargetID: wsID, Value: 0}},
		{"environment_kind", IngestSample{Timestamp: now, MetricName: "env_cpu", TargetKind: "environment", TargetID: uuid.NewString(), Value: 1}},
		{"unassigned_cluster", IngestSample{Timestamp: now, MetricName: "cluster_cpu_millicores", TargetKind: "cluster", TargetID: uuid.NewString(), Value: 10}},
	}
	for _, tc := range spoofCases {
		if _, err := svc.AuthorizeMachineSamples(ctx, wsID, executorID, []IngestSample{tc.sample}); err == nil {
			t.Fatalf("spoof case %q should have been rejected", tc.name)
		}
	}

	// Non-executor machine must not be allowed to push the workspace remote probe.
	probeSample := IngestSample{
		Timestamp: now, MetricName: "http_response_response_time", TargetKind: "machine", TargetID: executorID,
		Plugin: "http_response", Value: 0.12,
		Labels: map[string]string{
			"podgents_config_id": cfg.ID,
			"machine_id":         executorID,
			"podgents_host_id":   executorID,
			"agent_hostname":     "node-a",
			"target":             "https://example.com",
		},
	}
	if _, err := svc.AuthorizeMachineSamples(ctx, wsID, otherID, []IngestSample{probeSample}); err == nil {
		t.Fatal("non-executor machine should not be allowed to push remote probe config")
	}

	// Authorized batch: own machine + assigned remote probe normalized to custom/config_id without executor labels.
	accepted, err := svc.AuthorizeMachineSamples(ctx, wsID, executorID, []IngestSample{
		{Timestamp: now, MetricName: "cpu_usage_active", TargetKind: "machine", TargetID: executorID, Plugin: "cpu", Value: 22},
		probeSample,
	})
	if err != nil {
		t.Fatalf("authorize valid samples: %v", err)
	}
	if len(accepted) != 2 {
		t.Fatalf("accepted = %d, want 2", len(accepted))
	}
	probe := accepted[1]
	if probe.TargetKind != "custom" || probe.TargetID != cfg.ID {
		t.Fatalf("normalized probe target = %s/%s, want custom/%s", probe.TargetKind, probe.TargetID, cfg.ID)
	}
	for _, forbidden := range []string{"machine_id", "podgents_host_id", "agent_hostname"} {
		if _, ok := probe.Labels[forbidden]; ok {
			t.Fatalf("executor label %q should be stripped from remote probe, got %+v", forbidden, probe.Labels)
		}
	}
}

func TestQueryRangeWindowLastSeenAndLimitAndUTF8AndRename(t *testing.T) {
	pool := openMonitoringTestPool(t, "podgents_mon_query_it")
	ctx := context.Background()
	st := NewPGStore(pool, nil)
	now := time.Now().UTC().Truncate(time.Minute)
	wsID := uuid.NewString()
	if _, err := pool.Exec(ctx, `INSERT INTO workspaces (id, name) VALUES ($1, 'ws')`, wsID); err != nil {
		t.Fatalf("seed ws: %v", err)
	}
	if err := st.EnsurePartitions(ctx, now.Add(-48*time.Hour)); err != nil {
		t.Fatalf("ensure partitions: %v", err)
	}

	// Insert 105 stale series outside the queried window, plus 1 active app series renamed mid-window.
	stale := make([]IngestSample, 0, 105)
	for i := 0; i < 105; i++ {
		stale = append(stale, IngestSample{
			Timestamp:  now.Add(-24 * time.Hour),
			MetricName: "app_cpu_millicores",
			TargetKind: "app",
			TargetID:   uuid.NewString(),
			Labels:     map[string]string{"idx": uuid.NewString()},
			Value:      float64(i),
		})
	}
	if _, err := st.Ingest(ctx, wsID, stale); err != nil {
		t.Fatalf("ingest stale: %v", err)
	}

	appID := uuid.NewString()
	if _, err := st.Ingest(ctx, wsID, []IngestSample{
		{
			Timestamp: now.Add(-5 * time.Minute), MetricName: "app_cpu_millicores", TargetKind: "app", TargetID: appID,
			Labels: map[string]string{"app_name": "old-name", "note": strings.Repeat("中文标签", 80)}, Value: 100,
		},
		{
			Timestamp: now.Add(-1 * time.Minute), MetricName: "app_cpu_millicores", TargetKind: "app", TargetID: appID,
			Labels: map[string]string{"app_name": "new-name", "note": strings.Repeat("中文标签", 80)}, Value: 200,
		},
	}); err != nil {
		t.Fatalf("ingest active: %v", err)
	}

	res, err := st.QueryRange(ctx, QueryRequest{
		WorkspaceID: wsID,
		MetricName:  "app_cpu_millicores",
		TargetKind:  "app",
		From:        now.Add(-15 * time.Minute),
		To:          now,
		StepSeconds: 60,
		Aggregation: "avg",
	})
	if err != nil {
		t.Fatalf("query range: %v", err)
	}
	if len(res.Series) != 1 {
		t.Fatalf("series count = %d, want 1 (stale excluded & rename merged)", len(res.Series))
	}
	if !utf8.ValidString(res.Series[0].Labels["note"]) {
		t.Fatalf("label must remain valid UTF-8 after truncation")
	}
	if res.Series[0].Labels["app_name"] != "new-name" {
		t.Fatalf("expected refreshed display label app_name=new-name, got %q", res.Series[0].Labels["app_name"])
	}
}

func TestOverviewExcludesDeletedAppsAndPreservesAppTotals(t *testing.T) {
	pool := openMonitoringTestPool(t, "podgents_mon_overview_it")
	ctx := context.Background()
	svc := New(pool, NewPGStore(pool, nil), nil, nil)
	now := time.Now().UTC().Truncate(time.Minute)

	wsID := uuid.NewString()
	userID := uuid.NewString()
	activeApp := uuid.NewString()
	deletedApp := uuid.NewString()
	if _, err := pool.Exec(ctx, `INSERT INTO workspaces (id, name) VALUES ($1, 'ws')`, wsID); err != nil {
		t.Fatalf("seed ws: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO users (id, email, display_name) VALUES ($1, 'u@example.test', 'U')`, userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO apps (id, workspace_id, name, owner_id, source, created_by) VALUES ($1, $2, 'checkout', $3, 'git', $3)`, activeApp, wsID, userID); err != nil {
		t.Fatalf("seed active app: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO apps (id, workspace_id, name, owner_id, source, created_by, deleted_at) VALUES ($1, $2, 'old-app', $3, 'git', $3, now())`, deletedApp, wsID, userID); err != nil {
		t.Fatalf("seed deleted app: %v", err)
	}
	if err := svc.Store().EnsurePartitions(ctx, now); err != nil {
		t.Fatalf("ensure partitions: %v", err)
	}
	if _, err := svc.Store().Ingest(ctx, wsID, []IngestSample{
		{Timestamp: now, MetricName: "app_cpu_millicores", TargetKind: "app", TargetID: activeApp, Value: 450},
		{Timestamp: now, MetricName: "container_cpu_millicores", TargetKind: "container", TargetID: activeApp, Labels: map[string]string{"pod": "p1"}, Value: 15},
		{Timestamp: now, MetricName: "app_cpu_millicores", TargetKind: "app", TargetID: deletedApp, Value: 900},
	}); err != nil {
		t.Fatalf("ingest: %v", err)
	}

	ov, err := svc.Overview(ctx, wsID)
	if err != nil {
		t.Fatalf("overview: %v", err)
	}
	if ov.ActiveApps != 1 {
		t.Fatalf("active_apps = %d, want 1", ov.ActiveApps)
	}
	if len(ov.Targets) != 1 || ov.Targets[0].TargetID != activeApp {
		t.Fatalf("unexpected targets: %+v", ov.Targets)
	}
	if ov.Targets[0].CPUMillicores == nil || *ov.Targets[0].CPUMillicores != 450 {
		t.Fatalf("app cpu = %v, want 450 (must not be overwritten by container sample)", ov.Targets[0].CPUMillicores)
	}
}

func TestHydrateRestartStateResetsMemoryOnReelection(t *testing.T) {
	pool := openMonitoringTestPool(t, "podgents_mon_restarts_hydrate_it")
	ctx := context.Background()
	st := NewPGStore(pool, nil)
	svc := New(pool, st, nil, nil)
	collector := NewCollector(pool, svc, nil, nil)
	now := time.Now().UTC().Truncate(time.Minute)

	wsID := uuid.NewString()
	clusterID := uuid.NewString()
	appID := uuid.NewString()
	if _, err := pool.Exec(ctx, `INSERT INTO workspaces (id, name) VALUES ($1, 'ws')`, wsID); err != nil {
		t.Fatalf("seed ws: %v", err)
	}
	if err := st.EnsurePartitions(ctx, now); err != nil {
		t.Fatalf("ensure partitions: %v", err)
	}
	labels := map[string]string{
		"cluster_id": clusterID,
		"namespace":  "prod",
		"pod":        "api-0",
		"container":  "server",
	}
	if _, err := st.Ingest(ctx, wsID, []IngestSample{
		{Timestamp: now.Add(-5 * time.Minute), MetricName: "container_restarts", TargetKind: "app", TargetID: appID, Labels: labels, Value: 1},
		{Timestamp: now.Add(-2 * time.Minute), MetricName: "container_restarts", TargetKind: "app", TargetID: appID, Labels: labels, Value: 3},
	}); err != nil {
		t.Fatalf("ingest restarts: %v", err)
	}

	targetKey := wsID + "/" + clusterID + "/prod/" + appID
	ckey := targetKey + "/api-0/server"

	// Hydrate twice without manual map cleanup to simulate leader re-election in the same process.
	collector.hydrateRestartState(ctx, now)
	collector.hydrateRestartState(ctx, now)

	total := 0
	for _, ev := range collector.appRestartEvents[targetKey] {
		total += ev.delta
	}
	if total != 2 {
		t.Fatalf("hydrated restart delta total = %d, want 2 (events=%+v)", total, collector.appRestartEvents[targetKey])
	}
	if got := collector.containerRestarts[ckey]; got != 3 {
		t.Fatalf("hydrated baseline = %d, want 3", got)
	}

	// Subsequent steady-state sample with no new restarts must still report 2, not doubled.
	if got := collector.recordAppRestarts15m(targetKey, targetKey+"/", map[string]int{ckey: 3}, now); got != 2 {
		t.Fatalf("recordAppRestarts15m = %d, want 2", got)
	}
}
