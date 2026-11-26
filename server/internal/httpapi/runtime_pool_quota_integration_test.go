package httpapi_test

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

// TestRuntimePoolAndQuotaEndpoints verifies agent runtime_pool persistence, machine heartbeat quota ingestion,
// agent slot quota hydration, and the workspace /stats/quotas endpoint.
func TestRuntimePoolAndQuotaEndpoints(t *testing.T) {
	env := newAppEnv(t, "podgents_runtime_pool_quota_it")
	token, workspaceID, _ := env.bootstrap("运行时池空间")
	base := "/api/v1/workspaces/" + workspaceID

	connect := env.request(http.MethodPost, base+"/machines/connect-tokens", token, nil)
	expectStatus(t, connect, http.StatusCreated, "create connect token")
	enrolled := env.request(http.MethodPost, "/api/v1/machines/enroll", "", map[string]any{
		"token":          str(connect.body, "token"),
		"name":           "pool-host",
		"os":             "linux",
		"arch":           "amd64",
		"daemon_version": "0.1.0",
		"capacity":       2,
	})
	expectStatus(t, enrolled, http.StatusCreated, "enroll machine")
	machineID := str(enrolled.body, "machine_id")
	machineToken := str(enrolled.body, "machine_token")

	detectedAt := time.Now().UTC().Format(time.RFC3339)
	heartbeat := env.request(http.MethodPost, "/api/v1/machines/heartbeat", machineToken, map[string]any{
		"daemon_version": "0.1.0",
		"daemon_state":   "online",
		"capacity":       2,
		"tools": []map[string]any{
			{
				"tool":              "claude-code",
				"installed":         true,
				"authenticated":     true,
				"version_supported": true,
				"capabilities": []map[string]any{
					{"name": "model_select", "status": "supported"},
				},
			},
			{
				"tool":              "codex",
				"installed":         true,
				"authenticated":     true,
				"version_supported": true,
				"capabilities": []map[string]any{
					{"name": "model_select", "status": "supported"},
				},
			},
		},
		"tool_quotas": []map[string]any{
			{
				"tool":        "claude-code",
				"provider":    "anthropic",
				"kind":        "subscription",
				"plan":        "max",
				"status":      "warning",
				"source":      "oauth_usage",
				"detected_at": detectedAt,
				"windows": []map[string]any{
					{"key": "5h", "label": "5h", "used_percent": 85.0, "remaining_percent": 15.0, "window_seconds": 18000},
				},
			},
			{
				"tool":        "codex",
				"provider":    "openai",
				"kind":        "subscription",
				"plan":        "pro",
				"status":      "ok",
				"source":      "wham_usage",
				"detected_at": detectedAt,
				"windows": []map[string]any{
					{"key": "5h", "label": "5h", "used_percent": 20.0, "remaining_percent": 80.0, "window_seconds": 18000},
				},
			},
		},
	})
	expectStatus(t, heartbeat, http.StatusOK, "heartbeat with quotas")

	created := env.request(http.MethodPost, base+"/agents", token, map[string]any{
		"name":       "高可用助手",
		"visibility": "private",
		"machine_id": machineID,
		"tool":       "claude-code",
		"runtime_pool": map[string]any{
			"scheduling_mode": "quota_aware",
			"failover": map[string]any{
				"enabled":          true,
				"allow_cross_tool": true,
				"max_attempts":     3,
				"cooldown_seconds": 300,
			},
			"slots": []map[string]any{
				{
					"id":           "primary",
					"enabled":      true,
					"priority":     0,
					"weight":       2,
					"runtime_kind": "machine",
					"machine_id":   machineID,
					"tool":         "claude-code",
					"model":        "claude-sonnet-4-5",
				},
				{
					"id":           "backup-codex",
					"enabled":      true,
					"priority":     1,
					"weight":       1,
					"runtime_kind": "machine",
					"machine_id":   machineID,
					"tool":         "codex",
					"model":        "gpt-5-codex",
				},
			},
		},
	})
	expectStatus(t, created, http.StatusCreated, "create agent with runtime pool")
	agentID := str(created.body, "id")

	fetched := env.request(http.MethodGet, base+"/agents/"+agentID, token, nil)
	expectStatus(t, fetched, http.StatusOK, "get agent with runtime pool")
	pool, _ := fetched.body["runtime_pool"].(map[string]any)
	if pool == nil || str(pool, "scheduling_mode") != "quota_aware" {
		t.Fatalf("unexpected runtime_pool: %v", fetched.body["runtime_pool"])
	}
	slots, _ := pool["slots"].([]any)
	if len(slots) != 2 {
		t.Fatalf("expected 2 runtime pool slots, got %d", len(slots))
	}
	firstSlot, _ := slots[0].(map[string]any)
	firstQuota, _ := firstSlot["quota"].(map[string]any)
	if firstQuota == nil || str(firstQuota, "status") != "warning" {
		t.Fatalf("expected hydrated warning quota on primary slot, got %v", firstSlot["quota"])
	}

	// Update pool scheduling mode and ensure config version records runtime_pool change.
	updated := env.requestWithHeaders(http.MethodPut, base+"/agents/"+agentID, token, map[string]any{
		"name":       "高可用助手",
		"visibility": "private",
		"machine_id": machineID,
		"tool":       "claude-code",
		"runtime_pool": map[string]any{
			"scheduling_mode": "round_robin",
			"failover": map[string]any{
				"enabled":          true,
				"allow_cross_tool": true,
				"max_attempts":     2,
				"cooldown_seconds": 120,
			},
			"slots": []map[string]any{
				{
					"id":           "primary",
					"enabled":      true,
					"priority":     0,
					"weight":       1,
					"runtime_kind": "machine",
					"machine_id":   machineID,
					"tool":         "claude-code",
					"model":        "claude-sonnet-4-5",
				},
				{
					"id":           "backup-codex",
					"enabled":      true,
					"priority":     1,
					"weight":       1,
					"runtime_kind": "machine",
					"machine_id":   machineID,
					"tool":         "codex",
					"model":        "gpt-5-codex",
				},
			},
		},
	}, map[string]string{"If-Match": "1"})
	expectStatus(t, updated, http.StatusOK, "update runtime pool")
	updatedPool, _ := updated.body["runtime_pool"].(map[string]any)
	if updatedPool == nil || str(updatedPool, "scheduling_mode") != "round_robin" {
		t.Fatalf("updated scheduling_mode = %v, want round_robin", updatedPool)
	}

	versions := env.request(http.MethodGet, base+"/agents/"+agentID+"/versions", token, nil)
	expectStatus(t, versions, http.StatusOK, "list versions")
	var versionItems []map[string]any
	if err := json.Unmarshal(versions.raw, &versionItems); err != nil || len(versionItems) < 1 {
		t.Fatalf("expected version history entries, got %s (err=%v)", versions.raw, err)
	}
	latestVer := versionItems[0]
	changes := stringList(latestVer, "changes")
	foundPoolChange := false
	for _, ch := range changes {
		if ch == "runtime_pool" {
			foundPoolChange = true
			break
		}
	}
	if !foundPoolChange {
		t.Fatalf("expected runtime_pool in version changes %v", changes)
	}

	// Machine list attaches tool quotas to both tools and tool_quotas.
	machines := env.request(http.MethodGet, base+"/machines", token, nil)
	expectStatus(t, machines, http.StatusOK, "list machines")
	var machineItems []map[string]any
	if err := json.Unmarshal(machines.raw, &machineItems); err != nil || len(machineItems) != 1 {
		t.Fatalf("expected 1 machine, got %s (err=%v)", machines.raw, err)
	}
	mach := machineItems[0]
	machQuotas, _ := mach["tool_quotas"].([]any)
	if len(machQuotas) != 2 {
		t.Fatalf("expected 2 tool_quotas on machine, got %d", len(machQuotas))
	}

	// Workspace /stats/quotas summarizes machine quotas.
	statsQuotas := env.request(http.MethodGet, base+"/stats/quotas", token, nil)
	expectStatus(t, statsQuotas, http.StatusOK, "get stats quotas")
	summary, _ := statsQuotas.body["summary"].(map[string]any)
	if summary == nil || int(summary["total"].(float64)) != 2 || int(summary["healthy"].(float64)) != 1 || int(summary["warning"].(float64)) != 1 {
		t.Fatalf("unexpected stats quotas summary: %v", statsQuotas.body["summary"])
	}

	// Disabled slot #0 with enabled slot #1 must validate against slot #1 (codex) rather than slot #0.
	disabledFirst := env.request(http.MethodPost, base+"/agents", token, map[string]any{
		"name":       "备选为主",
		"visibility": "private",
		"machine_id": machineID,
		"tool":       "codex",
		"runtime_pool": map[string]any{
			"scheduling_mode": "priority",
			"failover":        map[string]any{"enabled": true, "allow_cross_tool": true, "max_attempts": 2, "cooldown_seconds": 60},
			"slots": []map[string]any{
				{"id": "disabled-slot", "enabled": false, "priority": 1, "weight": 1, "runtime_kind": "machine", "machine_id": machineID, "tool": "claude-code", "model": "claude-sonnet-4-5"},
				{"id": "active-slot", "enabled": true, "priority": 2, "weight": 1, "runtime_kind": "machine", "machine_id": machineID, "tool": "codex", "model": "gpt-5-codex"},
			},
		},
	})
	expectStatus(t, disabledFirst, http.StatusCreated, "create agent with first slot disabled")
	if got := str(disabledFirst.body, "tool"); got != "codex" {
		t.Fatalf("expected primary tool codex from first enabled slot, got %q", got)
	}
}
