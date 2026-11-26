package httpapi_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// Build pagination and operations integration tests: real HTTP plus real PostgreSQL.
//
// Covers three behaviors clients rely on that unit tests cannot prove:
//  1. Bounded build/operation lists return real Has-More / Next-Cursor values, and cursors can page forward;
//  2. Build log windows explicitly report logs_truncated and log_next_before_seq, and log_before_seq can fetch older entries;
//  3. Explicit origin_run_id linking: visible runs in the same workspace can be linked; cross-workspace, missing, or malformed runs are rejected;
//     run details only aggregate linked builds from apps visible to the caller.

func (e *t13Env) seedQuery(sql string, args ...any) string {
	e.t.Helper()
	var id string
	if err := e.pool.QueryRow(context.Background(), sql, args...).Scan(&id); err != nil {
		e.t.Fatalf("seed sql failed: %v\n%s", err, sql)
	}
	return id
}

func (e *t13Env) seedExec(sql string, args ...any) {
	e.t.Helper()
	if _, err := e.pool.Exec(context.Background(), sql, args...); err != nil {
		e.t.Fatalf("seed sql failed: %v\n%s", err, sql)
	}
}

// seedVisibleRun creates a run visible to the owner in the given workspace (public topic plus real foreign-key chain).
func (e *t13Env) seedVisibleRun(workspaceID, ownerID, agentID string) string {
	e.t.Helper()
	topicID := e.seedQuery(`INSERT INTO topics (workspace_id, title, visibility, mode, owner_kind, owner_id,
		created_by, creator_kind, creator_id, started_at, started_by)
		VALUES ($1,$2,'public','directed','user',$3,$3,'user',$3,now(),$3) RETURNING id::text`,
		workspaceID, "build run "+uuid.NewString(), ownerID)
	roundID := e.seedQuery(`INSERT INTO topic_rounds (workspace_id, topic_id, state, mode)
		VALUES ($1,$2,'open','directed') RETURNING id::text`, workspaceID, topicID)
	workItemID := e.seedQuery(`INSERT INTO topic_work_items (workspace_id, topic_id, round_id, agent_id,
		source_event_key, input_watermark, origin_user_id, state)
		VALUES ($1,$2,$3,$4,$5,1,$6,'completed') RETURNING id::text`,
		workspaceID, topicID, roundID, agentID, "seed:"+uuid.NewString(), ownerID)
	now := time.Now().UTC()
	return e.seedQuery(`INSERT INTO runs (workspace_id, topic_id, round_id, agent_id, work_item_id,
		correlation_id, trigger, input_watermark, origin_user_id, config_version, state,
		attempt_count, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,'mention',1,$7,1,'succeeded',0,$8,$8) RETURNING id::text`,
		workspaceID, topicID, roundID, agentID, workItemID, "corr-"+uuid.NewString(), ownerID, now)
}

// seedAgentIn creates an execution agent (linked builds require the agent_id foreign key).
func (e *t13Env) seedAgentIn(workspaceID, machineID, ownerID string) string {
	e.t.Helper()
	return e.seedQuery(`INSERT INTO agents (workspace_id, name, visibility, machine_id, tool, created_by)
		VALUES ($1,$2,'private',$3,'claude-code',$4) RETURNING id::text`,
		workspaceID, "build agent "+uuid.NewString()[:8], machineID, ownerID)
}

