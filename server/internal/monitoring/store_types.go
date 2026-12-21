package monitoring

import "time"

const (
	DefaultRetentionDays       = 15
	MinRetentionDays           = 1
	MaxRetentionDays           = 90
	maxFutureSkew              = 10 * time.Minute
	metricPartitionLockKey     = int64(781029384710394)
	defaultQuerySeries         = 100
	maxQuerySeriesHard         = 5000
	defaultRawQuerySeries      = 2000
	maxSamplesPerIngestRequest = 20000
)

// IngestSample represents a single time-series point pushed by a daemon or control-plane collector.
type IngestSample struct {
	MetricName string            `json:"metric_name"`
	TargetKind string            `json:"target_kind,omitempty"`
	TargetID   string            `json:"target_id,omitempty"`
	Plugin     string            `json:"plugin,omitempty"`
	Labels     map[string]string `json:"labels,omitempty"`
	Timestamp  time.Time         `json:"ts"`
	Value      float64           `json:"value"`
}

// MetricDescriptor summarizes an observed metric name in a workspace.
type MetricDescriptor struct {
	MetricName  string    `json:"metric_name"`
	TargetKind  string    `json:"target_kind"`
	Plugin      string    `json:"plugin"`
	SeriesCount int       `json:"series_count"`
	LastSeenAt  time.Time `json:"last_seen_at"`
	LastValue   float64   `json:"last_value"`
}

// LabelFacet summarizes observed values for a metric label key in a workspace.
type LabelFacet struct {
	Key    string   `json:"key"`
	Values []string `json:"values"`
}

// QueryRequest defines parameters for a range time-series query.
type QueryRequest struct {
	WorkspaceID string
	MetricName  string
	TargetKind  string
	TargetKinds []string
	TargetID    string
	TargetIDs   []string
	ClusterIDs  []string
	Plugin      string
	Labels      map[string]string
	LabelIn     map[string][]string
	From        time.Time
	To          time.Time
	StepSeconds int
	Aggregation string // avg, max, min, sum, last
	Limit       int
}

// QueryPoint is a single [unix_ms, value] sample point.
type QueryPoint struct {
	Timestamp int64   `json:"ts"`
	Value     float64 `json:"value"`
}

// QuerySeries is one labeled time series in a range query response.
type QuerySeries struct {
	SeriesID   int64             `json:"series_id"`
	MetricName string            `json:"metric_name"`
	TargetKind string            `json:"target_kind"`
	TargetID   string            `json:"target_id"`
	Plugin     string            `json:"plugin"`
	Labels     map[string]string `json:"labels"`
	Latest     float64           `json:"latest"`
	Points     []QueryPoint      `json:"points"`
}

// QueryResult is the response of a range query.
type QueryResult struct {
	MetricName  string        `json:"metric_name"`
	From        time.Time     `json:"from"`
	To          time.Time     `json:"to"`
	StepSeconds int           `json:"step_seconds"`
	Aggregation string        `json:"aggregation"`
	Series      []QuerySeries `json:"series"`
	Truncated   bool          `json:"truncated,omitempty"`
}

// TargetSnapshot summarizes live telemetry coverage for one machine, cluster, or app.
type TargetSnapshot struct {
	TargetKind    string     `json:"target_kind"`
	TargetID      string     `json:"target_id"`
	Name          string     `json:"name"`
	Status        string     `json:"status"`
	SeriesCount   int        `json:"series_count"`
	LastSeenAt    *time.Time `json:"last_seen_at,omitempty"`
	CPUPercent    *float64   `json:"cpu_percent,omitempty"`
	MemPercent    *float64   `json:"mem_percent,omitempty"`
	CPUMillicores *float64   `json:"cpu_millicores,omitempty"`
	MemoryBytes   *float64   `json:"memory_bytes,omitempty"`
	ConfigCount   int        `json:"config_count"`
}

// OverviewResult summarizes workspace monitoring coverage and default collector health.
type OverviewResult struct {
	ActiveMachines int              `json:"active_machines"`
	ActiveClusters int              `json:"active_clusters"`
	ActiveApps     int              `json:"active_apps"`
	TotalConfigs   int              `json:"total_configs"`
	EnabledConfigs int              `json:"enabled_configs"`
	TotalSeries    int              `json:"total_series"`
	ActiveSeries   int              `json:"active_series"`
	Defaults       Settings         `json:"defaults"`
	Targets        []TargetSnapshot `json:"targets"`
}
