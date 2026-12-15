package metrics

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	cgconfig "flashcat.cloud/categraf/config"
	"flashcat.cloud/categraf/inputs"
	_ "flashcat.cloud/categraf/inputs/cpu"
	_ "flashcat.cloud/categraf/inputs/disk"
	_ "flashcat.cloud/categraf/inputs/diskio"
	_ "flashcat.cloud/categraf/inputs/dns_query"
	_ "flashcat.cloud/categraf/inputs/docker"
	_ "flashcat.cloud/categraf/inputs/http_response"
	_ "flashcat.cloud/categraf/inputs/mem"
	_ "flashcat.cloud/categraf/inputs/mysql"
	_ "flashcat.cloud/categraf/inputs/net"
	_ "flashcat.cloud/categraf/inputs/net_response"
	_ "flashcat.cloud/categraf/inputs/nginx"
	_ "flashcat.cloud/categraf/inputs/ping"
	_ "flashcat.cloud/categraf/inputs/postgresql"
	_ "flashcat.cloud/categraf/inputs/processes"
	_ "flashcat.cloud/categraf/inputs/procstat"
	_ "flashcat.cloud/categraf/inputs/prometheus"
	_ "flashcat.cloud/categraf/inputs/redis"
	_ "flashcat.cloud/categraf/inputs/system"
	_ "flashcat.cloud/categraf/inputs/x509_cert"
	"flashcat.cloud/categraf/types"
	"github.com/BurntSushi/toml"
	"github.com/prometheus/prometheus/prompb"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

var initCategraf sync.Once

// defaultHostInputs are collected automatically on every enrolled machine.
var defaultHostInputs = []string{"cpu", "mem", "disk", "diskio", "net", "system", "processes"}

// hostInputPlugins lists host-local Categraf plugins that run on every targeted machine.
var hostInputPlugins = map[string]bool{
	"cpu":       true,
	"mem":       true,
	"disk":      true,
	"diskio":    true,
	"net":       true,
	"system":    true,
	"processes": true,
	"procstat":  true,
	"docker":    true,
}

func isHostInputPlugin(plugin string) bool {
	return hostInputPlugins[plugin]
}

// supportedInputs lists all Categraf plugins compiled into the daemon.
var supportedInputs = map[string]bool{
	"cpu":           true,
	"mem":           true,
	"disk":          true,
	"diskio":        true,
	"net":           true,
	"system":        true,
	"processes":     true,
	"procstat":      true,
	"prometheus":    true,
	"http_response": true,
	"net_response":  true,
	"ping":          true,
	"dns_query":     true,
	"x509_cert":     true,
	"redis":         true,
	"postgresql":    true,
	"mysql":         true,
	"nginx":         true,
	"docker":        true,
}

type categrafSettings struct {
	Interval            any
	Precision, Hostname string
	OmitHostname        bool `toml:"omit_hostname"`
	Labels              map[string]string
}

func ensureCategrafGlobals(host string) {
	// Upstream processing reads these globals. Keep them neutral and immutable;
	// per-config settings remain owned by each collector instance.
	initCategraf.Do(func() {
		cgconfig.Config = &cgconfig.ConfigType{Global: cgconfig.Global{OmitHostname: true}}
		cgconfig.HostInfo = &cgconfig.HostInfoCache{}
		cgconfig.HostInfo.SetHostname(host)
	})
}

func prepareCategraf(files []configFile) ([]collector, error) {
	if len(files) == 0 {
		return nil, nil
	}
	host, err := os.Hostname()
	if err != nil {
		return nil, err
	}
	ensureCategrafGlobals(host)
	cfg := struct{ Global categrafSettings }{Global: categrafSettings{Precision: "ms", Hostname: host}}
	if err := decodeCategraf(files[0], &cfg); err != nil {
		return nil, err
	}
	c := cfg.Global
	defaultInterval, err := readCategrafInterval(c.Interval, 15*time.Second)
	if err != nil {
		return nil, err
	}
	switch c.Precision {
	case "ms", "s", "m":
	default:
		return nil, fmt.Errorf("Categraf precision must be ms, s or m")
	}
	c.Hostname = cgconfig.Expand(c.Hostname)
	if c.Hostname == "" {
		c.Hostname = host
	}
	for k, v := range c.Labels {
		c.Labels[k] = cgconfig.Expand(v)
	}
	var jobs []collector
	for _, f := range files[1:] {
		plugin := strings.TrimPrefix(filepath.Dir(f.name), "input.")
		job, err := buildCategrafJob(plugin, f.name, f.data, defaultInterval, c, nil)
		if err != nil {
			return nil, err
		}
		jobs = append(jobs, job)
	}
	return jobs, nil
}

