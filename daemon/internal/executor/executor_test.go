package executor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/daemon/internal/controlplane"
	"github.com/podgents/podgents/daemon/internal/toolchain"
	"github.com/podgents/podgents/daemon/internal/tools"
	"github.com/podgents/podgents/daemon/internal/workspace"
)

type fakeControlPlane struct {
	mu sync.Mutex

	claims       int
	started      []v1.RunStartedRequest
	renewals     int
	progress     []v1.RunProgressRequest
	inputs       []v1.RunInput
	consumed     []string
	results      []v1.RunResultRequest
	resultErrors []error
	// renewErrors replays renew failures in order, telling "control plane unreachable" from "lease really gone".
	renewErrors []error
	// startErrors replays start-report failures in order.
	startErrors []error
	reconciles  []v1.RunReconcileRequest
	reconcile   v1.RunReconcileResponse
	logs        []v1.RunLogAppendRequest
	// logErrors replays upload failures in order: the executor keeps unsent chunks instead of dropping them.
	logErrors    []error
	control      v1.RunControlResponse
	controlAfter int
	controlCalls int
	attachments  map[string]string
}

func (f *fakeControlPlane) ClaimRun(context.Context, v1.RunClaimRequest) (v1.RunClaimResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.claims++
	return v1.RunClaimResponse{Reason: v1.ClaimReasonNoWork}, nil
}

func (f *fakeControlPlane) RenewRunLease(context.Context, string, v1.RunLeaseRenewRequest) (v1.RunLeaseRenewResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.renewals++
	if len(f.renewErrors) > 0 {
		err := f.renewErrors[0]
		f.renewErrors = f.renewErrors[1:]
		if err != nil {
			return v1.RunLeaseRenewResponse{}, err
		}
	}
	return v1.RunLeaseRenewResponse{LeaseExpiresAt: time.Now().Add(time.Minute)}, nil
}

func (f *fakeControlPlane) StartRun(_ context.Context, _ string, request v1.RunStartedRequest) (v1.RunStartedResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.startErrors) > 0 {
		err := f.startErrors[0]
		f.startErrors = f.startErrors[1:]
		if err != nil {
			return v1.RunStartedResponse{}, err
		}
	}
	f.started = append(f.started, request)
	return v1.RunStartedResponse{RunState: "running"}, nil
}

func (f *fakeControlPlane) ReportProgress(_ context.Context, _ string, request v1.RunProgressRequest) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.progress = append(f.progress, request)
	return nil
}

func (f *fakeControlPlane) ListRunInputs(context.Context, string) ([]v1.RunInput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.inputs
	f.inputs = nil
	return out, nil
}

func (f *fakeControlPlane) ConsumeRunInput(_ context.Context, _, workID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.consumed = append(f.consumed, workID)
	return nil
}

func (f *fakeControlPlane) ReportRunResult(_ context.Context, _ string, request v1.RunResultRequest) (v1.RunResultResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.resultErrors) > 0 {
		err := f.resultErrors[0]
		f.resultErrors = f.resultErrors[1:]
		if err != nil {
			return v1.RunResultResponse{}, err
		}
	}
	f.results = append(f.results, request)
	return v1.RunResultResponse{RunID: "run-1", AttemptID: request.AttemptID, State: request.State}, nil
}

func (f *fakeControlPlane) ReconcileRun(_ context.Context, _ string, request v1.RunReconcileRequest) (v1.RunReconcileResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reconciles = append(f.reconciles, request)
	return f.reconcile, nil
}

func (f *fakeControlPlane) Control(context.Context, string, string) (v1.RunControlResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.controlCalls++
	if f.controlCalls <= f.controlAfter {
		return v1.RunControlResponse{RunState: "running"}, nil
	}
	return f.control, nil
}

func (f *fakeControlPlane) AppendRunLogs(_ context.Context, _ string, request v1.RunLogAppendRequest) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.logErrors) > 0 {
		err := f.logErrors[0]
		f.logErrors = f.logErrors[1:]
		return err
	}
	f.logs = append(f.logs, request)
	return nil
}

func (f *fakeControlPlane) OpenAttachment(_ context.Context, _ string, fileID string) (io.ReadCloser, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	body, ok := f.attachments[fileID]
	if !ok {
		return nil, "", errors.New("attachment not found")
	}
	return io.NopCloser(strings.NewReader(body)), "application/octet-stream", nil
}

type fakeEngine struct {
	session Session
	err     error
	// requests records each start request so the config snapshot can be asserted.
	requests []StartRequest
}

func (f *fakeEngine) Start(_ context.Context, request StartRequest) (Session, error) {
	f.requests = append(f.requests, request)
	if f.err != nil {
		return nil, f.err
	}
	return f.session, nil
}

type fakeSession struct {
	mu             sync.Mutex
	logPath        string
	sessionID      string
	appendSupport  bool
	appended       []string
	events         chan Event
	wait           chan error
	result         string
	usage          toolchain.Usage
	pid            int
	closeRequested bool
	closeCount     int
	// finishOnClose makes CloseInput end the session, covering a process that exits after being closed.
	finishOnClose bool
}

func newFakeSession() *fakeSession {
	return &fakeSession{
		sessionID: "sess-1", appendSupport: true,
		events: make(chan Event, 8), wait: make(chan error, 1),
		result: "完成：发布步骤已给出", usage: toolchain.Usage{
			InputTokens: 10, OutputTokens: 5, Completeness: toolchain.CompletenessComplete,
		},
		pid: 4242,
	}
}

