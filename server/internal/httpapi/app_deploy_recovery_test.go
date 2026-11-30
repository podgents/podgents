package httpapi_test

import (
	"context"
	"net/http"
	"testing"
)

// The deploy row leaves "deploying" only after the release returns, so a control-plane restart in
// between leaves it open with nothing able to advance it. Startup recovery must close those rows:
// released deploys take the release outcome, the rest fail, and no other state is touched.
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
	seedDeploy := func(state, releaseID string) string {
		return env.seedQuery(`
			INSERT INTO app_deploys (workspace_id, app_id, environment_id, mode, state, release_id,
			                         actor_kind, actor_id)
			VALUES ($1,$2,$3,'image',$4,NULLIF($5,'')::uuid,'user',$6)
			RETURNING id::text`, workspaceID, appID, environmentID, state, releaseID, userID)
	}

	succeededDeploy := seedDeploy("deploying", seedRelease("succeeded"))
	partialDeploy := seedDeploy("deploying", seedRelease("partial"))
	failedDeploy := seedDeploy("deploying", seedRelease("failed"))
	orphanDeploy := seedDeploy("deploying", "")
	buildingDeploy := seedDeploy("building", seedRelease("failed"))

	env.apps.RecoverInterruptedDeploys(context.Background())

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
	if recovered["error"] != nil || recovered["finished_at"] == nil {
		t.Fatalf("succeeded deploy must carry no error and a finish time: %v", recovered)
	}

	if state := str(deploy(partialDeploy), "state"); state != "partial" {
		t.Fatalf("deploy of a partial release = %v, want partial", state)
	}

	closedFailed := deploy(failedDeploy)
	if str(closedFailed, "state") != "failed" {
		t.Fatalf("deploy of a failed release = %v, want failed", closedFailed["state"])
	}
	if code := str(nested(closedFailed, "error"), "code"); code != "release_interrupted" {
		t.Fatalf("failed deploy error code = %q, want release_interrupted", code)
	}

	orphan := deploy(orphanDeploy)
	if str(orphan, "state") != "failed" {
		t.Fatalf("deploy without a finished release = %v, want failed", orphan["state"])
	}
	if code := str(nested(orphan, "error"), "code"); code != "deploy_interrupted" {
		t.Fatalf("orphan deploy error code = %q, want deploy_interrupted", code)
	}
	if orphan["finished_at"] == nil {
		t.Fatalf("orphan deploy must carry a finish time: %v", orphan)
	}

	if state := str(deploy(buildingDeploy), "state"); state != "building" {
		t.Fatalf("recovery must leave building deploys alone, got %v", state)
	}
}

// Cancelling a deploy whose release already ended closes the record with the release outcome;
// a deploy whose release is still running stays non-cancellable.
func TestCancelClosesDeployWhoseReleaseEnded(t *testing.T) {
	env := newT14Env(t)
	token, workspaceID, userID := env.bootstrap("deploy-cancel")
	appID := env.createImageApp(token, workspaceID, "checkout-api")
	environmentID := env.createEnvironment(token, workspaceID, "prod")
	versionID := env.seedVersion(workspaceID, appID, t14Digest1)

	seedDeploy := func(releaseID string) string {
		return env.seedQuery(`
			INSERT INTO app_deploys (workspace_id, app_id, environment_id, mode, state, release_id,
			                         app_version_id, actor_kind, actor_id)
			VALUES ($1,$2,$3,'image','deploying',NULLIF($4,'')::uuid,$5::uuid,'user',$6)
			RETURNING id::text`, workspaceID, appID, environmentID, releaseID, versionID, userID)
	}
	seedRelease := func(state string) string {
		return env.seedQuery(`
			INSERT INTO releases (workspace_id, app_id, environment_id, intent, state, app_version_id,
			                      config_version, image_ref, image_digest, snapshot, snapshot_digest,
			                      actor_kind, actor_id, finished_at)
			VALUES ($1,$2,$3,'deploy',$4,$5,1,'registry.example.dev/pay/checkout',$6,
			        '{}'::jsonb,'snapshot','user',$7, CASE WHEN $4 = 'deploying' THEN NULL ELSE now() END)
			RETURNING id::text`, workspaceID, appID, environmentID, state, versionID, t14Digest1, userID)
	}
	cancel := func(deployID string) response {
		return env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+
			"/deploys/"+deployID+"/cancel", token, nil)
	}

	closed := cancel(seedDeploy(seedRelease("failed")))
	expectStatus(t, closed, http.StatusOK, "cancel deploy after its release ended")
	if state := str(closed.body, "state"); state != "failed" {
		t.Fatalf("closed deploy state = %v, want the release outcome failed", state)
	}
	if code := str(nested(closed.body, "error"), "code"); code != "release_interrupted" {
		t.Fatalf("closed deploy error code = %q, want release_interrupted", code)
	}

	refused := cancel(seedDeploy(seedRelease("deploying")))
	expectStatus(t, refused, http.StatusConflict, "cancel deploy while its release runs")
	if reason := str(nested(nested(refused.body, "error"), "details"), "reason"); reason != "deploy_not_cancellable" {
		t.Fatalf("cancel reason = %q, want deploy_not_cancellable", reason)
	}
}
