package executor

import (
	"encoding/json"
	"strings"
	"testing"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/daemon/internal/toolchain"
)

func TestLogEntryForPlanRedactsSafelyAndFitsOneChunk(t *testing.T) {
	tokenFixture := "TOKEN" + ": " + "placeholder"
	apiKeyFixture := "API_" + "KEY=placeholder"
	stream, content := logEntryFor(Event{
		Kind: toolchain.EventPlanUpdated,
		Plan: &toolchain.Plan{
			Explanation: "Using " + tokenFixture,
			Steps: []toolchain.PlanStep{
				{Title: "Check " + apiKeyFixture, Status: toolchain.PlanStepCompleted},
				{Title: "Run build", Status: toolchain.PlanStepInProgress, ActiveForm: "Running build"},
			},
		},
	})
	if stream != v1.RunLogStreamSystem {
		t.Fatalf("stream = %q, want %q", stream, v1.RunLogStreamSystem)
	}
	if !strings.HasPrefix(content, "!plan:") {
		t.Fatalf("content = %q, want !plan: prefix", content)
	}
	// Passing through runLogger's redactSecrets must keep valid JSON.
	afterRedact := redactSecrets(content)
	if strings.Contains(afterRedact, "placeholder") {
		t.Fatalf("expected secrets redacted, got %q", afterRedact)
	}
	var decoded toolchain.Plan
	if err := json.Unmarshal([]byte(strings.TrimPrefix(afterRedact, "!plan:")), &decoded); err != nil {
		t.Fatalf("encoded plan is not valid JSON after redaction: %v (%s)", err, afterRedact)
	}
	if len(decoded.Steps) != 2 || decoded.Steps[1].ActiveForm != "Running build" {
		t.Fatalf("unexpected decoded plan: %+v", decoded)
	}

	// Oversized plan must still fit within a single log chunk as valid JSON.
	huge := &toolchain.Plan{Steps: make([]toolchain.PlanStep, 0, 40)}
	longText := strings.Repeat("检查并同步运行时任务状态", 20)
	for i := 0; i < 40; i++ {
		huge.Steps = append(huge.Steps, toolchain.PlanStep{Title: longText, Status: toolchain.PlanStepPending})
	}
	_, hugeEncoded := logEntryFor(Event{Kind: toolchain.EventPlanUpdated, Plan: huge})
	if hugeEncoded == "" || len(hugeEncoded) > logChunkBytes {
		t.Fatalf("oversized encoded plan length = %d, want 1..%d", len(hugeEncoded), logChunkBytes)
	}
	var decodedHuge toolchain.Plan
	if err := json.Unmarshal([]byte(strings.TrimPrefix(hugeEncoded, "!plan:")), &decodedHuge); err != nil {
		t.Fatalf("oversized plan is not valid JSON: %v", err)
	}
	if len(decodedHuge.Steps) == 0 {
		t.Fatalf("expected non-empty trimmed plan")
	}
}

func TestRunLoggerAddPreservesPlanJSONWithTrailingCredentialKeyword(t *testing.T) {
	stream, content := logEntryFor(Event{
		Kind: toolchain.EventPlanUpdated,
		Plan: &toolchain.Plan{
			Steps: []toolchain.PlanStep{
				{Title: "Verify token:", Status: toolchain.PlanStepInProgress},
				{Title: "Rotate secret=", Status: toolchain.PlanStepPending},
			},
		},
	})
	logger := newRunLogger(nil, nil, &v1.RunLease{RunID: "run-1", AttemptID: "att-1"}, "daemon-1")
	logger.Add(stream, content)
	if len(logger.pending) != 1 {
		t.Fatalf("pending chunks = %d, want 1", len(logger.pending))
	}
	var decoded toolchain.Plan
	raw := strings.TrimPrefix(logger.pending[0].Content, planLogPrefix)
	if err := json.Unmarshal([]byte(raw), &decoded); err != nil {
		t.Fatalf("plan JSON corrupted by runLogger.Add: %v (%s)", err, logger.pending[0].Content)
	}
	if len(decoded.Steps) != 2 || decoded.Steps[0].Title != "Verify token:" || decoded.Steps[1].Title != "Rotate secret=" {
		t.Fatalf("unexpected decoded steps: %+v", decoded.Steps)
	}
}
