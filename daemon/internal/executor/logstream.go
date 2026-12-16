package executor

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/daemon/internal/toolchain"
)

// Runtime log stream.
//
// The executor transcribes tool events into readable text (assistant output, tool calls and results, errors)
// and uploads them in batched chunks. Logging is best-effort: an upload failure only records a local warning
// and never affects the run itself; the server is idempotent on (attempt, index), so retries do not
// produce duplicate lines.

const (
	// logFlushInterval is the log upload cadence: real-time enough to feel "live", without one request per line.
	logFlushInterval = 600 * time.Millisecond
	// logChunkBytes is the per-chunk byte limit; larger content is split by line/byte.
	logChunkBytes = 4000
	// planLogMaxBytes caps serialized plan markers below logChunkBytes so a plan snapshot never splits across chunks.
	planLogMaxBytes = 3800
	planLogPrefix   = "!plan:"
	// logMaxChunksPerAttempt is the hard per-attempt chunk cap (roughly several MB of text), only to stop
	// runaway output; normal runs never reach it, and hitting it emits a single truncation notice.
	logMaxChunksPerAttempt = 20000
	// logBatchChunks is the number of chunks carried by one upload request.
	logBatchChunks = 100
	// logRetainBytes caps the chunks retained while the control plane is unreachable: beyond it the oldest
	// chunks are dropped, so a long network outage cannot exhaust daemon memory.
	logRetainBytes = 512 * 1024
	// logWarnInterval throttles the "log upload failed" warning; one incident needs only one clue.
	logWarnInterval = 30 * time.Second
)

// runLogger accumulates log chunks for one attempt and uploads them in batches.
type runLogger struct {
	client         ControlPlane
	logger         *slog.Logger
	runID          string
	attemptID      string
	daemonInstance string
	index          int64
	pending        []v1.RunLogAppendChunk
	bytes          int
	sent           int64
	truncated      bool
	lastFlush      time.Time
	lastWarn       time.Time
	dropped        int
}

func newRunLogger(client ControlPlane, logger *slog.Logger, lease *v1.RunLease, daemonInstance string) *runLogger {
	if logger == nil {
		logger = slog.Default()
	}
	return &runLogger{
		client: client, logger: logger, runID: lease.RunID, attemptID: lease.AttemptID,
		daemonInstance: daemonInstance, lastFlush: time.Now(),
	}
}

// Add appends one log entry and splits it into chunks by the limit.
func (l *runLogger) Add(stream, content string) {
	// Plan markers have each string field redacted before JSON marshaling; redacting the raw JSON
	// string again could match a trailing keyword like "token:" across JSON quotes and break syntax.
	if !(stream == v1.RunLogStreamSystem && strings.HasPrefix(strings.TrimSpace(content), planLogPrefix)) {
		content = redactSecrets(content)
	}
	content = strings.TrimRight(content, "\n")
	if strings.TrimSpace(content) == "" || l.truncated {
		return
	}
	for _, piece := range splitLogContent(content, logChunkBytes) {
		if l.index >= logMaxChunksPerAttempt {
			l.truncated = true
			l.appendSystem("…（日志过长，后续输出已省略）")
			return
		}
		l.index++
		l.pending = append(l.pending, v1.RunLogAppendChunk{Index: l.index, Stream: stream, Content: piece})
		l.bytes += len(piece)
	}
}

func (l *runLogger) appendSystem(content string) {
	if l.index >= logMaxChunksPerAttempt+1 {
		return
	}
	content = redactSecrets(content)
	l.index++
	l.pending = append(l.pending, v1.RunLogAppendChunk{Index: l.index, Stream: v1.RunLogStreamSystem, Content: content})
}

// Flush uploads the currently accumulated chunks. Failures lose nothing: unsent chunks stay local
// and are resent on the next tick.
//
// The server is idempotent on (attempt, chunk_index), so resends do not duplicate lines. A control-plane
// restart or release returns 502 for tens of seconds; those logs are now delayed rather than dropped,
// so the UI no longer shows a gap that makes the executor look idle.
func (l *runLogger) Flush(ctx context.Context) {
	if len(l.pending) == 0 {
		l.lastFlush = time.Now()
		return
	}
	batch := l.pending
	l.pending = nil
	l.bytes = 0
	l.lastFlush = time.Now()
	for start := 0; start < len(batch); start += logBatchChunks {
		end := start + logBatchChunks
		if end > len(batch) {
			end = len(batch)
		}
		if err := l.client.AppendRunLogs(ctx, l.runID, v1.RunLogAppendRequest{
			AttemptID: l.attemptID, DaemonInstance: l.daemonInstance, Chunks: batch[start:end],
		}); err != nil {
			l.retain(batch[start:])
			l.warn(ctx, err)
			return
		}
		l.sent += int64(end - start)
	}
}

// retain puts unsent chunks back at the front of the pending queue and enforces the memory cap:
// beyond the cap the oldest chunks are dropped (their UI positions are already past).
func (l *runLogger) retain(chunks []v1.RunLogAppendChunk) {
	if len(chunks) == 0 {
		return
	}
	merged := make([]v1.RunLogAppendChunk, 0, len(chunks)+len(l.pending))
	merged = append(merged, chunks...)
	merged = append(merged, l.pending...)
	// Walk backwards from the newest so the retained chunks are always the ones closest to now.
	total := 0
	cut := len(merged)
	for index := len(merged) - 1; index >= 0; index-- {
		total += len(merged[index].Content)
		if total > logRetainBytes {
			cut = index + 1
			break
		}
		cut = index
	}
	l.dropped += cut
	l.pending = merged[cut:]
	l.bytes = 0
	for _, chunk := range l.pending {
		l.bytes += len(chunk.Content)
	}
}

