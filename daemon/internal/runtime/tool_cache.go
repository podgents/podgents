package runtime

import (
	"context"
	"sync"
	"time"

	"github.com/podgents/podgents/daemon/internal/tools"
)

const (
	defaultToolRefresh          = 5 * time.Minute
	defaultToolRetryRefresh     = 20 * time.Second
	defaultToolDegradeThreshold = 2
	maxConcurrentToolRetries    = 6
)

// toolCachePolicy configures refresh, retry backoff, and consecutive-failure confirmation.
type toolCachePolicy struct {
	fullInterval     time.Duration
	retryInterval    time.Duration
	degradeThreshold int
}

// toolCacheEntry tracks effective/probed detections and retry state for one tool.
type toolCacheEntry struct {
	hasEffective        bool
	effective           tools.Detection
	hasLastProbed       bool
	lastProbed          tools.Detection
	consecutiveFailures int
	retryAttempt        int
	nextRetryAt         time.Time
}

// toolProbeEvent captures a tool readiness transition or probe failure for structured WARN logging.
type toolProbeEvent struct {
	catalog             string
	tool                tools.Tool
	hasOld              bool
	old                 tools.Detection
	probed              tools.Detection
	duration            time.Duration
	consecutiveFailures int
	gracePreserved      bool
	retryIn             time.Duration
}

// toolProbeCache holds cached detections for one Detector with debounce and per-tool retry state.
type toolProbeCache struct {
	catalog    string
	order      []tools.Tool
	entries    map[tools.Tool]*toolCacheEntry
	detectedAt time.Time
}

func (c *toolProbeCache) initialized() bool {
	return len(c.order) > 0 || !c.detectedAt.IsZero()
}

func (c *toolProbeCache) fullRefreshDue(now time.Time, fullInterval time.Duration) bool {
	return !c.initialized() || now.Sub(c.detectedAt) > fullInterval
}

func (c *toolProbeCache) snapshot() []tools.Detection {
	if !c.initialized() {
		return nil
	}
	out := make([]tools.Detection, 0, len(c.order))
	for _, tool := range c.order {
		if entry, ok := c.entries[tool]; ok && entry.hasEffective {
			out = append(out, entry.effective)
		}
	}
	return out
}

func (c *toolProbeCache) dueRetryTools(now time.Time) []tools.Tool {
	if !c.initialized() {
		return nil
	}
	var due []tools.Tool
	for _, tool := range c.order {
		entry := c.entries[tool]
		if entry != nil && !entry.nextRetryAt.IsZero() && !now.Before(entry.nextRetryAt) {
			due = append(due, tool)
		}
	}
	return due
}

func (c *toolProbeCache) applyFull(probed []tools.Detection, now time.Time, roundDuration time.Duration, force bool, policy toolCachePolicy) ([]toolProbeEvent, bool) {
	if c.entries == nil {
		c.entries = make(map[tools.Tool]*toolCacheEntry, len(probed))
	}
	order := make([]tools.Tool, 0, len(probed))
	seen := make(map[tools.Tool]bool, len(probed))
	var events []toolProbeEvent
	recovered := false
	for _, detection := range probed {
		order = append(order, detection.Tool)
		seen[detection.Tool] = true
		ev, rec := c.applyOne(detection, now, roundDuration, force, policy)
		if ev != nil {
			events = append(events, *ev)
		}
		if rec {
			recovered = true
		}
	}
	for tool := range c.entries {
		if !seen[tool] {
			delete(c.entries, tool)
		}
	}
	c.order = order
	c.detectedAt = now
	return events, recovered
}

func (c *toolProbeCache) applyPartial(probed []tools.Detection, now time.Time, roundDuration time.Duration, policy toolCachePolicy) ([]toolProbeEvent, bool) {
	if c.entries == nil {
		c.entries = make(map[tools.Tool]*toolCacheEntry, len(probed))
	}
	var events []toolProbeEvent
	recovered := false
	for _, detection := range probed {
		if _, exists := c.entries[detection.Tool]; !exists {
			c.order = append(c.order, detection.Tool)
		}
		ev, rec := c.applyOne(detection, now, roundDuration, false, policy)
		if ev != nil {
			events = append(events, *ev)
		}
		if rec {
			recovered = true
		}
	}
	return events, recovered
}

