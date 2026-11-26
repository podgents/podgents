package machine

import (
	"context"
	"errors"
	"testing"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

type fakeArtifacts struct {
	ref ArtifactRef
	err error
}

func (f fakeArtifacts) ArtifactRef(ctx context.Context, osName, arch string) (ArtifactRef, error) {
	if f.err != nil {
		return ArtifactRef{}, f.err
	}
	return f.ref, nil
}

func testService(target string, artifacts UpdateArtifacts, minimum string) *Service {
	return &Service{opts: Options{
		TargetVersion:    target,
		UpdateArtifacts:  artifacts,
		MinDaemonVersion: minimum,
	}}
}

func TestTargetIsNewerNeverDowngrades(t *testing.T) {
	if targetIsNewer("0.4.2", "0.4.3") {
		t.Fatal("lower target must not be treated as an update")
	}
	if !targetIsNewer("0.4.3", "0.4.2") {
		t.Fatal("higher target must be an update")
	}
	if !targetIsNewer("0.4.3", "") {
		t.Fatal("unknown current version can be converged")
	}
	if !targetIsNewer("0.4.3", "dev") {
		t.Fatal("non-semver current version can be converged explicitly")
	}
	if !targetIsNewer("0.1.2.6", "0.1.2.5") {
		t.Fatal("a newer revision of the same product version must be an update")
	}
	if !targetIsNewer("0.1.2.6", "0.1.2") {
		t.Fatal("a revision must be newer than its product version")
	}
	if targetIsNewer("0.1.2", "0.1.2.6") {
		t.Fatal("an older product version must not be treated as an update")
	}
	if comparison, ok := compareSemver("0.1.2", "0.1.2.0"); !ok || comparison != 0 {
		t.Fatalf("compareSemver(0.1.2, 0.1.2.0) = %d,%v want 0,true", comparison, ok)
	}
}

func TestPlanUpdateAutoConvergesOnlyForAutoPolicy(t *testing.T) {
	service := testService("0.4.3", fakeArtifacts{ref: ArtifactRef{
		Version: "0.4.3", SHA256: "sha", URL: "https://control/api/v1/machines/artifacts/linux/amd64",
	}}, "0.4.0")

	row := machineRow{
		OS: "linux", Arch: "amd64", DaemonVersion: "0.4.2",
		UpdatePolicy: UpdatePolicyAuto,
		Capabilities: []string{CapabilityUpdateV1},
	}
	desired, _ := service.planUpdate(context.Background(), row)
	if desired == nil || desired.Reason != UpdateReasonTargetNewer {
		t.Fatalf("auto convergence not planned: %+v", desired)
	}
	if desired.Artifact.URL == "" {
		t.Fatal("artifact reference must carry a control-plane URL")
	}

	row.UpdatePolicy = UpdatePolicyNotify
	if desired, _ := service.planUpdate(context.Background(), row); desired != nil {
		t.Fatalf("notify must not auto-converge: %+v", desired)
	}

	row.UpdatePolicy = UpdatePolicyAuto
	row.Capabilities = nil
	if desired, patch := service.planUpdate(context.Background(), row); desired != nil || patch.errorCode != "update_unsupported_scope" {
		t.Fatalf("machine without update capability must be reported, not pushed: %+v %+v", desired, patch)
	}
}

func TestPlanUpdateDeliversAdminPushAndStopsAfterFailure(t *testing.T) {
	service := testService("0.4.3", fakeArtifacts{ref: ArtifactRef{
		Version: "0.4.3", SHA256: "sha", URL: "https://control/artifact",
	}}, "")

	row := machineRow{
		OS: "linux", Arch: "amd64", DaemonVersion: "0.4.2",
		DesiredDaemonVersion: "0.4.3",
		UpdateState:          UpdateStatePending,
		Capabilities:         []string{CapabilityUpdateV1},
		ForcedOperation:      true,
	}
	desired, patch := service.planUpdate(context.Background(), row)
	if desired == nil {
		t.Fatal("admin push must be delivered")
	}
	if desired.Reason != UpdateReasonAdminPush || !desired.Force {
		t.Fatalf("push semantics: %+v", desired)
	}
	if patch.clearDesired {
		t.Fatal("an unreached push must keep its desired version")
	}

	// Same target already failed: stop resending to avoid repeated bad-artifact downloads and restarts.
	row.UpdateState = UpdateStateFailed
	row.Reported = UpdateState{Phase: UpdateStateFailed, TargetVersion: "0.4.3", ErrorCode: "update_checksum_mismatch", Attempts: 1}
	if desired, patch := service.planUpdate(context.Background(), row); desired != nil || patch.phase != UpdateStateFailed {
		t.Fatalf("failed target must not be resent: %+v %+v", desired, patch)
	}

	// Admin re-request (row state back to pending) allows one retry.
	row.UpdateState = UpdateStatePending
	if desired, _ := service.planUpdate(context.Background(), row); desired == nil {
		t.Fatal("re-requested update should be retried once")
	}
}

func TestPlanUpdateReportsConvergence(t *testing.T) {
	service := testService("0.4.3", fakeArtifacts{}, "")
	row := machineRow{
		DaemonVersion: "0.4.3", DesiredDaemonVersion: "0.4.3",
		UpdateState:  UpdateStatePending,
		Capabilities: []string{CapabilityUpdateV1},
	}
	desired, patch := service.planUpdate(context.Background(), row)
	if desired != nil || !patch.completed {
		t.Fatalf("observed target version must complete the update: %+v %+v", desired, patch)
	}
	// A reached desired value is spent: keeping it would pin the machine to the pushed version forever.
	if !patch.clearDesired {
		t.Fatal("reached desired version must be cleared")
	}
}

// A machine pushed once must not stay pinned to that version: after convergence, policy auto follows the release again.
func TestPlanUpdateReachedPushKeepsFollowingRelease(t *testing.T) {
	service := testService("0.4.3", fakeArtifacts{ref: ArtifactRef{
		Version: "0.4.3", SHA256: "sha", URL: "https://control/artifact",
	}}, "")
	row := machineRow{
		OS: "linux", Arch: "amd64", DaemonVersion: "0.4.2",
		DesiredDaemonVersion: "0.4.2",
		UpdateState:          UpdateStateIdle,
		UpdatePolicy:         UpdatePolicyAuto,
		Capabilities:         []string{CapabilityUpdateV1},
	}
	desired, patch := service.planUpdate(context.Background(), row)
	if !patch.clearDesired || patch.completed {
		t.Fatalf("reached push must be cleared and replaced by the release target: %+v", patch)
	}
	if desired == nil || desired.TargetVersion != "0.4.3" || desired.Reason != UpdateReasonTargetNewer {
		t.Fatalf("auto machine must follow the release after convergence: %+v", desired)
	}

	// Other policies keep updating only on explicit pushes: clearing the reached value must not start an automatic update.
	row.UpdatePolicy = UpdatePolicyNotify
	desired, patch = service.planUpdate(context.Background(), row)
	if desired != nil || !patch.completed || !patch.clearDesired {
		t.Fatalf("notify must only clear the reached value: %+v %+v", desired, patch)
	}
}

func TestOperationStateAggregatesPerMachineProgress(t *testing.T) {
	operation := UpdateOperation{
		State:         OperationRunning,
		TargetVersion: "0.4.3",
		Machines: []UpdateOperationMachine{
			// Converged machines no longer carry a desired version, so progress must come from the operation target.
			{State: UpdateStateIdle, DaemonVersion: "0.4.3"},
			{State: UpdateStateDownload, DesiredVersion: "0.4.3"},
		},
	}
	if got := operationState(operation); got != OperationRunning {
		t.Fatalf("state = %s", got)
	}
	operation.Machines[1] = UpdateOperationMachine{State: UpdateStateFailed, DesiredVersion: "0.4.3"}
	if got := operationState(operation); got != OperationPartial {
		t.Fatalf("partial state = %s", got)
	}
	operation.Machines[0] = UpdateOperationMachine{State: UpdateStateRolledBack, DesiredVersion: "0.4.3"}
	if got := operationState(operation); got != OperationFailed {
		t.Fatalf("failed state = %s", got)
	}
}

// Reject a target version missing from the release; otherwise the daemon downloads a pinned version, fails readiness, and quarantines valid artifacts.
func TestRequestUpdateRejectsTargetOutsideRelease(t *testing.T) {
	service := testService("0.4.3", fakeArtifacts{ref: ArtifactRef{
		Version: "0.4.3", SHA256: "sha", URL: "https://control/artifact",
	}}, "")
	_, err := service.RequestUpdate(context.Background(), "11111111-1111-1111-1111-111111111111",
		"22222222-2222-2222-2222-222222222222",
		UpdateRequest{MachineIDs: []string{"33333333-3333-3333-3333-333333333333"}, TargetVersion: "0.9.9"}, RequestMeta{})
	if err == nil {
		t.Fatal("target outside the release must be rejected")
	}
	var apiErr v1.APIError
	if !errors.As(err, &apiErr) || apiErr.Details["reason"] != "target_not_in_release" {
		t.Fatalf("expected target_not_in_release, got %v", err)
	}
}

// Do not dispatch when the artifact reference mismatches the desired version; report it as a reference problem, not a bad artifact.
func TestPlanUpdateReportsArtifactVersionMismatch(t *testing.T) {
	service := testService("0.4.3", fakeArtifacts{ref: ArtifactRef{
		Version: "0.4.2", SHA256: "sha", URL: "https://control/artifact",
	}}, "")
	row := machineRow{
		OS: "linux", Arch: "amd64", DaemonVersion: "0.4.1",
		DesiredDaemonVersion: "0.4.3",
		UpdateState:          UpdateStatePending,
		Capabilities:         []string{CapabilityUpdateV1},
	}
	desired, patch := service.planUpdate(context.Background(), row)
	if desired != nil {
		t.Fatalf("mismatched artifact must not be delivered: %+v", desired)
	}
	if patch.errorCode != "update_target_mismatch" {
		t.Fatalf("error code = %q", patch.errorCode)
	}
}

// Machines below the minimum version must still accept explicit pushes; the reason is always admin_push,
// otherwise old notify/off machines are blocked from upgrading by their own policy.
func TestPlanUpdateExplicitPushOverridesBelowMin(t *testing.T) {
	service := testService("0.4.3", fakeArtifacts{ref: ArtifactRef{
		Version: "0.4.3", SHA256: "sha", URL: "https://control/artifact",
	}}, "0.5.0")
	row := machineRow{
		OS: "linux", Arch: "amd64", DaemonVersion: "0.4.0",
		DesiredDaemonVersion: "0.4.3",
		UpdateState:          UpdateStatePending,
		UpdatePolicy:         UpdatePolicyNotify,
		Capabilities:         []string{CapabilityUpdateV1},
	}
	desired, _ := service.planUpdate(context.Background(), row)
	if desired == nil || desired.Reason != UpdateReasonAdminPush {
		t.Fatalf("below-min explicit push must stay admin_push: %+v", desired)
	}
}

// Local policy phases must be persisted so the UI can show awaiting push, blocked, or deferred.
func TestResolveUpdatePersistenceKeepsLocalPolicyPhases(t *testing.T) {
	snapshot := machineRow{UpdateState: UpdateStatePending, DesiredDaemonVersion: "0.4.3"}
	for _, phase := range []string{UpdateStateAwaiting, UpdateStateBlocked, UpdateStateDeferred} {
		state, _ := resolveUpdatePersistence(snapshot,
			UpdateState{Phase: phase, TargetVersion: "0.4.3"}, "", true, updatePatch{})
		if state != phase {
			t.Fatalf("phase %s dropped to %s", phase, state)
		}
	}
	// A late failure for an old target must not override a new request.
	state, _ := resolveUpdatePersistence(snapshot,
		UpdateState{Phase: UpdateStateFailed, TargetVersion: "0.4.1", ErrorCode: "update_download_failed"},
		"", true, updatePatch{})
	if state != UpdateStatePending {
		t.Fatalf("stale report must not override the new target, got %s", state)
	}
	// With no reported phase, dispatch of the desired version marks it pending.
	state, _ = resolveUpdatePersistence(snapshot, UpdateState{}, "", true, updatePatch{})
	if state != UpdateStatePending {
		t.Fatalf("delivery should mark pending, got %s", state)
	}
}

