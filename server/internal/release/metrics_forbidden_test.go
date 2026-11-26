package release

import "testing"

// TestStripMetricsKeepsStateAndMarksForbidden covers the "instances readable, metrics not" split:
// state is preserved, samples are removed, and the reason code differs from "cluster unreadable".
func TestStripMetricsKeepsStateAndMarksForbidden(t *testing.T) {
	cpu := int64(300)
	memory := int64(512)
	report := &InstanceReport{
		AppID:        "app-1",
		Completeness: "complete",
		MetricsNote:  "资源采样来自集群 metrics API",
		Clusters: []InstanceCluster{
			{
				ClusterID: "c1",
				Pods: []Instance{
					{
						Name: "p1", Phase: "Running", Ready: true,
						CPUMemory: &ResourceSample{CPURequestedMillicores: &cpu, MemoryBytes: &memory, Source: "metrics.k8s.io"},
					},
					{Name: "p2", Phase: "Pending", Ready: false},
				},
			},
		},
	}

	StripMetrics(report)

	if report.MetricsNote != MetricsForbiddenNote {
		t.Fatalf("metrics note = %q, want %q", report.MetricsNote, MetricsForbiddenNote)
	}
	pods := report.Clusters[0].Pods
	if len(pods) != 2 {
		t.Fatalf("pods = %d, want 2 (state must be preserved)", len(pods))
	}
	for _, pod := range pods {
		if pod.CPUMemory != nil {
			t.Fatalf("pod %s still exposes samples: %+v", pod.Name, pod.CPUMemory)
		}
	}
	if pods[0].Phase != "Running" || !pods[0].Ready {
		t.Fatalf("instance state must be preserved, got %+v", pods[0])
	}
	if report.Completeness != "complete" {
		t.Fatalf("completeness must not be rewritten, got %q", report.Completeness)
	}
}

// TestStripMetricsNilReport verifies that a nil report does not panic (the not-ready service path reuses the same stripping).
func TestStripMetricsNilReport(t *testing.T) {
	StripMetrics(nil)
}

