package httpapi_test

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// Integration tests for stats overview, time series, breakdowns, drilldown, and CSV export.
//
// Uses real HTTP routes and PostgreSQL; raw run, attempt, and release records are
// inserted directly through existing tables without a fake data layer.

const t16Schema = "podgents_t16_it"

type t16Env struct {
	*t13Env
	ownerToken string
	workspace  string
	ownerID    string
	machineID  string
	now        time.Time
}

func newT16Env(t *testing.T) *t16Env {
	t.Helper()
	env := &t16Env{t13Env: newAppEnv(t, t16Schema)}
	env.ownerToken, env.workspace, env.ownerID = env.bootstrap("stats")
	env.now = time.Now().UTC().Truncate(time.Second)
	return env
}

func (e *t16Env) exec(sql string, args ...any) string {
	e.t.Helper()
	var id string
	err := e.pool.QueryRow(context.Background(), sql, args...).Scan(&id)
	if err != nil {
		e.t.Fatalf("seed sql failed: %v\n%s", err, sql)
	}
	return id
}

func (e *t16Env) execNoReturn(sql string, args ...any) {
	e.t.Helper()
	if _, err := e.pool.Exec(context.Background(), sql, args...); err != nil {
		e.t.Fatalf("seed sql failed: %v\n%s", err, sql)
	}
}

// registerMember registers a user as a workspace member and returns the token and user ID.
func (e *t16Env) registerMember(email, name string, appIDs []string) (string, string) {
	e.t.Helper()
	registered := e.request(http.MethodPost, "/api/v1/auth/register", "",
		authBody(email, "correct horse battery", name))
	expectStatus(e.t, registered, http.StatusCreated, "register member "+email)
	token := str(registered.body, "token")
	userID := str(registered.body["user"].(map[string]any), "id")
	if appIDs == nil {
		appIDs = []string{}
	}
	e.execNoReturn(`INSERT INTO workspace_members (workspace_id, user_id, role, app_ids)
		VALUES ($1,$2,'member',$3)`, e.workspace, userID, appIDs)
	return token, userID
}

func (e *t16Env) seedMachine(name string, lastSeen time.Time) string {
	e.t.Helper()
	return e.exec(`INSERT INTO machines (workspace_id, name, os, arch, daemon_state, last_seen_at)
		VALUES ($1,$2,'linux','amd64','online',$3) RETURNING id::text`, e.workspace, name, lastSeen)
}

func (e *t16Env) seedAgent(name, tool, machineID string) string {
	e.t.Helper()
	return e.exec(`INSERT INTO agents (workspace_id, name, visibility, machine_id, tool, created_by)
		VALUES ($1,$2,'public',$3,$4,$5) RETURNING id::text`,
		e.workspace, name, machineID, tool, e.ownerID)
}

// createImageApp creates an image-sourced app; only the catalog entry and release facts are needed.
func (e *t16Env) createImageApp(name string) string {
	e.t.Helper()
	created := e.request(http.MethodPost, "/api/v1/workspaces/"+e.workspace+"/apps", e.ownerToken,
		map[string]any{
			"name": name, "description": "seed", "source": "image", "service_port": 8080,
			"image": map[string]any{"reference": "registry.example.dev/pay/" + name + ":stable"},
		})
	expectStatus(e.t, created, http.StatusCreated, "create image app "+name)
	return str(created.body, "id")
}

func (e *t16Env) createProject(name string) string {
	e.t.Helper()
	created := e.request(http.MethodPost, "/api/v1/workspaces/"+e.workspace+"/projects", e.ownerToken,
		map[string]any{"name": name, "description": ""})
	expectStatus(e.t, created, http.StatusCreated, "create project "+name)
	return str(created.body, "id")
}

func (e *t16Env) createEnvironment(name string) string {
	e.t.Helper()
	created := e.request(http.MethodPost, "/api/v1/workspaces/"+e.workspace+"/environments", e.ownerToken,
		map[string]any{"name": name, "clusters": []any{}})
	expectStatus(e.t, created, http.StatusCreated, "create environment "+name)
	return str(created.body, "id")
}

func (e *t16Env) linkProjectApp(projectID, appID string) {
	e.t.Helper()
	linked := e.request(http.MethodPut, "/api/v1/workspaces/"+e.workspace+"/projects/"+projectID+
		"/apps/"+appID, e.ownerToken, nil)
	expectStatus(e.t, linked, http.StatusOK, "link project app")
}

// seedTopic creates a topic and an open round; participants are members to add explicitly.
func (e *t16Env) seedTopic(title, visibility, projectID string, participants ...string) (string, string) {
	e.t.Helper()
	topicID := e.exec(`INSERT INTO topics (workspace_id, title, visibility, mode, owner_kind, owner_id,
		project_id, created_by, creator_kind, creator_id, started_at, started_by)
		VALUES ($1,$2,$3,'directed','user',$4,NULLIF($5,'')::uuid,$4,'user',$4,now(),$4)
		RETURNING id::text`, e.workspace, title, visibility, e.ownerID, projectID)
	roundID := e.exec(`INSERT INTO topic_rounds (workspace_id, topic_id, state, mode)
		VALUES ($1,$2,'open','directed') RETURNING id::text`, e.workspace, topicID)
	// Match the real creation path: the owner is also a participant, which determines private-topic visibility.
	e.execNoReturn(`INSERT INTO topic_participants (workspace_id, topic_id, participant_kind,
		participant_id, role, added_by) VALUES ($1,$2,'user',$3,'owner',$4)`,
		e.workspace, topicID, e.ownerID, e.ownerID)
	for _, participant := range participants {
		e.execNoReturn(`INSERT INTO topic_participants (workspace_id, topic_id, participant_kind,
			participant_id, role, added_by) VALUES ($1,$2,'user',$3,'member',$4)`,
			e.workspace, topicID, participant, e.ownerID)
	}
	return topicID, roundID
}

