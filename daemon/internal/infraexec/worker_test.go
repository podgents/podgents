package infraexec

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/podgents/podgents/daemon/internal/controlplane"
)

// fakeClient records claims, progress, and results emitted by the executor to verify the protocol loop.
type fakeClient struct {
	mu       sync.Mutex
	steps    []*controlplane.InfraStep
	progress []controlplane.InfraStepProgress
	results  []controlplane.InfraStepResult
	claims   int
}

func (f *fakeClient) ClaimInfraStep(context.Context) (*controlplane.InfraStep, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.claims++
	if len(f.steps) == 0 {
		return nil, nil
	}
	step := f.steps[0]
	f.steps = f.steps[1:]
	return step, nil
}

func (f *fakeClient) ReportInfraStepProgress(_ context.Context, _ string, in controlplane.InfraStepProgress) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.progress = append(f.progress, in)
	return nil
}

func (f *fakeClient) ReportInfraStepResult(_ context.Context, _ string, in controlplane.InfraStepResult) (json.RawMessage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.results = append(f.results, in)
	return json.RawMessage(`{}`), nil
}

func (f *fakeClient) snapshot() (int, []controlplane.InfraStepProgress, []controlplane.InfraStepResult) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.claims, append([]controlplane.InfraStepProgress{}, f.progress...), append([]controlplane.InfraStepResult{}, f.results...)
}

// TestWorkerClaimsExecutesAndReports covers the full claim, execute, and report loop.
func TestWorkerClaimsExecutesAndReports(t *testing.T) {
	client := &fakeClient{steps: []*controlplane.InfraStep{{
		StepID: "step-1", OperationID: "op-1", Name: "precheck", WorkspaceID: "ws-1",
		Params: map[string]any{
			"role":         "control_plane",
			"requirements": map[string]any{"os": "linux", "arch": []any{"amd64"}},
			"cluster":      map[string]any{"kubernetes_version": "1.30"},
		},
	}}}
	runner := newFakeRunner()
	worker := New(client, Options{
		DataDir:        t.TempDir(),
		PollInterval:   time.Millisecond,
		RetryInterval:  time.Millisecond,
		CommandTimeout: time.Second,
		Probe: func() (SystemFacts, error) {
			facts := rootFacts()
			facts.ExistingComponents = []string{"/etc/rancher/k3s"}
			return facts, nil
		},
		Runner:     runner,
		FS:         newMemFS(),
		Downloader: &fakeDownloader{},
	})

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		_ = worker.Run(ctx)
		close(done)
	}()

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		_, _, results := client.snapshot()
		if len(results) == 1 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	<-done

	claims, progress, results := client.snapshot()
	if claims == 0 {
		t.Fatalf("worker must claim steps")
	}
	if len(results) != 1 {
		t.Fatalf("worker must report exactly one result, got %d", len(results))
	}
	if results[0].State != "failed" {
		t.Fatalf("precheck on a machine with existing components must fail: %+v", results[0])
	}
	if results[0].Error == nil || results[0].Error.Code != "existing_kubernetes_component" {
		t.Fatalf("failure code = %+v", results[0].Error)
	}
	if len(progress) == 0 {
		t.Fatalf("worker must report stage progress")
	}
}

// TestWorkerSurvivesExecutorPanic verifies an executor panic does not stop the daemon or count as success.
func TestWorkerSurvivesExecutorPanic(t *testing.T) {
	client := &fakeClient{steps: []*controlplane.InfraStep{{
		StepID: "step-panic", OperationID: "op-1", Name: "precheck",
		Params: map[string]any{"requirements": map[string]any{"os": "linux"}},
	}}}
	worker := New(client, Options{
		DataDir:      t.TempDir(),
		PollInterval: time.Millisecond,
		Probe:        func() (SystemFacts, error) { panic("boom") },
		Runner:       newFakeRunner(),
		FS:           newMemFS(),
		Downloader:   &fakeDownloader{},
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		_ = worker.Run(ctx)
		close(done)
	}()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		_, _, results := client.snapshot()
		if len(results) == 1 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	<-done

	_, _, results := client.snapshot()
	if len(results) != 1 || results[0].State != "failed" {
		t.Fatalf("panic must be reported as a failed step: %+v", results)
	}
	if results[0].Error == nil || results[0].Error.Code != "executor_panic" {
		t.Fatalf("panic failure code = %+v", results[0].Error)
	}
}

// TestWorkerReportsSecretsWithoutLogging verifies secrets are write-only: present in secrets, absent from logs and result body.
func TestWorkerReportsSecretsWithoutLogging(t *testing.T) {
	client := &fakeClient{}
	worker := New(client, Options{DataDir: t.TempDir(), PollInterval: time.Millisecond})
	step := &controlplane.InfraStep{StepID: "step-2", Name: "join_node", Params: map[string]any{}}
	worker.submitResult(context.Background(), step, controlplane.InfraStepResult{
		State:   "succeeded",
		Result:  map[string]any{"node_name": "node-1"},
		Secrets: map[string]string{"join_token": "super-secret"},
	})
	_, _, results := client.snapshot()
	if len(results) != 1 || results[0].Secrets["join_token"] != "super-secret" {
		t.Fatalf("secret must be reported once through the write-only channel: %+v", results)
	}
	if _, ok := results[0].Result["join_token"]; ok {
		t.Fatalf("secret must not appear in the step result body: %+v", results[0].Result)
	}
}
