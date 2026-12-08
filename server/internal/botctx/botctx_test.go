package botctx

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestResolveContextWindowAndSoftLimit(t *testing.T) {
	if got := ResolveContextWindow("claude-sonnet-4", 0); got != 200_000 {
		t.Fatalf("claude window = %d, want 200000", got)
	}
	if got := ResolveContextWindow("gemini-2.5-pro", 0); got != 1_000_000 {
		t.Fatalf("gemini window = %d, want 1000000", got)
	}
	if got := ResolveContextWindow("custom-model", 64_000); got != 64_000 {
		t.Fatalf("configured window = %d, want 64000", got)
	}
	// Large 1M window caps auto soft limit at DefaultMaxHealthyContextTokens to prevent context rot.
	if got := EffectiveSoftLimit(1_000_000, 0); got != DefaultMaxHealthyContextTokens {
		t.Fatalf("1M soft limit = %d, want %d", got, DefaultMaxHealthyContextTokens)
	}
	// Smaller 64K window scales proportionally at 65%.
	if got := EffectiveSoftLimit(64_000, 0); got != 41_600 {
		t.Fatalf("64K soft limit = %d, want 41600", got)
	}
	// Explicit soft limit is clamped at 85% hard cap.
	if got := EffectiveSoftLimit(100_000, 99_000); got != 85_000 {
		t.Fatalf("clamped soft limit = %d, want 85000", got)
	}
}

func TestEvaluateRotationPolicy(t *testing.T) {
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

	t.Run("resumes warm active session", func(t *testing.T) {
		dec := EvaluateRotation(RotationInput{
			SessionRef:           "sess-1",
			AutoCompact:          true,
			ContextWindow:        200_000,
			SoftLimitTokens:      120_000,
			ContextTokens:        45_000,
			EstimatedDeltaTokens: 500,
			TurnCount:            8,
			StoredConfigVersion:  3,
			CurrentConfigVersion: 3,
			StoredModel:          "claude-sonnet-4",
			CurrentModel:         "claude-sonnet-4",
			IdleRefreshMinutes:   45,
			LastActivityAt:       now.Add(-5 * time.Minute),
			Now:                  now,
		})
		if dec.ShouldRotate {
			t.Fatalf("expected resume, got rotate (%s)", dec.Reason)
		}
	})

	t.Run("rotates on explicit pending reason even when auto compact is off", func(t *testing.T) {
		dec := EvaluateRotation(RotationInput{
			SessionRef:            "sess-1",
			PendingRotationReason: ReasonManualCompact,
			AutoCompact:           false,
		})
		if !dec.ShouldRotate || dec.Reason != ReasonManualCompact {
			t.Fatalf("got %+v, want manual_compact", dec)
		}
	})

	t.Run("rotates on config or model drift", func(t *testing.T) {
		dec := EvaluateRotation(RotationInput{
			SessionRef:           "sess-1",
			AutoCompact:          false,
			StoredConfigVersion:  2,
			CurrentConfigVersion: 3,
		})
		if !dec.ShouldRotate || dec.Reason != ReasonConfigChanged {
			t.Fatalf("got %+v, want config_changed", dec)
		}
	})

	t.Run("avoids soft rotate on single turn below hard cap", func(t *testing.T) {
		dec := EvaluateRotation(RotationInput{
			SessionRef:      "sess-1",
			AutoCompact:     true,
			ContextWindow:   200_000,
			SoftLimitTokens: 120_000,
			ContextTokens:   130_000,
			TurnCount:       1,
		})
		if dec.ShouldRotate {
			t.Fatalf("turn 1 below hard cap should not thrash, got %+v", dec)
		}
	})

	t.Run("rotates on soft pressure after 2 turns", func(t *testing.T) {
		dec := EvaluateRotation(RotationInput{
			SessionRef:           "sess-1",
			AutoCompact:          true,
			ContextWindow:        200_000,
			SoftLimitTokens:      120_000,
			ContextTokens:        119_500,
			EstimatedDeltaTokens: 1_000,
			TurnCount:            4,
		})
		if !dec.ShouldRotate || dec.Reason != ReasonContextPressure {
			t.Fatalf("got %+v, want context_pressure", dec)
		}
	})

	t.Run("rotates on idle cache expiry when context is non-trivial", func(t *testing.T) {
		dec := EvaluateRotation(RotationInput{
			SessionRef:         "sess-1",
			AutoCompact:        true,
			ContextWindow:      200_000,
			SoftLimitTokens:    120_000,
			ContextTokens:      32_000,
			TurnCount:          6,
			IdleRefreshMinutes: 45,
			LastActivityAt:     now.Add(-60 * time.Minute),
			Now:                now,
		})
		if !dec.ShouldRotate || dec.Reason != ReasonIdleRefresh {
			t.Fatalf("got %+v, want idle_refresh", dec)
		}
	})

	t.Run("does not rotate on idle expiry when session is still tiny", func(t *testing.T) {
		dec := EvaluateRotation(RotationInput{
			SessionRef:         "sess-1",
			AutoCompact:        true,
			ContextWindow:      200_000,
			SoftLimitTokens:    120_000,
			ContextTokens:      6_000,
			TurnCount:          2,
			IdleRefreshMinutes: 45,
			LastActivityAt:     now.Add(-90 * time.Minute),
			Now:                now,
		})
		if dec.ShouldRotate {
			t.Fatalf("tiny idle session should resume, got %+v", dec)
		}
	})
}

type fakeGenerator struct {
	enabled bool
	out     string
	err     error
}

func (f fakeGenerator) Enabled() bool { return f.enabled }
func (f fakeGenerator) GenerateText(_ context.Context, _, _ string) (string, error) {
	return f.out, f.err
}

func TestCompactExtractiveAndLLM(t *testing.T) {
	msgs := []Message{
		{Sequence: 1, AuthorKind: "user", AuthorName: "Alice", Body: "Let's fix PR #88 on branch feat/bot-context in server/internal/run/context.go"},
		{Sequence: 2, AuthorKind: "agent", AuthorName: "Bot", Body: "Checked https://github.com/podgents/podgents/pull/88 and found the prompt bloat bug."},
		{Sequence: 3, AuthorKind: "agent", AuthorName: "Bot", Body: "NO_REPLY"},
	}

	ext := CompactExtractive("", msgs)
	if ext.Kind != "extractive" || ext.CoveredThrough != 3 {
		t.Fatalf("extractive = %+v", ext)
	}
	if !strings.Contains(ext.Summary, "PR #88") || !strings.Contains(ext.Summary, "feat/bot-context") {
		t.Fatalf("missing references in extractive summary: %s", ext.Summary)
	}

	llmRes := CompactWithLLM(context.Background(), fakeGenerator{enabled: true, out: "**进行中的事项**\n- 修复 PR #88"}, "", msgs)
	if llmRes.Kind != "llm" || llmRes.CoveredThrough != 3 || !strings.Contains(llmRes.Summary, "PR #88") {
		t.Fatalf("llm compaction = %+v", llmRes)
	}

	fallback := CompactWithLLM(context.Background(), fakeGenerator{enabled: true, err: errors.New("timeout")}, "", msgs)
	if fallback.Kind != "extractive" || fallback.CoveredThrough != 3 {
		t.Fatalf("fallback compaction = %+v", fallback)
	}
}
