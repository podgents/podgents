package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/podgents/podgents/cli/internal/cli"
)

// Streaming and log-reading command handlers (event watch/list, app/pod/build/run logs).

const (
	eventWatchInitialBackoff = time.Second
	eventWatchMaxBackoff     = 30 * time.Second
)

var (
	errStreamClosed = errors.New("event stream closed")
	streamSleep     = time.Sleep
)

func nextEventWatchBackoff(current time.Duration) time.Duration {
	if current <= 0 {
		return eventWatchInitialBackoff
	}
	if current >= eventWatchMaxBackoff/2 {
		return eventWatchMaxBackoff
	}
	return current * 2
}

func runEventList(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	path := "/api/v1/workspaces/" + url.PathEscape(ws) + "/events"
	cursor, limit, maxItems := int64(inv.flags.Int("after")), inv.flags.Int("limit"), inv.flags.Int("max-items")
	if maxItems <= 0 {
		maxItems = 5000
	}
	items, truncated := make([]json.RawMessage, 0, 64), false
	for {
		query := url.Values{}
		if cursor > 0 {
			query.Set("after_sequence", strconv.FormatInt(cursor, 10))
		}
		if limit > 0 {
			query.Set("limit", strconv.Itoa(limit))
		}
		raw, _, err := inv.call(http.MethodGet, path, query, nil)
		if err != nil {
			return inv.out.Error(err)
		}
		var payload struct {
			Items  []json.RawMessage `json:"items"`
			Cursor struct {
				AfterSequence int64 `json:"after_sequence"`
				HasMore       bool  `json:"has_more"`
			} `json:"cursor"`
		}
		if err := json.Unmarshal(raw, &payload); err != nil {
			return inv.out.Error(&cli.LocalError{Err: err})
		}
		items = append(items, payload.Items...)
		cursor = max(cursor, payload.Cursor.AfterSequence)
		if !inv.flags.Bool("all") || !payload.Cursor.HasMore {
			truncated = payload.Cursor.HasMore
			break
		}
		if len(items) >= maxItems {
			truncated = true
			break
		}
	}
	next := ""
	if truncated {
		next = strconv.FormatInt(cursor, 10)
	}
	return inv.outputList(items, next, truncated, []string{"sequence", "type", "occurred_at"})
}

func runEventWatch(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	after, reconnectMax, idle := int64(inv.flags.Int("after")), max(0, inv.flags.Int("reconnect")), 60*time.Second
	if inv.flags.Changed("timeout") {
		idle = inv.timeout()
	}
	backoff, attempts, emitted := eventWatchInitialBackoff, 0, 0
	for {
		next, frames, connected, err := inv.watchOnce(ws, after, idle)
		emitted += frames
		after = max(after, next)
		if connected {
			backoff = eventWatchInitialBackoff
		}
		if err == nil {
			attempts = 0
			backoff = eventWatchInitialBackoff
			continue
		}
		if errors.Is(err, errStreamClosed) {
			return cli.ExitOK
		}
		var serverErr *cli.ServerError
		if errors.As(err, &serverErr) && serverErr.Status < 500 {
			return inv.streamFail(err, serverErr.Status)
		}
		if attempts >= reconnectMax {
			ue := &cli.UsageError{Code: "cli.stream_interrupted", Reason: "reconnect_exhausted",
				Details: map[string]any{"attempts": attempts, "after_sequence": after}, Message: err.Error()}
			if emitted > 0 {
				return inv.streamFail(ue, 0)
			}
			return inv.out.Error(ue)
		}
		attempts++
		fmt.Fprintf(inv.stderr, "podgents: 事件流中断（%v），%s 后第 %d 次重连\n", err, backoff, attempts)
		streamSleep(backoff)
		backoff = nextEventWatchBackoff(backoff)
	}
}

func (inv *invocation) streamFail(err error, status int) int {
	fmt.Fprintf(inv.stderr, "podgents: %v\n", err)
	if status > 0 {
		return cli.ExitCodeFor(status)
	}
	return cli.ExitLocal
}