func TestBuildPaginationAndLogWindow(t *testing.T) {
	env := newAppEnv(t, "podgents_build_it")
	ownerToken, workspaceID, ownerID := env.bootstrap("buildpag")
	machineID, _ := env.enrollMachine(workspaceID, ownerToken, "s6-build")
	env.setBuildTarget(ownerToken, workspaceID, "", machineID)
	created := env.createGitApp(ownerToken, workspaceID, "build-app")
	expectStatus(t, created, http.StatusCreated, "create app")
	appID := str(created.body, "id")
	buildsPath := "/api/v1/workspaces/" + workspaceID + "/apps/" + appID + "/builds"

	var buildIDs []string
	for index := 0; index < 3; index++ {
		queued := env.request(http.MethodPost, buildsPath, ownerToken, map[string]any{})
		expectStatus(t, queued, http.StatusAccepted, "queue build")
		buildIDs = append(buildIDs, str(queued.body, "id"))
	}

	// Bounded list: even the default 50-item page must report a real Has-More value rather than treating "not returned" as "no more".
	full := env.request(http.MethodGet, buildsPath, ownerToken, nil)
	expectStatus(t, full, http.StatusOK, "list builds")
	var all []map[string]any
	if err := json.Unmarshal(full.raw, &all); err != nil {
		t.Fatalf("decode builds: %v", err)
	}
	if len(all) != 3 {
		t.Fatalf("builds = %d, want 3 (%s)", len(all), full.raw)
	}
	if got := full.headers.Get("X-PodGents-Has-More"); got != "false" {
		t.Fatalf("default page has-more = %q, want false", got)
	}

	first := env.request(http.MethodGet, buildsPath+"?limit=2", ownerToken, nil)
	expectStatus(t, first, http.StatusOK, "first build page")
	if first.headers.Get("X-PodGents-Has-More") != "true" {
		t.Fatalf("first page has-more = %q", first.headers.Get("X-PodGents-Has-More"))
	}
	cursor := first.headers.Get("X-PodGents-Next-Cursor")
	if cursor == "" {
		t.Fatal("first page must carry X-PodGents-Next-Cursor")
	}
	second := env.request(http.MethodGet, buildsPath+"?limit=2&cursor="+cursor, ownerToken, nil)
	expectStatus(t, second, http.StatusOK, "second build page")
	var secondPage []map[string]any
	if err := json.Unmarshal(second.raw, &secondPage); err != nil {
		t.Fatalf("decode second page: %v", err)
	}
	if len(secondPage) != 1 {
		t.Fatalf("second page items = %d, want 1 (%s)", len(secondPage), second.raw)
	}
	if second.headers.Get("X-PodGents-Has-More") != "false" {
		t.Fatalf("last page has-more = %q", second.headers.Get("X-PodGents-Has-More"))
	}
	invalid := env.request(http.MethodGet, buildsPath+"?cursor=not-a-cursor", ownerToken, nil)
	expectStatus(t, invalid, http.StatusBadRequest, "invalid cursor must fail closed")
	expectCode(t, invalid, "invalid_argument", "invalid cursor code")

	// Log window: explicit truncation and paging to older entries.
	buildID := buildIDs[0]
	for seq := 1; seq <= 3; seq++ {
		env.seedExec(`INSERT INTO app_build_logs (build_id, seq, at, level, stage, message)
			VALUES ($1,$2,$3,'info','building',$4)`, buildID, seq, time.Now().UTC(), "line")
	}
	window := env.request(http.MethodGet, buildsPath+"/"+buildID+"?log_limit=2", ownerToken, nil)
	expectStatus(t, window, http.StatusOK, "build detail with log window")
	if window.body["logs_truncated"] != true {
		t.Fatalf("logs_truncated = %v, want true (%s)", window.body["logs_truncated"], window.raw)
	}
	next, ok := window.body["log_next_before_seq"].(float64)
	if !ok || next <= 0 {
		t.Fatalf("log_next_before_seq = %v (%s)", window.body["log_next_before_seq"], window.raw)
	}
	older := env.request(http.MethodGet, buildsPath+"/"+buildID+
		"?log_limit=2&log_before_seq="+strconv.FormatInt(int64(next), 10), ownerToken, nil)
	expectStatus(t, older, http.StatusOK, "older log window")
	logs, _ := older.body["logs"].([]any)
	if len(logs) != 1 {
		t.Fatalf("older window lines = %d, want 1 (%s)", len(logs), older.raw)
	}
	if older.body["logs_truncated"] != false {
		t.Fatalf("last log window must not claim truncation: %s", older.raw)
	}
	badSeq := env.request(http.MethodGet, buildsPath+"/"+buildID+"?log_before_seq=-1", ownerToken, nil)
	expectStatus(t, badSeq, http.StatusBadRequest, "invalid log_before_seq")
	// log_limit fails closed like log_before_seq: invalid or out-of-range values do not silently fall back to defaults.
	for _, bad := range []string{"0", "1001", "abc"} {
		invalidLimit := env.request(http.MethodGet, buildsPath+"/"+buildID+"?log_limit="+bad, ownerToken, nil)
		expectStatus(t, invalidLimit, http.StatusBadRequest, "invalid log_limit "+bad)
	}

	_ = ownerID
}

