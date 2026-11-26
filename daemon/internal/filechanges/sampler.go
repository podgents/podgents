// Package filechanges samples git working-tree changes at the start and end of an
// attempt on the Daemon side.
//
// Core invariant: pre-existing changes must not be attributed to the Agent. Therefore:
//   - The baseline is HEAD at attempt start, not "end state compared to HEAD";
//   - At start, `git status --porcelain -z -uall` records the per-file dirty/untracked
//     set, and those paths are excluded from the end state (ownership cannot be determined);
//   - Only workspace-relative paths and line counts are reported; file contents are never
//     read, absolute paths are never sent, and ownership is never inferred.
//
// Sampling failures (not a git repo, no commits, git unavailable, timeout) only produce
// a stable reason code and let the run continue: this is advisory metadata and must not
// turn a successful execution into a failure.
package filechanges

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

const (
	// MaxFiles is the per-report file entry limit; exceeding it yields
	// too_many_files + truncated.
	MaxFiles = 200
	// MaxPayloadBytes is the serialized payload size limit; exceeding it yields
	// size_exceeded + truncated.
	MaxPayloadBytes = 64 << 10
	// DefaultTimeout is the timeout for a single git command; a timeout degrades
	// to git_unavailable.
	DefaultTimeout = 3 * time.Second
	// MaxPathLength is the per-path length limit; longer paths are skipped and
	// counted as truncation.
	MaxPathLength = 1024
	// maxUntrackedReadBytes is the maximum number of bytes read when counting
	// lines in an untracked file.
	maxUntrackedReadBytes = 8 << 20
)

// Snapshot is the baseline captured at attempt start. The zero value means
// "not sampled".
type Snapshot struct {
	dir       string
	base      string
	dirty     map[string]bool
	untracked map[string]bool
	reason    string
}

// Begin records the working-tree baseline at attempt start. Any failure only
// sets reason and returns no error: callers (the executor) must not interrupt a
// run because statistics are unavailable.
func Begin(dir string, timeout time.Duration) Snapshot {
	snapshot := Snapshot{dir: dir}
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	if strings.TrimSpace(dir) == "" {
		snapshot.reason = v1.FileChangesNoBase
		return snapshot
	}
	inside, err := runGit(dir, timeout, "rev-parse", "--is-inside-work-tree")
	if err != nil || strings.TrimSpace(inside) != "true" {
		snapshot.reason = v1.FileChangesNotGitWorktree
		return snapshot
	}
	base, err := runGit(dir, timeout, "rev-parse", "HEAD")
	if err != nil || strings.TrimSpace(base) == "" {
		// An empty repository (no commits) cannot provide a baseline; this is
		// distinguished from "not a git repo" so the page can omit it by reason.
		snapshot.reason = v1.FileChangesNoBase
		return snapshot
	}
	snapshot.base = strings.TrimSpace(base)
	status, err := runGit(dir, timeout, "status", "--porcelain", "-z", "--untracked-files=all")
	if err != nil {
		snapshot.reason = v1.FileChangesGitUnavailable
		return snapshot
	}
	// -uall expands untracked directories to individual files; otherwise the
	// start-side `dir/` would not string-match the end-side `dir/a.go`, and
	// pre-existing files would be wrongly reported as newly added.
	snapshot.dirty, snapshot.untracked = parseStatus(status)
	return snapshot
}

