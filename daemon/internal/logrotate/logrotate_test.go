package logrotate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriterRotatesAndPrunes(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "daemon.log")
	writer, err := New(path, 32, 2)
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	defer func() { _ = writer.Close() }()

	for i := 0; i < 8; i++ {
		if _, err := writer.Write([]byte(strings.Repeat("x", 16) + "\n")); err != nil {
			t.Fatalf("write %d: %v", i, err)
		}
	}
	// 32-byte limit per file and 17 bytes per write: rotation occurs every two writes.
	backups, err := filepath.Glob(path + ".*")
	if err != nil {
		t.Fatalf("glob: %v", err)
	}
	if len(backups) != 2 {
		t.Fatalf("backups = %v, want exactly 2 (maxBackups)", backups)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("active file missing: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if info.Size() > 32 {
		t.Fatalf("active size = %d, want <= 32", info.Size())
	}
}

func TestWriterZeroBackupsTruncates(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "runs.jsonl")
	writer, err := New(path, 8, 0)
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	defer func() { _ = writer.Close() }()

	if _, err := writer.Write([]byte("0123456789\n")); err != nil {
		t.Fatalf("write: %v", err)
	}
	if _, err := writer.Write([]byte("abc\n")); err != nil {
		t.Fatalf("write: %v", err)
	}
	backups, _ := filepath.Glob(path + ".*")
	if len(backups) != 0 {
		t.Fatalf("unexpected backups: %v", backups)
	}
	payload, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if string(payload) != "abc\n" {
		t.Fatalf("active file = %q, want only the post-rotation write", string(payload))
	}
}

func TestWriterAppendsAcrossReopen(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "daemon.log")
	first, err := New(path, 1<<20, 3)
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	if _, err := first.Write([]byte("one\n")); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := first.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	second, err := New(path, 1<<20, 3)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer func() { _ = second.Close() }()
	if _, err := second.Write([]byte("two\n")); err != nil {
		t.Fatalf("write: %v", err)
	}
	payload, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if string(payload) != "one\ntwo\n" {
		t.Fatalf("payload = %q", string(payload))
	}
}

