package httpapi_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// Free-discussion dynamic context reads like a group-chat invitation, not a raw mode=free enum.
// Covers the readable speaking mode, member list, speaking rules, and the NO_REPLY silence convention.
func TestFreePromptReadsLikeAGroupChat(t *testing.T) {
	env := newT05EnvWithSchema(t, "podgents_ch282_free")
	linToken, _ := env.registerUser("lin@example.dev", "林澈")
	created := env.request(http.MethodPost, "/api/v1/workspaces", linToken, map[string]any{"name": "甲空间"})
	expectStatus(t, created, http.StatusCreated, "create workspace")
	workspaceID := str(created.body, "id")
	machineID, machineToken := env.enrollMachine(linToken, workspaceID, 2)
	agentA := env.createRunAgent(linToken, workspaceID, machineID, "甲智能体")
	agentB := env.createRunAgent(linToken, workspaceID, machineID, "乙智能体")

	topic := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics", linToken, map[string]any{
		"title": "自由发言的发布评审", "visibility": "public", "mode": "free",
		"participants": []map[string]any{
			{"kind": "agent", "id": agentA}, {"kind": "agent", "id": agentB},
		},
		"first_message": map[string]any{
			"body_format": "markdown", "body": "今晚要发 v2.3，大家看看还有什么风险？",
		},
	})
	expectStatus(t, topic, http.StatusCreated, "create free topic")

	lease := leaseOf(t, env.claim(machineToken), "free discussion claim")
	dynamic := str(lease, "dynamic_context")
	if str(lease, "trigger") != "free" {
		t.Fatalf("trigger = %s, want free", str(lease, "trigger"))
	}
	for _, want := range []string{
		// Describe the mode in plain language and hide the raw enum.
		"模式：自由发言。和任何聊天室一样，每个人都会看到每条消息，有话想说的时候就说。",
		"状态：待办（todo）",
		"podgents topic update ",
		"--status",
		"## 成员",
		"（智能体，你）",
		"（人",
		"甲智能体",
		"乙智能体",
		"## 如何回应",
		"自己判断要不要发言",
		"如果你要说的话别人已经说过，就保持沉默",
		"每回合只发一条消息",
		"只输出 NO_REPLY",
		"@名字 就是请对方接着回应",
		"使用话题正在使用的语言",
		// Speakers use names, not UUID prefixes.
		"林澈：今晚要发 v2.3",
	} {
		if !strings.Contains(dynamic, want) {
			t.Fatalf("dynamic context missing %q:\n%s", want, dynamic)
		}
	}
	if strings.Contains(dynamic, "发言模式：free") {
		t.Fatalf("the raw mode enum must not reach the agent:\n%s", dynamic)
	}
}

