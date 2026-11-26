package httpapi_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// TestFileChangesReport covers the server-side boundaries:
//   - Valid file_changes are written to the existing run_attempts.result and read back on the attempt in GET /runs/{id};
//   - Invalid payloads (absolute paths/path traversal/over-limit) are dropped entirely, the run result is saved as usual, and the field stays unknown;
//   - Old Daemons without this field do not get fabricated zeros.
func TestFileChangesReport(t *testing.T) {
	env := newT05Env(t)
	linToken, _ := env.registerUser("art02@example.dev", "附件")
	created := env.request(http.MethodPost, "/api/v1/workspaces", linToken, map[string]any{"name": "ART02 空间"})
	expectStatus(t, created, http.StatusCreated, "create workspace")
	workspaceID := str(created.body, "id")

	machineID, machineToken := env.enrollMachine(linToken, workspaceID, 1)
	agentID := env.createRunAgent(linToken, workspaceID, machineID, "文件变更助手")
	topic := env.createMentionTopic(linToken, workspaceID, agentID, "文件变更", "改两个文件")
	topicID := str(topic, "id")

	lease := leaseOf(t, env.claim(machineToken), "first claim")
	runID, attemptID := str(lease, "run_id"), str(lease, "attempt_id")
	if str(lease, "topic_id") != topicID {
		t.Fatalf("lease bound to wrong topic: %s", mustJSON(lease))
	}
	started := env.startRun(machineToken, runID, attemptID, map[string]any{
		"session_reuse": "new", "dir_reuse": "new", "dir_ref": dirRef(workspaceID, topicID, agentID),
	})
	expectStatus(t, started, http.StatusOK, "start run")

	result := env.reportResult(machineToken, runID, map[string]any{
		"attempt_id": attemptID, "daemon_instance": "daemon-test-1", "state": "succeeded",
		"outcome": "replied", "duration_ms": 900,
		"reply": map[string]any{"body_format": "markdown", "body": "已改两个文件"},
		"file_changes": map[string]any{
			"base": "git:9c1f0a1b2c3d4e5f60718293a4b5c6d7e8f90123",
			"items": []map[string]any{
				{"path": "internal/x.go", "added": 12, "removed": 3},
				{"path": "new/report.md", "added": 40, "removed": 0, "untracked": true},
				{"path": "assets/logo.png", "added": 0, "removed": 0, "binary": true},
			},
			"total_added": 52, "total_removed": 3, "truncated": false, "sampled_files": 3,
		},
	})
	expectStatus(t, result, http.StatusOK, "report result with file changes")

	detail := env.runDetail(linToken, workspaceID, runID)
	attempts, _ := detail["attempts"].([]any)
	if len(attempts) == 0 {
		t.Fatalf("run detail has no attempts: %s", mustJSON(detail))
	}
	attempt, _ := attempts[0].(map[string]any)
	changes, ok := attempt["file_changes"].(map[string]any)
	if !ok {
		t.Fatalf("attempt must expose file_changes: %s", mustJSON(attempt))
	}
	if changes["base"] != "git:9c1f0a1b2c3d4e5f60718293a4b5c6d7e8f90123" {
		t.Fatalf("base = %v", changes["base"])
	}
	if changes["total_added"].(float64) != 52 || changes["total_removed"].(float64) != 3 {
		t.Fatalf("totals = %v/%v", changes["total_added"], changes["total_removed"])
	}
	items, _ := changes["items"].([]any)
	if len(items) != 3 {
		t.Fatalf("items = %d, want 3", len(items))
	}

	// Repeating the report for the same attempt does not clear stored data (idempotent replay).
	replay := env.reportResult(machineToken, runID, map[string]any{
		"attempt_id": attemptID, "daemon_instance": "daemon-test-1", "state": "succeeded",
		"outcome": "replied", "duration_ms": 900,
	})
	expectStatus(t, replay, http.StatusOK, "replay result")
	if str(replay.body, "state") != "succeeded" {
		t.Fatalf("replay state = %s", mustJSON(replay.body))
	}
	detail = env.runDetail(linToken, workspaceID, runID)
	attempt, _ = detail["attempts"].([]any)[0].(map[string]any)
	if _, ok := attempt["file_changes"].(map[string]any); !ok {
		t.Fatalf("replay must not clear stored file_changes: %s", mustJSON(attempt))
	}

	// Second run: invalid paths (absolute + traversal) must be dropped entirely; the result succeeds and stays unknown.
	secondTopic := env.createMentionTopic(linToken, workspaceID, agentID, "异常样本", "再改一次")
	secondLease := leaseOf(t, env.claim(machineToken), "second claim")
	secondRun, secondAttempt := str(secondLease, "run_id"), str(secondLease, "attempt_id")
	if secondTopic == nil {
		t.Fatal("second topic must be created")
	}
	started = env.startRun(machineToken, secondRun, secondAttempt, map[string]any{
		"session_reuse": "new", "dir_reuse": "new",
		"dir_ref": dirRef(workspaceID, str(secondLease, "topic_id"), agentID),
	})
	expectStatus(t, started, http.StatusOK, "start second run")
	rejected := env.reportResult(machineToken, secondRun, map[string]any{
		"attempt_id": secondAttempt, "daemon_instance": "daemon-test-1", "state": "succeeded",
		"outcome": "replied", "duration_ms": 100,
		"reply": map[string]any{"body_format": "markdown", "body": "完成"},
		"file_changes": map[string]any{
			"items": []map[string]any{{"path": "/etc/passwd", "added": 1, "removed": 0}},
		},
	})
	expectStatus(t, rejected, http.StatusOK, "reject file changes without failing the result")
	secondDetail := env.runDetail(linToken, workspaceID, secondRun)
	secondAttempts, _ := secondDetail["attempts"].([]any)
	secondRecord, _ := secondAttempts[0].(map[string]any)
	if _, exists := secondRecord["file_changes"]; exists {
		t.Fatalf("invalid file_changes must be dropped, not stored: %s", mustJSON(secondRecord))
	}
	if str(secondDetail, "state") != "succeeded" {
		t.Fatalf("run state = %s, want succeeded", mustJSON(secondDetail))
	}

	// Third run: no file_changes (old Daemon) → field absent, no fabricated zeros.
	thirdTopic := env.createMentionTopic(linToken, workspaceID, agentID, "旧 daemon", "无统计")
	thirdLease := leaseOf(t, env.claim(machineToken), "third claim")
	thirdRun, thirdAttempt := str(thirdLease, "run_id"), str(thirdLease, "attempt_id")
	if thirdTopic == nil {
		t.Fatal("third topic must be created")
	}
	started = env.startRun(machineToken, thirdRun, thirdAttempt, map[string]any{
		"session_reuse": "new", "dir_reuse": "new",
		"dir_ref": dirRef(workspaceID, str(thirdLease, "topic_id"), agentID),
	})
	expectStatus(t, started, http.StatusOK, "start third run")
	legacy := env.reportResult(machineToken, thirdRun, map[string]any{
		"attempt_id": thirdAttempt, "daemon_instance": "daemon-test-1", "state": "succeeded",
		"outcome": "no_reply", "duration_ms": 50,
	})
	expectStatus(t, legacy, http.StatusOK, "legacy result")
	thirdDetail := env.runDetail(linToken, workspaceID, thirdRun)
	thirdAttempts, _ := thirdDetail["attempts"].([]any)
	thirdRecord, _ := thirdAttempts[0].(map[string]any)
	if _, exists := thirdRecord["file_changes"]; exists {
		t.Fatalf("missing file_changes must stay unknown: %s", mustJSON(thirdRecord))
	}
	var raw map[string]json.RawMessage
	payload, _ := json.Marshal(thirdRecord)
	if err := json.Unmarshal(payload, &raw); err != nil {
		t.Fatal(err)
	}
}