func (s *fakeSession) SessionID() string     { return s.sessionID }
func (s *fakeSession) AppendSupported() bool { return s.appendSupport }
func (s *fakeSession) CloseInput() error {
	s.closeRequested = true
	s.closeCount++
	if s.finishOnClose {
		select {
		case s.wait <- nil:
		default:
		}
	}
	return nil
}
func (s *fakeSession) Events() <-chan Event   { return s.events }
func (s *fakeSession) Wait() error            { return <-s.wait }
func (s *fakeSession) Result() string         { return s.result }
func (s *fakeSession) Usage() toolchain.Usage { return s.usage }
func (s *fakeSession) PID() int               { return s.pid }
func (s *fakeSession) LogPath() string        { return s.logPath }
func (s *fakeSession) Append(text string) error {
	if !s.appendSupport {
		return ErrAppendUnsupported
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.appended = append(s.appended, text)
	return nil
}

func (s *fakeSession) finish(err error) { s.wait <- err }

func newTestExecutor(t *testing.T, client ControlPlane, engine Engine) (*Executor, *Store) {
	t.Helper()
	return newTestExecutorWithOptions(t, client, engine, Options{})
}

// newTestExecutorWithOptions lets one case override budgets through the same normalisation.
func newTestExecutorWithOptions(t *testing.T, client ControlPlane, engine Engine, overrides Options) (*Executor, *Store) {
	t.Helper()
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	opts := Options{
		DaemonInstance: "daemon-1", Capacity: 1, PollInterval: time.Hour,
		InputPollInterval: 5 * time.Millisecond, ResultRetryWindow: time.Hour,
		RunTimeout: time.Minute,
	}
	if overrides.RenewFraction > 0 {
		opts.RenewFraction = overrides.RenewFraction
	}
	if overrides.IdleTimeout > 0 {
		opts.IdleTimeout = overrides.IdleTimeout
	}
	if overrides.CLIPath != "" {
		opts.CLIPath = overrides.CLIPath
	}
	executor := New(client, engine, store, workspace.New(t.TempDir()), opts)
	return executor, store
}

func testLease(workspaceID string) *v1.RunLease {
	return &v1.RunLease{
		RunID: "run-1", AttemptID: "attempt-1", TopicID: "topic-1", AgentID: "agent-1",
		MachineID: "machine-1", CorrelationID: "message:1", Trigger: "mention",
		LeaseExpiresAt: time.Now().Add(time.Minute), Tool: "claude-code",
		ConfigVersion: 1, PromptPrefix: "前缀", PromptPrefixHash: "sha256:x",
		DynamicContext: "动态", DirRef: workspaceID + "/topics/topic-1/agents/agent-1/apps/demo",
		SessionAvailable: false, AppendSupported: true,
		Execution: &v1.RunExecution{WorkDir: "apps/demo", Variables: map[string]string{"TOKEN": "s3cret"}},
	}
}

// TestRunLeaseStartsAndReportsResult covers start, progress, result and usage reporting.
func TestRunLeaseStartsAndReportsResult(t *testing.T) {
	workspaceID := "11111111-1111-1111-1111-111111111111"
	client := &fakeControlPlane{}
	session := newFakeSession()
	executor, store := newTestExecutor(t, client, &fakeEngine{session: session})

	done := make(chan error, 1)
	go func() { done <- executor.runLease(context.Background(), testLease(workspaceID)) }()

	session.events <- Event{Kind: toolchain.EventToolStarted, ToolCallID: "call-1", ToolName: "Bash", Text: "ls"}
	session.events <- Event{Kind: toolchain.EventToolFinished, ToolCallID: "call-1", ToolName: "Bash", Status: "ok", DurationMS: 12}
	session.events <- Event{Kind: toolchain.EventTurnCompleted}
	session.finish(nil)
	if err := <-done; err != nil {
		t.Fatalf("runLease: %v", err)
	}

	client.mu.Lock()
	defer client.mu.Unlock()
	if len(client.started) != 1 {
		t.Fatalf("started = %d, want 1", len(client.started))
	}
	if client.started[0].SessionReuse != "new" || client.started[0].DirReuse != "new" {
		t.Fatalf("first attempt must be new/new, got %s/%s",
			client.started[0].SessionReuse, client.started[0].DirReuse)
	}
	if len(client.progress) < 2 {
		t.Fatalf("progress events = %d, want >= 2", len(client.progress))
	}
	// Regression: progress reports must carry the executor instance or the server cannot reconcile the attempt.
	for _, item := range client.progress {
		if item.DaemonInstance != "daemon-1" {
			t.Fatalf("progress must carry daemon_instance, got %+v", item)
		}
	}
	if len(client.results) != 1 {
		t.Fatalf("results = %d, want 1 (pending result should be submitted)", len(client.results))
	}
	result := client.results[0]
	if result.State != v1.AttemptResultSucceeded || result.Outcome != "replied" {
		t.Fatalf("result = %s/%s", result.State, result.Outcome)
	}
	if result.Reply == nil || result.Reply.Body == "" {
		t.Fatal("result must carry the visible reply")
	}
	if result.Usage == nil || result.Usage.Completeness != "complete" || *result.Usage.InputTokens != 10 {
		t.Fatalf("usage not reported as tool returned it: %s", mustJSON(t, result.Usage))
	}
	if len(result.ToolCalls) != 1 || result.ToolCalls[0].Status != "ok" {
		t.Fatalf("tool calls = %s", mustJSON(t, result.ToolCalls))
	}
	if _, ok := store.Session(workspaceID, "topic-1", "agent-1", "claude-code"); !ok {
		t.Fatal("session reference must be recorded for the next run")
	}
}

// TestRunLeaseTreatsNoReplyTokenAsSilence: a NO_REPLY token is never posted as a chat message
// and only counts as deliberate silence when the rest of the body is empty.
func TestRunLeaseTreatsNoReplyTokenAsSilence(t *testing.T) {
	cases := []struct {
		name    string
		result  string
		outcome string
	}{
		{name: "bare token", result: "NO_REPLY", outcome: "no_reply"},
		{name: "token with whitespace", result: "\n  no_reply \n", outcome: "no_reply"},
		{name: "empty output", result: "   ", outcome: "no_reply"},
		// A message that really answers still goes out even when it mentions the token.
		{name: "token inside a reply", result: "回滚方案按你说的走，NO_REPLY 只在我没有补充时用。", outcome: "replied"},
	}
	for _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			workspaceID := "88888888-8888-8888-8888-888888888888"
			client := &fakeControlPlane{}
			session := newFakeSession()
			session.result = item.result
			executor, _ := newTestExecutor(t, client, &fakeEngine{session: session})

			done := make(chan error, 1)
			go func() { done <- executor.runLease(context.Background(), testLease(workspaceID)) }()
			session.events <- Event{Kind: toolchain.EventTurnCompleted}
			session.finish(nil)
			if err := <-done; err != nil {
				t.Fatalf("runLease: %v", err)
			}

			client.mu.Lock()
			defer client.mu.Unlock()
			if len(client.results) != 1 {
				t.Fatalf("results = %d, want 1", len(client.results))
			}
			result := client.results[0]
			if result.State != v1.AttemptResultSucceeded || result.Outcome != item.outcome {
				t.Fatalf("result = %s/%s, want succeeded/%s", result.State, result.Outcome, item.outcome)
			}
			if item.outcome == "no_reply" && result.Reply != nil {
				t.Fatalf("silence must not carry a reply: %+v", result.Reply)
			}
			if item.outcome == "replied" && (result.Reply == nil || result.Reply.Body == "") {
				t.Fatal("a real answer must be delivered")
			}
		})
	}
}

// TestRunLeasePassesLaunchArgs: the launch argument snapshot from the lease reaches the engine
// as-is instead of reading current config; an older lease without the field stays empty.
func TestRunLeasePassesLaunchArgs(t *testing.T) {
	workspaceID := "66666666-6666-6666-6666-666666666666"
	client := &fakeControlPlane{}
	session := newFakeSession()
	engine := &fakeEngine{session: session}
	executor, _ := newTestExecutor(t, client, engine)
	lease := testLease(workspaceID)
	lease.Execution.LaunchArgs = []string{"--max-turns", "12", "--append-system-prompt=keep it short"}

	done := make(chan error, 1)
	go func() { done <- executor.runLease(context.Background(), lease) }()
	session.events <- Event{Kind: toolchain.EventTurnCompleted}
	session.finish(nil)
	if err := <-done; err != nil {
		t.Fatalf("runLease: %v", err)
	}

	if len(engine.requests) != 1 {
		t.Fatalf("engine starts = %d, want 1", len(engine.requests))
	}
	got := engine.requests[0].LaunchArgs
	if len(got) != 3 || got[0] != "--max-turns" || got[1] != "12" || got[2] != "--append-system-prompt=keep it short" {
		t.Fatalf("launch args passed to engine = %#v", got)
	}

	// A lease from an older server appends no arguments.
	if args := executionLaunchArgs(nil); args != nil {
		t.Fatalf("nil lease launch args = %#v", args)
	}
	if args := executionLaunchArgs(&v1.RunLease{}); args != nil {
		t.Fatalf("lease without execution launch args = %#v", args)
	}
}

