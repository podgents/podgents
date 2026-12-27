package executor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestLocalAttachmentNameTruncatesUTF8SafelyForLongCJKNames(t *testing.T) {
	cases := []string{
		"a" + strings.Repeat("中", 25) + ".png",
		strings.Repeat("产品需求设计文档截图说明", 5) + ".pdf",
		"report-" + strings.Repeat("🚀", 20) + ".txt",
	}
	dir := t.TempDir()
	used := map[string]bool{}
	for idx, raw := range cases {
		name := localAttachmentName(idx, raw, used)
		if !utf8.ValidString(name) {
			t.Fatalf("localAttachmentName(%q) = %q is invalid UTF-8", raw, name)
		}
		ext := filepath.Ext(name)
		stem := strings.TrimPrefix(strings.TrimSuffix(name, ext), "01-")
		stem = strings.TrimPrefix(stem, "02-")
		stem = strings.TrimPrefix(stem, "03-")
		if len(stem) > maxAttachmentStemBytes {
			t.Fatalf("stem %q exceeds %d bytes (%d)", stem, maxAttachmentStemBytes, len(stem))
		}
		// Creating the file on disk verifies APFS/POSIX filename validity (no EINVAL).
		full := filepath.Join(dir, name)
		if err := os.WriteFile(full, []byte("ok"), 0o600); err != nil {
			t.Fatalf("write %q: %v", name, err)
		}
	}
}

func TestPruneAttachmentDirBoundsCrossRunLeftovers(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)

	writeAged := func(name string, size int, age time.Duration) {
		t.Helper()
		full := filepath.Join(dir, name)
		if err := os.WriteFile(full, make([]byte, size), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
		ts := now.Add(-age)
		if err := os.Chtimes(full, ts, ts); err != nil {
			t.Fatalf("chtimes %s: %v", name, err)
		}
	}

	writeAged("01-expired.png", 10, 48*time.Hour)
	writeAged("02-oldest.png", 100, 3*time.Hour)
	writeAged("03-middle.png", 100, 2*time.Hour)
	writeAged("04-recent.png", 100, 1*time.Hour)
	writeAged("01-current.png", 100, 0)

	// Cap to 2 files and 250 bytes, keeping 01-current.png unconditionally.
	pruneAttachmentDir(dir, map[string]bool{"01-current.png": true}, 2, 250, 24*time.Hour, now)

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	if len(names) != 2 || names[0] != "01-current.png" || names[1] != "04-recent.png" {
		t.Fatalf("remaining attachments = %v, want [01-current.png 04-recent.png]", names)
	}
}