func TestOriginRunLinkAndArtifacts(t *testing.T) {
	env := newAppEnv(t, "podgents_buildart_it")
	ownerToken, workspaceID, ownerID := env.bootstrap("buildart")
	machineID, _ := env.enrollMachine(workspaceID, ownerToken, "s6-art")
	env.setBuildTarget(ownerToken, workspaceID, "", machineID)
	created := env.createGitApp(ownerToken, workspaceID, "build-art")
	expectStatus(t, created, http.StatusCreated, "create app")
	appID := str(created.body, "id")
	buildsPath := "/api/v1/workspaces/" + workspaceID + "/apps/" + appID + "/builds"

	agentID := env.seedAgentIn(workspaceID, machineID, ownerID)
	runID := env.seedVisibleRun(workspaceID, ownerID, agentID)

	linked := env.request(http.MethodPost, buildsPath, ownerToken, map[string]any{"origin_run_id": runID})
	expectStatus(t, linked, http.StatusAccepted, "queue build with origin run")
	if str(linked.body, "origin_run_id") != runID {
		t.Fatalf("build origin_run_id = %s, want %s", linked.raw, runID)
	}

	// Run detail aggregation: linked builds from apps visible to the caller appear in artifacts.
	detail := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/runs/"+runID, ownerToken, nil)
	expectStatus(t, detail, http.StatusOK, "run detail")
	artifacts, _ := detail.body["artifacts"].([]any)
	if len(artifacts) != 1 {
		t.Fatalf("run artifacts = %d, want 1 (%s)", len(artifacts), detail.raw)
	}
	artifact, _ := artifacts[0].(map[string]any)
	if artifact["origin_run_id"] != runID || artifact["app_id"] != appID {
		t.Fatalf("artifact = %v", artifact)
	}

	// Retry reuses the same parameter snapshot and explicit origin_run_id, so the artifact stays linked to the source run.
	retried := env.request(http.MethodPost, buildsPath+"/"+str(linked.body, "id")+"/retry", ownerToken, nil)
	expectStatus(t, retried, http.StatusAccepted, "retry linked build")
	if str(retried.body, "origin_run_id") != runID {
		t.Fatalf("retried build origin_run_id = %s, want %s", retried.raw, runID)
	}
	afterRetry := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/runs/"+runID, ownerToken, nil)
	expectStatus(t, afterRetry, http.StatusOK, "run detail after retry")
	retriedArtifacts, _ := afterRetry.body["artifacts"].([]any)
	if len(retriedArtifacts) != 2 {
		t.Fatalf("run artifacts after retry = %d, want 2 (%s)", len(retriedArtifacts), afterRetry.raw)
	}

	// Members without app authorization can see the run but not its app builds (run visibility does not leak app data).
	memberRegistered := env.request(http.MethodPost, "/api/v1/auth/register", "",
		authBody("build-member@example.dev", "correct horse battery", "成员"))
	expectStatus(t, memberRegistered, http.StatusCreated, "register member")
	memberToken := str(memberRegistered.body, "token")
	joined := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/invitations", ownerToken,
		map[string]any{"email": "build-member@example.dev", "role": "member"})
	expectStatus(t, joined, http.StatusCreated, "invite member")
	accepted := env.request(http.MethodPost, "/api/v1/auth/invitations/accept", memberToken,
		map[string]any{"token": str(joined.body, "token")})
	expectStatus(t, accepted, http.StatusCreated, "accept invitation")
	memberDetail := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/runs/"+runID, memberToken, nil)
	expectStatus(t, memberDetail, http.StatusOK, "member run detail")
	if items, _ := memberDetail.body["artifacts"].([]any); len(items) != 0 {
		t.Fatalf("member without app authorization must not see artifacts: %s", memberDetail.raw)
	}

	// Negative cases: missing and malformed run IDs are rejected without storing a fake link.
	missing := env.request(http.MethodPost, buildsPath, ownerToken,
		map[string]any{"origin_run_id": uuid.NewString()})
	expectStatus(t, missing, http.StatusNotFound, "unknown origin run")
	malformed := env.request(http.MethodPost, buildsPath, ownerToken,
		map[string]any{"origin_run_id": "not-a-uuid"})
	expectStatus(t, malformed, http.StatusBadRequest, "malformed origin run")

	// Negative case: runs from another workspace cannot be linked even when the ID exists.
	second := env.request(http.MethodPost, "/api/v1/workspaces", ownerToken,
		map[string]any{"name": "build-art-other"})
	expectStatus(t, second, http.StatusCreated, "create second workspace")
	otherWorkspace := str(second.body, "id")
	otherMachine, _ := env.enrollMachine(otherWorkspace, ownerToken, "s6-art-2")
	otherAgent := env.seedAgentIn(otherWorkspace, otherMachine, ownerID)
	otherRun := env.seedVisibleRun(otherWorkspace, ownerID, otherAgent)
	crossSpace := env.request(http.MethodPost, buildsPath, ownerToken,
		map[string]any{"origin_run_id": otherRun})
	expectStatus(t, crossSpace, http.StatusNotFound, "cross workspace origin run")

	// origin_run_id remains optional when omitted: legacy behavior is unchanged and no link is guessed from timestamps.
	plain := env.request(http.MethodPost, buildsPath, ownerToken, map[string]any{})
	expectStatus(t, plain, http.StatusAccepted, "queue build without origin run")
	if str(plain.body, "origin_run_id") != "" {
		t.Fatalf("build must not invent an origin run: %s", plain.raw)
	}
}