// readSSE consumes an SSE response stream and invokes handleFrame for every completed event frame.
func readSSE(body io.Reader, idle time.Duration, cancel context.CancelFunc, handleFrame func(event, id, data string) (bool, error)) error {
	var idleTimer *time.Timer
	if idle > 0 && cancel != nil {
		idleTimer = time.AfterFunc(idle, cancel)
		defer idleTimer.Stop()
	}
	reader, frame, id, data := bufio.NewReaderSize(body, 64<<10), "", "", ""
	for {
		line, readErr := reader.ReadString('\n')
		if idleTimer != nil {
			idleTimer.Reset(idle)
		}
		trimmed := strings.TrimRight(line, "\r\n")
		switch {
		case strings.HasPrefix(trimmed, "event:"):
			frame = strings.TrimSpace(trimmed[6:])
		case strings.HasPrefix(trimmed, "id:"):
			id = strings.TrimSpace(trimmed[3:])
		case strings.HasPrefix(trimmed, "data:"):
			if data != "" {
				data += "\n"
			}
			data += strings.TrimSpace(trimmed[5:])
		case trimmed == "":
			if data != "" {
				stop, err := handleFrame(frame, id, data)
				frame, id, data = "", "", ""
				if stop || err != nil {
					return err
				}
			}
			frame, id, data = "", "", ""
		}
		if readErr != nil {
			return readErr
		}
	}
}

func (inv *invocation) watchOnce(ws string, after int64, idle time.Duration) (int64, int, bool, error) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req := cli.Request{Method: http.MethodGet, Path: "/api/v1/workspaces/" + url.PathEscape(ws) + "/events/stream", Accept: "text/event-stream"}
	if after > 0 {
		req.Query = url.Values{"after_sequence": {strconv.FormatInt(after, 10)}}
	}
	resp, err := inv.client().WithNoTimeout().DoStream(ctx, req)
	if err != nil {
		return after, 0, false, err
	}
	defer func() { _ = resp.Body.Close() }()
	last, frames := after, 0
	err = readSSE(resp.Body, idle, cancel, func(frame, id, data string) (bool, error) {
		var payload any
		if err := json.Unmarshal([]byte(data), &payload); err != nil {
			fmt.Fprintf(inv.stderr, "podgents: 无法解析事件数据: %v\n", err)
			return false, nil
		}
		m, _ := payload.(map[string]any)
		switch frame {
		case "stream.reset":
			reason, _ := m["reason"].(string)
			last = toInt64(m["latest_sequence"])
			inv.emitStream(map[string]any{"type": "reset", "reason": reason, "latest_sequence": last})
			frames++
			return true, nil
		case "heartbeat":
			if inv.out.Format == "json" {
				inv.emitStream(map[string]any{"type": "heartbeat", "latest_sequence": toInt64(m["latest_sequence"])})
				frames++
			}
		default:
			seq, _ := strconv.ParseInt(id, 10, 64)
			last = max(last, seq)
			inv.emitStream(map[string]any{"type": "event", "sequence": seq, "event": payload})
			frames++
		}
		return false, nil
	})
	if err != nil && errors.Is(ctx.Err(), context.Canceled) {
		return last, frames, true, fmt.Errorf("idle timeout after %s", idle)
	}
	return last, frames, true, err
}

func (inv *invocation) emitStream(payload map[string]any) {
	if encoded, err := json.Marshal(payload); err == nil {
		fmt.Fprintln(inv.stdout, string(encoded))
	}
}

func toInt64(value any) int64 {
	switch v := value.(type) {
	case float64:
		return int64(v)
	case int64:
		return v
	case string:
		parsed, _ := strconv.ParseInt(v, 10, 64)
		return parsed
	}
	return 0
}

func (inv *invocation) followLogStream(logPath string, query url.Values) int {
	ctx := context.Background()
	if inv.flags.Changed("timeout") {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, inv.timeout())
		defer cancel()
	}
	resp, err := inv.client().WithNoTimeout().DoStream(ctx, cli.Request{Method: http.MethodGet, Path: logPath, Query: query, Accept: "text/event-stream"})
	if err != nil {
		return inv.out.Error(err)
	}
	defer func() { _ = resp.Body.Close() }()
	exitCode := cli.ExitOK
	emit := func(kind string, payload map[string]any) {
		payload["type"] = kind
		if encoded, err := json.Marshal(payload); err == nil {
			inv.out.Text("%s\n", string(encoded))
		}
	}
	readErr := readSSE(resp.Body, 0, nil, func(event, _, data string) (bool, error) {
		var payload map[string]any
		if err := json.Unmarshal([]byte(data), &payload); err != nil {
			payload = map[string]any{"raw": data}
		}
		switch event {
		case "line", "entry":
			emit(event, payload)
		case "error":
			emit("error", payload)
			fmt.Fprintf(inv.stderr, "podgents: log stream error (reason=%v code=%v)\n", payload["reason"], payload["code"])
			code, _ := payload["code"].(string)
			exitCode = exitCodeForLogStreamError(code)
			return true, nil
		case "eof":
			emit("ended", payload)
			return true, nil
		default:
			emit("event", payload)
		}
		return false, nil
	})
	if readErr != nil {
		if errors.Is(readErr, io.EOF) {
			fmt.Fprintf(inv.stderr, "podgents: log stream closed before eof\n")
		} else if !errors.Is(readErr, context.Canceled) && !errors.Is(readErr, context.DeadlineExceeded) {
			fmt.Fprintf(inv.stderr, "podgents: %v\n", readErr)
		}
		return cli.ExitLocal
	}
	return exitCode
}