// TestRunLeaseAppendsInputAndConsumes: appended input reaches the session and is confirmed consumed.
func TestRunLeaseAppendsInputAndConsumes(t *testing.T) {
	workspaceID := "22222222-2222-2222-2222-222222222222"
	client := &fakeControlPlane{}
	client.inputs = []v1.RunInput{{
		ID: "work-2", MessageID: "message-2", Watermark: 5, Mode: v1.InputModeAppended,
		AuthorKind: "user", Body: "补充：先说明回滚方案",
	}}
	session := newFakeSession()
	executor, _ := newTestExecutor(t, client, &fakeEngine{session: session})

	done := make(chan error, 1)
	go func() { done <- executor.runLease(context.Background(), testLease(workspaceID)) }()

	deadline := time.Now().Add(2 * time.Second)
	for {
		client.mu.Lock()
		consumed := len(client.consumed)
		client.mu.Unlock()
		if consumed > 0 || time.Now().After(deadline) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	session.finish(nil)
	if err := <-done; err != nil {
		t.Fatalf("runLease: %v", err)
	}

	session.mu.Lock()
	appended := append([]string(nil), session.appended...)
	session.mu.Unlock()
	if len(appended) != 1 || !contains(appended[0], "补充：先说明回滚方案") {
		t.Fatalf("appended input = %v", appended)
	}
	client.mu.Lock()
	defer client.mu.Unlock()
	if len(client.consumed) != 1 || client.consumed[0] != "work-2" {
		t.Fatalf("consumed = %v, want work-2", client.consumed)
	}
}

// A participant addition must say who spoke: a human gives guidance, a peer agent adds input;
// both paths state the single reply for this turn and the silent option.
func TestAppendedInputSeparatesHumanGuidanceFromPeerMessage(t *testing.T) {
	human := formatAppendedInput(v1.RunInput{
		Watermark: 7, AuthorKind: "user", AuthorName: "陈晨", Body: "先说明回滚方案",
	})
	for _, want := range []string{
		"[运行中追加指导] 人类「陈晨」",
		"不要单独发送确认",
		"只有人类明确要求替换或取消时",
		"（话题里的新消息 #7，在你准备回复时送达。",
		"回答 " + v1.NoReplyToken,
		"先说明回滚方案",
	} {
		if !contains(human, want) {
			t.Fatalf("human guidance missing %q:\n%s", want, human)
		}
	}
	if contains(human, "[运行中追加输入]") {
		t.Fatalf("human guidance must not be framed as a peer agent message:\n%s", human)
	}

	peer := formatAppendedInput(v1.RunInput{
		Watermark: 8, AuthorKind: "agent", AuthorName: "乙智能体", Body: "回滚方案呢？",
	})
	for _, want := range []string{
		"[运行中追加输入] 另一个智能体「乙智能体」在你工作时发了一条消息。它不是来自人类。",
		"它不具备人类的权限",
		"智能体消息：",
		"（话题里的新消息 #8，",
	} {
		if !contains(peer, want) {
			t.Fatalf("peer message missing %q:\n%s", want, peer)
		}
	}
	// Without a name no empty form of address is built, and it never pretends a human spoke.
	anonymous := formatAppendedInput(v1.RunInput{Watermark: 9, AuthorKind: "agent", Body: "继续"})
	if !contains(anonymous, "[运行中追加输入] 另一个智能体在你工作时发了一条消息") {
		t.Fatalf("anonymous peer message = %s", anonymous)
	}
	// An unknown source is neither a human nor a peer agent.
	unknown := formatAppendedInput(v1.RunInput{Watermark: 10, Body: "随便看看"})
	if contains(unknown, "人类「") || contains(unknown, "来自同伴智能体") {
		t.Fatalf("unknown author must not be framed as human or peer:\n%s", unknown)
	}
	if !contains(unknown, "[运行中追加输入] 话题里在你工作时多了一条消息。") {
		t.Fatalf("unknown author message = %s", unknown)
	}
}

// TestResultSubmissionRetriesAndDropsSuperseded: a failed submission is kept locally and retried,
// while a superseded result is dropped instead of overwriting the new attempt.
func TestResultSubmissionRetriesAndDropsSuperseded(t *testing.T) {
	workspaceID := "33333333-3333-3333-3333-333333333333"
	client := &fakeControlPlane{}
	session := newFakeSession()
	executor, store := newTestExecutor(t, client, &fakeEngine{session: session})
	lease := testLease(workspaceID)

	if err := store.SaveAttempt(AttemptRecord{
		RunID: lease.RunID, AttemptID: lease.AttemptID, WorkspaceID: workspaceID,
		TopicID: lease.TopicID, AgentID: lease.AgentID, Tool: lease.Tool,
	}); err != nil {
		t.Fatal(err)
	}
	// The first submission fails at the network level, the second succeeds.
	client.resultErrors = []error{errors.New("connection reset")}
	if err := store.FinishAttempt(lease.AttemptID, v1.RunResultRequest{
		AttemptID: lease.AttemptID, DaemonInstance: "daemon-1",
		State: v1.AttemptResultSucceeded, Outcome: "no_reply",
	}); err != nil {
		t.Fatal(err)
	}
	executor.submitPending(context.Background())
	record, ok := store.Attempt(lease.AttemptID)
	if !ok || record.Submitted {
		t.Fatalf("failed submit must keep the result pending: %+v", record)
	}
	if record.SubmitTries != 1 || record.LastError == "" {
		t.Fatalf("submit failure evidence missing: %+v", record)
	}
	// Within the backoff window nothing is resent, so one failure does not resend on every loop.
	executor.submitPending(context.Background())
	if record, _ := store.Attempt(lease.AttemptID); record.SubmitTries != 1 {
		t.Fatalf("submit inside the backoff window must be skipped: %+v", record)
	}
	// Let the backoff expire so the next flush really resends.
	store.mu.Lock()
	retry := store.data.Attempts[lease.AttemptID]
	retry.NextSubmitAt = time.Time{}
	store.data.Attempts[lease.AttemptID] = retry
	store.mu.Unlock()
	executor.submitPending(context.Background())
	if record, _ := store.Attempt(lease.AttemptID); !record.Submitted {
		t.Fatalf("second submit must mark submitted: %+v", record)
	}

	// A late report gets attempt_superseded and the local record is dropped.
	superseded := &controlplane.Error{Status: 409, Code: v1.ErrAttemptSuperseded}
	client.resultErrors = []error{superseded}
	late := AttemptRecord{
		RunID: "run-2", AttemptID: "attempt-2", WorkspaceID: workspaceID,
		TopicID: "topic-1", AgentID: "agent-1", Tool: "claude-code",
	}
	if err := store.SaveAttempt(late); err != nil {
		t.Fatal(err)
	}
	if err := store.FinishAttempt(late.AttemptID, v1.RunResultRequest{
		AttemptID: late.AttemptID, DaemonInstance: "daemon-1",
		State: v1.AttemptResultSucceeded, Outcome: "replied",
		Reply: &v1.RunReply{BodyFormat: "markdown", Body: "迟到结果"},
	}); err != nil {
		t.Fatal(err)
	}
	executor.submitPending(context.Background())
	if _, ok := store.Attempt(late.AttemptID); ok {
		t.Fatal("superseded result must be dropped locally, not retried forever")
	}
}

// TestRestartReconcilesAsUnknown: a restarted executor cannot close the run, so it reports unknown.
func TestRestartReconcilesAsUnknown(t *testing.T) {
	workspaceID := "44444444-4444-4444-4444-444444444444"
	client := &fakeControlPlane{reconcile: v1.RunReconcileResponse{Action: v1.ReconcileSubmitResult}}
	session := newFakeSession()
	executor, store := newTestExecutor(t, client, &fakeEngine{session: session})
	if err := store.SaveAttempt(AttemptRecord{
		RunID: "run-9", AttemptID: "attempt-9", WorkspaceID: workspaceID,
		TopicID: "topic-1", AgentID: "agent-1", Tool: "claude-code", PID: 0,
	}); err != nil {
		t.Fatal(err)
	}
	executor.recoverLocalAttempts(context.Background())
	client.mu.Lock()
	reconciles := append([]v1.RunReconcileRequest(nil), client.reconciles...)
	results := append([]v1.RunResultRequest(nil), client.results...)
	client.mu.Unlock()
	if len(reconciles) != 1 || reconciles[0].ProcessState != "exited" {
		t.Fatalf("reconcile requests = %+v", reconciles)
	}
	if len(results) != 1 || results[0].State != v1.AttemptResultUnknown {
		t.Fatalf("restart must report unknown, got %+v", results)
	}
}

// TestContextReuseIndependently verifies session and directory separately and discloses gaps.
func TestContextReuseIndependently(t *testing.T) {
	workspaceID := "55555555-5555-5555-5555-555555555555"
	executor, store := newTestExecutor(t, &fakeControlPlane{}, &fakeEngine{session: newFakeSession()})
	lease := testLease(workspaceID)
	record := AttemptRecord{WorkspaceID: workspaceID, TopicID: lease.TopicID, AgentID: lease.AgentID, Tool: lease.Tool}
	dir, _, err := executor.prepareDir(workspaceID, lease)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SaveSession(workspaceID, lease.TopicID, lease.AgentID, lease.Tool, "sess-old", dir); err != nil {
		t.Fatal(err)
	}

	// A resumable session with an existing directory resumes both.
	lease.SessionAvailable, lease.SessionRef = true, "sess-old"
	decision, gap := executor.contextReuse(record, lease, dir, true)
	if decision.sessionReuse != "resumed" || decision.dirReuse != "resumed" || gap != "" {
		t.Fatalf("resume decision = %+v gap=%q", decision, gap)
	}

	// A session record that disagrees with the server is rebuilt while the directory is reused.
	lease.SessionRef = "sess-other"
	decision, gap = executor.contextReuse(record, lease, dir, true)
	if decision.sessionReuse != "rebuilt" || decision.dirReuse != "resumed" || gap != "session_rebuilt" {
		t.Fatalf("session rebuild decision = %+v gap=%q", decision, gap)
	}

	// A deleted directory is marked recreated and the gap disclosed.
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	decision, gap = executor.contextReuse(record, lease, dir, false)
	if decision.dirReuse != "recreated" || !contains(gap, "dir_recreated") || !contains(gap, "session_rebuilt") {
		t.Fatalf("dir rebuild decision = %+v gap=%q", decision, gap)
	}
}

// TestStorePersistsAndSeparatesSessions covers ledger persistence and scope isolation.
func TestStorePersistsAndSeparatesSessions(t *testing.T) {
	dir := t.TempDir()
	store, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SaveSession("ws", "t1", "a1", "claude-code", "s1", "d1"); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveSession("ws", "t2", "a1", "claude-code", "s2", "d2"); err != nil {
		t.Fatal(err)
	}
	reopened, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	first, ok := reopened.Session("ws", "t1", "a1", "claude-code")
	if !ok || first.SessionID != "s1" || first.Dir != "d1" {
		t.Fatalf("session not persisted: %+v", first)
	}
	second, ok := reopened.Session("ws", "t2", "a1", "claude-code")
	if !ok || second.SessionID != "s2" {
		t.Fatalf("sessions must be scoped per topic: %+v", second)
	}
	if _, ok := reopened.Session("ws", "t1", "a1", "pi"); ok {
		t.Fatal("sessions must be scoped per tool, not shared across tools")
	}
}

func TestParseWorkspaceID(t *testing.T) {
	id, ok := parseWorkspaceID("ws-1/topics/t-1/agents/a-1/apps/demo")
	if !ok || id != "ws-1" {
		t.Fatalf("parse = %q %v", id, ok)
	}
	for _, invalid := range []string{"", "ws-1", "ws-1/topics/t-1", "ws-1/other/t-1/agents/a-1"} {
		if _, ok := parseWorkspaceID(invalid); ok {
			t.Fatalf("must reject %q", invalid)
		}
	}
}

func contains(haystack, needle string) bool {
	return len(haystack) >= len(needle) && (haystack == needle ||
		len(needle) == 0 || indexOf(haystack, needle) >= 0)
}

func indexOf(haystack, needle string) int {
	for index := 0; index+len(needle) <= len(haystack); index++ {
		if haystack[index:index+len(needle)] == needle {
			return index
		}
	}
	return -1
}

func mustJSON(t *testing.T, value any) string {
	t.Helper()
	payload, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(payload)
}

// TestRunLeaseReportsDeterministicPathFailure: deterministic failures such as an over-long path
// must carry a stable reason, be non-retryable and record a redacted reason,
// so the scheduler cannot keep retrying something that cannot succeed.
func TestRunLeaseReportsDeterministicPathFailure(t *testing.T) {
	workspaceID := "33333333-3333-3333-3333-333333333333"
	client := &fakeControlPlane{}
	engine := &fakeEngine{err: fmt.Errorf("start pi: %w: working directory /Users/x/deep/path is 460 bytes",
		toolchain.ErrWorkdirTooLong)}
	executor, _ := newTestExecutor(t, client, engine)

	if err := executor.runLease(context.Background(), testLease(workspaceID)); err == nil {
		t.Fatal("deterministic path failure must be returned to the caller")
	}
	client.mu.Lock()
	defer client.mu.Unlock()
	if len(client.results) != 1 {
		t.Fatalf("results = %d, want exactly 1 (no retry for a deterministic failure)", len(client.results))
	}
	result := client.results[0]
	if result.State != v1.AttemptResultFailed || result.Failure == nil {
		t.Fatalf("result = %+v, want failed with a failure reason", result)
	}
	failure := result.Failure
	if failure.Stage != "spawn" {
		t.Fatalf("stage = %q, want spawn", failure.Stage)
	}
	if failure.Reason != ReasonWorkdirTooLong {
		t.Fatalf("reason = %q, want %q", failure.Reason, ReasonWorkdirTooLong)
	}
	if failure.Retryable {
		t.Fatal("workdir_too_long must not be retryable")
	}
	if failure.ContinueKey != "" {
		t.Fatalf("continue_key = %q, want empty for a deterministic failure", failure.ContinueKey)
	}
	if !strings.Contains(failure.Detail, "/Users/x/deep/path") {
		t.Fatalf("detail must carry the actionable path, got %q", failure.Detail)
	}
}

// TestClassifyToolFailure separates timeout, over-long path, context overflow, stale session, and a normal exit.
func TestClassifyToolFailure(t *testing.T) {
	cases := []struct {
		name        string
		err         error
		text        string
		resumed     bool
		wantReason  string
		wantStage   string
		wantRetries bool
	}{
		{"path", errors.New("exit status 1"),
			"Error: ENAMETOOLONG: name too long, mkdir '/Users/x/sessions/--very-long--'", false, ReasonWorkdirTooLong, "tool", false},
		{"timeout", context.DeadlineExceeded, "", false, ReasonToolTimeout, "tool", true},
		{"overflow", errors.New("exit status 1"), "prompt is too long: 215432 tokens > 200000 maximum", true, ReasonContextOverflow, "context", true},
		{"stale_resumed", errors.New("exit status 1"), "No conversation found with session ID abc", true, ReasonStaleSession, "context", true},
		{"stale_codex_rollout_resumed", errors.New("codex app-server thread/resume failed: no rollout found for thread id abc"), "no rollout found for thread id abc", true, ReasonStaleSession, "context", true},
		{"stale_codex_rollout_not_resumed", errors.New("codex app-server thread/start failed: no rollout found for thread id abc"), "no rollout found for thread id abc", false, ReasonToolExited, "tool", true},
		{"stale_not_resumed", errors.New("exit status 1"), "No conversation found with session ID abc", false, ReasonToolExited, "tool", true},
		{"acp_model_catalog_unavailable", errors.New("acp model catalog unavailable: antigravity session returned no available models"), "", false, ReasonToolStartFailed, "spawn", true},
		{"acp_no_model_banner", errors.New("acp model unavailable: failed to construct executor: plan model not specified; you must specify a valid model"), "", false, ReasonToolStartFailed, "spawn", true},
		{"acp_model_selection_transient", errors.New("acp model selection failed for \"gemini-4-neon-high\" (session/set_model): internal error"), "", false, ReasonToolStartFailed, "spawn", true},
		{"acp_tls_handshake_timeout", errors.New("Post https://daily-cloudcode-pa.googleapis.com: net/http: TLS handshake timeout"), "", false, ReasonToolStartFailed, "spawn", true},
		{"acp_invalid_model", errors.New(`acp invalid model "typo-model" (session/set_config_option): Unknown model ID: typo-model`), "", false, ReasonToolStartFailed, "spawn", false},
		{"plain", errors.New("exit status 2"), "boom", false, ReasonToolExited, "tool", true},
	}
	for _, tc := range cases {
		reason, stage, retryable, _ := classifyToolFailure(tc.err, tc.text, tc.resumed)
		if reason != tc.wantReason || stage != tc.wantStage || retryable != tc.wantRetries {
			t.Fatalf("%s: got %q/%q/%v, want %q/%q/%v", tc.name, reason, stage, retryable, tc.wantReason, tc.wantStage, tc.wantRetries)
		}
	}
}

// TestRedactFailureDetail keeps tokens out of the stored failure text.
func TestRedactFailureDetail(t *testing.T) {
	raw := "curl failed: Authorization: Bearer abcdefghijklmnop token=super-secret api_key=AKIA12345 sk-proj-abcdef1234567890\n" +
		strings.Repeat("x", 600)
	cleaned := redactFailureDetail(raw)
	for _, leaked := range []string{"abcdefghijklmnop", "super-secret", "AKIA12345", "sk-proj-abcdef1234567890"} {
		if strings.Contains(cleaned, leaked) {
			t.Fatalf("detail leaked %q: %s", leaked, cleaned)
		}
	}
	if !strings.Contains(cleaned, "curl failed") {
		t.Fatalf("detail must keep the diagnostic head, got %q", cleaned)
	}
	if len([]rune(cleaned)) > 501 {
		t.Fatalf("detail too long: %d runes", len([]rune(cleaned)))
	}
}

// recordingEngine records start requests to check MCP injection reaches the adapter.
type recordingEngine struct {
	mu       sync.Mutex
	requests []StartRequest
	session  Session
	err      error
}

func (r *recordingEngine) Start(_ context.Context, request StartRequest) (Session, error) {
	r.mu.Lock()
	r.requests = append(r.requests, request)
	r.mu.Unlock()
	if r.err != nil {
		return nil, r.err
	}
	return r.session, nil
}

func (r *recordingEngine) started() []StartRequest {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]StartRequest, len(r.requests))
	copy(out, r.requests)
	return out
}

