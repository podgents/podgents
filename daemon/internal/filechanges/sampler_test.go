package filechanges

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// This file uses real git repositories to pin two invariants:
//  1. The baseline is HEAD at attempt start; paths already dirty/untracked are not attributed to this run.
//  2. Failures/limits only return stable reason codes and do not block execution.
func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	command := exec.Command("git", append([]string{"-C", dir}, args...)...)
	command.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.dev",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.dev")
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v (%s)", args, err, output)
	}
	return string(output)
}

func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()
	full := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func commitAll(t *testing.T, dir, message string) {
	t.Helper()
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-m", message)
}

func newRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	git(t, dir, "init", "-q")
	writeFile(t, dir, "a.txt", "1\n2\n")
	writeFile(t, dir, "b.txt", "keep\n")
	writeFile(t, dir, "pre/dirty.txt", "before\n")
	commitAll(t, dir, "base")
	return dir
}

func TestCollectExcludesPreExistingChanges(t *testing.T) {
	dir := newRepo(t)
	// Changes already present before the attempt: one tracked file modified and one untracked file/directory present.
	writeFile(t, dir, "pre/dirty.txt", "before\nchanged before run\n")
	writeFile(t, dir, "pre/untracked-before.txt", "already here\n")
	snapshot := Begin(dir, 2*time.Second)
	if snapshot.reason != "" || snapshot.base == "" {
		t.Fatalf("snapshot = %+v", snapshot)
	}

	// Changes during the attempt: two tracked files plus one new file.
	writeFile(t, dir, "a.txt", "1\n2\n3\n4\n5\n")
	writeFile(t, dir, "b.txt", "keep\nplus\nminus\n")
	writeFile(t, dir, "new/c.txt", "x\ny")
	changes := snapshot.Collect()
	if changes.Reason != "" {
		t.Fatalf("collect reason = %q", changes.Reason)
	}
	if changes.Base == "" || changes.Truncated {
		t.Fatalf("unexpected base/truncated: %+v", changes)
	}
	byPath := map[string]v1.FileChange{}
	for _, item := range changes.Items {
		byPath[item.Path] = item
	}
	if item, ok := byPath["a.txt"]; !ok || item.Added != 3 || item.Removed != 0 {
		t.Fatalf("a.txt = %+v", byPath["a.txt"])
	}
	if item, ok := byPath["b.txt"]; !ok || item.Added != 2 || item.Removed != 0 {
		// b.txt originally had 1 line; appending 2 lines -> +2/-0.
		t.Fatalf("b.txt = %+v", byPath["b.txt"])
	}
	if item, ok := byPath["new/c.txt"]; !ok || !item.Untracked || item.Added != 2 {
		t.Fatalf("new/c.txt = %+v", byPath["new/c.txt"])
	}
	// Pre-existing changes must be excluded (under-report rather than misattribute).
	for _, name := range []string{"pre/dirty.txt", "pre/untracked-before.txt"} {
		if _, exists := byPath[name]; exists {
			t.Fatalf("%s is pre-existing and must be excluded: %+v", name, changes.Items)
		}
	}
	if changes.TotalAdded != 7 || changes.TotalRemoved != 0 {
		t.Fatalf("totals = %d/%d, want 7/0", changes.TotalAdded, changes.TotalRemoved)
	}
	if changes.SampledFiles != len(changes.Items) {
		t.Fatalf("sampled_files = %d, items = %d", changes.SampledFiles, len(changes.Items))
	}
}

func TestCollectRenameAndBinary(t *testing.T) {
	dir := newRepo(t)
	snapshot := Begin(dir, 2*time.Second)
	git(t, dir, "mv", "b.txt", "renamed.txt")
	writeFile(t, dir, "blob.bin", string([]byte{0x00, 0x01, 0x02, 0x03}))
	changes := snapshot.Collect()
	byPath := map[string]v1.FileChange{}
	for _, item := range changes.Items {
		byPath[item.Path] = item
	}
	renamed, ok := byPath["renamed.txt"]
	if !ok || renamed.FromPath != "b.txt" {
		t.Fatalf("rename = %+v (items %+v)", renamed, changes.Items)
	}
	binary, ok := byPath["blob.bin"]
	if !ok || !binary.Binary || !binary.Untracked {
		t.Fatalf("binary = %+v", binary)
	}
	if binary.Added != 0 || binary.Removed != 0 {
		t.Fatalf("binary must not count lines: %+v", binary)
	}
}

