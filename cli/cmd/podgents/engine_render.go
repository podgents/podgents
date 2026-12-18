package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/podgents/podgents/cli/internal/cli"
)

// Buffered JSON/table record rendering and cursor-paginated list execution.

func (inv *invocation) outputRecord(raw json.RawMessage) int {
	if len(raw) == 0 {
		if inv.out.Format == "json" {
			inv.out.JSON(map[string]any{"ok": true})
		} else {
			inv.out.TextLine("已完成。")
		}
		return cli.ExitOK
	}
	if inv.out.Format == "json" {
		inv.out.JSON(raw)
		return cli.ExitOK
	}
	var record map[string]any
	if err := json.Unmarshal(raw, &record); err != nil {
		inv.out.TextLine("%s", string(raw))
		return cli.ExitOK
	}
	keys := make([]string, 0, len(record))
	for key, value := range record {
		if value != nil {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	for _, key := range keys {
		inv.out.TextLine("%-24s %s", key+":", renderValue(record[key]))
	}
	return cli.ExitOK
}

// printRecords formats raw JSON objects into a tab-separated table using a single write buffer.
func (inv *invocation) printRecords(items []json.RawMessage, columns []string) {
	if len(items) == 0 {
		inv.out.TextLine("没有记录。")
		return
	}
	var buf bytes.Buffer
	buf.Grow(len(items) * 96)
	for i, col := range columns {
		if i > 0 {
			buf.WriteByte('\t')
		}
		buf.WriteString(col)
	}
	buf.WriteByte('\n')
	record := make(map[string]json.RawMessage, len(columns)+4)
	var scratch [64]byte
	for _, item := range items {
		clear(record)
		if err := json.Unmarshal(item, &record); err != nil {
			buf.Write(item)
			buf.WriteByte('\n')
			continue
		}
		for i, col := range columns {
			if i > 0 {
				buf.WriteByte('\t')
			}
			writeRawCell(&buf, record[col], scratch[:0])
		}
		buf.WriteByte('\n')
	}
	_, _ = inv.out.Out.Write(buf.Bytes())
}

func writeRawCell(buf *bytes.Buffer, raw json.RawMessage, scratch []byte) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		buf.WriteByte('-')
		return
	}
	switch raw[0] {
	case '"':
		if len(raw) == 2 {
			buf.WriteByte('-')
			return
		}
		if inner := raw[1 : len(raw)-1]; bytes.IndexByte(inner, '\\') < 0 {
			buf.Write(inner)
			return
		}
		var s string
		if json.Unmarshal(raw, &s) == nil && s != "" {
			buf.WriteString(s)
		} else {
			buf.WriteByte('-')
		}
	case 't', 'f':
		buf.Write(raw)
	case '-', '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
		if f, err := strconv.ParseFloat(string(raw), 64); err == nil {
			if f == float64(int64(f)) {
				buf.Write(strconv.AppendInt(scratch, int64(f), 10))
			} else {
				buf.Write(strconv.AppendFloat(scratch, f, 'f', -1, 64))
			}
			return
		}
		buf.Write(raw)
	default:
		var v any
		if json.Unmarshal(raw, &v) == nil {
			buf.WriteString(renderValue(v))
		} else {
			buf.WriteByte('-')
		}
	}
}

func renderValue(value any) string {
	switch typed := value.(type) {
	case nil:
		return "-"
	case string:
		if typed == "" {
			return "-"
		}
		return typed
	case bool:
		return strconv.FormatBool(typed)
	case float64:
		if typed == float64(int64(typed)) {
			return strconv.FormatInt(int64(typed), 10)
		}
		return strconv.FormatFloat(typed, 'f', -1, 64)
	case []any:
		if len(typed) == 0 {
			return "-"
		}
		parts := make([]string, 0, len(typed))
		for _, item := range typed {
			if scalar, ok := item.(string); ok {
				parts = append(parts, scalar)
			} else {
				parts = append(parts, compactJSON(item))
			}
		}
		return strings.Join(parts, ",")
	default:
		return compactJSON(typed)
	}
}