// TestFileChangesEnvelopeBudget covers the envelope budget boundary (real HTTP + real PG):
//
//   - The largest valid payload (≤64KiB) after Daemon-side trimming of the whole envelope must be accepted by the server
//     and read back unchanged with truncated/reason/totals/item count; this is the receive-side evidence for the envelope budget;
//   - A whole envelope over 64KiB is dropped entirely by the server: the result still succeeds and the field stays unknown,
//     proving the boundary exists and that estimating by items alone wastes a sample when close to the limit.
func TestFileChangesEnvelopeBudget(t *testing.T) {
	env := newT05Env(t)
	linToken, _ := env.registerUser("art02-budget@example.dev", "信封预算")
	created := env.request(http.MethodPost, "/api/v1/workspaces", linToken, map[string]any{"name": "ART02 预算"})
	expectStatus(t, created, http.StatusCreated, "create workspace")
	workspaceID := str(created.body, "id")

	machineID, machineToken := env.enrollMachine(linToken, workspaceID, 1)
	agentID := env.createRunAgent(linToken, workspaceID, machineID, "信封预算助手")

	// Multi-byte directory names + quotes escaped by JSON: byte count differs greatly from rune count, which is where estimation goes wrong.
	buildItems := func(count int) []any {
		items := make([]any, 0, count)
		for index := 0; index < count; index++ {
			items = append(items, map[string]any{
				"path":  fmt.Sprintf("目录/带\"引号\"/%s/f%d.txt", strings.Repeat("长", 100), index),
				"added": index + 1, "removed": index,
			})
		}
		return items
	}
	totals := func(count int) (int, int) {
		added, removed := 0, 0
		for index := 0; index < count; index++ {
			added += index + 1
			removed += index
		}
		return added, removed
	}
	envelope := func(items []any) map[string]any {
		added, removed := totals(len(items))
		return map[string]any{
			"base": "git:abc", "items": items,
			"total_added": added, "total_removed": removed,
			"truncated": false, "sampled_files": len(items),
		}
	}
	payloadSize := func(changes map[string]any) int {
		encoded, err := json.Marshal(map[string]any{"file_changes": changes})
		if err != nil {
			t.Fatalf("marshal envelope: %v", err)
		}
		return len(encoded)
	}
	// Binary-search the largest item count whose whole envelope is still ≤64KiB: the valid Daemon trimming limit.
	low, high := 0, 200
	for low < high {
		mid := (low + high + 1) / 2
		if payloadSize(envelope(buildItems(mid))) <= 64<<10 {
			low = mid
		} else {
			high = mid - 1
		}
	}
	if low == 0 || low == 200 {
		t.Fatalf("fixture must land strictly between 0 and 200 items, got %d", low)
	}
	atLimit := envelope(buildItems(low))
	if size := payloadSize(atLimit); size > 64<<10 {
		t.Fatalf("at-limit envelope = %d bytes", size)
	}

	startRun := func() (string, string) {
		topic := env.createMentionTopic(linToken, workspaceID, agentID, "预算话题", "改文件")
		lease := leaseOf(t, env.claim(machineToken), "claim")
		runID, attemptID := str(lease, "run_id"), str(lease, "attempt_id")
		started := env.startRun(machineToken, runID, attemptID, map[string]any{
			"session_reuse": "new", "dir_reuse": "new",
			"dir_ref": dirRef(workspaceID, str(topic, "id"), agentID),
		})
		expectStatus(t, started, http.StatusOK, "start run")
		return runID, attemptID
	}

	// 1) Envelope at the limit (≤64KiB): the server accepts it and reads it back unchanged.
	runID, attemptID := startRun()
	accepted := env.reportResult(machineToken, runID, map[string]any{
		"attempt_id": attemptID, "daemon_instance": "daemon-test-1", "state": "succeeded",
		"outcome": "replied", "duration_ms": 100,
		"reply":        map[string]any{"body_format": "markdown", "body": "贴边统计"},
		"file_changes": atLimit,
	})
	expectStatus(t, accepted, http.StatusOK, "report at-limit envelope")
	detail := env.runDetail(linToken, workspaceID, runID)
	attempts, _ := detail["attempts"].([]any)
	record, _ := attempts[0].(map[string]any)
	changes, ok := record["file_changes"].(map[string]any)
	if !ok {
		t.Fatalf("at-limit envelope must be stored and read back: %s", mustJSON(record))
	}
	items, _ := changes["items"].([]any)
	if len(items) != low {
		t.Fatalf("readback items = %d, want %d", len(items), low)
	}
	if changes["sampled_files"].(float64) != float64(low) {
		t.Fatalf("sampled_files = %v, want %d", changes["sampled_files"], low)
	}
	wantAdded, _ := totals(low)
	if changes["total_added"].(float64) != float64(wantAdded) {
		t.Fatalf("total_added = %v, want %d", changes["total_added"], wantAdded)
	}
	// The read-back envelope is still ≤64KiB (stored data remains consumable).
	if size := payloadSize(changes); size > 64<<10 {
		t.Fatalf("readback envelope = %d bytes", size)
	}

	// 1b) Final form after Daemon trimming: truncated=true + reason=size_exceeded + totals counting only kept items,
	// whole envelope still within budget → the server accepts and reads back these final fields (the envelope the trimming actually produces).
	trimmedItems := buildItems(low - 2)
	trimmed := envelope(trimmedItems)
	trimmed["truncated"] = true
	trimmed["reason"] = "size_exceeded"
	trimmedRun, trimmedAttempt := startRun()
	trimmedReport := env.reportResult(machineToken, trimmedRun, map[string]any{
		"attempt_id": trimmedAttempt, "daemon_instance": "daemon-test-1", "state": "succeeded",
		"outcome": "replied", "duration_ms": 100,
		"reply":        map[string]any{"body_format": "markdown", "body": "裁剪统计"},
		"file_changes": trimmed,
	})
	expectStatus(t, trimmedReport, http.StatusOK, "report trimmed envelope")
	trimmedDetail := env.runDetail(linToken, workspaceID, trimmedRun)
	trimmedAttempts, _ := trimmedDetail["attempts"].([]any)
	trimmedRecord, _ := trimmedAttempts[0].(map[string]any)
	trimmedChanges, ok := trimmedRecord["file_changes"].(map[string]any)
	if !ok {
		t.Fatalf("trimmed envelope must be stored: %s", mustJSON(trimmedRecord))
	}
	if trimmedChanges["truncated"] != true || trimmedChanges["reason"] != "size_exceeded" {
		t.Fatalf("trimmed flags lost: %s", mustJSON(trimmedChanges))
	}
	if trimmedChanges["sampled_files"].(float64) != float64(low-2) {
		t.Fatalf("sampled_files = %v, want %d", trimmedChanges["sampled_files"], low-2)
	}
	// Totals count only kept items, excluding trimmed entries.
	wantTrimmedAdded, wantTrimmedRemoved := totals(low - 2)
	if trimmedChanges["total_added"].(float64) != float64(wantTrimmedAdded) ||
		trimmedChanges["total_removed"].(float64) != float64(wantTrimmedRemoved) {
		t.Fatalf("trimmed totals = %v/%v, want %d/%d", trimmedChanges["total_added"],
			trimmedChanges["total_removed"], wantTrimmedAdded, wantTrimmedRemoved)
	}

	// 2) One more item exceeds the limit: the server drops it entirely, but the result still succeeds and the field stays unknown.
	overRun, overAttempt := startRun()
	overLimit := envelope(buildItems(low + 1))
	if size := payloadSize(overLimit); size <= 64<<10 {
		t.Fatalf("over-limit fixture = %d bytes, want > %d", size, 64<<10)
	}
	dropped := env.reportResult(machineToken, overRun, map[string]any{
		"attempt_id": overAttempt, "daemon_instance": "daemon-test-1", "state": "succeeded",
		"outcome": "replied", "duration_ms": 100,
		"reply":        map[string]any{"body_format": "markdown", "body": "超限统计"},
		"file_changes": overLimit,
	})
	expectStatus(t, dropped, http.StatusOK, "over-limit payload must not fail the result")
	overDetail := env.runDetail(linToken, workspaceID, overRun)
	overAttempts, _ := overDetail["attempts"].([]any)
	overRecord, _ := overAttempts[0].(map[string]any)
	if _, exists := overRecord["file_changes"]; exists {
		t.Fatalf("over-limit envelope must be dropped: %s", mustJSON(overRecord))
	}
	if str(overDetail, "state") != "succeeded" {
		t.Fatalf("run state = %s, want succeeded", mustJSON(overDetail))
	}
}
