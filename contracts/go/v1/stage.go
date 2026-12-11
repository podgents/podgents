package v1

import "strings"

// HostDesktopStageSession is the reserved remote stage session name that targets
// a machine's host operating system desktop.
const HostDesktopStageSession = "desktop"

// IsHostDesktopStageSession reports whether sessionName targets a machine's host desktop.
func IsHostDesktopStageSession(sessionName string) bool {
	return strings.TrimSpace(sessionName) == HostDesktopStageSession
}

// BotBrowserSessionName derives the deterministic agent-browser session name for a Bot home topic.
func BotBrowserSessionName(agentID string) string {
	compact := compactStageID(agentID, 12)
	if compact == "" {
		return "bot-default"
	}
	return "bot-" + compact
}

// TopicBrowserSessionName derives a deterministic agent-browser session name scoped to one topic and agent.
func TopicBrowserSessionName(topicID, agentID string) string {
	shortTopic := compactStageID(topicID, 8)
	shortAgent := compactStageID(agentID, 8)
	switch {
	case shortTopic != "" && shortAgent != "":
		return "topic-" + shortTopic + "-" + shortAgent
	case shortTopic != "":
		return "topic-" + shortTopic
	case shortAgent != "":
		return "agent-" + shortAgent
	default:
		return "default"
	}
}

func compactStageID(raw string, maxLen int) string {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	if trimmed == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(maxLen)
	for _, r := range trimmed {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			if b.Len() >= maxLen {
				break
			}
		}
	}
	return b.String()
}
