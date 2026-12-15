package infra

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

const (
	// Background probes are debounced so one failed or recovered probe does not flip the visible
	// state. The collector probes every 30s, so four failed probes take about two minutes, the same
	// window the cluster.unreachable alert uses before it fires.
	probeFailureThreshold  = 4
	probeRecoveryThreshold = 2
	// clusterObservationTTL is how long a persisted observation stays current. It is longer than a
	// probe cycle so a slow cycle does not mark every cluster stale, and shorter than the time a
	// silent collector needs to be noticed.
	clusterObservationTTL = 5 * time.Minute
)

// ClusterProbeOutcome is how one background probe of a cluster API ended.
type ClusterProbeOutcome int

const (
	// ClusterProbeReachable means the cluster API answered with node data.
	ClusterProbeReachable ClusterProbeOutcome = iota
	// ClusterProbeUnreachable means the API never answered: network, TLS or timeout.
	ClusterProbeUnreachable
	// ClusterProbeDenied means the API answered but rejected the platform credentials.
	ClusterProbeDenied
	// ClusterProbeFaulted means the API answered with an error status: the connection works and the
	// cluster itself is faulty, which is not the same as an unreachable cluster.
	ClusterProbeFaulted
	// ClusterProbeNoCredentials means the platform has no usable API address or credentials, so
	// reachability is unknown rather than healthy.
	ClusterProbeNoCredentials
)

// ClusterProbe is one background observation of a cluster API.
type ClusterProbe struct {
	Outcome    ClusterProbeOutcome
	Detail     string
	HTTPStatus int
	Nodes      []NodeObservation
}

// probeStreak counts consecutive outcomes for one cluster so probes can be debounced.
type probeStreak struct {
	failures  int
	successes int
}

// connectCategory maps a failed probe outcome to the connectivity category and failure code shown
// to users; connection problems stay apart from cluster faults.
func connectCategory(outcome ClusterProbeOutcome) (string, string) {
	switch outcome {
	case ClusterProbeDenied:
		return "auth_failed", "auth_failed"
	case ClusterProbeNoCredentials:
		return "credentials_missing", "credentials_missing"
	case ClusterProbeUnreachable:
		return "connect_failed", "connect_failed"
	}
	return "", ""
}

// reconcilableState reports whether a background probe may move a cluster out of this state.
// Installation, detachment and destruction own the state of the cluster they operate on.
func reconcilableState(state string) bool {
	return state == string(v1.ClusterReady) || state == string(v1.ClusterDegraded) || state == string(v1.ClusterUnreachable)
}

// nextClusterState folds one probe into the visible cluster state.
//
// A failed probe only becomes visible after probeFailureThreshold consecutive failures and
// recovery needs probeRecoveryThreshold consecutive successes, so the state does not flap between
// cycles. Degraded follows the same rule as a manual re-verification: reachable, but no node is
// ready.
func nextClusterState(current string, streak probeStreak, probe ClusterProbe) (string, probeStreak) {
	if !reconcilableState(current) {
		return current, probeStreak{}
	}
	if probe.Outcome == ClusterProbeReachable || probe.Outcome == ClusterProbeFaulted {
		streak.failures = 0
		streak.successes++
		if streak.successes < probeRecoveryThreshold {
			return current, streak
		}
		if probe.Outcome == ClusterProbeFaulted || len(probe.Nodes) == 0 || readyNodeCount(probe.Nodes) < len(probe.Nodes) {
			return string(v1.ClusterDegraded), streak
		}
		return string(v1.ClusterReady), streak
	}
	streak.successes = 0
	streak.failures++
	if streak.failures < probeFailureThreshold {
		return current, streak
	}
	return string(v1.ClusterUnreachable), streak
}

// readyNodeCount counts nodes the cluster API reports as Ready.
func readyNodeCount(nodes []NodeObservation) int {
	ready := 0
	for _, node := range nodes {
		if node.Ready {
			ready++
		}
	}
	return ready
}