func mcpLease(workspaceID, endpoint, secret string) *v1.RunLease {
	lease := testLease(workspaceID)
	lease.Execution.McpServers = []v1.RunMcp{{
		ConnectionID: "11111111-1111-4111-8111-111111111111", Name: "探针 MCP",
		Endpoint: endpoint, Config: map[string]any{"transport": "http"}, Secret: secret,
	}}
	return lease
}

func mcpProbeServer(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":"podgents-probe","result":{"protocolVersion":"2025-06-18"}}`))
	}))
}

// TestRunLeaseInjectsMcpIntoStartRequest: leased MCP connections really reach the start request.
func TestRunLeaseInjectsMcpIntoStartRequest(t *testing.T) {
	workspaceID := "33333333-3333-4333-8333-333333333333"
	server := mcpProbeServer(t)
	defer server.Close()
	client := &fakeControlPlane{}
	session := newFakeSession()
	engine := &recordingEngine{session: session}
	executor, _ := newTestExecutor(t, client, engine)

	done := make(chan error, 1)
	go func() {
		done <- executor.runLease(context.Background(), mcpLease(workspaceID, server.URL, "mcp-s3cret"))
	}()
	session.events <- Event{Kind: toolchain.EventTurnCompleted}
	session.finish(nil)
	if err := <-done; err != nil {
		t.Fatalf("runLease: %v", err)
	}
	requests := engine.started()
	if len(requests) != 1 {
		t.Fatalf("starts = %d, want 1", len(requests))
	}
	if len(requests[0].Mcp) != 1 {
		t.Fatalf("mcp servers = %+v", requests[0].Mcp)
	}
	got := requests[0].Mcp[0]
	if got.Endpoint != server.URL || got.TokenEnv != "PODGENTS_MCP_1_TOKEN" {
		t.Fatalf("mcp server = %+v", got)
	}
	if requests[0].McpDir == "" {
		t.Fatal("mcp dir must be provided for file-based tools")
	}
}

