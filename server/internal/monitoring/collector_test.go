package monitoring

import "testing"

func TestReachabilityObservedStates(t *testing.T) {
	// Clusters without an API of their own must not produce a reachability sample: otherwise every
	// install reads as an unreachable cluster and fires the cluster.unreachable alert.
	for _, state := range []string{"pending", "installing", "detaching", "detached", "destroying", "destroyed"} {
		if reachabilityObserved(state) {
			t.Fatalf("state %q produced a reachability sample", state)
		}
	}
	for _, state := range []string{"ready", "degraded", "unreachable", "failed"} {
		if !reachabilityObserved(state) {
			t.Fatalf("state %q was not probed", state)
		}
	}
}
