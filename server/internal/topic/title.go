package topic

import (
	"context"
	"regexp"
	"strings"
	"unicode"
)

const (
	// autoTitleMaxRunes is the hard limit for model-generated titles; shorter than the 200
	// allowed for explicit titles so lists stay readable.
	autoTitleMaxRunes = 60
	// fallbackTitleLimit caps the title derived from the first message when no model is enabled.
	fallbackTitleLimit = 30
	// autoTitleSourceMaxRunes caps the first message length sent to the model to avoid needless cost on long text.
	autoTitleSourceMaxRunes = 8000
	// fallbackTopicTitle is used when the first message has only attachments or no usable text.
	fallbackTopicTitle = "New topic"
)

// topicTitleSystemPrompt describes the conversation title rules: short, same language, title only,
// no quotes, labels, or trailing punctuation. sanitizeTopicTitle enforces them defensively again.
const topicTitleSystemPrompt = `You write a very short title that summarizes the topic of a work conversation, given the user's opening message.

Rules:
- Output ONLY the title text — nothing else, no explanation.
- Keep it short: a few words, ideally under 8, never a full sentence.
- Write the title in the SAME language as the user's message, and in no other.
- Do NOT wrap the title in quotes or brackets.
- Do NOT prefix it with a label such as "Title:", in any language.
- Do NOT end with a period or any trailing punctuation.`

var (
	titleFence = regexp.MustCompile("```.*?```")
	titleMarks = regexp.MustCompile("[#*`>~_]")
	titleLink  = regexp.MustCompile(`!?\[([^\]]*)\]\([^)]*\)`)
	titleSpace = regexp.MustCompile(`[[:space:]]+`)
)

// deriveTopicTitle extracts a deterministic fallback title from the first message.
// Used when the model is unavailable, fails, or returns an empty title, so a topic always has a displayable title.
func deriveTopicTitle(body string) string {
	line := ""
	for _, candidate := range strings.Split(body, "\n") {
		if strings.TrimSpace(candidate) != "" {
			line = candidate
			break
		}
	}
	line = titleFence.ReplaceAllString(line, " ")
	line = titleMarks.ReplaceAllString(line, "")
	line = titleLink.ReplaceAllString(line, "$1")
	line = strings.TrimSpace(titleSpace.ReplaceAllString(line, " "))
	if line == "" {
		return fallbackTopicTitle
	}
	return truncateWithEllipsis(line, fallbackTitleLimit)
}

// sanitizeTopicTitle defensively enforces title formatting: collapses whitespace, strips label prefixes,
// wrapping quotes, and trailing punctuation, then caps the length. An empty result means the model
// produced no usable title and the caller should fall back.
func sanitizeTopicTitle(raw string) string {
	s := strings.TrimSpace(strings.Join(strings.Fields(raw), " "))
	if s == "" {
		return ""
	}
	for {
		before := s
		s = strings.TrimSpace(stripTopicTitleLabelPrefix(s))
		s = stripTopicTitleQuotes(s)
		s = strings.TrimSpace(strings.TrimRight(s, ".。!！?？,，;；:：、…"))
		if s == before || s == "" {
			break
		}
	}
	if s == "" {
		return ""
	}
	return truncateWithEllipsis(s, autoTitleMaxRunes)
}

var topicTitleLabelPrefixes = []string{
	"title:", "title：",
	"标题:", "标题：",
	"题目:", "题目：",
	"主题:", "主题：",
	"话题:", "话题：",
}

func stripTopicTitleLabelPrefix(s string) string {
	lower := strings.ToLower(s)
	for _, prefix := range topicTitleLabelPrefixes {
		if strings.HasPrefix(lower, prefix) {
			return s[len(prefix):]
		}
	}
	return s
}

var topicTitleQuotePairs = map[rune]rune{
	'"':  '"',
	'\'': '\'',
	'`':  '`',
	'“':  '”',
	'‘':  '’',
	'「':  '」',
	'『':  '』',
	'《':  '》',
	'（':  '）',
	'(':  ')',
	'【':  '】',
	'[':  ']',
}

func stripTopicTitleQuotes(s string) string {
	for {
		runes := []rune(s)
		if len(runes) < 2 {
			return s
		}
		closer, ok := topicTitleQuotePairs[runes[0]]
		if !ok || runes[len(runes)-1] != closer {
			return s
		}
		s = strings.TrimSpace(string(runes[1 : len(runes)-1]))
		if s == "" {
			return s
		}
	}
}

func truncateWithEllipsis(s string, limit int) string {
	runes := []rune(s)
	if len(runes) <= limit {
		return s
	}
	return strings.TrimRightFunc(string(runes[:limit-1]), unicode.IsSpace) + "…"
}

func headRunes(s string, limit int) string {
	runes := []rune(s)
	if len(runes) <= limit {
		return s
	}
	return string(runes[:limit])
}

// generateTopicTitle prefers the configured helper model and falls back to a deterministic title on any failure.
// Makes no request when no model is configured, and does not call the model when source is empty.
func (s *Service) generateTopicTitle(ctx context.Context, source string) string {
	fallback := deriveTopicTitle(source)
	if s == nil || s.titles == nil || !s.titles.Enabled() {
		return fallback
	}
	source = strings.TrimSpace(source)
	if source == "" {
		return fallback
	}
	genCtx, cancel := context.WithTimeout(ctx, s.titleTimeout)
	defer cancel()
	raw, err := s.titles.GenerateText(genCtx, topicTitleSystemPrompt, headRunes(source, autoTitleSourceMaxRunes))
	if err != nil {
		if s.log != nil {
			s.log.Warn("topic_title_generation_failed", "error", err)
		}
		return fallback
	}
	title := sanitizeTopicTitle(raw)
	if title == "" {
		return fallback
	}
	return title
}