type seedAttempt struct {
	tool      string
	state     string
	startedAt time.Time
	finished  time.Time
	usage     map[string]any
}

type seedRun struct {
	topicID    string
	roundID    string
	agentID    string
	state      string
	outcome    string
	createdAt  time.Time
	finishedAt time.Time
	attempts   []seedAttempt
}

func (e *t16Env) seedRun(run seedRun) string {
	e.t.Helper()
	workItemID := e.exec(`INSERT INTO topic_work_items (workspace_id, topic_id, round_id, agent_id,
		source_event_key, input_watermark, origin_user_id, state)
		VALUES ($1,$2,$3,$4,$5,1,$6,'completed') RETURNING id::text`,
		e.workspace, run.topicID, run.roundID, run.agentID, "seed:"+uuid.NewString(), e.ownerID)
	usageJSON, _ := json.Marshal(run.attempts[len(run.attempts)-1].usage)
	runID := e.exec(`INSERT INTO runs (workspace_id, topic_id, round_id, agent_id, work_item_id,
		correlation_id, trigger, input_watermark, origin_user_id, config_version, state,
		attempt_count, result_outcome, created_at, updated_at, usage)
		VALUES ($1,$2,$3,$4,$5,$6,'mention',1,$7,1,$8,$9,$10,$11,$12,$13)
		RETURNING id::text`, e.workspace, run.topicID, run.roundID, run.agentID, workItemID,
		"corr-"+uuid.NewString(), e.ownerID, run.state, len(run.attempts), run.outcome,
		run.createdAt, run.finishedAt, usageJSON)
	for index, attempt := range run.attempts {
		attemptUsage, _ := json.Marshal(attempt.usage)
		e.execNoReturn(`INSERT INTO run_attempts (workspace_id, run_id, attempt_no, state,
			daemon_instance, machine_id, tool, config_version, usage, started_at, finished_at)
			VALUES ($1,$2,$3,$4,'seed-daemon',$5,$6,1,$7,$8,$9)`,
			e.workspace, runID, index+1, attempt.state, e.machineID, attempt.tool, attemptUsage,
			attempt.startedAt, attempt.finished)
	}
	return runID
}

func (e *t16Env) seedVersion(appID, digest string) string {
	e.t.Helper()
	return e.exec(`INSERT INTO app_versions (workspace_id, app_id, source, image_digest, image_ref,
		architecture, os, created_by)
		VALUES ($1,$2,'image',$3,$4,'linux/amd64','linux',$5) RETURNING id::text`,
		e.workspace, appID, digest, "registry.example.dev/pay/checkout@"+digest, e.ownerID)
}

type seedRelease struct {
	appID      string
	envID      string
	intent     string
	state      string
	createdAt  time.Time
	finishedAt time.Time
}

func (e *t16Env) seedRelease(release seedRelease, versionID, digest string) string {
	e.t.Helper()
	snapshot, _ := json.Marshal(map[string]any{"app_id": release.appID, "image_digest": digest})
	return e.exec(`INSERT INTO releases (workspace_id, app_id, environment_id, intent, state,
		app_version_id, config_version, image_ref, image_digest, snapshot, snapshot_digest,
		actor_kind, actor_id, created_at, finished_at)
		VALUES ($1,$2,$3,$4,$5,$6,1,$7,$8,$9,'seed-digest','user',$10,$11,$12) RETURNING id::text`,
		e.workspace, release.appID, release.envID, release.intent, release.state, versionID,
		"registry.example.dev/pay/checkout@"+digest, digest, snapshot, e.ownerID,
		release.createdAt, nullableTime(release.finishedAt))
}

func nullableTime(at time.Time) any {
	if at.IsZero() {
		return nil
	}
	return at
}

// Usage sample: input includes cache; cache is only a subcomponent.
func usage(input, output, cacheRead int64, completeness string) map[string]any {
	return map[string]any{
		"input_tokens": input, "output_tokens": output,
		"cache_read_tokens": cacheRead, "completeness": completeness,
	}
}

type t16Fixture struct {
	project1, project2                                      string
	appA, appB                                              string
	envID                                                   string
	clusterID                                               string
	agentForge, agentBeacon                                 string
	machineID                                               string
	topicPublic1, topicPublic2, topicPrivate                string
	runNormal, runFailed, runNoReply, runPrivate, runQueued string
	releaseA1, releaseA2, releaseA3, releaseB1, releaseB2   string
	memberToken, outsiderToken, participantToken            string
	memberID, outsiderID, participantID                     string
}

