package httpapi_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// The prompt lists the workspace repository catalog only when the run's grant includes
// workspace.repo.read, and only entries that another machine can clone.
func TestRunPromptShowsCloneableRepositoriesWithGrant(t *testing.T) {
	env := newT05EnvWithSchema(t, "podgents_prompt_repositories")
	token, _ := env.registerUser("lin@example.dev", "林澈")
	created := env.request(http.MethodPost, "/api/v1/workspaces", token, map[string]any{"name": "甲空间"})
	expectStatus(t, created, http.StatusCreated, "create workspace")
	workspaceID := str(created.body, "id")
	machineID, machineToken := env.enrollMachine(token, workspaceID, 2)

	granted := env.createAgent(token, workspaceID, machineID, "有仓库权限", "public", []string{string(v1.PermRepoRead)})
	without := env.createAgent(token, workspaceID, machineID, "无仓库权限", "public", nil)

	if _, err := env.pool.Exec(context.Background(), `
		INSERT INTO workspace_repos (workspace_id, url, name, default_branch)
		VALUES ($1, 'https://github.com/podgents/podgents', 'podgents', 'main'),
		       ($1, '/Users/me/.local/share/podgents/repos/cache.git', 'cache', 'main')`,
		workspaceID); err != nil {
		t.Fatalf("seed repositories: %v", err)
	}

	for _, agentID := range []string{granted, without} {
		topic := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/topics", token, map[string]any{
			"title": "看下代码", "visibility": "public", "mode": "directed",
			"participants": []map[string]any{{"kind": "agent", "id": agentID}},
			"first_message": map[string]any{
				"body_format": "markdown", "body": "看下代码", "mentions": []string{agentID},
			},
		})
		expectStatus(t, topic, http.StatusCreated, "create topic")
	}

	dynamics := map[string]string{}
	for index := 0; index < 2; index++ {
		lease := leaseOf(t, env.claim(machineToken), "claim run")
		dynamics[str(lease, "agent_id")] = str(lease, "dynamic_context")
	}

	if dynamic := dynamics[granted]; !strings.Contains(dynamic, "https://github.com/podgents/podgents") {
		t.Fatalf("granted run must list the remote repository:\n%s", dynamic)
	} else if strings.Contains(dynamic, "/Users/me/") {
		t.Fatalf("local mirror paths must stay out of the prompt:\n%s", dynamic)
	}
	if dynamic := dynamics[without]; strings.Contains(dynamic, "https://github.com/podgents/podgents") ||
		!strings.Contains(dynamic, "要 clone 仓库时看不到空间登记的地址") {
		t.Fatalf("run without workspace.repo.read must explain the missing catalog:\n%s", dynamic)
	}
}