func TestOperationListPagination(t *testing.T) {
	env := newAppEnv(t, "podgents_buildops_it")
	ownerToken, workspaceID, _ := env.bootstrap("buildops")
	machineID, _ := env.enrollMachine(workspaceID, ownerToken, "s6-ops")
	fake := newFakeKube(t)
	fake.allowAllRequired()
	// Each adoption creates one infrastructure operation, verifying pagination headers and cursors for the bounded list.
	first := env.adoptCluster(ownerToken, workspaceID, "s6-c1", fake)
	second := env.adoptCluster(ownerToken, workspaceID, "s6-c2", fake)
	env.createEnvironment(ownerToken, workspaceID, "staging", first)
	_ = machineID

	operations := "/api/v1/workspaces/" + workspaceID + "/infra-operations"
	page := env.request(http.MethodGet, operations+"?limit=1", ownerToken, nil)
	expectStatus(t, page, http.StatusOK, "list operations")
	if page.headers.Get("X-PodGents-Has-More") != "true" {
		t.Fatalf("first operation page has-more = %q", page.headers.Get("X-PodGents-Has-More"))
	}
	cursor := page.headers.Get("X-PodGents-Next-Cursor")
	if cursor == "" {
		t.Fatal("first operation page must carry a cursor")
	}
	rest := env.request(http.MethodGet, operations+"?limit=1&cursor="+cursor, ownerToken, nil)
	expectStatus(t, rest, http.StatusOK, "second operation page")
	if rest.headers.Get("X-PodGents-Has-More") != "false" {
		t.Fatalf("last operation page has-more = %q", rest.headers.Get("X-PodGents-Has-More"))
	}
	var items []map[string]any
	if err := json.Unmarshal(rest.raw, &items); err != nil || len(items) != 1 {
		t.Fatalf("operations = %d err=%v (%s)", len(items), err, rest.raw)
	}
	clusterID := items[0]["cluster_id"]
	if clusterID != first && clusterID != second {
		t.Fatalf("operation cluster = %v, want %s or %s", clusterID, first, second)
	}
}

// TestBuildOriginRunFilter covers the full read path for explicit origin_run_id filtering: run detail artifacts include only the latest 50, so older entries are read by app and origin_run_id; invalid filter values fail closed.
func TestBuildOriginRunFilter(t *testing.T) {
	env := newAppEnv(t, "podgents_release_origin_it")
	ownerToken, workspaceID, ownerID := env.bootstrap("releaseorigin")
	machineID, _ := env.enrollMachine(workspaceID, ownerToken, "s7-origin")
	env.setBuildTarget(ownerToken, workspaceID, "", machineID)
	created := env.createGitApp(ownerToken, workspaceID, "release-origin-app")
	expectStatus(t, created, http.StatusCreated, "create app")
	appID := str(created.body, "id")
	buildsPath := "/api/v1/workspaces/" + workspaceID + "/apps/" + appID + "/builds"

	agentID := env.seedAgentIn(workspaceID, machineID, ownerID)
	runA := env.seedVisibleRun(workspaceID, ownerID, agentID)
	runB := env.seedVisibleRun(workspaceID, ownerID, agentID)
	for _, runID := range []string{runA, runB, runA} {
		linked := env.request(http.MethodPost, buildsPath, ownerToken, map[string]any{"origin_run_id": runID})
		expectStatus(t, linked, http.StatusAccepted, "queue linked build")
	}

	filtered := env.request(http.MethodGet, buildsPath+"?origin_run_id="+runA+"&limit=1", ownerToken, nil)
	expectStatus(t, filtered, http.StatusOK, "filter builds by origin run")
	var items []map[string]any
	if err := json.Unmarshal(filtered.raw, &items); err != nil {
		t.Fatalf("decode filtered builds: %v", err)
	}
	if len(items) != 1 || items[0]["origin_run_id"] != runA {
		t.Fatalf("filtered builds = %v (%s)", items, filtered.raw)
	}
	if filtered.headers.Get("X-PodGents-Has-More") != "true" {
		t.Fatalf("filtered page has-more = %q, want true", filtered.headers.Get("X-PodGents-Has-More"))
	}
	second := env.request(http.MethodGet, buildsPath+"?origin_run_id="+runA+"&limit=1&cursor="+
		filtered.headers.Get("X-PodGents-Next-Cursor"), ownerToken, nil)
	expectStatus(t, second, http.StatusOK, "second filtered page")
	var secondItems []map[string]any
	if err := json.Unmarshal(second.raw, &secondItems); err != nil {
		t.Fatalf("decode second filtered page: %v", err)
	}
	if len(secondItems) != 1 || secondItems[0]["origin_run_id"] != runA {
		t.Fatalf("second filtered page = %v (%s)", secondItems, second.raw)
	}
	if second.headers.Get("X-PodGents-Has-More") != "false" {
		t.Fatalf("second filtered page has-more = %q, want false", second.headers.Get("X-PodGents-Has-More"))
	}
	invalid := env.request(http.MethodGet, buildsPath+"?origin_run_id=not-a-uuid", ownerToken, nil)
	expectStatus(t, invalid, http.StatusBadRequest, "invalid origin_run_id filter")
	expectCode(t, invalid, "invalid_argument", "invalid origin_run_id code")

	// Technical limit: out-of-range windows must fail explicitly, not cap the value and silently drop data.
	cursor := base64.RawURLEncoding.EncodeToString([]byte("v1:" + strconv.Itoa(9999)))
	over := env.request(http.MethodGet, buildsPath+"?limit=200&cursor="+cursor, ownerToken, nil)
	expectStatus(t, over, http.StatusBadRequest, "window beyond technical limit")
	expectCode(t, over, "invalid_argument", "window exceeded code")
	if !strings.Contains(string(over.raw), `"reason":"window_exceeded"`) {
		t.Fatalf("window error must explain the boundary: %s", over.raw)
	}
}

