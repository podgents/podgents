package release

import (
	"context"
	"regexp"
	"time"

	"github.com/podgents/podgents/server/internal/logstore"
)

// HealthReceipt belongs to one completed change, including retries of the same release.
// It is independent of rollout success. Missing observations never count as zeroes.
type HealthReceipt struct {
	AppName         string         `json:"app_name,omitempty"`
	EnvironmentName string         `json:"environment_name,omitempty"`
	ID              string         `json:"id"`
	Status          string         `json:"status"`
	StartedAt       time.Time      `json:"started_at"`
	EndsAt          time.Time      `json:"ends_at"`
	ObservedAt      *time.Time     `json:"observed_at,omitempty"`
	Samples         int            `json:"samples"`
	Ready           int            `json:"ready"`
	Expected        int            `json:"expected"`
	ReadinessGap    bool           `json:"readiness_gap,omitempty"`
	UnreadyTarget   string         `json:"unready_target,omitempty"`
	Logs            *HealthLogs    `json:"logs,omitempty"`
	Metrics         *HealthMetrics `json:"metrics,omitempty"`
	RollbackID      string         `json:"rollback_release_id,omitempty"`
}

type HealthLogs struct {
	Errors     int    `json:"errors"`
	Pod        string `json:"pod,omitempty"`
	Incomplete bool   `json:"incomplete,omitempty"`
}

type HealthMetrics struct {
	Baseline    *HealthUsage `json:"baseline,omitempty"`
	Latest      *HealthUsage `json:"latest,omitempty"`
	CPUSpike    bool         `json:"cpu_spike,omitempty"`
	MemorySpike bool         `json:"memory_spike,omitempty"`
}

type HealthUsage struct {
	CPUMilli    int64     `json:"cpu_millicores"`
	MemoryBytes int64     `json:"memory_bytes"`
	At          time.Time `json:"at"`
}

func (m *HealthMetrics) record(u HealthUsage) {
	if m.Baseline == nil {
		m.Baseline = &u
		return
	}
	base := m.Baseline
	if !u.At.After(base.At) || (m.Latest != nil && !u.At.After(m.Latest.At)) {
		return
	}
	// Require a relative and an absolute jump to ignore idle noise.
	m.CPUSpike = m.CPUSpike || (u.CPUMilli >= 2*base.CPUMilli && u.CPUMilli-base.CPUMilli >= 250)
	m.MemorySpike = m.MemorySpike || (u.MemoryBytes >= 2*base.MemoryBytes && u.MemoryBytes-base.MemoryBytes >= 128<<20)
	m.Latest = &u
}

// Match severity tokens, not arbitrary words like "errorCount". Never persist log text.
var errorLevel = regexp.MustCompile(`(?i)\b(err|error|fatal|panic|critical)\b`)

func (l *HealthLogs) add(page LogPage, since, until time.Time, limit int) {
	if page.Truncated || page.Returned >= limit {
		l.Incomplete = true
	}
	for _, line := range page.Lines {
		at, err := time.Parse(time.RFC3339Nano, line.Timestamp)
		if err != nil {
			l.Incomplete = true
			continue
		}
		if !at.Before(since) && at.Before(until) && errorLevel.MatchString(line.Text) && logstore.ParseLevel(line.Text) == "error" {
			l.Errors++
			if l.Pod == "" {
				l.Pod = page.Pod
			}
		}
	}
}

func (h *HealthReceipt) conclude(partial bool) {
	switch {
	case partial || h.UnreadyTarget != "" || h.Logs.Errors > 0 || h.Metrics.CPUSpike || h.Metrics.MemorySpike:
		h.Status = "degraded"
	case h.Samples < 2 || h.Expected == 0 || h.ReadinessGap || h.Logs.Incomplete || h.Metrics.Latest == nil:
		h.Status = "inconclusive"
	default:
		h.Status = "healthy"
	}
}

func (h *HealthReceipt) beginReadiness(at time.Time) bool {
	if !at.Before(h.EndsAt) {
		return false
	}
	h.Samples++
	h.ObservedAt, h.Ready, h.Expected = &at, 0, 0
	return true
}

func (s *Service) sampleHealth(ctx context.Context, job *healthJob, now time.Time) {
	h := &job.receipt
	if h.Logs == nil {
		h.Logs = &HealthLogs{}
	}
	if h.Metrics == nil {
		h.Metrics = &HealthMetrics{}
	}
	since := h.StartedAt
	if h.ObservedAt != nil {
		since = *h.ObservedAt
	}
	if now.Sub(since) > 2*h.interval() {
		h.ReadinessGap = true
	}
	// A controller that missed the observation window cannot attest to historical readiness.
	if now.After(h.EndsAt.Add(h.interval())) {
		h.ReadinessGap, h.Logs.Incomplete = true, true
		h.conclude(job.partial)
		return
	}
	report, err := s.Instances(ctx, job.workspace, job.app, job.env, InstanceFilter{})
	clusters := map[string]InstanceCluster{}
	if err == nil {
		for _, c := range report.Clusters {
			clusters[c.ClusterID] = c
		}
	}
	// Only timestamped signals can be backfilled after the window closes.
	until := s.now()
	live := h.beginReadiness(until)
	if !live {
		until = h.EndsAt
	}
	usage := HealthUsage{}
	complete := true
	for _, target := range job.targets {
		if target.State != "succeeded" {
			continue
		}
		expected := target.Replicas
		for _, component := range job.components {
			expected += component.Replicas
		}
		if expected == 0 {
			continue
		}
		if live {
			h.Expected += expected
		}
		c, ok := clusters[target.ClusterID]
		if !ok || c.Error != "" || c.Namespace != target.Namespace {
			if live {
				h.ReadinessGap = true
			}
			h.Logs.Incomplete, complete = true, false
			continue
		}
		ready, total := 0, 0
		for _, pod := range c.Pods {
			if pod.Deleting {
				continue
			}
			total++
			if live {
				if pod.Ready {
					ready++
				} else if h.UnreadyTarget == "" {
					h.UnreadyTarget = pod.Name
				}
			}
			m := pod.CPUMemory
			if m == nil || m.Stale || m.SampledAt == nil || m.SampledAt.Before(h.StartedAt) || !m.SampledAt.Before(h.EndsAt) || m.CPURequestedMillicores == nil || m.MemoryBytes == nil {
				complete = false
			} else {
				usage.CPUMilli += *m.CPURequestedMillicores
				usage.MemoryBytes += *m.MemoryBytes
				if usage.At.IsZero() || m.SampledAt.Before(usage.At) {
					usage.At = *m.SampledAt
				}
			}
			page, err := s.Logs(ctx, job.workspace, job.app, job.env, LogQuery{ClusterID: c.ClusterID, Pod: pod.Name, Since: since.Format(time.RFC3339Nano)})
			if err != nil {
				h.Logs.Incomplete = true
				continue
			}
			h.Logs.add(page, since, until, s.opts.MaxLogLines)
		}
		if total != expected {
			complete = false
		}
		if live {
			h.Ready += ready
			if ready < expected && h.UnreadyTarget == "" {
				h.UnreadyTarget = firstNonEmpty(c.Cluster, c.ClusterID)
			}
		}
	}
	if complete && !usage.At.IsZero() {
		h.Metrics.record(usage)
	}
	if !until.Before(h.EndsAt) {
		h.conclude(job.partial)
	}
}
