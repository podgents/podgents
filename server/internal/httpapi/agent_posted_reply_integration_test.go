package httpapi_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// A run that posts its own message owns the reply: the tool's final output is a summary then, and
// reporting it must not append a second message to the topic.
func TestRunPostedMessageIsTheReply(t *testing.T) {
	env := newT05EnvWithSchema(t, "podgents_agent_posted_reply")
	token, _ := env.registerUser("lin@example.dev", "林澈")
	created := env.request(http.MethodPost, "/api/v1/workspaces", token, map[string]any{"name": "甲空间"})
	expectStatus(t, created, http.StatusCreated, "create workspace")
	workspaceID := str(created.body, "id")
	machineID, machineToken := env.enrollMachine(token, workspaceID, 2)
	agentID := env.createRunAgent(token, workspaceID, machineID, "甲智能体")
	granted := env.request(http.MethodPut,
		"/api/v1/workspaces/"+workspaceID+"/agents/"+agentID+"/permissions", token,
		map[string]any{"permission_points": []string{string(v1.PermAppRelease), string(v1.PermTopicMessage)}})
	expectStatus(t, granted, http.StatusOK, "grant topic message")

	topic := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics", token, map[string]any{
		"title": "发布前检查", "visibility": "public", "mode": "directed",
		"participants": []map[string]any{{"kind": "agent", "id": agentID}},
		"first_message": map[string]any{
			"body_format": "markdown", "body": "看下发布前还有什么风险", "mentions": []string{agentID},
		},
	})
	expectStatus(t, topic, http.StatusCreated, "create topic")
	topicID := str(topic.body, "id")

	lease := leaseOf(t, env.claim(machineToken), "claim run")
	runID, attemptID := str(lease, "run_id"), str(lease, "attempt_id")
	runToken := str(lease, "run_token")
	if runToken == "" {
		t.Fatal("lease must carry a run token")
	}

	started := env.startRun(machineToken, runID, attemptID, map[string]any{
		"session_reuse": "new", "dir_reuse": "new", "dir_ref": dirRef(workspaceID, topicID, agentID),
	})
	expectStatus(t, started, http.StatusOK, "start run")

	posted := env.request(http.MethodPost,
		"/api/v1/workspaces/"+workspaceID+"/topics/"+topicID+"/messages", runToken,
		map[string]any{"body_format": "markdown", "body": "风险有三条：…"})
	expectStatus(t, posted, http.StatusOK, "post as the run")
	postedID := str(posted.body, "id")

	result := env.reportResult(machineToken, runID, map[string]any{
		"attempt_id": attemptID, "daemon_instance": "daemon-test-1", "state": "succeeded",
		"outcome": "replied", "duration_ms": 300,
		"reply": map[string]any{"body_format": "markdown", "body": "我已经把结论发在上面了。"},
	})
	expectStatus(t, result, http.StatusOK, "report result")
	if got := str(result.body, "result_message_id"); got != postedID {
		t.Fatalf("result_message_id = %q, want the posted message %q", got, postedID)
	}

	agentMessages := 0
	for _, item := range env.messages(token, workspaceID, topicID) {
		if str(item, "author_kind") == "agent" && str(item, "author_id") == agentID {
			agentMessages++
			if str(item, "body") != "风险有三条：…" {
				t.Fatalf("unexpected agent message body: %v", item["body"])
			}
		}
	}
	if agentMessages != 1 {
		t.Fatalf("agent messages = %d, want exactly the one the run posted", agentMessages)
	}

	// The run's own message is its reply: it must close the work item, or the agent can never
	// claim another message in this topic and the UI keeps showing a queued reply.
	workItems := env.workItems(token, workspaceID, topicID)
	if len(workItems) != 1 {
		t.Fatalf("work items = %d, want 1", len(workItems))
	}
	if state, outcome := str(workItems[0], "state"), str(workItems[0], "outcome"); state != "completed" || outcome != "replied" {
		t.Fatalf("work item state = %q outcome = %q, want completed/replied", state, outcome)
	}
	topicDetail := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/topics/"+topicID, token, nil)
	expectStatus(t, topicDetail, http.StatusOK, "read topic")
	if pending := num(topicDetail.body, "pending_work"); pending != 0 {
		t.Fatalf("pending_work = %v, want 0", pending)
	}
	for _, item := range env.messages(token, workspaceID, topicID) {
		if str(item, "author_kind") == "user" && str(item, "state") != "processed" {
			t.Fatalf("triggering message state = %q, want processed", str(item, "state"))
		}
	}

	detail := env.runDetail(token, workspaceID, runID)
	if str(detail, "result_outcome") != "replied" {
		t.Fatalf("result_outcome = %q, want replied", str(detail, "result_outcome"))
	}
}

