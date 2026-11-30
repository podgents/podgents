package ops

import (
	"context"
	"slices"
	"strings"
	"testing"
)

func TestIsValidObjectKind(t *testing.T) {
	for _, kind := range []string{ObjectMachine, ObjectCluster, ObjectEnvironment, ObjectApp, ObjectProject} {
		if !IsValidObjectKind(kind) {
			t.Fatalf("expected %q to be valid object kind", kind)
		}
	}
	for _, bad := range []string{"", "system", "node", "topic"} {
		if IsValidObjectKind(bad) {
			t.Fatalf("expected %q to be invalid object kind", bad)
		}
	}
}

func TestIsOpsPermissionPoint(t *testing.T) {
	for _, point := range []string{
		"infra.machine.rename", "infra.read", "app.instance.restart", "app.release.deploy",
		"collab.project.manage",
	} {
		if !IsOpsPermissionPoint(point) {
			t.Fatalf("expected %q to be an ops permission point", point)
		}
	}
	for _, point := range []string{"", "collab.topic.message", "collab.topic.manage", "collab.project.read", "workspace.member.invite"} {
		if IsOpsPermissionPoint(point) {
			t.Fatalf("expected %q not to be an ops permission point", point)
		}
	}
}

func TestRelevantPermissionsForKind(t *testing.T) {
	for _, kind := range []string{ObjectMachine, ObjectCluster, ObjectEnvironment, ObjectApp, ObjectProject} {
		pts := RelevantPermissionsForKind(kind)
		if len(pts) == 0 {
			t.Fatalf("expected non-empty relevant permissions for %q", kind)
		}
		// Agents may triage alert events on their assigned objects, but never edit rules, silences,
		// or channels without a single-use escalation.
		if !slices.Contains(pts, "infra.alert.respond") {
			t.Fatalf("expected %q to allow alert triage, got %v", kind, pts)
		}
		if slices.Contains(pts, "infra.alert.manage") {
			t.Fatalf("expected %q not to pre-authorize alert rule management, got %v", kind, pts)
		}
	}
	appPts := RelevantPermissionsForKind(ObjectApp)
	if !slices.Contains(appPts, "app.instance.restart") || !slices.Contains(appPts, "app.release.rollback") {
		t.Fatalf("expected app permissions to include restart and rollback, got %v", appPts)
	}
}

func TestNormalizeSeverities(t *testing.T) {
	got := normalizeSeverities(nil)
	if len(got) != 2 || got[0] != "critical" || got[1] != "warning" {
		t.Fatalf("default severities = %v", got)
	}
	got = normalizeSeverities([]string{"INFO", "critical", "invalid", "critical"})
	if len(got) != 2 || got[0] != "info" || got[1] != "critical" {
		t.Fatalf("deduped severities = %v", got)
	}
}

func TestBuildIncidentPromptRespectsAutonomyMode(t *testing.T) {
	autoPrompt := buildIncidentPrompt(dispatchParams{
		ObjectKind:  ObjectApp,
		ObjectID:    "app-1",
		ObjectName:  "checkout-api",
		TriggerKind: TriggerAlert,
		Assignment:  Assignment{AutonomyMode: AutonomyAuto, Note: "Keep replicas >= 2"},
		Alert: &AlertSnapshot{
			EventID:      "ev-1",
			RuleName:     "Pods Unavailable",
			Severity:     "critical",
			MetricName:   "app_pods_ready",
			TriggerValue: 0,
			Operator:     "==",
			Threshold:    0,
		},
	}, []string{"app.read", "app.instance.restart"})
	if !strings.Contains(autoPrompt, "checkout-api") || !strings.Contains(autoPrompt, "app.instance.restart") || !strings.Contains(autoPrompt, "Keep replicas >= 2") {
		t.Fatalf("unexpected auto prompt: %s", autoPrompt)
	}

	observePrompt := buildIncidentPrompt(dispatchParams{
		ObjectKind:  ObjectMachine,
		ObjectID:    "m-1",
		ObjectName:  "edge-01",
		TriggerKind: TriggerManualCheck,
		Assignment:  Assignment{AutonomyMode: AutonomyObserve},
	}, nil)
	if !strings.Contains(observePrompt, "read-only mode") {
		t.Fatalf("expected observe mode instruction, got: %s", observePrompt)
	}
}

func TestHumanizeActionLabel(t *testing.T) {
	if got := HumanizeActionLabel("app.instance.restart", "POST", "/apps/1/restart"); got != "Restart instances" {
		t.Fatalf("got %q", got)
	}
	if got := HumanizeActionLabel("infra.alert.respond", "POST", "/alerting/events/1/ack"); got != "Respond to alert events" {
		t.Fatalf("got %q", got)
	}
	if got := HumanizeActionLabel("infra.alert.manage", "POST", "/alerting/rules"); got != "Manage alert rules" {
		t.Fatalf("got %q", got)
	}
	for _, point := range []string{"infra.machine.shell", "infra.cluster.create", "workspace.member.invite"} {
		got := HumanizeActionLabel(point, "POST", "/x")
		if got == "" || strings.Contains(got, point) {
			t.Fatalf("expected friendly label for %s, got %q", point, got)
		}
	}
}

func TestShouldNotifyActionOnlyForStandalonePregrantedMutations(t *testing.T) {
	service := &Service{}
	base := RecordActionInput{
		Outcome: OutcomeSucceeded, AuthMode: AuthPregranted,
		HTTPMethod: "POST", PermissionPoint: "app.instance.restart",
	}
	ctx := context.Background()
	if !service.shouldNotifyAction(ctx, base, "") {
		t.Fatal("standalone autonomous mutation should notify")
	}
	for _, state := range []string{IncidentQueued, IncidentInvestigating, IncidentActing, IncidentAwaitingApproval} {
		if service.shouldNotifyAction(ctx, base, state) {
			t.Fatalf("an action in an active %s incident should not emit a second receipt", state)
		}
	}
	for _, state := range []string{IncidentResolved, IncidentFailed, IncidentCancelled} {
		if !service.shouldNotifyAction(ctx, base, state) {
			t.Fatalf("an action after an incident became %s should keep its receipt", state)
		}
	}
	for name, mutate := range map[string]func(*RecordActionInput){
		"elevated": func(in *RecordActionInput) { in.AuthMode = AuthElevated },
		"failed":   func(in *RecordActionInput) { in.Outcome = OutcomeFailed },
		"read":     func(in *RecordActionInput) { in.HTTPMethod = "GET" },
		"chat":     func(in *RecordActionInput) { in.PermissionPoint = "collab.topic.message" },
		"admin":    func(in *RecordActionInput) { in.PermissionPoint = "workspace.member.invite" },
	} {
		in := base
		mutate(&in)
		if service.shouldNotifyAction(ctx, in, "") {
			t.Fatalf("%s action should not notify", name)
		}
	}
}
