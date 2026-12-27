package executor

import (
	"context"
	"io"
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

func TestPruneManagedAttachmentsChecksFingerprintAndPreservesUserEntries(t *testing.T) {
	dir := t.TempDir()
	manifestPath := filepath.Join(t.TempDir(), "manifest.json")
	outsideDir := t.TempDir()
	outsideTarget := filepath.Join(outsideDir, "important.txt")
	if err := os.WriteFile(outsideTarget, []byte("keep-outside"), 0o600); err != nil {
		t.Fatalf("write outside target: %v", err)
	}
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)

	writeAged := func(name string, body []byte, age time.Duration) string {
		t.Helper()
		full := filepath.Join(dir, name)
		if err := os.WriteFile(full, body, 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
		ts := now.Add(-age)
		if err := os.Chtimes(full, ts, ts); err != nil {
			t.Fatalf("chtimes %s: %v", name, err)
		}
		digest, ok := fileSHA256(full)
		if !ok {
			t.Fatalf("hash %s failed", name)
		}
		return digest
	}

	// Daemon-managed files with recorded SHA-256 fingerprints.
	dExpired := writeAged("01-expired.png", make([]byte, 10), 48*time.Hour)
	dOldest := writeAged("02-oldest.png", make([]byte, 100), 3*time.Hour)
	dEdited := writeAged("03-edited.png", []byte("original-daemon-bytes"), 72*time.Hour)
	dRecent := writeAged("04-recent.png", make([]byte, 100), 1*time.Hour)
	dCurrent := writeAged("01-current.png", make([]byte, 100), 0)

	// Simulate the user editing 03-edited.png after download: fingerprint no longer matches.
	if err := os.WriteFile(filepath.Join(dir, "03-edited.png"), []byte("user-modified-content"), 0o600); err != nil {
		t.Fatalf("modify 03-edited.png: %v", err)
	}
	editedTS := now.Add(-72 * time.Hour)
	if err := os.Chtimes(filepath.Join(dir, "03-edited.png"), editedTS, editedTS); err != nil {
		t.Fatalf("chtimes 03-edited.png: %v", err)
	}

	// User-created subdir, user-created file, and symlink must never be touched.
	userSubdir := filepath.Join(dir, "user-notes")
	if err := os.MkdirAll(userSubdir, 0o700); err != nil {
		t.Fatalf("mkdir user-notes: %v", err)
	}
	userSubFile := filepath.Join(userSubdir, "plan.md")
	if err := os.WriteFile(userSubFile, []byte("user subdir content"), 0o600); err != nil {
		t.Fatalf("write user subdir file: %v", err)
	}
	writeAged("user-manual.txt", []byte("manual"), 72*time.Hour)
	symlinkEntry := filepath.Join(dir, "05-symlink.txt")
	if err := os.Symlink(outsideTarget, symlinkEntry); err != nil {
		t.Fatalf("symlink entry: %v", err)
	}

	managed := map[string]string{
		"01-expired.png": dExpired,
		"02-oldest.png":  dOldest,
		"03-edited.png":  dEdited,
		"04-recent.png":  dRecent,
		"01-current.png": dCurrent,
		"05-symlink.txt": dExpired,
	}
	pruneManagedAttachments(dir, manifestPath, managed, map[string]bool{"01-current.png": true}, 2, 250, 24*time.Hour, now)

	// Managed files are bounded to keep + newest managed entry; edited file is preserved and dropped from manifest.
	for _, shouldExist := range []string{"01-current.png", "04-recent.png", "03-edited.png", "user-manual.txt", "05-symlink.txt"} {
		if _, err := os.Lstat(filepath.Join(dir, shouldExist)); err != nil {
			t.Fatalf("expected %s to remain, err=%v", shouldExist, err)
		}
	}
	if _, stillManaged := managed["03-edited.png"]; stillManaged {
		t.Fatal("user-edited file must be removed from managed manifest")
	}
	if _, err := os.Stat(userSubFile); err != nil {
		t.Fatalf("user subdirectory content was removed: %v", err)
	}
	if _, err := os.Stat(outsideTarget); err != nil {
		t.Fatalf("symlink target outside dir was removed: %v", err)
	}
	for _, shouldBeGone := range []string{"01-expired.png", "02-oldest.png"} {
		if _, err := os.Lstat(filepath.Join(dir, shouldBeGone)); !os.IsNotExist(err) {
			t.Fatalf("expected unmodified managed file %s to be pruned, stat err=%v", shouldBeGone, err)
		}
	}
}

func TestMaterializeAttachmentsDoesNotOverwriteUnownedOrEditedFilesAndRefusesSymlinkDir(t *testing.T) {
	client := &fakeControlPlane{attachments: map[string]string{
		"file-1": "daemon-v1",
		"file-2": "daemon-v2",
	}}
	exec, _ := newTestExecutor(t, client, &fakeEngine{session: newFakeSession()})

	// 1. First-time download must not overwrite a pre-existing unowned regular file with the same name.
	workDir := t.TempDir()
	attDir := filepath.Join(workDir, attachmentDir)
	if err := os.MkdirAll(attDir, 0o700); err != nil {
		t.Fatalf("mkdir attDir: %v", err)
	}
	userOriginal := filepath.Join(attDir, "01-note.txt")
	if err := os.WriteFile(userOriginal, []byte("my-own-file"), 0o600); err != nil {
		t.Fatalf("write user file: %v", err)
	}
	got := exec.materializeAttachments(context.Background(), "run-1", workDir, []v1.RunAttachment{
		{FileID: "file-1", Name: "note.txt", Size: 9, Sequence: 1, Kind: "text"},
	})
	if len(got) != 1 || got[0].Path != "attachments/01-note-2.txt" {
		t.Fatalf("expected alternate filename for collision with unowned file, got %+v", got)
	}
	rawUser, _ := os.ReadFile(userOriginal)
	if string(rawUser) != "my-own-file" {
		t.Fatalf("unowned file was overwritten: %q", string(rawUser))
	}
	rawDaemon, _ := os.ReadFile(filepath.Join(attDir, "01-note-2.txt"))
	if string(rawDaemon) != "daemon-v1" {
		t.Fatalf("downloaded file content = %q, want daemon-v1", string(rawDaemon))
	}

	// 2. No-attachment run preserves user directories and files inside attachments/.
	userSubdir := filepath.Join(attDir, "custom-folder")
	if err := os.MkdirAll(userSubdir, 0o700); err != nil {
		t.Fatalf("mkdir user subdir: %v", err)
	}
	userFile := filepath.Join(userSubdir, "keep.txt")
	if err := os.WriteFile(userFile, []byte("keep"), 0o600); err != nil {
		t.Fatalf("write user file: %v", err)
	}
	if empty := exec.materializeAttachments(context.Background(), "run-empty", workDir, nil); empty != nil {
		t.Fatalf("expected nil for empty items, got %+v", empty)
	}
	if _, err := os.Stat(userFile); err != nil {
		t.Fatalf("no-attachment run removed user subdir file: %v", err)
	}

	// 3. If attachments itself is a symlink pointing outside the workspace, refuse to follow or prune it.
	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "01-outside.txt")
	if err := os.WriteFile(outsideFile, []byte("outside-data"), 0o600); err != nil {
		t.Fatalf("write outside file: %v", err)
	}
	outsideDigest, _ := fileSHA256(outsideFile)
	linkWorkDir := t.TempDir()
	if err := os.Symlink(outsideDir, filepath.Join(linkWorkDir, attachmentDir)); err != nil {
		t.Fatalf("create attachments symlink: %v", err)
	}
	saveAttachmentManifest(exec.attachmentManifestPath(linkWorkDir), map[string]string{"01-outside.txt": outsideDigest})

	exec.materializeAttachments(context.Background(), "run-link-empty", linkWorkDir, nil)
	if _, err := os.Stat(outsideFile); err != nil {
		t.Fatalf("empty run pruned through attachments symlink: %v", err)
	}
	res := exec.materializeAttachments(context.Background(), "run-link-write", linkWorkDir, []v1.RunAttachment{
		{FileID: "file-2", Name: "doc.txt", Size: 9, Sequence: 1, Kind: "text"},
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

func TestCommitAttachmentFileFailsImmediatelyOnENOTDIRAndAvoidsDownloadRaceOverwrite(t *testing.T) {
	// 1. Passing a regular file as the parent directory triggers ENOTDIR; commit must fail immediately without looping.
	parentFile := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(parentFile, []byte("file"), 0o600); err != nil {
		t.Fatalf("write parent file: %v", err)
	}
	tmpFile := filepath.Join(t.TempDir(), "src.tmp")
	if err := os.WriteFile(tmpFile, []byte("payload"), 0o600); err != nil {
		t.Fatalf("write tmp: %v", err)
	}
	used := map[string]bool{}
	if _, err := commitAttachmentFile(context.Background(), parentFile, tmpFile, 0, "note.txt", "deadbeef", used, map[string]string{}); err == nil {
		t.Fatal("expected ENOTDIR error when target parent is a regular file")
	}
	if len(used) != 1 {
		t.Fatalf("commitAttachmentFile retried on non-ErrExist error: attempts=%d, want 1", len(used))
	}

	// 2. If a user creates a same-named file WHILE the attachment is downloading, commit must pick a
	// new filename instead of overwriting the user's file.
	workDir := t.TempDir()
	attDir := filepath.Join(workDir, attachmentDir)
	raceClient := &raceAttachmentControlPlane{
		onOpen: func() {
			_ = os.WriteFile(filepath.Join(attDir, "01-report.txt"), []byte("user-created-mid-download"), 0o600)
		},
		body: "daemon-downloaded-report",
	}
	exec, _ := newTestExecutor(t, raceClient, &fakeEngine{session: newFakeSession()})
	res := exec.materializeAttachments(context.Background(), "run-race", workDir, []v1.RunAttachment{
		{FileID: "f-race", Name: "report.txt", Size: 24, Sequence: 1, Kind: "text"},
	})
	if len(res) != 1 || res[0].Failure != "" {
		t.Fatalf("unexpected materialize result: %+v", res)
	}
	if res[0].Path != "attachments/01-report-2.txt" {
		t.Fatalf("expected alternate filename after mid-download collision, got %q", res[0].Path)
	}
	rawUser, err := os.ReadFile(filepath.Join(attDir, "01-report.txt"))
	if err != nil || string(rawUser) != "user-created-mid-download" {
		t.Fatalf("user file created during download was overwritten: raw=%q err=%v", string(rawUser), err)
	}
	rawDaemon, err := os.ReadFile(filepath.Join(attDir, "01-report-2.txt"))
	if err != nil || string(rawDaemon) != "daemon-downloaded-report" {
		t.Fatalf("daemon file content = %q err=%v", string(rawDaemon), err)
	}
}

type raceAttachmentControlPlane struct {
	fakeControlPlane
	onOpen func()
	body   string
}

func (r *raceAttachmentControlPlane) OpenAttachment(_ context.Context, _, _ string) (io.ReadCloser, string, error) {
	if r.onOpen != nil {
		r.onOpen()
	}
	return io.NopCloser(strings.NewReader(r.body)), "text/plain", nil
}
