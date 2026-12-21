package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/podgents/podgents/cli/internal/cli"
)

// Collaboration message, round, participant, and file transfer command handlers.

func parseTypedID(raw, defaultKind string) (string, string) {
	if kind, id, ok := strings.Cut(strings.TrimSpace(raw), ":"); ok {
		return kind, id
	}
	return defaultKind, strings.TrimSpace(raw)
}

func (inv *invocation) participants(flagName string) []map[string]any {
	values := inv.flags.Strings(flagName)
	out := make([]map[string]any, len(values))
	for i, v := range values {
		k, id := parseTypedID(v, "user")
		out[i] = map[string]any{"kind": k, "id": id}
	}
	return out
}

func (inv *invocation) participant(flagName, defaultKind string) map[string]any {
	if value := strings.TrimSpace(inv.flags.String(flagName)); value != "" {
		k, id := parseTypedID(value, defaultKind)
		return map[string]any{"kind": k, "id": id}
	}
	return nil
}

func (inv *invocation) mentions(flagName string) []string {
	values := inv.flags.Strings(flagName)
	out := make([]string, len(values))
	for i, v := range values {
		_, out[i] = parseTypedID(v, "")
	}
	return out
}

func (inv *invocation) runMessagePages(path string, base url.Values, after int64) int {
	limit := inv.flags.Int("limit")
	items, truncated := make([]json.RawMessage, 0, 16), false
	for {
		q := make(url.Values, len(base)+2)
		for k, v := range base {
			q[k] = v
		}
		if after > 0 {
			q.Set("after_sequence", strconv.FormatInt(after, 10))
		}
		if limit > 0 {
			q.Set("limit", strconv.Itoa(limit))
		}
		raw, _, err := inv.call(http.MethodGet, path, q, nil)
		if err != nil {
			return inv.out.Error(err)
		}
		var payload struct {
			Items   []json.RawMessage `json:"items"`
			HasMore bool              `json:"has_more"`
		}
		if err := json.Unmarshal(raw, &payload); err != nil {
			return inv.out.Error(&cli.LocalError{Err: err})
		}
		for _, item := range payload.Items {
			var rec struct {
				Sequence int64 `json:"sequence"`
			}
			if json.Unmarshal(item, &rec) == nil && rec.Sequence > after {
				after = rec.Sequence
			}
		}
		items = append(items, payload.Items...)
		if !inv.flags.Bool("all") || !payload.HasMore {
			truncated = payload.HasMore
			break
		}
	}
	next := ""
	if truncated {
		next = strconv.FormatInt(after, 10)
	}
	return inv.outputList(items, next, truncated, []string{"sequence", "author_kind", "author_id", "state", "body_format", "created_at"})
}

func runMessageList(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	topicID, err := inv.arg(0, "topic-id")
	if err != nil {
		return inv.out.Error(err)
	}
	base, after := url.Values{}, int64(0)
	if inv.flags.Changed("after-sequence") {
		after = int64(inv.flags.Int("after-sequence"))
	}
	if inv.flags.Changed("to-sequence") {
		toSeq := int64(inv.flags.Int("to-sequence"))
		if toSeq < 0 {
			return inv.out.Error(usageErr("invalid_value", map[string]any{"flag": "--to-sequence"}))
		}
		if toSeq > 0 {
			base.Set("to_sequence", strconv.FormatInt(toSeq, 10))
		}
	}
	if q := strings.TrimSpace(inv.flags.String("query")); q != "" {
		base.Set("query", q)
	}
	if inv.flags.Changed("latest") {
		latest := inv.flags.Int("latest")
		if latest <= 0 {
			return inv.out.Error(usageErr("invalid_value", map[string]any{"flag": "--latest"}))
		}
		topicRaw, _, err := inv.call(http.MethodGet, "/api/v1/workspaces/"+url.PathEscape(ws)+"/topics/"+url.PathEscape(topicID), nil, nil)
		if err != nil {
			return inv.out.Error(err)
		}
		var topic struct {
			Watermark int64 `json:"watermark"`
		}
		if err := json.Unmarshal(topicRaw, &topic); err != nil {
			return inv.out.Error(&cli.LocalError{Err: err})
		}
		after = max(0, topic.Watermark-int64(latest))
		inv.flags.SetInt("limit", latest)
	}
	return inv.runMessagePages("/api/v1/workspaces/"+url.PathEscape(ws)+"/topics/"+url.PathEscape(topicID)+"/messages", base, after)
}