// A run that posted nothing still publishes its final output, but an oversized body is replaced by
// a notice instead of pasting a stream dump into the topic.
func TestOversizedFallbackReplyIsNotPublished(t *testing.T) {
	env := newT05EnvWithSchema(t, "podgents_agent_oversized_reply")
	token, _ := env.registerUser("lin@example.dev", "林澈")
	created := env.request(http.MethodPost, "/api/v1/workspaces", token, map[string]any{"name": "甲空间"})
	expectStatus(t, created, http.StatusCreated, "create workspace")
	workspaceID := str(created.body, "id")
	machineID, machineToken := env.enrollMachine(token, workspaceID, 2)
	agentID := env.createRunAgent(token, workspaceID, machineID, "甲智能体")

	topic := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics", token, map[string]any{
		"title": "长输出", "visibility": "public", "mode": "directed",
		"participants": []map[string]any{{"kind": "agent", "id": agentID}},
		"first_message": map[string]any{
			"body_format": "markdown", "body": "跑一下", "mentions": []string{agentID},
		},
	})
	expectStatus(t, topic, http.StatusCreated, "create topic")
	topicID := str(topic.body, "id")

	lease := leaseOf(t, env.claim(machineToken), "claim run")
	runID, attemptID := str(lease, "run_id"), str(lease, "attempt_id")
	started := env.startRun(machineToken, runID, attemptID, map[string]any{
		"session_reuse": "new", "dir_reuse": "new", "dir_ref": dirRef(workspaceID, topicID, agentID),
	})
	expectStatus(t, started, http.StatusOK, "start run")

	dump := strings.Repeat("tool call: read /tmp/file\n", 600)
	expectStatus(t, env.reportResult(machineToken, runID, map[string]any{
		"attempt_id": attemptID, "daemon_instance": "daemon-test-1", "state": "succeeded",
		"outcome": "replied", "duration_ms": 300,
		"reply": map[string]any{"body_format": "markdown", "body": dump},
	}), http.StatusOK, "report oversized result")

	var published string
	for _, item := range env.messages(token, workspaceID, topicID) {
		if str(item, "author_kind") == "agent" && str(item, "author_id") == agentID {
			published = str(item, "body")
		}
	}
	if published == "" {
		t.Fatal("a run without its own message must still publish something")
	}
	if strings.Contains(published, "tool call") {
		t.Fatalf("raw stream output must not be published:\n%s", published)
	}
	if !strings.Contains(published, "没有原样发布") {
		t.Fatalf("published body should explain why it was not posted: %q", published)
	}
}