func (e *t16Env) seedFixture() *t16Fixture {
	e.t.Helper()
	fixture := &t16Fixture{}
	fixture.project1 = e.createProject("P1")
	fixture.project2 = e.createProject("P2")
	fixture.appA = e.createImageApp("checkout-api")
	fixture.appB = e.createImageApp("ops-console")
	// Link the same app to two projects: workspace totals must not double-count it.
	e.linkProjectApp(fixture.project1, fixture.appA)
	e.linkProjectApp(fixture.project2, fixture.appA)
	fixture.envID = e.createEnvironment("staging")

	e.machineID = e.seedMachine("linux-01", e.now)
	fixture.machineID = e.machineID
	e.execNoReturn(`INSERT INTO machines (workspace_id, name, os, arch, daemon_state, last_seen_at)
		VALUES ($1,'linux-02','linux','amd64','offline',$2)`, e.workspace, e.now.Add(-2*time.Hour))

	fixture.agentForge = e.seedAgent("Forge", "claude-code", fixture.machineID)
	fixture.agentBeacon = e.seedAgent("Beacon", "codex", fixture.machineID)

	fixture.memberID = ""
	fixture.memberToken, fixture.memberID = e.registerMember("member@example.dev", "成员甲", []string{fixture.appA})
	fixture.outsiderToken, fixture.outsiderID = e.registerMember("outsider@example.dev", "成员乙", nil)
	fixture.participantToken, fixture.participantID = e.registerMember("participant@example.dev", "成员丙",
		[]string{fixture.appA})

	fixture.topicPublic1, _ = e.seedTopic("公开话题一", "public", fixture.project1)
	topicPublic1Round := e.roundOf(fixture.topicPublic1)
	topicPublic2, _ := e.seedTopic("公开话题二", "public", fixture.project2)
	topicPublic2Round := e.roundOf(topicPublic2)
	topicPrivate, _ := e.seedTopic("私有话题", "private", fixture.project1, fixture.participantID)
	topicPrivateRound := e.roundOf(topicPrivate)
	fixture.topicPublic2 = topicPublic2
	fixture.topicPrivate = topicPrivate

	// Normal run: one failed and one successful attempt; usage accumulates per attempt.
	fixture.runNormal = e.seedRun(seedRun{
		topicID: fixture.topicPublic1, roundID: topicPublic1Round, agentID: fixture.agentForge,
		state: "succeeded", outcome: "replied",
		createdAt: e.now.Add(-3 * time.Hour), finishedAt: e.now.Add(-2 * time.Hour),
		attempts: []seedAttempt{
			{tool: "claude-code", state: "failed", startedAt: e.now.Add(-3 * time.Hour).Add(10 * time.Second),
				finished: e.now.Add(-3 * time.Hour).Add(30 * time.Second), usage: usage(1000, 200, 600, "complete")},
			{tool: "claude-code", state: "succeeded", startedAt: e.now.Add(-2 * time.Hour).Add(20 * time.Minute),
				finished: e.now.Add(-2 * time.Hour).Add(25 * time.Minute), usage: usage(500, 100, 0, "complete")},
		},
	})
	// Failed run: the attempt reported no usage, so usage is marked incomplete and not zero-filled.
	fixture.runFailed = e.seedRun(seedRun{
		topicID: fixture.topicPublic1, roundID: topicPublic1Round, agentID: fixture.agentBeacon,
		state: "failed", createdAt: e.now.Add(-90 * time.Minute), finishedAt: e.now.Add(-80 * time.Minute),
		attempts: []seedAttempt{{tool: "codex", state: "failed",
			startedAt: e.now.Add(-89 * time.Minute), finished: e.now.Add(-80 * time.Minute),
			usage: map[string]any{"completeness": "missing"}}},
	})
	// No reply: no response after evaluation; usage is still counted.
	fixture.runNoReply = e.seedRun(seedRun{
		topicID: fixture.topicPublic2, roundID: topicPublic2Round, agentID: fixture.agentForge,
		state: "succeeded", outcome: "no_reply",
		createdAt: e.now.Add(-70 * time.Minute), finishedAt: e.now.Add(-60 * time.Minute),
		attempts: []seedAttempt{{tool: "claude-code", state: "succeeded",
			startedAt: e.now.Add(-69 * time.Minute), finished: e.now.Add(-60 * time.Minute),
			usage: usage(100, 0, 0, "complete")}},
	})
	// Private topic: non-participants must not see this run or its usage in stats.
	fixture.runPrivate = e.seedRun(seedRun{
		topicID: fixture.topicPrivate, roundID: topicPrivateRound, agentID: fixture.agentForge,
		state: "succeeded", outcome: "replied",
		createdAt: e.now.Add(-50 * time.Minute), finishedAt: e.now.Add(-40 * time.Minute),
		attempts: []seedAttempt{{tool: "claude-code", state: "succeeded",
			startedAt: e.now.Add(-49 * time.Minute), finished: e.now.Add(-40 * time.Minute),
			usage: usage(10000, 5000, 0, "complete")}},
	})
	// In-flight run: excluded from the terminal success-rate denominator and must not skew average duration.
	fixture.runQueued = e.seedRun(seedRun{
		topicID: fixture.topicPublic1, roundID: topicPublic1Round, agentID: fixture.agentForge,
		state: "queued", createdAt: e.now.Add(-10 * time.Minute), finishedAt: e.now.Add(-10 * time.Minute),
		attempts: []seedAttempt{{tool: "claude-code", state: "leased",
			startedAt: time.Time{}, finished: time.Time{}, usage: nil}},
	})
	// The in-flight run has no start time; clear timestamps so it is not treated as completed.
	e.execNoReturn(`UPDATE run_attempts SET started_at = NULL, finished_at = NULL WHERE run_id = $1`,
		fixture.runQueued)

	// Releases: succeeded, partial, in flight, failed, and rollback.
	fixture.clusterID = e.exec(`INSERT INTO clusters (workspace_id, name, origin, state, api_server, created_by)
		VALUES ($1,'cluster-1','adopted','ready','https://k8s.example.dev',$2) RETURNING id::text`,
		e.workspace, e.ownerID)
	digestA := "sha256:aaaa000000000000000000000000000000000000000000000000000000000000"
	digestB := "sha256:bbbb000000000000000000000000000000000000000000000000000000000000"
	versionA := e.seedVersion(fixture.appA, digestA)
	versionB := e.seedVersion(fixture.appB, digestB)
	fixture.releaseA1 = e.seedRelease(seedRelease{appID: fixture.appA, envID: fixture.envID, intent: "deploy",
		state: "succeeded", createdAt: e.now.Add(-6 * time.Hour), finishedAt: e.now.Add(-5 * time.Hour)},
		versionA, digestA)
	fixture.releaseA2 = e.seedRelease(seedRelease{appID: fixture.appA, envID: fixture.envID, intent: "deploy",
		state: "partial", createdAt: e.now.Add(-4 * time.Hour), finishedAt: e.now.Add(-3 * time.Hour)},
		versionA, digestA)
	fixture.releaseA3 = e.seedRelease(seedRelease{appID: fixture.appA, envID: fixture.envID, intent: "deploy",
		state: "deploying", createdAt: e.now.Add(-20 * time.Minute)}, versionA, digestA)
	fixture.releaseB1 = e.seedRelease(seedRelease{appID: fixture.appB, envID: fixture.envID, intent: "deploy",
		state: "failed", createdAt: e.now.Add(-5 * time.Hour), finishedAt: e.now.Add(-4 * time.Hour)},
		versionB, digestB)
	fixture.releaseB2 = e.seedRelease(seedRelease{appID: fixture.appB, envID: fixture.envID, intent: "rollback",
		state: "succeeded", createdAt: e.now.Add(-2 * time.Hour), finishedAt: e.now.Add(-1 * time.Hour)},
		versionB, digestB)
	// Active target and latest observed evidence: instance health is aggregated from persisted evidence without live cluster calls.
	e.execNoReturn(`INSERT INTO deployment_targets (workspace_id, app_id, environment_id, cluster_id,
		state, last_release_id, updated_at)
		VALUES ($1,$2,$3,$4,'succeeded',$5,$6)`,
		e.workspace, fixture.appA, fixture.envID, fixture.clusterID, fixture.releaseA1, e.now.Add(-5*time.Hour))
	evidence, _ := json.Marshal(map[string]any{"desired_replicas": 3, "ready_replicas": 2,
		"observed_at": e.now.Add(-5 * time.Hour).Format(time.RFC3339)})
	e.execNoReturn(`INSERT INTO release_targets (workspace_id, release_id, app_id, environment_id,
		cluster_id, namespace, state, health, replicas, evidence, updated_at)
		VALUES ($1,$2,$3,$4,$5,'podgents-staging','succeeded','ready',3,$6,$7)`,
		e.workspace, fixture.releaseA1, fixture.appA, fixture.envID, fixture.clusterID,
		evidence, e.now.Add(-5*time.Hour))
	return fixture
}