func TestCollectRenamedBinary(t *testing.T) {
	dir := newRepo(t)
	binaryPath := filepath.Join(dir, "blob.bin")
	if err := os.WriteFile(binaryPath, []byte{0x00, 0x01, 0x02}, 0o644); err != nil {
		t.Fatal(err)
	}
	commitAll(t, dir, "binary")
	snapshot := Begin(dir, 2*time.Second)
	git(t, dir, "mv", "blob.bin", "moved.bin")
	changes := snapshot.Collect()
	byPath := map[string]v1.FileChange{}
	for _, item := range changes.Items {
		byPath[item.Path] = item
	}
	moved, ok := byPath["moved.bin"]
	if !ok || !moved.Binary || moved.FromPath != "blob.bin" {
		t.Fatalf("renamed binary = %+v (items %+v)", moved, changes.Items)
	}
	// git may represent a changed binary rename as delete+add; that form must still be recorded.
	parsed := parseNumstat("-\t-\t\x00old.bin\x00new.bin\x00")
	if len(parsed) != 1 || parsed[0].Path != "new.bin" || parsed[0].FromPath != "old.bin" || !parsed[0].Binary {
		t.Fatalf("rename-binary record = %+v", parsed)
	}
}

func TestCollectSerializedBudgetMatchesServerCheck(t *testing.T) {
	dir := newRepo(t)
	snapshot := Begin(dir, 2*time.Second)
	long := strings.Repeat("d", 200) + "/" + strings.Repeat("e", 160)
	for index := 0; index < MaxFiles; index++ {
		writeFile(t, dir, filepath.Join(long, "f"+itoa(index)+".txt"), "line\n")
	}
	changes := snapshot.Collect()
	if !changes.Truncated || changes.Reason != v1.FileChangesSizeExceeded {
		t.Fatalf("expected size_exceeded: %+v", changes)
	}
	encoded, err := json.Marshal(map[string]any{"file_changes": changes})
	if err != nil {
		t.Fatal(err)
	}
	// The server measures the full envelope (`{"file_changes": {...}}` with base/reason/truncated/totals);
	// the daemon must stay within the same budget, or near-limit data is discarded as a whole.
	if len(encoded) > MaxPayloadBytes {
		t.Fatalf("server-shaped envelope = %d bytes, want <= %d", len(encoded), MaxPayloadBytes)
	}
	if changes.SampledFiles != len(changes.Items) || changes.SampledFiles == 0 {
		t.Fatalf("sampled = %d, items = %d", changes.SampledFiles, len(changes.Items))
	}
	t.Logf("真实 git 采样：保留 %d 条，服务端形状整包 %d 字节（上限 %d），reason=%s",
		changes.SampledFiles, len(encoded), MaxPayloadBytes, changes.Reason)
}

func TestCollectNonGitAndEmptyRepo(t *testing.T) {
	plain := t.TempDir()
	if changes := Begin(plain, time.Second).Collect(); changes.Reason != v1.FileChangesNotGitWorktree {
		t.Fatalf("non-git reason = %q", changes.Reason)
	}
	empty := t.TempDir()
	git(t, empty, "init", "-q")
	if changes := Begin(empty, time.Second).Collect(); changes.Reason != v1.FileChangesNoBase {
		t.Fatalf("empty repo reason = %q", changes.Reason)
	}
}

