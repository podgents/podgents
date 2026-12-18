package executor

import (
	"errors"
	"testing"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/daemon/internal/toolchain"
)

func BenchmarkClassifyToolFailure(b *testing.B) {
	waitErr := errors.New("exit status 1")
	errText := "API error: context_length_exceeded while processing turn"
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		reason, _, _, _ := classifyToolFailure(waitErr, errText, true)
		if reason != ReasonContextOverflow {
			b.Fatalf("unexpected reason %q", reason)
		}
	}
}

func BenchmarkRedactFailureDetail(b *testing.B) {
	raw := "request failed: Authorization: Bearer eyJhbGciOiJIUzI1NiJ9.secret_token_123456 api_key=sk-1234567890abcdef"
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if out := redactFailureDetail(raw); out == "" {
			b.Fatal("empty redacted detail")
		}
	}
}

func BenchmarkApplyToolEvent(b *testing.B) {
	startEv := Event{Kind: toolchain.EventToolStarted, ToolCallID: "call-1", ToolName: "bash", Text: "go test ./..."}
	endEv := Event{Kind: toolchain.EventToolFinished, ToolCallID: "call-1", ToolName: "bash", Status: "completed", DurationMS: 120}
	calls := make([]v1.RunToolCall, 0, 16)
	var errText string
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		calls = calls[:0]
		applyToolEvent(startEv, &calls, &errText)
		applyToolEvent(endEv, &calls, &errText)
	}
}