// roundOf returns the topic's current open round.
func (e *t16Env) roundOf(topicID string) string {
	e.t.Helper()
	var roundID string
	if err := e.pool.QueryRow(context.Background(),
		`SELECT id::text FROM topic_rounds WHERE workspace_id = $1 AND topic_id = $2 AND state = 'open'`,
		e.workspace, topicID).Scan(&roundID); err != nil {
		e.t.Fatalf("round of topic %s: %v", topicID, err)
	}
	return roundID
}

func (e *t16Env) statsWindow() (string, string) {
	return e.now.Add(-24 * time.Hour).Format(time.RFC3339),
		e.now.Add(time.Hour).Format(time.RFC3339)
}

func (e *t16Env) queryStats(token, path string) response {
	e.t.Helper()
	return e.request(http.MethodGet, path, token, nil)
}

func (e *t16Env) overview(token, extra string) map[string]any {
	e.t.Helper()
	from, to := e.statsWindow()
	resp := e.queryStats(token, "/api/v1/workspaces/"+e.workspace+"/stats/overview?from="+from+"&to="+to+extra)
	expectStatus(e.t, resp, http.StatusOK, "stats overview "+extra)
	return resp.body
}

func num(body map[string]any, path ...string) float64 {
	var current any = body
	for _, key := range path {
		object, ok := current.(map[string]any)
		if !ok {
			return -1
		}
		current = object[key]
	}
	value, ok := current.(float64)
	if !ok {
		return -1
	}
	return value
}