// TestRunDetailResultMessage verifies historical replies remain reachable: the reply ID is read directly, independent of the 200-message window.
func TestRunDetailResultMessage(t *testing.T) {
	env := newAppEnv(t, "podgents_release_msg_it")
	ownerToken, workspaceID, ownerID := env.bootstrap("releasemsg")
	machineID, _ := env.enrollMachine(workspaceID, ownerToken, "s7-msg")
	agentID := env.seedAgentIn(workspaceID, machineID, ownerID)
	runID := env.seedVisibleRun(workspaceID, ownerID, agentID)
	topicID := env.seedQuery(`SELECT topic_id::text FROM runs WHERE workspace_id=$1 AND id=$2`, workspaceID, runID)

	env.seedExec(`INSERT INTO topic_messages (workspace_id, topic_id, sequence, author_kind, author_id,
		body_format, body, state, created_at)
		SELECT $1, $2, g, 'agent', $3, 'markdown', 'm' || g, 'delivered', now()
		FROM generate_series(1, 220) AS g`, workspaceID, topicID, agentID)
	replyID := env.seedQuery(`SELECT id::text FROM topic_messages
		WHERE workspace_id=$1 AND topic_id=$2 AND sequence=1`, workspaceID, topicID)
	env.seedExec(`UPDATE runs SET result_message_id=$3 WHERE workspace_id=$1 AND id=$2`,
		workspaceID, runID, replyID)

	detail := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/runs/"+runID, ownerToken, nil)
	expectStatus(t, detail, http.StatusOK, "run detail")
	reply, ok := detail.body["result_message"].(map[string]any)
	if !ok {
		t.Fatalf("result_message missing: %s", detail.raw)
	}
	if reply["id"] != replyID || reply["sequence"] != float64(1) || reply["body"] != "m1" {
		t.Fatalf("result_message = %v", reply)
	}
}

// TestOperationFilterRejectsInvalidCluster verifies invalid filters do not become 500s: a non-UUID cluster_id returns 400 invalid_argument instead of failing SQL casting.
func TestOperationFilterRejectsInvalidCluster(t *testing.T) {
	env := newAppEnv(t, "podgents_release_opfilter_it")
	ownerToken, workspaceID, _ := env.bootstrap("releaseops")
	path := "/api/v1/workspaces/" + workspaceID + "/infra-operations"

	invalid := env.request(http.MethodGet, path+"?cluster_id=not-a-uuid", ownerToken, nil)
	expectStatus(t, invalid, http.StatusBadRequest, "invalid cluster filter")
	expectCode(t, invalid, "invalid_argument", "invalid cluster filter code")

	empty := env.request(http.MethodGet, path+"?cluster_id="+uuid.NewString(), ownerToken, nil)
	expectStatus(t, empty, http.StatusOK, "unknown but valid cluster filter")
	if empty.headers.Get("X-PodGents-Has-More") != "false" {
		t.Fatalf("empty filter has-more = %q", empty.headers.Get("X-PodGents-Has-More"))
	}
}
