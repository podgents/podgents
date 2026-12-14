package httpapi_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestPostReleaseHealth(t *testing.T) {
	env := newT14Env(t)
	token, ws, _ := env.bootstrap("post-release")
	fake := newFakeKube(t)
	fake.allowAllRequired()
	cluster := env.adoptCluster(token, ws, "health", fake)
	environment := env.createEnvironment(token, ws, "prod", cluster)
	appID := env.createImageApp(token, ws, "checkout")
	path := "/api/v1/workspaces/" + ws + "/apps/" + appID + "/releases"
	first := env.seedVersion(ws, appID, t14Digest1)
	second := env.seedVersion(ws, appID, t14Digest2)
	save := func(version string, config int) {
		expectStatus(t, env.saveConfig(token, ws, appID, environment, map[string]any{
			"origin": map[string]any{"config_version": config}, "app_version_id": version, "replicas": 1,
		}), http.StatusOK, "save config")
	}
	save(first, 0)
	prev := env.publish(token, ws, appID, map[string]any{"environment_id": environment, "app_version_id": first})
	expectStatus(t, prev, http.StatusCreated, "release baseline")
	save(second, 1)
	agent, run := seedAgentRun(t, env, token, ws)
	deployed := env.requestWithHeaders(http.MethodPost, path, token, map[string]any{
		"environment_id": environment, "app_version_id": second,
	}, map[string]string{"X-PodGents-Agent-Id": agent, "X-PodGents-Run-Id": run})
	expectStatus(t, deployed, http.StatusCreated, "release new version")
	if str(nested(deployed.body, "health_receipt"), "status") != "observing" {
		t.Fatalf("missing initial receipt: %s", deployed.raw)
	}
	releaseID := str(deployed.body, "id")
	namespace := str(findTarget(t, deployed.body, cluster), "namespace")
	pod := "podgents-app-" + shortAppID(appID) + "-0"
	fake.mu.Lock()
	fake.podLogs[namespace+"/"+pod] = "2020-01-01T00:00:00Z ERROR historical\n" + time.Now().UTC().Format(time.RFC3339Nano) + " ERROR private-log-detail\n"
	fake.mu.Unlock()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); env.releases.RunHealthObserver(ctx) }()
	defer func() { cancel(); <-done }()
	var receipt map[string]any
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		got := env.request(http.MethodGet, path+"/"+releaseID, token, nil)
		expectStatus(t, got, http.StatusOK, "get receipt")
		receipt = nested(got.body, "health_receipt")
		if str(receipt, "status") != "observing" {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if str(receipt, "status") != "degraded" || str(receipt, "rollback_release_id") != str(prev.body, "id") ||
		str(nested(receipt, "logs"), "pod") != pod || nested(receipt, "logs")["errors"] != float64(1) || receipt["ready"] != float64(1) || nested(receipt, "metrics")["latest"] == nil {
		t.Fatalf("bad receipt: %#v", receipt)
	}
	prior := env.request(http.MethodGet, path+"/"+str(prev.body, "id"), token, nil)
	if str(nested(prior.body, "health_receipt"), "status") != "superseded" {
		t.Fatal("mixed release observations")
	}
	var count int
	for time.Now().Before(deadline) {
		err := env.pool.QueryRow(ctx, `SELECT count(*) FROM topic_messages m JOIN runs r ON r.topic_id=m.topic_id
			WHERE r.id=$1 AND m.author_kind='system' AND m.meta->>'type'='release_health' AND m.meta->>'release_id'=$2 AND NOT (m.meta ? 'logs')`, run, releaseID).Scan(&count)
		if err != nil {
			t.Fatal(err)
		}
		if count > 0 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if count != 1 {
		t.Fatalf("got %d topic notices", count)
	}
	var persisted string
	if err := env.pool.QueryRow(ctx, `SELECT result::text FROM app_env_changes WHERE id=$1`, str(receipt, "id")).Scan(&persisted); err != nil || strings.Contains(persisted, "private-log-detail") {
		t.Fatalf("raw log persisted or query failed: %v", err)
	}
	input := map[string]any{"intent": "rollback", "environment_id": environment, "rollback_of_release_id": str(prev.body, "id"), "health_receipt_id": str(receipt, "id")}
	rollback := env.publish(token, ws, appID, input)
	expectStatus(t, rollback, http.StatusCreated, "guarded rollback")
	if str(rollback.body, "state") != "succeeded" || str(rollback.body, "app_version_id") != first {
		t.Fatalf("wrong rollback target: %s", rollback.raw)
	}
	stale := env.request(http.MethodGet, path+"/"+releaseID, token, nil)
	if str(nested(stale.body, "health_receipt"), "rollback_release_id") != "" {
		t.Fatal("stale rollback still offered")
	}
	expectStatus(t, env.publish(token, ws, appID, input), http.StatusConflict, "reject stale receipt")
}
