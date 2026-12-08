package bot

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/podgents/podgents/server/internal/llm"
)

func TestComputeMemoryRetention(t *testing.T) {
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	thirtyDaysAgo := now.Add(-30 * 24 * time.Hour)

	if got := ComputeMemoryRetention(MemoryKindEpisodic, 1, 0, true, thirtyDaysAgo, now); got != 1.0 {
		t.Fatalf("pinned retention = %f, want 1.0", got)
	}
	if got := ComputeMemoryRetention(MemoryKindEpisodic, 3, 0, false, now, now); got != 1.0 {
		t.Fatalf("fresh retention = %f, want 1.0", got)
	}

	ep := ComputeMemoryRetention(MemoryKindEpisodic, 3, 0, false, thirtyDaysAgo, now)
	sem := ComputeMemoryRetention(MemoryKindSemantic, 3, 0, false, thirtyDaysAgo, now)
	proc := ComputeMemoryRetention(MemoryKindProcedural, 3, 0, false, thirtyDaysAgo, now)
	if !(ep < sem && sem < proc) {
		t.Fatalf("expected episodic (%f) < semantic (%f) < procedural (%f)", ep, sem, proc)
	}

	recalled := ComputeMemoryRetention(MemoryKindEpisodic, 3, 8, false, thirtyDaysAgo, now)
	if recalled <= ep {
		t.Fatalf("spacing effect should raise retention: recalled=%f baseline=%f", recalled, ep)
	}

	important := ComputeMemoryRetention(MemoryKindEpisodic, 5, 0, false, thirtyDaysAgo, now)
	if important <= ep {
		t.Fatalf("higher importance should slow decay: important=%f baseline=%f", important, ep)
	}
}

func TestTokenizeAndLexicalMatchBilingual(t *testing.T) {
	tokens := TokenizeMemoryText("生产发布窗口改到周四 deploy-window")
	foundBigram := false
	foundASCII := false
	for _, tok := range tokens {
		if tok == "发布" {
			foundBigram = true
		}
		if tok == "deploy-window" {
			foundASCII = true
		}
	}
	if !foundBigram || !foundASCII {
		t.Fatalf("unexpected tokens: %v", tokens)
	}

	q := "发布窗口"
	qToks := TokenizeMemoryText(q)
	hit := ScoreLexicalMatch(q, qToks, "每周四晚为生产发布窗口", "生产变更避免在周五执行", []string{"release"})
	miss := ScoreLexicalMatch(q, qToks, "午饭偏好清淡饮食", "不吃香菜和辣椒", []string{"food"})
	if hit <= 0.6 {
		t.Fatalf("expected strong bilingual hit score, got %f", hit)
	}
	if miss > 0.05 {
		t.Fatalf("expected near-zero miss score, got %f", miss)
	}
}

func TestLongPromptCueDoesNotDiluteLexicalMatch(t *testing.T) {
	longCue := strings.Repeat("2026-12-08 INFO worker heartbeat ok latency=4ms queue=0 host=node-a ", 12) +
		"刚刚线上监控报警 Redis 延迟升高，帮我按平时排查步骤看看怎么处理。"
	qToks := TokenizeMemoryText(longCue)

	hit := ScoreLexicalMatch(longCue, qToks, "Redis 延迟升高排查路径", "优先检查 slowlog 与大 key，再核对连接池饱和度。", []string{"redis", "oncall"})
	miss := ScoreLexicalMatch(longCue, qToks, "团队午餐偏好", "周五订轻食沙拉不加香菜", []string{"food"})
	if hit < 0.25 {
		t.Fatalf("long prompt cue diluted matching memory score to %f, want >= 0.25", hit)
	}
	if miss >= 0.08 {
		t.Fatalf("unrelated memory should stay below minRel under long cue, got %f", miss)
	}
}