func compactJSON(value any) string {
	encoded, err := json.Marshal(value)
	if err != nil {
		return "-"
	}
	if len(encoded) > 120 {
		return string(encoded[:117]) + "..."
	}
	return string(encoded)
}

func (inv *invocation) outputList(items []json.RawMessage, next string, truncated bool, columns []string) int {
	if inv.out.Format == "json" {
		inv.out.List(items, next, truncated)
		return inv.out.Truncated(truncated && inv.flags.Bool("fail-on-truncated"))
	}
	inv.printRecords(items, columns)
	if truncated {
		if next != "" {
			inv.out.TextLine("已截断：还有更多结果，用 --cursor %s 或 --all 继续。", next)
		} else {
			inv.out.TextLine("已截断：还有更多结果。")
		}
	}
	return inv.out.Truncated(truncated && inv.flags.Bool("fail-on-truncated"))
}

type listSpec struct {
	path        string
	envelope    bool
	columns     []string
	localFilter func(item json.RawMessage) bool
}

func (inv *invocation) fetchList(spec listSpec, query url.Values) ([]json.RawMessage, string, bool, error) {
	raw, response, err := inv.call(http.MethodGet, spec.path, query, nil)
	if err != nil {
		return nil, "", false, err
	}
	hasMore := strings.EqualFold(strings.TrimSpace(response.Header.Get("X-PodGents-Has-More")), "true")
	if spec.envelope {
		var payload struct {
			Items      []json.RawMessage `json:"items"`
			NextCursor string            `json:"next_cursor"`
			HasMore    *bool             `json:"has_more"`
		}
		if err := json.Unmarshal(raw, &payload); err != nil {
			return nil, "", false, &cli.LocalError{Err: err}
		}
		if payload.HasMore != nil {
			hasMore = *payload.HasMore
		}
		return payload.Items, payload.NextCursor, hasMore, nil
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, "", false, &cli.LocalError{Err: err}
	}
	return items, response.Header.Get("X-PodGents-Next-Cursor"), hasMore, nil
}

func (inv *invocation) runList(spec listSpec, base url.Values) int {
	all, limit, maxItems := inv.flags.Bool("all"), inv.flags.Int("limit"), inv.flags.Int("max-items")
	if maxItems <= 0 {
		maxItems = 5000
	}
	if limit == 0 && all {
		limit = 200
	}
	cursor := strings.TrimSpace(inv.flags.String("cursor"))
	items, truncated := make([]json.RawMessage, 0, 16), false
	for {
		query := make(url.Values, len(base)+2)
		for k, v := range base {
			query[k] = v
		}
		if limit > 0 {
			query.Set("limit", strconv.Itoa(limit))
		}
		if cursor != "" {
			query.Set("cursor", cursor)
		}
		page, next, hasMore, err := inv.fetchList(spec, query)
		if err != nil {
			return inv.out.Error(err)
		}
		items = append(items, page...)
		if !all {
			cursor, truncated = next, hasMore
			break
		}
		if next == "" {
			cursor, truncated = "", false
			break
		}
		if len(items) >= maxItems {
			cursor, truncated = next, true
			break
		}
		cursor = next
	}
	if spec.localFilter != nil {
		filtered := items[:0]
		for _, item := range items {
			if spec.localFilter(item) {
				filtered = append(filtered, item)
			}
		}
		items = filtered
	}
	return inv.outputList(items, cursor, truncated, spec.columns)
}

func runSingleShotList(inv *invocation, path string, query url.Values, spec *endpointSpec) int {
	raw, _, err := inv.call(http.MethodGet, path, query, nil)
	if err != nil {
		return inv.out.Error(err)
	}
	var items []json.RawMessage
	if spec.envelope {
		var env struct {
			Items []json.RawMessage `json:"items"`
		}
		if err := json.Unmarshal(raw, &env); err != nil {
			return inv.out.Error(&cli.LocalError{Err: err})
		}
		items = env.Items
		if items == nil {
			items = []json.RawMessage{}
		}
	} else if err := json.Unmarshal(raw, &items); err != nil {
		if spec.listArrayFallback {
			return inv.outputRecord(raw)
		}
		return inv.out.Error(&cli.LocalError{Err: err})
	}
	return inv.outputList(items, "", false, spec.listCols)
}
