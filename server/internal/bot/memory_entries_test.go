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

func TestMergePinnedPromptMemories(t *testing.T) {
	pinnedA := MemoryEntry{ID: "pin-a", Kind: MemoryKindSemantic, Summary: "Rule A", Content: "Always sign commits", Importance: 5, Pinned: true}
	pinnedB := MemoryEntry{ID: "pin-b", Kind: MemoryKindProcedural, Summary: "Rule B", Content: "Check logs before restart", Importance: 4, Pinned: true}
	pinnedC := MemoryEntry{ID: "pin-c", Kind: MemoryKindSemantic, Summary: "Rule C", Content: "Extra pinned", Importance: 3, Pinned: true}

	// Empty associative recall still receives up to maxPinned anchors.
	onlyPinned := mergePinnedPromptMemories(nil, []MemoryEntry{pinnedA, pinnedB, pinnedC}, 6, 2)
	if len(onlyPinned) != 2 || onlyPinned[0].Entry.ID != "pin-a" || onlyPinned[1].Entry.ID != "pin-b" {
		t.Fatalf("onlyPinned = %+v, want [pin-a, pin-b]", onlyPinned)
	}

	// Already-recalled pinned entry is not duplicated and counts toward the pinned quota.
	recalled := []MemoryRecallItem{
		{Entry: pinnedA, Score: 0.9},
		{Entry: MemoryEntry{ID: "m1"}, Score: 0.8},
		{Entry: MemoryEntry{ID: "m2"}, Score: 0.7},
		{Entry: MemoryEntry{ID: "m3"}, Score: 0.6},
	}
	merged := mergePinnedPromptMemories(recalled, []MemoryEntry{pinnedA, pinnedB, pinnedC}, 4, 2)
	if len(merged) != 4 {
		t.Fatalf("merged len = %d, want 4", len(merged))
	}
	wantIDs := []string{"pin-a", "pin-b", "m1", "m2"}
	for i, want := range wantIDs {
		if merged[i].Entry.ID != want {
			t.Fatalf("merged[%d] = %s, want %s (all=%+v)", i, merged[i].Entry.ID, want, merged)
		}
	}

	// A recalled pinned entry sitting at the tail of recalled must still survive truncation.
	tailPinnedRecalled := []MemoryRecallItem{
		{Entry: MemoryEntry{ID: "m1"}, Score: 0.9},
		{Entry: MemoryEntry{ID: "m2"}, Score: 0.8},
		{Entry: MemoryEntry{ID: "m3"}, Score: 0.7},
		{Entry: pinnedA, Score: 0.6},
	}
	tailMerged := mergePinnedPromptMemories(tailPinnedRecalled, []MemoryEntry{pinnedA, pinnedB}, 4, 2)
	wantTail := []string{"pin-a", "pin-b", "m1", "m2"}
	if len(tailMerged) != len(wantTail) {
		t.Fatalf("tailMerged len = %d, want %d", len(tailMerged), len(wantTail))
	}
	for i, want := range wantTail {
		if tailMerged[i].Entry.ID != want {
			t.Fatalf("tailMerged[%d] = %s, want %s", i, tailMerged[i].Entry.ID, want)
		}
	}

	// Explicit search via scoreMemoryCandidates still filters unrelated pinned entries below minRel.
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	pinnedRow := memoryEntryRow{
		entry: MemoryEntry{
			ID: "pin-unrelated", Kind: MemoryKindSemantic, Summary: "GPG commit signing",
			Content: "Sign git commits with verified key", Importance: 5, Pinned: true,
			Status: MemoryStatusActive, Retention: 1.0, CreatedAt: now, UpdatedAt: now,
		},
	}
	scored, _ := scoreMemoryCandidates("午饭吃什么沙拉", nil, "", []memoryEntryRow{pinnedRow})
	if len(scored) != 0 {
		t.Fatalf("explicit search should not return unrelated pinned entry, got %+v", scored)
	}
}

