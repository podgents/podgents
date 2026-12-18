package run

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

var (
	archiveURLPattern    = regexp.MustCompile(`https?://[^\s)\]}>"']+`)
	archivePRPattern     = regexp.MustCompile(`(?i)\b(?:PR\s*#?\d+|#[1-9]\d{0,5})\b`)
	archiveBranchPattern = regexp.MustCompile(`\b(?:feat|fix|chore|refactor|docs|test|release)/[A-Za-z0-9._/-]+\b`)
	archivePathPattern   = regexp.MustCompile(`(?:^|[\s(` + "`" + `"'(\[])([A-Za-z0-9_.-]+/[A-Za-z0-9_./-]+\.[A-Za-z0-9]{1,10})`)
)

func filterArchiveMessages(messages []archiveMessageRow) []archiveMessageRow {
	out := make([]archiveMessageRow, 0, len(messages))
	for _, msg := range messages {
		trimmed := strings.TrimSpace(msg.Body)
		if trimmed == "" || trimmed == v1.NoReplyToken {
			continue
		}
		out = append(out, msg)
	}
	return out
}

func archiveAuthorLabel(msg archiveMessageRow) string {
	if name := strings.TrimSpace(msg.AuthorName); name != "" {
		return name
	}
	switch msg.AuthorKind {
	case "user":
		return "用户"
	case "agent":
		return "助手"
	case "system":
		return "系统"
	default:
		return "成员"
	}
}

func distillArchiveBody(body string, maxRunes int) string {
	lines := strings.Split(body, "\n")
	picked := make([]string, 0, 3)
	pickedRunes := 0
	inCode := false
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if strings.HasPrefix(line, "```") {
			inCode = !inCode
			continue
		}
		if inCode || line == "" {
			continue
		}
		line = strings.TrimLeft(line, "#>* ")
		line = strings.Join(strings.Fields(line), " ")
		if line == "" {
			continue
		}
		if len(picked) > 0 {
			pickedRunes += 3 // " / " separator
		}
		picked = append(picked, line)
		pickedRunes += utf8.RuneCountInString(line)
		if pickedRunes >= maxRunes {
			break
		}
	}
	joined := strings.Join(picked, " / ")
	if joined == "" {
		joined = strings.Join(strings.Fields(body), " ")
	}
	return truncateRunes(strings.TrimSpace(joined), maxRunes)
}

func extractArchiveRefs(body string) []string {
	refs := make([]string, 0, 6)
	seen := map[string]bool{}
	add := func(value string) {
		value = strings.TrimRight(strings.TrimSpace(value), ".,;:!?)`\"'")
		if value == "" || seen[value] || len(refs) >= 12 {
			return
		}
		seen[value] = true
		refs = append(refs, value)
	}
	for _, m := range archiveBranchPattern.FindAllString(body, 3) {
		add(m)
	}
	for _, m := range archivePRPattern.FindAllString(body, 3) {
		add(m)
	}
	for _, m := range archiveURLPattern.FindAllString(body, 3) {
		add(m)
	}
	for _, sub := range archivePathPattern.FindAllStringSubmatch(body, 4) {
		if len(sub) > 1 {
			add(sub[1])
		}
	}
	return refs
}

func buildExtractiveArchiveSummary(messages []archiveMessageRow, startSeq, endSeq int64, totalCount int) (string, string) {
	if len(messages) == 0 {
		return fmt.Sprintf("阶段记录 #%d–#%d", startSeq, endSeq), ""
	}
	title := ""
	for _, msg := range messages {
		if msg.AuthorKind == "user" {
			if candidate := distillArchiveBody(msg.Body, archiveTitleMaxRunes); candidate != "" {
				title = candidate
				break
			}
		}
	}
	if title == "" {
		title = distillArchiveBody(messages[0].Body, archiveTitleMaxRunes)
	}
	if title == "" {
		title = fmt.Sprintf("阶段记录 #%d–#%d", startSeq, endSeq)
	}

	var b strings.Builder
	fmt.Fprintf(&b, "覆盖消息 #%d–#%d（共 %d 条）：\n", startSeq, endSeq, totalCount)

	const maxBullets = 12
	selected := messages
	if len(messages) > maxBullets {
		// Keep the opening 2 turns plus the newest turns so both initial intent and final outcome survive.
		selected = make([]archiveMessageRow, 0, maxBullets)
		selected = append(selected, messages[:2]...)
		selected = append(selected, messages[len(messages)-(maxBullets-2):]...)
	}
	for idx, msg := range selected {
		if len(messages) > maxBullets && idx == 2 {
			fmt.Fprintf(&b, "- （中间略去 %d 条消息，可按序号回溯原文）\n", len(messages)-maxBullets)
		}
		snippet := distillArchiveBody(msg.Body, 160)
		if snippet == "" {
			continue
		}
		fmt.Fprintf(&b, "- #%d %s：%s\n", msg.Sequence, archiveAuthorLabel(msg), snippet)
	}

	refs := make([]string, 0, 12)
	seenRef := map[string]bool{}
	for _, msg := range messages {
		for _, ref := range extractArchiveRefs(msg.Body) {
			if !seenRef[ref] && len(refs) < 12 {
				seenRef[ref] = true
				refs = append(refs, ref)
			}
		}
	}
	if len(refs) > 0 {
		b.WriteString("关键线索：" + strings.Join(refs, " · "))
	}
	return title, truncateRunes(strings.TrimSpace(b.String()), archiveSummaryMaxRunes)
}

func buildArchiveLLMTranscript(messages []archiveMessageRow) string {
	lines := make([]string, 0, len(messages))
	used := 0
	for i := len(messages) - 1; i >= 0; i-- {
		msg := messages[i]
		body := distillArchiveBody(msg.Body, 600)
		if body == "" {
			continue
		}
		line := fmt.Sprintf("#%d [%s] %s: %s", msg.Sequence, msg.AuthorKind, archiveAuthorLabel(msg), body)
		rlen := utf8.RuneCountInString(line)
		if used+rlen > archiveLLMInputMaxRunes && len(lines) > 0 {
			break
		}
		used += rlen
		lines = append(lines, line)
	}
	for i, j := 0, len(lines)-1; i < j; i, j = i+1, j-1 {
		lines[i], lines[j] = lines[j], lines[i]
	}
	return strings.Join(lines, "\n")
}

func parseArchiveLLMResponse(raw string) (string, string) {
	cleaned := strings.TrimSpace(raw)
	if strings.HasPrefix(cleaned, "```") {
		if nl := strings.IndexByte(cleaned, '\n'); nl >= 0 {
			cleaned = cleaned[nl+1:]
		}
		if end := strings.LastIndex(cleaned, "```"); end >= 0 {
			cleaned = cleaned[:end]
		}
		cleaned = strings.TrimSpace(cleaned)
	}
	var parsed struct {
		Title   string `json:"title"`
		Summary string `json:"summary"`
	}
	if err := json.Unmarshal([]byte(cleaned), &parsed); err == nil && strings.TrimSpace(parsed.Summary) != "" {
		return truncateRunes(strings.TrimSpace(parsed.Title), archiveTitleMaxRunes),
			truncateRunes(strings.TrimSpace(parsed.Summary), archiveSummaryMaxRunes)
	}
	if cleaned == "" {
		return "", ""
	}
	return "", truncateRunes(cleaned, archiveSummaryMaxRunes)
}