func prepareManagedCategraf(c v1.CollectorConfig) ([]collector, []string, error) {
	if c.Revision < 1 || !c.Valid() {
		return nil, nil, fmt.Errorf("invalid managed collector settings")
	}
	if !c.Enabled && len(c.Plugins) == 0 {
		return nil, nil, nil
	}
	host, err := os.Hostname()
	if err != nil {
		host = "localhost"
	}
	ensureCategrafGlobals(host)
	settings := categrafSettings{
		Precision: "ms",
		Hostname:  host,
	}
	defaultInterval := time.Duration(c.IntervalSeconds) * time.Second
	if defaultInterval < minInterval || defaultInterval > maxInterval {
		defaultInterval = 15 * time.Second
	}

	var jobs []collector
	var pluginErrors []string
	overriddenDefaults := map[string]bool{}
	for _, p := range c.Plugins {
		if p.ScopeKind == "machine" || p.ScopeKind == "workspace" {
			overriddenDefaults[p.Plugin] = true
		}
	}

	if c.Enabled && c.DefaultsEnabled() {
		for _, plugin := range defaultHostInputs {
			if overriddenDefaults[plugin] {
				continue
			}
			extraLabels := map[string]string{
				"podgents_plugin":      plugin,
				"podgents_target_kind": "machine",
			}
			job, err := buildCategrafJob(plugin, filepath.Join("input."+plugin, plugin+".toml"), nil, defaultInterval, settings, extraLabels)
			if err != nil {
				pluginErrors = append(pluginErrors, err.Error())
				continue
			}
			jobs = append(jobs, job)
		}
	}

	for _, p := range c.Plugins {
		if !supportedInputs[p.Plugin] {
			pluginErrors = append(pluginErrors, fmt.Sprintf("plugin %q is not supported", p.Plugin))
			continue
		}
		interval := defaultInterval
		if p.IntervalSeconds >= 5 && p.IntervalSeconds <= 3600 {
			interval = time.Duration(p.IntervalSeconds) * time.Second
		}
		extraLabels := map[string]string{
			"podgents_plugin":    p.Plugin,
			"podgents_config_id": p.ID,
		}
		pluginSettings := settings
		if p.ScopeKind != "" {
			extraLabels["podgents_scope_kind"] = p.ScopeKind
			if p.ScopeKind != "workspace" {
				extraLabels["podgents_target_kind"] = p.ScopeKind
			} else if !isHostInputPlugin(p.Plugin) {
				extraLabels["podgents_target_kind"] = "custom"
				extraLabels["podgents_target_id"] = p.ID
			}
		}
		if p.ScopeID != "" {
			extraLabels["podgents_scope_id"] = p.ScopeID
			extraLabels["podgents_target_id"] = p.ScopeID
		}
		if !isHostInputPlugin(p.Plugin) && p.ScopeKind != "machine" {
			// Omit executor hostname on remote probes so failover does not split series.
			pluginSettings.OmitHostname = true
		}
		for k, v := range p.Labels {
			if k != "" && v != "" {
				extraLabels[k] = v
			}
		}
		name := filepath.Join("input."+p.Plugin, p.ID+".toml")
		job, err := buildCategrafJob(p.Plugin, name, []byte(p.TOML), interval, pluginSettings, extraLabels)
		if err != nil {
			pluginErrors = append(pluginErrors, err.Error())
			continue
		}
		jobs = append(jobs, job)
	}
	if len(jobs) == 0 && len(pluginErrors) > 0 {
		return nil, pluginErrors, fmt.Errorf("%s", strings.Join(pluginErrors, "; "))
	}
	return jobs, pluginErrors, nil
}

