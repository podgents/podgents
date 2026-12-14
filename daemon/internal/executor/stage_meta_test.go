package executor

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

func TestStageAttributionEnv(t *testing.T) {
	lease := &v1.RunLease{
		RunID:          "run-1",
		TopicID:        "394662f9-ca22-4691-a1b1-084c61d5634e",
		TopicTitle:     "Stage Modes",
		AgentID:        "849c4ce4-959c-4dd1-a814-2514e6e82485",
		AgentName:      "Gemini Neon",
		BrowserSession: "topic-394662f9-849c4ce4",
	}

	env := stageAttributionEnv(lease, nil)
	joined := strings.Join(env, "\n")
	for _, want := range []string{
		"AGENT_BROWSER_SESSION=topic-394662f9-849c4ce4",
		"PODGENTS_TOPIC_ID=394662f9-ca22-4691-a1b1-084c61d5634e",
		"PODGENTS_TOPIC_TITLE=Stage Modes",
		"PODGENTS_AGENT_ID=849c4ce4-959c-4dd1-a814-2514e6e82485",
		"PODGENTS_AGENT_NAME=Gemini Neon",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q in env:\n%s", want, joined)
		}
	}

	// Explicit user variable overrides default AGENT_BROWSER_SESSION.
	overridden := stageAttributionEnv(lease, []string{"AGENT_BROWSER_SESSION=custom-session"})
	for _, pair := range overridden {
		if strings.HasPrefix(pair, "AGENT_BROWSER_SESSION=") {
			t.Fatalf("expected existing AGENT_BROWSER_SESSION to be preserved, got %q", pair)
		}
	}
}

func TestRecordStageRunLifecycleAndPruning(t *testing.T) {
	dataDir := t.TempDir()
	e := &Executor{opts: Options{DataDir: dataDir}}
	stageDir := filepath.Join(dataDir, "stage-runs")

	// Seed an expired finished entry, a long-running active run on the current daemon,
	// a legacy PID-less stale active run, and an orphaned active run from another daemon PID.
	stale := stageRunMetadata{
		RunID:     "stale-run",
		TopicID:   "t-old",
		AgentID:   "a-old",
		Active:    false,
		StartedAt: time.Now().Add(-2 * time.Hour),
		UpdatedAt: time.Now().Add(-2 * time.Hour),
	}
	longCurrent := stageRunMetadata{
		RunID:     "long-current-run",
		TopicID:   "t-long",
		AgentID:   "a-long",
		DaemonPID: os.Getpid(),
		Active:    true,
		StartedAt: time.Now().Add(-3 * time.Hour),
		UpdatedAt: time.Now().Add(-3 * time.Hour),
	}
	staleLegacy := stageRunMetadata{
		RunID:     "stale-legacy-active",
		TopicID:   "t-legacy",
		AgentID:   "a-legacy",
		Active:    true,
		StartedAt: time.Now().Add(-3 * time.Hour),
		UpdatedAt: time.Now().Add(-3 * time.Hour),
	}
	orphanOtherPID := stageRunMetadata{
		RunID:     "orphan-other-pid",
		TopicID:   "t-other",
		AgentID:   "a-other",
		DaemonPID: os.Getpid() + 9999,
		Active:    true,
		StartedAt: time.Now().Add(-45 * time.Minute),
		UpdatedAt: time.Now().Add(-45 * time.Minute),
	}
	for _, meta := range []stageRunMetadata{stale, longCurrent, staleLegacy, orphanOtherPID} {
		if err := writeStageRunMetadata(stageDir, meta); err != nil {
			t.Fatalf("write seed meta %s: %v", meta.RunID, err)
		}
	}

	lease := &v1.RunLease{
		RunID:      "run-live",
		TopicID:    "394662f9-ca22-4691-a1b1-084c61d5634e",
		TopicTitle: "Live Topic",
		AgentID:    "849c4ce4-959c-4dd1-a814-2514e6e82485",
		AgentName:  "Gemini Neon",
	}
	finish := e.recordStageRunStart(lease, "ws-1")

	if _, err := os.Stat(filepath.Join(stageDir, "stale-run.json")); !os.IsNotExist(err) {
		t.Fatalf("expected expired stage run metadata to be pruned")
	}
	if _, err := os.Stat(filepath.Join(stageDir, "stale-legacy-active.json")); !os.IsNotExist(err) {
		t.Fatalf("expected legacy PID-less stale active run to be pruned")
	}
	if _, err := os.Stat(filepath.Join(stageDir, "orphan-other-pid.json")); !os.IsNotExist(err) {
		t.Fatalf("expected orphaned active run from another daemon PID to be pruned")
	}
	if _, err := os.Stat(filepath.Join(stageDir, "long-current-run.json")); err != nil {
		t.Fatalf("expected long-running active run on current daemon PID to be preserved: %v", err)
	}

	livePath := filepath.Join(stageDir, "run-live.json")
	raw, err := os.ReadFile(livePath)
	if err != nil {
		t.Fatalf("read live stage meta: %v", err)
	}
	var started stageRunMetadata
	if err := json.Unmarshal(raw, &started); err != nil {
		t.Fatalf("unmarshal live stage meta: %v", err)
	}
	if !started.Active || started.DaemonPID != os.Getpid() || started.TopicTitle != "Live Topic" || started.AgentName != "Gemini Neon" || started.BrowserSession != "topic-394662f9-849c4ce4" {
		t.Fatalf("unexpected started metadata: %+v", started)
	}

	finish()
	rawDone, err := os.ReadFile(livePath)
	if err != nil {
		t.Fatalf("read finished stage meta: %v", err)
	}
	var finished stageRunMetadata
	if err := json.Unmarshal(rawDone, &finished); err != nil {
		t.Fatalf("unmarshal finished stage meta: %v", err)
	}
	if finished.Active || finished.FinishedAt == nil {
		t.Fatalf("expected inactive metadata with finished_at, got %+v", finished)
	}
}