// TestStatsAggregationScopeAndDedup covers aggregation semantics and visibility scope.
func TestStatsAggregationScopeAndDedup(t *testing.T) {
	env := newT16Env(t)
	fixture := env.seedFixture()

	// --- Owner: sees everything, including private topics ---
	owner := env.overview(env.ownerToken, "")
	if got := num(owner, "runs", "total"); got != 5 {
		t.Fatalf("owner runs total = %v, want 5 (body %v)", got, owner["runs"])
	}
	if got := num(owner, "runs", "succeeded"); got != 3 {
		t.Fatalf("owner succeeded = %v, want 3", got)
	}
	if got := num(owner, "runs", "failed"); got != 1 {
		t.Fatalf("owner failed = %v, want 1", got)
	}
	if got := num(owner, "runs", "in_flight"); got != 1 {
		t.Fatalf("owner in_flight = %v, want 1", got)
	}
	if got := num(owner, "runs", "no_reply"); got != 1 {
		t.Fatalf("owner no_reply = %v, want 1", got)
	}
	if got := num(owner, "runs", "terminal"); got != 4 {
		t.Fatalf("owner terminal = %v, want 4 (in-flight must be excluded)", got)
	}
	if got := num(owner, "runs", "success_rate"); got != 75 {
		t.Fatalf("owner success rate = %v, want 75", got)
	}
	// Tokens: accumulated per attempt; cache is part of input and not added twice.
	ownerTokens := owner["runs"].(map[string]any)["tokens"].(map[string]any)
	if got := ownerTokens["input_including_cache"].(float64); got != 11600 {
		t.Fatalf("input tokens = %v, want 11600", got)
	}
	if got := ownerTokens["output"].(float64); got != 5300 {
		t.Fatalf("output tokens = %v, want 5300", got)
	}
	if got := ownerTokens["total"].(float64); got != 16900 {
		t.Fatalf("total tokens = %v, want 16900 (cache must not be added twice)", got)
	}
	if got := ownerTokens["cache_read"].(float64); got != 600 {
		t.Fatalf("cache read = %v, want 600", got)
	}
	if completeness := ownerTokens["completeness"].(string); completeness != "partial" {
		t.Fatalf("tokens completeness = %q, want partial (one attempt reported no usage)", completeness)
	}
	// Private-topic usage must be included in the owner's (participant) scope.
	if got := num(owner, "releases", "total"); got != 5 {
		t.Fatalf("owner releases total = %v, want 5", got)
	}
	if got := num(owner, "releases", "partial"); got != 1 {
		t.Fatalf("owner partial = %v, want 1", got)
	}
	if got := num(owner, "releases", "in_flight"); got != 1 {
		t.Fatalf("owner in_flight = %v, want 1", got)
	}
	if got := num(owner, "releases", "rollbacks"); got != 1 {
		t.Fatalf("owner rollbacks = %v, want 1", got)
	}
	if got := num(owner, "releases", "success_rate"); got != 50 {
		t.Fatalf("owner release success rate = %v, want 50 (2 of 4 terminal)", got)
	}

	// --- Member: delivery scope without app grants is no access, not zero ---
	outsider := env.overview(fixture.outsiderToken, "")
	scope := outsider["scope"].(map[string]any)
	if scope["delivery"].(string) != "no_app_access" {
		t.Fatalf("outsider delivery scope = %v, want no_app_access", scope["delivery"])
	}
	outsiderReleases := outsider["releases"].(map[string]any)
	if outsiderReleases["success_rate"] != nil {
		t.Fatalf("outsider success rate must be null, got %v", outsiderReleases["success_rate"])
	}
	if outsiderReleases["completeness"].(string) != "missing" {
		t.Fatalf("outsider releases completeness = %v, want missing", outsiderReleases["completeness"])
	}
	// Machines are not app-scoped: return real counts even without app grants, not zero.
	if got := num(outsider, "resources", "machines_total"); got != 2 {
		t.Fatalf("outsider machines total = %v, want 2 (machines are not app-scoped)", got)
	}
	if got := num(outsider, "resources", "machines_online"); got != 1 {
		t.Fatalf("outsider machines online = %v, want 1", got)
	}
	if outsider["resources"].(map[string]any)["instances"].(map[string]any)["total"] != nil {
		t.Fatalf("outsider instances must be null (app-scoped), got %v",
			outsider["resources"].(map[string]any)["instances"])
	}
	// Run stats for public topics remain visible.
	if got := num(outsider, "runs", "total"); got != 4 {
		t.Fatalf("outsider runs total = %v, want 4 (private topic excluded)", got)
	}
	if got := num(outsider, "runs", "tokens", "input_including_cache"); got != 1600 {
		t.Fatalf("outsider input tokens = %v, want 1600 (private usage must not leak)", got)
	}

	// --- Private-topic participant: can see the run, but not unauthorized apps ---
	participant := env.overview(fixture.participantToken, "")
	if got := num(participant, "runs", "total"); got != 5 {
		t.Fatalf("participant runs total = %v, want 5", got)
	}
	if got := num(participant, "runs", "tokens", "input_including_cache"); got != 11600 {
		t.Fatalf("participant input tokens = %v, want 11600", got)
	}
	// The member is granted only appA, so only appA's three releases are visible.
	if got := num(participant, "releases", "total"); got != 3 {
		t.Fatalf("participant releases total = %v, want 3 (only granted app)", got)
	}
	if got := num(participant, "releases", "success_rate"); got != 50 {
		t.Fatalf("participant release success rate = %v, want 50 (1 of 2 terminal)", got)
	}
	if scope := participant["scope"].(map[string]any)["delivery"].(string); scope != "authorized_apps" {
		t.Fatalf("participant delivery scope = %q, want authorized_apps", scope)
	}

	// --- Project filter: the same app belongs to two projects; workspace totals are not double-counted ---
	projectOne := env.overview(env.ownerToken, "&project_id="+fixture.project1)
	if got := num(projectOne, "releases", "total"); got != 3 {
		t.Fatalf("project1 releases = %v, want 3 (appA only)", got)
	}
	projectTwo := env.overview(env.ownerToken, "&project_id="+fixture.project2)
	if got := num(projectTwo, "releases", "total"); got != 3 {
		t.Fatalf("project2 releases = %v, want 3 (same app, counted per project)", got)
	}
	// The shared app counts once per project (3+3=6), but workspace totals count raw records once (5).
	sum := num(projectOne, "releases", "total") + num(projectTwo, "releases", "total")
	if sum != 6 {
		t.Fatalf("sum of project filters = %v, want 6 (shared app appears in both projects)", sum)
	}
	if spaceTotal := num(env.overview(env.ownerToken, ""), "releases", "total"); spaceTotal != 5 {
		t.Fatalf("space total = %v, want 5 (shared app counted once)", spaceTotal)
	}
	if got := num(projectOne, "runs", "total"); got != 4 {
		t.Fatalf("project1 runs = %v, want 4 (topics of project1 only)", got)
	}

	// --- Breakdown: row sums must not be treated as workspace totals ---
	from, to := env.statsWindow()
	breakdownResp := env.queryStats(env.ownerToken, "/api/v1/workspaces/"+env.workspace+
		"/stats/breakdown?from="+from+"&to="+to+"&dimension=agent")
	expectStatus(t, breakdownResp, http.StatusOK, "breakdown agent")
	rows, _ := breakdownResp.body["rows"].([]any)
	if len(rows) != 2 {
		t.Fatalf("agent rows = %d, want 2 (%s)", len(rows), breakdownResp.raw)
	}
	totalRuns := 0.0
	for _, raw := range rows {
		row := raw.(map[string]any)
		totalRuns += row["runs"].(float64)
		// Row terminal counts and success rates must match the overview: failures and unknown outcomes are both in the denominator.
		terminal := row["succeeded"].(float64) + row["failed"].(float64) + row["unknown"].(float64)
		if row["terminal"].(float64) != terminal {
			t.Fatalf("row %v terminal = %v, want %v", row["key"], row["terminal"], terminal)
		}
		if terminal > 0 && row["success_rate"] == nil {
			t.Fatalf("row %v has terminal runs but null success rate", row["key"])
		}
		if terminal == 0 && row["success_rate"] != nil {
			t.Fatalf("row %v has no terminal runs but a success rate", row["key"])
		}
	}
	if totalRuns != num(env.overview(env.ownerToken, ""), "runs", "total") {
		t.Fatalf("agent rows sum = %v, want space total", totalRuns)
	}

	toolResp := env.queryStats(env.ownerToken, "/api/v1/workspaces/"+env.workspace+
		"/stats/breakdown?from="+from+"&to="+to+"&dimension=tool")
	expectStatus(t, toolResp, http.StatusOK, "breakdown tool")
	toolRows, _ := toolResp.body["rows"].([]any)
	tools := map[string]float64{}
	for _, raw := range toolRows {
		row := raw.(map[string]any)
		tools[row["key"].(string)] = row["runs"].(float64)
	}
	// A queued run whose attempt was created on lease is also counted for that tool, since it is handled by that tool.
	if tools["claude-code"] != 4 || tools["codex"] != 1 {
		t.Fatalf("tool breakdown = %v, want claude-code=4 codex=1", tools)
	}

	// Environment breakdown for releases: terminal = succeeded + failed (failed includes partial); in-flight is separate.
	envResp := env.queryStats(env.ownerToken, "/api/v1/workspaces/"+env.workspace+
		"/stats/breakdown?from="+from+"&to="+to+"&dimension=environment")
	expectStatus(t, envResp, http.StatusOK, "breakdown environment")
	envRows, _ := envResp.body["rows"].([]any)
	if len(envRows) != 1 {
		t.Fatalf("environment rows = %d, want 1 (%s)", len(envRows), envResp.raw)
	}
	envRow := envRows[0].(map[string]any)
	if envRow["releases"].(float64) != 5 || envRow["terminal"].(float64) != 4 ||
		envRow["in_flight"].(float64) != 1 || envRow["rollbacks"].(float64) != 1 {
		t.Fatalf("environment row = %v, want releases=5 terminal=4 in_flight=1 rollbacks=1", envRow)
	}

	// --- Drilldown: private-topic runs do not appear in non-participants' lists ---
	runsResp := env.queryStats(fixture.outsiderToken, "/api/v1/workspaces/"+env.workspace+
		"/stats/runs?from="+from+"&to="+to)
	expectStatus(t, runsResp, http.StatusOK, "stats runs drilldown")
	if strings.Contains(string(runsResp.raw), fixture.runPrivate) {
		t.Fatal("private topic run must not appear in drilldown for non-participants")
	}
	if !strings.Contains(string(runsResp.raw), fixture.runNormal) {
		t.Fatal("visible run must appear in drilldown")
	}

	// Release drilldown includes only granted apps.
	releaseResp := env.queryStats(fixture.outsiderToken, "/api/v1/workspaces/"+env.workspace+
		"/stats/releases?from="+from+"&to="+to)
	expectStatus(t, releaseResp, http.StatusOK, "stats releases drilldown")
	if strings.Contains(string(releaseResp.raw), fixture.releaseA1) {
		t.Fatal("member without app grant must not see releases")
	}
	memberReleases := env.queryStats(fixture.memberToken, "/api/v1/workspaces/"+env.workspace+
		"/stats/releases?from="+from+"&to="+to)
	expectStatus(t, memberReleases, http.StatusOK, "member releases drilldown")
	if !strings.Contains(string(memberReleases.raw), fixture.releaseA1) ||
		strings.Contains(string(memberReleases.raw), fixture.releaseB1) {
		t.Fatalf("member must see granted app only: %s", memberReleases.raw)
	}
}