// Collect computes change statistics relative to the baseline. A non-empty
// reason returns only the reason without falling back to a full comparison.
func (s Snapshot) Collect() *v1.FileChanges {
	if s.reason != "" {
		return &v1.FileChanges{Reason: s.reason, Items: []v1.FileChange{}}
	}
	if strings.TrimSpace(s.dir) == "" {
		return &v1.FileChanges{Reason: v1.FileChangesNoBase, Items: []v1.FileChange{}}
	}
	result := &v1.FileChanges{Base: s.base, Items: []v1.FileChange{}}

	statusOut, err := runGit(s.dir, DefaultTimeout, "status", "--porcelain", "-z", "--untracked-files=all")
	if err != nil {
		result.Reason = v1.FileChangesGitUnavailable
		return result
	}
	_, endUntracked := parseStatus(statusOut)

	numstatOut, err := runGit(s.dir, DefaultTimeout, "diff", "--numstat", "-z", s.base, "--")
	if err != nil {
		result.Reason = v1.FileChangesGitUnavailable
		return result
	}
	items := make([]v1.FileChange, 0, 16)
	truncated := false
	tooMany := false
	appendItem := func(item v1.FileChange) {
		if len(items) >= MaxFiles {
			truncated, tooMany = true, true
			return
		}
		if !validRelativePath(item.Path) || !validRelativePath(item.FromPath) {
			truncated = true
			return
		}
		items = append(items, item)
	}
	for _, change := range parseNumstat(numstatOut) {
		// Paths already dirty (including untracked) at start are excluded:
		// under-report rather than misattribute ownership.
		if s.changedBefore(change.Path) || s.changedBefore(change.FromPath) {
			continue
		}
		appendItem(change)
	}
	// Untracked files added by the end state: numstat omits them, so line counts
	// and binary detection come from the working tree.
	added := make([]string, 0, len(endUntracked))
	for name := range endUntracked {
		if s.untracked[name] || s.dirty[name] {
			continue
		}
		added = append(added, name)
	}
	sort.Strings(added)
	for _, name := range added {
		item, ok := measureUntracked(s.dir, name)
		if !ok {
			continue
		}
		appendItem(item)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Path < items[j].Path })
	// The budget matches the server's: the server validates the full envelope
	// (`{"file_changes": {...}}`, including base/reason/truncated/totals/item
	// count), not the items array alone. Measuring items only would let a
	// borderline 200 long paths pass the Daemon check but be dropped wholesale
	// by the server, wasting a sample.
	return fitFileChanges(s.base, items, truncated, tooMany)
}

// fitFileChanges trims to the server's budget and returns the final report
// object.
//
// Trimming keeps the lexicographic prefix of paths (deterministic) and retains
// base/reason/truncated/totals/item count: those fields consume bytes too, so
// they must be included in the measurement. Reason precedence is preserved:
// hitting the 200-item limit yields too_many_files, otherwise size_exceeded.
func fitFileChanges(base string, items []v1.FileChange, truncated, tooMany bool) *v1.FileChanges {
	build := func(count int) *v1.FileChanges {
		candidate := &v1.FileChanges{Base: base, Items: items[:count]}
		for _, item := range candidate.Items {
			candidate.TotalAdded += item.Added
			candidate.TotalRemoved += item.Removed
		}
		candidate.SampledFiles = count
		candidate.Truncated = truncated || count < len(items)
		if candidate.Truncated {
			if tooMany {
				candidate.Reason = v1.FileChangesTooManyFiles
			} else {
				candidate.Reason = v1.FileChangesSizeExceeded
			}
		}
		return candidate
	}
	for count := len(items); count >= 0; count-- {
		candidate := build(count)
		// Same envelope shape and serialization as the server.
		encoded, err := json.Marshal(map[string]any{"file_changes": candidate})
		if err != nil {
			continue
		}
		if len(encoded) <= MaxPayloadBytes {
			return candidate
		}
	}
	// An empty-items envelope is far below the limit; reaching here means an
	// extreme serialization failure, so fall back to empty statistics.
	return &v1.FileChanges{
		Base: base, Items: []v1.FileChange{}, Reason: v1.FileChangesSizeExceeded, Truncated: true,
	}
}

func (s Snapshot) changedBefore(name string) bool {
	if strings.TrimSpace(name) == "" {
		return false
	}
	return s.dirty[name] || s.untracked[name]
}

// runGit runs a read-only git command in dir. The command has a timeout so a
// large repository cannot stall the report.
func runGit(dir string, timeout time.Duration, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	command := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	if err := command.Run(); err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return "", ctx.Err()
		}
		return "", err
	}
	return stdout.String(), nil
}

// parseStatus parses `git status --porcelain -z -uall`:
// returns the sets of all changed paths and untracked paths. Rename/copy entries
// are two records in -z mode, and both paths are recorded.
func parseStatus(output string) (map[string]bool, map[string]bool) {
	dirty := map[string]bool{}
	untracked := map[string]bool{}
	records := strings.Split(output, "\x00")
	for index := 0; index < len(records); index++ {
		record := records[index]
		if len(record) < 4 {
			continue
		}
		code := record[:2]
		name := record[3:]
		if code == "??" {
			untracked[name] = true
			continue
		}
		dirty[name] = true
		if code[0] == 'R' || code[0] == 'C' || code[1] == 'R' || code[1] == 'C' {
			// The next record is the original path: both paths count as
			// "already changed at start".
			if index+1 < len(records) && records[index+1] != "" {
				index++
				dirty[records[index]] = true
			}
		}
	}
	return dirty, untracked
}

