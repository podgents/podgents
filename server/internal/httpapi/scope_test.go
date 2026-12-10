package httpapi_test

import (
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/podgents/podgents/server/internal/events"
	"github.com/podgents/podgents/server/internal/httpapi"
)

// TestCredentialScopeCoversAllRoutes walks all registered routes and verifies every one has a known scope.
func TestCredentialScopeCoversAllRoutes(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	server := httpapi.New(testConfig(), &fakeJournal{}, events.NewHub(), testResolver(), logger)
	router, ok := server.Routes().(*chi.Mux)
	if !ok {
		t.Fatalf("Routes() must return *chi.Mux, got %T", server.Routes())
	}
	apiRoutes := 0
	walkErr := chi.Walk(router, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		if !strings.HasPrefix(route, "/api/v1") {
			return nil
		}
		apiRoutes++
		scope, known := httpapi.RequiredScope(method, route)
		if !known {
			t.Errorf("%s %s: 未分类，委托凭据会被失败关闭拒绝", method, route)
			return nil
		}
		switch scope {
		case httpapi.ScopeRead, httpapi.ScopeWrite, httpapi.ScopeSecrets, httpapi.ScopeDestructive:
		default:
			t.Errorf("%s %s: 未知作用域 %q", method, route, scope)
		}
		return nil
	})
	if walkErr != nil {
		t.Fatalf("walk routes: %v", walkErr)
	}
	if apiRoutes < 150 {
		t.Fatalf("api routes = %d, want >= 150 (路由枚举失效会漏检)", apiRoutes)
	}
}

// TestCredentialScopeClassification pins the scope classifications for key routes.
func TestCredentialScopeClassification(t *testing.T) {
	cases := []struct {
		method, route string
		want          string
	}{
		{"GET", "/api/v1/workspaces/{workspace_id}/topics", httpapi.ScopeRead},
		{"POST", "/api/v1/workspaces/{workspace_id}/topics", httpapi.ScopeWrite},
		{"POST", "/api/v1/workspaces/{workspace_id}/topics/{topic_id}/messages", httpapi.ScopeWrite},
		{"PATCH", "/api/v1/me", httpapi.ScopeWrite},
		{"DELETE", "/api/v1/workspaces/{workspace_id}/machines/{machine_id}", httpapi.ScopeDestructive},
		{"DELETE", "/api/v1/workspaces/{workspace_id}/members/{user_id}", httpapi.ScopeDestructive},
		{"POST", "/api/v1/workspaces/{workspace_id}/transfer-superadmin", httpapi.ScopeDestructive},
		{"POST", "/api/v1/workspaces/{workspace_id}/clusters/{cluster_id}/detach", httpapi.ScopeDestructive},
		{"POST", "/api/v1/workspaces/{workspace_id}/clusters/{cluster_id}/destroy", httpapi.ScopeDestructive},
		{"POST", "/api/v1/workspaces/{workspace_id}/clusters/{cluster_id}/nodes/{node_id}/drain", httpapi.ScopeDestructive},
		{"POST", "/api/v1/workspaces/{workspace_id}/clusters/{cluster_id}/nodes/{node_id}/remove", httpapi.ScopeDestructive},
		{"POST", "/api/v1/workspaces/{workspace_id}/apps/{app_id}/environments/{environment_id}/restart", httpapi.ScopeDestructive},
		{"PUT", "/api/v1/workspaces/{workspace_id}/apps/{app_id}/environments/{environment_id}/replicas", httpapi.ScopeDestructive},
		{"POST", "/api/v1/workspaces/{workspace_id}/clusters/{cluster_id}/k8s/workloads/scale", httpapi.ScopeDestructive},
		{"POST", "/api/v1/workspaces/{workspace_id}/clusters/{cluster_id}/k8s/workloads/restart", httpapi.ScopeDestructive},
		{"POST", "/api/v1/workspaces/{workspace_id}/clusters/{cluster_id}/k8s/nodes/cordon", httpapi.ScopeDestructive},
		{"DELETE", "/api/v1/workspaces/{workspace_id}/clusters/{cluster_id}/k8s/resource", httpapi.ScopeDestructive},
		{"POST", "/api/v1/workspaces/{workspace_id}/connections", httpapi.ScopeSecrets},
		{"PATCH", "/api/v1/workspaces/{workspace_id}/connections/{connection_id}", httpapi.ScopeSecrets},
		{"POST", "/api/v1/workspaces/{workspace_id}/certificates", httpapi.ScopeSecrets},
		{"PUT", "/api/v1/workspaces/{workspace_id}/clusters/{cluster_id}/credential", httpapi.ScopeSecrets},
		{"POST", "/api/v1/workspaces/{workspace_id}/clusters/{cluster_id}/nodes", httpapi.ScopeSecrets},
		{"POST", "/api/v1/workspaces/{workspace_id}/clusters", httpapi.ScopeSecrets},
		{"PUT", "/api/v1/workspaces/{workspace_id}/apps/{app_id}/environments/{environment_id}/config", httpapi.ScopeSecrets},
		{"POST", "/api/v1/workspaces/{workspace_id}/apps/{app_id}/environments/{environment_id}/config/save-and-restart", httpapi.ScopeSecrets},
		{"POST", "/api/v1/workspaces/{workspace_id}/monitoring/configs", httpapi.ScopeSecrets},
		{"PUT", "/api/v1/workspaces/{workspace_id}/monitoring/configs/{config_id}", httpapi.ScopeSecrets},
		{"PUT", "/api/v1/workspaces/{workspace_id}/agents/{agent_id}", httpapi.ScopeSecrets},
		{"GET", "/api/v1/workspaces/{workspace_id}/audit-logs", httpapi.ScopeRead},
		{"POST", "/api/v1/workspaces/{workspace_id}/machines/connect-tokens", httpapi.ScopeWrite},
		{"POST", "/api/v1/automation-tokens", httpapi.ScopeWrite},
		{"GET", "/api/v1/automation-tokens", httpapi.ScopeRead},
		{"DELETE", "/api/v1/auth/session", httpapi.ScopeDestructive},
	}
	for _, testCase := range cases {
		scope, known := httpapi.RequiredScope(testCase.method, testCase.route)
		if !known {
			t.Fatalf("%s %s: 未分类", testCase.method, testCase.route)
		}
		if scope != testCase.want {
			t.Errorf("%s %s: scope = %s, want %s", testCase.method, testCase.route, scope, testCase.want)
		}
	}
}

// TestCredentialScopeNonAPIRoutes verifies non-API routes have no scope classification.
func TestCredentialScopeNonAPIRoutes(t *testing.T) {
	for _, route := range []string{"/healthz", "/readyz", "/*"} {
		if _, known := httpapi.RequiredScope("GET", route); known {
			t.Errorf("%s: unexpected scope category", route)
		}
	}
}
