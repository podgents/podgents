package run

import (
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/topic"
)

const (
	shortRecallCueRuneThreshold = 60
	maxRecallCueHistoryContext  = 2
	maxRecallCueHistoryRunes    = 240
)

// messageLine formats one topic message line with sequence, timestamp, author, body, and block summary.
func messageLine(message promptSource, names map[string]string) string {
	replyTag := ""
	if message.ReplyToSequence > 0 {
		replyTag = fmt.Sprintf("（回复 #%d）", message.ReplyToSequence)
	}
	line := fmt.Sprintf("#%d %s %s%s：%s", message.Sequence,
		message.CreatedAt.Format(time.RFC3339), authorLabel(message, names), replyTag, message.Body)
	if summary := topic.SummarizeBlocksForPrompt(message.BlocksRaw); summary != "" {
		line += "\n" + summary
	}
	return line
}

func pendingInputContent(body string, blocksRaw []byte) string {
	content := body
	if summary := topic.SummarizeBlocksForPrompt(blocksRaw); summary != "" {
		if strings.TrimSpace(content) == "" {
			content = summary
		} else {
			content = content + "\n" + summary
		}
	}
	return content
}

// formatPendingInput formats a newly arrived message for the pending-inputs section.
func formatPendingInput(id, format, body string, blocksRaw []byte) string {
	return formatPendingInputWithReply(id, format, body, blocksRaw, 0)
}

func formatPendingInputWithReply(id, format, body string, blocksRaw []byte, replyToSeq int64) string {
	replyTag := ""
	if replyToSeq > 0 {
		replyTag = fmt.Sprintf("，回复 #%d", replyToSeq)
	}
	return fmt.Sprintf("- [%s]（%s%s）\n%s", shortID(id), format, replyTag, pendingInputContent(body, blocksRaw))
}

// buildMemoryRecallCue constructs a clean associative recall cue from pending inputs, recent
// user context (when the active message is short), and topic title (omitted for bot_home when
// message text exists so the bot's own name does not dilute lexical matching).
func buildMemoryRecallCue(topicKind, topicTitle string, inputTexts []string, history []promptSource, inputWatermarks map[string]bool) string {
	parts := make([]string, 0, 4)
	primary := ""
	usedHistoryIdx := -1
	if len(inputTexts) > 0 {
		primary = strings.TrimSpace(strings.Join(inputTexts, "\n"))
	} else {
		for idx, msg := range history {
			text := strings.TrimSpace(pendingInputContent(msg.Body, msg.BlocksRaw))
			if text == "" || text == v1.NoReplyToken {
				continue
			}
			primary = text
			usedHistoryIdx = idx
			break
		}
	}
	if primary != "" {
		parts = append(parts, primary)
	}

	if primary != "" && utf8.RuneCountInString(primary) < shortRecallCueRuneThreshold {
		added := 0
		for idx, msg := range history {
			if idx == usedHistoryIdx || inputWatermarks[msg.MessageID] {
				continue
			}
			if msg.AuthorKind != "user" {
				continue
			}
			text := strings.TrimSpace(pendingInputContent(msg.Body, msg.BlocksRaw))
			if text == "" || text == v1.NoReplyToken {
				continue
			}
			parts = append(parts, truncateRunes(text, maxRecallCueHistoryRunes))
			added++
			if added >= maxRecallCueHistoryContext {
				break
			}
		}
	}

	title := strings.TrimSpace(topicTitle)
	if title != "" && (topicKind != "bot_home" || len(parts) == 0) {
		parts = append(parts, title)
	}
	return strings.Join(parts, "\n")
}

// participantNames indexes member names by kind:id for author labels in message lines.
func participantNames(participants []promptParticipant) map[string]string {
	names := make(map[string]string, len(participants))
	for _, item := range participants {
		if item.Name != "" {
			names[item.Kind+":"+item.ID] = item.Name
		}
	}
	return names
}

func authorLabel(message promptSource, names map[string]string) string {
	switch message.AuthorKind {
	case "system":
		return "系统"
	case "agent":
		if name := names["agent:"+message.AuthorID]; name != "" {
			return name
		}
		return "智能体 " + shortID(message.AuthorID)
	case "user":
		if name := names["user:"+message.AuthorID]; name != "" {
			return name
		}
		return "用户 " + shortID(message.AuthorID)
	default:
		return message.AuthorKind
	}
}

// flattenAttachments flattens per-message attachments into deterministic order (sequence, name, id).
func flattenAttachments(byMessage map[string][]attachmentRef) []attachmentRef {
	ordered := make([]attachmentRef, 0, len(byMessage))
	for _, list := range byMessage {
		ordered = append(ordered, list...)
	}
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].Sequence != ordered[j].Sequence {
			return ordered[i].Sequence < ordered[j].Sequence
		}
		if ordered[i].Name != ordered[j].Name {
			return ordered[i].Name < ordered[j].Name
		}
		return ordered[i].FileID < ordered[j].FileID
	})
	return ordered
}

// leaseAttachments emits only readable attachments; deleted files are skipped.
func leaseAttachments(refs []attachmentRef) []v1.RunAttachment {
	out := make([]v1.RunAttachment, 0, len(refs))
	for _, ref := range refs {
		if !ref.Available {
			continue
		}
		out = append(out, v1.RunAttachment{
			FileID: ref.FileID, Name: ref.Name, MimeType: ref.MimeType, Size: ref.SizeBytes,
			MessageID: ref.MessageID, Sequence: ref.Sequence, Kind: attachmentKind(ref.MimeType),
		})
	}
	return out
}

// attachmentKind classifies by MIME so the prompt and UI describe attachments consistently.
func attachmentKind(mimeType string) string {
	mimeType = strings.ToLower(strings.TrimSpace(mimeType))
	if index := strings.IndexByte(mimeType, ';'); index >= 0 {
		mimeType = strings.TrimSpace(mimeType[:index])
	}
	switch {
	case strings.HasPrefix(mimeType, "image/"):
		return "image"
	case strings.HasPrefix(mimeType, "audio/"):
		return "audio"
	case strings.HasPrefix(mimeType, "video/"):
		return "video"
	case mimeType == "application/pdf":
		return "pdf"
	case strings.HasPrefix(mimeType, "text/"), mimeType == "application/json", mimeType == "application/xml",
		strings.HasSuffix(mimeType, "+json"), strings.HasSuffix(mimeType, "+xml"):
		return "text"
	default:
		return "other"
	}
}
