package v1

import "testing"

func TestBrowserSessionNames(t *testing.T) {
	if got := BotBrowserSessionName("A9EBA0C2-08F3-443A-AED5-EAF671EFE03B"); got != "bot-a9eba0c208f3" {
		t.Fatalf("BotBrowserSessionName = %q, want bot-a9eba0c208f3", got)
	}
	if got := TopicBrowserSessionName("394662F9-CA22-4691-A1B1-084C61D5634E", "849C4CE4-959C-4DD1-A814-2514E6E82485"); got != "topic-394662f9-849c4ce4" {
		t.Fatalf("TopicBrowserSessionName = %q, want topic-394662f9-849c4ce4", got)
	}
	if got := TopicBrowserSessionName("", ""); got != "default" {
		t.Fatalf("TopicBrowserSessionName empty = %q, want default", got)
	}
	if !IsHostDesktopStageSession(HostDesktopStageSession) || !IsHostDesktopStageSession(" desktop ") {
		t.Fatal("expected IsHostDesktopStageSession to accept HostDesktopStageSession")
	}
	if IsHostDesktopStageSession("vdesktop") || IsHostDesktopStageSession("bot-abc") {
		t.Fatal("expected IsHostDesktopStageSession to reject non-host sessions")
	}
	const tid = "394662F9-CA22-4691-A1B1-084C61D5634E"
	const aid = "849C4CE4-959C-4DD1-A814-2514E6E82485"
	if got := DefaultTopicBrowserSessionName(tid, "project_lead", aid, true); got != "topic-394662f9-849c4ce4" {
		t.Fatalf("project_lead DefaultTopicBrowserSessionName = %q, want topic-394662f9-849c4ce4", got)
	}
	if got := DefaultTopicBrowserSessionName(tid, "project_task", aid, true); got != "topic-394662f9-849c4ce4" {
		t.Fatalf("project_task DefaultTopicBrowserSessionName = %q, want topic-394662f9-849c4ce4", got)
	}
	if got := DefaultTopicBrowserSessionName(tid, "standard", aid, true); got != "bot-849c4ce4959c" {
		t.Fatalf("standard bot DefaultTopicBrowserSessionName = %q, want bot-849c4ce4959c", got)
	}
	if got := DefaultTopicBrowserSessionName(tid, "bot_home", aid, false); got != "bot-849c4ce4959c" {
		t.Fatalf("bot_home DefaultTopicBrowserSessionName = %q, want bot-849c4ce4959c", got)
	}
}
