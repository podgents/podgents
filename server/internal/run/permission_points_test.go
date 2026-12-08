package run

import (
	"fmt"
	"strings"
	"testing"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/agent"
)

// TestBuildPrefixListsPermissionPoints verifies the agent sees its permission points
// and that live checks, not the list, decide authorization.
func TestBuildPrefixListsPermissionPoints(t *testing.T) {
	execution := &agent.Execution{
		Name: "发布助手", RolePrompt: "你负责发布", Tool: "claude-code",
		PermissionPoints: []string{"app.release.deploy", "app.read", "app.instance.restart"},
	}
	prefix := buildPrefix(execution, 1000)

	want := "已授予权限点：app.instance.restart、app.read、app.release.deploy"
	if !strings.Contains(prefix, want) {
		t.Fatalf("prefix must list the agent's permission points in stable order:\n%s", prefix)
	}
	if !strings.Contains(prefix, "实际以每次请求的实时判定为准") {
		t.Fatal("prefix must state that the list is not itself an authorization")
	}
	if strings.Contains(prefix, "尚未授予任何权限点") {
		t.Fatal("granted agent must not be told it has no points")
	}
}

// TestBuildPrefixWithoutPermissionPoints verifies that zero permissions are disclosed and platform actions are not assumed.
func TestBuildPrefixWithoutPermissionPoints(t *testing.T) {
	execution := &agent.Execution{Name: "空权限", RolePrompt: "x", Tool: "pi"}
	prefix := buildPrefix(execution, 1000)
	if !strings.Contains(prefix, "尚未授予任何权限点") {
		t.Fatalf("prefix must disclose the empty capability set:\n%s", prefix)
	}
}

// TestBuildPrefixPermissionOrderIndependent verifies that permission order does not affect the
// byte-identical prefix and that stored configuration is not reordered.
func TestBuildPrefixPermissionOrderIndependent(t *testing.T) {
	a := &agent.Execution{Name: "x", RolePrompt: "y", Tool: "pi",
		PermissionPoints: []string{"app.read", "app.build", "collab.topic.create"}}
	b := &agent.Execution{Name: "x", RolePrompt: "y", Tool: "pi",
		PermissionPoints: []string{"collab.topic.create", "app.build", "app.read"}}

	if buildPrefix(a, 1000) != buildPrefix(b, 1000) {
		t.Fatal("permission point order must not change the stable prefix")
	}
	if len(a.PermissionPoints) != 3 || a.PermissionPoints[0] != "app.read" {
		t.Fatal("buildPrefix must not reorder the stored configuration")
	}
}

// TestExecutionPayloadCarriesLaunchArgs verifies the lease execution snapshot includes
// the agent's custom launch args for the executor to append to the tool command.
func TestExecutionPayloadCarriesLaunchArgs(t *testing.T) {
	execution := agent.Execution{
		Tool: "claude-code", ToolVersion: "2.1.270", Model: "claude-sonnet-5",
		LaunchArgs: []string{"--max-turns", "12", "--append-system-prompt=keep it short"},
		Skills:     []agent.ResolvedSkill{}, McpServers: []agent.McpInjection{},
		Variables: map[string]string{},
	}
	payload := executionPayload(execution)
	want := []string{"--max-turns", "12", "--append-system-prompt=keep it short"}
	if len(payload.LaunchArgs) != len(want) {
		t.Fatalf("launch args = %v, want %v", payload.LaunchArgs, want)
	}
	for index := range want {
		if payload.LaunchArgs[index] != want[index] {
			t.Fatalf("launch args = %v, want %v", payload.LaunchArgs, want)
		}
	}
	// No args are sent when unset; the executor command stays unchanged.
	if got := executionPayload(agent.Execution{Tool: "pi"}).LaunchArgs; len(got) != 0 {
		t.Fatalf("empty launch args must stay empty: %v", got)
	}
}

// TestFormatPermissionSummaryCompactsLargeGrantSets verifies full, near-full, and category-wide
// grant sets are rendered compactly while remaining deterministic and lossless.
func TestFormatPermissionSummaryCompactsLargeGrantSets(t *testing.T) {
	allSpecs := v1.PermissionSpecs()
	all := make([]string, 0, len(allSpecs))
	for _, spec := range allSpecs {
		all = append(all, string(spec.Point))
	}

	fullSummary := formatPermissionSummary(all)
	wantFull := fmt.Sprintf("全部 %d 项平台权限点", len(allSpecs))
	if fullSummary != wantFull {
		t.Fatalf("full summary = %q, want %q", fullSummary, wantFull)
	}
	// Reversed order must produce the exact same summary.
	reversed := make([]string, len(all))
	for i := range all {
		reversed[len(all)-1-i] = all[i]
	}
	if formatPermissionSummary(reversed) != fullSummary {
		t.Fatal("permission summary must be order-independent")
	}

	// Near-full grant lists only the omitted points.
	nearFull := make([]string, 0, len(all)-2)
	for _, p := range all {
		if p == string(v1.PermWorkspaceDelete) || p == string(v1.PermClusterDestroy) {
			continue
		}
		nearFull = append(nearFull, p)
	}
	nearSummary := formatPermissionSummary(nearFull)
	if !strings.Contains(nearSummary, fmt.Sprintf("%d/%d 项平台权限点", len(all)-2, len(all))) ||
		!strings.Contains(nearSummary, "未授予：infra.cluster.destroy、workspace.delete") {
		t.Fatalf("near-full summary = %q", nearSummary)
	}

	// Medium grant with a full category collapses that category to a wildcard.
	var medium []string
	for _, spec := range allSpecs {
		if spec.Category == v1.CategoryCollab || spec.Category == v1.CategoryAppOps {
			medium = append(medium, string(spec.Point))
		}
	}
	medium = append(medium, string(v1.PermRepoRead))
	medSummary := formatPermissionSummary(medium)
	if !strings.Contains(medSummary, "collab.*（12项）") ||
		!strings.Contains(medSummary, "app.ops.*（4项）") ||
		!strings.Contains(medSummary, "workspace.repo.read") {
		t.Fatalf("medium summary = %q", medSummary)
	}
	if strings.Contains(medSummary, "collab.topic.create") {
		t.Fatalf("full category should not list individual points: %q", medSummary)
	}
}
