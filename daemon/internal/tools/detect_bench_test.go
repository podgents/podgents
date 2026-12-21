package tools

import (
	"context"
	"testing"
	"time"
)

func BenchmarkDetectParallelSubprobes(b *testing.B) {
	det := New(nil, nil, 2*time.Second)
	det.Only = []Tool{ClaudeCode, Codex, Gemini}
	det.LookPath = func(file string) (string, error) {
		return "/usr/local/bin/" + file, nil
	}
	det.Run = func(ctx context.Context, binary string, args ...string) (string, error) {
		if len(args) > 0 && args[0] == "--version" {
			return "1.99.0", nil
		}
		// Simulate lightweight subprocess latency to exercise parallel sub-probes.
		time.Sleep(500 * time.Microsecond)
		if len(args) > 0 && args[0] == "--help" {
			return "Usage: tool --print --output-format stream-json --resume --model\n", nil
		}
		return "logged in", nil
	}
	det.RunRPC = func(ctx context.Context, binary string, args, requests, waitFor []string) (string, error) {
		time.Sleep(500 * time.Microsecond)
		return `{"id":1,"result":{}}`, nil
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		got := det.DetectAll(context.Background())
		if len(got) != 3 {
			b.Fatalf("got %d detections, want 3", len(got))
		}
	}
}