func TestFormatDistillWindowAndExistingContext(t *testing.T) {
	msgs := []distillWindowMessage{
		{Sequence: 1, AuthorKind: "user", AuthorID: "u1", Body: "以后发版前先跑完回归测试"},
		{Sequence: 2, AuthorKind: "agent", AuthorID: "bot-1", Body: "NO_REPLY"},
		{Sequence: 3, AuthorKind: "agent", AuthorID: "agent-other", Body: "我来检查 lint"},
		{Sequence: 4, AuthorKind: "user", AuthorID: "u1", Body: "不对，也要附上页面截图"},
		{Sequence: 5, AuthorKind: "agent", AuthorID: "bot-1", Body: "收到，后续每次发版前都会跑回归并附截图。"},
	}

	window, runes := formatDistillWindow(msgs, "bot-1", 2000)
	if runes == 0 {
		t.Fatal("expected non-zero content runes")
	}
	for _, want := range []string{"User:\n以后发版前先跑完回归测试", "OtherAgent:\n我来检查 lint", "User:\n不对，也要附上页面截图", "Bot:\n收到，后续每次发版前都会跑回归并附截图。"} {
		if !strings.Contains(window, want) {
			t.Fatalf("window missing %q:\n%s", want, window)
		}
	}
	if strings.Contains(window, "NO_REPLY") {
		t.Fatalf("window must omit NO_REPLY:\n%s", window)
	}

	// Tight budget keeps the newest triggering turn instead of dropping it.
	tight, _ := formatDistillWindow(msgs, "bot-1", 40)
	if !strings.Contains(tight, "Bot:\n收到") {
		t.Fatalf("tight window should retain newest reply, got:\n%s", tight)
	}

	prompt := buildDistillUserPrompt("偏好简洁回答", []MemoryEntry{
		{ID: "mem-1", Kind: MemoryKindSemantic, Summary: "发版要求", Content: "发版前跑回归测试"},
	}, "RECENT CONVERSATION", window)
	for _, want := range []string{"CORE MEMORY (MEMORY.md):", "偏好简洁回答", "EXISTING MEMORIES", "[mem-1] (semantic) 发版要求", "RECENT CONVERSATION:"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("distill prompt missing %q:\n%s", want, prompt)
		}
	}
}

func TestParseDistilledDraftsActions(t *testing.T) {
	raw := "```json\n" + `[
		{"action":"supersede","supersedes_id":"11111111-2222-3333-4444-555555555555","kind":"semantic","summary":"发版要求升级","content":"发版前跑回归并附截图","tags":["release"],"importance":4},
		{"action":"skip","kind":"episodic","summary":"寒暄","content":"打招呼"},
		{"kind":"procedural","summary":"旧格式兼容","content":"未传 action 时默认创建"}
	]` + "\n```"
	drafts := parseDistilledDrafts(raw)
	if len(drafts) != 3 {
		t.Fatalf("drafts len = %d, want 3", len(drafts))
	}
	if drafts[0].Action != "supersede" || drafts[0].SupersedesID != "11111111-2222-3333-4444-555555555555" {
		t.Fatalf("drafts[0] = %+v", drafts[0])
	}
	if drafts[1].Action != "skip" {
		t.Fatalf("drafts[1].Action = %q, want skip", drafts[1].Action)
	}
	if drafts[2].Action != "" || drafts[2].Kind != "procedural" {
		t.Fatalf("drafts[2] = %+v", drafts[2])
	}
}

func TestClipTailRunesByLine(t *testing.T) {
	transcript := strings.Join([]string{
		"#1 [user] Alice: 最初的探索讨论与试错记录",
		"#2 [agent] Bot: 尝试方案 A，发现不满足要求",
		"#3 [user] Alice: 最终定论：以后所有发布都走周四窗口并附截图",
		"#4 [agent] Bot: 明白，已按最终定论执行。",
	}, "\n")
	clipped := clipTailRunesByLine(transcript, 65)
	if strings.Contains(clipped, "最初的探索") {
		t.Fatalf("tail clip should drop earliest exploratory line:\n%s", clipped)
	}
	if !strings.Contains(clipped, "最终定论") || !strings.Contains(clipped, "已按最终定论执行") {
		t.Fatalf("tail clip must preserve trailing settled conclusions:\n%s", clipped)
	}
	if strings.Index(clipped, "#3") > strings.Index(clipped, "#4") {
		t.Fatalf("tail clip must stay in chronological order:\n%s", clipped)
	}
}
