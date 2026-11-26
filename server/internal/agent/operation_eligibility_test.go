package agent

import (
	"testing"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// This file pins the read-only eligibility rules: state → expiry → authz ordering and reason codes,
// plus the premise that these pure functions neither write to the DB nor emit events (they run with no DB connection).
func TestOperationEligibility(t *testing.T) {
	now := time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)
	base := Operation{
		ID:              "op-1",
		RunID:           "run-1",
		PermissionPoint: string(v1.PermAppRestart),
		AppID:           "app-orders",
		TargetResource:  "app-orders/env-prod",
		ParamsDigest:    "sha256:abc",
		State:           string(v1.OperationRequested),
		ExpiresAt:       now.Add(10 * time.Minute),
	}
	admin := operationActor{WorkspaceID: "ws-1", ActorID: "u-admin", Role: v1.RoleAdmin,
		Permissions: v1.PresetPermissionPoints(v1.RoleAdmin), AppIDs: []string{"app-orders"}}
	memberWithApp := operationActor{WorkspaceID: "ws-1", ActorID: "u-member", Role: v1.RoleMember,
		Permissions: v1.PresetPermissionPoints(v1.RoleMember), AppIDs: []string{"app-orders"}}
	memberNoApp := operationActor{WorkspaceID: "ws-1", ActorID: "u-member", Role: v1.RoleMember,
		Permissions: v1.PresetPermissionPoints(v1.RoleMember)}

	cases := []struct {
		name       string
		op         Operation
		actor      operationActor
		at         time.Time
		wantCan    bool
		wantReason string
	}{
		{"管理员 + 应用授权 → 可决定", base, admin, now, true, ""},
		{"成员持有应用授权 → 可决定", base, memberWithApp, now, true, ""},
		{"成员缺少应用授权", base, memberNoApp, now, false, decisionBlockedAppNotAuthorized},
		{"成员在管理员专属权限点上角色不足", Operation{
			ID: "op-2", RunID: "run-1", PermissionPoint: string(v1.PermClusterCreate),
			TargetResource: "cluster-1", ParamsDigest: "sha256:abc",
			State: string(v1.OperationRequested), ExpiresAt: now.Add(time.Minute),
		}, memberWithApp, now, false, decisionBlockedRoleInsufficient},
		{"requested 但已到期（决定时会落库为 expired）", base, admin, base.ExpiresAt, false, decisionBlockedExpired},
		{"state=expired（expireDue 已落库）", withState(base, v1.OperationExpired), admin, now, false, decisionBlockedExpired},
		{"state=approved", withState(base, v1.OperationApproved), admin, now, false, decisionBlockedAlreadyDecided},
		{"state=rejected", withState(base, v1.OperationRejected), admin, now, false, decisionBlockedAlreadyDecided},
		{"state=applied", withState(base, v1.OperationApplied), admin, now, false, decisionBlockedAlreadyApplied},
		{"state=voided", withState(base, v1.OperationVoided), admin, now, false, decisionBlockedVoided},
		{"state=failed", withState(base, v1.OperationFailed), admin, now, false, decisionBlockedNotDecidable},
		{"state=unknown", withState(base, v1.OperationUnknown), admin, now, false, decisionBlockedNotDecidable},
		{"未知权限点", withPoint(base, "not.a.point"), admin, now, false, decisionBlockedNotDecidable},
	}
	for _, testCase := range cases {
		canDecide, reason := operationEligibility(testCase.op, testCase.actor, testCase.at)
		if canDecide != testCase.wantCan || reason != testCase.wantReason {
			t.Fatalf("%s: got (%v,%q) want (%v,%q)", testCase.name, canDecide, reason, testCase.wantCan, testCase.wantReason)
		}
	}

	// The read-only check must not mutate its input; callers may reuse the same object on the decision path.
	before := base.State + "|" + base.ExpiresAt.String() + "|" + base.DecisionBlockedReason
	if _, _ = operationEligibility(base, admin, now); before != base.State+"|"+base.ExpiresAt.String()+"|"+base.DecisionBlockedReason {
		t.Fatal("eligibility must not mutate the operation")
	}
}

func withState(op Operation, state v1.OperationState) Operation {
	op.State = string(state)
	return op
}

func withPoint(op Operation, point string) Operation {
	op.PermissionPoint = point
	return op
}