// Self-posted agent messages resolve @name mentions in the body, matching AppendAgentMessage,
// so directed topics wake mentioned agents without requiring explicit --mention flags.
func TestRunPostedMessageBodyMentionsWakeTargetAgent(t *testing.T) {
	env := newT05EnvWithSchema(t, "podgents_agent_posted_mentions")
	token, linID := env.registerUser("lin@example.dev", "林澈")
	created := env.request(http.MethodPost, "/api/v1/workspaces", token, map[string]any{"name": "甲空间"})
	expectStatus(t, created, http.StatusCreated, "create workspace")
	workspaceID := str(created.body, "id")
	machineID, machineToken := env.enrollMachine(token, workspaceID, 2)
	agentA := env.createRunAgent(token, workspaceID, machineID, "甲智能体")
	agentB := env.createRunAgent(token, workspaceID, machineID, "乙智能体")
	agentC := env.createRunAgent(token, workspaceID, machineID, "丙智能体")
	for _, agentID := range []string{agentA, agentB} {
		granted := env.request(http.MethodPut,
			"/api/v1/workspaces/"+workspaceID+"/agents/"+agentID+"/permissions", token,
			map[string]any{"permission_points": []string{string(v1.PermTopicMessage)}})
		expectStatus(t, granted, http.StatusOK, "grant topic message")
	}

	topic := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics", token, map[string]any{
		"title": "指定发言联调", "visibility": "public", "mode": "directed",
		"participants": []map[string]any{
			{"kind": "agent", "id": agentA},
			{"kind": "agent", "id": agentB},
			{"kind": "agent", "id": agentC},
		},
		"first_message": map[string]any{
			"body_format": "markdown", "body": "请甲先处理", "mentions": []string{agentA},
		},
	})
	expectStatus(t, topic, http.StatusCreated, "create directed topic")
	topicID := str(topic.body, "id")

	leaseA := leaseOf(t, env.claim(machineToken), "claim agent A")
	runA, attemptA, tokenA := str(leaseA, "run_id"), str(leaseA, "attempt_id"), str(leaseA, "run_token")
	expectStatus(t, env.startRun(machineToken, runA, attemptA, map[string]any{
		"session_reuse": "new", "dir_reuse": "new", "dir_ref": dirRef(workspaceID, topicID, agentA),
	}), http.StatusOK, "start agent A")

	postedA := env.request(http.MethodPost,
		"/api/v1/workspaces/"+workspaceID+"/topics/"+topicID+"/messages", tokenA,
		map[string]any{"body_format": "markdown", "body": "预检完成。@甲智能体 @乙智能体 @林澈 帮忙复核。"})
	expectStatus(t, postedA, http.StatusOK, "post agent A message")
	postedAID := str(postedA.body, "id")
	if got := stringSliceField(postedA.body, "mentions"); !slices.Equal(got, []string{agentA, agentB, linID}) {
		t.Fatalf("posted mentions = %v, want [%s %s %s]", got, agentA, agentB, linID)
	}
	if got := str(postedA.body, "state"); got != "delivered" {
		t.Fatalf("posted state = %q, want delivered", got)
	}

	items := env.workItems(token, workspaceID, topicID)
	if len(items) != 2 {
		t.Fatalf("work items = %d, want 2 (initial A and mentioned B): %v", len(items), items)
	}
	var workB map[string]any
	for _, item := range items {
		if str(item, "agent_id") == agentB {
			workB = item
		}
	}
	if workB == nil || str(workB, "state") != "pending" || str(workB, "trigger_message_id") != postedAID {
		t.Fatalf("expected pending work item for agent B triggered by %s, got %v", postedAID, workB)
	}
	if got := stringSliceField(workB, "triggers"); !slices.Equal(got, []string{"mention"}) {
		t.Fatalf("agent B triggers = %v, want [mention]", got)
	}

	expectStatus(t, env.reportResult(machineToken, runA, map[string]any{
		"attempt_id": attemptA, "daemon_instance": "daemon-test-1", "state": "succeeded",
		"outcome": "replied", "duration_ms": 200,
		"reply": map[string]any{"body_format": "markdown", "body": "已发出"},
	}), http.StatusOK, "report agent A result")

	leaseB := leaseOf(t, env.claim(machineToken), "claim agent B")
	if got := str(leaseB, "agent_id"); got != agentB {
		t.Fatalf("claimed agent = %q, want %q", got, agentB)
	}
	if dynamic := str(leaseB, "dynamic_context"); !strings.Contains(dynamic, "有人 @ 了你") {
		t.Fatalf("agent B dynamic_context missing mention trigger:\n%s", dynamic)
	}
	runB, attemptB, tokenB := str(leaseB, "run_id"), str(leaseB, "attempt_id"), str(leaseB, "run_token")
	expectStatus(t, env.startRun(machineToken, runB, attemptB, map[string]any{
		"session_reuse": "new", "dir_reuse": "new", "dir_ref": dirRef(workspaceID, topicID, agentB),
	}), http.StatusOK, "start agent B")

	// Explicit mentions and body @mentions are merged and deduplicated before trigger evaluation.
	postedB := env.request(http.MethodPost,
		"/api/v1/workspaces/"+workspaceID+"/topics/"+topicID+"/messages", tokenB,
		map[string]any{
			"body_format": "markdown",
			"body":        "@丙智能体 @甲智能体 继续推进。",
			"mentions":    []string{agentC},
		})
	expectStatus(t, postedB, http.StatusOK, "post agent B message")
	postedBID := str(postedB.body, "id")
	if got := stringSliceField(postedB.body, "mentions"); !slices.Equal(got, []string{agentC, agentA}) {
		t.Fatalf("merged mentions = %v, want [%s %s]", got, agentC, agentA)
	}
	triggeredFromB := map[string][]string{}
	for _, item := range env.workItems(token, workspaceID, topicID) {
		if str(item, "trigger_message_id") == postedBID {
			triggeredFromB[str(item, "agent_id")] = stringSliceField(item, "triggers")
		}
	}
	if len(triggeredFromB) != 2 || !slices.Equal(triggeredFromB[agentA], []string{"mention"}) || !slices.Equal(triggeredFromB[agentC], []string{"mention"}) {
		t.Fatalf("triggers from agent B message = %v, want mention for A and C", triggeredFromB)
	}

	// User posts keep the explicit mentions contract and do not parse body text automatically.
	beforeUserPost := len(env.workItems(token, workspaceID, topicID))
	userPost := env.request(http.MethodPost,
		"/api/v1/workspaces/"+workspaceID+"/topics/"+topicID+"/messages", token,
		map[string]any{"body_format": "markdown", "body": "@丙智能体 仅文本提及"})
	expectStatus(t, userPost, http.StatusOK, "post user message without explicit mentions")
	if got := stringSliceField(userPost.body, "mentions"); len(got) != 0 {
		t.Fatalf("user post mentions = %v, want empty", got)
	}
	if got := str(userPost.body, "state"); got != "processed" {
		t.Fatalf("user post state = %q, want processed", got)
	}
	if got := len(env.workItems(token, workspaceID, topicID)); got != beforeUserPost {
		t.Fatalf("user post created unexpected work items: got %d, want %d", got, beforeUserPost)
	}
}

