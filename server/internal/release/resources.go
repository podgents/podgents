package release

import (
	"context"
	"time"
)

// ResourceUsage is a summary of real resource usage for an (app, environment, cluster).
//
// Data comes from the cluster metrics API (metrics.k8s.io), the same read path as
// instance observation (/instances); no separate collection infrastructure is used.
// An empty MissingReason means real samples exist; non-empty means no samples, in
// which case the numbers are meaningless and callers must never treat them as 0.
type ResourceUsage struct {
	AppID         string
	EnvironmentID string
	ClusterID     string
	Namespace     string
	CPUMillicores int64
	MemoryBytes   int64
	Pods          int
	SampledAt     *time.Time
	MissingReason string
}

// Sample missing reason codes (stable machine codes, localized by the UI).
const (
	// SampleMissingNoSamples: the metrics API is available but the target has no usable Pod samples.
	SampleMissingNoSamples = "no_samples"
	// SampleMissingUnavailable: the cluster is unreachable, credentials are missing, or the metrics API is unavailable.
	SampleMissingUnavailable = "metrics_unavailable"
)

// SampleResourceUsage collects real resource usage for an app environment once for stats aggregation.
//
// It only reads once and aggregates: it writes no release evidence and changes no target state;
// the stats side decides caching and TTL.
func (s *Service) SampleResourceUsage(ctx context.Context, workspaceID, appID, environmentID,
	clusterID string) (ResourceUsage, error) {
	targets, err := s.selectTargets(ctx, workspaceID, appID, environmentID, []string{clusterID})
	if err != nil {
		return ResourceUsage{}, err
	}
	target := targets[0]
	usage := ResourceUsage{
		AppID: appID, EnvironmentID: environmentID, ClusterID: clusterID, Namespace: target.Namespace,
	}
	client, err := s.infra.ClusterClientFor(ctx, workspaceID, clusterID)
	if err != nil {
		// An unreachable cluster or missing credentials means no samples can be read; the caller records the missing reason rather than pretending 0.
		return usage, err
	}
	samples, metricsErr := s.podMetrics(ctx, client, target.Namespace, appID, s.now())
	if metricsErr != nil {
		usage.MissingReason = SampleMissingUnavailable
		return usage, nil
	}
	for _, sample := range samples {
		if sample == nil || sample.MissingReason != "" || sample.CPURequestedMillicores == nil || sample.MemoryBytes == nil {
			continue
		}
		usage.CPUMillicores += *sample.CPURequestedMillicores
		usage.MemoryBytes += *sample.MemoryBytes
		usage.Pods++
		if sample.SampledAt != nil && (usage.SampledAt == nil || sample.SampledAt.After(*usage.SampledAt)) {
			utc := sample.SampledAt.UTC()
			usage.SampledAt = &utc
		}
	}
	if usage.Pods == 0 {
		usage.MissingReason = SampleMissingNoSamples
	}
	return usage, nil
}