// An agent's final reply has only a body; @name mentions in it must reach the named members.
// Verifies mention parsing and the trigger path (the mentioned agent gets a mention work item).
func TestAgentReplyBodyMentionsTriggerTheNamedAgent(t *testing.T) {
	env := newT05EnvWithSchema(t, "podgents_ch282_mention")
	linToken, _ := env.registerUser("lin@example.dev", "林澈")
	created := env.request(http.MethodPost, "/api/v1/workspaces", linToken, map[string]any{"name": "甲空间"})
	expectStatus(t, created, http.StatusCreated, "create workspace")
	workspaceID := str(created.body, "id")
	machineID, machineToken := env.enrollMachine(linToken, workspaceID, 2)
	agentA := env.createRunAgent(linToken, workspaceID, machineID, "甲智能体")
	agentB := env.createRunAgent(linToken, workspaceID, machineID, "乙智能体")

	topic := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics", linToken, map[string]any{
		"title": "指定发言的发布评审", "visibility": "public", "mode": "directed",
		"participants": []map[string]any{
			{"kind": "agent", "id": agentA}, {"kind": "agent", "id": agentB},
		},
		"first_message": map[string]any{
			"body_format": "markdown", "body": "请甲先给出发布步骤", "mentions": []string{agentA},
		},
	})
	expectStatus(t, topic, http.StatusCreated, "create directed topic")
	topicID := str(topic.body, "id")

	lease := leaseOf(t, env.claim(machineToken), "directed claim")
	if str(lease, "agent_id") != agentA {
		t.Fatalf("lease bound to %s, want the mentioned agent", mustJSON(lease))
	}
	dynamic := str(lease, "dynamic_context")
	for _, want := range []string{"模式：指定发言。", "上面有人 @ 了你，回答别人问你的问题。"} {
		if !strings.Contains(dynamic, want) {
			t.Fatalf("directed prompt missing %q:\n%s", want, dynamic)
		}
	}
	if strings.Contains(dynamic, "自己判断要不要发言") {
		t.Fatalf("directed prompt must not invite free judgement:\n%s", dynamic)
	}

	runID, attemptID := str(lease, "run_id"), str(lease, "attempt_id")
	started := env.startRun(machineToken, runID, attemptID, map[string]any{
		"session_reuse": "new", "dir_reuse": "new", "dir_ref": dirRef(workspaceID, topicID, agentA),
	})
	expectStatus(t, started, http.StatusOK, "start agent A run")

	result := env.reportResult(machineToken, runID, map[string]any{
		"attempt_id": attemptID, "daemon_instance": "daemon-test-1", "state": "succeeded",
		"outcome": "replied", "duration_ms": 900,
		"reply": map[string]any{
			"body_format": "markdown", "body": "预检通过。@乙智能体 帮忙看下回滚方案。",
		},
	})
	expectStatus(t, result, http.StatusOK, "report agent A reply")

	// @name mentions in the reply are parsed into real mentions: recorded on the message and the mentioned agent gets work.
	messages := env.request(http.MethodGet,
		"/api/v1/workspaces/"+workspaceID+"/topics/"+topicID+"/messages?limit=50", linToken, nil)
	expectStatus(t, messages, http.StatusOK, "list messages")
	var listed struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(messages.raw, &listed); err != nil {
		t.Fatalf("decode messages: %v (%s)", err, messages.raw)
	}
	mentioned := false
	for _, message := range listed.Items {
		raw, _ := json.Marshal(message["mentions"])
		if strings.Contains(string(raw), agentB) {
			mentioned = true
		}
	}
	if !mentioned {
		t.Fatalf("reply body mention must be recorded on the message: %s", messages.raw)
	}

	items := env.request(http.MethodGet,
		"/api/v1/workspaces/"+workspaceID+"/topics/"+topicID+"/work-items", linToken, nil)
	expectStatus(t, items, http.StatusOK, "list work items")
	var workItems []map[string]any
	if err := json.Unmarshal(items.raw, &workItems); err != nil {
		t.Fatalf("decode work items: %v (%s)", err, items.raw)
	}
	triggered := false
	for _, item := range workItems {
		if str(item, "agent_id") != agentB {
			continue
		}
		raw, _ := json.Marshal(item["triggers"])
		if strings.Contains(string(raw), "mention") {
			triggered = true
		}
	}
	if !triggered {
		t.Fatalf("the mentioned agent must get a mention work item: %s", items.raw)
	}
}