func (c *toolProbeCache) applyOne(probed tools.Detection, now time.Time, roundDuration time.Duration, force bool, policy toolCachePolicy) (*toolProbeEvent, bool) {
	entry := c.entries[probed.Tool]
	if entry == nil {
		entry = &toolCacheEntry{}
		c.entries[probed.Tool] = entry
	}
	duration := probed.ProbeDuration
	if duration <= 0 {
		duration = roundDuration
	}
	wasReady := entry.hasEffective && isDetectionReady(entry.effective)
	prevEffective := entry.effective
	hasPrevEffective := entry.hasEffective
	prevProbed := entry.lastProbed
	hasPrevProbed := entry.hasLastProbed

	if isDetectionReady(probed) {
		var ev *toolProbeEvent
		if hasPrevEffective && detectionStatusChanged(prevEffective, probed) {
			ev = &toolProbeEvent{
				catalog:  c.catalog,
				tool:     probed.Tool,
				hasOld:   true,
				old:      prevEffective,
				probed:   probed,
				duration: duration,
			}
		} else if hasPrevProbed && !isDetectionReady(prevProbed) {
			ev = &toolProbeEvent{
				catalog:  c.catalog,
				tool:     probed.Tool,
				hasOld:   true,
				old:      prevProbed,
				probed:   probed,
				duration: duration,
			}
		}
		entry.hasEffective = true
		entry.effective = probed
		entry.hasLastProbed = true
		entry.lastProbed = probed
		entry.consecutiveFailures = 0
		entry.retryAttempt = 0
		entry.nextRetryAt = time.Time{}
		return ev, hasPrevEffective && !wasReady
	}

	// Steady-state absent tool: never installed before and still not installed.
	if isSteadyNotInstalled(probed) &&
		(!hasPrevEffective || !prevEffective.Installed) &&
		(!hasPrevProbed || !prevProbed.Installed) {
		entry.hasEffective = true
		entry.effective = probed
		entry.hasLastProbed = true
		entry.lastProbed = probed
		entry.consecutiveFailures = 0
		entry.retryAttempt = 0
		entry.nextRetryAt = time.Time{}
		return nil, false
	}

	entry.consecutiveFailures++
	entry.hasLastProbed = true
	entry.lastProbed = probed

	// Debounce transitions out of ready state unless the caller explicitly forced a refresh.
	if wasReady && !force && entry.consecutiveFailures < policy.degradeThreshold {
		retryIn := policy.retryInterval
		entry.nextRetryAt = now.Add(retryIn)
		return &toolProbeEvent{
			catalog:             c.catalog,
			tool:                probed.Tool,
			hasOld:              true,
			old:                 prevEffective,
			probed:              probed,
			duration:            duration,
			consecutiveFailures: entry.consecutiveFailures,
			gracePreserved:      true,
			retryIn:             retryIn,
		}, false
	}

	// Confirmed degradation, forced probe, or initial non-ready probe: publish the probed state.
	entry.hasEffective = true
	entry.effective = probed

	var retryIn time.Duration
	if isSteadyNotInstalled(probed) {
		// Confirmed uninstall: stop fast retries and return to normal full refresh cadence.
		entry.retryAttempt = 0
		entry.nextRetryAt = time.Time{}
	} else {
		if wasReady {
			entry.retryAttempt = 1
		} else {
			entry.retryAttempt++
		}
		retryIn = toolRetryBackoff(policy.retryInterval, policy.fullInterval, entry.retryAttempt)
		if retryIn > 0 {
			entry.nextRetryAt = now.Add(retryIn)
		} else {
			entry.nextRetryAt = time.Time{}
		}
	}

	shouldLog := !hasPrevEffective ||
		detectionStatusChanged(prevEffective, probed) ||
		(hasPrevProbed && detectionStatusChanged(prevProbed, probed)) ||
		isProbeFailure(probed)
	if !shouldLog {
		return nil, false
	}

	return &toolProbeEvent{
		catalog:             c.catalog,
		tool:                probed.Tool,
		hasOld:              hasPrevEffective,
		old:                 prevEffective,
		probed:              probed,
		duration:            duration,
		consecutiveFailures: entry.consecutiveFailures,
		gracePreserved:      false,
		retryIn:             retryIn,
	}, false
}

// isDetectionReady reports whether a tool probe result represents a healthy, dispatchable tool.
func isDetectionReady(d tools.Detection) bool {
	if !d.Installed {
		return false
	}
	if d.Reason != "" {
		return false
	}
	if d.VersionSupported != nil && !*d.VersionSupported {
		return false
	}
	if d.Authenticated != nil && !*d.Authenticated {
		return false
	}
	if isTransientAuthNote(d.AuthNote) {
		return false
	}
	return true
}

func isTransientAuthNote(note string) bool {
	return note == "auth_status_unavailable" || note == "auth_status_unreadable"
}

func isSteadyNotInstalled(d tools.Detection) bool {
	return !d.Installed && d.Reason == "not_installed"
}

func isProbeFailure(d tools.Detection) bool {
	if isTransientAuthNote(d.AuthNote) {
		return true
	}
	switch d.Reason {
	case "lookup_failed", "version_probe_failed", "version_unknown", "probe_canceled":
		return true
	default:
		return false
	}
}

func detectionStatusChanged(old, cur tools.Detection) bool {
	return old.Installed != cur.Installed ||
		!boolPtrEqual(old.VersionSupported, cur.VersionSupported) ||
		!boolPtrEqual(old.Authenticated, cur.Authenticated) ||
		old.Reason != cur.Reason ||
		old.AuthNote != cur.AuthNote
}

func boolPtrEqual(a, b *bool) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func formatBoolPtr(v *bool) string {
	if v == nil {
		return "unknown"
	}
	if *v {
		return "yes"
	}
	return "no"
}