func TestScoreAndMMRSelection(t *testing.T) {
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	makeRow := func(id, kind, summary, content string, tags []string, importance int, daysAgo int, vec []float32) memoryEntryRow {
		ts := now.Add(-time.Duration(daysAgo) * 24 * time.Hour)
		e := MemoryEntry{
			ID:         id,
			Kind:       kind,
			Summary:    summary,
			Content:    content,
			Tags:       tags,
			Importance: importance,
			Status:     MemoryStatusActive,
			CreatedAt:  ts,
			UpdatedAt:  ts,
		}
		e.Retention = ComputeMemoryRetention(e.Kind, e.Importance, 0, false, ts, now)
		return memoryEntryRow{
			entry:          e,
			embedding:      llm.EncodeEmbedding(vec),
			embeddingModel: "test-embed",
		}
	}

	rows := []memoryEntryRow{
		makeRow("dup-1", MemoryKindSemantic, "Release window is Thursday night", "Deployments happen Thursday at 20:00 UTC", []string{"deploy"}, 5, 1, []float32{0.99, 0.14}),
		makeRow("dup-2", MemoryKindSemantic, "Release window is Thursday night", "Deployments happen Thursday at 20:00 UTC every week", []string{"deploy"}, 5, 2, []float32{0.99, 0.14}),
		makeRow("distinct", MemoryKindProcedural, "Rollback checklist after deploy failure", "Run migrate down and notify on-call channel after deploy rollback", []string{"deploy"}, 4, 3, []float32{0.78, 0.62}),
		makeRow("unrelated", MemoryKindEpisodic, "Team coffee order", "Oat milk latte without sugar", []string{"coffee"}, 2, 1, []float32{-0.31, 0.95}),
	}

	qVec := []float32{0.95, 0.31}
	scored, mode := scoreMemoryCandidates("Thursday deploy release", qVec, "test-embed", rows)
	if mode != "hybrid" {
		t.Fatalf("mode = %q, want hybrid", mode)
	}
	for _, c := range scored {
		if c.row.entry.ID == "unrelated" {
			t.Fatalf("unrelated entry should have been filtered below relevance threshold")
		}
	}

	picked := selectWithMMR(scored, 2, memoryMMRLambda)
	if len(picked) != 2 {
		t.Fatalf("picked len = %d, want 2", len(picked))
	}
	if picked[0].row.entry.ID != "dup-1" {
		t.Fatalf("first pick = %s, want dup-1", picked[0].row.entry.ID)
	}
	if picked[1].row.entry.ID != "distinct" {
		t.Fatalf("MMR should diversify second pick to distinct instead of near-duplicate dup-2, got %s", picked[1].row.entry.ID)
	}
}

func TestShouldArchiveByDecay(t *testing.T) {
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	old := now.Add(-60 * 24 * time.Hour)

	faded := MemoryEntry{
		Kind:       MemoryKindEpisodic,
		Importance: 2,
		Status:     MemoryStatusActive,
		CreatedAt:  old,
		UpdatedAt:  old,
	}
	faded.Retention = ComputeMemoryRetention(faded.Kind, faded.Importance, 0, false, old, now)
	if !shouldArchiveByDecay(faded, now) {
		t.Fatalf("faded low-importance episode (retention=%f) should archive", faded.Retention)
	}

	pinned := faded
	pinned.Pinned = true
	pinned.Retention = 1.0
	if shouldArchiveByDecay(pinned, now) {
		t.Fatal("pinned entry must never auto-archive")
	}

	critical := MemoryEntry{
		Kind:       MemoryKindSemantic,
		Importance: 5,
		Status:     MemoryStatusActive,
		CreatedAt:  now.Add(-365 * 24 * time.Hour),
		UpdatedAt:  now.Add(-365 * 24 * time.Hour),
	}
	critical.Retention = math.Min(0.05, ComputeMemoryRetention(critical.Kind, critical.Importance, 0, false, critical.CreatedAt, now))
	if shouldArchiveByDecay(critical, now) {
		t.Fatal("high-importance entry (importance 5) should not auto-archive on passive decay")
	}
}