// TestZeroDenominatorAndRealZero covers empty denominators, unsampled values, and real zeros.
func TestZeroDenominatorAndRealZero(t *testing.T) {
	env := newT16Env(t)
	env.seedFixture()

	// Use a window with no runs: zero is a real value.
	from := env.now.Add(-240 * time.Hour).Format(time.RFC3339)
	to := env.now.Add(-200 * time.Hour).Format(time.RFC3339)
	resp := env.queryStats(env.ownerToken, "/api/v1/workspaces/"+env.workspace+
		"/stats/overview?from="+from+"&to="+to)
	expectStatus(t, resp, http.StatusOK, "empty window overview")
	if got := num(resp.body, "runs", "total"); got != 0 {
		t.Fatalf("empty window runs = %v, want 0", got)
	}
	if resp.body["runs"].(map[string]any)["success_rate"] != nil {
		t.Fatalf("empty window success rate must be null (zero denominator), got %v",
			resp.body["runs"].(map[string]any)["success_rate"])
	}
	tokens := resp.body["runs"].(map[string]any)["tokens"].(map[string]any)
	if tokens["total"].(float64) != 0 || tokens["completeness"].(string) != "complete" {
		t.Fatalf("empty window tokens = %v, want real 0 and complete", tokens)
	}
	if resp.body["releases"].(map[string]any)["success_rate"] != nil {
		t.Fatalf("empty window release success rate must be null, got %v",
			resp.body["releases"].(map[string]any)["success_rate"])
	}
	// No deployment targets are available for sampling: CPU/memory must be null with not_sampled, not zero.
	resources := resp.body["resources"].(map[string]any)
	if resources["cpu_cores_used"] != nil || resources["memory_bytes_used"] != nil {
		t.Fatalf("cpu/memory must be null without sample targets, got %v / %v",
			resources["cpu_cores_used"], resources["memory_bytes_used"])
	}
	if got, _ := resources["sample_reason"].(string); got != "not_sampled" {
		t.Fatalf("sample_reason = %q, want not_sampled", got)
	}
	if got := num(resp.body, "resources", "sample_targets_total"); got != 0 {
		t.Fatalf("sample targets total = %v, want 0", got)
	}
	if got := num(resp.body, "resources", "machines_total"); got != 2 {
		t.Fatalf("machines total = %v, want 2", got)
	}
	if got := num(resp.body, "resources", "machines_online"); got != 1 {
		t.Fatalf("machines online = %v, want 1 (heartbeat-derived)", got)
	}
	if got := num(resp.body, "resources", "instances", "total"); got != 3 {
		t.Fatalf("instances total = %v, want 3 from persisted evidence", got)
	}
	if got := num(resp.body, "resources", "instances", "healthy"); got != 2 {
		t.Fatalf("instances healthy = %v, want 2", got)
	}
}