// clusterConnectivity builds the connectivity evidence of one probe. A failed probe is evidence,
// not an operation failure, so it never becomes the record's last_error.
func clusterConnectivity(probe ClusterProbe, now time.Time) Connectivity {
	if probe.Outcome == ClusterProbeReachable {
		return Connectivity{State: "reachable", HTTPStatus: probe.HTTPStatus, CheckedAt: &now}
	}
	if probe.Outcome == ClusterProbeFaulted {
		return Connectivity{
			State: "reachable", Category: "cluster_fault", Detail: probe.Detail,
			HTTPStatus: probe.HTTPStatus, CheckedAt: &now,
		}
	}
	category, _ := connectCategory(probe.Outcome)
	return Connectivity{
		State: "unreachable", Category: category, Detail: probe.Detail,
		HTTPStatus: probe.HTTPStatus, CheckedAt: &now,
	}
}

// RecordClusterProbe persists one background probe: connectivity evidence, last error, node
// observations and the debounced state.
//
// Only clusters that are already running move; a cluster in the middle of an operation keeps the
// state and evidence that operation writes. Node observations are only taken from a probe that
// reached the cluster, so a stale observation is never rewritten as a fresh one.
func (s *Service) RecordClusterProbe(ctx context.Context, workspaceID, clusterID string, probe ClusterProbe) error {
	if !isUUID(clusterID) {
		return errInvalid("cluster_id", "")
	}
	now := s.now()
	var current string
	err := s.pool.QueryRow(ctx, `
		SELECT state FROM clusters
		WHERE workspace_id = $1 AND id = $2 AND detached_at IS NULL AND destroyed_at IS NULL`,
		workspaceID, clusterID).Scan(&current)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			s.storeProbeStreak(clusterID, probeStreak{})
			return nil
		}
		return errUnavailable("")
	}

	next, streak := nextClusterState(current, s.probeStreak(clusterID), probe)
	s.storeProbeStreak(clusterID, streak)
	if !reconcilableState(current) {
		return nil
	}
	connectivity := clusterConnectivity(probe, now)

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return errUnavailable("")
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if probe.Outcome == ClusterProbeReachable {
		if err := s.upsertObservedNodes(ctx, tx, workspaceID, clusterID, probe.Nodes, now); err != nil {
			return err
		}
	}
	// The state only changes on a settled verdict, so updated_at and version keep marking real
	// transitions instead of the probe cadence.
	// A probe that reaches the cluster clears the previous failure, the same as a manual
	// re-verification; a failed one leaves last_error to the operation that produced it.
	if _, err := tx.Exec(ctx, `
		UPDATE clusters SET connectivity = $3,
		       last_error = CASE WHEN $4 THEN NULL ELSE last_error END,
		       state = CASE WHEN state <> $5 THEN $5 ELSE state END,
		       updated_at = CASE WHEN state <> $5 THEN $6 ELSE updated_at END,
		       version = version + CASE WHEN state <> $5 THEN 1 ELSE 0 END
		WHERE workspace_id = $1 AND id = $2 AND state IN ('ready', 'degraded', 'unreachable')`,
		workspaceID, clusterID, marshaled(connectivity),
		probe.Outcome == ClusterProbeReachable || probe.Outcome == ClusterProbeFaulted, next, now); err != nil {
		return errUnavailable("")
	}
	if err := tx.Commit(ctx); err != nil {
		return errUnavailable("")
	}
	return nil
}

func (s *Service) probeStreak(clusterID string) probeStreak {
	s.probeMu.Lock()
	defer s.probeMu.Unlock()
	return s.probeStreaks[clusterID]
}

func (s *Service) storeProbeStreak(clusterID string, streak probeStreak) {
	s.probeMu.Lock()
	defer s.probeMu.Unlock()
	if streak.failures == 0 && streak.successes == 0 {
		delete(s.probeStreaks, clusterID)
		return
	}
	if s.probeStreaks == nil {
		s.probeStreaks = map[string]probeStreak{}
	}
	s.probeStreaks[clusterID] = streak
}

// staleConnectivity marks an observation that is no longer current; an old result is never
// presented as the cluster's present state.
func (s *Service) staleConnectivity(connectivity Connectivity) Connectivity {
	if connectivity.CheckedAt == nil || connectivity.State == "unknown" {
		return connectivity
	}
	if s.now().Sub(*connectivity.CheckedAt) <= clusterObservationTTL {
		return connectivity
	}
	connectivity.State = "stale"
	if connectivity.Detail == "" {
		connectivity.Detail = "观测结果已过期，等待后台重新探测"
	}
	return connectivity
}