func TestCollectTruncatesAtLimit(t *testing.T) {
	dir := newRepo(t)
	snapshot := Begin(dir, 2*time.Second)
	for index := 0; index < MaxFiles+5; index++ {
		writeFile(t, dir, filepath.Join("many", "f"+itoa(index)+".txt"), "line\n")
	}
	changes := snapshot.Collect()
	if !changes.Truncated || changes.Reason != v1.FileChangesTooManyFiles {
		t.Fatalf("expected too_many_files: %+v", changes)
	}
	if changes.SampledFiles != MaxFiles || len(changes.Items) != MaxFiles {
		t.Fatalf("sampled = %d/%d, want %d", changes.SampledFiles, len(changes.Items), MaxFiles)
	}
}

func itoa(value int) string {
	if value == 0 {
		return "0"
	}
	digits := ""
	for value > 0 {
		digits = string(rune('0'+value%10)) + digits
		value /= 10
	}
	return digits
}

func TestValidRelativePath(t *testing.T) {
	for _, name := range []string{"a.txt", "dir/a.txt", "dir/sub/a.txt", ""} {
		if !validRelativePath(name) {
			t.Fatalf("%q must be accepted", name)
		}
	}
	for _, name := range []string{"/etc/passwd", "../escape", "dir/../../x", "dir//a.txt", "dir\\a.txt", "con\x00trol"} {
		if validRelativePath(name) {
			t.Fatalf("%q must be rejected", name)
		}
	}
}

// serverPayload matches the server's encodeFileChanges: the full envelope includes envelope fields.
func serverPayload(t *testing.T, changes *v1.FileChanges) int {
	t.Helper()
	encoded, err := json.Marshal(map[string]any{"file_changes": changes})
	if err != nil {
		t.Fatal(err)
	}
	return len(encoded)
}

// TestFitFileChangesEnvelopeBudget pins the envelope budget invariants:
// the final envelope (with base/reason/truncated/totals/item count) must be <= 64KiB,
// and must retain a lexicographic path prefix, match totals to retained items, and keep reason/truncated semantics.
func TestFitFileChangesEnvelopeBudget(t *testing.T) {
	// Multi-byte directory name (3 bytes/rune) and JSON-escaped quotes: byte counts differ greatly from rune counts.
	prefix := "目录/带\"引号\"/"
	items := make([]v1.FileChange, 0, MaxFiles)
	for index := 0; index < MaxFiles; index++ {
		items = append(items, v1.FileChange{
			Path:    prefix + strings.Repeat("长", 100) + "/f" + itoa(index) + ".txt",
			Added:   index + 1,
			Removed: index,
		})
	}
	// Precondition: the untrimmed envelope really exceeds the limit (otherwise this test proves nothing).
	oversized := &v1.FileChanges{Base: "git:abc", Items: items, SampledFiles: len(items)}
	if got := serverPayload(t, oversized); got <= MaxPayloadBytes {
		t.Fatalf("fixture too small: %d bytes, want > %d", got, MaxPayloadBytes)
	}
	fitted := fitFileChanges("git:abc", items, false, false)
	if !fitted.Truncated || fitted.Reason != v1.FileChangesSizeExceeded {
		t.Fatalf("expected size_exceeded: %+v", fitted.Reason)
	}
	if got := serverPayload(t, fitted); got > MaxPayloadBytes {
		t.Fatalf("server-shaped envelope = %d bytes, want <= %d", got, MaxPayloadBytes)
	}
	if len(fitted.Items) == 0 || len(fitted.Items) >= len(items) {
		t.Fatalf("items = %d, want a non-empty strict prefix of %d", len(fitted.Items), len(items))
	}
	if fitted.SampledFiles != len(fitted.Items) {
		t.Fatalf("sampled_files = %d, items = %d", fitted.SampledFiles, len(fitted.Items))
	}
	// Retained items form a lexicographic prefix, and totals count only retained items.
	totalAdded, totalRemoved := 0, 0
	for index, item := range fitted.Items {
		if item.Path != items[index].Path {
			t.Fatalf("item %d = %q, want %q", index, item.Path, items[index].Path)
		}
		totalAdded += item.Added
		totalRemoved += item.Removed
	}
	if fitted.TotalAdded != totalAdded || fitted.TotalRemoved != totalRemoved {
		t.Fatalf("totals = %d/%d, want %d/%d", fitted.TotalAdded, fitted.TotalRemoved, totalAdded, totalRemoved)
	}
	// base is retained (a non-empty reason indicates truncation, not a missing baseline).
	if fitted.Base != "git:abc" {
		t.Fatalf("base = %q", fitted.Base)
	}
	// Adding one more item must exceed the limit, proving the trim keeps the largest fitting prefix rather than over-trimming.
	grown := *fitted
	grown.Items = append(append([]v1.FileChange{}, fitted.Items...), items[len(fitted.Items)])
	grown.TotalAdded += items[len(fitted.Items)].Added
	grown.TotalRemoved += items[len(fitted.Items)].Removed
	grown.SampledFiles = len(grown.Items)
	if got := serverPayload(t, &grown); got <= MaxPayloadBytes {
		t.Fatalf("one more item still fits (%d bytes): trimming was unnecessary", got)
	}
	t.Logf("合成贴边：保留 %d/%d 条，整包 %d 字节（上限 %d），再加一条 %d 字节必超限",
		len(fitted.Items), len(items), serverPayload(t, fitted), MaxPayloadBytes, serverPayload(t, &grown))
}

