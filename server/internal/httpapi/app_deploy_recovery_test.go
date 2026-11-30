package httpapi_test

import (
	"context"
	"net/http"
	"testing"
	"time"
)

// The deploy row leaves "deploying" only after the release returns, so a control-plane restart leaves
// it open with nothing able to advance it. Startup recovery must close those rows: a deploy whose
// release ended takes the release outcome, the rest fail, and rows the current process owns keep
// their state.
func TestRestartClosesDeploysLeftDeploying(t *testing.T) {
	env := newT14Env(t)
	token, workspaceID, userID := env.bootstrap("deploy-recovery")
	appID := env.createImageApp(token, workspaceID, "checkout-api")
	environmentID := env.createEnvironment(token, workspaceID, "prod")
	versionID := env.seedVersion(workspaceID, appID, t14Digest1)

	seedRelease := func(state string) string {
		return env.seedQuery(`
			INSERT INTO releases (workspace_id, app_id, environment_id, intent, state, app_version_id,
			                      config_version, image_ref, image_digest, snapshot, snapshot_digest,
			                      actor_kind, actor_id, finished_at)
			VALUES ($1,$2,$3,'deploy',$4,$5,1,'registry.example.dev/pay/checkout',$6,
			        '{}'::jsonb,'snapshot','user',$7,now())
			RETURNING id::text`, workspaceID, appID, environmentID, state, versionID, t14Digest1, userID)
	}
	seedDeploy := func(state, releaseID string, createdAgo time.Duration) string {
		return env.seedQuery(`
			INSERT INTO app_deploys (workspace_id, app_id, environment_id, mode, state, release_id,
			                         created_at, updated_at, actor_kind, actor_id)
			VALUES ($1,$2,$3,'image',$4,NULLIF($5,'')::uuid,$6,$6,'user',$7)
			RETURNING id::text`, workspaceID, appID, environmentID, state, releaseID, time.Now().Add(-createdAgo), userID)
	}
	// A release records the deploy it belongs to at creation, because the link back from the deploy is
	// written only when the release returns.
	linkToDeploy := func(releaseID, deployID string) {
		env.seedExec(`UPDATE releases SET deploy_id = $2::uuid WHERE id = $1::uuid`, releaseID, deployID)
	}

	// Interrupted deploys: the stored release_id is still empty, the release carries the link.
	succeededDeploy := seedDeploy("deploying", "", time.Minute)
	linkToDeploy(seedRelease("succeeded"), succeededDeploy)
	partialDeploy := seedDeploy("deploying", "", time.Minute)
	linkToDeploy(seedRelease("partial"), partialDeploy)
	failedDeploy := seedDeploy("deploying", "", time.Minute)
	linkToDeploy(seedRelease("failed"), failedDeploy)
	// A deploy finished before this change stores the release id directly.
	linkedDeploy := seedDeploy("deploying", seedRelease("failed"), time.Minute)
	// No release at all: the process stopped before the release row existed.
	orphanDeploy := seedDeploy("deploying", "", time.Minute)
	// Started after this process came up: the running deploy owns it.
	runningDeploy := seedDeploy("deploying", "", -time.Minute)
	buildingDeploy := seedDeploy("building", seedRelease("failed"), time.Minute)

	env.apps.RecoverInterruptedDeploys(context.Background(), time.Now())

	deploy := func(id string) map[string]any {
		fetched := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+
			"/deploys/"+id, token, nil)
		expectStatus(t, fetched, http.StatusOK, "get deploy "+id)
		return fetched.body
	}

	recovered := deploy(succeededDeploy)
	if str(recovered, "state") != "succeeded" {
		t.Fatalf("deploy of a succeeded release = %v, want succeeded", recovered["state"])
	}
	if recovered["error"] != nil || recovered["finished_at"] == nil || str(recovered, "release_id") == "" {
		t.Fatalf("recovered deploy must carry no error, a finish time and its release: %v", recovered)
	}

	if state := str(deploy(partialDeploy), "state"); state != "partial" {
		t.Fatalf("deploy of a partial release = %v, want partial", state)
	}

	for name, id := range map[string]string{"linked": linkedDeploy, "failed": failedDeploy} {
		closed := deploy(id)
		if str(closed, "state") != "failed" {
			t.Fatalf("%s deploy state = %v, want failed", name, closed["state"])
		}
		if code := str(nested(closed, "error"), "code"); code != "release_interrupted" {
			t.Fatalf("%s deploy error code = %q, want release_interrupted", name, code)
		}
	}

	orphan := deploy(orphanDeploy)
	if str(orphan, "state") != "failed" {
		t.Fatalf("deploy without a release = %v, want failed", orphan["state"])
	}
	if code := str(nested(orphan, "error"), "code"); code != "deploy_interrupted" {
		t.Fatalf("orphan deploy error code = %q, want deploy_interrupted", code)
	}
	if orphan["finished_at"] == nil {
		t.Fatalf("orphan deploy must carry a finish time: %v", orphan)
	}

	if state := str(deploy(runningDeploy), "state"); state != "deploying" {
		t.Fatalf("recovery must leave deploys started by this process alone, got %v", state)
	}
	if state := str(deploy(buildingDeploy), "state"); state != "building" {
		t.Fatalf("recovery must leave building deploys alone, got %v", state)
	}
}

