package executor

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

const (
	stageRunRetention       = 30 * time.Minute
	staleActiveRunRetention = 2 * time.Hour
)

// stageRunMetadata describes one local run's topic, agent, and browser session ownership so the
// desktop live stage watcher can attribute browser, desktop, and virtual desktop sessions.
type stageRunMetadata struct {
	RunID          string     `json:"run_id"`
	WorkspaceID    string     `json:"workspace_id"`
	TopicID        string     `json:"topic_id"`
	TopicTitle     string     `json:"topic_title,omitempty"`
	AgentID        string     `json:"agent_id"`
	AgentName      string     `json:"agent_name,omitempty"`
	BrowserSession string     `json:"browser_session,omitempty"`
	DesktopSession string     `json:"desktop_session,omitempty"`
	DaemonPID      int        `json:"daemon_pid,omitempty"`
	Active         bool       `json:"active"`
	StartedAt      time.Time  `json:"started_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
	FinishedAt     *time.Time `json:"finished_at,omitempty"`
}

func (e *Executor) stageRunsDir() string {
	dataDir := strings.TrimSpace(e.opts.DataDir)
	if dataDir == "" {
		return ""
	}
	return filepath.Join(dataDir, "stage-runs")
}

// resolveBrowserSession returns the effective agent-browser session name for a run lease.
func resolveBrowserSession(lease *v1.RunLease) string {
	if lease == nil {
		return ""
	}
	if explicit := strings.TrimSpace(lease.BrowserSession); explicit != "" {
		return explicit
	}
	return v1.TopicBrowserSessionName(lease.TopicID, lease.AgentID)
}

// stageAttributionEnv exposes deterministic browser session and topic/agent identity to agent tools.
func stageAttributionEnv(lease *v1.RunLease, existing []string) []string {
	if lease == nil {
		return nil
	}
	hasEnv := func(key string) bool {
		prefix := key + "="
		for _, pair := range existing {
			if strings.HasPrefix(pair, prefix) {
				return true
			}
		}
		return false
	}
	var env []string
	if session := resolveBrowserSession(lease); session != "" && !hasEnv("AGENT_BROWSER_SESSION") {
		env = append(env, "AGENT_BROWSER_SESSION="+session)
	}
	if id := strings.TrimSpace(lease.TopicID); id != "" {
		env = append(env, "PODGENTS_TOPIC_ID="+id)
	}
	if title := strings.TrimSpace(lease.TopicTitle); title != "" {
		env = append(env, "PODGENTS_TOPIC_TITLE="+title)
	}
	if id := strings.TrimSpace(lease.AgentID); id != "" {
		env = append(env, "PODGENTS_AGENT_ID="+id)
	}
	if name := strings.TrimSpace(lease.AgentName); name != "" {
		env = append(env, "PODGENTS_AGENT_NAME="+name)
	}
	return env
}

// recordStageRunStart persists run provenance under <dataDir>/stage-runs and returns a finish hook
// that marks the run inactive while preserving attribution briefly for open browser tabs.
func (e *Executor) recordStageRunStart(lease *v1.RunLease, workspaceID string) func() {
	dir := e.stageRunsDir()
	if dir == "" || lease == nil || strings.TrimSpace(lease.RunID) == "" {
		return func() {}
	}
	now := time.Now().UTC()
	meta := stageRunMetadata{
		RunID:          strings.TrimSpace(lease.RunID),
		WorkspaceID:    strings.TrimSpace(workspaceID),
		TopicID:        strings.TrimSpace(lease.TopicID),
		TopicTitle:     strings.TrimSpace(lease.TopicTitle),
		AgentID:        strings.TrimSpace(lease.AgentID),
		AgentName:      strings.TrimSpace(lease.AgentName),
		BrowserSession: resolveBrowserSession(lease),
		DesktopSession: strings.TrimSpace(os.Getenv("AGENT_DESKTOP_SESSION")),
		DaemonPID:      os.Getpid(),
		Active:         true,
		StartedAt:      now,
		UpdatedAt:      now,
	}
	_ = writeStageRunMetadata(dir, meta)
	pruneExpiredStageRuns(dir, now)

	return func() {
		finished := time.Now().UTC()
		meta.Active = false
		meta.UpdatedAt = finished
		meta.FinishedAt = &finished
		_ = writeStageRunMetadata(dir, meta)
		pruneExpiredStageRuns(dir, finished)
	}
}

func writeStageRunMetadata(dir string, meta stageRunMetadata) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	raw, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	target := filepath.Join(dir, meta.RunID+".json")
	tmp := target + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, target)
}

func pruneExpiredStageRuns(dir string, now time.Time) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	cutoff := now.Add(-stageRunRetention)
	staleActiveCutoff := now.Add(-staleActiveRunRetention)
	currentPID := os.Getpid()
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		fullPath := filepath.Join(dir, entry.Name())
		raw, readErr := os.ReadFile(fullPath)
		if readErr != nil {
			continue
		}
		var meta stageRunMetadata
		if json.Unmarshal(raw, &meta) != nil {
			continue
		}
		staleOrphan := meta.Active &&
			((meta.DaemonPID > 0 && meta.DaemonPID != currentPID && meta.UpdatedAt.Before(cutoff)) ||
				(meta.DaemonPID <= 0 && meta.UpdatedAt.Before(staleActiveCutoff)))
		if (!meta.Active && meta.UpdatedAt.Before(cutoff)) || staleOrphan {
			_ = os.Remove(fullPath)
		}
	}
}