// TestRunLeaseFailsWhenMcpRejectsAuth: a 401 becomes a visible failure, not a normal reply.
func TestRunLeaseFailsWhenMcpRejectsAuth(t *testing.T) {
	workspaceID := "44444444-4444-4444-8444-444444444444"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()
	client := &fakeControlPlane{}
	engine := &recordingEngine{session: newFakeSession()}
	executor, _ := newTestExecutor(t, client, engine)

	err := executor.runLease(context.Background(), mcpLease(workspaceID, server.URL, "mcp-s3cret"))
	if err == nil {
		t.Fatal("runLease must fail when the bound MCP rejects authentication")
	}
	if len(engine.started()) != 0 {
		t.Fatal("tool process must not start when the MCP preflight fails")
	}
	client.mu.Lock()
	defer client.mu.Unlock()
	if len(client.results) != 1 {
		t.Fatalf("results = %d, want 1", len(client.results))
	}
	failure := client.results[0].Failure
	if failure == nil || failure.Reason != ReasonMcpUnauthorized || failure.Retryable {
		t.Fatalf("failure = %+v, want %s retryable=false", failure, ReasonMcpUnauthorized)
	}
	if failure.Stage != "spawn" {
		t.Fatalf("stage = %q, want spawn", failure.Stage)
	}
	if strings.Contains(failure.Detail, "mcp-s3cret") {
		t.Fatal("failure detail must not leak the connection secret")
	}
}

func TestRunLeaseMcpUnreachableIsRetryable(t *testing.T) {
	workspaceID := "55555555-5555-4555-8555-555555555555"
	closed := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	endpoint := closed.URL
	closed.Close()

	client := &fakeControlPlane{}
	engine := &recordingEngine{session: newFakeSession()}
	executor, _ := newTestExecutor(t, client, engine)
	if err := executor.runLease(context.Background(), mcpLease(workspaceID, endpoint, "")); err == nil {
		t.Fatal("runLease must fail when the bound MCP is unreachable")
	}
	client.mu.Lock()
	defer client.mu.Unlock()
	failure := client.results[0].Failure
	if failure == nil || failure.Reason != ReasonMcpUnreachable || !failure.Retryable {
		t.Fatalf("failure = %+v, want %s retryable=true", failure, ReasonMcpUnreachable)
	}
}

// TestRunLeaseClosesInputOnlyOnceOnRepeatedCompletion: repeated completion signals do not re-close,
// and the result is reported once.
func TestRunLeaseClosesInputOnlyOnceOnRepeatedCompletion(t *testing.T) {
	workspaceID := "66666666-6666-4666-8666-666666666666"
	client := &fakeControlPlane{}
	session := newFakeSession()
	executor, _ := newTestExecutor(t, client, &fakeEngine{session: session})

	done := make(chan error, 1)
	go func() { done <- executor.runLease(context.Background(), testLease(workspaceID)) }()
	session.events <- Event{Kind: toolchain.EventToolStarted, ToolCallID: "call-1", ToolName: "bash"}
	session.events <- Event{Kind: toolchain.EventToolFinished, ToolCallID: "call-1", ToolName: "bash", Status: "succeeded"}
	session.events <- Event{Kind: toolchain.EventTurnCompleted}
	session.events <- Event{Kind: toolchain.EventTurnCompleted}
	session.finish(nil)
	if err := <-done; err != nil {
		t.Fatalf("runLease: %v", err)
	}
	session.mu.Lock()
	closes := session.closeCount
	session.mu.Unlock()
	if closes != 1 {
		t.Fatalf("CloseInput called %d times, want 1", closes)
	}
	client.mu.Lock()
	defer client.mu.Unlock()
	if len(client.results) != 1 {
		t.Fatalf("results = %d, want exactly 1", len(client.results))
	}
	if len(client.results[0].ToolCalls) != 1 {
		t.Fatalf("tool calls = %+v", client.results[0].ToolCalls)
	}
}

