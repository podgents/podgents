// Package botwatcher executes zero-token local file and command change probes for Bot watchers,
// computing SHA-256 digests and bounded UTF-8 diffs without invoking an LLM runtime.
package botwatcher

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	DefaultMaxBytes       = 512 * 1024
	DefaultSnapshotMax    = 64 * 1024
	DefaultDiffMax        = 4096
	DefaultTimeout        = 30 * time.Second
	MaxTimeout            = 60 * time.Second
	maxErrorRunes         = 400
	maxStderrSnippetBytes = 512
	maxLCSLines           = 256
)

// Task specifies a single local file or command watcher probe claimed from the control plane.
type Task struct {
	Kind           string
	Target         string
	CWD            string
	LastDigest     string
	LastSnapshot   string
	MaxBytes       int
	TimeoutSeconds int
}

// Result is the bounded SHA-256 digest, snapshot, and compact diff reported back to the control plane.
type Result struct {
	Digest   string
	Snapshot string
	Diff     string
	Bytes    int
	Error    string
}

// Run dispatches a file or command probe and computes a compact diff when the digest changed.
func Run(ctx context.Context, task Task) Result {
	maxBytes := task.MaxBytes
	if maxBytes <= 0 || maxBytes > DefaultMaxBytes {
		maxBytes = DefaultMaxBytes
	}
	var raw []byte
	var errMsg string
	switch strings.ToLower(strings.TrimSpace(task.Kind)) {
	case "file":
		raw, errMsg = probeFile(task.Target, maxBytes)
	case "command":
		timeout := DefaultTimeout
		if task.TimeoutSeconds > 0 {
			timeout = time.Duration(task.TimeoutSeconds) * time.Second
			if timeout > MaxTimeout {
				timeout = MaxTimeout
			}
		}
		raw, errMsg = probeCommand(ctx, task.Target, task.CWD, timeout, maxBytes)
	default:
		return Result{Error: "unsupported_watcher_kind"}
	}
	if errMsg != "" {
		return Result{Error: truncateRunes(errMsg, maxErrorRunes)}
	}

	sum := sha256.Sum256(raw)
	digest := hex.EncodeToString(sum[:])
	snapshot := sanitizeUTF8(raw, DefaultSnapshotMax)

	var diff string
	if task.LastDigest != "" && task.LastDigest != digest {
		diff = ComputeCompactDiff(task.LastSnapshot, sanitizeUTF8(raw, 8192), DefaultDiffMax)
	}
	return Result{
		Digest:   digest,
		Snapshot: snapshot,
		Diff:     diff,
		Bytes:    len(raw),
	}
}

func probeFile(path string, maxBytes int) ([]byte, string) {
	clean := strings.TrimSpace(path)
	if clean == "" || strings.ContainsRune(clean, '\x00') {
		return nil, "invalid_file_path"
	}
	preInfo, err := os.Stat(clean)
	if err != nil {
		return nil, classifyFileOpenError(err)
	}
	if preInfo.IsDir() {
		return nil, "path_is_directory"
	}
	if !preInfo.Mode().IsRegular() {
		return nil, "path_not_regular_file"
	}
	f, err := openFileNonBlocking(clean)
	if err != nil {
		return nil, classifyFileOpenError(err)
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return nil, "file_stat_failed"
	}
	if info.IsDir() {
		return nil, "path_is_directory"
	}
	if !info.Mode().IsRegular() {
		return nil, "path_not_regular_file"
	}
	if info.Size() > int64(maxBytes) {
		return nil, "file_too_large"
	}
	data, err := io.ReadAll(io.LimitReader(f, int64(maxBytes)+1))
	if err != nil {
		return nil, "file_read_failed"
	}
	if len(data) > maxBytes {
		return nil, "file_too_large"
	}
	return data, ""
}

func classifyFileOpenError(err error) string {
	if errors.Is(err, os.ErrNotExist) {
		return "file_not_found"
	}
	if errors.Is(err, os.ErrPermission) {
		return "file_permission_denied"
	}
	return "file_open_failed: " + err.Error()
}

type boundedBuffer struct {
	limit    int
	buf      bytes.Buffer
	exceeded bool
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	if b.exceeded {
		return len(p), nil
	}
	remain := b.limit - b.buf.Len()
	if len(p) > remain {
		if remain > 0 {
			_, _ = b.buf.Write(p[:remain])
		}
		b.exceeded = true
		return len(p), nil
	}
	return b.buf.Write(p)
}

