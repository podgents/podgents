package httpapi_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/topic"
)

// TestProjectLeadModeEndToEnd exercises the full Lead Agent project lifecycle against PostgreSQL:
// lead room provisioning & visibility exclusion, task DAG validation, cycle rejection,
// dependency & parallel concurrency dispatch guards, least-privilege worker reporting,
// automatic Lead wake-ups with loop prevention, and paused-project suppression.
func TestProjectLeadModeEndToEnd(t *testing.T) {
	env := newGovernanceTestEnv(t, "podgents_project_lead_e2e")
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	env.pub.Observers = append(env.pub.Observers,
		topic.NewSubtopicNotifier(env.server.Topics, logger),
		topic.NewRunNoticeObserver(env.server.Topics, logger),
	)

	ownerToken, _, wsID := env.registerAndWorkspace("lead-owner@example.dev", "LeadOwner", "LeadWS")
	base := "/api/v1/workspaces/" + wsID
	machineID, machineToken := env.enrollMachine(ownerToken, wsID, "lead-box")

	createAgent := func(name string, perms []string) string {
		resp := env.req(http.MethodPost, base+"/agents", ownerToken, map[string]any{
			"name": name, "visibility": "public", "machine_id": machineID, "tool": "claude-code", "enabled": true,
		})
		expectStatus(t, resp, http.StatusCreated, "create "+name)
		id := str(resp.body, "id")
		grant := env.req(http.MethodPut, base+"/agents/"+id+"/permissions", ownerToken, map[string]any{
			"permission_points": perms,
		})
		expectStatus(t, grant, http.StatusOK, "grant "+name)
		return id
	}

	leadID := createAgent("LeadBot", []string{
		string(v1.PermTopicMessage), string(v1.PermProjectRead), string(v1.PermProjectManage),
	})
	// Worker intentionally has only PermTopicMessage + PermProjectRead (no PermProjectManage).
	workerID := createAgent("WorkerBot", []string{
		string(v1.PermTopicMessage), string(v1.PermProjectRead),
	})
	reviewerID := createAgent("ReviewBot", []string{
		string(v1.PermTopicMessage), string(v1.PermProjectRead),
	})

	// 1. Create a Lead-led project and verify project_lead topic provisioning and exclusion from standard topic list.
	projResp := env.req(http.MethodPost, base+"/projects", ownerToken, map[string]any{
		"name":               "Payment Platform",
		"description":        "Core checkout and invoicing.",
		"key":                "pay",
		"status":             "active",
		"lead_agent_id":      leadID,
		"dispatch_mode":      "review_before_dispatch",
		"brief":              "All endpoints must support idempotency keys.",
		"max_parallel_tasks": 1,
		"repositories": []map[string]any{
			{"name": "payments", "url": "https://github.com/acme/payments", "default_branch": "main"},
		},
		"members": []map[string]any{
			{"agent_id": workerID, "role": "worker"},
			{"agent_id": reviewerID, "role": "reviewer"},
		},
	})
	expectStatus(t, projResp, http.StatusCreated, "create lead project")
	projectID := str(projResp.body, "id")
	leadTopicID := str(projResp.body, "lead_topic_id")
	if str(projResp.body, "key") != "PAY" {
		t.Fatalf("expected normalized key PAY, got %s", projResp.raw)
	}
	if leadTopicID == "" {
		t.Fatalf("expected lead_topic_id to be provisioned: %s", projResp.raw)
	}

	topicsList := env.req(http.MethodGet, base+"/topics", ownerToken, nil)
	expectStatus(t, topicsList, http.StatusOK, "list standard topics")
	for _, raw := range sliceOf(topicsList.body["items"]) {
		item, _ := raw.(map[string]any)
		if str(item, "id") == leadTopicID {
			t.Fatalf("project_lead topic must not appear in default standard topic list")
		}
	}

	// Posting in the Lead Room without @mention directly enqueues a Lead run with project context injected.
	kickoff := env.req(http.MethodPost, base+"/topics/"+leadTopicID+"/messages", ownerToken, map[string]any{
		"body_format": "markdown",
		"body":        "Break down invoice export into schema and API tasks.",
	})
	expectStatus(t, kickoff, http.StatusOK, "post in lead room")

	claimLead := env.req(http.MethodPost, "/api/v1/machines/runs/claim", machineToken, map[string]any{
		"daemon_instance": "lead-daemon", "capacity": 1,
	})
	expectStatus(t, claimLead, http.StatusOK, "claim lead run")
	leadLease, _ := claimLead.body["lease"].(map[string]any)
	if leadLease == nil || str(leadLease, "agent_id") != leadID {
		t.Fatalf("expected LeadBot lease without @mention, got %s", claimLead.raw)
	}
	leadRunID := str(leadLease, "run_id")
	leadRunToken := str(leadLease, "run_token")
	leadPrompt := str(leadLease, "dynamic_context")
	for _, want := range []string{"Payment Platform", "[PAY]", "All endpoints must support idempotency keys.", "WorkerBot", "先确认后派发模式"} {
		if !strings.Contains(leadPrompt, want) {
			t.Fatalf("lead dynamic_context missing %q:\n%s", want, leadPrompt)
		}
	}

	// 2. Create tasks with DAG dependency and test cycle rejection.
	t1Resp := env.req(http.MethodPost, base+"/projects/"+projectID+"/tasks", ownerToken, map[string]any{
		"title":         "Add invoice schema",
		"spec":          "Create invoices table and indexes.",
		"status":        "todo",
		"priority":      "high",
		"assignee_kind": "agent",
		"assignee_id":   workerID,
		"reviewer_kind": "agent",
		"reviewer_id":   reviewerID,
	})
	expectStatus(t, t1Resp, http.StatusCreated, "create task 1")
	task1ID := str(t1Resp.body, "id")
	if str(t1Resp.body, "key") != "PAY-1" || t1Resp.body["ready"] != true {
		t.Fatalf("expected PAY-1 ready=true, got %s", t1Resp.raw)
	}

	t2Resp := env.req(http.MethodPost, base+"/projects/"+projectID+"/tasks", ownerToken, map[string]any{
		"title":         "Expose invoice API",
		"spec":          "Implement GET /invoices.",
		"status":        "todo",
		"priority":      "medium",
		"assignee_kind": "agent",
		"assignee_id":   workerID,
		"depends_on":    []string{task1ID},
	})
	expectStatus(t, t2Resp, http.StatusCreated, "create task 2")
	task2ID := str(t2Resp.body, "id")
	if str(t2Resp.body, "key") != "PAY-2" || t2Resp.body["ready"] != false {
		t.Fatalf("expected PAY-2 ready=false, got %s", t2Resp.raw)
	}

	// Cycle PAY-1 -> PAY-2 -> PAY-1 must be rejected.
	cycleResp := env.req(http.MethodPatch, base+"/projects/"+projectID+"/tasks/"+task1ID, ownerToken, map[string]any{
		"depends_on": []string{task2ID},
	})
	expectStatus(t, cycleResp, http.StatusBadRequest, "reject dependency cycle")

	// Independent task PAY-3 to exercise max_parallel_tasks=1 guard.
	t3Resp := env.req(http.MethodPost, base+"/projects/"+projectID+"/tasks", ownerToken, map[string]any{
		"title":         "Add metrics dashboard",
		"status":        "todo",
		"assignee_kind": "agent",
		"assignee_id":   workerID,
	})
	expectStatus(t, t3Resp, http.StatusCreated, "create task 3")
	task3ID := str(t3Resp.body, "id")

	// 3. Dispatch guards: unmet dependency blocked; ready task dispatches; concurrency cap blocks extra dispatch.
	blockedDispatch := env.req(http.MethodPost, base+"/projects/"+projectID+"/tasks/"+task2ID+"/dispatch", ownerToken, map[string]any{})
	expectStatus(t, blockedDispatch, http.StatusConflict, "block dispatch with unmet dependency")

	disp1 := env.req(http.MethodPost, base+"/projects/"+projectID+"/tasks/"+task1ID+"/dispatch", ownerToken, map[string]any{})
	expectStatus(t, disp1, http.StatusOK, "dispatch task 1")
	task1TopicID := str(disp1.body, "topic_id")
	if task1TopicID == "" || str(disp1.body, "status") != "in_progress" {
		t.Fatalf("expected PAY-1 in_progress with topic_id, got %s", disp1.raw)
	}

	// Parallel limit is 1, so dispatching PAY-3 now must return 409 Conflict.
	capDispatch := env.req(http.MethodPost, base+"/projects/"+projectID+"/tasks/"+task3ID+"/dispatch", ownerToken, map[string]any{})
	expectStatus(t, capDispatch, http.StatusConflict, "block dispatch at max_parallel_tasks")

	finishLease := func(lease map[string]any, daemonInstance, reply string) {
		t.Helper()
		runID := str(lease, "run_id")
		attemptID := str(lease, "attempt_id")
		sessReuse, dirReuse := "new", "new"
		sessRef := "sess-" + runID
		if avail, _ := lease["session_available"].(bool); avail && str(lease, "session_ref") != "" {
			sessReuse, dirReuse = "resumed", "resumed"
			sessRef = str(lease, "session_ref")
		}
		start := env.req(http.MethodPost, "/api/v1/machines/runs/"+runID+"/started", machineToken, map[string]any{
			"attempt_id": attemptID, "daemon_instance": daemonInstance,
			"tool": "claude-code", "tool_version": "1.0.0",
			"session_reuse": sessReuse, "dir_reuse": dirReuse,
			"session_ref": sessRef, "dir_ref": str(lease, "dir_ref"),
			"started_at": time.Now().UTC().Format(time.RFC3339),
		})
		expectStatus(t, start, http.StatusOK, "start run "+runID)
		res := env.req(http.MethodPost, "/api/v1/machines/runs/"+runID+"/result", machineToken, map[string]any{
			"attempt_id": attemptID, "daemon_instance": daemonInstance,
			"state": "succeeded", "outcome": "replied", "duration_ms": 100,
			"session_ref": sessRef, "dir_ref": str(lease, "dir_ref"),
			"reply": map[string]any{"body_format": "markdown", "body": reply},
		})
		expectStatus(t, res, http.StatusOK, "finish run "+runID)
	}

	// Finish Lead's initial run so we can cleanly claim WorkerBot's run and later observe Lead auto-wakeup.
	finishLease(leadLease, "lead-daemon", "Planned tasks")
	_ = leadRunID

	// Claim WorkerBot's dispatched run and verify injected task context.
	claimWorker := env.req(http.MethodPost, "/api/v1/machines/runs/claim", machineToken, map[string]any{
		"daemon_instance": "worker-daemon", "capacity": 1,
	})
	expectStatus(t, claimWorker, http.StatusOK, "claim worker run")
	workerLease, _ := claimWorker.body["lease"].(map[string]any)
	if workerLease == nil || str(workerLease, "agent_id") != workerID {
		t.Fatalf("expected WorkerBot lease, got %s", claimWorker.raw)
	}
	workerRunToken := str(workerLease, "run_token")
	workerPrompt := str(workerLease, "dynamic_context")
	for _, want := range []string{"PAY-1", "Add invoice schema", "All endpoints must support idempotency keys.", "podgents project task report " + projectID + " " + task1ID} {
		if !strings.Contains(workerPrompt, want) {
			t.Fatalf("worker dynamic_context missing %q:\n%s", want, workerPrompt)
		}
	}

	// 4. Least-privilege Worker report wakes LeadBot in lead_topic_id.
	reportResp := env.req(http.MethodPost, base+"/projects/"+projectID+"/tasks/"+task1ID+"/report", workerRunToken, map[string]any{
		"status":         "in_review",
		"branch":         "feat/invoice-schema",
		"pr_url":         "https://github.com/acme/payments/pull/10",
		"result_summary": "Migration and tests ready.",
	})
	expectStatus(t, reportResp, http.StatusOK, "worker reports in_review")
	if str(reportResp.body, "status") != "in_review" || str(reportResp.body, "branch") != "feat/invoice-schema" {
		t.Fatalf("unexpected report response: %s", reportResp.raw)
	}
	finishLease(workerLease, "worker-daemon", "Reported in_review")

	// LeadBot should now be woken by the system notice.
	claimLeadWake := env.req(http.MethodPost, "/api/v1/machines/runs/claim", machineToken, map[string]any{
		"daemon_instance": "lead-daemon", "capacity": 1,
	})
	expectStatus(t, claimLeadWake, http.StatusOK, "claim lead wakeup run")
	wakeLease, _ := claimLeadWake.body["lease"].(map[string]any)
	if wakeLease == nil || str(wakeLease, "agent_id") != leadID {
		t.Fatalf("expected LeadBot wakeup lease after worker report, got %s", claimLeadWake.raw)
	}
	wakeRunToken := str(wakeLease, "run_token")
	if wakeRunToken == "" {
		wakeRunToken = leadRunToken
	}

	// 5. Loop prevention: LeadBot marking PAY-1 done must NOT post a new self-wake notice or re-enqueue itself.
	countTopicMsgs := func(topicID string) int {
		t.Helper()
		resp := env.req(http.MethodGet, base+"/topics/"+topicID+"/messages", ownerToken, nil)
		expectStatus(t, resp, http.StatusOK, "list messages")
		var arr []map[string]any
		if err := json.Unmarshal(resp.raw, &arr); err == nil {
			return len(arr)
		}
		if items := sliceOf(resp.body["items"]); items != nil {
			return len(items)
		}
		return len(sliceOf(resp.body["messages"]))
	}
	beforeCount := countTopicMsgs(leadTopicID)

	markDone := env.req(http.MethodPatch, base+"/projects/"+projectID+"/tasks/"+task1ID, wakeRunToken, map[string]any{
		"status": "done",
	})
	expectStatus(t, markDone, http.StatusOK, "lead marks task 1 done")

	finishLease(wakeLease, "lead-daemon", "Accepted PAY-1")

	afterCount := countTopicMsgs(leadTopicID)
	if afterCount != beforeCount+1 {
		t.Fatalf("lead self-update should only add Lead's own reply, not a task notice (before=%d after=%d)", beforeCount, afterCount)
	}

	// PAY-2 must now be ready=true.
	t2After := env.req(http.MethodGet, base+"/projects/"+projectID+"/tasks/"+task2ID, ownerToken, nil)
	expectStatus(t, t2After, http.StatusOK, "get task 2 after PAY-1 done")
	if t2After.body["ready"] != true {
		t.Fatalf("expected PAY-2 ready=true after PAY-1 done, got %s", t2After.raw)
	}

	// 6. dispatch-ready respects max_parallel_tasks=1 and dispatches exactly 1 ready task.
	dr := env.req(http.MethodPost, base+"/projects/"+projectID+"/tasks/dispatch-ready", ownerToken, map[string]any{})
	expectStatus(t, dr, http.StatusOK, "dispatch ready tasks")
	dispatched := sliceOf(dr.body["dispatched"])
	if len(dispatched) != 1 {
		t.Fatalf("expected exactly 1 task dispatched under max_parallel_tasks=1, got %s", dr.raw)
	}
	firstDisp, _ := dispatched[0].(map[string]any)
	dispatchedTaskID := str(firstDisp, "id")

	// Claim the newly dispatched worker run.
	claimWorker2 := env.req(http.MethodPost, "/api/v1/machines/runs/claim", machineToken, map[string]any{
		"daemon_instance": "worker-daemon", "capacity": 1,
	})
	expectStatus(t, claimWorker2, http.StatusOK, "claim second worker run")
	w2Lease, _ := claimWorker2.body["lease"].(map[string]any)
	if w2Lease == nil {
		t.Fatalf("expected second worker lease, got %s", claimWorker2.raw)
	}
	w2RunToken := str(w2Lease, "run_token")
	if dispatchedTaskID == task2ID && !strings.Contains(str(w2Lease, "dynamic_context"), "Migration and tests ready.") {
		t.Fatalf("expected PAY-1 upstream summary injected into PAY-2 dynamic_context:\n%s", str(w2Lease, "dynamic_context"))
	}

	// 7. Paused project suppresses Lead wake-up when worker reports blocked.
	projGet := env.req(http.MethodGet, base+"/projects/"+projectID, ownerToken, nil)
	expectStatus(t, projGet, http.StatusOK, "get project before pause")
	pauseResp := env.req(http.MethodPatch, base+"/projects/"+projectID, ownerToken, map[string]any{
		"name": "Payment Platform", "description": "Core checkout and invoicing.", "avatar": "", "status": "paused",
	})
	expectStatus(t, pauseResp, http.StatusOK, "pause project")

	blockedReport := env.req(http.MethodPost, base+"/projects/"+projectID+"/tasks/"+dispatchedTaskID+"/report", w2RunToken, map[string]any{
		"status":         "blocked",
		"blocked_reason": "Waiting on external webhook secret",
	})
	expectStatus(t, blockedReport, http.StatusOK, "worker reports blocked while paused")

	finishLease(w2Lease, "worker-daemon", "Reported blocker")

	noLeadClaim := env.req(http.MethodPost, "/api/v1/machines/runs/claim", machineToken, map[string]any{
		"daemon_instance": "lead-daemon", "capacity": 1,
	})
	expectStatus(t, noLeadClaim, http.StatusOK, "claim while project paused")
	if noLeadClaim.body["lease"] != nil {
		t.Fatalf("paused project must not wake LeadBot, got lease: %s", noLeadClaim.raw)
	}
}