// parseNumstat parses `git diff --numstat -z <base>`.
// A normal entry is "added\tremoved\tpath"; a rename entry is
// "added\tremoved\t\0old\0new".
func parseNumstat(output string) []v1.FileChange {
	records := strings.Split(output, "\x00")
	items := make([]v1.FileChange, 0, len(records))
	for index := 0; index < len(records); index++ {
		record := strings.TrimSuffix(records[index], "\n")
		if record == "" {
			continue
		}
		parts := strings.SplitN(record, "\t", 3)
		if len(parts) < 3 {
			continue
		}
		added, addedOK := parseCount(parts[0])
		removed, removedOK := parseCount(parts[1])
		if !addedOK || !removedOK {
			continue // "-" means binary: lines are uncountable, so mark binary and report zero lines.
		}
		change := v1.FileChange{Added: added, Removed: removed}
		if parts[2] == "" {
			// Rename: the next two records are the original and new paths.
			if index+2 >= len(records) {
				continue
			}
			change.FromPath = records[index+1]
			change.Path = records[index+2]
			index += 2
		} else {
			change.Path = parts[2]
		}
		items = append(items, change)
	}
	// Binary files appear in numstat as "-\t-\tpath": add a separate binary
	// record with zero line counts.
	for index := 0; index < len(records); index++ {
		record := strings.TrimSuffix(records[index], "\n")
		parts := strings.SplitN(record, "\t", 3)
		if len(parts) < 3 || (parts[0] != "-" && parts[1] != "-") {
			continue
		}
		change := v1.FileChange{Binary: true}
		if parts[2] == "" {
			// Renamed binary: "-\t-\t\0old\0new". The normal branch skips it
			// because lines are uncountable; it must be added here too, or
			// renamed binary files would be missing entirely.
			if index+2 >= len(records) {
				continue
			}
			change.FromPath = records[index+1]
			change.Path = records[index+2]
			index += 2
		} else {
			change.Path = parts[2]
		}
		items = append(items, change)
	}
	return items
}

func parseCount(value string) (int, bool) {
	if value == "-" {
		return 0, false
	}
	number := 0
	for _, char := range value {
		if char < '0' || char > '9' {
			return 0, false
		}
		number = number*10 + int(char-'0')
	}
	return number, true
}

// measureUntracked counts lines in an untracked file; binary files are only
// flagged and not counted.
func measureUntracked(dir, name string) (v1.FileChange, bool) {
	if !validRelativePath(name) {
		return v1.FileChange{}, false
	}
	full := filepath.Join(dir, filepath.FromSlash(name))
	info, err := os.Stat(full)
	if err != nil || info.IsDir() {
		return v1.FileChange{}, false
	}
	handle, err := os.Open(full)
	if err != nil {
		return v1.FileChange{}, false
	}
	defer func() { _ = handle.Close() }()
	content := make([]byte, 0, 4096)
	buffer := make([]byte, 32<<10)
	read := 0
	for read < maxUntrackedReadBytes {
		count, err := handle.Read(buffer)
		if count > 0 {
			chunk := buffer[:count]
			if bytes.IndexByte(chunk, 0) >= 0 {
				return v1.FileChange{Path: name, Untracked: true, Binary: true}, true
			}
			content = append(content, chunk...)
			read += count
		}
		if err != nil {
			break
		}
	}
	added := bytes.Count(content, []byte("\n"))
	if len(content) > 0 && !bytes.HasSuffix(content, []byte("\n")) {
		added++
	}
	return v1.FileChange{Path: name, Added: added, Untracked: true}, true
}

// validRelativePath accepts only workspace-relative paths: it rejects absolute
// paths, parent traversal, control characters and overly long paths.
func validRelativePath(name string) bool {
	if name == "" {
		return true // An empty value means "field absent"; callers decide whether that is allowed.
	}
	if len(name) > MaxPathLength || strings.HasPrefix(name, "/") || strings.Contains(name, "\\") {
		return false
	}
	if path.Clean(name) != name || strings.HasPrefix(name, "..") {
		return false
	}
	for _, char := range name {
		if char < 0x20 || char == 0x7f || char == utf8.RuneError {
			return false
		}
	}
	return true
}
