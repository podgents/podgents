package executor

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	v1 "github.com/podgents/podgents/contracts/go/v1"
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

func TestPruneManagedAttachmentsOnlyRemovesDaemonOwnedFilesAndPreservesUserEntries(t *testing.T) {
	dir := t.TempDir()
	manifestPath := filepath.Join(t.TempDir(), "manifest.json")
	outsideDir := t.TempDir()
	outsideTarget := filepath.Join(outsideDir, "important.txt")
	if err := os.WriteFile(outsideTarget, []byte("keep-outside"), 0o600); err != nil {
		t.Fatalf("write outside target: %v", err)
	}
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

	// Daemon-managed files.
	writeAged("01-expired.png", 10, 48*time.Hour)
	writeAged("02-oldest.png", 100, 3*time.Hour)
	writeAged("03-middle.png", 100, 2*time.Hour)
	writeAged("04-recent.png", 100, 1*time.Hour)
	writeAged("01-current.png", 100, 0)

	// User-created subdir, user-created file, and symlink must never be touched.
	userSubdir := filepath.Join(dir, "user-notes")
	if err := os.MkdirAll(userSubdir, 0o700); err != nil {
		t.Fatalf("mkdir user-notes: %v", err)
	}
	userSubFile := filepath.Join(userSubdir, "plan.md")
	if err := os.WriteFile(userSubFile, []byte("user subdir content"), 0o600); err != nil {
		t.Fatalf("write user subdir file: %v", err)
	}
	writeAged("user-manual.txt", 100, 72*time.Hour)
	symlinkEntry := filepath.Join(dir, "05-symlink.txt")
	if err := os.Symlink(outsideTarget, symlinkEntry); err != nil {
		t.Fatalf("symlink entry: %v", err)
	}

	managed := map[string]bool{
		"01-expired.png": true,
		"02-oldest.png":  true,
		"03-middle.png":  true,
		"04-recent.png":  true,
		"01-current.png": true,
		"05-symlink.txt": true,
	}
	pruneManagedAttachments(dir, manifestPath, managed, map[string]bool{"01-current.png": true}, 2, 250, 24*time.Hour, now)

	// Managed files are bounded to keep + newest managed entry.
	for _, shouldExist := range []string{"01-current.png", "04-recent.png", "user-manual.txt", "05-symlink.txt"} {
		if _, err := os.Lstat(filepath.Join(dir, shouldExist)); err != nil {
			t.Fatalf("expected %s to remain, err=%v", shouldExist, err)
		}
	}
	if _, err := os.Stat(userSubFile); err != nil {
		t.Fatalf("user subdirectory content was removed: %v", err)
	}
	if _, err := os.Stat(outsideTarget); err != nil {
		t.Fatalf("symlink target outside dir was removed: %v", err)
	}
	for _, shouldBeGone := range []string{"01-expired.png", "02-oldest.png", "03-middle.png"} {
		if _, err := os.Lstat(filepath.Join(dir, shouldBeGone)); !os.IsNotExist(err) {
			t.Fatalf("expected managed file %s to be pruned, stat err=%v", shouldBeGone, err)
		}
	}
}

func TestMaterializeAttachmentsNoItemsPreservesUserDirAndRefusesSymlinkDir(t *testing.T) {
	client := &fakeControlPlane{attachments: map[string]string{
		"file-1": "hello",
	}}
	exec, _ := newTestExecutor(t, client, &fakeEngine{session: newFakeSession()})

	// 1. No-attachment run preserves user directories and files inside attachments/.
	workDir := t.TempDir()
	userSubdir := filepath.Join(workDir, attachmentDir, "custom-folder")
	if err := os.MkdirAll(userSubdir, 0o700); err != nil {
		t.Fatalf("mkdir user subdir: %v", err)
	}
	userFile := filepath.Join(userSubdir, "keep.txt")
	if err := os.WriteFile(userFile, []byte("keep"), 0o600); err != nil {
		t.Fatalf("write user file: %v", err)
	}
	if got := exec.materializeAttachments(context.Background(), "run-empty", workDir, nil); got != nil {
		t.Fatalf("expected nil for empty items, got %+v", got)
	}
	if _, err := os.Stat(userFile); err != nil {
		t.Fatalf("no-attachment run removed user subdir file: %v", err)
	}

	// 2. If attachments itself is a symlink pointing outside the workspace, refuse to follow or prune it.
	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "01-outside.txt")
	if err := os.WriteFile(outsideFile, []byte("outside-data"), 0o600); err != nil {
		t.Fatalf("write outside file: %v", err)
	}
	linkWorkDir := t.TempDir()
	if err := os.Symlink(outsideDir, filepath.Join(linkWorkDir, attachmentDir)); err != nil {
		t.Fatalf("create attachments symlink: %v", err)
	}
	// Pre-populate a manifest referencing 01-outside.txt to ensure symlink guard still blocks pruning.
	saveAttachmentManifest(exec.attachmentManifestPath(linkWorkDir), map[string]bool{"01-outside.txt": true})

	// Empty run must leave outside symlink target untouched.
	exec.materializeAttachments(context.Background(), "run-link-empty", linkWorkDir, nil)
	if _, err := os.Stat(outsideFile); err != nil {
		t.Fatalf("empty run pruned through attachments symlink: %v", err)
	}

	// Non-empty run must fail attachment materialization without writing into outsideDir.
	res := exec.materializeAttachments(context.Background(), "run-link-write", linkWorkDir, []v1.RunAttachment{
		{FileID: "file-1", Name: "doc.txt", Size: 5, Sequence: 1, Kind: "text"},
	})
	if len(res) != 1 || res[0].Failure == "" {
		t.Fatalf("expected symlink attachments dir to fail materialization, got %+v", res)
	}
	if _, err := os.Stat(filepath.Join(outsideDir, "01-doc.txt")); !os.IsNotExist(err) {
		t.Fatalf("attachment was written through symlink into outside dir")
	}
	if _, err := os.Stat(outsideFile); err != nil {
		t.Fatalf("outside target file was modified: %v", err)
	}
}