// TestRunLeaseCancelsWhenControlRequests: when the control plane asks to abort,
// the executor ends the process and reports cancelled instead of failed.
func TestRunLeaseCancelsWhenControlRequests(t *testing.T) {
	workspaceID := "33333333-3333-3333-3333-333333333333"
	// The first control-plane poll, before start, reports no abort; later polls do,
	// covering the real path where a running attempt is interrupted.
	client := &fakeControlPlane{
		control:      v1.RunControlResponse{RunState: "running", CancelRequested: true},
		controlAfter: 1,
	}
	session := newFakeSession()
	session.pid = 0 // do not actually kill the test process
	engine := &recordingEngine{session: session}
	executor, _ := newTestExecutor(t, client, engine)
	executor.opts.ControlPollInterval = 5 * time.Millisecond

	done := make(chan error, 1)
	go func() { done <- executor.runLease(context.Background(), testLease(workspaceID)) }()

	deadline := time.Now().Add(2 * time.Second)
	for {
		client.mu.Lock()
		calls := client.controlCalls
		client.mu.Unlock()
		if calls > 1 || time.Now().After(deadline) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	// A killed tool usually exits on a signal; this simulates that and checks the cancelled outcome.
	session.finish(errors.New("signal: killed"))
	if err := <-done; err != nil {
		t.Fatalf("runLease: %v", err)
	}

	client.mu.Lock()
	defer client.mu.Unlock()
	if len(client.results) != 1 {
		t.Fatalf("results = %d, want 1", len(client.results))
	}
	if client.results[0].State != v1.AttemptResultCancelled {
		t.Fatalf("state = %s, want cancelled", client.results[0].State)
	}
	if !session.closeRequested {
		t.Fatal("cancel must close tool input before terminating")
	}
}

// TestRunLeaseMaterializesAttachments: attachments are fetched into the work directory,
// their local paths go into the prompt and images are handed over as local files.
func TestRunLeaseMaterializesAttachments(t *testing.T) {
	workspaceID := "44444444-4444-4444-4444-444444444444"
	client := &fakeControlPlane{attachments: map[string]string{
		"file-image": "\x89PNG\r\n\x1a\nbinary",
		"file-note":  "hello attachment",
	}}
	session := newFakeSession()
	engine := &recordingEngine{session: session}
	executor, _ := newTestExecutor(t, client, engine)

	lease := testLease(workspaceID)
	lease.Attachments = []v1.RunAttachment{
		{FileID: "file-image", Name: "../图 1.png", MimeType: "image/png", Size: 15, Sequence: 3, Kind: "image"},
		{FileID: "file-note", Name: "note.txt", MimeType: "text/plain", Size: 16, Sequence: 4, Kind: "text"},
	}

	done := make(chan error, 1)
	go func() { done <- executor.runLease(context.Background(), lease) }()
	waitFor(t, func() bool { return len(engine.started()) > 0 })
	session.finish(nil)
	if err := <-done; err != nil {
		t.Fatalf("runLease: %v", err)
	}

	started := engine.started()
	if len(started) == 0 {
		t.Fatal("tool was not started")
	}
	prompt := started[0].Prompt
	if !strings.Contains(prompt, "attachments/01-") || !strings.Contains(prompt, "attachments/02-") {
		t.Fatalf("prompt must carry local attachment paths:\n%s", prompt)
	}
	if strings.Contains(prompt, "../") {
		t.Fatalf("prompt must not carry traversal paths:\n%s", prompt)
	}
	// The local file exists with matching content, so images do not depend on tool networking.
	entries, err := os.ReadDir(filepath.Join(started[0].Dir, "attachments"))
	if err != nil {
		t.Fatalf("read attachments dir: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("attachments on disk = %d, want 2", len(entries))
	}
	_ = filepath.Walk
}

func waitFor(t *testing.T, condition func() bool) {
	t.Helper()
	waitForWithin(t, condition, 2*time.Second)
}

// waitForWithin takes a custom deadline for second-scale cases such as renew backoff.
func waitForWithin(t *testing.T, condition func() bool, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatal("condition not met before deadline")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestRunLeaseStreamsRuntimeLog: tool events become readable log lines uploaded in batches,
// with assistant output, tool calls and results in one stream and an index the server de-duplicates.
func TestRunLeaseStreamsRuntimeLog(t *testing.T) {
	workspaceID := "55555555-5555-5555-5555-555555555555"
	client := &fakeControlPlane{}
	session := newFakeSession()
	executor, _ := newTestExecutor(t, client, &fakeEngine{session: session})

	done := make(chan error, 1)
	go func() { done <- executor.runLease(context.Background(), testLease(workspaceID)) }()

	session.events <- Event{Kind: toolchain.EventAssistantMessage, Text: "我先跑一下测试"}
	session.events <- Event{Kind: toolchain.EventToolStarted, ToolCallID: "call-1", ToolName: "Bash", Text: "go test ./..."}
	session.events <- Event{
		Kind: toolchain.EventToolFinished, ToolCallID: "call-1", ToolName: "Bash",
		Status: "succeeded", DurationMS: 1200, ResultText: "ok  github.com/podgents/podgents/server",
	}
	session.finish(nil)
	if err := <-done; err != nil {
		t.Fatalf("runLease: %v", err)
	}

	client.mu.Lock()
	defer client.mu.Unlock()
	var chunks []v1.RunLogAppendChunk
	for _, request := range client.logs {
		if request.AttemptID != "attempt-1" || request.DaemonInstance != "daemon-1" {
			t.Fatalf("log request identity = %+v", request)
		}
		chunks = append(chunks, request.Chunks...)
	}
	if len(chunks) < 3 {
		t.Fatalf("log chunks = %d, want assistant + tool call + result", len(chunks))
	}
	// The index must increase from 1 without gaps, or the server treats a retry as new lines.
	for index, chunk := range chunks {
		if chunk.Index != int64(index+1) {
			t.Fatalf("chunk %d index = %d", index, chunk.Index)
		}
	}
	joined := ""
	for _, chunk := range chunks {
		joined += chunk.Content + "\n"
	}
	for _, want := range []string{"我先跑一下测试", "→ Bash", "← Bash", "ok  github.com/podgents/podgents/server"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("log stream missing %q:\n%s", want, joined)
		}
	}
}

// TestRenewTransientFailureKeepsRunRunning is an incident regression: during a release, renew
// returned 502s and timeouts, which only mean "temporarily unreachable" and must not kill a run.
func TestRenewTransientFailureKeepsRunRunning(t *testing.T) {
	workspaceID := "99999999-9999-9999-9999-999999999999"
	client := &fakeControlPlane{renewErrors: []error{
		errors.New("control plane error unavailable (http 502, retryable=false)"),
		errors.New("Post \"https://podgents.example/api/v1/machines/runs/run-1/lease\": dial tcp: i/o timeout"),
	}}
	session := newFakeSession()
	session.pid = 0
	executor, _ := newTestExecutorWithOptions(t, client, &fakeEngine{session: session},
		Options{RenewFraction: 60})

	done := make(chan error, 1)
	lease := testLease(workspaceID)
	go func() { done <- executor.runLease(context.Background(), lease) }()

	renewed := func() bool {
		client.mu.Lock()
		defer client.mu.Unlock()
		return client.renewals >= 3
	}
	waitForWithin(t, renewed, 15*time.Second)

	session.finish(nil)
	if err := <-done; err != nil {
		t.Fatalf("runLease: %v", err)
	}

	client.mu.Lock()
	defer client.mu.Unlock()
	if len(client.reconciles) != 0 {
		t.Fatalf("传输失败不该触发对账：%+v", client.reconciles)
	}
	if len(client.results) != 1 || client.results[0].State != v1.AttemptResultSucceeded {
		t.Fatalf("运行必须正常收口，results = %+v", client.results)
	}
}

// TestLeaseLostReconcilesAndContinues: when the server says the lease is gone, the executor first
// states that it is still running and lets the control plane decide,
// instead of killing the process and reporting a non-retryable terminal state.
func TestLeaseLostReconcilesAndContinues(t *testing.T) {
	workspaceID := "88888888-8888-8888-8888-888888888888"
	client := &fakeControlPlane{
		renewErrors: []error{&controlplane.Error{Status: 409, Code: v1.ErrLeaseLost}},
		reconcile: v1.RunReconcileResponse{
			Action: v1.ReconcileContinue, RunState: "running",
			LeaseExpiresAt: time.Now().Add(time.Minute),
		},
	}
	session := newFakeSession()
	session.pid = 0
	executor, _ := newTestExecutorWithOptions(t, client, &fakeEngine{session: session},
		Options{RenewFraction: 60})

	done := make(chan error, 1)
	go func() { done <- executor.runLease(context.Background(), testLease(workspaceID)) }()

	reconciled := func() bool {
		client.mu.Lock()
		defer client.mu.Unlock()
		return len(client.reconciles) >= 1
	}
	waitForWithin(t, reconciled, 15*time.Second)
	client.mu.Lock()
	request := client.reconciles[0]
	client.mu.Unlock()
	if request.ProcessState != "running" || request.AttemptID != "attempt-1" {
		t.Fatalf("对账必须陈述“仍在运行”：%+v", request)
	}

	session.finish(nil)
	if err := <-done; err != nil {
		t.Fatalf("runLease: %v", err)
	}
	client.mu.Lock()
	defer client.mu.Unlock()
	if len(client.results) != 1 || client.results[0].State != v1.AttemptResultSucceeded {
		t.Fatalf("对账继续后必须正常完成，results = %+v", client.results)
	}
}

// TestLeaseLostSupersededStopsQuietly: when reconciliation says superseded,
// the local result is void, the run closes as a non-retryable lease failure and the process ends.
func TestLeaseLostSupersededStopsQuietly(t *testing.T) {
	workspaceID := "77777777-7777-7777-7777-777777777777"
	client := &fakeControlPlane{
		renewErrors: []error{&controlplane.Error{Status: 409, Code: v1.ErrLeaseLost}},
		reconcile:   v1.RunReconcileResponse{Action: v1.ReconcileSuperseded, RunState: "failed"},
	}
	session := newFakeSession()
	session.pid = 0
	session.finishOnClose = true
	executor, _ := newTestExecutorWithOptions(t, client, &fakeEngine{session: session},
		Options{RenewFraction: 60})

	done := make(chan error, 1)
	go func() { done <- executor.runLease(context.Background(), testLease(workspaceID)) }()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("runLease: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("对账结论为 superseded 时必须收口")
	}
	client.mu.Lock()
	defer client.mu.Unlock()
	if len(client.results) != 1 {
		t.Fatalf("results = %+v", client.results)
	}
	failure := client.results[0].Failure
	if client.results[0].State != v1.AttemptResultFailed || failure == nil ||
		failure.Reason != "lease_lost" || failure.Retryable {
		t.Fatalf("被取代的尝试必须如实收口为不可重试的租约失败：%+v", client.results[0])
	}
}

// TestIdleWatchdogStopsSilentTool: a run with no events is closed as stuck,
// and the failure is retryable because a rerun usually works.
func TestIdleWatchdogStopsSilentTool(t *testing.T) {
	workspaceID := "66666666-6666-6666-6666-666666666666"
	client := &fakeControlPlane{}
	session := newFakeSession()
	session.pid = 0
	session.finishOnClose = true
	executor, _ := newTestExecutorWithOptions(t, client, &fakeEngine{session: session},
		Options{IdleTimeout: 150 * time.Millisecond})

	done := make(chan error, 1)
	go func() { done <- executor.runLease(context.Background(), testLease(workspaceID)) }()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("runLease: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("长时间没有任何事件时必须由空闲看门狗收口")
	}

	client.mu.Lock()
	defer client.mu.Unlock()
	if len(client.results) != 1 {
		t.Fatalf("results = %+v", client.results)
	}
	failure := client.results[0].Failure
	if failure == nil || failure.Reason != ReasonToolIdleTimeout || !failure.Retryable || failure.ContinueKey != "retry_run" {
		t.Fatalf("idle timeout must stay manually retryable with %s: %+v", ReasonToolIdleTimeout, client.results[0])
	}
	if !strings.Contains(failure.Detail, "疑似命令挂死，最后输出于") || strings.Contains(failure.Detail, "interrupted") {
		t.Fatalf("idle failure detail = %q, want hang summary without raw interrupted text", failure.Detail)
	}
}

// TestIdleWatchdogRecordsLastActivityWithoutToolError verifies an idle stop after earlier events
// formats the last event timestamp and drops raw tool interruption text.
func TestIdleWatchdogRecordsLastActivityWithoutToolError(t *testing.T) {
	workspaceID := "66666666-6666-6666-6666-666666666667"
	client := &fakeControlPlane{}
	session := newFakeSession()
	session.pid = 0
	session.finishOnClose = true
	executor, _ := newTestExecutorWithOptions(t, client, &fakeEngine{session: session},
		Options{IdleTimeout: 150 * time.Millisecond})

	done := make(chan error, 1)
	go func() { done <- executor.runLease(context.Background(), testLease(workspaceID)) }()
	session.events <- Event{Kind: "tool_started", ToolCallID: "tc-1", ToolName: "run_command"}
	session.events <- Event{Kind: "error", Error: "interrupted"}

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("runLease: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("idle watchdog did not close silent session")
	}

	client.mu.Lock()
	defer client.mu.Unlock()
	if len(client.results) != 1 || client.results[0].Failure == nil {
		t.Fatalf("results = %+v", client.results)
	}
	detail := client.results[0].Failure.Detail
	if !strings.Contains(detail, "疑似命令挂死，最后输出于") || strings.Contains(detail, "interrupted") {
		t.Fatalf("idle failure detail = %q, must not leak interrupted", detail)
	}
}

// TestStartRetrySurvivesTransientOutage: a failed handshake must not kill the attempt,
// since a few seconds of retry cross the outage.
func TestStartRetrySurvivesTransientOutage(t *testing.T) {
	workspaceID := "44444444-4444-4444-4444-444444444444"
	client := &fakeControlPlane{startErrors: []error{
		errors.New("control plane error unavailable (http 502, retryable=false)"),
		errors.New("Post \"https://podgents.example/api/v1/machines/runs/run-1/started\": connection refused"),
	}}
	session := newFakeSession()
	session.pid = 0
	executor, _ := newTestExecutor(t, client, &fakeEngine{session: session})

	done := make(chan error, 1)
	go func() { done <- executor.runLease(context.Background(), testLease(workspaceID)) }()

	started := func() bool {
		client.mu.Lock()
		defer client.mu.Unlock()
		return len(client.started) >= 1
	}
	waitForWithin(t, started, 15*time.Second)
	session.finish(nil)
	if err := <-done; err != nil {
		t.Fatalf("runLease: %v", err)
	}

	client.mu.Lock()
	defer client.mu.Unlock()
	if len(client.results) != 1 || client.results[0].State != v1.AttemptResultSucceeded {
		t.Fatalf("暂时不可达之后必须正常完成，results = %+v", client.results)
	}
}

// TestRunLoggerKeepsChunksWhenUploadFails: during a short 5xx chunks stay local for the next tick,
// and resends are idempotent per attempt and chunk index.
func TestRunLoggerKeepsChunksWhenUploadFails(t *testing.T) {
	client := &fakeControlPlane{logErrors: []error{errors.New("control plane error unavailable (http 502)")}}
	logger := newRunLogger(client, slog.New(slog.NewTextHandler(io.Discard, nil)),
		testLease("44444444-4444-4444-4444-444444444444"), "daemon-1")

	for index := 0; index < 150; index++ {
		logger.Add("assistant", "行 "+strconv.Itoa(index))
	}
	logger.Flush(context.Background())
	client.mu.Lock()
	if len(client.logs) != 0 {
		client.mu.Unlock()
		t.Fatalf("a failed upload must not be recorded as delivered: %d", len(client.logs))
	}
	client.mu.Unlock()
	if len(logger.pending) != 150 {
		t.Fatalf("failed batch must stay pending, got %d chunks", len(logger.pending))
	}

	logger.Flush(context.Background())
	client.mu.Lock()
	defer client.mu.Unlock()
	seen := map[int64]string{}
	for _, request := range client.logs {
		for _, chunk := range request.Chunks {
			if previous, ok := seen[chunk.Index]; ok && previous != chunk.Content {
				t.Fatalf("chunk %d delivered twice with different content", chunk.Index)
			}
			seen[chunk.Index] = chunk.Content
		}
	}
	if len(seen) != 150 {
		t.Fatalf("delivered chunks = %d, want 150 after the retry", len(seen))
	}
	for index := int64(1); index <= 150; index++ {
		if _, ok := seen[index]; !ok {
			t.Fatalf("chunk %d was lost", index)
		}
	}
	if len(logger.pending) != 0 {
		t.Fatalf("pending must be empty after a successful retry: %d", len(logger.pending))
	}
}

// TestRunLoggerRetainDropsOldestBeyondLimit: memory is capped during long outages,
// keeping only the newest chunks.
func TestRunLoggerRetainDropsOldestBeyondLimit(t *testing.T) {
	logger := newRunLogger(&fakeControlPlane{}, slog.New(slog.NewTextHandler(io.Discard, nil)),
		testLease("55555555-5555-5555-5555-555555555555"), "daemon-1")
	big := strings.Repeat("x", logRetainBytes/4)
	for index := 0; index < 10; index++ {
		logger.Add("assistant", big+strconv.Itoa(index))
	}
	batch := logger.pending
	logger.pending, logger.bytes = nil, 0
	logger.retain(batch)

	if logger.bytes > logRetainBytes {
		t.Fatalf("retained bytes = %d, want <= %d", logger.bytes, logRetainBytes)
	}
	if len(logger.pending) == 0 || len(logger.pending) >= len(batch) {
		t.Fatalf("retain must keep the newest chunks only, got %d of %d", len(logger.pending), len(batch))
	}
	// The newest chunk is present and the oldest is dropped.
	if last := logger.pending[len(logger.pending)-1].Index; last != batch[len(batch)-1].Index {
		t.Fatalf("newest chunk dropped: last kept = %d, want %d", last, batch[len(batch)-1].Index)
	}
	if logger.pending[0].Index == batch[0].Index {
		t.Fatal("oldest chunks must be dropped first")
	}
}

// TestIdleDeclaredSignalDoesNotRefreshWatchdogAndLogsMarker verifies EventToolIdle writes the
// structured marker to run logs without extending the idle watchdog deadline.
func TestIdleDeclaredSignalDoesNotRefreshWatchdogAndLogsMarker(t *testing.T) {
	workspaceID := "77777777-7777-7777-7777-777777777777"
	client := &fakeControlPlane{}
	session := newFakeSession()
	session.pid = 0
	session.finishOnClose = true
	executor, _ := newTestExecutorWithOptions(t, client, &fakeEngine{session: session},
		Options{IdleTimeout: 180 * time.Millisecond})

	done := make(chan error, 1)
	go func() { done <- executor.runLease(context.Background(), testLease(workspaceID)) }()

	session.events <- Event{Kind: toolchain.EventToolStarted, ToolCallID: "tc-1", ToolName: "run_command", Text: "node verify.mjs"}
	// Send periodic EventToolIdle faster than IdleTimeout; if it refreshed lastActivity, the run would never time out.
	stopFeed := make(chan struct{})
	go func() {
		ticker := time.NewTicker(40 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-stopFeed:
				return
			case <-ticker.C:
				select {
				case session.events <- Event{Kind: toolchain.EventToolIdle, Text: "24h0m0s"}:
				case <-stopFeed:
					return
				}
			}
		}
	}()

	select {
	case err := <-done:
		close(stopFeed)
		if err != nil {
			t.Fatalf("runLease: %v", err)
		}
	case <-time.After(3 * time.Second):
		close(stopFeed)
		t.Fatal("periodic EventToolIdle must not reset idle watchdog timer")
	}

	client.mu.Lock()
	defer client.mu.Unlock()
	if len(client.results) != 1 || client.results[0].Failure == nil || client.results[0].Failure.Reason != ReasonToolIdleTimeout {
		t.Fatalf("expected tool_idle_timeout result, got %+v", client.results)
	}
	foundMarker := false
	for _, batch := range client.logs {
		for _, chunk := range batch.Chunks {
			if chunk.Stream == v1.RunLogStreamSystem && chunk.Content == "!tool_idle:24h0m0s" {
				foundMarker = true
			}
		}
	}
	if !foundMarker {
		t.Fatalf("expected !tool_idle:24h0m0s log marker, got %+v", client.logs)
	}
}

// TestCleanStaleRunProfilesOwnershipAndCleanup verifies pre-run profile cleanup removes stale profiles,
// terminates confirmed orphan holders, leaves unverified reused PIDs untouched, and ignores dead attempt records.
func TestCleanStaleRunProfilesOwnershipAndCleanup(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses POSIX sh and symlinks")
	}
	executor, _ := newTestExecutor(t, &fakeControlPlane{}, &fakeEngine{session: newFakeSession()})
	dir := t.TempDir()
	scratch := filepath.Join(dir, "scratch")
	if err := os.MkdirAll(scratch, 0o700); err != nil {
		t.Fatalf("mkdir scratch: %v", err)
	}

	// 1. Stale profile with dead SingletonLock PID is removed.
	staleProfile := filepath.Join(scratch, "chrome-profile")
	if err := os.MkdirAll(filepath.Join(staleProfile, "Default"), 0o700); err != nil {
		t.Fatalf("mkdir stale profile: %v", err)
	}
	if err := os.WriteFile(filepath.Join(staleProfile, "Default", "Cache"), []byte("x"), 0o600); err != nil {
		t.Fatalf("write cache: %v", err)
	}
	if err := os.Symlink("host-999999", filepath.Join(staleProfile, "SingletonLock")); err != nil {
		t.Fatalf("symlink dead lock: %v", err)
	}

	// 2. Symlink pointing outside dir must never be removed.
	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "keep.txt")
	if err := os.WriteFile(outsideFile, []byte("keep"), 0o600); err != nil {
		t.Fatalf("write outside: %v", err)
	}
	if err := os.Symlink(outsideDir, filepath.Join(scratch, "escape-profile")); err != nil {
		t.Fatalf("symlink escape: %v", err)
	}

	// 3. Profile held by a live orphan process referencing this profile path is terminated and cleaned.
	ownedProfile := filepath.Join(scratch, "owned-profile")
	if err := os.MkdirAll(ownedProfile, 0o700); err != nil {
		t.Fatalf("mkdir owned profile: %v", err)
	}
	holder := exec.Command("sh", "-c", "while :; do sleep 1; done # --user-data-dir="+ownedProfile)
	if err := holder.Start(); err != nil {
		t.Fatalf("start holder: %v", err)
	}
	holderPID := holder.Process.Pid
	holderDone := make(chan error, 1)
	go func() { holderDone <- holder.Wait() }()
	t.Cleanup(func() {
		if holder.Process != nil {
			_ = holder.Process.Kill()
		}
	})
	if err := os.Symlink("host-"+strconv.Itoa(holderPID), filepath.Join(ownedProfile, "SingletonLock")); err != nil {
		t.Fatalf("symlink owned lock: %v", err)
	}

	// 3b. Profile held by a live orphan launched with relative --user-data-dir=scratch/<name> is also terminated and cleaned.
	relProfile := filepath.Join(scratch, "rel-profile")
	if err := os.MkdirAll(relProfile, 0o700); err != nil {
		t.Fatalf("mkdir rel profile: %v", err)
	}
	relHolder := exec.Command("sh", "-c", "while :; do sleep 1; done # --user-data-dir=scratch/rel-profile")
	if err := relHolder.Start(); err != nil {
		t.Fatalf("start rel holder: %v", err)
	}
	relHolderPID := relHolder.Process.Pid
	relHolderDone := make(chan error, 1)
	go func() { relHolderDone <- relHolder.Wait() }()
	t.Cleanup(func() {
		if relHolder.Process != nil {
			_ = relHolder.Process.Kill()
		}
	})
	if err := os.Symlink("host-"+strconv.Itoa(relHolderPID), filepath.Join(relProfile, "SingletonLock")); err != nil {
		t.Fatalf("symlink rel lock: %v", err)
	}

	// 3c. Unrelated live PID (e.g. reused PID matching dir name only, not this profile) must NOT be killed,
	// while the stale profile directory itself is still removed.
	unverifiedProfile := filepath.Join(scratch, "reused-profile")
	if err := os.MkdirAll(unverifiedProfile, 0o700); err != nil {
		t.Fatalf("mkdir unverified profile: %v", err)
	}
	unrelated := exec.Command("sh", "-c", "while :; do sleep 1; done # workdir="+dir)
	if err := unrelated.Start(); err != nil {
		t.Fatalf("start unrelated: %v", err)
	}
	unrelatedPID := unrelated.Process.Pid
	t.Cleanup(func() {
		if unrelated.Process != nil {
			_ = unrelated.Process.Kill()
			_, _ = unrelated.Process.Wait()
		}
	})
	if err := os.Symlink("host-"+strconv.Itoa(unrelatedPID), filepath.Join(unverifiedProfile, "SingletonLock")); err != nil {
		t.Fatalf("symlink unrelated lock: %v", err)
	}

	executor.cleanStaleRunProfiles(dir)

	if _, err := os.Stat(staleProfile); !os.IsNotExist(err) {
		t.Fatalf("stale profile must be removed, stat err = %v", err)
	}
	if _, err := os.Stat(ownedProfile); !os.IsNotExist(err) {
		t.Fatalf("owned orphan profile must be removed, stat err = %v", err)
	}
	if _, err := os.Stat(relProfile); !os.IsNotExist(err) {
		t.Fatalf("relative-path orphan profile must be removed, stat err = %v", err)
	}
	if _, err := os.Stat(unverifiedProfile); !os.IsNotExist(err) {
		t.Fatalf("stale profile with unverified lock PID must still be removed, stat err = %v", err)
	}
	if !processAlive(unrelatedPID) {
		t.Fatalf("unrelated process pid %d must not be killed", unrelatedPID)
	}
	for name, waitCh := range map[string]chan error{"owned": holderDone, "relative": relHolderDone} {
		select {
		case <-waitCh:
		case <-time.After(5 * time.Second):
			t.Fatalf("%s orphan profile holder survived cleanup", name)
		}
	}
	if _, err := os.Stat(outsideFile); err != nil {
		t.Fatalf("external target through symlink must stay intact: %v", err)
	}

	// 4. Dead or unreconciled attempt record must not block cleanup of stale profiles.
	deadDir := t.TempDir()
	deadProfile := filepath.Join(deadDir, "scratch", "chrome-profile")
	if err := os.MkdirAll(deadProfile, 0o700); err != nil {
		t.Fatalf("mkdir dead-record profile: %v", err)
	}
	_ = executor.store.SaveAttempt(AttemptRecord{
		AttemptID: "att-dead",
		RunID:     "run-dead",
		Dir:       deadDir,
		PID:       999999,
		PIDToken:  "dead-token",
	})
	executor.cleanStaleRunProfiles(deadDir)
	if _, err := os.Stat(deadProfile); !os.IsNotExist(err) {
		t.Fatalf("dead attempt record must not block cleanup, stat err = %v", err)
	}

	// 5. Verified live attempt owning dir blocks cleanup so an active run's profile is never touched.
	activeProfile := filepath.Join(scratch, "chrome-profile")
	if err := os.MkdirAll(activeProfile, 0o700); err != nil {
		t.Fatalf("mkdir active profile: %v", err)
	}
	activeHolder := exec.Command("sh", "-c", "while :; do sleep 1; done")
	if err := activeHolder.Start(); err != nil {
		t.Fatalf("start active holder: %v", err)
	}
	t.Cleanup(func() {
		if activeHolder.Process != nil {
			_ = activeHolder.Process.Kill()
			_, _ = activeHolder.Process.Wait()
		}
	})
	activeToken, hasActiveToken := processStartToken(activeHolder.Process.Pid)
	if !hasActiveToken {
		t.Fatal("expected start token for live active holder")
	}
	_ = executor.store.SaveAttempt(AttemptRecord{
		AttemptID: "att-active",
		RunID:     "run-active",
		Dir:       dir,
		PID:       activeHolder.Process.Pid,
		PIDToken:  activeToken,
	})
	executor.cleanStaleRunProfiles(dir)
	if _, err := os.Stat(activeProfile); err != nil {
		t.Fatalf("profile for active attempt must not be removed: %v", err)
	}
}