// If the executor reports NO_REPLY as a normal reply (older executors do not recognize it),
// the control plane must handle it: record the run as no reply and never post a NO_REPLY message.
func TestNoReplyTokenNeverBecomesAMessage(t *testing.T) {
	env := newT05EnvWithSchema(t, "podgents_ch282_no_reply")
	linToken, _ := env.registerUser("lin@example.dev", "林澈")
	created := env.request(http.MethodPost, "/api/v1/workspaces", linToken, map[string]any{"name": "甲空间"})
	expectStatus(t, created, http.StatusCreated, "create workspace")
	workspaceID := str(created.body, "id")
	machineID, machineToken := env.enrollMachine(linToken, workspaceID, 2)
	agentA := env.createRunAgent(linToken, workspaceID, machineID, "甲智能体")

	topic := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics", linToken, map[string]any{
		"title": "自由发言的发布评审", "visibility": "public", "mode": "free",
		"participants":  []map[string]any{{"kind": "agent", "id": agentA}},
		"first_message": map[string]any{"body_format": "markdown", "body": "今晚要发 v2.3"},
	})
	expectStatus(t, topic, http.StatusCreated, "create free topic")
	topicID := str(topic.body, "id")

	lease := leaseOf(t, env.claim(machineToken), "claim")
	runID, attemptID := str(lease, "run_id"), str(lease, "attempt_id")
	started := env.startRun(machineToken, runID, attemptID, map[string]any{
		"session_reuse": "new", "dir_reuse": "new", "dir_ref": dirRef(workspaceID, topicID, agentA),
	})
	expectStatus(t, started, http.StatusOK, "start run")

	result := env.reportResult(machineToken, runID, map[string]any{
		"attempt_id": attemptID, "daemon_instance": "daemon-test-1", "state": "succeeded",
		"outcome": "replied", "duration_ms": 400,
		"reply": map[string]any{"body_format": "markdown", "body": " NO_REPLY "},
	})
	expectStatus(t, result, http.StatusOK, "report silence token")

	detail := env.runDetail(linToken, workspaceID, runID)
	if str(detail, "state") != "succeeded" || str(detail, "result_outcome") != "no_reply" {
		t.Fatalf("run must be recorded as no_reply: %s", mustJSON(detail))
	}
	messages := env.request(http.MethodGet,
		"/api/v1/workspaces/"+workspaceID+"/topics/"+topicID+"/messages?limit=50", linToken, nil)
	expectStatus(t, messages, http.StatusOK, "list messages")
	if strings.Contains(string(messages.raw), "NO_REPLY") {
		t.Fatalf("the silence token must never be posted as a message: %s", messages.raw)
	}
}

// The member list includes each agent's role so free discussion can pick work by responsibility;
// directed discussion does not apply these two free-discussion rules.
func TestMemberRolesAndDutyRulesReachThePrompt(t *testing.T) {
	env := newT05EnvWithSchema(t, "podgents_ch282_roles")
	linToken, _ := env.registerUser("lin@example.dev", "林澈")
	created := env.request(http.MethodPost, "/api/v1/workspaces", linToken, map[string]any{"name": "甲空间"})
	expectStatus(t, created, http.StatusCreated, "create workspace")
	workspaceID := str(created.body, "id")
	machineID, machineToken := env.enrollMachine(linToken, workspaceID, 2)

	newAgent := func(name, description, stored string) string {
		body := agentBody(machineID, name, "public", "claude-code")
		body["description"] = description
		created := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/agents", linToken, body)
		expectStatus(t, created, http.StatusCreated, "create agent "+name)
		agentID := str(created.body, "id")
		if got := str(created.body, "description"); got != stored {
			t.Fatalf("agent %s description = %q, want %q", name, got, stored)
		}
		return agentID
	}
	agentA := newAgent("甲智能体", "负责服务端", "负责服务端")
	// Multi-line roles are collapsed to one line on save so the member list layout stays intact.
	agentB := newAgent("乙智能体", "负责\nWeb 端", "负责 Web 端")

	free := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics", linToken, map[string]any{
		"title": "自由发言的分工", "visibility": "public", "mode": "free",
		"participants": []map[string]any{
			{"kind": "agent", "id": agentA}, {"kind": "agent", "id": agentB},
		},
		"first_message": map[string]any{"body_format": "markdown", "body": "把这条会话归档的问题看一下"},
	})
	expectStatus(t, free, http.StatusCreated, "create free topic")
	dynamic := str(leaseOf(t, env.claim(machineToken), "free claim"), "dynamic_context")
	for _, want := range []string{
		"· 职责：负责服务端",
		// Multi-line role is collapsed to one line so the list is not broken up.
		"· 职责：负责 Web 端",
		"没有 @ 你的请求：职责明确归你、不会与其他成员冲突且指令清晰时，直接认领并执行",
		"不要擅自执行有副作用的操作（改代码或文件、发布、写入或删除数据）",
	} {
		if !strings.Contains(dynamic, want) {
			t.Fatalf("free prompt missing %q:\n%s", want, dynamic)
		}
	}

}