// TestTimeSeriesTimezoneAndExport covers bucketing by display timezone with absolute
// boundaries, and CSV export that parses reliably and declares display language and timezone.
func TestTimeSeriesTimezoneAndExport(t *testing.T) {
	env := newT16Env(t)
	env.seedFixture()
	from, to := env.statsWindow()

	seriesResp := env.queryStats(env.ownerToken, "/api/v1/workspaces/"+env.workspace+
		"/stats/timeseries?from="+from+"&to="+to+"&bucket=day&tz=Asia/Shanghai")
	expectStatus(t, seriesResp, http.StatusOK, "timeseries")
	if tz := str(seriesResp.body, "timezone"); tz != "Asia/Shanghai" {
		t.Fatalf("timezone = %q", tz)
	}
	buckets, _ := seriesResp.body["buckets"].([]any)
	if len(buckets) == 0 {
		t.Fatal("timeseries must return buckets")
	}
	bucketRuns := 0.0
	first := buckets[0].(map[string]any)
	startUTC, err := time.Parse(time.RFC3339, first["start"].(string))
	if err != nil {
		t.Fatalf("bucket start must be an absolute instant: %v", err)
	}
	// Shanghai midnight is 16:00 UTC the previous day: buckets align to display timezone while boundaries are absolute.
	if startUTC.In(time.FixedZone("CST", 8*3600)).Hour() != 0 {
		t.Fatalf("bucket start must align to local midnight, got %v", startUTC)
	}
	for _, raw := range buckets {
		bucketRuns += raw.(map[string]any)["runs"].(float64)
	}
	if bucketRuns != 5 {
		t.Fatalf("bucket runs sum = %v, want 5 (no sample lost across buckets)", bucketRuns)
	}
	// Without tz, bucket by the user's saved timezone (the owner defaults to UTC), not the server's local timezone.
	defaultTz := env.queryStats(env.ownerToken, "/api/v1/workspaces/"+env.workspace+
		"/stats/timeseries?from="+from+"&to="+to)
	expectStatus(t, defaultTz, http.StatusOK, "timeseries default timezone")
	if tz := str(defaultTz.body, "timezone"); tz != "UTC" {
		t.Fatalf("default timezone = %q, want the user's saved timezone (UTC)", tz)
	}
	// Changing timezone must not change totals or absolute boundary order.
	newYork := env.queryStats(env.ownerToken, "/api/v1/workspaces/"+env.workspace+
		"/stats/timeseries?from="+from+"&to="+to+"&bucket=day&tz=America/New_York")
	expectStatus(t, newYork, http.StatusOK, "timeseries new york")
	newYorkRuns := 0.0
	for _, raw := range newYork.body["buckets"].([]any) {
		newYorkRuns += raw.(map[string]any)["runs"].(float64)
	}
	if newYorkRuns != bucketRuns {
		t.Fatalf("timezone must not change totals: %v vs %v", newYorkRuns, bucketRuns)
	}

	// CSV export: UTF-8 without BOM, stable headers, parseable values, language and timezone declared per row.
	exported := env.queryStats(env.ownerToken, "/api/v1/workspaces/"+env.workspace+
		"/stats/export?dataset=runs&format=csv&from="+from+"&to="+to+"&tz=Asia/Shanghai&lang=zh-CN")
	expectStatus(t, exported, http.StatusOK, "export runs")
	if !strings.HasPrefix(string(exported.raw), "run_id,") {
		t.Fatalf("csv must start with the stable header without BOM, got %q",
			string(exported.raw[:min(40, len(exported.raw))]))
	}
	if contentType := exported.headers.Get("Content-Type"); !strings.HasPrefix(contentType, "text/csv") {
		t.Fatalf("content type = %q", contentType)
	}
	if got := exported.headers.Get("X-PodGents-Display-Timezone"); got != "Asia/Shanghai" {
		t.Fatalf("display timezone header = %q", got)
	}
	if got := exported.headers.Get("X-PodGents-Display-Language"); got != "zh-CN" {
		t.Fatalf("display language header = %q", got)
	}
	if got := exported.headers.Get("X-PodGents-Export-Rows"); got != "5" {
		t.Fatalf("export rows header = %q, want 5", got)
	}
	if truncated := exported.headers.Get("X-PodGents-Export-Truncated"); truncated != "" {
		t.Fatalf("small export must not be marked truncated, got %q", truncated)
	}
	records, err := csv.NewReader(strings.NewReader(string(exported.raw))).ReadAll()
	if err != nil {
		t.Fatalf("csv must parse: %v", err)
	}
	if len(records) != 6 {
		t.Fatalf("csv rows = %d, want 5 data rows + header", len(records))
	}
	header := map[string]int{}
	for index, name := range records[0] {
		header[name] = index
	}
	for _, required := range []string{"run_id", "state", "state_label", "created_at_utc",
		"created_at_local", "input_tokens_including_cache", "usage_completeness",
		"display_language", "display_timezone"} {
		if _, ok := header[required]; !ok {
			t.Fatalf("csv header missing %q: %v", required, records[0])
		}
	}
	seenState := false
	for _, record := range records[1:] {
		if record[header["display_language"]] != "zh-CN" ||
			record[header["display_timezone"]] != "Asia/Shanghai" {
			t.Fatalf("row must declare language/timezone: %v", record)
		}
		if _, err := time.Parse("2006-01-02T15:04:05.000Z", record[header["created_at_utc"]]); err != nil {
			t.Fatalf("created_at_utc must be standard machine time: %v", err)
		}
		if label := record[header["state_label"]]; label == "" {
			t.Fatal("localized state label must not be empty")
		} else if label == "Succeeded" || label == "失败" {
			seenState = true
		}
	}
	if !seenState {
		t.Fatal("zh-CN labels expected in export")
	}

	// Missing translations fall back to English and are recorded in response headers; raw keys are not shown.
	fallback := env.queryStats(env.ownerToken, "/api/v1/workspaces/"+env.workspace+
		"/stats/export?dataset=releases&from="+from+"&to="+to+"&lang=fr")
	expectStatus(t, fallback, http.StatusOK, "export with unsupported language")
	if got := fallback.headers.Get("X-PodGents-Display-Language"); got != "en" {
		t.Fatalf("fallback language = %q, want en", got)
	}
	if missing := fallback.headers.Get("X-PodGents-I18n-Missing"); !strings.Contains(missing, "language@fr") {
		t.Fatalf("fallback must be recorded, header = %q", missing)
	}
	fallbackRows, err := csv.NewReader(strings.NewReader(string(fallback.raw))).ReadAll()
	if err != nil {
		t.Fatalf("fallback csv must parse: %v", err)
	}
	if len(fallbackRows) != 6 {
		t.Fatalf("release export rows = %d, want 5 data rows + header", len(fallbackRows))
	}
}