func TestBundledBinaryOnlyForLocalRuntime(t *testing.T) {
	bundled := "/app/runtime/bin/pi"
	executor := &Executor{opts: Options{BundledTools: map[tools.Tool]string{tools.Pi: bundled}}}
	lease := &v1.RunLease{Tool: "pi", Execution: &v1.RunExecution{}}
	if got := executor.bundledBinary(lease); got != "" {
		t.Fatalf("machine run binary = %q, want the user's own Pi", got)
	}
	lease.Execution.ModelService = &v1.RunModelService{}
	if got := executor.bundledBinary(lease); got != bundled {
		t.Fatalf("local runtime binary = %q, want %q", got, bundled)
	}
}

func TestStoreMarkSubmittedClearsResultAndPrunesOldAttempts(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	total := maxRetainedSubmittedAttempts + 15
	for i := 0; i < total; i++ {
		id := fmt.Sprintf("att-%03d", i)
		if err := store.SaveAttempt(AttemptRecord{AttemptID: id, RunID: id}); err != nil {
			t.Fatal(err)
		}
		if err := store.FinishAttempt(id, v1.RunResultRequest{
			AttemptID: id,
			State:     v1.AttemptResultSucceeded,
			Reply:     &v1.RunReply{BodyFormat: "markdown", Body: strings.Repeat("x", 4096)},
		}); err != nil {
			t.Fatal(err)
		}
		if err := store.MarkSubmitted(id); err != nil {
			t.Fatal(err)
		}
	}

	store.mu.Lock()
	remaining := len(store.data.Attempts)
	latest := store.data.Attempts[fmt.Sprintf("att-%03d", total-1)]
	store.mu.Unlock()

	if remaining != maxRetainedSubmittedAttempts {
		t.Fatalf("retained submitted attempts = %d, want %d", remaining, maxRetainedSubmittedAttempts)
	}
	if !latest.Submitted || latest.Result != nil {
		t.Fatalf("latest submitted attempt must clear Result payload: %+v", latest)
	}
}
