package httpapi_test

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/topic"
)

// TestRoutingRules covers outcome routing, end decisions, target protection,
// dedupe and the topic's creation-time rule snapshot over the public HTTP API.
func TestRoutingRules(t *testing.T) {
	env := newT07Env(t)
	linToken, linID := env.registerUser("routing@example.dev", "路由")
	workspaceID := env.createWorkspace(linToken, "路由空间")
	machineID := env.seedT07Machine(workspaceID)

	agentA := env.createAgent(linToken, workspaceID, machineID, "产品", "public",
		[]string{"collab.topic.message"})
	agentB := env.createAgent(linToken, workspaceID, machineID, "复核", "public",
		[]string{"collab.topic.message"})
	agentC := env.createAgent(linToken, workspaceID, machineID, "旁人", "public",
		[]string{"collab.topic.message"})

	group := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/work-groups", linToken,
		map[string]any{
			"name": "路由群", "members": []string{agentA, agentB}, "first_handler_agent_id": agentA,
			"routing_rules": []map[string]any{
				{"id": "review", "when": map[string]any{"kind": "outcome", "value": "需复核"},
					"then": map[string]any{"action": "handoff", "agent_ids": []string{agentB}}},
				{"id": "done", "when": map[string]any{"kind": "outcome", "value": "完成"},
					"then": map[string]any{"action": "end", "agent_ids": []string{}}},
			},
		})
	expectStatus(t, group, http.StatusCreated, "create routing group")
	groupID := str(group.body, "id")

	topicResp := env.createTopic(linToken, workspaceID, map[string]any{
		"title": "路由任务", "visibility": "private", "mode": "directed", "group_id": groupID,
		"first_message": map[string]any{"body_format": "markdown", "body": "开始"},
	})
	expectStatus(t, topicResp, http.StatusCreated, "create routing topic")
	topicID := str(topicResp.body, "id")
	handoffPath := "/api/v1/workspaces/" + workspaceID + "/topics/" + topicID + "/handoffs"

	review := env.request(http.MethodPost, handoffPath, linToken, map[string]any{
		"from_agent_id": agentA, "outcome": "需复核", "note": "改动完成", "dedupe_key": "r1",
	})
	expectStatus(t, review, http.StatusCreated, "outcome handoff")
	decision, _ := review.body["decision"].(map[string]any)
	if decision == nil || str(decision, "action") != "handoff" || str(decision, "rule_id") != "review" {
		t.Fatalf("decision = %s", review.raw)
	}
	targets, _ := decision["target_agent_ids"].([]any)
	if len(targets) != 1 || targets[0] != agentB {
		t.Fatalf("targets = %v", decision["target_agent_ids"])
	}
	work, _ := review.body["work_item"].(map[string]any)
	if work == nil || str(work, "agent_id") != agentB {
		t.Fatalf("work item = %s", review.raw)
	}
	handoffID := str(review.body, "handoff_id")
	if handoffID == "" {
		t.Fatal("handoff id missing")
	}

	replay := env.request(http.MethodPost, handoffPath, linToken, map[string]any{
		"from_agent_id": agentA, "outcome": "需复核", "note": "改一下措辞", "dedupe_key": "r1",
	})
	expectStatus(t, replay, http.StatusCreated, "replay handoff")
	if str(replay.body, "handoff_id") != handoffID {
		t.Fatal("duplicate handoff must return the same handoff")
	}

	before := len(env.workItems(linToken, workspaceID, topicID))
	end := env.request(http.MethodPost, handoffPath, linToken, map[string]any{
		"from_agent_id": agentA, "outcome": "完成", "note": "到此结束", "dedupe_key": "r2",
	})
	expectStatus(t, end, http.StatusCreated, "end decision")
	endDecision, _ := end.body["decision"].(map[string]any)
	if endDecision == nil || str(endDecision, "action") != "end" {
		t.Fatalf("end decision = %s", end.raw)
	}
	if str(end.body, "handoff_id") != "" || end.body["work_item"] != nil {
		t.Fatalf("end must not create a handoff or work item: %s", end.raw)
	}
	if after := len(env.workItems(linToken, workspaceID, topicID)); after != before {
		t.Fatalf("end created work: before=%d after=%d", before, after)
	}

	missing := env.request(http.MethodPost, handoffPath, linToken, map[string]any{
		"from_agent_id": agentA, "outcome": "未知", "dedupe_key": "r3",
	})
	expectStatus(t, missing, http.StatusConflict, "unknown outcome")
	expectCode(t, missing, "conflict", "unknown outcome")
	errBody, _ := missing.body["error"].(map[string]any)
	details, _ := errBody["details"].(map[string]any)
	if details == nil || details["reason"] != "no_route" {
		t.Fatalf("no_route details = %s", missing.raw)
	}
	if allowed, _ := details["allowed_outcomes"].([]any); len(allowed) != 2 {
		t.Fatalf("allowed outcomes = %v", details["allowed_outcomes"])
	}

	override := env.request(http.MethodPost, handoffPath, linToken, map[string]any{
		"from_agent_id": agentA, "to_agent_id": agentC, "outcome": "需复核", "dedupe_key": "r4",
	})
	expectStatus(t, override, http.StatusForbidden, "fixed target cannot be overridden")
	expectCode(t, override, "forbidden", "fixed target cannot be overridden")

	// Group recipes may target fixed members only inside the roster; rule steps stay open.
	outside := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/automations", linToken,
		map[string]any{
			"work_group_id": groupID, "name": "越界流程", "enabled": false,
			"trigger": map[string]any{"kind": "manual"},
			"steps": []map[string]any{{
				"kind": "agent", "target": "fixed", "agent_id": agentC, "instruction": "处理",
			}},
		})
	expectStatus(t, outside, http.StatusBadRequest, "fixed target outside group")
	expectCode(t, outside, "invalid_argument", "fixed target outside group")

	valid := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/automations", linToken,
		map[string]any{
			"work_group_id": groupID, "name": "群流程", "enabled": false,
			"trigger": map[string]any{"kind": "manual"},
			"steps": []map[string]any{
				{"kind": "agent", "target": "fixed", "agent_id": agentB, "instruction": "复核"},
				{"kind": "handoff", "outcome": "完成", "note": "交回"},
			},
		})
	expectStatus(t, valid, http.StatusCreated, "create group workflow")
	steps, _ := valid.body["steps"].([]any)
	if len(steps) != 2 || str(steps[0].(map[string]any), "target") != "fixed" ||
		str(steps[1].(map[string]any), "kind") != "handoff" {
		t.Fatalf("workflow steps = %s", valid.raw)
	}

	// A rule can start an automation in the same topic.
	triage := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/automations", linToken,
		map[string]any{
			"name": "分诊自动化", "enabled": true, "trigger": map[string]any{"kind": "manual"},
			"steps": []map[string]any{{"kind": "condition", "condition": "结果为空"}},
		})
	expectStatus(t, triage, http.StatusCreated, "create triage automation")
	triageID := str(triage.body, "id")
	autoGroup := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/work-groups", linToken,
		map[string]any{
			"name": "自动群", "members": []string{agentA, agentB}, "first_handler_agent_id": agentA,
			"routing_rules": []map[string]any{{
				"id": "auto", "when": map[string]any{"kind": "outcome", "value": "分诊"},
				"then": map[string]any{"action": "automation", "agent_ids": []string{}, "automation_id": triageID},
			}},
		})
	expectStatus(t, autoGroup, http.StatusCreated, "create automation group")
	autoTopic := env.createTopic(linToken, workspaceID, map[string]any{
		"title": "自动任务", "visibility": "private", "mode": "directed", "group_id": str(autoGroup.body, "id"),
		"first_message": map[string]any{"body_format": "markdown", "body": "开始"},
	})
	expectStatus(t, autoTopic, http.StatusCreated, "create automation topic")
	autoResp := env.request(http.MethodPost,
		"/api/v1/workspaces/"+workspaceID+"/topics/"+str(autoTopic.body, "id")+"/handoffs", linToken,
		map[string]any{"from_agent_id": agentA, "outcome": "分诊", "dedupe_key": "auto-1"})
	expectStatus(t, autoResp, http.StatusCreated, "automation rule handoff")
	autoDecision, _ := autoResp.body["decision"].(map[string]any)
	if autoDecision == nil || str(autoDecision, "action") != "automation" ||
		str(autoDecision, "automation_id") != triageID || str(autoDecision, "workflow_run_id") == "" {
		t.Fatalf("automation decision = %s", autoResp.raw)
	}
	if autoResp.body["work_item"] != nil || str(autoResp.body, "handoff_id") != "" {
		t.Fatalf("automation must not create a handoff: %s", autoResp.raw)
	}
	_, recErr := env.topics.Handoff(context.Background(), workspaceID, topic.AgentActor(agentA, linID),
		topic.HandoffInput{
			TopicID: str(autoTopic.body, "id"), FromAgentID: agentA, Outcome: "分诊",
			AutomationRunID: "run-x", DedupeKey: "auto-rec",
		}, identityMeta())
	expectErrorReason(t, recErr, v1.ErrConflict, "automation_recursion", "rule action recursion")

	var sourceRun string
	if err := env.pool.QueryRow(context.Background(), `
		INSERT INTO runs (
			workspace_id, topic_id, round_id, agent_id, work_item_id, correlation_id,
			trigger, input_watermark, origin_user_id, config_version, state)
		SELECT $1, t.id, w.round_id, w.agent_id, w.id, w.source_event_key,
		       'automation', w.input_watermark, $2, 1, 'succeeded'
		FROM topics t
		JOIN topic_work_items w ON w.topic_id = t.id AND w.workspace_id = t.workspace_id
		WHERE t.workspace_id = $1 AND t.id = $3 AND w.agent_id = $4 AND w.state = 'pending'
		LIMIT 1
		RETURNING id::text`, workspaceID, linID, str(autoTopic.body, "id"), agentA).Scan(&sourceRun); err != nil {
		t.Fatal(err)
	}
	_, tracedErr := env.topics.Handoff(context.Background(), workspaceID, topic.AgentActor(agentA, linID),
		topic.HandoffInput{
			TopicID: str(autoTopic.body, "id"), FromAgentID: agentA, Outcome: "分诊",
			SourceRunID: sourceRun, DedupeKey: "auto-traced",
		}, identityMeta())
	expectErrorReason(t, tracedErr, v1.ErrConflict, "automation_recursion", "traced rule action recursion")

	badAutomation := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/work-groups", linToken,
		map[string]any{
			"name": "坏自动群", "members": []string{agentA},
			"routing_rules": []map[string]any{{
				"id": "bad", "when": map[string]any{"kind": "always"},
				"then": map[string]any{"action": "automation", "agent_ids": []string{}, "automation_id": uuid.NewString()},
			}},
		})
	expectStatus(t, badAutomation, http.StatusBadRequest, "unknown automation")
	expectCode(t, badAutomation, "invalid_argument", "unknown automation")

	// A user message in a group topic starts an event recipe in that topic.
	eventWorkflow := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/automations", linToken,
		map[string]any{
			"work_group_id": str(autoGroup.body, "id"), "name": "事件分诊", "enabled": true,
			"trigger": map[string]any{"kind": "event", "event": "message.posted"},
			"steps":   []map[string]any{{"kind": "condition", "condition": "结果为空"}},
		})
	expectStatus(t, eventWorkflow, http.StatusCreated, "create event workflow")
	eventWorkflowID := str(eventWorkflow.body, "id")
	posted := env.request(http.MethodPost,
		"/api/v1/workspaces/"+workspaceID+"/topics/"+str(autoTopic.body, "id")+"/messages", linToken,
		map[string]any{"body_format": "markdown", "body": "触发事件"})
	expectStatus(t, posted, http.StatusOK, "post event message")
	deadline := time.Now().Add(3 * time.Second)
	for {
		var count int
		if err := env.pool.QueryRow(context.Background(),
			`SELECT count(*) FROM workflow_runs WHERE workflow_id = $1`, eventWorkflowID).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("event workflow did not start")
		}
		time.Sleep(20 * time.Millisecond)
	}
	var eventTrigger, eventTopic string
	if err := env.pool.QueryRow(context.Background(), `
		SELECT trigger, coalesce(topic_id::text, '') FROM workflow_runs WHERE workflow_id = $1`,
		eventWorkflowID).Scan(&eventTrigger, &eventTopic); err != nil {
		t.Fatal(err)
	}
	if eventTrigger != "event" || eventTopic != str(autoTopic.body, "id") {
		t.Fatalf("event run trigger=%q topic=%q", eventTrigger, eventTopic)
	}

	// The first message of a topic also emits message.posted for triage recipes.
	firstTopic := env.createTopic(linToken, workspaceID, map[string]any{
		"title": "首条事件", "visibility": "private", "mode": "directed", "group_id": str(autoGroup.body, "id"),
		"first_message": map[string]any{"body_format": "markdown", "body": "第一条就是分诊内容"},
	})
	expectStatus(t, firstTopic, http.StatusCreated, "create first-message topic")
	firstDeadline := time.Now().Add(3 * time.Second)
	for {
		var count int
		if err := env.pool.QueryRow(context.Background(),
			`SELECT count(*) FROM workflow_runs WHERE workflow_id = $1`, eventWorkflowID).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count >= 2 {
			break
		}
		if time.Now().After(firstDeadline) {
			t.Fatal("first message did not trigger message.posted workflow")
		}
		time.Sleep(20 * time.Millisecond)
	}

	// A regular member cannot bind an automation they do not manage.
	memberToken, _ := env.registerUser("member-routing@example.dev", "成员")
	env.invite(linToken, workspaceID, "member-routing@example.dev", "member", memberToken)
	foreignAutomation := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/work-groups", memberToken,
		map[string]any{
			"name": "成员自动群", "members": []string{agentB}, "first_handler_agent_id": agentB,
			"routing_rules": []map[string]any{{
				"id": "foreign", "when": map[string]any{"kind": "always"},
				"then": map[string]any{"action": "automation", "agent_ids": []string{}, "automation_id": triageID},
			}},
		})
	expectStatus(t, foreignAutomation, http.StatusBadRequest, "foreign automation")
	expectCode(t, foreignAutomation, "invalid_argument", "foreign automation")

	// A round cannot forward forever; the 33rd handoff is rejected.
	loopGroup := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/work-groups", linToken,
		map[string]any{
			"name": "循环群", "members": []string{agentA, agentB}, "first_handler_agent_id": agentA,
			"routing_rules": []map[string]any{{
				"id": "open", "when": map[string]any{"kind": "always"},
				"then": map[string]any{"action": "choose", "agent_ids": []string{}},
			}},
		})
	expectStatus(t, loopGroup, http.StatusCreated, "create loop group")
	loopTopic := env.createTopic(linToken, workspaceID, map[string]any{
		"title": "循环任务", "visibility": "private", "mode": "directed", "group_id": str(loopGroup.body, "id"),
		"first_message": map[string]any{"body_format": "markdown", "body": "开始"},
	})
	expectStatus(t, loopTopic, http.StatusCreated, "create loop topic")
	loopPath := "/api/v1/workspaces/" + workspaceID + "/topics/" + str(loopTopic.body, "id") + "/handoffs"
	for i := 0; i < 32; i++ {
		from, to := agentA, agentB
		if i%2 == 1 {
			from, to = agentB, agentA
		}
		resp := env.request(http.MethodPost, loopPath, linToken, map[string]any{
			"from_agent_id": from, "to_agent_id": to, "dedupe_key": fmt.Sprintf("loop-%d", i),
		})
		expectStatus(t, resp, http.StatusCreated, fmt.Sprintf("handoff %d", i))
	}
	tooMany := env.request(http.MethodPost, loopPath, linToken, map[string]any{
		"from_agent_id": agentA, "to_agent_id": agentB, "dedupe_key": "loop-32",
	})
	expectStatus(t, tooMany, http.StatusConflict, "handoff chain limit")
	expectCode(t, tooMany, "conflict", "handoff chain limit")

	// A group edit changes new topics only; this topic keeps the review rule.
	updated := env.request(http.MethodPut, "/api/v1/workspaces/"+workspaceID+"/work-groups/"+groupID, linToken,
		map[string]any{
			"name": "路由群", "members": []string{agentA, agentB}, "first_handler_agent_id": agentA,
			"routing_rules": []map[string]any{
				{"id": "review", "when": map[string]any{"kind": "outcome", "value": "需复核"},
					"then": map[string]any{"action": "handoff", "agent_ids": []string{agentA}}},
			},
		})
	expectStatus(t, updated, http.StatusOK, "update routing group")
	snapshot := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/topics/"+topicID, linToken, nil)
	expectStatus(t, snapshot, http.StatusOK, "read topic snapshot")
	groupSnapshot, _ := snapshot.body["group"].(map[string]any)
	rules, _ := groupSnapshot["routing_rules"].([]any)
	if len(rules) != 2 || str(rules[0].(map[string]any), "id") != "review" {
		t.Fatalf("topic must keep its routing snapshot: %s", snapshot.raw)
	}
}
