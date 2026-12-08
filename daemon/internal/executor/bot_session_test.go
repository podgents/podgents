package executor

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/podgents/podgents/daemon/internal/toolchain"
)

func TestExecutorUsesResumePromptAndForceNewSession(t *testing.T) {
	workspaceID := "11111111-1111-1111-1111-111111111111"
	client := &fakeControlPlane{}
	session := newFakeSession()
	session.sessionID = "sess-1"
	session.usage = toolchain.Usage{
		InputTokens:          40000,
		OutputTokens:         800,
		CacheReadInputTokens: 36000,
		ContextTokens:        18500,
		Completeness:         toolchain.CompletenessComplete,
	}
	eng := &recordingEngine{session: session}
	exec, store := newTestExecutor(t, client, eng)

	// Seed matching local session so the executor resumes it.
	if err := store.SaveSession(workspaceID, "topic-1", "agent-1", "claude-code", "sess-1", "/tmp/dir"); err != nil {
		t.Fatal(err)
	}

	lease := testLease(workspaceID)
	lease.SessionRef = "sess-1"
	lease.SessionAvailable = true
	lease.PromptPrefix = "FULL_PREFIX_SHOULD_NOT_REPEAT"
	lease.DynamicContext = "FULL_DYNAMIC_FALLBACK"
	lease.ResumePrompt = "[续接会话 · 本轮增量输入]\n新消息：继续"
	lease.ResumeAfterSequence = 10

	done := make(chan error, 1)
	go func() { done <- exec.runLease(context.Background(), lease) }()
	session.events <- Event{Kind: toolchain.EventTurnCompleted}
	session.finish(nil)
	if err := <-done; err != nil {
		t.Fatalf("resumed runLease: %v", err)
	}

	if len(eng.requests) != 1 {
		t.Fatalf("requests = %d, want 1", len(eng.requests))
	}
	req := eng.requests[0]
	if !req.Resume || req.SessionID != "sess-1" {
		t.Fatalf("expected Resume=true with sess-1, got %+v", req)
	}
	if strings.Contains(req.Prompt, "FULL_PREFIX_SHOULD_NOT_REPEAT") {
		t.Fatalf("resumed prompt unexpectedly repeated full prefix: %s", req.Prompt)
	}
	if !strings.Contains(req.Prompt, "本轮增量输入") {
		t.Fatalf("resumed prompt missing delta text: %s", req.Prompt)
	}

	client.mu.Lock()
	if len(client.results) != 1 || client.results[0].Usage == nil || client.results[0].Usage.ContextTokens == nil {
		client.mu.Unlock()
		t.Fatalf("expected context_tokens in reported usage: %+v", client.results)
	}
	if got := *client.results[0].Usage.ContextTokens; got != 18500 {
		client.mu.Unlock()
		t.Fatalf("context_tokens = %d, want 18500", got)
	}
	client.mu.Unlock()

	// Next lease forces a fresh rotated session: local session must be cleared and bootstrap prompt used.
	session2 := newFakeSession()
	session2.sessionID = "sess-2"
	eng.session = session2
	lease2 := testLease(workspaceID)
	lease2.AttemptID = "attempt-2"
	lease2.ForceNewSession = true
	lease2.RotationReason = "context_pressure"
	lease2.PromptPrefix = "FRESH_BOOTSTRAP_PREFIX"
	lease2.DynamicContext = "COMPACTED_SUMMARY_CONTEXT"
	lease2.ResumePrompt = "UNUSED_DELTA"

	done2 := make(chan error, 1)
	go func() { done2 <- exec.runLease(context.Background(), lease2) }()
	session2.events <- Event{Kind: toolchain.EventTurnCompleted}
	session2.finish(nil)
	if err := <-done2; err != nil {
		t.Fatalf("rotated runLease: %v", err)
	}

	req2 := eng.requests[1]
	if req2.Resume || req2.SessionID != "" {
		t.Fatalf("forced rotation must start fresh, got Resume=%v SessionID=%q", req2.Resume, req2.SessionID)
	}
	if !strings.Contains(req2.Prompt, "FRESH_BOOTSTRAP_PREFIX") || !strings.Contains(req2.Prompt, "COMPACTED_SUMMARY_CONTEXT") {
		t.Fatalf("forced rotation must use full bootstrap prompt, got %s", req2.Prompt)
	}
	saved, ok := store.Session(workspaceID, "topic-1", "agent-1", "claude-code")
	if !ok || saved.SessionID != "sess-2" {
		t.Fatalf("expected saved session sess-2, got %+v", saved)
	}
}

func TestExecutorClearsSessionOnOverflowAndStaleFailure(t *testing.T) {
	workspaceID := "11111111-1111-1111-1111-111111111111"
	client := &fakeControlPlane{}
	session := newFakeSession()
	session.sessionID = "sess-broken"
	eng := &recordingEngine{session: session}
	exec, store := newTestExecutor(t, client, eng)

	if err := store.SaveSession(workspaceID, "topic-1", "agent-1", "claude-code", "sess-broken", "/tmp/dir"); err != nil {
		t.Fatal(err)
	}

	lease := testLease(workspaceID)
	lease.SessionRef = "sess-broken"
	lease.SessionAvailable = true

	done := make(chan error, 1)
	go func() { done <- exec.runLease(context.Background(), lease) }()
	session.events <- Event{Kind: toolchain.EventError, Text: "prompt is too long: 210000 tokens > 200000 maximum"}
	session.finish(errors.New("exit status 1"))
	if err := <-done; err != nil {
		t.Fatalf("runLease: %v", err)
	}

	saved, _ := store.Session(workspaceID, "topic-1", "agent-1", "claude-code")
	if saved.SessionID != "" {
		t.Fatalf("expected broken session cleared from local store, still had %q", saved.SessionID)
	}
	client.mu.Lock()
	defer client.mu.Unlock()
	if len(client.results) != 1 {
		t.Fatalf("results = %d, want 1", len(client.results))
	}
	res := client.results[0]
	if res.SessionRef != "" {
		t.Fatalf("overflow failure must clear SessionRef, got %q", res.SessionRef)
	}
	if res.Failure == nil || res.Failure.Reason != ReasonContextOverflow || res.Failure.Stage != "context" || !res.Failure.Retryable {
		t.Fatalf("unexpected failure payload: %+v", res.Failure)
	}
}