// Solo-agent free topics have no peer overlap, so clear unmentioned requests can be executed directly.
func TestFreePromptSoloAgentAllowsDirectExecution(t *testing.T) {
	env := newT05EnvWithSchema(t, "podgents_ch282_free_solo")
	linToken, _ := env.registerUser("lin@example.dev", "林澈")
	created := env.request(http.MethodPost, "/api/v1/workspaces", linToken, map[string]any{"name": "甲空间"})
	expectStatus(t, created, http.StatusCreated, "create workspace")
	workspaceID := str(created.body, "id")
	machineID, machineToken := env.enrollMachine(linToken, workspaceID, 2)
	agentA := env.createRunAgent(linToken, workspaceID, machineID, "甲智能体")

	free := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics", linToken, map[string]any{
		"title": "单智能体自由发言", "visibility": "public", "mode": "free",
		"participants": []map[string]any{
			{"kind": "agent", "id": agentA},
		},
		"first_message": map[string]any{"body_format": "markdown", "body": "把这条会话归档的问题修掉"},
	})
	expectStatus(t, free, http.StatusCreated, "create solo free topic")
	dynamic := str(leaseOf(t, env.claim(machineToken), "solo free claim"), "dynamic_context")
	if !strings.Contains(dynamic, "没有 @ 你的请求：指令明确且需要动手时直接执行") {
		t.Fatalf("solo free prompt missing direct execution rule:\n%s", dynamic)
	}
	if strings.Contains(dynamic, "不要擅自执行有副作用的操作") {
		t.Fatalf("solo free prompt must not include multi-agent conflict guard:\n%s", dynamic)
	}
}

// Directed discussion only handles the mention: roles still appear in the list, but the free-discussion duty rules do not apply.
func TestDirectedPromptSkipsDutyRules(t *testing.T) {
	env := newT05EnvWithSchema(t, "podgents_ch282_directed")
	linToken, _ := env.registerUser("lin@example.dev", "林澈")
	created := env.request(http.MethodPost, "/api/v1/workspaces", linToken, map[string]any{"name": "甲空间"})
	expectStatus(t, created, http.StatusCreated, "create workspace")
	workspaceID := str(created.body, "id")
	machineID, machineToken := env.enrollMachine(linToken, workspaceID, 2)
	body := agentBody(machineID, "甲智能体", "public", "claude-code")
	body["description"] = "负责服务端"
	agent := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/agents", linToken, body)
	expectStatus(t, agent, http.StatusCreated, "create agent")
	agentID := str(agent.body, "id")

	directed := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics", linToken, map[string]any{
		"title": "指定发言的分工", "visibility": "public", "mode": "directed",
		"participants": []map[string]any{{"kind": "agent", "id": agentID}},
		"first_message": map[string]any{
			"body_format": "markdown", "body": "看下归档", "mentions": []string{agentID},
		},
	})
	expectStatus(t, directed, http.StatusCreated, "create directed topic")
	dynamic := str(leaseOf(t, env.claim(machineToken), "directed claim"), "dynamic_context")
	if !strings.Contains(dynamic, "· 职责：负责服务端") {
		t.Fatalf("directed prompt should still name the role:\n%s", dynamic)
	}
	if !strings.Contains(dynamic, "模式：指定发言。") {
		t.Fatalf("directed prompt must say it is mention-only:\n%s", dynamic)
	}
	if strings.Contains(dynamic, "没有 @ 你的请求") || strings.Contains(dynamic, "不要擅自执行有副作用的操作") {
		t.Fatalf("duty rules belong to free discussion only:\n%s", dynamic)
	}
}