// warn writes one throttled local warning: log upload failures must not spam or affect run finalization.
func (l *runLogger) warn(_ context.Context, err error) {
	if time.Since(l.lastWarn) < logWarnInterval {
		return
	}
	l.lastWarn = time.Now()
	l.logger.Warn("run_logs_upload_failed", "run_id", l.runID,
		"pending_chunks", len(l.pending), "dropped_chunks", l.dropped, "error", err.Error())
}

// Due reports that a tick has elapsed since the last upload, or that enough chunks are backed up to send early.
func (l *runLogger) Due(now time.Time) bool {
	return len(l.pending) >= 40 || now.Sub(l.lastFlush) >= logFlushInterval
}

// splitLogContent splits by byte limit, preferring newline boundaries, and never cuts a multi-byte character.
func splitLogContent(content string, limit int) []string {
	if len(content) <= limit {
		return []string{content}
	}
	out := make([]string, 0, len(content)/limit+1)
	rest := content
	for len(rest) > limit {
		cut := limit
		for cut > 0 && (rest[cut]&0xC0) == 0x80 {
			cut--
		}
		if newline := strings.LastIndexByte(rest[:cut], '\n'); newline > 0 {
			cut = newline + 1
		}
		out = append(out, rest[:cut])
		rest = rest[cut:]
	}
	if strings.TrimSpace(rest) != "" {
		out = append(out, rest)
	}
	return out
}

// logEntryFor transcribes an execution event into a log line. An empty result means the event is not logged.
//
// Transcription matches what the user sees as "what the run is doing": what the assistant said, which tool
// it called, what the result was, and what went wrong. Hidden reasoning (thinking) is not logged.
func logEntryFor(event Event) (stream, content string) {
	switch event.Kind {
	case toolchain.EventNotice:
		return v1.RunLogStreamSystem, "! " + strings.TrimSpace(event.Text)
	case toolchain.EventToolIdle:
		limit := strings.TrimSpace(event.Text)
		if limit == "" {
			return v1.RunLogStreamSystem, "!tool_idle"
		}
		return v1.RunLogStreamSystem, "!tool_idle:" + limit
	case toolchain.EventPlanUpdated:
		if encoded := encodePlanLog(event.Plan); encoded != "" {
			return v1.RunLogStreamSystem, encoded
		}
		return "", ""
	case toolchain.EventAssistantMessage:
		return v1.RunLogStreamAssistant, event.Text
	case toolchain.EventToolStarted:
		line := "→ " + toolName(event)
		if summary := strings.TrimSpace(event.Text); summary != "" {
			line += ": " + summary
		}
		return v1.RunLogStreamTool, line
	case toolchain.EventToolFinished:
		line := "← " + toolName(event)
		if event.Status != "" {
			line += "（" + event.Status + "）"
		}
		if result := strings.TrimSpace(event.ResultText); result != "" {
			line += "\n" + indentLog(result)
		}
		return v1.RunLogStreamTool, line
	case toolchain.EventError:
		return v1.RunLogStreamSystem, "! " + strings.TrimSpace(event.Error)
	default:
		return "", ""
	}
}

func toolName(event Event) string {
	if strings.TrimSpace(event.ToolName) != "" {
		return event.ToolName
	}
	return "tool"
}

// encodePlanLog redacts plan fields before serializing a compact single-line !plan: marker
// so secret redaction never corrupts JSON syntax and the payload fits within one log chunk.
func encodePlanLog(plan *toolchain.Plan) string {
	if plan == nil || len(plan.Steps) == 0 {
		return ""
	}
	sanitized := toolchain.Plan{
		Explanation: strings.TrimSpace(redactSecrets(plan.Explanation)),
		Steps:       make([]toolchain.PlanStep, 0, len(plan.Steps)),
	}
	for _, step := range plan.Steps {
		title := strings.TrimSpace(redactSecrets(step.Title))
		if title == "" {
			continue
		}
		activeForm := strings.TrimSpace(redactSecrets(step.ActiveForm))
		if activeForm == title {
			activeForm = ""
		}
		sanitized.Steps = append(sanitized.Steps, toolchain.PlanStep{
			Title:      title,
			Status:     step.Status,
			ActiveForm: activeForm,
		})
	}
	if len(sanitized.Steps) == 0 {
		return ""
	}
	marshal := func(p toolchain.Plan) (string, bool) {
		data, err := json.Marshal(p)
		if err != nil {
			return "", false
		}
		out := planLogPrefix + string(data)
		return out, len(out) <= planLogMaxBytes
	}
	if encoded, ok := marshal(sanitized); ok {
		return encoded
	}
	// Drop explanation first, then shorten step text, then trim tail entries to guarantee one chunk.
	sanitized.Explanation = ""
	if encoded, ok := marshal(sanitized); ok {
		return encoded
	}
	for i := range sanitized.Steps {
		sanitized.Steps[i].Title = trim(sanitized.Steps[i].Title, 120)
		sanitized.Steps[i].ActiveForm = ""
	}
	if encoded, ok := marshal(sanitized); ok {
		return encoded
	}
	for len(sanitized.Steps) > 1 {
		sanitized.Steps = sanitized.Steps[:len(sanitized.Steps)-1]
		if encoded, ok := marshal(sanitized); ok {
			return encoded
		}
	}
	return ""
}

// indentLog sets tool results apart from the call line in the log for easier scanning.
func indentLog(text string) string {
	lines := strings.Split(text, "\n")
	for index, line := range lines {
		lines[index] = "  " + line
	}
	return strings.Join(lines, "\n")
}