// TestFitFileChangesFitsWithoutTruncation ensures small sets are neither trimmed nor given a spurious reason.
func TestFitFileChangesFitsWithoutTruncation(t *testing.T) {
	items := []v1.FileChange{
		{Path: "a.txt", Added: 2, Removed: 1},
		{Path: "目录/说明.md", Added: 5},
		{Path: "a\"quoted\".txt", Added: 1, Binary: true},
	}
	fitted := fitFileChanges("git:abc", items, false, false)
	if fitted.Truncated || fitted.Reason != "" || len(fitted.Items) != 3 {
		t.Fatalf("small set must be intact: %+v", fitted)
	}
	if fitted.TotalAdded != 8 || fitted.TotalRemoved != 1 || fitted.SampledFiles != 3 {
		t.Fatalf("totals = %d/%d sampled=%d", fitted.TotalAdded, fitted.TotalRemoved, fitted.SampledFiles)
	}
	if got := serverPayload(t, fitted); got > MaxPayloadBytes {
		t.Fatalf("envelope = %d bytes", got)
	}
}

// TestFitFileChangesKeepsTooManyReason verifies the 200-item limit reason takes precedence over size trimming,
// and the envelope still fits the budget when the limit is exceeded.
func TestFitFileChangesKeepsTooManyReason(t *testing.T) {
	items := make([]v1.FileChange, 0, MaxFiles)
	for index := 0; index < MaxFiles; index++ {
		items = append(items, v1.FileChange{Path: "many/f" + itoa(index) + ".txt", Added: 1})
	}
	fitted := fitFileChanges("git:abc", items, true, true)
	if !fitted.Truncated || fitted.Reason != v1.FileChangesTooManyFiles {
		t.Fatalf("reason = %q truncated=%v, want too_many_files", fitted.Reason, fitted.Truncated)
	}
	if got := serverPayload(t, fitted); got > MaxPayloadBytes {
		t.Fatalf("envelope = %d bytes", got)
	}
	if len(fitted.Items) != MaxFiles {
		t.Fatalf("items = %d, want %d (all fit)", len(fitted.Items), MaxFiles)
	}
	// An empty set must also fit the budget and carry no reason.
	empty := fitFileChanges("git:abc", nil, false, false)
	if empty.Truncated || empty.Reason != "" || len(empty.Items) != 0 || empty.SampledFiles != 0 {
		t.Fatalf("empty = %+v", empty)
	}
	if got := serverPayload(t, empty); got > MaxPayloadBytes {
		t.Fatalf("empty envelope = %d bytes", got)
	}
}