func runMessagePost(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	topicID, err := inv.arg(0, "topic-id")
	if err != nil {
		return inv.out.Error(err)
	}
	body := ""
	if inv.flags.Changed("body-file") {
		if body, err = inv.readInput("body-file", "body"); err != nil {
			return inv.out.Error(err)
		}
	}
	blocks, err := parseMessageBlocksFlags(inv)
	if err != nil {
		return inv.out.Error(err)
	}
	attachments := inv.flags.Strings("attach")
	if strings.TrimSpace(body) == "" && len(blocks) == 0 && len(attachments) == 0 {
		return inv.out.Error(missingFlagErr("--body-file/--blocks-file/--form-file/--card/--attach"))
	}
	payload := map[string]any{"body": body, "body_format": nonEmpty(strings.TrimSpace(inv.flags.String("body-format")), "markdown")}
	if len(blocks) > 0 {
		payload["blocks"] = blocks
	}
	if m := inv.mentions("mention"); len(m) > 0 {
		payload["mentions"] = m
	}
	if cid := strings.TrimSpace(inv.flags.String("client-message-id")); cid != "" {
		payload["client_message_id"] = cid
	}
	if len(attachments) > 0 {
		ids := make([]string, 0, len(attachments))
		for _, p := range attachments {
			meta, err := inv.client().UploadFile(context.Background(), ws, p, "", "")
			if err != nil {
				return inv.out.Error(err)
			}
			id, _ := meta["id"].(string)
			if id == "" {
				return inv.out.Error(&cli.LocalError{Err: errors.New("upload returned no file id")})
			}
			ids = append(ids, id)
		}
		payload["attachment_ids"] = ids
	}
	return inv.record(http.MethodPost, "/api/v1/workspaces/"+url.PathEscape(ws)+"/topics/"+url.PathEscape(topicID)+"/messages", nil, payload)
}

func parseMessageBlocksFlags(inv *invocation) ([]map[string]any, error) {
	var blocks []map[string]any
	if inv.flags.Changed("blocks-file") {
		raw, err := inv.readInput("blocks-file", "blocks")
		if err != nil {
			return nil, err
		}
		if trimmed := strings.TrimSpace(raw); strings.HasPrefix(trimmed, "[") {
			var list []map[string]any
			if err := json.Unmarshal([]byte(trimmed), &list); err != nil {
				return nil, usageErr("invalid_json", map[string]any{"flag": "--blocks-file", "error": err.Error()})
			}
			blocks = append(blocks, list...)
		} else {
			var single map[string]any
			if err := json.Unmarshal([]byte(trimmed), &single); err != nil {
				return nil, usageErr("invalid_json", map[string]any{"flag": "--blocks-file", "error": err.Error()})
			}
			blocks = append(blocks, single)
		}
	}
	if inv.flags.Changed("form-file") {
		raw, err := inv.readInput("form-file", "form")
		if err != nil {
			return nil, err
		}
		var form map[string]any
		if err := json.Unmarshal([]byte(strings.TrimSpace(raw)), &form); err != nil {
			return nil, usageErr("invalid_json", map[string]any{"flag": "--form-file", "error": err.Error()})
		}
		if _, ok := form["type"]; !ok {
			form["type"] = "form"
		}
		blocks = append(blocks, form)
	}
	for _, spec := range inv.flags.Strings("card") {
		parts := strings.Split(strings.TrimSpace(spec), ":")
		if len(parts) < 2 || len(parts) > 3 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" {
			return nil, usageErr("invalid_value", map[string]any{"flag": "--card", "value": spec, "expected": "<kind>:<id>[:compact|standard]"})
		}
		card := map[string]any{"type": "entity_card", "kind": strings.TrimSpace(parts[0]), "target_id": strings.TrimSpace(parts[1])}
		if len(parts) == 3 && strings.TrimSpace(parts[2]) != "" {
			card["size"] = strings.TrimSpace(parts[2])
		}
		blocks = append(blocks, card)
	}
	return blocks, nil
}