// TestProjectLeadSecurityAndConcurrencyGuards verifies review-critical invariants:
// 1) Admin-triggered unassigned agents cannot report unrelated tasks via PermTopicMessage.
// 2) Switching a private Lead to public (or clearing Lead) never widens old room visibility or leaves old Lead triggerable.
// 3) review_before_dispatch blocks agent dispatch & agent self-relaxation server-side until human switches/dispatches.
// 4) Uppercase UUID dependency cycles are rejected.
// 5) Lead self-dispatch is rejected without transitioning the task to in_progress.
func TestProjectLeadSecurityAndConcurrencyGuards(t *testing.T) {
	env := newGovernanceTestEnv(t, "podgents_project_lead_sec")
	ownerToken, _, wsID := env.registerAndWorkspace("sec-owner@example.dev", "SecOwner", "SecWS")
	memberToken, _ := env.inviteUser(ownerToken, wsID, "sec-member@example.dev", "SecMember", "member")
	base := "/api/v1/workspaces/" + wsID
	machineID, machineToken := env.enrollMachine(ownerToken, wsID, "sec-box")

	createAgent := func(name, vis string, perms []string) string {
		resp := env.req(http.MethodPost, base+"/agents", ownerToken, map[string]any{
			"name": name, "visibility": vis, "machine_id": machineID, "tool": "claude-code", "enabled": true,
		})
		expectStatus(t, resp, http.StatusCreated, "create "+name)
		id := str(resp.body, "id")
		grant := env.req(http.MethodPut, base+"/agents/"+id+"/permissions", ownerToken, map[string]any{
			"permission_points": perms,
		})
		expectStatus(t, grant, http.StatusOK, "grant "+name)
		return id
	}

	privLeadID := createAgent("PrivLead", "private", []string{
		string(v1.PermTopicMessage), string(v1.PermProjectRead), string(v1.PermProjectManage),
	})
	pubLeadID := createAgent("PubLead", "public", []string{
		string(v1.PermTopicMessage), string(v1.PermProjectRead), string(v1.PermProjectManage),
	})
	pubLead2ID := createAgent("PubLead2", "public", []string{
		string(v1.PermTopicMessage), string(v1.PermProjectRead), string(v1.PermProjectManage),
	})
	workerAID := createAgent("WorkerA", "public", []string{string(v1.PermTopicMessage), string(v1.PermProjectRead)})
	workerBID := createAgent("WorkerB", "public", []string{string(v1.PermTopicMessage), string(v1.PermProjectRead)})

	// Create project with a private Lead under default review_before_dispatch mode.
	projResp := env.req(http.MethodPost, base+"/projects", ownerToken, map[string]any{
		"name": "Secure Project", "key": "SEC", "lead_agent_id": privLeadID, "dispatch_mode": "review_before_dispatch",
	})
	expectStatus(t, projResp, http.StatusCreated, "create private-lead project")
	projectID := str(projResp.body, "id")
	privLeadTopicID := str(projResp.body, "lead_topic_id")

	// Member cannot read the private Lead room.
	memberReadPriv := env.req(http.MethodGet, base+"/topics/"+privLeadTopicID, memberToken, nil)
	if memberReadPriv.status == http.StatusOK {
		t.Fatalf("member must not read private lead topic")
	}

	// Post a secret message in the private Lead room and claim PrivLead's run token.
	env.req(http.MethodPost, base+"/topics/"+privLeadTopicID+"/messages", ownerToken, map[string]any{
		"body_format": "markdown", "body": "Secret private planning note",
	})
	claimPriv := env.req(http.MethodPost, "/api/v1/machines/runs/claim", machineToken, map[string]any{
		"daemon_instance": "sec-d", "capacity": 1,
	})
	expectStatus(t, claimPriv, http.StatusOK, "claim priv lead")
	privLease, _ := claimPriv.body["lease"].(map[string]any)
	privLeadRunToken := str(privLease, "run_token")

	// Create two tasks: T1 (assigned to WorkerA), T2 (assigned to WorkerB, depends on T1).
	t1Resp := env.req(http.MethodPost, base+"/projects/"+projectID+"/tasks", ownerToken, map[string]any{
		"title": "Task A", "status": "todo", "assignee_kind": "agent", "assignee_id": workerAID,
	})
	expectStatus(t, t1Resp, http.StatusCreated, "create T1")
	t1ID := str(t1Resp.body, "id")

	t2Resp := env.req(http.MethodPost, base+"/projects/"+projectID+"/tasks", ownerToken, map[string]any{
		"title": "Task B", "status": "todo", "assignee_kind": "agent", "assignee_id": workerBID,
		"depends_on": []string{t1ID},
	})
	expectStatus(t, t2Resp, http.StatusCreated, "create T2")
	t2ID := str(t2Resp.body, "id")

	// Blocker #4: Uppercase UUID cycle T1 -> UPPER(T2) -> T1 must be rejected.
	upperCycle := env.req(http.MethodPatch, base+"/projects/"+projectID+"/tasks/"+t1ID, ownerToken, map[string]any{
		"depends_on": []string{strings.ToUpper(t2ID)},
	})
	expectStatus(t, upperCycle, http.StatusBadRequest, "reject uppercase uuid cycle")

	// Blocker #3: Agent cannot self-relax dispatch_mode or dispatch under review_before_dispatch.
	relax := env.req(http.MethodPatch, base+"/projects/"+projectID, privLeadRunToken, map[string]any{
		"name": "Secure Project", "description": "", "avatar": "", "dispatch_mode": "autonomous",
	})
	expectStatus(t, relax, http.StatusForbidden, "block agent relaxing dispatch_mode")

	agentSingleDispatch := env.req(http.MethodPost, base+"/projects/"+projectID+"/tasks/"+t1ID+"/dispatch", privLeadRunToken, map[string]any{})
	expectStatus(t, agentSingleDispatch, http.StatusForbidden, "block agent single dispatch before approval")

	agentBatchDispatch := env.req(http.MethodPost, base+"/projects/"+projectID+"/tasks/dispatch-ready", privLeadRunToken, map[string]any{})
	expectStatus(t, agentBatchDispatch, http.StatusForbidden, "block agent dispatch-ready before approval")

	// Blocker #1: Mint a real run token for WorkerB (initiated by superadmin ownerToken) and verify
	// WorkerB cannot report on Task A (assigned only to WorkerA).
	finishSecRun := func(lease map[string]any, daemonInstance string) {
		t.Helper()
		runID := str(lease, "run_id")
		attemptID := str(lease, "attempt_id")
		expectStatus(t, env.req(http.MethodPost, "/api/v1/machines/runs/"+runID+"/started", machineToken, map[string]any{
			"attempt_id": attemptID, "daemon_instance": daemonInstance,
			"tool": "claude-code", "tool_version": "1.0.0",
			"session_reuse": "new", "dir_reuse": "new",
			"session_ref": "sess-" + runID, "dir_ref": str(lease, "dir_ref"),
			"started_at": time.Now().UTC().Format(time.RFC3339),
		}), http.StatusOK, "start sec run "+runID)
		expectStatus(t, env.req(http.MethodPost, "/api/v1/machines/runs/"+runID+"/result", machineToken, map[string]any{
			"attempt_id": attemptID, "daemon_instance": daemonInstance,
			"state": "succeeded", "outcome": "replied", "duration_ms": 50,
			"session_ref": "sess-" + runID, "dir_ref": str(lease, "dir_ref"),
			"reply": map[string]any{"body_format": "markdown", "body": "ok"},
		}), http.StatusOK, "finish sec run "+runID)
	}
	finishSecRun(privLease, "sec-d")

	bTopic := env.req(http.MethodPost, base+"/topics", ownerToken, map[string]any{
		"title": "Side Chat", "visibility": "public", "mode": "directed",
		"participants":  []map[string]any{{"kind": "agent", "id": workerBID}},
		"first_message": map[string]any{"body_format": "markdown", "body": "@WorkerB ping", "mentions": []string{workerBID}},
	})
	expectStatus(t, bTopic, http.StatusCreated, "trigger WorkerB")
	claimB := env.req(http.MethodPost, "/api/v1/machines/runs/claim", machineToken, map[string]any{
		"daemon_instance": "sec-d", "capacity": 1,
	})
	expectStatus(t, claimB, http.StatusOK, "claim WorkerB run")
	bLease, _ := claimB.body["lease"].(map[string]any)
	if bLease == nil || str(bLease, "run_token") == "" {
		t.Fatalf("expected WorkerB lease with run_token, got %s", claimB.raw)
	}
	workerBRunToken := str(bLease, "run_token")

	forgedReport := env.req(http.MethodPost, base+"/projects/"+projectID+"/tasks/"+t1ID+"/report", workerBRunToken, map[string]any{
		"status": "done", "result_summary": "forged",
	})
	expectStatus(t, forgedReport, http.StatusForbidden, "unassigned admin-triggered worker cannot report task")
	finishSecRun(bLease, "sec-d")

	// Blocker #2a: Reassign private Lead -> public Lead must retire old private room (keeping it private)
	// and create a new public lead_topic_id.
	switchResp := env.req(http.MethodPatch, base+"/projects/"+projectID, ownerToken, map[string]any{
		"name": "Secure Project", "description": "", "avatar": "", "lead_agent_id": pubLeadID, "dispatch_mode": "autonomous",
	})
	expectStatus(t, switchResp, http.StatusOK, "switch private lead to public lead")
	pubLeadTopicID := str(switchResp.body, "lead_topic_id")
	if pubLeadTopicID == "" || pubLeadTopicID == privLeadTopicID {
		t.Fatalf("expected fresh public lead topic, got old=%s new=%s", privLeadTopicID, pubLeadTopicID)
	}
	memberReadOldPriv := env.req(http.MethodGet, base+"/topics/"+privLeadTopicID, memberToken, nil)
	if memberReadOldPriv.status == http.StatusOK {
		t.Fatalf("old private lead room must NEVER become readable to other members after switch")
	}
	// Posting in retired private room must not trigger PrivLead.
	env.req(http.MethodPost, base+"/topics/"+privLeadTopicID+"/messages", ownerToken, map[string]any{
		"body_format": "markdown", "body": "ping retired room",
	})
	claimAfterRetire := env.req(http.MethodPost, "/api/v1/machines/runs/claim", machineToken, map[string]any{
		"daemon_instance": "sec-d", "capacity": 1,
	})
	if claimAfterRetire.body["lease"] != nil {
		t.Fatalf("retired private lead room must not trigger old Lead, got %s", claimAfterRetire.raw)
	}

	// Should-fix #5: In autonomous mode, PubLead cannot self-dispatch a task assigned to itself.
	env.req(http.MethodPost, base+"/topics/"+pubLeadTopicID+"/messages", ownerToken, map[string]any{
		"body_format": "markdown", "body": "start autonomous mode",
	})
	claimPub := env.req(http.MethodPost, "/api/v1/machines/runs/claim", machineToken, map[string]any{
		"daemon_instance": "sec-d", "capacity": 1,
	})
	pubLease, _ := claimPub.body["lease"].(map[string]any)
	if pubLease == nil || str(pubLease, "run_token") == "" {
		t.Fatalf("expected PubLead lease with run_token, got %s", claimPub.raw)
	}
	pubLeadRunToken := str(pubLease, "run_token")

	selfTaskResp := env.req(http.MethodPost, base+"/projects/"+projectID+"/tasks", pubLeadRunToken, map[string]any{
		"title": "Self Task", "status": "todo", "assignee_kind": "agent", "assignee_id": pubLeadID,
	})
	expectStatus(t, selfTaskResp, http.StatusCreated, "create self-assigned task")
	selfTaskID := str(selfTaskResp.body, "id")

	selfDispatch := env.req(http.MethodPost, base+"/projects/"+projectID+"/tasks/"+selfTaskID+"/dispatch", pubLeadRunToken, map[string]any{})
	expectStatus(t, selfDispatch, http.StatusConflict, "reject lead self-dispatch")
	selfCheck := env.req(http.MethodGet, base+"/projects/"+projectID+"/tasks/"+selfTaskID, ownerToken, nil)
	if str(selfCheck.body, "status") != "todo" {
		t.Fatalf("rejected self-dispatch must leave task in todo, got %s", selfCheck.raw)
	}

	// Concurrent lock-recheck race: switch back to review_before_dispatch under PubLead, hold a DB tx
	// that simultaneously reassigns Lead to PubLead2 and switches dispatch_mode to autonomous, and
	// fire a concurrent DispatchTask as the soon-to-be-old PubLead. Once committed, PubLead must get 403.
	expectStatus(t, env.req(http.MethodPatch, base+"/projects/"+projectID, ownerToken, map[string]any{
		"name": "Secure Project", "description": "", "avatar": "", "dispatch_mode": "review_before_dispatch",
	}), http.StatusOK, "set review_before_dispatch for race test")

	raceTx, err := env.pool.Begin(context.Background())
	if err != nil {
		t.Fatalf("begin race tx: %v", err)
	}
	if _, err := raceTx.Exec(context.Background(), `
		UPDATE projects SET lead_agent_id = $3, dispatch_mode = 'autonomous', version = version + 1
		WHERE workspace_id = $1 AND id = $2`, wsID, projectID, pubLead2ID); err != nil {
		_ = raceTx.Rollback(context.Background())
		t.Fatalf("update project in race tx: %v", err)
	}
	raceCh := make(chan response, 1)
	go func() {
		raceCh <- env.req(http.MethodPost, base+"/projects/"+projectID+"/tasks/"+t1ID+"/dispatch", pubLeadRunToken, map[string]any{})
	}()
	time.Sleep(150 * time.Millisecond)
	if err := raceTx.Commit(context.Background()); err != nil {
		t.Fatalf("commit race tx: %v", err)
	}
	raceResp := <-raceCh
	expectStatus(t, raceResp, http.StatusForbidden, "concurrent old lead dispatch must be rejected after lock")
	t1AfterRace := env.req(http.MethodGet, base+"/projects/"+projectID+"/tasks/"+t1ID, ownerToken, nil)
	if str(t1AfterRace.body, "status") != "todo" {
		t.Fatalf("concurrent rejected dispatch must leave task in todo, got %s", t1AfterRace.raw)
	}
	finishSecRun(pubLease, "sec-d")

	// Restore PubLead as active public Lead so we can test pending work cancellation on BOTH
	// public->public reuse switch and full unbind (retire) paths.
	expectStatus(t, env.req(http.MethodPatch, base+"/projects/"+projectID, ownerToken, map[string]any{
		"name": "Secure Project", "description": "", "avatar": "", "lead_agent_id": pubLeadID,
	}), http.StatusOK, "restore pubLead")

	// Enqueue pending work for PubLead BEFORE switching to PubLead2 (reuse path); claim AFTER switch.
	expectStatus(t, env.req(http.MethodPost, base+"/topics/"+pubLeadTopicID+"/messages", ownerToken, map[string]any{
		"body_format": "markdown", "body": "pending work before public->public switch",
	}), http.StatusOK, "enqueue pending for pubLead")
	switchPub2 := env.req(http.MethodPatch, base+"/projects/"+projectID, ownerToken, map[string]any{
		"name": "Secure Project", "description": "", "avatar": "", "lead_agent_id": pubLead2ID,
	})
	expectStatus(t, switchPub2, http.StatusOK, "switch pubLead -> pubLead2")
	claimAfterReuseSwitch := env.req(http.MethodPost, "/api/v1/machines/runs/claim", machineToken, map[string]any{
		"daemon_instance": "sec-d", "capacity": 1,
	})
	if claimAfterReuseSwitch.body["lease"] != nil {
		t.Fatalf("removed old public Lead pending work must be cancelled on reuse switch, got %s", claimAfterReuseSwitch.raw)
	}

	// Enqueue pending work for PubLead2 BEFORE clearing Lead (retire path); claim AFTER clear.
	expectStatus(t, env.req(http.MethodPost, base+"/topics/"+pubLeadTopicID+"/messages", ownerToken, map[string]any{
		"body_format": "markdown", "body": "pending work before unbind",
	}), http.StatusOK, "enqueue pending for pubLead2")
	clearResp := env.req(http.MethodPatch, base+"/projects/"+projectID, ownerToken, map[string]any{
		"name": "Secure Project", "description": "", "avatar": "", "lead_agent_id": "",
	})
	expectStatus(t, clearResp, http.StatusOK, "clear lead")
	if str(clearResp.body, "lead_topic_id") != "" || str(clearResp.body, "lead_agent_id") != "" {
		t.Fatalf("clearing lead must detach lead_topic_id and lead_agent_id: %s", clearResp.raw)
	}
	claimAfterClearPending := env.req(http.MethodPost, "/api/v1/machines/runs/claim", machineToken, map[string]any{
		"daemon_instance": "sec-d", "capacity": 1,
	})
	if claimAfterClearPending.body["lease"] != nil {
		t.Fatalf("pending work before lead unbind must be cancelled, got %s", claimAfterClearPending.raw)
	}
	env.req(http.MethodPost, base+"/topics/"+pubLeadTopicID+"/messages", ownerToken, map[string]any{
		"body_format": "markdown", "body": "message after unbind",
	})
	claimAfterClear := env.req(http.MethodPost, "/api/v1/machines/runs/claim", machineToken, map[string]any{
		"daemon_instance": "sec-d", "capacity": 1,
	})
	if claimAfterClear.body["lease"] != nil {
		t.Fatalf("unbound lead room must not trigger old Lead, got %s", claimAfterClear.raw)
	}
}

func sliceOf(v any) []any {
	items, _ := v.([]any)
	return items
}
