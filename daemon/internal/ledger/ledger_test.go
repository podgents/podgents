package ledger

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAppendReadAndLimit(t *testing.T) {
	dir := t.TempDir()
	ledger := New(dir)
	for index := 0; index < 3; index++ {
		if err := ledger.Append(Entry{
			Kind: KindRunFinished, RunID: "run-" + string(rune('a'+index)),
			At: time.Date(2026, 11, 4, 9, index, 0, 0, time.UTC),
		}); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := ledger.Read(0)
	if err != nil || len(entries) != 3 {
		t.Fatalf("read all = %d, %v", len(entries), err)
	}
	limited, _ := ledger.Read(2)
	if len(limited) != 2 || limited[1].RunID != "run-c" {
		t.Fatalf("limit should return latest entries: %+v", limited)
	}
	info, err := os.Stat(filepath.Join(dir, "runs.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("ledger mode = %o, want 600", info.Mode().Perm())
	}
}

func TestCorruptLineIsSkipped(t *testing.T) {
	dir := t.TempDir()
	ledger := New(dir)
	if err := ledger.Append(Entry{Kind: KindRunStarted, RunID: "ok-1"}); err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(filepath.Join(dir, "runs.jsonl"), os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.WriteString("{broken\n"); err != nil {
		t.Fatal(err)
	}
	_ = file.Close()
	if err := ledger.Append(Entry{Kind: KindRunFinished, RunID: "ok-2"}); err != nil {
		t.Fatal(err)
	}
	entries, err := ledger.Read(0)
	if err != nil || len(entries) != 2 {
		t.Fatalf("corrupt line should be skipped, got %+v (%v)", entries, err)
	}
}