// toolRetryBackoff doubles retryInterval on each confirmed failure and returns 0 once it reaches fullInterval.
func toolRetryBackoff(retryInterval, fullInterval time.Duration, attempt int) time.Duration {
	if retryInterval <= 0 || fullInterval <= 0 || retryInterval >= fullInterval {
		return 0
	}
	if attempt < 1 {
		attempt = 1
	}
	shift := attempt - 1
	if shift > 6 {
		shift = 6
	}
	delay := retryInterval * time.Duration(1<<shift)
	if delay <= 0 || delay >= fullInterval {
		return 0
	}
	return delay
}

func (m *Manager) toolRefreshInterval() time.Duration {
	if m.ToolRefresh > 0 {
		return m.ToolRefresh
	}
	return defaultToolRefresh
}

func (m *Manager) toolRetryInterval() time.Duration {
	retry := m.ToolRetryRefresh
	if retry <= 0 {
		retry = defaultToolRetryRefresh
	}
	if full := m.toolRefreshInterval(); retry > full {
		return full
	}
	return retry
}

func (m *Manager) toolDegradeThreshold() int {
	if m.ToolDegradeThreshold > 0 {
		return m.ToolDegradeThreshold
	}
	return defaultToolDegradeThreshold
}

func (m *Manager) toolPolicy() toolCachePolicy {
	return toolCachePolicy{
		fullInterval:     m.toolRefreshInterval(),
		retryInterval:    m.toolRetryInterval(),
		degradeThreshold: m.toolDegradeThreshold(),
	}
}

func (m *Manager) now() time.Time {
	if m.nowFunc != nil {
		return m.nowFunc()
	}
	return time.Now()
}

// toolBatchTimeout bounds an entire DetectAll pass without letting one slow tool starve others.
func (m *Manager) toolBatchTimeout(detector *tools.Detector) time.Duration {
	perTool := m.toolProbeTimeout()
	if detector != nil && len(detector.Only) == 1 {
		return 2 * perTool
	}
	return 6 * perTool
}

// toolSingleTimeout bounds an isolated single-tool probe pass.
func (m *Manager) toolSingleTimeout() time.Duration {
	return 2 * m.toolProbeTimeout()
}

func (m *Manager) detectAllIsolated(ctx context.Context, detector *tools.Detector) ([]tools.Detection, time.Duration) {
	if detector == nil {
		return nil, 0
	}
	started := time.Now()
	batchCtx, cancel := context.WithTimeout(ctx, m.toolBatchTimeout(detector))
	defer cancel()
	return detector.DetectAll(batchCtx), time.Since(started)
}

func (m *Manager) detectSubsetIsolated(ctx context.Context, detector *tools.Detector, subset []tools.Tool) ([]tools.Detection, time.Duration) {
	if detector == nil || len(subset) == 0 {
		return nil, 0
	}
	started := time.Now()
	out := make([]tools.Detection, len(subset))
	sem := make(chan struct{}, maxConcurrentToolRetries)
	var wg sync.WaitGroup
	for i, tool := range subset {
		wg.Add(1)
		go func(index int, t tools.Tool) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				out[index] = tools.Detection{
					Tool:   t,
					Reason: "probe_canceled",
				}
				return
			}
			defer func() { <-sem }()
			toolCtx, cancel := context.WithTimeout(ctx, m.toolSingleTimeout())
			defer cancel()
			out[index] = detector.Detect(toolCtx, t)
		}(i, tool)
	}
	wg.Wait()
	return out, time.Since(started)
}

func (m *Manager) logToolProbeEvents(events []toolProbeEvent) {
	for _, ev := range events {
		m.logToolProbeEvent(ev)
	}
}

func (m *Manager) logToolProbeEvent(ev toolProbeEvent) {
	eventName := "tool_probe_state_changed"
	if ev.gracePreserved {
		eventName = "tool_probe_degraded_pending"
	} else if !ev.hasOld && !isDetectionReady(ev.probed) {
		eventName = "tool_probe_failed"
	} else if ev.hasOld && !detectionStatusChanged(ev.old, ev.probed) && isProbeFailure(ev.probed) {
		eventName = "tool_probe_failed"
	}

	args := []any{
		"tool", string(ev.tool),
		"catalog", ev.catalog,
		"duration_ms", ev.duration.Milliseconds(),
		"new_installed", ev.probed.Installed,
		"new_version_supported", formatBoolPtr(ev.probed.VersionSupported),
		"new_authenticated", formatBoolPtr(ev.probed.Authenticated),
		"reason", ev.probed.Reason,
		"auth_note", ev.probed.AuthNote,
		"consecutive_failures", ev.consecutiveFailures,
		"grace_preserved", ev.gracePreserved,
	}
	if ev.hasOld {
		args = append(args,
			"old_installed", ev.old.Installed,
			"old_version_supported", formatBoolPtr(ev.old.VersionSupported),
			"old_authenticated", formatBoolPtr(ev.old.Authenticated),
			"old_reason", ev.old.Reason,
			"old_auth_note", ev.old.AuthNote,
		)
	}
	if ev.retryIn > 0 {
		args = append(args, "retry_in", ev.retryIn.String())
	}
	m.log("warn", eventName, args...)
}
