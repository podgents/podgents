// Package runtime manages the daemon's multi-workspace heartbeat and registration lifecycle.
//
// Rules:
//   - Each workspace registration has its own heartbeat and failure isolation: a disconnect or unbind in one workspace does not affect other registrations.
//   - Unbinding (server-side machine_revoked) removes only that workspace's local registration; it does not stop the daemon or affect other workspaces.
//   - Last-contact time and errors are written back to the local registration file for status diagnostics; tokens in error text are always redacted.
//   - A disconnect never migrates the machine or switches tools: retry with bounded backoff until recovery.
package runtime

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/daemon/internal/botwatcher"
	"github.com/podgents/podgents/daemon/internal/config"
	"github.com/podgents/podgents/daemon/internal/controlplane"
	"github.com/podgents/podgents/daemon/internal/ledger"
	"github.com/podgents/podgents/daemon/internal/metrics"
	"github.com/podgents/podgents/daemon/internal/registration"
	"github.com/podgents/podgents/daemon/internal/selfupdate"
	"github.com/podgents/podgents/daemon/internal/tools"
	"github.com/podgents/podgents/daemon/repocache"
)

// ErrRevoked means the registration was revoked by the server and removed locally.
var ErrRevoked = errors.New("registration revoked")

// Manager runs heartbeats for multiple workspaces.
type Manager struct {
	Collector *metrics.Runner
	Store     *registration.Store
	Ledger    *ledger.Ledger
	Detector  *tools.Detector
	// BundledDetector probes tools the host itself ships (the desktop app's Pi), which the local
	// runtime runs and which never appear in the machine catalog.
	BundledDetector *tools.Detector
	QuotaDetector   *tools.QuotaDetector
	Config          config.Config
	Version         string
	Logger          *slog.Logger
	// ReloadInterval is how often the registration file is re-read; enroll/unenroll take effect at runtime.
	ReloadInterval time.Duration
	// ToolRefresh is how often tools are re-detected, avoiding login/help queries on every heartbeat.
	ToolRefresh time.Duration
	// ToolRetryRefresh is the initial retry interval when a tool probe fails or degrades.
	ToolRetryRefresh time.Duration
	// ToolDegradeThreshold is the number of consecutive non-ready probes required before a previously
	// ready tool transitions to degraded state in reported snapshots.
	ToolDegradeThreshold int
	// QuotaRefresh is how often tool quotas are re-probed.
	QuotaRefresh time.Duration
	// DiscoverSkills reads local runtime skills; when nil, the user-level skill directory is scanned. Injectable for tests.
	DiscoverSkills func() []tools.RuntimeSkill
	// DiscoverMCPServers reads the local MCP list; when nil, tool config is read. Injectable for tests.
	DiscoverMCPServers func() []tools.MCPServer
	// Updater is the local update controller; nil means managed updates are unavailable (old or unmigrated install).
	Updater *selfupdate.Controller
	// UpdatePolicy is a read-only mirror of the local policy, reported with heartbeats for the control plane to display.
	UpdatePolicy string
	// HostID is the stable machine identifier; the control plane merges multi-workspace registrations into one update target.
	HostID string
	// DeviceID is the hardware identity of this computer, used by the control plane to keep one
	// machine record per computer no matter which Daemon install reports it.
	DeviceID string
	// InfraVersion is the running version reported by the privileged executor (the root unit on this machine).
	InfraVersion string
	// VirtualDesktopStatus returns a redacted read-only snapshot of the optional virtual desktop.
	VirtualDesktopStatus func(context.Context) *v1.VirtualDesktopStatus
	// VirtualDesktopPoolReport returns Docker readiness and live pooled instances for a workspace.
	VirtualDesktopPoolReport func(ctx context.Context, workspaceID string) *v1.VirtualDesktopPoolStatus
	// VirtualDesktopPoolOffer delivers desired pool configuration and active IDs returned by heartbeat.
	VirtualDesktopPoolOffer func(workspaceID string, cfg *v1.VirtualDesktopPoolConfig)
	// OnReady is called once after the first heartbeat is acknowledged: commit this activation and notify the service manager.
	OnReady func()

	mu              sync.Mutex
	refreshMu       sync.Mutex
	quotaMu         sync.Mutex
	toolCache       toolProbeCache
	bundledCache    toolProbeCache
	quotas          []v1.ToolQuota
	quotasAt        time.Time
	quotaRefreshing bool
	// toolProbePending records the workspaces that asked for a tool re-detection.
	// The result is the same for every workspace, but "re-detected" must be reported back to the workspace that asked.
	toolProbePending map[string]bool
	nowFunc          func() time.Time

	loopsMu   sync.Mutex
	loops     map[string]context.CancelFunc
	loopsWG   sync.WaitGroup
	readyOnce sync.Once
}

