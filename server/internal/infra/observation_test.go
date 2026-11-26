package infra

import (
	"testing"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

func TestNextClusterStateDebouncesProbes(t *testing.T) {
	unreachable := ClusterProbe{Outcome: ClusterProbeUnreachable}
	reached := ClusterProbe{
		Outcome: ClusterProbeReachable,
		Nodes:   []NodeObservation{{Name: "n1", Ready: true}},
	}

	// A blip is not a state change: the cluster stays ready until the failure threshold is reached.
	state, streak := nextClusterState(string(v1.ClusterReady), probeStreak{}, unreachable)
	for attempt := 1; attempt < probeFailureThreshold; attempt++ {
		if state != string(v1.ClusterReady) {
			t.Fatalf("attempt %d flipped state to %q", attempt, state)
		}
		state, streak = nextClusterState(state, streak, unreachable)
	}
	if state != string(v1.ClusterUnreachable) {
		t.Fatalf("state = %q after %d failures, want unreachable", state, probeFailureThreshold)
	}

	// Recovery is debounced as well, so a single answered probe does not end an outage.
	state, streak = nextClusterState(state, streak, reached)
	if state != string(v1.ClusterUnreachable) {
		t.Fatalf("state = %q after one success, want unreachable", state)
	}
	state, _ = nextClusterState(state, streak, reached)
	if state != string(v1.ClusterReady) {
		t.Fatalf("state = %q after %d successes, want ready", state, probeRecoveryThreshold)
	}
}

func TestNextClusterStateKeepsOperationStates(t *testing.T) {
	for _, current := range []string{
		string(v1.ClusterPending), string(v1.ClusterInstalling), string(v1.ClusterDetaching), string(v1.ClusterDestroying),
	} {
		state, streak := nextClusterState(current, probeStreak{failures: probeFailureThreshold}, ClusterProbe{Outcome: ClusterProbeUnreachable})
		if state != current {
			t.Fatalf("probe moved %q to %q", current, state)
		}
		if streak.failures != 0 || streak.successes != 0 {
			t.Fatalf("probe kept a streak for %q: %+v", current, streak)
		}
	}
}

func TestNextClusterStateMarksDegradedWithoutReadyNodes(t *testing.T) {
	probe := ClusterProbe{
		Outcome: ClusterProbeReachable,
		Nodes:   []NodeObservation{{Name: "n1", Ready: false}},
	}
	state, streak := nextClusterState(string(v1.ClusterReady), probeStreak{}, probe)
	state, _ = nextClusterState(state, streak, probe)
	if state != string(v1.ClusterDegraded) {
		t.Fatalf("state = %q, want degraded", state)
	}
}

func TestClusterConnectivityCategories(t *testing.T) {
	now := time.Date(2026, 11, 25, 2, 0, 0, 0, time.UTC)
	cases := []struct {
		outcome  ClusterProbeOutcome
		state    string
		category string
	}{
		{ClusterProbeReachable, "reachable", ""},
		{ClusterProbeUnreachable, "unreachable", "connect_failed"},
		{ClusterProbeDenied, "unreachable", "auth_failed"},
		{ClusterProbeNoCredentials, "unreachable", "credentials_missing"},
		{ClusterProbeFaulted, "reachable", "cluster_fault"},
	}
	for _, item := range cases {
		connectivity := clusterConnectivity(ClusterProbe{Outcome: item.outcome, Detail: "detail"}, now)
		if connectivity.State != item.state || connectivity.Category != item.category {
			t.Fatalf("outcome %d = %s/%s, want %s/%s", item.outcome, connectivity.State, connectivity.Category, item.state, item.category)
		}
		if connectivity.CheckedAt == nil || !connectivity.CheckedAt.Equal(now) {
			t.Fatalf("outcome %d has no observation time", item.outcome)
		}
		if item.category == "" && connectivity.Detail != "" {
			t.Fatalf("reachable probe carried an error detail: %q", connectivity.Detail)
		}
		if item.category != "" && connectivity.Detail == "" {
			t.Fatalf("outcome %d has no error detail", item.outcome)
		}
	}
}

func TestFaultedProbeIsNotUnreachable(t *testing.T) {
	// An API that answers with an error status is reachable: the cluster is faulty, not gone.
	probe := ClusterProbe{Outcome: ClusterProbeFaulted, HTTPStatus: 503, Detail: "集群 API 返回异常状态（HTTP 503）"}
	state, streak := nextClusterState(string(v1.ClusterReady), probeStreak{}, probe)
	state, _ = nextClusterState(state, streak, probe)
	if state != string(v1.ClusterDegraded) {
		t.Fatalf("state = %q, want degraded", state)
	}
	connectivity := clusterConnectivity(probe, time.Now().UTC())
	if connectivity.State != "reachable" || connectivity.Category != "cluster_fault" {
		t.Fatalf("connectivity = %s/%s, want reachable/cluster_fault", connectivity.State, connectivity.Category)
	}
}

func TestStaleConnectivity(t *testing.T) {
	now := time.Date(2026, 11, 25, 2, 0, 0, 0, time.UTC)
	service := &Service{now: func() time.Time { return now }}

	fresh := now.Add(-time.Minute)
	if got := service.staleConnectivity(Connectivity{State: "reachable", CheckedAt: &fresh}); got.State != "reachable" {
		t.Fatalf("fresh observation = %q, want reachable", got.State)
	}
	old := now.Add(-clusterObservationTTL - time.Minute)
	if got := service.staleConnectivity(Connectivity{State: "reachable", CheckedAt: &old}); got.State != "stale" || got.Detail == "" {
		t.Fatalf("expired observation = %q/%q, want stale with a detail", got.State, got.Detail)
	}
	if got := service.staleConnectivity(Connectivity{State: "unknown"}); got.State != "unknown" {
		t.Fatalf("unobserved cluster = %q, want unknown", got.State)
	}
}
