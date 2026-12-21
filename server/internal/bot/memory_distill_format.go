package bot

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

type distillWindowMessage struct {
	Sequence   int64
	AuthorKind string
	AuthorID   string
	Body       string
}

type distilledMemoryDraft struct {
	Action       string   `json:"action,omitempty"`
	SupersedesID string   `json:"supersedes_id,omitempty"`
	Kind         string   `json:"kind"`
	Summary      string   `json:"summary"`
	Content      string   `json:"content"`
	Tags         []string `json:"tags"`
	Importance   int      `json:"importance"`
}

func parseDistilledDrafts(raw string) []distilledMemoryDraft {
	trimmed := strings.TrimSpace(raw)
	trimmed = strings.TrimPrefix(trimmed, "```json")
	trimmed = strings.TrimPrefix(trimmed, "```")
	trimmed = strings.TrimSuffix(trimmed, "```")
	trimmed = strings.TrimSpace(trimmed)
	start := strings.IndexByte(trimmed, '[')
	end := strings.LastIndexByte(trimmed, ']')
	if start >= 0 && end > start {
		trimmed = trimmed[start : end+1]
	}
	var out []distilledMemoryDraft
	if err := json.Unmarshal([]byte(trimmed), &out); err != nil {
		return nil
	}
	return out
}

// formatDistillWindow formats a chronological conversation window within maxRunes, prioritizing
// the newest messages so the triggering exchange always survives clipping.
func formatDistillWindow(messages []distillWindowMessage, selfAgentID string, maxRunes int) (string, int) {
	if len(messages) == 0 || maxRunes <= 0 {
		return "", 0
	}
	lines := make([]string, 0, len(messages))
	used := 0
	totalContentRunes := 0
	for i := len(messages) - 1; i >= 0; i-- {
		m := messages[i]
		body := strings.TrimSpace(m.Body)
		if body == "" || body == v1.NoReplyToken {
			continue
		}
		label := "Other"
		switch m.AuthorKind {
		case "user":
			label = "User"
		case "agent":
			if m.AuthorID == selfAgentID {
				label = "Bot"
			} else {
				label = "OtherAgent"
			}
		case "system":
			label = "System"
		}
		clipped := clipRunes(body, postRunMsgExcerptMaxRunes)
		line := label + ":\n" + clipped
		rlen := utf8.RuneCountInString(line)
		if len(lines) > 0 && used+rlen+2 > maxRunes {
			break
		}
		if len(lines) == 0 && rlen > maxRunes {
			line = clipRunes(line, maxRunes)
			rlen = utf8.RuneCountInString(line)
		}
		used += rlen + 2
		totalContentRunes += utf8.RuneCountInString(clipped)
		lines = append(lines, line)
	}
	for i, j := 0, len(lines)-1; i < j; i, j = i+1, j-1 {
		lines[i], lines[j] = lines[j], lines[i]
	}
	return strings.Join(lines, "\n\n"), totalContentRunes
}

func formatExistingMemoriesForDistill(entries []MemoryEntry) string {
	if len(entries) == 0 {
		return ""
	}
	var b strings.Builder
	for _, e := range entries {
		fmt.Fprintf(&b, "- [%s] (%s) %s: %s\n",
			e.ID, e.Kind, clipRunes(strings.TrimSpace(e.Summary), 100), clipRunes(strings.TrimSpace(e.Content), 200))
	}
	return strings.TrimSpace(b.String())
}

func buildDistillUserPrompt(coreMemory string, existing []MemoryEntry, sectionTitle, conversation string) string {
	var b strings.Builder
	if trimmed := strings.TrimSpace(coreMemory); trimmed != "" {
		b.WriteString("CORE MEMORY (MEMORY.md):\n")
		b.WriteString(trimmed)
		b.WriteString("\n\n")
	}
	if formatted := formatExistingMemoriesForDistill(existing); formatted != "" {
		b.WriteString("EXISTING MEMORIES (reference IDs if superseding):\n")
		b.WriteString(formatted)
		b.WriteString("\n\n")
	}
	b.WriteString(sectionTitle)
	b.WriteString(":\n")
	b.WriteString(conversation)
	return b.String()
}

func clipRunes(s string, max int) string {
	if max <= 0 {
		return s
	}
	count := 0
	for idx := range s {
		if count == max {
			return s[:idx]
		}
		count++
	}
	return s
}

// clipTailRunesByLine retains the trailing portion of a chronological multi-line transcript
// within max runes, keeping whole lines in chronological order where possible.
func clipTailRunesByLine(s string, max int) string {
	if max <= 0 || utf8.RuneCountInString(s) <= max {
		return s
	}
	lines := strings.Split(s, "\n")
	kept := make([]string, 0, len(lines))
	used := 0
	for i := len(lines) - 1; i >= 0; i-- {
		line := lines[i]
		rlen := utf8.RuneCountInString(line)
		sep := 0
		if len(kept) > 0 {
			sep = 1
		}
		if len(kept) > 0 && used+rlen+sep > max {
			break
		}
		if len(kept) == 0 && rlen > max {
			runes := []rune(line)
			line = string(runes[len(runes)-max:])
			rlen = max
		}
		used += rlen + sep
		kept = append(kept, line)
	}
	for i, j := 0, len(kept)-1; i < j; i, j = i+1, j-1 {
		kept[i], kept[j] = kept[j], kept[i]
	}
	return strings.Join(kept, "\n")
}