// Run blocks until ctx is cancelled.
func (m *Manager) Run(ctx context.Context) error {
	if m.Store == nil {
		return errors.New("runtime: registration store is required")
	}
	if m.ReloadInterval <= 0 {
		m.ReloadInterval = 10 * time.Second
	}
	if m.ToolRefresh <= 0 {
		m.ToolRefresh = defaultToolRefresh
	}
	if m.ToolRetryRefresh <= 0 {
		m.ToolRetryRefresh = defaultToolRetryRefresh
	}
	if m.ToolDegradeThreshold <= 0 {
		m.ToolDegradeThreshold = defaultToolDegradeThreshold
	}
	if m.QuotaRefresh <= 0 {
		m.QuotaRefresh = 2 * time.Minute
	}
	m.triggerQuotaRefresh(ctx, m.ProbeTools(ctx), false)

	m.loopsMu.Lock()
	m.loops = map[string]context.CancelFunc{}
	m.loopsMu.Unlock()
	defer m.stopAll()

	ticker := time.NewTicker(m.ReloadInterval)
	defer ticker.Stop()
	for {
		items, err := m.Store.Load()
		if err != nil {
			m.log("error", "load_registrations_failed", "error", err.Error())
		}
		seen := map[string]bool{}
		for _, item := range items {
			if item.WorkspaceID == "" || item.MachineToken == "" {
				continue
			}
			seen[item.WorkspaceID] = true
			m.loopsMu.Lock()
			_, running := m.loops[item.WorkspaceID]
			m.loopsMu.Unlock()
			if running {
				continue
			}
			loopCtx, cancel := context.WithCancel(ctx)
			m.loopsMu.Lock()
			m.loops[item.WorkspaceID] = cancel
			m.loopsMu.Unlock()
			m.loopsWG.Add(3)
			go func(item registration.Registration) {
				defer m.loopsWG.Done()
				m.probeLoop(loopCtx, item.WorkspaceID)
			}(item)
			go func(item registration.Registration) {
				defer m.loopsWG.Done()
				m.watcherLoop(loopCtx, item.WorkspaceID)
			}(item)
			go func(item registration.Registration) {
				defer m.loopsWG.Done()
				m.heartbeatLoop(loopCtx, item.WorkspaceID)
				if m.Collector != nil {
					m.Collector.UnregisterWorkspace(item.WorkspaceID)
				}
				m.loopsMu.Lock()
				delete(m.loops, item.WorkspaceID)
				m.loopsMu.Unlock()
				cancel()
			}(item)
		}
		m.loopsMu.Lock()
		for workspaceID, cancel := range m.loops {
			if !seen[workspaceID] {
				cancel()
				delete(m.loops, workspaceID)
			}
		}
		m.loopsMu.Unlock()

		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

// stopAll cancels every loop and waits for it to finish.
//
// A loop may still be writing local state when Run returns; leaving it running would race a
// caller that removes the data directory (tests, container shutdown) and lose the last write.
func (m *Manager) stopAll() {
	m.loopsMu.Lock()
	for _, cancel := range m.loops {
		cancel()
	}
	m.loops = map[string]context.CancelFunc{}
	m.loopsMu.Unlock()

	done := make(chan struct{})
	go func() {
		m.loopsWG.Wait()
		close(done)
	}()
	// Bounded wait: a stuck control-plane call must not block shutdown indefinitely.
	select {
	case <-done:
	case <-time.After(5 * time.Second):
	}
}

func (m *Manager) heartbeatLoop(ctx context.Context, workspaceID string) {
	failures := 0
	lastState := ""
	for {
		if ctx.Err() != nil {
			return
		}
		item, ok, err := m.registration(workspaceID)
		if err != nil || !ok {
			return
		}
		interval := time.Duration(item.HeartbeatIntervalSeconds) * time.Second
		if interval <= 0 {
			interval = m.Config.Heartbeat
		}
		if interval <= 0 {
			interval = 30 * time.Second
		}
		// Clamp the server-provided interval: 0, negatives, or tiny values would turn heartbeats into a busy loop.
		if interval < time.Second {
			interval = time.Second
		}

		state, hbErr := m.heartbeat(ctx, item)
		switch state {
		case heartbeatOK:
			// Success: continue at the server-provided interval.
			failures = 0
			if lastState == "unreachable" {
				m.log("info", "heartbeat_recovered", "workspace_id", workspaceID)
			}
			lastState = "active"
			// A tool re-detection was just requested: send the next beat immediately instead of waiting a full interval.
			if m.toolProbePendingFor(workspaceID) {
				continue
			}
		case heartbeatRevoked:
			return
		default:
			// Disconnected: bounded exponential backoff; no machine migration or tool switching.
			failures++
			interval = backoff(interval, failures)
			reason := ""
			if hbErr != nil {
				reason = hbErr.Error()
			}
			if lastState != "unreachable" {
				// Log only on the transition to unreachable: a long outage must not bloat the local ledger.
				_ = m.Ledger.Append(ledger.Entry{
					Kind: ledger.KindHeartbeatFailed, WorkspaceID: item.WorkspaceID,
					MachineID: item.MachineID, State: "unreachable",
					Error: reason, Detail: map[string]any{"control_plane_url": item.ControlPlaneURL},
				})
				m.log("warn", "heartbeat_unreachable", "workspace_id", workspaceID,
					"error", reason, "retry_in", interval.String())
			}
			lastState = "unreachable"
			if failures == dormantAfterFailures {
				m.log("warn", "registration_dormant", "workspace_id", workspaceID,
					"failures", failures, "retry_in", interval.String(),
					"detail", "控制端持续不可达：保留登记，按最长退避低频重试，不会自动删除凭据")
			}
		}

		select {
		case <-ctx.Done():
			return
		case <-time.After(interval):
		}
	}
}

// discoverRuntimeSkills reads the user-level skill directories; on failure it is treated as having no runtime skills.
// The shared Agent Skills library is expanded for every installed tool, so each runtime lists it under its own switch.
func (m *Manager) discoverRuntimeSkills(ctx context.Context) []tools.RuntimeSkill {
	if m.DiscoverSkills != nil {
		return m.DiscoverSkills()
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	installed := make(map[tools.Tool]bool)
	for _, detection := range m.detectionsSnapshot(ctx) {
		if detection.Installed {
			installed[detection.Tool] = true
		}
	}
	return tools.DiscoverSkills(tools.SkillRoots(home, installed))
}

// SkillProbeInterval is the skill-probe poll interval: idle polling is a single tiny empty request.
const SkillProbeInterval = 5 * time.Second

// probeLoop claims runtime skill probe requests from the control plane and reports a snapshot.
//
// Skill lists are not sent with heartbeats: probes are initiated only when the control plane
// needs them (import dialog, agent skills page); the daemon scans local tool skill directories
// and reports once, doing no scanning while idle.
func (m *Manager) probeLoop(ctx context.Context, workspaceID string) {
	ticker := time.NewTicker(SkillProbeInterval)
	defer ticker.Stop()
	for {
		if ctx.Err() != nil {
			return
		}
		item, ok, err := m.registration(workspaceID)
		if err != nil || !ok {
			return
		}
		// Skip probe polling while the heartbeat is backing off: avoid repeating requests and
		// flooding logs every 5s while the control plane is unreachable; the heartbeat loop
		// handles recovery and probing resumes after a successful heartbeat.
		if item.State == "unreachable" {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			continue
		}
		if err := m.claimAndReportSkills(ctx, item); err != nil {
			if errors.Is(err, ErrRevoked) {
				return
			}
			// Polling is frequent, so failures log at debug level to avoid log floods during outages; heartbeats record real disconnects.
			m.log("debug", "skill_probe_failed", "workspace_id", item.WorkspaceID,
				"error", registration.SanitizeError(errorSummary(err), item.MachineToken))
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// discoverMCPServers reads the MCP server list from local tool config (non-secret fields only).
func (m *Manager) discoverMCPServers() []tools.MCPServer {
	if m.DiscoverMCPServers != nil {
		return m.DiscoverMCPServers()
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	return tools.DiscoverMCPServers(home)
}

// mcpReport converts the MCP list into the report structure: name, transport, and source only; never commands, addresses, or secrets.
func mcpReport(servers []tools.MCPServer) []controlplane.MCPServerInfo {
	out := make([]controlplane.MCPServerInfo, 0, len(servers))
	for _, server := range servers {
		out = append(out, controlplane.MCPServerInfo{
			Tool: string(server.Tool), Name: server.Name, Transport: server.Transport, Source: server.Source,
		})
	}
	return out
}

// probeReport converts local scan results into the report structure.
//
// Metadata only by default: sending the content of 80+ skills in one request would exceed the
// body limit and turn a simple list view into a large transfer. Content is attached only for
// paths the control plane explicitly requests (during import).
func probeReport(skills []tools.RuntimeSkill, contentPaths []string) []controlplane.RuntimeSkill {
	wanted := make(map[string]bool, len(contentPaths))
	for _, path := range contentPaths {
		wanted[path] = true
	}
	out := make([]controlplane.RuntimeSkill, 0, len(skills))
	for _, skill := range skills {
		entry := controlplane.RuntimeSkill{
			Tool: string(skill.Tool), Name: skill.Name, Description: skill.Description,
			Path: skill.Path, Hash: skill.Hash, SourceURL: skill.SourceURL,
		}
		if wanted[skill.Path] {
			entry.Content = skill.Content
		}
		out = append(out, entry)
	}
	return out
}

// claimAndReportSkills claims one probe; returns immediately without scanning when there is no request.
func (m *Manager) claimAndReportSkills(ctx context.Context, item registration.Registration) error {
	client := controlplane.New(item.ControlPlaneURL, item.MachineToken, m.Config.ToolTimeout)
	callCtx, cancel := context.WithTimeout(ctx, m.heartbeatTimeout())
	defer cancel()
	claim, err := client.ClaimSkillProbe(callCtx)
	if err != nil {
		if controlplane.IsMachineRevoked(err) || controlplane.IsMachineCredentialExpired(err) {
			if m.removeRevokedRegistration(item, err) {
				return ErrRevoked
			}
			return nil
		}
		return err
	}
	if !claim.Requested {
		return nil
	}
	return client.ReportSkillProbe(callCtx, probeReport(m.discoverRuntimeSkills(ctx), claim.Paths),
		mcpReport(m.discoverMCPServers()))
}

// BotWatcherInterval is the poll interval for claiming due local file/command Bot watchers.
const BotWatcherInterval = 10 * time.Second

// watcherLoop claims due command/file Bot watcher probes independently from skill probes and heartbeats.
func (m *Manager) watcherLoop(ctx context.Context, workspaceID string) {
	ticker := time.NewTicker(BotWatcherInterval)
	defer ticker.Stop()
	for {
		if ctx.Err() != nil {
			return
		}
		item, ok, err := m.registration(workspaceID)
		if err != nil || !ok {
			return
		}
		if item.State != "unreachable" {
			if err := m.claimAndReportBotWatcher(ctx, item); err != nil {
				if errors.Is(err, ErrRevoked) {
					return
				}
				m.log("debug", "bot_watcher_probe_failed", "workspace_id", item.WorkspaceID,
					"error", registration.SanitizeError(errorSummary(err), item.MachineToken))
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (m *Manager) claimAndReportBotWatcher(ctx context.Context, item registration.Registration) error {
	client := controlplane.New(item.ControlPlaneURL, item.MachineToken, m.Config.ToolTimeout)
	claimCtx, cancelClaim := context.WithTimeout(ctx, m.heartbeatTimeout())
	claim, err := client.ClaimBotWatcher(claimCtx)
	cancelClaim()
	if err != nil {
		if controlplane.IsMachineRevoked(err) || controlplane.IsMachineCredentialExpired(err) {
			if m.removeRevokedRegistration(item, err) {
				return ErrRevoked
			}
			return nil
		}
		return err
	}
	if !claim.Assigned || claim.Watcher == nil {
		return nil
	}
	w := claim.Watcher
	timeoutSec := w.TimeoutSeconds
	if timeoutSec <= 0 {
		timeoutSec = w.Config.TimeoutSeconds
	}
	result := botwatcher.Run(ctx, botwatcher.Task{
		Kind:           w.Kind,
		Target:         w.Target,
		CWD:            w.Config.CWD,
		LastDigest:     w.LastDigest,
		LastSnapshot:   w.LastSnapshot,
		MaxBytes:       w.MaxBytes,
		TimeoutSeconds: timeoutSec,
	})
	reportCtx, cancelReport := context.WithTimeout(ctx, m.heartbeatTimeout())
	defer cancelReport()
	return client.ReportBotWatcher(reportCtx, w.ID, controlplane.BotWatcherReport{
		Digest:   result.Digest,
		Snapshot: result.Snapshot,
		Diff:     result.Diff,
		Bytes:    result.Bytes,
		Error:    result.Error,
	})
}

// heartbeatState is the outcome of a single heartbeat; callers use it for backoff and log throttling.
type heartbeatState int

const (
	heartbeatOK heartbeatState = iota
	heartbeatFailed
	heartbeatRevoked
)

// dormantAfterFailures is the consecutive-failure count that marks dormancy: the registration
// is kept and still retried at max backoff, but failures no longer log or write to the ledger each time.
const dormantAfterFailures = 12

func (m *Manager) heartbeat(ctx context.Context, item registration.Registration) (heartbeatState, error) {
	served := m.consumeToolProbe(ctx, item.WorkspaceID)
	detections := m.detectionsSnapshot(ctx)
	toolsPayload := convertDetections(detections)
	quotasPayload := m.quotasSnapshot(detections)
	client := controlplane.New(item.ControlPlaneURL, item.MachineToken, m.Config.ToolTimeout)
	callCtx, cancel := context.WithTimeout(ctx, m.heartbeatTimeout())
	defer cancel()

	request := controlplane.HeartbeatRequest{
		DaemonVersion: m.Version,
		DaemonState:   "online",
		Capacity:      m.Config.Capacity,
		Tools:         toolsPayload,
		BundledTools:  convertDetections(m.bundledSnapshot()),
		ToolQuotas:    quotasPayload,
		HostID:        m.HostID,
		DeviceID:      m.DeviceID,
		InfraVersion:  m.InfraVersion,
		Repositories:  m.repositoryCaches(item.WorkspaceID),
		// Only the beat that actually re-detected may claim a fresh result; otherwise the control plane would think the cache was refreshed.
		ToolProbeServed: served,
	}
	if m.Updater != nil {
		request.UpdateCapabilities = m.Updater.Capabilities()
		request.UpdatePolicy = m.UpdatePolicy
		snapshot := m.Updater.Snapshot()
		request.UpdateState = &controlplane.UpdateState{
			Phase:           snapshot.Phase,
			TargetVersion:   snapshot.TargetVersion,
			ErrorCode:       snapshot.ErrorCode,
			Attempts:        snapshot.Attempts,
			DeferredSeconds: snapshot.DeferredSeconds,
		}
	}
	if m.Collector != nil {
		m.Collector.RegisterWorkspace(item.WorkspaceID, item.ControlPlaneURL, item.MachineToken, item.MachineID)
		request.CollectorStatus = m.Collector.Report(item.WorkspaceID)
	}
	if m.VirtualDesktopStatus != nil {
		request.VirtualDesktop = m.VirtualDesktopStatus(callCtx)
	}
	if m.VirtualDesktopPoolReport != nil {
		request.VirtualDesktopPool = m.VirtualDesktopPoolReport(callCtx, item.WorkspaceID)
	}
	response, err := client.Heartbeat(callCtx, request)
	if err != nil {
		if controlplane.IsMachineRevoked(err) || controlplane.IsMachineCredentialExpired(err) {
			m.removeRevokedRegistration(item, err)
			return heartbeatRevoked, ErrRevoked
		}
		message := registration.SanitizeError(errorSummary(err), item.MachineToken)
		_ = m.Store.Update(item.WorkspaceID, func(current *registration.Registration) {
			current.State = "unreachable"
			current.LastError = message
		})
		return heartbeatFailed, errors.New(message)
	}

	if m.Collector != nil && response.WorkspaceID == item.WorkspaceID && response.MachineID == item.MachineID {
		m.Collector.Offer(item.WorkspaceID, response.Collector)
	}
	if m.VirtualDesktopPoolOffer != nil && response.WorkspaceID == item.WorkspaceID && response.MachineID == item.MachineID {
		m.VirtualDesktopPoolOffer(item.WorkspaceID, response.VirtualDesktopPool)
	}

	// The control plane asked for a catalog refresh: mark it so the next beat re-detects immediately instead of waiting for the 5-minute cache to expire.
	if response.ToolProbe {
		m.markToolProbe(item.WorkspaceID)
	}

	// Ready only after the first control-plane acknowledgement: a running process does not mean it works;
	// a version that fails to register must roll back.
	m.readyOnce.Do(func() {
		if m.OnReady != nil {
			m.OnReady()
		}
	})
	if response.Update != nil && m.Updater != nil {
		m.Updater.Offer(selfupdate.Desired{
			OperationID:     response.Update.OperationID,
			Token:           item.MachineToken,
			Version:         response.Update.TargetVersion,
			ArtifactVersion: response.Update.Artifact.Version,
			SHA256:          response.Update.Artifact.SHA256,
			URL:             response.Update.Artifact.URL,
			Size:            response.Update.Artifact.Size,
			Reason:          response.Update.Reason,
			Force:           response.Update.Force,
		})
	}
	now := time.Now().UTC()
	_ = m.Store.Update(item.WorkspaceID, func(current *registration.Registration) {
		current.State = "active"
		current.LastError = ""
		current.LastHeartbeatAt = &now
		if response.HeartbeatIntervalSeconds > 0 {
			current.HeartbeatIntervalSeconds = response.HeartbeatIntervalSeconds
		}
	})
	return heartbeatOK, nil
}

// repositoryCaches reads the local repository cache summary for the workspace.
// Returns nil when the summary is missing or corrupt: skip reporting so "temporarily unreadable"
// is not mistaken for "cache cleared".
func (m *Manager) repositoryCaches(workspaceID string) []controlplane.RepositoryCache {
	if strings.TrimSpace(workspaceID) == "" || strings.TrimSpace(m.Config.WorkspaceRoot) == "" {
		return nil
	}
	entries := repocache.Report(filepath.Join(m.Config.WorkspaceRoot, workspaceID, "repos"))
	if entries == nil {
		return nil
	}
	out := make([]controlplane.RepositoryCache, 0, len(entries))
	for _, entry := range entries {
		var lastUsed *time.Time
		if !entry.LastUsedAt.IsZero() {
			used := entry.LastUsedAt
			lastUsed = &used
		}
		out = append(out, controlplane.RepositoryCache{
			URL: entry.URL, Name: entry.Name, DefaultBranch: entry.DefaultBranch,
			WorktreeCount: entry.WorktreeCount, LastUsedAt: lastUsed,
		})
	}
	return out
}

// removeRevokedRegistration deletes a server-revoked local registration and leaves an auditable record.
func (m *Manager) removeRevokedRegistration(item registration.Registration, err error) bool {
	reason := "machine_revoked"
	if controlplane.IsMachineCredentialExpired(err) {
		reason = "machine_credential_expired"
	}
	removed, removeErr := m.Store.RemoveIfCurrent(item)
	if removeErr != nil {
		m.log("warn", "registration_remove_failed", "workspace_id", item.WorkspaceID, "error", removeErr.Error())
		return false
	}
	if !removed {
		return false
	}
	_ = m.Ledger.Append(ledger.Entry{
		Kind: ledger.KindRegistrationRevoked, WorkspaceID: item.WorkspaceID,
		MachineID: item.MachineID, State: "removed",
		Detail: map[string]any{"reason": reason, "note": "本机已删除该空间登记；需管理员重新生成接入指令后 enroll"},
	})
	m.log("warn", "registration_removed_locally", "workspace_id", item.WorkspaceID, "reason", reason)
	return true
}

// consumeToolProbe runs a re-detection requested by the control plane before the beat, and reports whether this beat's catalog came from it.
//
// Detection produces one result for the whole machine, but "re-detected" must go back to the workspace that asked: requests are tracked per workspace so one workspace's refresh cannot clear another's.
func (m *Manager) consumeToolProbe(ctx context.Context, workspaceID string) bool {
	m.mu.Lock()
	pending := m.toolProbePending[workspaceID]
	if pending {
		delete(m.toolProbePending, workspaceID)
	}
	m.mu.Unlock()
	if !pending {
		return false
	}
	m.refreshToolsForced(ctx)
	quotaCtx, cancel := context.WithTimeout(ctx, m.toolProbeTimeout())
	defer cancel()
	m.refreshQuotas(quotaCtx, m.cachedDetections(), true)
	return true
}

// markToolProbe records that the control plane asked for a tool re-detection.
func (m *Manager) markToolProbe(workspaceID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.toolProbePending == nil {
		m.toolProbePending = map[string]bool{}
	}
	m.toolProbePending[workspaceID] = true
}

// toolProbePendingFor reports whether this workspace still owes a re-detection result.
func (m *Manager) toolProbePendingFor(workspaceID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.toolProbePending[workspaceID]
}

func (m *Manager) ensureToolCachesLocked() {
	if m.toolCache.catalog == "" {
		m.toolCache.catalog = "machine"
	}
	if m.bundledCache.catalog == "" {
		m.bundledCache.catalog = "bundled"
	}
}

func (m *Manager) fullRefreshDueLocked(now time.Time) bool {
	fullInterval := m.toolRefreshInterval()
	return (m.Detector != nil && m.toolCache.fullRefreshDue(now, fullInterval)) ||
		(m.BundledDetector != nil && m.bundledCache.fullRefreshDue(now, fullInterval))
}

// ProbeTools shares the startup probe between the CLI summary and the first heartbeat.
func (m *Manager) ProbeTools(ctx context.Context) []tools.Detection {
	m.refreshToolsIfDue(ctx)
	return m.cachedDetections()
}

// refreshToolsForced re-detects all tools and publishes the fresh results immediately without grace debounce.
func (m *Manager) refreshToolsForced(ctx context.Context) {
	m.refreshToolsInternal(ctx, true)
}

// refreshToolsIfDue runs a full refresh only if the cache is still expired after acquiring refreshMu.
func (m *Manager) refreshToolsIfDue(ctx context.Context) bool {
	return m.refreshToolsInternal(ctx, false)
}

func (m *Manager) refreshToolsInternal(ctx context.Context, force bool) bool {
	if m.Detector == nil && m.BundledDetector == nil {
		return false
	}
	m.refreshMu.Lock()
	defer m.refreshMu.Unlock()
	if !force {
		m.mu.Lock()
		due := m.fullRefreshDueLocked(m.now())
		m.mu.Unlock()
		if !due {
			return false
		}
	}
	detections, detectDuration := m.detectAllIsolated(ctx, m.Detector)
	bundled, bundledDuration := m.detectAllIsolated(ctx, m.BundledDetector)
	if ctx.Err() != nil {
		return false
	}
	now := m.now()
	policy := m.toolPolicy()
	var events []toolProbeEvent
	m.mu.Lock()
	m.ensureToolCachesLocked()
	if m.Detector != nil {
		ev, _ := m.toolCache.applyFull(detections, now, detectDuration, force, policy)
		events = append(events, ev...)
	}
	if m.BundledDetector != nil {
		ev, _ := m.bundledCache.applyFull(bundled, now, bundledDuration, force, policy)
		events = append(events, ev...)
	}
	m.mu.Unlock()
	m.logToolProbeEvents(events)
	return true
}

// retryDegradedTools re-probes only tools whose retry timers are due, leaving healthy tools untouched.
func (m *Manager) retryDegradedTools(ctx context.Context) bool {
	if m.Detector == nil && m.BundledDetector == nil {
		return false
	}
	m.refreshMu.Lock()
	defer m.refreshMu.Unlock()

	now := m.now()
	m.mu.Lock()
	m.ensureToolCachesLocked()
	if m.fullRefreshDueLocked(now) {
		m.mu.Unlock()
		return false
	}
	var dueTools, dueBundled []tools.Tool
	if m.Detector != nil {
		dueTools = m.toolCache.dueRetryTools(now)
	}
	if m.BundledDetector != nil {
		dueBundled = m.bundledCache.dueRetryTools(now)
	}
	m.mu.Unlock()
	if len(dueTools) == 0 && len(dueBundled) == 0 {
		return false
	}

	detections, detectDuration := m.detectSubsetIsolated(ctx, m.Detector, dueTools)
	bundled, bundledDuration := m.detectSubsetIsolated(ctx, m.BundledDetector, dueBundled)
	if ctx.Err() != nil {
		return false
	}

	appliedAt := m.now()
	policy := m.toolPolicy()
	var events []toolProbeEvent
	recovered := false
	m.mu.Lock()
	if len(detections) > 0 {
		ev, rec := m.toolCache.applyPartial(detections, appliedAt, detectDuration, policy)
		events = append(events, ev...)
		recovered = recovered || rec
	}
	if len(bundled) > 0 {
		ev, rec := m.bundledCache.applyPartial(bundled, appliedAt, bundledDuration, policy)
		events = append(events, ev...)
		recovered = recovered || rec
	}
	m.mu.Unlock()
	m.logToolProbeEvents(events)
	return recovered
}

func (m *Manager) cachedDetections() []tools.Detection {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.toolCache.snapshot()
}

// bundledSnapshot returns the host-shipped tools reported with the next heartbeat.
func (m *Manager) bundledSnapshot() []tools.Detection {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.bundledCache.snapshot()
}

func (m *Manager) detectionsSnapshot(ctx context.Context) []tools.Detection {
	if m.Detector == nil && m.BundledDetector == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	now := m.now()
	m.mu.Lock()
	needsFull := m.fullRefreshDueLocked(now)
	hasDueRetry := false
	if !needsFull {
		hasDueRetry = (m.Detector != nil && len(m.toolCache.dueRetryTools(now)) > 0) ||
			(m.BundledDetector != nil && len(m.bundledCache.dueRetryTools(now)) > 0)
	}
	m.mu.Unlock()
	if needsFull {
		if m.refreshToolsIfDue(ctx) {
			m.triggerQuotaRefresh(ctx, m.cachedDetections(), false)
		}
	} else if hasDueRetry {
		if m.retryDegradedTools(ctx) {
			m.triggerQuotaRefresh(ctx, m.cachedDetections(), false)
		}
	}
	return m.cachedDetections()
}

func (m *Manager) refreshQuotas(ctx context.Context, detections []tools.Detection, force bool) {
	if m.QuotaDetector == nil {
		return
	}
	m.quotaMu.Lock()
	defer m.quotaMu.Unlock()
	if !force {
		m.mu.Lock()
		fresh := m.quotas != nil && time.Since(m.quotasAt) <= m.QuotaRefresh
		m.mu.Unlock()
		if fresh {
			return
		}
	}
	quotas := m.QuotaDetector.DetectInstalled(ctx, detections)
	m.mu.Lock()
	m.quotas = quotas
	m.quotasAt = time.Now()
	m.mu.Unlock()
}

func (m *Manager) triggerQuotaRefresh(ctx context.Context, detections []tools.Detection, force bool) {
	if m.QuotaDetector == nil {
		return
	}
	m.mu.Lock()
	if m.quotaRefreshing {
		m.mu.Unlock()
		return
	}
	m.quotaRefreshing = true
	m.mu.Unlock()

	probeCtx, cancel := context.WithTimeout(ctx, m.toolProbeTimeout())
	go func() {
		defer cancel()
		defer func() {
			m.mu.Lock()
			m.quotaRefreshing = false
			m.mu.Unlock()
		}()
		m.refreshQuotas(probeCtx, detections, force)
	}()
}

func (m *Manager) quotasSnapshot(detections []tools.Detection) []v1.ToolQuota {
	if m.QuotaDetector == nil {
		return nil
	}
	m.mu.Lock()
	needsRefresh := time.Since(m.quotasAt) > m.QuotaRefresh || m.quotas == nil
	cached := append([]v1.ToolQuota(nil), m.quotas...)
	m.mu.Unlock()
	if needsRefresh {
		m.triggerQuotaRefresh(context.Background(), detections, false)
	}
	return cached
}

func (m *Manager) registration(workspaceID string) (registration.Registration, bool, error) {
	items, err := m.Store.Load()
	if err != nil {
		return registration.Registration{}, false, err
	}
	for _, item := range items {
		if item.WorkspaceID == workspaceID {
			return item, true, nil
		}
	}
	return registration.Registration{}, false, nil
}

func (m *Manager) heartbeatTimeout() time.Duration {
	if m.Config.ToolTimeout > 5*time.Second {
		return m.Config.ToolTimeout
	}
	return 15 * time.Second
}

func (m *Manager) toolProbeTimeout() time.Duration {
	if m.Config.ToolTimeout > 0 {
		return m.Config.ToolTimeout
	}
	return 30 * time.Second
}

func (m *Manager) log(level, event string, keyValues ...any) {
	if m.Logger == nil {
		return
	}
	switch level {
	case "warn":
		m.Logger.Warn(event, keyValues...)
	case "error":
		m.Logger.Error(event, keyValues...)
	default:
		m.Logger.Info(event, keyValues...)
	}
}

func convertDetections(detections []tools.Detection) []controlplane.MachineTool {
	out := make([]controlplane.MachineTool, 0, len(detections))
	for _, detection := range detections {
		capabilities := make([]controlplane.Capability, 0, len(detection.Capabilities))
		for _, capability := range detection.Capabilities {
			capabilities = append(capabilities, controlplane.Capability{
				Name: string(capability.Name), Status: string(capability.Status), Note: capability.Note,
			})
		}
		models := make([]controlplane.ModelOption, 0, len(detection.Models))
		for _, model := range detection.Models {
			models = append(models, controlplane.ModelOption{
				ID: model.ID, Label: model.Label, ThinkingLevels: model.ThinkingLevels,
				DefaultThinkingLevel: model.DefaultThinkingLevel, FastTier: model.FastTier,
			})
		}
		out = append(out, controlplane.MachineTool{
			Tool:             string(detection.Tool),
			Installed:        detection.Installed,
			Version:          detection.Version,
			Authenticated:    detection.Authenticated,
			VersionSupported: detection.VersionSupported,
			Reason:           detection.Reason,
			Capabilities:     capabilities,
			Models:           models,
		})
	}
	return out
}

// backoff returns the retry interval after a disconnect: doubles each failure, capped at maxBackoff.
//
// The shift is clamped and the result bounded so a non-positive delay can never be returned.
const maxBackoff = 5 * time.Minute

func backoff(interval time.Duration, failures int) time.Duration {
	if interval <= 0 {
		interval = 5 * time.Second
	}
	if failures < 1 {
		failures = 1
	}
	// Clamp the shift: 1<<6 = 64x already reaches the cap.
	shift := failures
	if shift > 6 {
		shift = 6
	}
	delay := interval * time.Duration(1<<shift)
	if delay <= 0 || delay > maxBackoff {
		delay = maxBackoff
	}
	return delay
}

func errorSummary(err error) string {
	message := err.Error()
	if len(message) > 300 {
		message = message[:300] + "…"
	}
	return strings.TrimSpace(message)
}