func stringSliceField(body map[string]any, key string) []string {
	raw, _ := body[key].([]any)
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		if value, ok := item.(string); ok {
			out = append(out, value)
		}
	}
	return out
}

// Agent-created root topics and subtopics preserve agent identity and resolve @name mentions in
// first_message.body; subtopics stay dormant until POST /start and skip agent self-mentions.
func TestRunCreatedTopicAndSubtopicBodyMentionsWakeTargetAgent(t *testing.T) {
	env := newT05EnvWithSchema(t, "podgents_agent_created_mentions")
	token, linID := env.registerUser("lin@example.dev", "林澈")
	created := env.request(http.MethodPost, "/api/v1/workspaces", token, map[string]any{"name": "甲空间"})
	expectStatus(t, created, http.StatusCreated, "create workspace")
	workspaceID := str(created.body, "id")
	machineID, machineToken := env.enrollMachine(token, workspaceID, 4)
	agentA := env.createRunAgent(token, workspaceID, machineID, "甲智能体")
	agentB := env.createRunAgent(token, workspaceID, machineID, "乙智能体")
	agentC := env.createRunAgent(token, workspaceID, machineID, "丙智能体")
	expectStatus(t, env.request(http.MethodPut,
		"/api/v1/workspaces/"+workspaceID+"/agents/"+agentA+"/permissions", token,
		map[string]any{"permission_points": []string{
			string(v1.PermTopicMessage),
			string(v1.PermTopicCreate),
			string(v1.PermSubtopicCreate),
		}}), http.StatusOK, "grant agent A topic and subtopic permissions")

	parent := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics", token, map[string]any{
		"title": "父话题", "visibility": "public", "mode": "directed",
		"participants": []map[string]any{
			{"kind": "agent", "id": agentA},
			{"kind": "agent", "id": agentB},
			{"kind": "agent", "id": agentC},
		},
		"first_message": map[string]any{
			"body_format": "markdown", "body": "请甲拆任务", "mentions": []string{agentA},
		},
	})
	expectStatus(t, parent, http.StatusCreated, "create parent topic")
	parentID := str(parent.body, "id")

	leaseA := leaseOf(t, env.claim(machineToken), "claim agent A")
	runA, attemptA, tokenA := str(leaseA, "run_id"), str(leaseA, "attempt_id"), str(leaseA, "run_token")
	expectStatus(t, env.startRun(machineToken, runA, attemptA, map[string]any{
		"session_reuse": "new", "dir_reuse": "new", "dir_ref": dirRef(workspaceID, parentID, agentA),
	}), http.StatusOK, "start agent A")

	// Agent-created directed root topic merges explicit and body @mentions and ignores self-mentions.
	rootTopic := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics", tokenA, map[string]any{
		"title": "新建根话题", "visibility": "public", "mode": "directed",
		"participants": []map[string]any{
			{"kind": "agent", "id": agentA},
			{"kind": "agent", "id": agentB},
			{"kind": "agent", "id": agentC},
			{"kind": "user", "id": linID},
		},
		"first_message": map[string]any{
			"body_format": "markdown",
			"body":        "@甲智能体 @乙智能体 @林澈 请排查",
			"mentions":    []string{agentC},
		},
	})
	expectStatus(t, rootTopic, http.StatusCreated, "agent creates root topic")
	rootID := str(rootTopic.body, "id")
	if creator, _ := rootTopic.body["creator"].(map[string]any); str(creator, "kind") != "agent" || str(creator, "id") != agentA {
		t.Fatalf("root topic creator = %v, want agent %s", rootTopic.body["creator"], agentA)
	}
	rootMsgs := env.messages(token, workspaceID, rootID)
	if len(rootMsgs) != 1 {
		t.Fatalf("root messages = %d, want 1", len(rootMsgs))
	}
	if str(rootMsgs[0], "author_kind") != "agent" || str(rootMsgs[0], "author_id") != agentA {
		t.Fatalf("root first message author = %s/%s, want agent/%s", str(rootMsgs[0], "author_kind"), str(rootMsgs[0], "author_id"), agentA)
	}
	if got := stringSliceField(rootMsgs[0], "mentions"); !slices.Equal(got, []string{agentC, agentA, agentB, linID}) {
		t.Fatalf("root first message mentions = %v, want [%s %s %s %s]", got, agentC, agentA, agentB, linID)
	}
	rootTriggers := map[string][]string{}
	for _, item := range env.workItems(token, workspaceID, rootID) {
		rootTriggers[str(item, "agent_id")] = stringSliceField(item, "triggers")
	}
	if len(rootTriggers) != 2 || !slices.Equal(rootTriggers[agentB], []string{"mention"}) || !slices.Equal(rootTriggers[agentC], []string{"mention"}) {
		t.Fatalf("root topic work items = %v, want mention only for B and C", rootTriggers)
	}

	// Agent-created directed subtopic stays dormant until start, then wakes only the mentioned peer.
	child := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics/"+parentID+"/subtopics", tokenA, map[string]any{
		"title": "子任务", "mode": "directed",
		"owner": map[string]any{"kind": "agent", "id": agentA},
		"participants": []map[string]any{
			{"kind": "agent", "id": agentA},
			{"kind": "agent", "id": agentB},
			{"kind": "agent", "id": agentC},
			{"kind": "user", "id": linID},
		},
		"first_message": map[string]any{
			"body_format": "markdown",
			"body":        "@甲智能体 @乙智能体 帮忙看下子任务",
		},
	})
	expectStatus(t, child, http.StatusCreated, "agent creates subtopic")
	childID := str(child.body, "id")
	if creator, _ := child.body["creator"].(map[string]any); str(creator, "kind") != "agent" || str(creator, "id") != agentA {
		t.Fatalf("subtopic creator = %v, want agent %s", child.body["creator"], agentA)
	}
	if child.body["started_at"] != nil || child.body["round"] != nil {
		t.Fatalf("new subtopic must remain dormant: started_at=%v round=%v", child.body["started_at"], child.body["round"])
	}
	if items := env.workItems(token, workspaceID, childID); len(items) != 0 {
		t.Fatalf("dormant subtopic work items = %v, want empty", items)
	}
	childMsgs := env.messages(token, workspaceID, childID)
	if len(childMsgs) != 1 || str(childMsgs[0], "author_kind") != "agent" || str(childMsgs[0], "author_id") != agentA {
		t.Fatalf("subtopic first message = %v, want author agent/%s", childMsgs, agentA)
	}
	if got := stringSliceField(childMsgs[0], "mentions"); !slices.Equal(got, []string{agentA, agentB}) {
		t.Fatalf("subtopic first message mentions = %v, want [%s %s]", got, agentA, agentB)
	}

	startedChild := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics/"+childID+"/start", tokenA, map[string]any{})
	expectStatus(t, startedChild, http.StatusOK, "agent starts subtopic")
	childItems := env.workItems(token, workspaceID, childID)
	if len(childItems) != 1 || str(childItems[0], "agent_id") != agentB || !slices.Equal(stringSliceField(childItems[0], "triggers"), []string{"mention"}) {
		t.Fatalf("started subtopic work items = %v, want mention only for B", childItems)
	}

	// A delegating agent can also start a private subtopic it created without adding itself as a participant.
	privParent := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics", token, map[string]any{
		"title": "私有父话题", "visibility": "private", "mode": "directed",
		"participants": []map[string]any{
			{"kind": "agent", "id": agentA},
			{"kind": "agent", "id": agentB},
			{"kind": "agent", "id": agentC},
		},
		"first_message": map[string]any{"body_format": "markdown", "body": "私有背景"},
	})
	expectStatus(t, privParent, http.StatusCreated, "create private parent")
	delegated := env.request(http.MethodPost,
		"/api/v1/workspaces/"+workspaceID+"/topics/"+str(privParent.body, "id")+"/subtopics", tokenA,
		map[string]any{
			"title": "委派子任务", "mode": "directed",
			"owner": map[string]any{"kind": "agent", "id": agentC},
			"participants": []map[string]any{
				{"kind": "agent", "id": agentB},
				{"kind": "agent", "id": agentC},
			},
			"first_message": map[string]any{"body_format": "markdown", "body": "@乙智能体 单独处理"},
		})
	expectStatus(t, delegated, http.StatusCreated, "agent creates delegated private subtopic")
	delegatedID := str(delegated.body, "id")
	expectStatus(t, env.request(http.MethodPost,
		"/api/v1/workspaces/"+workspaceID+"/topics/"+delegatedID+"/start", tokenA, map[string]any{}),
		http.StatusOK, "agent starts delegated private subtopic")
	delegatedItems := env.workItems(token, workspaceID, delegatedID)
	if len(delegatedItems) != 1 || str(delegatedItems[0], "agent_id") != agentB || !slices.Equal(stringSliceField(delegatedItems[0], "triggers"), []string{"mention"}) {
		t.Fatalf("delegated subtopic work items = %v, want mention only for B", delegatedItems)
	}

	// User-created topics and subtopics keep the explicit mentions contract.
	userRoot := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics", token, map[string]any{
		"title": "用户根话题", "visibility": "public", "mode": "directed",
		"participants":  []map[string]any{{"kind": "agent", "id": agentB}},
		"first_message": map[string]any{"body_format": "markdown", "body": "@乙智能体 仅文本"},
	})
	expectStatus(t, userRoot, http.StatusCreated, "user creates root topic")
	userRootID := str(userRoot.body, "id")
	if got := stringSliceField(env.messages(token, workspaceID, userRootID)[0], "mentions"); len(got) != 0 {
		t.Fatalf("user root first message mentions = %v, want empty", got)
	}
	if items := env.workItems(token, workspaceID, userRootID); len(items) != 0 {
		t.Fatalf("user root work items = %v, want empty", items)
	}

	userChild := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics/"+parentID+"/subtopics", token, map[string]any{
		"title": "用户子话题", "mode": "directed",
		"owner":         map[string]any{"kind": "user", "id": linID},
		"participants":  []map[string]any{{"kind": "user", "id": linID}, {"kind": "agent", "id": agentB}},
		"first_message": map[string]any{"body_format": "markdown", "body": "@乙智能体 仅文本"},
	})
	expectStatus(t, userChild, http.StatusCreated, "user creates subtopic")
	userChildID := str(userChild.body, "id")
	expectStatus(t, env.request(http.MethodPost,
		"/api/v1/workspaces/"+workspaceID+"/topics/"+userChildID+"/start", token, map[string]any{}),
		http.StatusOK, "user starts subtopic")
	if got := stringSliceField(env.messages(token, workspaceID, userChildID)[0], "mentions"); len(got) != 0 {
		t.Fatalf("user subtopic first message mentions = %v, want empty", got)
	}
	if items := env.workItems(token, workspaceID, userChildID); len(items) != 0 {
		t.Fatalf("user subtopic work items = %v, want empty", items)
	}
}
