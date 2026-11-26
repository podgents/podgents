package v1

// CollectorPluginConfig describes a single Categraf plugin configuration dispatched to a daemon.
type CollectorPluginConfig struct {
	ID              string            `json:"id"`
	Name            string            `json:"name"`
	Plugin          string            `json:"plugin"`
	ScopeKind       string            `json:"scope_kind,omitempty"`
	ScopeID         string            `json:"scope_id,omitempty"`
	IntervalSeconds int               `json:"interval_seconds"`
	Labels          map[string]string `json:"labels,omitempty"`
	TOML            string            `json:"toml"`
}

// CollectorSettings controls Categraf metrics collection on a managed machine.
type CollectorSettings struct {
	Enabled         bool                    `json:"enabled"`
	Engine          string                  `json:"engine"`
	IntervalSeconds int                     `json:"interval_seconds"`
	DefaultMetrics  *bool                   `json:"default_metrics,omitempty"`
	Plugins         []CollectorPluginConfig `json:"plugins,omitempty"`
}

// Valid checks that collector settings target Categraf with a bounded interval.
func (c CollectorSettings) Valid() bool {
	return (c.Engine == "" || c.Engine == "categraf") && c.IntervalSeconds >= 5 && c.IntervalSeconds <= 3600
}

// DefaultsEnabled reports whether built-in host metrics are enabled (defaults to true).
func (c CollectorSettings) DefaultsEnabled() bool {
	if c.DefaultMetrics == nil {
		return true
	}
	return *c.DefaultMetrics
}

// CollectorConfig pairs collector settings with a monotonic revision for optimistic concurrency.
type CollectorConfig struct {
	CollectorSettings
	Revision int64 `json:"revision"`
}

// CollectorStatus reports the collector state observed by a daemon.
type CollectorStatus struct {
	Revision      int64  `json:"revision"`
	State         string `json:"state"`
	Error         string `json:"error,omitempty"`
	ActivePlugins int    `json:"active_plugins,omitempty"`
}

// MachineCollector combines desired collector configuration with live daemon observation.
type MachineCollector struct {
	CollectorConfig
	Observed  *CollectorStatus `json:"observed,omitempty"`
	Connected bool             `json:"connected"`
}
