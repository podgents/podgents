package topic

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

func TestNormalizeProjectKey(t *testing.T) {
	cases := []struct {
		in     string
		want   string
		reason string
	}{
		{"", "", ""},
		{"  pay ", "PAY", ""},
		{"pg2", "PG2", ""},
		{"A1234567890", "A1234567890", ""},
		{"123", "", "invalid_project_key"},
		{"pay-1", "", "invalid_project_key"},
		{"ABCDEFGHIJKLMNOPQ", "", "invalid_project_key"},
	}
	for _, tc := range cases {
		got, err := normalizeProjectKey(tc.in)
		if tc.reason != "" {
			var apiErr v1.APIError
			if !errors.As(err, &apiErr) || apiErr.Details["reason"] != tc.reason {
				t.Fatalf("normalizeProjectKey(%q): err=%v, want reason=%s", tc.in, err, tc.reason)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Fatalf("normalizeProjectKey(%q) = (%q, %v), want (%q, nil)", tc.in, got, err, tc.want)
		}
	}
}

func TestNormalizeProjectRepositories(t *testing.T) {
	repos, err := normalizeProjectRepositories([]ProjectRepository{
		{URL: " https://github.com/acme/pay-core.git ", DefaultBranch: "main"},
		{URL: "git@gitlab.example.com:team/web-ui.git"},
		{URL: "https://github.com/acme/pay-core.git"},
		{URL: ""},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(repos) != 2 {
		t.Fatalf("got %d repos, want 2: %+v", len(repos), repos)
	}
	if repos[0].Name != "pay-core" || repos[0].DefaultBranch != "main" {
		t.Fatalf("unexpected first repo: %+v", repos[0])
	}
	if repos[1].Name != "web-ui" {
		t.Fatalf("unexpected second repo: %+v", repos[1])
	}

	if _, err := normalizeProjectRepositories([]ProjectRepository{{URL: "/local/path"}}); err == nil {
		t.Fatalf("expected error for local path")
	}
	if _, err := normalizeProjectRepositories([]ProjectRepository{{URL: "ftp://example.com/repo"}}); err == nil {
		t.Fatalf("expected error for ftp url")
	}
}

func TestNormalizeProjectMembersAndTaskDeps(t *testing.T) {
	a1 := uuid.NewString()
	a2 := uuid.NewString()
	members, err := normalizeProjectMembers([]ProjectMemberInput{
		{AgentID: a1},
		{AgentID: a2, Role: ProjectMemberRoleReviewer},
		{AgentID: a1, Role: ProjectMemberRoleReviewer},
	})
	if err != nil {
		t.Fatalf("normalizeProjectMembers error: %v", err)
	}
	if len(members) != 2 || members[0].Role != ProjectMemberRoleWorker || members[1].Role != ProjectMemberRoleReviewer {
		t.Fatalf("unexpected members: %+v", members)
	}

	if _, err := normalizeProjectMembers([]ProjectMemberInput{{AgentID: "not-a-uuid"}}); err == nil {
		t.Fatalf("expected error for invalid agent id")
	}
	if _, err := normalizeProjectMembers([]ProjectMemberInput{{AgentID: a1, Role: "boss"}}); err == nil {
		t.Fatalf("expected error for invalid member role")
	}

	t1 := uuid.NewString()
	t2 := uuid.NewString()
	if _, err := normalizeTaskDeps([]string{strings.ToUpper(t1)}, t1); err == nil {
		t.Fatalf("expected error for uppercase self dependency")
	}
	deps, err := normalizeTaskDeps([]string{strings.ToUpper(t1), t2, t1}, uuid.NewString())
	if err != nil || len(deps) != 2 || deps[0] != t1 {
		t.Fatalf("normalizeTaskDeps = (%v, %v), want canonical lowercase deduped items", deps, err)
	}

	if _, err := normalizeTaskPRURL("javascript:alert(1)"); err == nil {
		t.Fatalf("expected error for non-http PR URL")
	}
	pr, err := normalizeTaskPRURL(" https://github.com/acme/pay/pull/42 ")
	if err != nil || pr != "https://github.com/acme/pay/pull/42" {
		t.Fatalf("normalizeTaskPRURL = (%q, %v)", pr, err)
	}
}

func TestDetectDependencyCycle(t *testing.T) {
	edges := map[string][]string{
		"B": {"A"},
		"C": {"B"},
		"D": {"A", "C"},
	}
	if detectDependencyCycle(edges, "E", []string{"D"}) {
		t.Fatalf("acyclic edge E -> D flagged as cycle")
	}
	if !detectDependencyCycle(edges, "A", []string{"B"}) {
		t.Fatalf("direct cycle A -> B -> A not detected")
	}
	if !detectDependencyCycle(edges, "A", []string{"D"}) {
		t.Fatalf("indirect cycle A -> D -> C -> B -> A not detected")
	}
	uA := uuid.NewString()
	uB := uuid.NewString()
	if !detectDependencyCycle(map[string][]string{uB: {uA}}, strings.ToUpper(uA), []string{strings.ToUpper(uB)}) {
		t.Fatalf("uppercase UUID cycle A -> B -> A not detected")
	}
	if detectDependencyCycle(edges, "A", nil) {
		t.Fatalf("empty deps should never be a cycle")
	}
}

func TestFormatTaskKeyAndPrompts(t *testing.T) {
	if got := formatTaskKey("PAY", 7); got != "PAY-7" {
		t.Fatalf("formatTaskKey(PAY, 7) = %q", got)
	}
	if got := formatTaskKey("", 3); got != "#3" {
		t.Fatalf("formatTaskKey('', 3) = %q", got)
	}

	prompt := buildTaskDispatchPrompt(
		"proj-1", "task-2", "PAY-2",
		taskRow{Title: "Add webhook handler", Spec: "Support signed callbacks"},
		[]upstreamSummary{{Key: "PAY-1", Title: "Schema", Branch: "feat/schema", PRURL: "https://github.com/acme/pay/pull/1", ResultSummary: "Added table"}},
		"Prioritize idempotency",
	)
	for _, want := range []string{"PAY-2", "Support signed callbacks", "PAY-1", "feat/schema", "Prioritize idempotency", "podgents project task report proj-1 task-2"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("dispatch prompt missing %q:\n%s", want, prompt)
		}
	}

	notice := buildLeadNoticeBody("PAY-1", taskRow{
		Title:         "Schema",
		Branch:        "feat/schema",
		PRURL:         "https://github.com/acme/pay/pull/1",
		ResultSummary: "Ready for review",
	}, TaskStatusInReview, []string{"PAY-2", "PAY-3"})
	for _, want := range []string{"PAY-1", "in_review", "feat/schema", "Ready for review", "PAY-2、PAY-3"} {
		if !strings.Contains(notice, want) {
			t.Fatalf("lead notice missing %q:\n%s", want, notice)
		}
	}
}