// TestRejectsBadInput covers parameter validation and workspace boundaries.
func TestRejectsBadInput(t *testing.T) {
	env := newT16Env(t)
	env.seedFixture()
	from, to := env.statsWindow()

	cases := []struct {
		name   string
		path   string
		expect string
	}{
		{name: "missing from", path: "/api/v1/workspaces/" + env.workspace + "/stats/overview?to=" + to,
			expect: "invalid_argument"},
		{name: "reversed window", path: "/api/v1/workspaces/" + env.workspace +
			"/stats/overview?from=" + to + "&to=" + from, expect: "invalid_argument"},
		{name: "local time string", path: "/api/v1/workspaces/" + env.workspace +
			"/stats/overview?from=2026-11-01T00:00:00&to=" + to, expect: "invalid_argument"},
		{name: "bad timezone", path: "/api/v1/workspaces/" + env.workspace +
			"/stats/timeseries?from=" + from + "&to=" + to + "&tz=Mars/Olympus", expect: "invalid_argument"},
		{name: "bad tool", path: "/api/v1/workspaces/" + env.workspace +
			"/stats/overview?from=" + from + "&to=" + to + "&tool=nonexistent-tool", expect: "invalid_argument"},
		{name: "bad dimension", path: "/api/v1/workspaces/" + env.workspace +
			"/stats/breakdown?from=" + from + "&to=" + to + "&dimension=topic", expect: "invalid_argument"},
		{name: "bad dataset", path: "/api/v1/workspaces/" + env.workspace +
			"/stats/export?dataset=everything&from=" + from + "&to=" + to, expect: "invalid_argument"},
		{name: "bad format", path: "/api/v1/workspaces/" + env.workspace +
			"/stats/export?dataset=runs&format=xlsx&from=" + from + "&to=" + to, expect: "invalid_argument"},
	}
	for _, testCase := range cases {
		resp := env.queryStats(env.ownerToken, testCase.path)
		if resp.status != http.StatusBadRequest {
			t.Fatalf("%s: status = %d, want 400 (%s)", testCase.name, resp.status, resp.raw)
		}
		expectCode(t, resp, testCase.expect, testCase.name)
	}

	// Members of other workspaces cannot see this workspace's stats.
	outsider := newT16Env(t)
	resp := outsider.queryStats(outsider.ownerToken, "/api/v1/workspaces/"+env.workspace+
		"/stats/overview?from="+from+"&to="+to)
	if resp.status != http.StatusForbidden {
		t.Fatalf("cross-workspace stats = %d, want 403 (%s)", resp.status, resp.raw)
	}
	expectCode(t, resp, "workspace_scope_mismatch", "cross workspace")
}

func min(left, right int) int {
	if left < right {
		return left
	}
	return right
}

var _ = fmt.Sprintf