// Cancelling a deploy whose release already ended closes the record with the release outcome, even
// when the deploy never stored the release id; a deploy whose release is still running stays
// non-cancellable.
func TestCancelClosesDeployWhoseReleaseEnded(t *testing.T) {
	env := newT14Env(t)
	token, workspaceID, userID := env.bootstrap("deploy-cancel")
	appID := env.createImageApp(token, workspaceID, "checkout-api")
	environmentID := env.createEnvironment(token, workspaceID, "prod")
	versionID := env.seedVersion(workspaceID, appID, t14Digest1)

	seedRelease := func(state string) string {
		return env.seedQuery(`
			INSERT INTO releases (workspace_id, app_id, environment_id, intent, state, app_version_id,
			                      config_version, image_ref, image_digest, snapshot, snapshot_digest,
			                      actor_kind, actor_id, finished_at)
			VALUES ($1,$2,$3,'deploy',$4,$5,1,'registry.example.dev/pay/checkout',$6,
			        '{}'::jsonb,'snapshot','user',$7, CASE WHEN $4 = 'deploying' THEN NULL ELSE now() END)
			RETURNING id::text`, workspaceID, appID, environmentID, state, versionID, t14Digest1, userID)
	}
	seedDeploy := func(state string) string {
		return env.seedQuery(`
			INSERT INTO app_deploys (workspace_id, app_id, environment_id, mode, state,
			                         app_version_id, actor_kind, actor_id)
			VALUES ($1,$2,$3,'image',$4,$5::uuid,'user',$6)
			RETURNING id::text`, workspaceID, appID, environmentID, state, versionID, userID)
	}
	cancel := func(deployID string) response {
		return env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+
			"/deploys/"+deployID+"/cancel", token, nil)
	}

	stuck := seedDeploy("deploying")
	endedRelease := seedRelease("failed")
	env.seedExec(`UPDATE releases SET deploy_id = $2::uuid WHERE id = $1::uuid`, endedRelease, stuck)

	// The deploy shows its release before the release returns, so the history can act on it.
	running := seedDeploy("deploying")
	runningRelease := seedRelease("deploying")
	env.seedExec(`UPDATE releases SET deploy_id = $2::uuid WHERE id = $1::uuid`, runningRelease, running)
	fetched := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+
		"/deploys/"+running, token, nil)
	expectStatus(t, fetched, http.StatusOK, "get running deploy")
	if str(fetched.body, "release_id") != runningRelease {
		t.Fatalf("deploy release_id = %v, want the release recorded from the deploy", fetched.body["release_id"])
	}

	closed := cancel(stuck)
	expectStatus(t, closed, http.StatusOK, "cancel deploy after its release ended")
	if state := str(closed.body, "state"); state != "failed" {
		t.Fatalf("closed deploy state = %v, want the release outcome failed", state)
	}
	if code := str(nested(closed.body, "error"), "code"); code != "release_interrupted" {
		t.Fatalf("closed deploy error code = %q, want release_interrupted", code)
	}

	refused := cancel(running)
	expectStatus(t, refused, http.StatusConflict, "cancel deploy while its release runs")
	if reason := str(nested(nested(refused.body, "error"), "details"), "reason"); reason != "deploy_not_cancellable" {
		t.Fatalf("cancel reason = %q, want deploy_not_cancellable", reason)
	}
}

// A release the restart cannot resume is closed as failed instead of staying open for every boot.
func TestRestartClosesUnresumableReleases(t *testing.T) {
	env := newT14Env(t)
	token, workspaceID, userID := env.bootstrap("release-recovery")
	appID := env.createImageApp(token, workspaceID, "checkout-api")
	environmentID := env.createEnvironment(token, workspaceID, "prod")
	versionID := env.seedVersion(workspaceID, appID, t14Digest1)

	releaseID := env.seedQuery(`
		INSERT INTO releases (workspace_id, app_id, environment_id, intent, state, app_version_id,
		                      config_version, image_ref, image_digest, snapshot, snapshot_digest,
		                      actor_kind, actor_id)
		VALUES ($1,$2,$3,'deploy','deploying',$4,1,'registry.example.dev/pay/checkout',$5,
		        '"unreadable"'::jsonb,'snapshot','user',$6)
		RETURNING id::text`, workspaceID, appID, environmentID, versionID, t14Digest1, userID)
	// The interrupted release left its change running, which blocks every later change of the pair.
	changeID := env.seedQuery(`
		INSERT INTO app_env_changes (workspace_id, app_id, environment_id, kind, state, release_id,
		                             actor_kind, actor_id)
		VALUES ($1,$2,$3,'release','running',$4::uuid,'user',$5)
		RETURNING id::text`, workspaceID, appID, environmentID, releaseID, userID)

	env.releases.RecoverInFlight(context.Background())

	outcome := env.seedQuery(`SELECT state || ' ' || coalesce(reasons->0->>'code', '')
		FROM releases WHERE id = $1::uuid`, releaseID)
	if outcome != "failed snapshot_invalid" {
		t.Fatalf("unresumable release = %q, want %q", outcome, "failed snapshot_invalid")
	}
	if state := env.seedQuery(`SELECT state FROM app_env_changes WHERE id = $1::uuid`, changeID); state != "failed" {
		t.Fatalf("interrupted change state = %q, want failed", state)
	}
}
