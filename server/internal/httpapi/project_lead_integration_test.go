package httpapi_test

import (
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

func sliceOf(v any) []any {
	items, _ := v.([]any)
	return items
}