func buildCategrafJob(plugin, fileName string, raw []byte, defaultInterval time.Duration, c categrafSettings, extraLabels map[string]string) (collector, error) {
	if !supportedInputs[plugin] {
		return collector{}, fmt.Errorf("Categraf %s: unsupported input %s", fileName, plugin)
	}
	creator, ok := inputs.InputCreators[plugin]
	if !ok {
		return collector{}, fmt.Errorf("Categraf %s: input %s not registered", fileName, plugin)
	}

	var fields map[string]any
	if len(raw) > 0 {
		if _, err := toml.Decode(string(raw), &fields); err != nil {
			return collector{}, fmt.Errorf("Categraf %s: %w", fileName, err)
		}
	} else {
		fields = map[string]any{}
	}

	interval, err := readCategrafInterval(fields["interval"], defaultInterval)
	if err != nil {
		return collector{}, fmt.Errorf("Categraf %s: %w", fileName, err)
	}
	if c.Precision == "m" && interval < time.Minute {
		return collector{}, fmt.Errorf("Categraf %s: minute precision requires an interval of at least one minute", fileName)
	}
	delete(fields, "interval")
	for _, key := range []string{"relabel_configs", "processor_enum", "debugmod", "metricsdropfilter", "metricspassfilter"} {
		if _, exists := fields[key]; exists {
			return collector{}, fmt.Errorf("Categraf %s: unsupported field %s", fileName, key)
		}
	}

	var encoded strings.Builder
	if len(fields) > 0 {
		if err := toml.NewEncoder(&encoded).Encode(fields); err != nil {
			return collector{}, err
		}
	}

	in := creator()
	if err := decodeCategraf(configFile{name: fileName, data: []byte(encoded.String())}, in); err != nil {
		return collector{}, err
	}
	if err := in.InitInternalConfig(); err != nil {
		return collector{}, fmt.Errorf("Categraf %s: %w", fileName, err)
	}
	if err := inputs.MayInit(in); err != nil {
		return collector{}, fmt.Errorf("Categraf %s: %w", fileName, err)
	}
	return collector{
		name:     "categraf." + plugin,
		interval: interval,
		gather: func() ([]prompb.TimeSeries, error) {
			return collectCategraf(in, c, extraLabels)
		},
	}, nil
}

func decodeCategraf(f configFile, dst any) error {
	meta, err := toml.Decode(string(f.data), dst)
	if err != nil {
		return fmt.Errorf("Categraf %s: %w", f.name, err)
	}
	if keys := meta.Undecoded(); len(keys) > 0 {
		return fmt.Errorf("Categraf %s: unsupported fields %v", f.name, keys)
	}
	return nil
}

func readCategrafInterval(value any, fallback time.Duration) (time.Duration, error) {
	var interval time.Duration
	var err error
	switch v := value.(type) {
	case nil:
		interval = fallback
	case int64:
		if v >= 1 && v <= int64(maxInterval/time.Second) {
			interval = time.Duration(v) * time.Second
		}
	case float64:
		if v >= 1 && v <= maxInterval.Seconds() {
			interval = time.Duration(v * float64(time.Second))
		}
	case string:
		interval, err = time.ParseDuration(v)
	}
	if err != nil || interval < minInterval || interval > maxInterval {
		return 0, fmt.Errorf("Categraf interval must be between %s and %s", minInterval, maxInterval)
	}
	return interval, nil
}

func collectCategraf(in inputs.Input, c categrafSettings, extraLabels map[string]string) ([]prompb.TimeSeries, error) {
	samples := types.NewSampleList()
	inputs.MayGather(in, samples)
	if samples.Len() > maxSeriesPerGather {
		return nil, fmt.Errorf("input exceeded the sample limit")
	}
	var series []prompb.TimeSeries
	for _, s := range in.Process(samples).PopBackAll() {
		for k, v := range c.Labels {
			if _, exists := s.Labels[k]; !exists {
				s.Labels[k] = v
			}
		}
		for k, v := range extraLabels {
			if _, exists := s.Labels[k]; !exists {
				s.Labels[k] = v
			}
		}
		if _, exists := s.Labels["agent_hostname"]; !exists && !c.OmitHostname {
			s.Labels["agent_hostname"] = c.Hostname
		}
		if ts := s.ConvertTimeSeries(c.Precision); ts != nil {
			series = append(series, *ts)
		}
	}
	return series, nil
}
