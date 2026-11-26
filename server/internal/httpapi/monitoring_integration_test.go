package httpapi_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/podgents/podgents/server/internal/monitoring"
	"github.com/podgents/podgents/server/internal/vault"
)

func TestMonitoringEndToEndIngestConfigAndQuery(t *testing.T) {
	e := newT04Env(t)
	testVault, err := vault.New("MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=", 1)
	if err != nil {
		t.Fatalf("create test vault: %v", err)
	}
	monSvc := monitoring.New(e.pool, monitoring.NewPGStore(e.pool, nil), testVault, nil)
	e.api.Monitoring = monSvc
	e.machines.SetCollectorResolver(monSvc.EffectiveMachineCollector)

	account := e.request(http.MethodPost, "/api/v1/auth/register", "", authBody("mon-owner@example.test", "correct horse battery", "Monitor Owner"))
	expectStatus(t, account, http.StatusCreated, "register")
	token := str(account.body, "token")
	userObj, _ := account.body["user"].(map[string]any)
	userID := str(userObj, "id")
	space := e.request(http.MethodPost, "/api/v1/workspaces", token, map[string]any{"name": "Monitoring Lab"})
	expectStatus(t, space, http.StatusCreated, "workspace")
	ws := str(space.body, "id")

	// Enroll two machines so we can test both single-machine and multi-machine dispatch rules.
	connect := e.request(http.MethodPost, "/api/v1/workspaces/"+ws+"/machines/connect-tokens", token, nil)
	expectStatus(t, connect, http.StatusCreated, "connect token")
	enrolled := e.request(http.MethodPost, "/api/v1/machines/enroll", "", map[string]any{"token": str(connect.body, "token"), "name": "node-1", "os": "linux", "arch": "amd64"})
	expectStatus(t, enrolled, http.StatusCreated, "enroll node-1")
	machineToken := str(enrolled.body, "machine_token")
	machineID := str(enrolled.body, "machine_id")

	connect2 := e.request(http.MethodPost, "/api/v1/workspaces/"+ws+"/machines/connect-tokens", token, nil)
	expectStatus(t, connect2, http.StatusCreated, "connect token 2")
	enrolled2 := e.request(http.MethodPost, "/api/v1/machines/enroll", "", map[string]any{"token": str(connect2.body, "token"), "name": "node-2", "os": "linux", "arch": "amd64"})
	expectStatus(t, enrolled2, http.StatusCreated, "enroll node-2")
	machine2Token := str(enrolled2.body, "machine_token")

	// Bring both machines online.
	for _, mt := range []string{machineToken, machine2Token} {
		hb := e.request(http.MethodPost, "/api/v1/machines/heartbeat", mt, map[string]any{
			"daemon_state":     "online",
			"collector_status": map[string]any{"revision": 0, "state": "idle"},
		})
		expectStatus(t, hb, http.StatusOK, "initial heartbeat")
	}

	// 1. Plugin catalog lists Categraf plugins.
	plugins := e.request(http.MethodGet, "/api/v1/workspaces/"+ws+"/monitoring/plugins", token, nil)
	expectStatus(t, plugins, http.StatusOK, "plugins")
	if plugins.body["engine"] != "categraf" {
		t.Fatalf("engine = %v, want categraf", plugins.body["engine"])
	}

	// 2. Create a schema-driven form config with a secret password and verify encryption at rest + API masking.
	redisCreated := e.request(http.MethodPost, "/api/v1/workspaces/"+ws+"/monitoring/configs", token, map[string]any{
		"name":             "Redis Cache",
		"scope_kind":       "machine",
		"scope_id":         machineID,
		"plugin":           "redis",
		"mode":             "form",
		"interval_seconds": 15,
		"form_values": map[string]any{
			"address":  "127.0.0.1:6379",
			"password": "super-secret-redis-pass",
		},
	})
	expectStatus(t, redisCreated, http.StatusCreated, "create redis config")
	redisCfgID := str(redisCreated.body, "id")
	if redisCreated.body["has_secrets"] != true {
		t.Fatalf("expected has_secrets=true, got: %s", redisCreated.raw)
	}
	if strings.Contains(string(redisCreated.raw), "super-secret-redis-pass") {
		t.Fatalf("plaintext secret leaked in create response: %s", redisCreated.raw)
	}
	var dbRawTOML, dbFormJSON string
	var dbHasSecrets bool
	var dbCipherLen int
	if err := e.pool.QueryRow(context.Background(), `
		SELECT raw_toml, form_values::text, has_secrets, coalesce(octet_length(secret_ciphertext), 0)
		FROM monitoring_configs WHERE id = $1`, redisCfgID).Scan(&dbRawTOML, &dbFormJSON, &dbHasSecrets, &dbCipherLen); err != nil {
		t.Fatalf("query db config: %v", err)
	}
	if !dbHasSecrets || dbCipherLen == 0 {
		t.Fatalf("expected encrypted secret_ciphertext in db: has_secrets=%v cipher_len=%d", dbHasSecrets, dbCipherLen)
	}
	if strings.Contains(dbRawTOML, "super-secret-redis-pass") || strings.Contains(dbFormJSON, "super-secret-redis-pass") {
		t.Fatalf("plaintext secret persisted in db columns: raw_toml=%q form=%q", dbRawTOML, dbFormJSON)
	}

	// GET config also masks secret.
	redisGet := e.request(http.MethodGet, "/api/v1/workspaces/"+ws+"/monitoring/configs/"+redisCfgID, token, nil)
	expectStatus(t, redisGet, http.StatusOK, "get redis config")
	if strings.Contains(string(redisGet.raw), "super-secret-redis-pass") {
		t.Fatalf("plaintext secret leaked in GET response: %s", redisGet.raw)
	}

	// Updating interval while keeping masked password preserves the encrypted secret for daemon dispatch.
	redisUpdated := e.request(http.MethodPut, "/api/v1/workspaces/"+ws+"/monitoring/configs/"+redisCfgID, token, map[string]any{
		"name":             "Redis Cache",
		"scope_kind":       "machine",
		"scope_id":         machineID,
		"plugin":           "redis",
		"mode":             "form",
		"interval_seconds": 30,
		"form_values": map[string]any{
			"address":  "127.0.0.1:6379",
			"password": monitoring.SecretMask,
		},
	})
	expectStatus(t, redisUpdated, http.StatusOK, "update redis config")
	if strings.Contains(string(redisUpdated.raw), "super-secret-redis-pass") {
		t.Fatalf("plaintext secret leaked in update response: %s", redisUpdated.raw)
	}

	// Raw TOML config with secret: editing non-secret lines while keeping masked line restores the original secret;
	// submitting an unresolved mask placeholder on create is rejected with 400.
	badMaskCreate := e.request(http.MethodPost, "/api/v1/workspaces/"+ws+"/monitoring/configs", token, map[string]any{
		"name":             "Bad Mask Config",
		"scope_kind":       "machine",
		"scope_id":         machineID,
		"plugin":           "redis",
		"mode":             "raw",
		"interval_seconds": 15,
		"raw_toml":         "interval = 15\n[[instances]]\naddress = \"127.0.0.1:6379\"\npassword = \"" + monitoring.SecretMask + "\"\n",
	})
	expectStatus(t, badMaskCreate, http.StatusBadRequest, "reject unresolved mask on create")

	rawSecretCreated := e.request(http.MethodPost, "/api/v1/workspaces/"+ws+"/monitoring/configs", token, map[string]any{
		"name":             "Raw Redis Secret",
		"scope_kind":       "machine",
		"scope_id":         machineID,
		"plugin":           "redis",
		"mode":             "raw",
		"interval_seconds": 15,
		"raw_toml":         "interval = 15\n[[instances]]\naddress = \"127.0.0.1:6379\"\npassword = \"raw-secret-999\"\n",
	})
	expectStatus(t, rawSecretCreated, http.StatusCreated, "create raw secret config")
	rawSecretID := str(rawSecretCreated.body, "id")
	maskedRawTOML := str(rawSecretCreated.body, "raw_toml")
	if strings.Contains(maskedRawTOML, "raw-secret-999") || !strings.Contains(maskedRawTOML, monitoring.SecretMask) {
		t.Fatalf("expected masked raw_toml, got: %s", maskedRawTOML)
	}
	editedRawTOML := strings.Replace(maskedRawTOML, "interval = 15", "interval = 45", 1)
	rawSecretUpdated := e.request(http.MethodPut, "/api/v1/workspaces/"+ws+"/monitoring/configs/"+rawSecretID, token, map[string]any{
		"name":             "Raw Redis Secret",
		"scope_kind":       "machine",
		"scope_id":         machineID,
		"plugin":           "redis",
		"mode":             "raw",
		"interval_seconds": 45,
		"raw_toml":         editedRawTOML,
	})
	expectStatus(t, rawSecretUpdated, http.StatusOK, "update raw secret config editing non-secret line")

	// 3. Create workspace-scoped remote probe (dispatches to 1 machine) and workspace-scoped host plugin (dispatches to both).
	promCreated := e.request(http.MethodPost, "/api/v1/workspaces/"+ws+"/monitoring/configs", token, map[string]any{
		"name":             "Prometheus App Metrics",
		"scope_kind":       "workspace",
		"plugin":           "prometheus",
		"mode":             "form",
		"interval_seconds": 15,
		"form_values": map[string]any{
			"urls": []string{"http://127.0.0.1:9090/metrics"},
		},
	})
	expectStatus(t, promCreated, http.StatusCreated, "create prometheus config")
	promCfgID := str(promCreated.body, "id")

	procCreated := e.request(http.MethodPost, "/api/v1/workspaces/"+ws+"/monitoring/configs", token, map[string]any{
		"name":             "Process Counts",
		"scope_kind":       "workspace",
		"plugin":           "processes",
		"mode":             "raw",
		"interval_seconds": 20,
		"raw_toml":         "interval = 20\n",
	})
	expectStatus(t, procCreated, http.StatusCreated, "create workspace host plugin")
	procCfgID := str(procCreated.body, "id")

	// 4. Create a cluster with node-1 as its only registered node, and a cluster-scoped probe config.
	clusterID := uuid.NewString()
	if _, err := e.pool.Exec(context.Background(), `
		INSERT INTO clusters (id, workspace_id, name, origin, state, created_by)
		VALUES ($1, $2, 'prod-k8s', 'created', 'ready', $3)`, clusterID, ws, userID); err != nil {
		t.Fatalf("insert test cluster: %v", err)
	}
	if _, err := e.pool.Exec(context.Background(), `
		INSERT INTO cluster_nodes (workspace_id, cluster_id, machine_id, name, role, state, ready, updated_at)
		VALUES ($1, $2, $3, 'node-1', 'control_plane', 'ready', true, now())`, ws, clusterID, machineID); err != nil {
		t.Fatalf("insert test cluster_node: %v", err)
	}
	clusterCreated := e.request(http.MethodPost, "/api/v1/workspaces/"+ws+"/monitoring/configs", token, map[string]any{
		"name":             "Cluster Health Probe",
		"scope_kind":       "cluster",
		"scope_id":         clusterID,
		"plugin":           "http_response",
		"mode":             "raw",
		"interval_seconds": 20,
		"raw_toml":         "interval = 20\n[[instances]]\ntargets = [\"https://example.com/healthz\"]\n",
	})
	expectStatus(t, clusterCreated, http.StatusCreated, "create cluster config")
	clusterCfgID := str(clusterCreated.body, "id")

	// 5. Verify daemon heartbeat dispatch for both machines:
	//    - node-1 gets decrypted redis secret (with interval=30), cluster probe, and workspace host plugin.
	//    - node-2 does NOT get node-1's machine config or cluster probe, and DOES get workspace host plugin.
	//    - Exactly ONE of node-1 / node-2 receives the workspace-scoped prometheus remote probe.
	heartbeatPlugins := func(mToken string) map[string]map[string]any {
		hb := e.request(http.MethodPost, "/api/v1/machines/heartbeat", mToken, map[string]any{
			"daemon_state":     "online",
			"collector_status": map[string]any{"revision": 0, "state": "idle"},
		})
		expectStatus(t, hb, http.StatusOK, "heartbeat")
		coll, _ := hb.body["collector"].(map[string]any)
		if coll["engine"] != "categraf" {
			t.Fatalf("expected categraf engine, got: %s", hb.raw)
		}
		list, _ := coll["plugins"].([]any)
		byID := map[string]map[string]any{}
		for _, raw := range list {
			item, _ := raw.(map[string]any)
			byID[str(item, "id")] = item
		}
		return byID
	}

	m1Plugins := heartbeatPlugins(machineToken)
	m2Plugins := heartbeatPlugins(machine2Token)

	redisDispatched, ok := m1Plugins[redisCfgID]
	if !ok {
		t.Fatalf("node-1 missing machine-scoped redis config: %v", m1Plugins)
	}
	redisTOML := str(redisDispatched, "toml")
	if !strings.Contains(redisTOML, "super-secret-redis-pass") || !strings.Contains(redisTOML, "interval = 30") {
		t.Fatalf("expected decrypted secret and updated interval in daemon TOML, got:\n%s", redisTOML)
	}
	rawSecretDispatched, ok := m1Plugins[rawSecretID]
	if !ok {
		t.Fatalf("node-1 missing raw secret config")
	}
	rawSecretTOML := str(rawSecretDispatched, "toml")
	if !strings.Contains(rawSecretTOML, "raw-secret-999") || !strings.Contains(rawSecretTOML, "interval = 45") || strings.Contains(rawSecretTOML, monitoring.SecretMask) {
		t.Fatalf("expected restored raw secret and updated interval in daemon TOML, got:\n%s", rawSecretTOML)
	}

	// Without vault configured, secret-bearing configs are skipped rather than dispatched with masked placeholders.
	noVaultSvc := monitoring.New(e.pool, monitoring.NewPGStore(e.pool, nil), nil, nil)
	noVaultEff, err := noVaultSvc.EffectiveMachineCollector(context.Background(), ws, machineID, nil)
	if err != nil {
		t.Fatalf("EffectiveMachineCollector without vault: %v", err)
	}
	for _, p := range noVaultEff.Plugins {
		if p.ID == redisCfgID || p.ID == rawSecretID || strings.Contains(p.TOML, monitoring.SecretMask) {
			t.Fatalf("secret-bearing config %s should be skipped when vault is unavailable: %+v", p.ID, p)
		}
	}
	if _, leaked := m2Plugins[redisCfgID]; leaked {
		t.Fatalf("node-2 unexpectedly received node-1's machine config")
	}
	if _, ok := m1Plugins[clusterCfgID]; !ok {
		t.Fatalf("node-1 missing cluster config for its cluster")
	}
	if _, leaked := m2Plugins[clusterCfgID]; leaked {
		t.Fatalf("node-2 unexpectedly received cluster config for a cluster it does not belong to")
	}
	if _, ok1 := m1Plugins[procCfgID]; !ok1 {
		t.Fatalf("node-1 missing workspace host plugin")
	}
	if _, ok2 := m2Plugins[procCfgID]; !ok2 {
		t.Fatalf("node-2 missing workspace host plugin")
	}
	promCount := 0
	if _, ok := m1Plugins[promCfgID]; ok {
		promCount++
	}
	if _, ok := m2Plugins[promCfgID]; ok {
		promCount++
	}
	if promCount != 1 {
		t.Fatalf("workspace remote probe dispatched to %d machines, want exactly 1", promCount)
	}

	// 6. Enforce per-workspace retention_days=1 and reject future-dated samples (>10m skew).
	settingsUpd := e.request(http.MethodPut, "/api/v1/workspaces/"+ws+"/monitoring/settings", token, map[string]any{
		"retention_days":           1,
		"default_interval_seconds": 15,
	})
	expectStatus(t, settingsUpd, http.StatusOK, "update monitoring settings")

	now := time.Now().UTC().Truncate(time.Second)
	var gzBuf bytes.Buffer
	gz := gzip.NewWriter(&gzBuf)
	_ = json.NewEncoder(gz).Encode(map[string]any{
		"samples": []map[string]any{
			{"metric_name": "cpu_usage_active", "plugin": "cpu", "labels": map[string]string{"cpu": "cpu-total"}, "ts": now.Add(-72 * time.Hour), "value": 99.9},
			{"metric_name": "cpu_usage_active", "plugin": "cpu", "labels": map[string]string{"cpu": "cpu-total"}, "ts": now.Add(-30 * time.Second), "value": 24.5},
			{"metric_name": "cpu_usage_active", "plugin": "cpu", "labels": map[string]string{"cpu": "cpu-total"}, "ts": now, "value": 31.2},
			{"metric_name": "cpu_usage_active", "plugin": "cpu", "labels": map[string]string{"cpu": "cpu-total"}, "ts": now.Add(2 * time.Hour), "value": 88.8},
			{"metric_name": "mem_used_percent", "plugin": "mem", "labels": map[string]string{"podgents_target_kind": "machine", "podgents_target_id": machineID, "podgents_plugin": "mem"}, "ts": now, "value": 58.0},
		},
	})
	_ = gz.Close()

	req, _ := http.NewRequest(http.MethodPost, e.server.URL+"/api/v1/machines/metrics/write", &gzBuf)
	req.Header.Set("Authorization", "Bearer "+machineToken)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Content-Encoding", "gzip")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("metrics write failed: %v", err)
	}
	var writeResp map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&writeResp)
	resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("metrics write status = %d, want 202", resp.StatusCode)
	}
	if writeResp["accepted"] != float64(4) {
		t.Fatalf("accepted = %v, want 4 (future sample must be rejected)", writeResp["accepted"])
	}

	// 7. Query range requesting 5 days back is clamped to workspace retention_days=1 (excludes the 72h-old point),
	//    and multi-target + label filters plus label discovery work cleanly.
	from5d := now.Add(-5 * 24 * time.Hour).Format(time.RFC3339)
	toNow := now.Add(time.Minute).Format(time.RFC3339)
	qr := e.request(http.MethodGet, "/api/v1/workspaces/"+ws+"/monitoring/query?metric=cpu_usage_active&target_ids="+machineID+",other-id&label=cpu%3Dcpu-total&from="+from5d+"&to="+toNow+"&step=15", token, nil)
	expectStatus(t, qr, http.StatusOK, "query range")
	seriesList, _ := qr.body["series"].([]any)
	if len(seriesList) != 1 {
		t.Fatalf("expected 1 series, got: %s", qr.raw)
	}
	series0, _ := seriesList[0].(map[string]any)
	pts, _ := series0["points"].([]any)
	for _, rawPt := range pts {
		pt, _ := rawPt.(map[string]any)
		if v, _ := pt["value"].(float64); v > 90 {
			t.Fatalf("retention_days=1 did not clamp 72h-old point: %s", qr.raw)
		}
	}

	qrMiss := e.request(http.MethodGet, "/api/v1/workspaces/"+ws+"/monitoring/query?metric=cpu_usage_active&label=cpu%3Dcpu0&from="+from5d+"&to="+toNow, token, nil)
	expectStatus(t, qrMiss, http.StatusOK, "query range label miss")
	if missSeries, _ := qrMiss.body["series"].([]any); len(missSeries) != 0 {
		t.Fatalf("expected 0 series for unmatched label filter, got: %s", qrMiss.raw)
	}

	qrClusterHost := e.request(http.MethodGet, "/api/v1/workspaces/"+ws+"/monitoring/query?metric=cpu_usage_active&target_kind=machine&cluster_ids="+clusterID+"&from="+from5d+"&to="+toNow, token, nil)
	expectStatus(t, qrClusterHost, http.StatusOK, "query range cluster expands to member machines")
	if clusterHostSeries, _ := qrClusterHost.body["series"].([]any); len(clusterHostSeries) != 1 {
		t.Fatalf("expected 1 machine series belonging to cluster, got: %s", qrClusterHost.raw)
	}

	qrClusterMiss := e.request(http.MethodGet, "/api/v1/workspaces/"+ws+"/monitoring/query?metric=cpu_usage_active&target_kind=machine&cluster_ids="+uuid.NewString()+"&from="+from5d+"&to="+toNow, token, nil)
	expectStatus(t, qrClusterMiss, http.StatusOK, "query range unmatched cluster returns empty machine series")
	if missClusterSeries, _ := qrClusterMiss.body["series"].([]any); len(missClusterSeries) != 0 {
		t.Fatalf("expected 0 machine series for unmatched cluster, got: %s", qrClusterMiss.raw)
	}

	labelsResp := e.request(http.MethodGet, "/api/v1/workspaces/"+ws+"/monitoring/labels", token, nil)
	expectStatus(t, labelsResp, http.StatusOK, "list monitoring labels")
	if !strings.Contains(string(labelsResp.raw), "cpu-total") {
		t.Fatalf("expected cpu-total in monitoring labels response: %s", labelsResp.raw)
	}
	if strings.Contains(string(labelsResp.raw), "podgents_") {
		t.Fatalf("internal podgents_ labels leaked in monitoring labels response: %s", labelsResp.raw)
	}

	overview := e.request(http.MethodGet, "/api/v1/workspaces/"+ws+"/monitoring/overview", token, nil)
	expectStatus(t, overview, http.StatusOK, "overview")
	if overview.body["total_configs"] != float64(5) || overview.body["total_series"] != float64(2) {
		t.Fatalf("unexpected overview: %s", overview.raw)
	}

	// 8. Delete config works cleanly.
	del := e.request(http.MethodDelete, "/api/v1/workspaces/"+ws+"/monitoring/configs/"+promCfgID, token, nil)
	expectStatus(t, del, http.StatusNoContent, "delete config")

	// 9. Dashboards CRUD and default-dashboard exclusivity.
	dash1 := e.request(http.MethodPost, "/api/v1/workspaces/"+ws+"/monitoring/dashboards", token, map[string]any{
		"name":            "Host Telemetry",
		"time_range":      "6h",
		"refresh_seconds": 30,
		"is_default":      true,
		"filters": map[string]any{
			"machine_ids": []string{machineID},
			"labels":      map[string][]string{"cpu": {"cpu-total"}},
		},
		"panels": []map[string]any{
			{"id": "p1", "title": "CPU", "viz": "area", "metric": "cpu_usage_active", "target_kind": "machine", "target_ids": []string{machineID}, "col_span": 6, "row_span": 2},
			{"id": "p2", "title": "Memory", "viz": "gauge", "metric": "mem_used_percent", "col_span": 6, "row_span": 2},
		},
	})
	expectStatus(t, dash1, http.StatusCreated, "create dashboard 1")
	dash1ID := str(dash1.body, "id")
	if !strings.Contains(string(dash1.raw), machineID) || !strings.Contains(string(dash1.raw), "cpu-total") {
		t.Fatalf("expected persisted dashboard filters in create response: %s", dash1.raw)
	}

	dash2 := e.request(http.MethodPost, "/api/v1/workspaces/"+ws+"/monitoring/dashboards", token, map[string]any{
		"name":       "Cluster Ops",
		"is_default": true,
		"panels": []map[string]any{
			{"id": "p3", "title": "Cluster CPU", "viz": "line", "metric": "cluster_cpu_millicores", "col_span": 12, "row_span": 2},
		},
	})
	expectStatus(t, dash2, http.StatusCreated, "create dashboard 2")
	dash2ID := str(dash2.body, "id")

	dash1Get := e.request(http.MethodGet, "/api/v1/workspaces/"+ws+"/monitoring/dashboards/"+dash1ID, token, nil)
	expectStatus(t, dash1Get, http.StatusOK, "get dashboard 1")
	if dash1Get.body["is_default"] != false {
		t.Fatalf("expected dash1 is_default=false after dash2 set default, got: %s", dash1Get.raw)
	}

	dash2Upd := e.request(http.MethodPut, "/api/v1/workspaces/"+ws+"/monitoring/dashboards/"+dash2ID, token, map[string]any{
		"name":       "Cluster Ops v2",
		"time_range": "24h",
		"is_default": true,
		"panels": []map[string]any{
			{"id": "p3", "title": "Cluster CPU", "viz": "bar", "metric": "cluster_cpu_millicores", "col_span": 12, "row_span": 2},
		},
	})
	expectStatus(t, dash2Upd, http.StatusOK, "update dashboard 2")

	dashDel := e.request(http.MethodDelete, "/api/v1/workspaces/"+ws+"/monitoring/dashboards/"+dash1ID, token, nil)
	expectStatus(t, dashDel, http.StatusNoContent, "delete dashboard 1")
}