func probeCommand(ctx context.Context, command, cwd string, timeout time.Duration, maxBytes int) ([]byte, string) {
	cmdText := strings.TrimSpace(command)
	if cmdText == "" || strings.ContainsRune(cmdText, '\x00') {
		return nil, "invalid_command"
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := buildShellCommand(runCtx, cmdText)
	if trimmedCWD := strings.TrimSpace(cwd); trimmedCWD != "" {
		cmd.Dir = trimmedCWD
	}

	stdout := &boundedBuffer{limit: maxBytes}
	stderr := &boundedBuffer{limit: maxStderrSnippetBytes}
	cmd.Stdout = stdout
	cmd.Stderr = stderr

	err := cmd.Run()
	if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
		return nil, "command_timeout"
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		return nil, "command_cancelled"
	}
	if err != nil {
		detail := strings.TrimSpace(sanitizeUTF8(stderr.buf.Bytes(), maxStderrSnippetBytes))
		if detail != "" {
			return nil, fmt.Sprintf("command_failed: %s (%s)", err.Error(), detail)
		}
		return nil, "command_failed: " + err.Error()
	}
	if stdout.exceeded {
		return nil, "command_output_too_large"
	}
	return stdout.buf.Bytes(), ""
}

// ComputeCompactDiff builds a bounded line-level diff between prev and next snapshots.
func ComputeCompactDiff(prev, next string, maxBytes int) string {
	if maxBytes <= 0 {
		maxBytes = DefaultDiffMax
	}
	normPrev := strings.ReplaceAll(prev, "\r\n", "\n")
	normNext := strings.ReplaceAll(next, "\r\n", "\n")
	if normPrev == normNext {
		return ""
	}
	a := splitLines(normPrev)
	b := splitLines(normNext)

	prefix := 0
	for prefix < len(a) && prefix < len(b) && a[prefix] == b[prefix] {
		prefix++
	}
	aEnd := len(a)
	bEnd := len(b)
	for aEnd > prefix && bEnd > prefix && a[aEnd-1] == b[bEnd-1] {
		aEnd--
		bEnd--
	}
	aMid := a[prefix:aEnd]
	bMid := b[prefix:bEnd]

	var out strings.Builder
	fmt.Fprintf(&out, "@@ -%d,%d +%d,%d @@\n", prefix+1, len(aMid), prefix+1, len(bMid))
	if len(aMid) <= maxLCSLines && len(bMid) <= maxLCSLines {
		writeLCSDiff(&out, aMid, bMid, maxBytes)
	} else {
		for _, line := range aMid {
			out.WriteString("- ")
			out.WriteString(line)
			out.WriteByte('\n')
			if out.Len() > maxBytes {
				break
			}
		}
		for _, line := range bMid {
			if out.Len() > maxBytes {
				break
			}
			out.WriteString("+ ")
			out.WriteString(line)
			out.WriteByte('\n')
		}
	}
	return truncateUTF8Bytes(strings.TrimRight(out.String(), "\n"), maxBytes)
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	s = strings.TrimSuffix(s, "\n")
	if s == "" {
		return []string{""}
	}
	return strings.Split(s, "\n")
}

func writeLCSDiff(out *strings.Builder, a, b []string, maxBytes int) {
	m, n := len(a), len(b)
	dp := make([][]int, m+1)
	for i := range dp {
		dp[i] = make([]int, n+1)
	}
	for i := m - 1; i >= 0; i-- {
		for j := n - 1; j >= 0; j-- {
			if a[i] == b[j] {
				dp[i][j] = dp[i+1][j+1] + 1
			} else if dp[i+1][j] >= dp[i][j+1] {
				dp[i][j] = dp[i+1][j]
			} else {
				dp[i][j] = dp[i][j+1]
			}
		}
	}
	i, j := 0, 0
	for i < m || j < n {
		if out.Len() > maxBytes {
			return
		}
		if i < m && j < n && a[i] == b[j] {
			i++
			j++
			continue
		}
		if i < m && (j == n || dp[i+1][j] >= dp[i][j+1]) {
			out.WriteString("- ")
			out.WriteString(a[i])
			out.WriteByte('\n')
			i++
		} else {
			out.WriteString("+ ")
			out.WriteString(b[j])
			out.WriteByte('\n')
			j++
		}
	}
}

func sanitizeUTF8(raw []byte, maxBytes int) string {
	text := string(raw)
	if !utf8.ValidString(text) {
		text = strings.ToValidUTF8(text, "\uFFFD")
	}
	text = strings.ReplaceAll(text, "\x00", "")
	return truncateUTF8Bytes(text, maxBytes)
}

func truncateUTF8Bytes(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	const suffix = "\n...(truncated)"
	limit := maxBytes - len(suffix)
	if limit <= 0 {
		limit = maxBytes
		for limit > 0 && !utf8.RuneStart(s[limit]) {
			limit--
		}
		return s[:limit]
	}
	for limit > 0 && !utf8.RuneStart(s[limit]) {
		limit--
	}
	return s[:limit] + suffix
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	limit := maxRunes - 1
	count := 0
	for idx := range s {
		if count == limit {
			return s[:idx] + "…"
		}
		count++
	}
	return s
}