func runRoundEnd(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	topicID, err := inv.arg(0, "topic-id")
	if err != nil {
		return inv.out.Error(err)
	}
	roundID := strings.TrimSpace(inv.flags.String("round"))
	if roundID == "" {
		raw, _, err := inv.call(http.MethodGet, "/api/v1/workspaces/"+url.PathEscape(ws)+"/topics/"+url.PathEscape(topicID), nil, nil)
		if err != nil {
			return inv.out.Error(err)
		}
		var topic struct {
			Round *struct {
				ID string `json:"id"`
			} `json:"round"`
		}
		if err := json.Unmarshal(raw, &topic); err != nil {
			return inv.out.Error(&cli.LocalError{Err: err})
		}
		if topic.Round == nil || topic.Round.ID == "" {
			return inv.out.Error(usageErr("no_open_round", map[string]any{"topic_id": topicID}))
		}
		roundID = topic.Round.ID
	}
	return inv.record(http.MethodPost, "/api/v1/workspaces/"+url.PathEscape(ws)+"/topics/"+url.PathEscape(topicID)+"/rounds/"+url.PathEscape(roundID)+"/end", nil, map[string]any{})
}

func runFileUpload(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	path, err := inv.requireFlag("file", "--file")
	if err != nil {
		return inv.out.Error(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), inv.timeout())
	defer cancel()
	meta, err := inv.client().UploadFile(ctx, ws, path, strings.TrimSpace(inv.flags.String("name")), strings.TrimSpace(inv.flags.String("content-type")))
	if err != nil {
		return inv.out.Error(err)
	}
	encoded, _ := json.Marshal(meta)
	return inv.outputRecord(encoded)
}

func runFileDownload(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	fileID, err := inv.arg(0, "file-id")
	if err != nil {
		return inv.out.Error(err)
	}
	out, err := inv.requireFlag("out", "--out")
	if err != nil {
		return inv.out.Error(err)
	}
	if out == "-" && inv.out.Format == "json" {
		return inv.out.Error(usageErr("conflicting_output", map[string]any{"flags": "--out -/--output json"}))
	}
	metaRaw, _, err := inv.call(http.MethodGet, "/api/v1/workspaces/"+url.PathEscape(ws)+"/files/"+url.PathEscape(fileID), nil, nil)
	if err != nil {
		return inv.out.Error(err)
	}
	var meta struct{ Name, Checksum string }
	if err := json.Unmarshal(metaRaw, &meta); err != nil {
		return inv.out.Error(&cli.LocalError{Err: err})
	}
	resp, err := inv.client().WithNoTimeout().OpenFile(context.Background(), ws, fileID)
	if err != nil {
		return inv.out.Error(err)
	}
	defer func() { _ = resp.Body.Close() }()
	hasher, target, tempPath := sha256.New(), io.Writer(nil), ""
	if out == "-" {
		target = io.MultiWriter(inv.stdout, hasher)
	} else {
		if !inv.flags.Bool("overwrite") {
			if _, statErr := os.Stat(out); statErr == nil {
				return inv.out.Error(usageErr("file_exists", map[string]any{"path": out, "flag": "--overwrite"}))
			}
		}
		file, createErr := os.CreateTemp(filepath.Dir(out), ".podgents-download-*")
		if createErr != nil {
			return inv.out.Error(&cli.LocalError{Err: createErr})
		}
		tempPath = file.Name()
		defer func() {
			_ = file.Close()
			if tempPath != "" {
				_ = os.Remove(tempPath)
			}
		}()
		target = io.MultiWriter(file, hasher)
	}
	if _, err := io.Copy(target, resp.Body); err != nil {
		return inv.out.Error(&cli.LocalError{Err: err})
	}
	if sum := hex.EncodeToString(hasher.Sum(nil)); meta.Checksum != "" && !strings.EqualFold(sum, meta.Checksum) {
		return inv.out.Error(&cli.LocalError{Err: fmt.Errorf("checksum mismatch: expected %s, got %s", meta.Checksum, sum)})
	}
	if tempPath != "" {
		if err := os.Rename(tempPath, out); err != nil {
			return inv.out.Error(&cli.LocalError{Err: err})
		}
		tempPath = ""
	}
	if out == "-" {
		return cli.ExitOK
	}
	if inv.out.Format == "json" {
		inv.out.JSON(map[string]any{"saved": true, "path": out, "checksum": meta.Checksum, "name": meta.Name})
		return cli.ExitOK
	}
	inv.out.TextLine("已保存 %s（sha256 %s）", out, meta.Checksum)
	return cli.ExitOK
}
