package metrics

import (
	"fmt"
	"math"
	"os"
	"path"
	"strings"
	"time"
)

type pluginBuilder func(fileName string, raw []byte) (nativePlugin, error)

type nativePlugin interface {
	common() *commonPluginConfig
	gather(out *sampleSink) error
}

type commonPluginConfig struct {
	IntervalTimes     int64             `toml:"interval_times"`
	Labels            map[string]string `toml:"labels"`
	MetricsPass       []string          `toml:"metrics_pass"`
	MetricsDrop       []string          `toml:"metrics_drop"`
	MetricsNamePrefix string            `toml:"metrics_name_prefix"`
	LabelsPass        []string          `toml:"labels_pass"`
	LabelsDrop        []string          `toml:"labels_drop"`

	passFilter *globFilter
	dropFilter *globFilter
}

func (c *commonPluginConfig) initCommon() error {
	for k, v := range c.Labels {
		c.Labels[k] = expandEnvValue(v)
	}
	var err error
	if c.passFilter, err = compileGlobFilter(c.MetricsPass); err != nil {
		return fmt.Errorf("invalid metrics_pass pattern: %w", err)
	}
	if c.dropFilter, err = compileGlobFilter(c.MetricsDrop); err != nil {
		return fmt.Errorf("invalid metrics_drop pattern: %w", err)
	}
	return nil
}

type globFilter struct {
	patterns []string
}

func compileGlobFilter(patterns []string) (*globFilter, error) {
	if len(patterns) == 0 {
		return nil, nil
	}
	cleaned := make([]string, 0, len(patterns))
	for _, p := range patterns {
		if _, err := path.Match(p, ""); err != nil {
			return nil, fmt.Errorf("invalid pattern %q: %w", p, err)
		}
		cleaned = append(cleaned, p)
	}
	return &globFilter{patterns: cleaned}, nil
}

func (f *globFilter) match(value string) bool {
	if f == nil || len(f.patterns) == 0 {
		return false
	}
	for _, p := range f.patterns {
		if ok, _ := path.Match(p, value); ok {
			return true
		}
	}
	return false
}

type sampleSink struct {
	ts          int64
	common      *commonPluginConfig
	global      categrafSettings
	extraLabels map[string]string
	series      []TimeSeries
	overflow    bool
}

func (s *sampleSink) add(name string, value float64, metricLabels map[string]string, instLabels ...map[string]string) {
	if s.overflow || math.IsNaN(value) || math.IsInf(value, 0) {
		return
	}
	if s.common != nil && s.common.MetricsNamePrefix != "" {
		name = s.common.MetricsNamePrefix + name
	}
	if s.common != nil {
		if s.common.passFilter != nil && !s.common.passFilter.match(name) {
			return
		}
		if s.common.dropFilter != nil && s.common.dropFilter.match(name) {
			return
		}
	}
	if len(s.series) >= maxSeriesPerGather {
		s.overflow = true
		return
	}

	hasCommonLabels := s.common != nil && (len(s.common.Labels) > 0 || len(s.common.LabelsDrop) > 0 || len(s.common.LabelsPass) > 0)
	hasInstLabels := false
	for _, extra := range instLabels {
		if len(extra) > 0 {
			hasInstLabels = true
			break
		}
	}
	if !hasCommonLabels && !hasInstLabels && len(s.global.Labels) == 0 && len(s.extraLabels) == 0 {
		capHint := 1 + len(metricLabels)
		if !s.global.OmitHostname && s.global.Hostname != "" {
			capHint++
		}
		labels := make([]Label, 0, capHint)
		labels = append(labels, Label{Name: "__name__", Value: name})
		hasHost := false
		for k, v := range metricLabels {
			if k == "" || k == "__name__" {
				continue
			}
			if k == "agent_hostname" {
				hasHost = true
			}
			labels = append(labels, Label{Name: k, Value: v})
		}
		if !hasHost && !s.global.OmitHostname && s.global.Hostname != "" {
			labels = append(labels, Label{Name: "agent_hostname", Value: s.global.Hostname})
		}
		s.series = append(s.series, TimeSeries{
			Labels:  labels,
			Samples: []Sample{{Value: value, Timestamp: s.ts}},
		})
		return
	}

	// Merge labels by precedence: metric -> instance -> plugin -> global -> extra -> hostname.
	totalHint := 2 + len(metricLabels) + len(s.global.Labels) + len(s.extraLabels)
	if s.common != nil {
		totalHint += len(s.common.Labels)
	}
	merged := make(map[string]string, totalHint)
	mergeLabels(merged, metricLabels)
	for _, extra := range instLabels {
		mergeLabels(merged, extra)
	}
	if s.common != nil {
		mergeLabels(merged, s.common.Labels)
	}
	mergeLabels(merged, s.global.Labels)
	mergeLabels(merged, s.extraLabels)
	if !s.global.OmitHostname && s.global.Hostname != "" {
		if _, exists := merged["agent_hostname"]; !exists {
			merged["agent_hostname"] = s.global.Hostname
		}
	}
	if s.common != nil && len(s.common.LabelsDrop) > 0 {
		for _, drop := range s.common.LabelsDrop {
			delete(merged, drop)
		}
	}
	if s.common != nil && len(s.common.LabelsPass) > 0 {
		keep := sliceToSet(s.common.LabelsPass)
		for k := range merged {
			if !keep[k] {
				delete(merged, k)
			}
		}
	}

	labels := make([]Label, 0, len(merged)+1)
	labels = append(labels, Label{Name: "__name__", Value: name})
	for k, v := range merged {
		if k == "__name__" {
			continue
		}
		labels = append(labels, Label{Name: k, Value: v})
	}
	s.series = append(s.series, TimeSeries{
		Labels:  labels,
		Samples: []Sample{{Value: value, Timestamp: s.ts}},
	})
}

func mergeLabels(dst, src map[string]string) {
	for k, v := range src {
		if k == "" {
			continue
		}
		if _, exists := dst[k]; !exists {
			dst[k] = v
		}
	}
}

func expandEnvValue(raw string) string {
	if !strings.Contains(raw, "$") {
		return raw
	}
	return os.Expand(raw, func(key string) string {
		if name, fallback, ok := strings.Cut(key, ":-"); ok {
			if val := os.Getenv(name); val != "" {
				return val
			}
			return fallback
		}
		return os.Getenv(key)
	})
}

func truncateTimestamp(now time.Time, precision string) int64 {
	switch precision {
	case "s":
		return now.Unix() * 1000
	case "m":
		return now.Truncate(time.Minute).UnixMilli()
	default:
		return now.UnixMilli()
	}
}

func parseDurationField(raw any, fallback time.Duration) (time.Duration, error) {
	switch v := raw.(type) {
	case nil:
		return fallback, nil
	case string:
		v = strings.TrimSpace(v)
		if v == "" {
			return fallback, nil
		}
		return time.ParseDuration(v)
	case int64:
		if v <= 0 {
			return fallback, nil
		}
		return time.Duration(v) * time.Second, nil
	case float64:
		if v <= 0 {
			return fallback, nil
		}
		return time.Duration(v * float64(time.Second)), nil
	default:
		return 0, fmt.Errorf("invalid duration value %T", raw)
	}
}
