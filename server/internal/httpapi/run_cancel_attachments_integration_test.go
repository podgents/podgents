package httpapi_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// Integration test: attachments are delivered with leases and retrievable by the executor; users can cancel runs;
// run log streams are read incrementally by cursor, duplicate uploads are idempotent, and non-members cannot see them.
//
// Uses an isolated schema: does not mutually DROP SCHEMA with the run scheduling cases.
func TestRunCancelAttachmentsAndLogs(t *testing.T) {
	env := newT05EnvWithSchema(t, "podgents_run_cancel_it")
	ownerToken, _ := env.registerUser("run-cancel@example.dev", "Run Owner")
	created := env.request(http.MethodPost, "/api/v1/workspaces", ownerToken, map[string]any{"name": "运行体验空间"})
	expectStatus(t, created, http.StatusCreated, "create workspace")
	workspaceID := str(created.body, "id")

	machineID, machineToken := env.enrollMachine(ownerToken, workspaceID, 1)
	agentID := env.createRunAgent(ownerToken, workspaceID, machineID, "体验助手")

	// An image attachment: images must be passed to tools as local files, not just by name.
	imageID := uploadWithType(t, env, ownerToken, workspaceID, "截图 1.png", "image/png", "\x89PNG\r\n\x1a\nfake-image")
	// Another file not attached to any message: the executor cannot fetch it directly by ID.
	strayID := uploadWithType(t, env, ownerToken, workspaceID, "无关.txt", "text/plain", "not in context")

	topic := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics", ownerToken, map[string]any{
		"title": "带图片的发布请求", "visibility": "public", "mode": "directed",
		"participants": []map[string]any{{"kind": "agent", "id": agentID}},
		"first_message": map[string]any{
			"body_format": "markdown", "body": "按这张图调整样式", "mentions": []string{agentID},
			"attachment_ids": []string{imageID},
		},
	})
	expectStatus(t, topic, http.StatusCreated, "create topic with attachment")
	topicID := str(topic.body, "id")

	claim := env.claim(machineToken)
	lease := leaseOf(t, claim, "claim run with attachment")
	runID, attemptID := str(lease, "run_id"), str(lease, "attempt_id")
	attachments, _ := lease["attachments"].([]any)
	if len(attachments) != 1 {
		t.Fatalf("lease attachments = %s, want exactly the attached image", mustJSON(lease["attachments"]))
	}
	attachment, _ := attachments[0].(map[string]any)
	if str(attachment, "file_id") != imageID || str(attachment, "kind") != "image" {
		t.Fatalf("lease attachment = %s", mustJSON(attachment))
	}
	if sequence, ok := attachment["sequence"].(float64); !ok || sequence != 1 {
		t.Fatalf("lease attachment must carry the message sequence: %s", mustJSON(attachment))
	}

	// The executor retrieves context attachments; files not attached to this topic context are treated as nonexistent.
	content := env.request(http.MethodGet,
		"/api/v1/machines/runs/"+runID+"/attachments/"+imageID, machineToken, nil)
	expectStatus(t, content, http.StatusOK, "download run attachment")
	if string(content.raw) != "\x89PNG\r\n\x1a\nfake-image" {
		t.Fatalf("attachment content = %q", string(content.raw))
	}
	stray := env.request(http.MethodGet,
		"/api/v1/machines/runs/"+runID+"/attachments/"+strayID, machineToken, nil)
	expectStatus(t, stray, http.StatusNotFound, "stray file must not be downloadable")

	started := env.startRun(machineToken, runID, attemptID, map[string]any{
		"session_reuse": "new", "dir_reuse": "new",
		"dir_ref": dirRef(workspaceID, topicID, agentID),
	})
	expectStatus(t, started, http.StatusOK, "start run")

	progress := env.request(http.MethodPost, "/api/v1/machines/runs/"+runID+"/progress", machineToken, map[string]any{
		"attempt_id": attemptID, "daemon_instance": "daemon-test-1", "phase": "tool_call",
		"tool_name": "Bash", "summary_key": "tool.call.started",
	})
	expectStatus(t, progress, http.StatusAccepted, "report progress")

	// Live stream: new chunks are pushed directly after connecting; the UI does not need periodic polling.
	streamCtx, stopStream := context.WithCancel(context.Background())
	defer stopStream()
	liveFrames := make(chan string, 32)
	streamReady := make(chan struct{})
	go func() {
		request, err := http.NewRequestWithContext(streamCtx, http.MethodGet,
			env.server.URL+"/api/v1/workspaces/"+workspaceID+"/runs/"+runID+"/logs/stream?after=0", nil)
		if err != nil {
			return
		}
		request.Header.Set("Authorization", "Bearer "+ownerToken)
		resp, err := http.DefaultClient.Do(request)
		if err != nil {
			return
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusOK {
			liveFrames <- "status:" + strconv.Itoa(resp.StatusCode)
			return
		}
		close(streamReady)
		reader := bufio.NewReader(resp.Body)
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimRight(line, "\r\n")
			if strings.HasPrefix(line, "data: ") {
				liveFrames <- strings.TrimPrefix(line, "data: ")
			}
		}
	}()
	select {
	case <-streamReady:
	case frame := <-liveFrames:
		t.Fatalf("run log stream failed: %s", frame)
	case <-time.After(5 * time.Second):
		t.Fatal("run log stream did not open")
	}

	// Run log stream: the executor uploads in batches and the UI reads by cursor; duplicate uploads are idempotent.
	appendLogs := func(chunks []map[string]any) response {
		return env.request(http.MethodPost, "/api/v1/machines/runs/"+runID+"/logs", machineToken, map[string]any{
			"attempt_id": attemptID, "daemon_instance": "daemon-test-1", "chunks": chunks,
		})
	}
	batch := []map[string]any{
		{"index": 1, "stream": "assistant", "content": "我先跑一下测试"},
		{"index": 2, "stream": "tool", "content": "→ Bash: go test ./...\n  ok  github.com/podgents/podgents/server"},
	}
	firstAppend := appendLogs(batch)
	expectStatus(t, firstAppend, http.StatusAccepted, "append run logs")
	if got, _ := firstAppend.body["accepted"].(float64); got != 2 {
		t.Fatalf("accepted = %s", mustJSON(firstAppend.body))
	}
	// The same chunk is pushed to the connected UI over the live stream (without polling).
	expectPushed := func(want string) {
		t.Helper()
		deadline := time.After(5 * time.Second)
		for {
			select {
			case frame := <-liveFrames:
				if strings.Contains(frame, want) {
					return
				}
			case <-deadline:
				t.Fatalf("run log stream did not push %q", want)
			}
		}
	}
	expectPushed("我先跑一下测试")
	expectPushed("Bash: go test ./...")
	// Disconnect after verifying pushes; later bulk writes need not be sent to this subscription.
	stopStream()

	duplicate := appendLogs(batch)
	expectStatus(t, duplicate, http.StatusAccepted, "append duplicate run logs")
	if got, _ := duplicate.body["accepted"].(float64); got != 0 {
		t.Fatalf("duplicate chunks must not be stored twice: %s", mustJSON(duplicate.body))
	}

	logs := env.request(http.MethodGet,
		"/api/v1/workspaces/"+workspaceID+"/runs/"+runID+"/logs?tail=1&limit=50", ownerToken, nil)
	expectStatus(t, logs, http.StatusOK, "read run logs")
	items, _ := logs.body["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("log items = %d (%s)", len(items), mustJSON(logs.body))
	}
	firstLog, _ := items[0].(map[string]any)
	if str(firstLog, "content") != "我先跑一下测试" || str(firstLog, "stream") != "assistant" {
		t.Fatalf("first log chunk = %s", mustJSON(firstLog))
	}
	lastID, _ := logs.body["last_id"].(float64)
	after := env.request(http.MethodGet,
		"/api/v1/workspaces/"+workspaceID+"/runs/"+runID+"/logs?after="+strconv.FormatInt(int64(lastID), 10), ownerToken, nil)
	expectStatus(t, after, http.StatusOK, "read run logs after cursor")
	if next, _ := after.body["items"].([]any); len(next) != 0 {
		t.Fatalf("incremental read must be empty: %s", mustJSON(after.body))
	}

	// Full retention: no pruning above 2000 chunks; the earliest chunk remains readable.
	bulk := make([]map[string]any, 0, 100)
	for index := 3; index <= 2102; index++ {
		bulk = append(bulk, map[string]any{
			"index": index, "stream": "tool", "content": "chunk " + strconv.Itoa(index),
		})
		if len(bulk) == 100 {
			expectStatus(t, appendLogs(bulk), http.StatusAccepted, "append bulk run logs")
			bulk = nil
		}
	}
	readAll := func() []any {
		collected := []any{}
		cursor := int64(0)
		for {
			page := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/runs/"+runID+
				"/logs?after="+strconv.FormatInt(cursor, 10)+"&limit=500", ownerToken, nil)
			expectStatus(t, page, http.StatusOK, "read bulk run logs")
			items, _ := page.body["items"].([]any)
			if len(items) == 0 {
				return collected
			}
			collected = append(collected, items...)
			last, _ := page.body["last_id"].(float64)
			if last == 0 || int64(last) <= cursor {
				return collected
			}
			cursor = int64(last)
		}
	}
	stored := readAll()
	if len(stored) != 2102 {
		t.Fatalf("retained log chunks = %d, want all 2102 (no pruning at write time)", len(stored))
	}
	firstStored, _ := stored[0].(map[string]any)
	if str(firstStored, "content") != "我先跑一下测试" {
		t.Fatalf("earliest chunk was dropped: %s", mustJSON(firstStored))
	}

	// Non-members cannot see this topic's run logs.
	outsider, _ := env.registerUser("run-cancel-outsider@example.dev", "Outsider")
	denied := env.request(http.MethodGet,
		"/api/v1/workspaces/"+workspaceID+"/runs/"+runID+"/logs?tail=1", outsider, nil)
	if denied.status == http.StatusOK {
		t.Fatalf("non-member must not read run logs: %s", mustJSON(denied.body))
	}
	deniedStream := env.request(http.MethodGet,
		"/api/v1/workspaces/"+workspaceID+"/runs/"+runID+"/logs/stream?after=0", outsider, nil)
	if deniedStream.status == http.StatusOK {
		t.Fatalf("non-member must not follow run logs: %s", mustJSON(deniedStream.body))
	}

	// User cancellation: the executor is still running; record the request first and settle after the executor reports.
	cancelled := env.request(http.MethodPost,
		"/api/v1/workspaces/"+workspaceID+"/runs/"+runID+"/cancel", ownerToken, nil)
	expectStatus(t, cancelled, http.StatusOK, "cancel running run")
	runBody, _ := cancelled.body["run"].(map[string]any)
	if got := boolOf(runBody["settled"]); got {
		t.Fatalf("running cancel must wait for the executor: %s", mustJSON(cancelled.body))
	}
	if str(runBody, "state") == "cancelled" {
		t.Fatalf("state must not be cancelled before the executor reports: %s", mustJSON(runBody))
	}
	if str(runBody, "cancel_requested_at") == "" {
		t.Fatalf("cancel_requested_at missing: %s", mustJSON(runBody))
	}

	control := env.request(http.MethodGet,
		"/api/v1/machines/runs/"+runID+"/control?attempt_id="+attemptID, machineToken, nil)
	expectStatus(t, control, http.StatusOK, "control query")
	if !boolOf(control.body["cancel_requested"]) {
		t.Fatalf("executor must observe cancel_requested: %s", mustJSON(control.body))
	}

	result := env.reportResult(machineToken, runID, map[string]any{
		"attempt_id": attemptID, "daemon_instance": "daemon-test-1",
		"state": "cancelled", "duration_ms": 1200,
	})
	expectStatus(t, result, http.StatusOK, "report cancelled result")
	if str(result.body, "state") != "cancelled" {
		t.Fatalf("result state = %s", mustJSON(result.body))
	}

	final := env.runDetail(ownerToken, workspaceID, runID)
	if str(final, "state") != "cancelled" {
		t.Fatalf("run state after cancel = %s", mustJSON(final))
	}
	if str(final, "result_outcome") != "" || str(final, "result_message_id") != "" {
		t.Fatalf("cancelled run must not produce a reply: %s", mustJSON(final))
	}
	if boolOf(final["retryable"]) {
		t.Fatalf("cancelled run must not be retryable: %s", mustJSON(final))
	}

	// Idempotency: cancelling again returns the already settled run.
	again := env.request(http.MethodPost,
		"/api/v1/workspaces/"+workspaceID+"/runs/"+runID+"/cancel", ownerToken, nil)
	expectStatus(t, again, http.StatusOK, "cancel settled run")
	if !boolOf(again.body["settled"]) {
		t.Fatalf("cancel of a settled run must report settled: %s", mustJSON(again.body))
	}

	// A cancelled run cannot make tool requests (terminal-state rejection).
	tool := env.request(http.MethodPost, "/api/v1/machines/runs/"+runID+"/tool-requests", machineToken, map[string]any{
		"attempt_id": attemptID, "daemon_instance": "daemon-test-1",
		"permission_point": "collab.topic.message", "target": topicID,
	})
	if tool.status == http.StatusOK {
		t.Fatalf("cancelled run must not be allowed to call tools: %s", mustJSON(tool.body))
	}
}

func uploadWithType(t *testing.T, env *t05Env, token, workspaceID, name, contentType, content string) string {
	t.Helper()
	body := &bytes.Buffer{}
	boundary := multipartWriter(t, body, name, contentType, content)
	request, err := http.NewRequest(http.MethodPost,
		env.server.URL+"/api/v1/workspaces/"+workspaceID+"/files", body)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", boundary)
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Idempotency-Key", uuid.NewString())
	resp, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("upload %s: status %d (%s)", name, resp.StatusCode, raw)
	}
	var uploaded map[string]any
	if err := json.Unmarshal(raw, &uploaded); err != nil {
		t.Fatal(err)
	}
	return str(uploaded, "id")
}

func boolOf(value any) bool {
	result, _ := value.(bool)
	return result
}