func exitCodeForLogStreamError(code string) int {
	switch code {
	case "forbidden", "unauthorized", "session_expired", "app_not_authorized":
		return cli.ExitRejected
	case "not_found":
		return cli.ExitMissing
	case "conflict", "precondition_failed":
		return cli.ExitConflict
	case "internal_error":
		return cli.ExitRemote
	default:
		return cli.ExitLocal
	}
}

func runRunLogs(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	runID, err := inv.arg(0, "run-id")
	if err != nil {
		return inv.out.Error(err)
	}
	q, _ := buildQueryFromSpecs(inv, []fieldSpec{{flag: "after", kind: fkInt, changed: true}, {flag: "tail", kind: fkBoolTrue, def: "1"}, {flag: "limit", kind: fkIntPos}})
	raw, _, err := inv.call(http.MethodGet, "/api/v1/workspaces/"+url.PathEscape(ws)+"/runs/"+url.PathEscape(runID)+"/logs", q, nil)
	if err != nil {
		return inv.out.Error(err)
	}
	if inv.out.Format == "json" {
		inv.out.JSON(raw)
		return cli.ExitOK
	}
	var page struct {
		Items   []json.RawMessage `json:"items"`
		LastID  int64             `json:"last_id"`
		HasMore bool              `json:"has_more"`
	}
	if err := json.Unmarshal(raw, &page); err != nil {
		return inv.out.Error(&cli.LocalError{Err: err})
	}
	inv.printRecords(page.Items, []string{"id", "stream", "content", "created_at"})
	if page.HasMore {
		inv.out.TextLine("... 更多日志：用 --after %d 继续。", page.LastID)
	}
	return cli.ExitOK
}

func runAppBuildLogs(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	appID, err := inv.requireFlag("app", "--app")
	if err != nil {
		return inv.out.Error(err)
	}
	buildID, err := inv.arg(0, "build-id")
	if err != nil {
		return inv.out.Error(err)
	}
	q, _ := buildQueryFromSpecs(inv, []fieldSpec{{flag: "limit", key: "log_limit", kind: fkInt, changed: true}, {flag: "before-seq", key: "log_before_seq", kind: fkInt, changed: true}})
	raw, _, err := inv.call(http.MethodGet, "/api/v1/workspaces/"+url.PathEscape(ws)+"/apps/"+url.PathEscape(appID)+"/builds/"+url.PathEscape(buildID), q, nil)
	if err != nil {
		return inv.out.Error(err)
	}
	var detail struct {
		Logs             []map[string]any `json:"logs"`
		LogsTruncated    bool             `json:"logs_truncated"`
		LogNextBeforeSeq *int64           `json:"log_next_before_seq"`
	}
	if inv.out.Format == "json" {
		inv.out.JSON(raw)
		_ = json.Unmarshal(raw, &detail)
		return inv.out.Truncated(inv.flags.Bool("fail-on-truncated") && detail.LogsTruncated)
	}
	if err := json.Unmarshal(raw, &detail); err != nil {
		return inv.out.Error(&cli.LocalError{Err: err})
	}
	for _, line := range detail.Logs {
		inv.out.TextLine("%v\t%-5v\t%v", line["seq"], line["level"], line["message"])
	}
	if detail.LogsTruncated {
		var next int64
		if detail.LogNextBeforeSeq != nil {
			next = *detail.LogNextBeforeSeq
		}
		inv.out.TextLine("已截断：还有更早的日志，继续用 --before-seq %d。", next)
	}
	return inv.out.Truncated(inv.flags.Bool("fail-on-truncated") && detail.LogsTruncated)
}
