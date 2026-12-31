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
	if req.SystemPrompt != "FULL_PREFIX_SHOULD_NOT_REPEAT" {
		t.Fatalf("claude-code must keep stable prefix on native SystemPrompt channel during resume, got %q", req.SystemPrompt)
	}
	if !strings.Contains(req.Prompt, "本轮增量输入") {
		t.Fatalf("resumed prompt missing delta text: %s", req.Prompt)
	}

	client.mu.Lock()
	if len(client.results) != 1 || client.results[0].Usage == nil || client.results[0].Usage.CacheReadTokens == nil {
		client.mu.Unlock()
		t.Fatalf("expected cache_read_tokens in reported usage: %+v", client.results)
	}
	if got := *client.results[0].Usage.CacheReadTokens; got != 36000 {
		client.mu.Unlock()
		t.Fatalf("cache_read_tokens = %d, want 36000", got)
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
	if req2.SystemPrompt != "FRESH_BOOTSTRAP_PREFIX" {
		t.Fatalf("forced rotation for claude-code must pass prefix via native SystemPrompt, got %q", req2.SystemPrompt)
	}
	if strings.Contains(req2.Prompt, "FRESH_BOOTSTRAP_PREFIX") {
		t.Fatalf("forced rotation for claude-code must not duplicate prefix in user Prompt: %s", req2.Prompt)
	}
	if !strings.Contains(req2.Prompt, "COMPACTED_SUMMARY_CONTEXT") {
		t.Fatalf("forced rotation must use dynamic context in Prompt, got %s", req2.Prompt)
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

func TestExecutorPromptChannelFallbackForNonNativeTool(t *testing.T) {
	workspaceID := "11111111-1111-1111-1111-111111111111"
	client := &fakeControlPlane{}
	session := newFakeSession()
	session.sessionID = "thread-1"
	eng := &recordingEngine{session: session}
	exec, store := newTestExecutor(t, client, eng)

	// Fresh codex run: no native system prompt channel, so PromptPrefix is prepended to Prompt.
	lease1 := testLease(workspaceID)
	lease1.Tool = "codex"
	lease1.Execution.Tool = "codex"
	lease1.PromptPrefix = "CODEX_PREFIX"
	lease1.DynamicContext = "CODEX_DYNAMIC"

	done1 := make(chan error, 1)
	go func() { done1 <- exec.runLease(context.Background(), lease1) }()
	session.events <- Event{Kind: toolchain.EventTurnCompleted}
	session.finish(nil)
	if err := <-done1; err != nil {
		t.Fatalf("fresh codex runLease: %v", err)
	}

	req1 := eng.requests[0]
	if req1.SystemPrompt != "" {
		t.Fatalf("codex should not populate native SystemPrompt, got %q", req1.SystemPrompt)
	}
	if !strings.Contains(req1.Prompt, "CODEX_PREFIX") || !strings.Contains(req1.Prompt, "CODEX_DYNAMIC") {
		t.Fatalf("fresh codex run must combine prefix and dynamic in Prompt, got %s", req1.Prompt)
	}

	// Resumed codex run: delta ResumePrompt only, neither SystemPrompt nor Prompt repeats the prefix.
	if err := store.SaveSession(workspaceID, "topic-1", "agent-1", "codex", "thread-1", "/tmp/dir"); err != nil {
		t.Fatal(err)
	}
	session2 := newFakeSession()
	session2.sessionID = "thread-1"
	eng.session = session2
	lease2 := testLease(workspaceID)
	lease2.AttemptID = "attempt-2"
	lease2.Tool = "codex"
	lease2.Execution.Tool = "codex"
	lease2.SessionRef = "thread-1"
	lease2.SessionAvailable = true
	lease2.PromptPrefix = "CODEX_PREFIX"
	lease2.DynamicContext = "CODEX_DYNAMIC_FULL"
	lease2.ResumePrompt = "[续接会话 · 本轮增量输入]\n增量消息"
	lease2.ResumeAfterSequence = 1

	done2 := make(chan error, 1)
	go func() { done2 <- exec.runLease(context.Background(), lease2) }()
	session2.events <- Event{Kind: toolchain.EventTurnCompleted}
	session2.finish(nil)
	if err := <-done2; err != nil {
		t.Fatalf("resumed codex runLease: %v", err)
	}

	req2 := eng.requests[1]
	if req2.SystemPrompt != "" {
		t.Fatalf("resumed codex should leave SystemPrompt empty, got %q", req2.SystemPrompt)
	}
	if strings.Contains(req2.Prompt, "CODEX_PREFIX") || !strings.Contains(req2.Prompt, "增量消息") {
		t.Fatalf("resumed codex should only send delta ResumePrompt, got %s", req2.Prompt)
	}
}

func TestExecutorCodexDeltaResumeFailureRoutesStaleAndPreservesOtherErrors(t *testing.T) {
	t.Run("missing thread triggers stale_session recovery with full context rebuild", func(t *testing.T) {
		workspaceID := "11111111-1111-1111-1111-111111111111"
		client := &fakeControlPlane{}
		session := newFakeSession()
		session.sessionID = "thread-stale"
		eng := &recordingEngine{session: session}
		exec, store := newTestExecutor(t, client, eng)

		if err := store.SaveSession(workspaceID, "topic-1", "agent-1", "codex", "thread-stale", "/tmp/dir"); err != nil {
			t.Fatal(err)
		}

		lease := testLease(workspaceID)
		lease.Tool = "codex"
		lease.Execution.Tool = "codex"
		lease.SessionRef = "thread-stale"
		lease.SessionAvailable = true
		lease.PromptPrefix = "CODEX_ROLE_AND_RULES"
		lease.DynamicContext = "CODEX_FULL_TOPIC_HISTORY"
		lease.ResumePrompt = "[续接会话 · 本轮增量输入]\n继续"
		lease.ResumeAfterSequence = 3

		done := make(chan error, 1)
		go func() { done <- exec.runLease(context.Background(), lease) }()
		session.events <- Event{Kind: toolchain.EventError, Error: "no rollout found for thread id thread-stale"}
		session.finish(errors.New("codex app-server thread/resume failed: no rollout found for thread id thread-stale"))
		if err := <-done; err != nil {
			t.Fatalf("stale codex delta resume runLease: %v", err)
		}

		if len(eng.requests) != 1 || !eng.requests[0].Resume {
			t.Fatalf("expected single resume attempt, got %+v", eng.requests)
		}
		if saved, _ := store.Session(workspaceID, "topic-1", "agent-1", "codex"); saved.SessionID != "" {
			t.Fatalf("stale codex thread must be cleared from local store, still had %q", saved.SessionID)
		}
		client.mu.Lock()
		if len(client.results) != 1 {
			client.mu.Unlock()
			t.Fatalf("results = %d, want 1", len(client.results))
		}
		res := client.results[0]
		client.mu.Unlock()
		if res.SessionRef != "" {
			t.Fatalf("stale codex failure must clear SessionRef, got %q", res.SessionRef)
		}
		if res.Failure == nil || res.Failure.Reason != ReasonStaleSession || res.Failure.Stage != "context" ||
			!res.Failure.Retryable || res.Failure.ContinueKey != "rotate_session" {
			t.Fatalf("unexpected stale failure payload: %+v", res.Failure)
		}

		// Recovery retry from control plane rotates to a new thread with full bootstrap context, never delta-only.
		session2 := newFakeSession()
		session2.sessionID = "thread-fresh"
		eng.session = session2
		recoveryLease := testLease(workspaceID)
		recoveryLease.AttemptID = "attempt-2"
		recoveryLease.Tool = "codex"
		recoveryLease.Execution.Tool = "codex"
		recoveryLease.ForceNewSession = true
		recoveryLease.RotationReason = "stale_session_recovery"
		recoveryLease.PromptPrefix = "CODEX_ROLE_AND_RULES"
		recoveryLease.DynamicContext = "CODEX_FULL_TOPIC_HISTORY"
		recoveryLease.ResumePrompt = "[续接会话 · 本轮增量输入]\n继续"

		done2 := make(chan error, 1)
		go func() { done2 <- exec.runLease(context.Background(), recoveryLease) }()
		session2.events <- Event{Kind: toolchain.EventTurnCompleted}
		session2.finish(nil)
		if err := <-done2; err != nil {
			t.Fatalf("recovery codex runLease: %v", err)
		}

		req2 := eng.requests[1]
		if req2.Resume || req2.SessionID != "" {
			t.Fatalf("recovery run must open a fresh codex thread, got Resume=%v SessionID=%q", req2.Resume, req2.SessionID)
		}
		if !strings.Contains(req2.Prompt, "CODEX_ROLE_AND_RULES") || !strings.Contains(req2.Prompt, "CODEX_FULL_TOPIC_HISTORY") {
			t.Fatalf("recovery run must carry full prefix and history, got %s", req2.Prompt)
		}
		if saved, ok := store.Session(workspaceID, "topic-1", "agent-1", "codex"); !ok || saved.SessionID != "thread-fresh" {
			t.Fatalf("expected recovered session thread-fresh, got %+v", saved)
		}
	})

	t.Run("non-stale resume error reports verbatim without clearing session", func(t *testing.T) {
		workspaceID := "11111111-1111-1111-1111-111111111111"
		client := &fakeControlPlane{}
		session := newFakeSession()
		session.sessionID = "thread-keep"
		eng := &recordingEngine{session: session}
		exec, store := newTestExecutor(t, client, eng)

		if err := store.SaveSession(workspaceID, "topic-1", "agent-1", "codex", "thread-keep", "/tmp/dir"); err != nil {
			t.Fatal(err)
		}

		lease := testLease(workspaceID)
		lease.Tool = "codex"
		lease.Execution.Tool = "codex"
		lease.SessionRef = "thread-keep"
		lease.SessionAvailable = true
		lease.PromptPrefix = "CODEX_ROLE_AND_RULES"
		lease.DynamicContext = "CODEX_FULL_TOPIC_HISTORY"
		lease.ResumePrompt = "[续接会话 · 本轮增量输入]\n继续"

		done := make(chan error, 1)
		go func() { done <- exec.runLease(context.Background(), lease) }()
		session.events <- Event{Kind: toolchain.EventError, Error: "backend temporarily unavailable"}
		session.finish(errors.New("codex app-server thread/resume failed: backend temporarily unavailable"))
		if err := <-done; err != nil {
			t.Fatalf("non-stale codex resume runLease: %v", err)
		}

		client.mu.Lock()
		res := client.results[0]
		client.mu.Unlock()
		if res.Failure == nil || res.Failure.Reason != ReasonToolExited || !strings.Contains(res.Failure.Detail, "backend temporarily unavailable") {
			t.Fatalf("non-stale resume error must be reported as-is, got %+v", res.Failure)
		}
		if res.SessionRef != "thread-keep" {
			t.Fatalf("non-stale resume error must keep SessionRef, got %q", res.SessionRef)
		}
		if saved, ok := store.Session(workspaceID, "topic-1", "agent-1", "codex"); !ok || saved.SessionID != "thread-keep" {
			t.Fatalf("non-stale resume error must keep local session, got %+v", saved)
		}
	})
}

func TestUsagePayloadForwardsStepAndTTLFields(t *testing.T) {
	payload := usagePayload(toolchain.Usage{
		InputTokens:            105000,
		OutputTokens:           300,
		CacheReadInputTokens:   50000,
		CacheWriteInputTokens:  54000,
		ContextTokens:          55000,
		ContextWindow:          200000,
		InitialInputTokens:     50000,
		InitialCacheReadTokens: 0,
		HasInitialSample:       true,
		CacheTTLSeconds:        3600,
		Completeness:           toolchain.CompletenessComplete,
	})
	if payload.ContextTokens == nil || *payload.ContextTokens != 55000 {
		t.Fatalf("ContextTokens = %v, want 55000", payload.ContextTokens)
	}
	if payload.ContextWindow == nil || *payload.ContextWindow != 200000 {
		t.Fatalf("ContextWindow = %v, want 200000", payload.ContextWindow)
	}
	if payload.InitialInputTokens == nil || *payload.InitialInputTokens != 50000 {
		t.Fatalf("InitialInputTokens = %v, want 50000", payload.InitialInputTokens)
	}
	if payload.InitialCacheReadTokens == nil || *payload.InitialCacheReadTokens != 0 {
		t.Fatalf("InitialCacheReadTokens = %v, want explicit 0 pointer", payload.InitialCacheReadTokens)
	}
	if payload.CacheTTLSeconds == nil || *payload.CacheTTLSeconds != 3600 {
		t.Fatalf("CacheTTLSeconds = %v, want 3600", payload.CacheTTLSeconds)
	}
}
