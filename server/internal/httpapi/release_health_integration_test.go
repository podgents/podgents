package httpapi_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/release"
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
	agent, run, runToken := seedAgentRun(t, env, token, ws)
	expectStatus(t, env.request(http.MethodPut, "/api/v1/workspaces/"+ws+"/agents/"+agent+"/permissions", token,
		map[string]any{"permission_points": []string{string(v1.PermAppRelease), string(v1.PermAppRead)}}), http.StatusOK, "grant release and read")
	body := map[string]any{"environment_id": environment, "app_version_id": second}
	for _, headers := range []map[string]string{{"X-PodGents-Run-Id": uuid.NewString()}, {"X-PodGents-Agent-Id": uuid.NewString()}} {
		expectStatus(t, env.requestWithHeaders(http.MethodPost, path, runToken, body, headers), http.StatusForbidden, "reject conflicting attribution")
	}
	deployed := env.request(http.MethodPost, path, runToken, body)
	expectStatus(t, deployed, http.StatusCreated, "release new version")
	if str(nested(deployed.body, "health_receipt"), "status") != "observing" {
		t.Fatalf("missing initial receipt: %s", deployed.raw)
	}
	if actor := nested(deployed.body, "actor"); str(actor, "run_id") != run || str(actor, "id") != agent {
		t.Fatalf("missing authenticated run: %+v", actor)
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
	limited := env.request(http.MethodGet, path+"/"+releaseID, runToken, nil)
	expectStatus(t, limited, http.StatusOK, "limited receipt")
	if h := nested(limited.body, "health_receipt"); str(h, "status") != "degraded" || h["metrics"] != nil || h["logs"] != nil || h["rollback_release_id"] != nil {
		t.Fatalf("unfiltered receipt: %+v", h)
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
	cancel()
	<-done
	testHealthNoticeRecovery(t, env, str(receipt, "id"))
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
	if n := env.seedQuery(`SELECT count(*)::text FROM releases WHERE app_id=$1 AND intent='rollback'`, appID); n != "1" {
		t.Fatalf("rejected rollback left a release: %s", n)
	}
	expectStatus(t, env.retryFailed(token, ws, appID, str(rollback.body, "id")), http.StatusConflict, "nothing to retry after rejection")
	// Historical rejected rollbacks may still have failed targets.
	env.seedExec(`UPDATE releases SET state='failed',reasons='[{"code":"stale_receipt"}]' WHERE id=$1`, str(rollback.body, "id"))
	env.seedExec(`UPDATE release_targets SET state='failed' WHERE release_id=$1`, str(rollback.body, "id"))
	expectStatus(t, env.retryFailed(token, ws, appID, str(rollback.body, "id")), http.StatusConflict, "never retry rejected targets")
}

func testHealthNoticeRecovery(t *testing.T, env *t14Env, id string) {
	t.Helper()
	env.seedExec(`UPDATE app_env_changes SET result=result || '{"health_pending":true}' WHERE id=$1`, id)
	for _, code := range []v1.ErrorCode{v1.ErrUnavailable, v1.ErrNotFound} {
		observer := release.New(env.pool, nil, env.apps, env.infra, release.Options{
			PostNotice: func(context.Context, string, string, string, string, string, map[string]any) error {
				return v1.NewAPIError(code, nil)
			},
		})
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() { defer close(done); observer.RunHealthObserver(ctx) }()
		deadline := time.Now().Add(5 * time.Second)
		want := "deferred"
		if code == v1.ErrNotFound {
			want = "drained"
		}
		var got string
		for time.Now().Before(deadline) {
			got = env.seedQuery(`SELECT CASE WHEN NOT result ? 'health_pending' THEN 'drained'
				WHEN result ? 'health_retry' AND updated_at > now()-interval '1 minute' THEN 'deferred' ELSE 'pending' END
				FROM app_env_changes WHERE id=$1`, id)
			if got == want {
				break
			}
			time.Sleep(25 * time.Millisecond)
		}
		cancel()
		<-done
		if got != want {
			t.Fatalf("%s delivery: got %s, want %s", code, got, want)
		}
		if code == v1.ErrUnavailable {
			env.seedExec(`UPDATE app_env_changes SET updated_at=now()-interval '2 minutes' WHERE id=$1`, id)
		}
	}
}
