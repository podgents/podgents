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

// DefaultTopicBrowserSessionName returns the default browser session name for an agent in a topic.
// Project lead and project task topics always isolate per topic so the same agent does not cross-talk
// across project roles or collide with a shared Bot home browser session.
func DefaultTopicBrowserSessionName(topicID, topicKind, agentID string, botEnabled bool) string {
	if topicKind == "project_lead" || topicKind == "project_task" {
		return TopicBrowserSessionName(topicID, agentID)
	}
	if topicKind == "bot_home" || botEnabled {
		return BotBrowserSessionName(agentID)
	}
	return TopicBrowserSessionName(topicID, agentID)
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
