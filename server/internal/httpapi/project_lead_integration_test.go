package httpapi_test

import (
	"context"
	"encoding/json"
	"fmt"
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

// TestProjectLeadSecurityAndConcurrencyGuards verifies project configuration, isolation, and concurrency invariants:
//  1. Admin-triggered unassigned agents cannot report unrelated tasks via PermTopicMessage.
//  2. Switching a private Lead to public (or clearing Lead) never widens old room visibility or leaves old Lead triggerable.
//  3. Agents with PermProjectManage can configure all project fields (lead, dispatch_mode, etc.) and dispatch tasks.
//  4. Uppercase UUID dependency cycles are rejected.
//  5. Lead dispatching a task assigned to itself isolates execution in a dedicated project_task topic/session
//     and reports back to wake the Lead Room without cross-talk or self-wake loops.
//  6. Concurrent Lead reassignment rejects a non-manager-triggered removed Lead after acquiring the project lock.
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

	// Agents with PermProjectManage can create projects with lead & autonomous dispatch_mode,
	// update dispatch_mode / lead freely, and dispatch tasks directly.
	agentCreatedProj := env.req(http.MethodPost, base+"/projects", privLeadRunToken, map[string]any{
		"name": "Agent Configured Project", "key": "ACP", "lead_agent_id": pubLeadID, "dispatch_mode": "autonomous",
	})
	expectStatus(t, agentCreatedProj, http.StatusCreated, "agent creates project with lead and autonomous mode")
	if str(agentCreatedProj.body, "lead_agent_id") != pubLeadID || str(agentCreatedProj.body, "dispatch_mode") != "autonomous" {
		t.Fatalf("unexpected agent-created project config: %s", agentCreatedProj.raw)
	}

	switchToAuto := env.req(http.MethodPatch, base+"/projects/"+projectID, privLeadRunToken, map[string]any{
		"name": "Secure Project", "description": "", "avatar": "", "dispatch_mode": "autonomous",
	})
	expectStatus(t, switchToAuto, http.StatusOK, "agent switches dispatch_mode to autonomous")
	if str(switchToAuto.body, "dispatch_mode") != "autonomous" {
		t.Fatalf("expected autonomous dispatch_mode, got %s", switchToAuto.raw)
	}
	switchBackReview := env.req(http.MethodPatch, base+"/projects/"+projectID, privLeadRunToken, map[string]any{
		"name": "Secure Project", "description": "", "avatar": "", "dispatch_mode": "review_before_dispatch",
	})
	expectStatus(t, switchBackReview, http.StatusOK, "agent switches dispatch_mode back to review_before_dispatch")

	// Blocker #1: Mint a real run token for WorkerB (initiated by superadmin ownerToken) and verify
	// WorkerB cannot report on Task A (assigned only to WorkerA).
	finishSecRun := func(lease map[string]any, daemonInstance string) {
		t.Helper()
		runID := str(lease, "run_id")
		attemptID := str(lease, "attempt_id")
		sessionReuse := "new"
		dirReuse := "new"
		sessionRef := "sess-" + runID
		if avail, _ := lease["session_available"].(bool); avail {
			sessionReuse = "resumed"
			dirReuse = "resumed"
			if prev := str(lease, "session_ref"); prev != "" {
				sessionRef = prev
			}
		}
		expectStatus(t, env.req(http.MethodPost, "/api/v1/machines/runs/"+runID+"/started", machineToken, map[string]any{
			"attempt_id": attemptID, "daemon_instance": daemonInstance,
			"tool": "claude-code", "tool_version": "1.0.0",
			"session_reuse": sessionReuse, "dir_reuse": dirReuse,
			"session_ref": sessionRef, "dir_ref": str(lease, "dir_ref"),
			"started_at": time.Now().UTC().Format(time.RFC3339),
		}), http.StatusOK, "start sec run "+runID)
		expectStatus(t, env.req(http.MethodPost, "/api/v1/machines/runs/"+runID+"/result", machineToken, map[string]any{
			"attempt_id": attemptID, "daemon_instance": daemonInstance,
			"state": "succeeded", "outcome": "replied", "duration_ms": 50,
			"session_ref": sessionRef, "dir_ref": str(lease, "dir_ref"),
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

	// Lead dispatching a task assigned to the same agent must execute in an independent project_task
	// topic/session (separate topic_id, dir_ref, and session) and reporting back must wake Lead Room.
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
	expectStatus(t, selfDispatch, http.StatusOK, "lead dispatches self-assigned task to isolated topic")
	selfTaskTopicID := str(selfDispatch.body, "topic_id")
	if selfTaskTopicID == "" || selfTaskTopicID == pubLeadTopicID {
		t.Fatalf("self-assigned task must get its own isolated topic_id (lead=%s task=%s)", pubLeadTopicID, selfTaskTopicID)
	}
	if str(selfDispatch.body, "status") != "in_progress" {
		t.Fatalf("expected self-assigned task in_progress, got %s", selfDispatch.raw)
	}

	// Finish the Lead Room run first so the machine (capacity=1) can claim the independent task execution run.
	finishSecRun(pubLease, "sec-d")

	claimSelfTask := env.req(http.MethodPost, "/api/v1/machines/runs/claim", machineToken, map[string]any{
		"daemon_instance": "sec-d", "capacity": 1,
	})
	expectStatus(t, claimSelfTask, http.StatusOK, "claim isolated self-assigned task run")
	selfTaskLease, _ := claimSelfTask.body["lease"].(map[string]any)
	if selfTaskLease == nil || str(selfTaskLease, "topic_id") != selfTaskTopicID {
		t.Fatalf("expected run on isolated task topic %s, got %s", selfTaskTopicID, claimSelfTask.raw)
	}
	if str(selfTaskLease, "dir_ref") == str(pubLease, "dir_ref") {
		t.Fatalf("task run must use separate dir_ref from lead room: %s", str(selfTaskLease, "dir_ref"))
	}
	if avail, _ := selfTaskLease["session_available"].(bool); avail {
		t.Fatalf("first task execution must start a fresh session, not reuse lead session: %s", claimSelfTask.raw)
	}
	selfTaskRunToken := str(selfTaskLease, "run_token")

	// Reporting in_review from the task run must notify and wake the Lead Room even though agent_id == lead_agent_id.
	selfReport := env.req(http.MethodPost, base+"/projects/"+projectID+"/tasks/"+selfTaskID+"/report", selfTaskRunToken, map[string]any{
		"status": "in_review", "result_summary": "Done in isolated task session",
	})
	expectStatus(t, selfReport, http.StatusOK, "self-assigned worker reports in_review")
	finishSecRun(selfTaskLease, "sec-d")

	claimLeadReviewWake := env.req(http.MethodPost, "/api/v1/machines/runs/claim", machineToken, map[string]any{
		"daemon_instance": "sec-d", "capacity": 1,
	})
	expectStatus(t, claimLeadReviewWake, http.StatusOK, "claim lead wakeup after self-assigned task report")
	leadWakeLease, _ := claimLeadReviewWake.body["lease"].(map[string]any)
	if leadWakeLease == nil || str(leadWakeLease, "topic_id") != pubLeadTopicID {
		t.Fatalf("expected Lead Room (%s) wakeup after task report, got %s", pubLeadTopicID, claimLeadReviewWake.raw)
	}
	if avail, _ := leadWakeLease["session_available"].(bool); !avail || str(leadWakeLease, "session_ref") != "sess-"+str(pubLease, "run_id") {
		t.Fatalf("lead room wakeup must resume its own session independently of task run, got %s", claimLeadReviewWake.raw)
	}
	// Lead marking the task done from inside the Lead Room must NOT self-wake again.
	expectStatus(t, env.req(http.MethodPatch, base+"/projects/"+projectID+"/tasks/"+selfTaskID, str(leadWakeLease, "run_token"), map[string]any{
		"status": "done",
	}), http.StatusOK, "lead marks self task done")
	finishSecRun(leadWakeLease, "sec-d")

	noLoopClaim := env.req(http.MethodPost, "/api/v1/machines/runs/claim", machineToken, map[string]any{
		"daemon_instance": "sec-d", "capacity": 1,
	})
	if noLoopClaim.body["lease"] != nil {
		t.Fatalf("lead updating task from lead room must not trigger self-wake loop, got %s", noLoopClaim.raw)
	}

	// Concurrent lock-recheck race: trigger PubLead from a non-admin member so PubLead's authority
	// depends solely on being the current Lead, hold a DB tx that reassigns Lead to PubLead2, and
	// fire a concurrent DispatchTask as the soon-to-be-old PubLead. Once committed, PubLead gets 403.
	expectStatus(t, env.req(http.MethodPost, base+"/topics/"+pubLeadTopicID+"/messages", memberToken, map[string]any{
		"body_format": "markdown", "body": "member trigger for race test",
	}), http.StatusOK, "member triggers pubLead")
	claimPubMember := env.req(http.MethodPost, "/api/v1/machines/runs/claim", machineToken, map[string]any{
		"daemon_instance": "sec-d", "capacity": 1,
	})
	pubMemberLease, _ := claimPubMember.body["lease"].(map[string]any)
	if pubMemberLease == nil || str(pubMemberLease, "run_token") == "" {
		t.Fatalf("expected PubLead member-triggered lease, got %s", claimPubMember.raw)
	}
	pubMemberRunToken := str(pubMemberLease, "run_token")

	raceTx, err := env.pool.Begin(context.Background())
	if err != nil {
		t.Fatalf("begin race tx: %v", err)
	}
	if _, err := raceTx.Exec(context.Background(), `
		UPDATE projects SET lead_agent_id = $3, version = version + 1
		WHERE workspace_id = $1 AND id = $2`, wsID, projectID, pubLead2ID); err != nil {
		_ = raceTx.Rollback(context.Background())
		t.Fatalf("update project in race tx: %v", err)
	}
	raceCh := make(chan response, 1)
	go func() {
		raceCh <- env.req(http.MethodPost, base+"/projects/"+projectID+"/tasks/"+t1ID+"/dispatch", pubMemberRunToken, map[string]any{})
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
	finishSecRun(pubMemberLease, "sec-d")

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

// TestProjectBotEnabledSelfDispatchBrowserIsolation verifies that a Bot-enabled agent serving as both
// Project Lead and Task Assignee receives distinct topic-scoped browser sessions across its Lead Room
// and Task Execution topic in leases, prompt instructions, default takeover requests, and stage tickets.
func TestProjectBotEnabledSelfDispatchBrowserIsolation(t *testing.T) {
	env := newBotTestEnv(t, "podgents_project_bot_browser_iso")
	env.setNow(time.Date(2026, 12, 31, 4, 0, 0, 0, time.UTC))
	env.runs.SetClock(env.now)

	ownerToken, _ := env.registerUser("pbot-owner@example.dev", "Owner")
	wsID := str(env.request(http.MethodPost, "/api/v1/workspaces", ownerToken, map[string]any{"name": "Project Bot WS"}).body, "id")
	base := "/api/v1/workspaces/" + wsID

	machineID, machineToken := env.enrollDualToolMachine(ownerToken, wsID, 4)
	if _, err := env.pool.Exec(context.Background(), `UPDATE machines SET last_seen_at = $2 WHERE id = $1`, machineID, env.now()); err != nil {
		t.Fatal(err)
	}
	botID := env.createDualSlotAgent(ownerToken, wsID, machineID, "BotLead", "private")
	env.grantAgentPermissions(ownerToken, wsID, botID, []v1.PermissionPoint{
		v1.PermTopicMessage, v1.PermProjectRead, v1.PermProjectManage,
	})
	expectStatus(t, env.request(http.MethodPost, base+"/agents/"+botID+"/bot/enable", ownerToken, map[string]any{}), http.StatusOK, "enable bot")

	projResp := env.request(http.MethodPost, base+"/projects", ownerToken, map[string]any{
		"name":          "Aquarium",
		"key":           "AQ",
		"lead_agent_id": botID,
		"dispatch_mode": "autonomous",
	})
	expectStatus(t, projResp, http.StatusCreated, "create project with bot lead")
	projectID := str(projResp.body, "id")
	leadTopicID := str(projResp.body, "lead_topic_id")
	leadSession := v1.TopicBrowserSessionName(leadTopicID, botID)
	sharedBotSession := v1.BotBrowserSessionName(botID)

	// Trigger Lead Room run and verify browser_session, prompt, takeover default, and stage ticket all match leadSession.
	expectStatus(t, env.request(http.MethodPost, base+"/topics/"+leadTopicID+"/messages", ownerToken, map[string]any{
		"body_format": "markdown", "body": "Start task 1 in an isolated session.",
	}), http.StatusOK, "post in lead room")
	leadLease := leaseOf(t, env.claim(machineToken), "claim bot lead run")
	if str(leadLease, "browser_session") != leadSession {
		t.Fatalf("lead browser_session = %q, want %q (not %q)", str(leadLease, "browser_session"), leadSession, sharedBotSession)
	}
	leadPrompt := str(leadLease, "dynamic_context")
	if !strings.Contains(leadPrompt, "agent-browser --session "+leadSession) || !strings.Contains(leadPrompt, "--session "+leadSession) {
		t.Fatalf("lead prompt must instruct topic-scoped session %q:\n%s", leadSession, leadPrompt)
	}
	if strings.Contains(leadPrompt, "agent-browser --session "+sharedBotSession) {
		t.Fatalf("lead prompt must not instruct shared bot session %q:\n%s", sharedBotSession, leadPrompt)
	}
	leadRunToken := str(leadLease, "run_token")

	leadTakeover := env.request(http.MethodPost, base+"/agents/"+botID+"/bot/takeovers", leadRunToken, map[string]any{
		"reason": "Need login in lead room",
	})
	expectStatus(t, leadTakeover, http.StatusCreated, "lead default takeover")
	if str(leadTakeover.body, "session_name") != leadSession {
		t.Fatalf("lead takeover session_name = %q, want %q", str(leadTakeover.body, "session_name"), leadSession)
	}
	leadTakeoverID := str(leadTakeover.body, "id")

	leadStage := env.request(http.MethodPost, base+"/topics/"+leadTopicID+"/stage/tickets", ownerToken, map[string]any{"agent_id": botID})
	expectStatus(t, leadStage, http.StatusOK, "lead stage ticket")
	if str(leadStage.body, "session_name") != leadSession {
		t.Fatalf("lead stage ticket session_name = %q, want %q", str(leadStage.body, "session_name"), leadSession)
	}
	leadStageTk := env.request(http.MethodPost, base+"/topics/"+leadTopicID+"/stage/tickets", ownerToken, map[string]any{
		"agent_id": botID, "takeover_id": leadTakeoverID,
	})
	expectStatus(t, leadStageTk, http.StatusOK, "lead stage ticket with takeover")
	if str(leadStageTk.body, "session_name") != leadSession {
		t.Fatalf("lead takeover stage ticket session_name = %q, want %q", str(leadStageTk.body, "session_name"), leadSession)
	}

	// Lead dispatches a self-assigned task and finishes its own turn; task run must get its own taskSession.
	taskResp := env.request(http.MethodPost, base+"/projects/"+projectID+"/tasks", leadRunToken, map[string]any{
		"title": "Build renderer", "status": "todo", "assignee_kind": "agent", "assignee_id": botID,
	})
	expectStatus(t, taskResp, http.StatusCreated, "create self-assigned task")
	taskID := str(taskResp.body, "id")

	dispResp := env.request(http.MethodPost, base+"/projects/"+projectID+"/tasks/"+taskID+"/dispatch", leadRunToken, map[string]any{})
	expectStatus(t, dispResp, http.StatusOK, "self-dispatch task")
	taskTopicID := str(dispResp.body, "topic_id")
	taskSession := v1.TopicBrowserSessionName(taskTopicID, botID)
	if taskTopicID == "" || taskTopicID == leadTopicID || taskSession == leadSession {
		t.Fatalf("expected distinct task topic/session: lead=%s/%s task=%s/%s", leadTopicID, leadSession, taskTopicID, taskSession)
	}

	taskLease := leaseOf(t, env.claim(machineToken), "claim bot task run")
	if str(taskLease, "topic_id") != taskTopicID {
		t.Fatalf("task lease topic_id = %q, want %q", str(taskLease, "topic_id"), taskTopicID)
	}
	if str(taskLease, "browser_session") != taskSession {
		t.Fatalf("task browser_session = %q, want %q", str(taskLease, "browser_session"), taskSession)
	}
	taskPrompt := str(taskLease, "dynamic_context")
	if !strings.Contains(taskPrompt, "agent-browser --session "+taskSession) || !strings.Contains(taskPrompt, "--session "+taskSession) {
		t.Fatalf("task prompt must instruct topic-scoped session %q:\n%s", taskSession, taskPrompt)
	}
	if strings.Contains(taskPrompt, "agent-browser --session "+sharedBotSession) {
		t.Fatalf("task prompt must not instruct shared bot session %q:\n%s", sharedBotSession, taskPrompt)
	}
	taskRunToken := str(taskLease, "run_token")

	taskTakeover := env.request(http.MethodPost, base+"/agents/"+botID+"/bot/takeovers", taskRunToken, map[string]any{
		"reason": "Need captcha in task topic",
	})
	expectStatus(t, taskTakeover, http.StatusCreated, "task default takeover")
	if str(taskTakeover.body, "session_name") != taskSession {
		t.Fatalf("task takeover session_name = %q, want %q", str(taskTakeover.body, "session_name"), taskSession)
	}
	taskTakeoverID := str(taskTakeover.body, "id")

	taskStage := env.request(http.MethodPost, base+"/topics/"+taskTopicID+"/stage/tickets", ownerToken, map[string]any{"agent_id": botID})
	expectStatus(t, taskStage, http.StatusOK, "task stage ticket")
	if str(taskStage.body, "session_name") != taskSession {
		t.Fatalf("task stage ticket session_name = %q, want %q", str(taskStage.body, "session_name"), taskSession)
	}
	taskStageTk := env.request(http.MethodPost, base+"/topics/"+taskTopicID+"/stage/tickets", ownerToken, map[string]any{
		"agent_id": botID, "takeover_id": taskTakeoverID,
	})
	expectStatus(t, taskStageTk, http.StatusOK, "task stage ticket with takeover")
	if str(taskStageTk.body, "session_name") != taskSession {
		t.Fatalf("task takeover stage ticket session_name = %q, want %q", str(taskStageTk.body, "session_name"), taskSession)
	}
	// Takeovers remain scoped to their originating topic.
	crossStage := env.request(http.MethodPost, base+"/topics/"+taskTopicID+"/stage/tickets", ownerToken, map[string]any{
		"agent_id": botID, "takeover_id": leadTakeoverID,
	})
	expectStatus(t, crossStage, http.StatusNotFound, "lead takeover must not attach to task topic stage")

	// A non-manager workspace member with access to the task topic must be rejected when passing
	// only the Lead Room's active takeover session_name, while a custom takeover session created
	// on the task topic itself remains allowed.
	memberToken, memberID := env.registerUser("pbot-member@example.dev", "Member")
	if _, err := env.pool.Exec(context.Background(),
		`INSERT INTO workspace_members (workspace_id, user_id, role) VALUES ($1, $2, 'member')`,
		wsID, memberID); err != nil {
		t.Fatal(err)
	}
	customTaskSession := "task-custom-login"
	customTaskTakeover := env.request(http.MethodPost, base+"/agents/"+botID+"/bot/takeovers", taskRunToken, map[string]any{
		"reason": "Need custom login in task topic", "session_name": customTaskSession,
	})
	expectStatus(t, customTaskTakeover, http.StatusCreated, "task custom session takeover")

	// Simulate a member-accessible task topic and Bot agent while Lead Room stays private.
	if _, err := env.pool.Exec(context.Background(),
		`UPDATE agents SET visibility = 'public' WHERE workspace_id = $1 AND id = $2`,
		wsID, botID); err != nil {
		t.Fatal(err)
	}
	if _, err := env.pool.Exec(context.Background(),
		`UPDATE topics SET visibility = 'public' WHERE workspace_id = $1 AND id = $2`,
		wsID, taskTopicID); err != nil {
		t.Fatal(err)
	}

	memberDefaultTaskStage := env.request(http.MethodPost, base+"/topics/"+taskTopicID+"/stage/tickets", memberToken, map[string]any{
		"agent_id": botID,
	})
	expectStatus(t, memberDefaultTaskStage, http.StatusOK, "member default task stage ticket")
	if str(memberDefaultTaskStage.body, "session_name") != taskSession {
		t.Fatalf("member default task stage session_name = %q, want %q", str(memberDefaultTaskStage.body, "session_name"), taskSession)
	}

	memberCrossSession := env.request(http.MethodPost, base+"/topics/"+taskTopicID+"/stage/tickets", memberToken, map[string]any{
		"agent_id": botID, "session_name": leadSession,
	})
	expectStatus(t, memberCrossSession, http.StatusForbidden, "non-manager must not attach to lead takeover session from task topic")

	memberSameTopicCustom := env.request(http.MethodPost, base+"/topics/"+taskTopicID+"/stage/tickets", memberToken, map[string]any{
		"agent_id": botID, "session_name": customTaskSession,
	})
	expectStatus(t, memberSameTopicCustom, http.StatusOK, "non-manager may attach to same-topic active takeover session")
	if str(memberSameTopicCustom.body, "session_name") != customTaskSession {
		t.Fatalf("member same-topic custom session_name = %q, want %q", str(memberSameTopicCustom.body, "session_name"), customTaskSession)
	}
}

// TestProjectTaskFormsHiddenFromTriageAndLeadStaysDirectAfterDone verifies:
//  1. Interactive form/confirm blocks posted inside project_task topics never appear in user triage.
//  2. Interactive form blocks posted inside project_lead rooms still appear in user triage.
//  3. Active project_lead rooms continue auto-triggering Lead on plain user messages even if
//     the Lead topic status was marked done after completing a task.
func TestProjectTaskFormsHiddenFromTriageAndLeadStaysDirectAfterDone(t *testing.T) {
	env := newGovernanceTestEnv(t, "podgents_proj_triage_lead_mode")
	ownerToken, _, wsID := env.registerAndWorkspace("pt-owner@example.dev", "Owner", "ProjTriageWS")
	base := "/api/v1/workspaces/" + wsID
	machineID, machineToken := env.enrollMachine(ownerToken, wsID, "pt-box")

	agentResp := env.req(http.MethodPost, base+"/agents", ownerToken, map[string]any{
		"name": "LeadRunner", "visibility": "public", "machine_id": machineID, "tool": "claude-code", "enabled": true,
	})
	expectStatus(t, agentResp, http.StatusCreated, "create lead agent")
	leadID := str(agentResp.body, "id")
	expectStatus(t, env.req(http.MethodPut, base+"/agents/"+leadID+"/permissions", ownerToken, map[string]any{
		"permission_points": []string{string(v1.PermTopicMessage), string(v1.PermProjectRead), string(v1.PermProjectManage)},
	}), http.StatusOK, "grant lead perms")

	projResp := env.req(http.MethodPost, base+"/projects", ownerToken, map[string]any{
		"name": "TriageCheck", "key": "TC", "lead_agent_id": leadID, "dispatch_mode": "autonomous",
	})
	expectStatus(t, projResp, http.StatusCreated, "create project")
	projectID := str(projResp.body, "id")
	leadTopicID := str(projResp.body, "lead_topic_id")

	taskResp := env.req(http.MethodPost, base+"/projects/"+projectID+"/tasks", ownerToken, map[string]any{
		"title": "Worker task", "status": "todo", "assignee_kind": "agent", "assignee_id": leadID,
	})
	expectStatus(t, taskResp, http.StatusCreated, "create task")
	taskID := str(taskResp.body, "id")
	dispResp := env.req(http.MethodPost, base+"/projects/"+projectID+"/tasks/"+taskID+"/dispatch", ownerToken, map[string]any{})
	expectStatus(t, dispResp, http.StatusOK, "dispatch task")
	taskTopicID := str(dispResp.body, "topic_id")

	// Claim and start/finish the task run so we get a valid run token to post interactive blocks.
	taskClaim := env.req(http.MethodPost, "/api/v1/machines/runs/claim", machineToken, map[string]any{
		"daemon_instance": "pt-d", "capacity": 1,
	})
	expectStatus(t, taskClaim, http.StatusOK, "claim task run")
	taskLease, _ := taskClaim.body["lease"].(map[string]any)
	if taskLease == nil || str(taskLease, "topic_id") != taskTopicID {
		t.Fatalf("expected task lease on %s, got %s", taskTopicID, taskClaim.raw)
	}
	if _, guidelines, ok := strings.Cut(str(taskLease, "dynamic_context"), "\n## 如何回应\n"); !ok {
		t.Fatalf("expected responding guidelines section in task prompt")
	} else if strings.Contains(guidelines, "--form-file") || !strings.Contains(guidelines, "project task report --status blocked") {
		t.Fatalf("project_task responding guidelines must replace user-form instructions with Lead blocker report:\n%s", guidelines)
	}
	taskRunToken := str(taskLease, "run_token")

	// Post both a form and a confirm block inside the project_task topic.
	taskFormPost := env.req(http.MethodPost, base+"/topics/"+taskTopicID+"/messages", taskRunToken, map[string]any{
		"body_format": "markdown",
		"body":        "Task asks for confirmation",
		"blocks": []map[string]any{
			{
				"id":     "task-form-1",
				"type":   "form",
				"title":  "Task Plan Confirmation",
				"fields": []map[string]any{{"name": "choice", "label": "Choice", "type": "text"}},
			},
			{
				"id":       "task-confirm-1",
				"type":     "confirm",
				"title":    "Confirm Task Action",
				"severity": "danger",
			},
		},
	})
	expectStatus(t, taskFormPost, http.StatusOK, "post form/confirm in project_task")

	// Neither block from project_task may appear in user's triage inbox.
	triageBefore := env.req(http.MethodGet, base+"/triage", ownerToken, nil)
	expectStatus(t, triageBefore, http.StatusOK, "list triage after task form")
	if items := sliceOf(triageBefore.body["items"]); len(items) != 0 {
		t.Fatalf("project_task interactive blocks must not appear in user triage, got %s", triageBefore.raw)
	}

	// Post a form block in the Lead Room; it SHOULD appear in user's triage inbox.
	leadFormPost := env.req(http.MethodPost, base+"/topics/"+leadTopicID+"/messages", ownerToken, map[string]any{
		"body_format": "markdown",
		"body":        "Lead asks user to confirm plan",
		"blocks": []map[string]any{
			{
				"id":     "lead-form-1",
				"type":   "form",
				"title":  "Lead Plan Confirmation",
				"fields": []map[string]any{{"name": "approve", "label": "Approve", "type": "text"}},
			},
		},
	})
	expectStatus(t, leadFormPost, http.StatusOK, "post form in project_lead")

	triageAfter := env.req(http.MethodGet, base+"/triage", ownerToken, nil)
	expectStatus(t, triageAfter, http.StatusOK, "list triage after lead form")
	triageItems := sliceOf(triageAfter.body["items"])
	if len(triageItems) != 1 {
		t.Fatalf("expected exactly 1 triage item (from project_lead only), got %s", triageAfter.raw)
	}
	if item, _ := triageItems[0].(map[string]any); str(item, "topic_id") != leadTopicID {
		t.Fatalf("expected triage item from lead topic %s, got %s", leadTopicID, triageAfter.raw)
	}

	// Finish the task run and drain any pending lead runs.
	expectStatus(t, env.req(http.MethodPost, "/api/v1/machines/runs/"+str(taskLease, "run_id")+"/started", machineToken, map[string]any{
		"attempt_id": str(taskLease, "attempt_id"), "daemon_instance": "pt-d",
		"tool": "claude-code", "tool_version": "1.0.0",
		"session_reuse": "new", "dir_reuse": "new",
		"session_ref": "sess-pt-1", "dir_ref": str(taskLease, "dir_ref"),
		"started_at": time.Now().UTC().Format(time.RFC3339),
	}), http.StatusOK, "start task run")
	expectStatus(t, env.req(http.MethodPost, "/api/v1/machines/runs/"+str(taskLease, "run_id")+"/result", machineToken, map[string]any{
		"attempt_id": str(taskLease, "attempt_id"), "daemon_instance": "pt-d",
		"state": "succeeded", "outcome": "replied", "duration_ms": 20,
		"session_ref": "sess-pt-1", "dir_ref": str(taskLease, "dir_ref"),
		"reply": map[string]any{"body_format": "markdown", "body": "done"},
	}), http.StatusOK, "finish task run")

	// Drain lead wakeup triggered by the user's message in leadTopicID.
	leadClaim1 := env.req(http.MethodPost, "/api/v1/machines/runs/claim", machineToken, map[string]any{
		"daemon_instance": "pt-d", "capacity": 1,
	})
	if l1, _ := leadClaim1.body["lease"].(map[string]any); l1 != nil {
		expectStatus(t, env.req(http.MethodPost, "/api/v1/machines/runs/"+str(l1, "run_id")+"/started", machineToken, map[string]any{
			"attempt_id": str(l1, "attempt_id"), "daemon_instance": "pt-d",
			"tool": "claude-code", "tool_version": "1.0.0",
			"session_reuse": "new", "dir_reuse": "new",
			"session_ref": "sess-lead-1", "dir_ref": str(l1, "dir_ref"),
			"started_at": time.Now().UTC().Format(time.RFC3339),
		}), http.StatusOK, "start lead run 1")
		expectStatus(t, env.req(http.MethodPost, "/api/v1/machines/runs/"+str(l1, "run_id")+"/result", machineToken, map[string]any{
			"attempt_id": str(l1, "attempt_id"), "daemon_instance": "pt-d",
			"state": "succeeded", "outcome": "replied", "duration_ms": 20,
			"session_ref": "sess-lead-1", "dir_ref": str(l1, "dir_ref"),
			"reply": map[string]any{"body_format": "markdown", "body": "ok"},
		}), http.StatusOK, "finish lead run 1")
	}

	// Mark Lead Room topic status=done; sending a plain user message WITHOUT @mention must STILL
	// auto-trigger Lead directly instead of requiring @mention.
	expectStatus(t, env.req(http.MethodPatch, base+"/topics/"+leadTopicID, ownerToken, map[string]any{
		"status": "done",
	}), http.StatusOK, "mark lead topic done")

	expectStatus(t, env.req(http.MethodPost, base+"/topics/"+leadTopicID+"/messages", ownerToken, map[string]any{
		"body_format": "markdown", "body": "Continue with next milestone without mentioning",
	}), http.StatusOK, "post plain follow-up in done lead topic")

	leadClaim2 := env.req(http.MethodPost, "/api/v1/machines/runs/claim", machineToken, map[string]any{
		"daemon_instance": "pt-d", "capacity": 1,
	})
	expectStatus(t, leadClaim2, http.StatusOK, "claim lead run after done status")
	l2, _ := leadClaim2.body["lease"].(map[string]any)
	if l2 == nil || str(l2, "topic_id") != leadTopicID {
		t.Fatalf("active project_lead must still auto-trigger Lead without @mention after status=done, got %s", leadClaim2.raw)
	}
	if strings.Contains(str(l2, "dynamic_context"), "指定发言") {
		t.Fatalf("resumed project_lead prompt must not tell Lead it switched to directed mode:\n%s", str(l2, "dynamic_context"))
	}

	// Linked standard topics emit project.updated on create and overview-visible updates,
	// while private linked topics stay scoped to topic participants.
	memberToken, _ := env.inviteUser(ownerToken, wsID, "pt-member@example.dev", "Member", "member")
	latestSeq := func(tok string) int64 {
		var after int64
		for {
			ev := env.req(http.MethodGet, fmt.Sprintf("%s/events?after_sequence=%d&limit=50", base, after), tok, nil)
			expectStatus(t, ev, http.StatusOK, "list events cursor")
			cursor, _ := ev.body["cursor"].(map[string]any)
			if next, ok := cursor["after_sequence"].(float64); ok && int64(next) > after {
				after = int64(next)
			}
			hasMore, _ := cursor["has_more"].(bool)
			if !hasMore {
				return after
			}
		}
	}
	hasProjectUpdated := func(tok string, after int64) bool {
		ev := env.req(http.MethodGet, fmt.Sprintf("%s/events?after_sequence=%d&limit=50", base, after), tok, nil)
		expectStatus(t, ev, http.StatusOK, "list project.updated events")
		for _, raw := range sliceOf(ev.body["items"]) {
			m, _ := raw.(map[string]any)
			if str(m, "type") != string(v1.EventProjectUpdated) {
				continue
			}
			subj, _ := m["subject"].(map[string]any)
			if str(subj, "project_id") == projectID {
				return true
			}
		}
		return false
	}

	seqBeforePub := latestSeq(memberToken)
	pubTopic := env.req(http.MethodPost, base+"/topics", ownerToken, map[string]any{
		"title": "Public Linked Topic", "visibility": "public", "mode": "free", "project_id": projectID,
		"first_message": map[string]any{"body_format": "markdown", "body": "hello"},
	})
	expectStatus(t, pubTopic, http.StatusCreated, "create linked public topic")
	pubTopicID := str(pubTopic.body, "id")
	if !hasProjectUpdated(memberToken, seqBeforePub) {
		t.Fatalf("expected project.updated event for member after linked public topic creation")
	}

	seqBeforeRename := latestSeq(memberToken)
	expectStatus(t, env.req(http.MethodPatch, base+"/topics/"+pubTopicID, ownerToken, map[string]any{
		"title": "Renamed Linked Topic",
	}), http.StatusOK, "rename linked public topic")
	if !hasProjectUpdated(memberToken, seqBeforeRename) {
		t.Fatalf("expected project.updated event for member after linked public topic rename")
	}

	seqBeforePriv := latestSeq(ownerToken)
	memberSeqBeforePriv := latestSeq(memberToken)
	privTopic := env.req(http.MethodPost, base+"/topics", ownerToken, map[string]any{
		"title": "Private Linked Topic", "visibility": "private", "mode": "free", "project_id": projectID,
		"first_message": map[string]any{"body_format": "markdown", "body": "secret"},
	})
	expectStatus(t, privTopic, http.StatusCreated, "create linked private topic")
	if !hasProjectUpdated(ownerToken, seqBeforePriv) {
		t.Fatalf("expected project.updated event for participant after linked private topic creation")
	}
	if hasProjectUpdated(memberToken, memberSeqBeforePriv) {
		t.Fatalf("non-participant member must not receive project.updated for private linked topic")
	}
}

func sliceOf(v any) []any {
	items, _ := v.([]any)
	return items
}
