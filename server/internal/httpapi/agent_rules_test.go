package httpapi

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/auth"
	"github.com/podgents/podgents/server/internal/config"
)

// This file verifies agent credentials use declared route rules, not command-specific endpoint lists.

// publicRoutes lists endpoints that bypass requireAuth (login, install bootstrap, daemon protocol, probes).
var publicRoutes = []string{
	"/healthz",
	"/readyz",
	"/install.sh",
	"/api/v1/meta",
	"/api/v1/desktop/release",
	"/api/v1/shell/gateway",
	"/api/v1/shell/ssh",
	"/api/v1/shell/web",
	"/api/v1/auth/login",
	"/api/v1/auth/login/providers",
	"/api/v1/auth/register",
	"/api/v1/auth/email",
	"/api/v1/auth/password",
	"/api/v1/auth/invitations/preview",
	"/api/v1/auth/cli/sessions/exchange",
	"/api/v1/install/manifest",
	"/api/v1/install/artifacts",
	"/api/v1/install/progress",
	"/api/v1/machines",
	"/api/v1/bot/stage/web",
	"/api/v1/webhooks/bot",
	"/api/v1/integrations/feishu/events",
}

func isPublicRoute(route string) bool {
	for _, prefix := range publicRoutes {
		if route == prefix || strings.HasPrefix(route, prefix+"/") {
			return true
		}
	}
	return false
}

// TestAgentRulesCoverEveryProtectedRoute verifies every protected route declares a rule; bypassing s.route fails here and fails closed at runtime.
func TestAgentRulesCoverEveryProtectedRoute(t *testing.T) {
	server := New(config.Config{}, nil, nil, nil, nil)
	mux, ok := server.Routes().(*chi.Mux)
	if !ok {
		t.Fatalf("Routes() must return *chi.Mux, got %T", server.Routes())
	}
	protected, declared := 0, 0
	if err := chi.Walk(mux, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		if isPublicRoute(route) {
			return nil
		}
		protected++
		if _, ok := server.agentRuleFor(method, route); ok {
			declared++
		}
		return nil
	}); err != nil {
		t.Fatalf("walk routes: %v", err)
	}
	if protected < 150 {
		t.Fatalf("protected routes = %d, want >= 150 (路由枚举失效会漏检)", protected)
	}
	if declared != protected {
		t.Fatalf("declared = %d, protected = %d：有受保护路由没在登记处声明（Agent 会拿到 agent_route_undeclared）", declared, protected)
	}
}

// TestAgentRulesUseKnownPermissionPoints verifies declared points exist; otherwise matching commands can never pass.
func TestAgentRulesUseKnownPermissionPoints(t *testing.T) {
	known := map[v1.PermissionPoint]bool{}
	for _, p := range v1.PermissionPoints() {
		known[p] = true
	}
	server := New(config.Config{}, nil, nil, nil, nil)
	server.Routes()
	if len(server.agentRules) == 0 {
		t.Fatal("路由装配后必须留下声明")
	}
	for key, rule := range server.agentRules {
		if rule.human {
			continue
		}
		if rule.point == "" {
			t.Fatalf("%s 既不是人类专属也没有权限点", key)
		}
		for _, pt := range rule.allPoints() {
			if !known[pt] {
				t.Fatalf("%s 声明了不存在的权限点 %q", key, pt)
			}
		}
	}
}

// TestAgentRulesKeepSelfEscalationHumanOnly verifies permission changes, self-escalation, credentials, and account lifecycle are human-only.
func TestAgentRulesKeepSelfEscalationHumanOnly(t *testing.T) {
	server := New(config.Config{}, nil, nil, nil, nil)
	server.Routes()
	cases := []struct{ method, path string }{
		{http.MethodGet, "/api/v1/workspaces/ws-1/agents/agent-1/permissions"},
		{http.MethodPut, "/api/v1/workspaces/ws-1/agents/agent-1/permissions"},
		{http.MethodPost, "/api/v1/workspaces/ws-1/agents/agent-1/versions/3/restore"},
		{http.MethodPost, "/api/v1/workspaces/ws-1/transfer-superadmin"},
		{http.MethodPost, "/api/v1/workspaces/ws-1/operations/op-1/decision"},
		{http.MethodPost, "/api/v1/automation-tokens"},
		{http.MethodGet, "/api/v1/auth/session"},
		{http.MethodPatch, "/api/v1/me"},
		{http.MethodGet, "/api/v1/integrations/bind/preview"},
		{http.MethodPost, "/api/v1/integrations/bind/complete"},
		{http.MethodPost, "/api/v1/workspaces/ws-1/agents/agent-1/integrations/feishu/qr/begin"},
		{http.MethodPost, "/api/v1/workspaces/ws-1/agents/agent-1/integrations/feishu/qr/poll"},
		{http.MethodPut, "/api/v1/workspaces/ws-1/notification-channels/feishu"},
	}
	for _, tc := range cases {
		rule, ok := server.agentRuleFor(tc.method, tc.path)
		if !ok {
			t.Fatalf("%s %s 未声明", tc.method, tc.path)
		}
		if !rule.human {
			t.Fatalf("%s %s 必须只接受交互式会话，实际点位 %s", tc.method, tc.path, rule.point)
		}
	}
}

// TestAgentRulesOpenEverydayCommands verifies one credential works across operations, self-edits, and collaboration; the permission point decides access.
func TestAgentRulesOpenEverydayCommands(t *testing.T) {
	server := New(config.Config{}, nil, nil, nil, nil)
	server.Routes()
	cases := []struct {
		method, path string
		want         v1.PermissionPoint
	}{
		{http.MethodGet, "/api/v1/workspaces/ws-1", v1.PermWorkspaceSettings},
		{http.MethodGet, "/api/v1/workspaces/ws-1/topics", v1.PermTopicMessage},
		{http.MethodPost, "/api/v1/workspaces/ws-1/topics", v1.PermTopicCreate},
		{http.MethodGet, "/api/v1/workspaces/ws-1/agents", v1.PermAgentManageAny},
		{http.MethodPut, "/api/v1/workspaces/ws-1/agents/agent-1", v1.PermAgentManageAny},
		{http.MethodPost, "/api/v1/workspaces/ws-1/apps/app-1/environments/env-1/restart", v1.PermAppRestart},
		{http.MethodPut, "/api/v1/workspaces/ws-1/apps/app-1/environments/env-1/replicas", v1.PermAppScale},
		{http.MethodPost, "/api/v1/workspaces/ws-1/apps/app-1/releases", v1.PermAppRelease},
		{http.MethodPost, "/api/v1/workspaces/ws-1/machines/connect-tokens", v1.PermMachineConnect},
		{http.MethodGet, "/api/v1/workspaces/ws-1/runs/run-1/logs", v1.PermTopicMessage},
		{http.MethodPost, "/api/v1/workspaces/ws-1/runs/run-1/cancel", v1.PermTopicMessage},
		{http.MethodGet, "/api/v1/workspaces/ws-1/topics/topic-1/attachments", v1.PermTopicMessage},
		{http.MethodGet, "/api/v1/workspaces/ws-1/topics/topic-1/resources", v1.PermTopicMessage},
		{http.MethodGet, "/api/v1/workspaces/ws-1/repos", v1.PermRepoRead},
		{http.MethodGet, "/api/v1/workspaces/ws-1/stats/overview", v1.PermStatsRead},
		{http.MethodGet, "/api/v1/workspaces/ws-1/alerting/summary", v1.PermInfraRead},
		{http.MethodGet, "/api/v1/workspaces/ws-1/alerting/presets", v1.PermInfraRead},
		{http.MethodGet, "/api/v1/workspaces/ws-1/alerting/rules", v1.PermInfraRead},
		{http.MethodPost, "/api/v1/workspaces/ws-1/alerting/rules/preview", v1.PermInfraRead},
		{http.MethodPost, "/api/v1/workspaces/ws-1/alerting/rules", v1.PermAlertManage},
		{http.MethodPut, "/api/v1/workspaces/ws-1/alerting/rules/rule-1", v1.PermAlertManage},
		{http.MethodPost, "/api/v1/workspaces/ws-1/alerting/rules/rule-1/toggle", v1.PermAlertManage},
		{http.MethodPost, "/api/v1/workspaces/ws-1/alerting/rules/rule-1/reset", v1.PermAlertManage},
		{http.MethodDelete, "/api/v1/workspaces/ws-1/alerting/rules/rule-1", v1.PermAlertManage},
		{http.MethodGet, "/api/v1/workspaces/ws-1/alerting/events", v1.PermInfraRead},
		{http.MethodPost, "/api/v1/workspaces/ws-1/alerting/events/ev-1/ack", v1.PermAlertRespond},
		{http.MethodPost, "/api/v1/workspaces/ws-1/alerting/events/ev-1/unack", v1.PermAlertRespond},
		{http.MethodPost, "/api/v1/workspaces/ws-1/alerting/events/ev-1/resolve", v1.PermAlertRespond},
		{http.MethodPost, "/api/v1/workspaces/ws-1/alerting/events/ev-1/close", v1.PermAlertRespond},
		{http.MethodPost, "/api/v1/workspaces/ws-1/alerting/events/ev-1/comment", v1.PermAlertRespond},
		{http.MethodGet, "/api/v1/workspaces/ws-1/alerting/silences", v1.PermInfraRead},
		{http.MethodPost, "/api/v1/workspaces/ws-1/alerting/silences", v1.PermAlertManage},
		{http.MethodDelete, "/api/v1/workspaces/ws-1/alerting/silences/sil-1", v1.PermAlertManage},
		{http.MethodGet, "/api/v1/workspaces/ws-1/alerting/subscriptions", v1.PermInfraRead},
		{http.MethodPost, "/api/v1/workspaces/ws-1/alerting/subscriptions", v1.PermInfraRead},
		{http.MethodGet, "/api/v1/workspaces/ws-1/alerting/channels", v1.PermInfraRead},
		{http.MethodPost, "/api/v1/workspaces/ws-1/alerting/channels", v1.PermAlertManage},
		{http.MethodPut, "/api/v1/workspaces/ws-1/alerting/channels/ch-1", v1.PermAlertManage},
		{http.MethodDelete, "/api/v1/workspaces/ws-1/alerting/channels/ch-1", v1.PermAlertManage},
		{http.MethodPost, "/api/v1/workspaces/ws-1/alerting/channels/ch-1/test", v1.PermAlertManage},
		{http.MethodGet, "/api/v1/workspaces/ws-1/integrations/catalog", v1.PermTopicMessage},
		{http.MethodGet, "/api/v1/workspaces/ws-1/agents/agent-1/integrations", v1.PermTopicMessage},
		{http.MethodPost, "/api/v1/workspaces/ws-1/agents/agent-1/integrations", v1.PermAgentManageAny},
		{http.MethodPost, "/api/v1/workspaces/ws-1/agents/agent-1/integrations/int-1/send", v1.PermTopicMessage},
		{http.MethodGet, "/api/v1/workspaces/ws-1/ops/overview", v1.PermInfraRead},
		{http.MethodGet, "/api/v1/workspaces/ws-1/ops/incidents", v1.PermInfraRead},
		{http.MethodGet, "/api/v1/workspaces/ws-1/ops/actions", v1.PermInfraRead},
		{http.MethodGet, "/api/v1/workspaces/ws-1/apps/app-1/builds", v1.PermAppRead},
		{http.MethodGet, "/api/v1/workspaces/ws-1/apps/app-1/builds/b-1", v1.PermAppRead},
		{http.MethodGet, "/api/v1/workspaces/ws-1/audit-logs", v1.PermAuditRead},
	}
	for _, tc := range cases {
		rule, ok := server.agentRuleFor(tc.method, tc.path)
		if !ok {
			t.Errorf("%s %s 未声明", tc.method, tc.path)
			continue
		}
		if rule.human {
			t.Errorf("%s %s 是对 Agent 关闭的，与\"同一凭据不区分命令\"不符", tc.method, tc.path)
			continue
		}
		if rule.point != tc.want {
			t.Errorf("%s %s point = %s, want %s", tc.method, tc.path, rule.point, tc.want)
		}
	}
}

// TestAgentRuleForMatchesTemplates verifies template matching, including the /api/v1 prefix.
func TestAgentRuleForMatchesTemplates(t *testing.T) {
	server := New(config.Config{}, nil, nil, nil, nil)
	server.Routes()
	rule, ok := server.agentRuleFor(http.MethodPost,
		"/api/v1/workspaces/ws-1/apps/app-1/environments/env-1/restart")
	if !ok || rule.point != v1.PermAppRestart {
		t.Fatalf("rule = %+v, ok = %v", rule, ok)
	}
	if _, ok := server.agentRuleFor(http.MethodPost, "/api/v1/workspaces/ws-1/nope"); ok {
		t.Fatal("不存在的路径不应命中声明")
	}
}

// TestAgentRouteGuardRejectsHumanOnlyActions verifies run credentials get 403 for human-only actions before handlers run; no escalation request is created.
func TestAgentRouteGuardRejectsHumanOnlyActions(t *testing.T) {
	server := New(config.Config{}, nil, nil, nil, nil)
	server.Routes()
	handler := server.authorizeAgentRoutesForTest(t, http.MethodPost,
		"/api/v1/workspaces/ws-1/operations/op-1/decision")
	request := httptest.NewRequest(http.MethodPost,
		"/api/v1/workspaces/ws-1/operations/op-1/decision", nil)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (body %s)", recorder.Code, recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), "agent_human_only") {
		t.Fatalf("body = %s, want agent_human_only", recorder.Body.String())
	}
}

// TestAgentRouteGuardRejectsUndeclaredRoutes verifies routes bypassing s.route fail closed for run credentials.
func TestAgentRouteGuardRejectsUndeclaredRoutes(t *testing.T) {
	server := New(config.Config{}, nil, nil, nil, nil)
	server.Routes()
	router := chi.NewRouter()
	router.Use(withRunPrincipal(auth.RunActor{
		RunID: "run-1", AttemptID: "att-1", AgentID: "agent-1", WorkspaceID: "ws-1", OriginUserID: "u-1",
	}))
	router.Use(server.agentRouteGuard)
	router.Post("/api/v1/workspaces/{workspace_id}/undeclared", func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("undeclared route must not reach the handler")
	})
	request := httptest.NewRequest(http.MethodPost, "/api/v1/workspaces/ws-1/undeclared", nil)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", recorder.Code)
	}
	if !strings.Contains(recorder.Body.String(), "agent_route_undeclared") {
		t.Fatalf("body = %s, want agent_route_undeclared", recorder.Body.String())
	}
}

// TestAgentRouteGuardSkipsUserSessions verifies interactive sessions are unaffected by run-credential rules.
func TestAgentRouteGuardSkipsUserSessions(t *testing.T) {
	server := &Server{}
	router := chi.NewRouter()
	router.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := contextWithPrincipal(r, auth.Principal{UserID: "u-1"})
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	})
	router.Use(server.agentRouteGuard)
	router.Get("/api/v1/workspaces/{workspace_id}/members", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	request := httptest.NewRequest(http.MethodGet, "/api/v1/workspaces/ws-1/members", nil)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", recorder.Code)
	}
}

// TestAgentRouteGuardResolvesDeclaredRoute verifies declared routes are not rejected as undeclared; missing services return 503, not 403.
func TestAgentRouteGuardResolvesDeclaredRoute(t *testing.T) {
	server := New(config.Config{}, nil, nil, nil, nil)
	server.Routes()
	handler := server.authorizeAgentRoutesForTest(t, http.MethodPost,
		"/api/v1/workspaces/ws-1/apps/app-1/environments/env-1/restart")
	request := httptest.NewRequest(http.MethodPost,
		"/api/v1/workspaces/ws-1/apps/app-1/environments/env-1/restart", nil)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code == http.StatusForbidden {
		t.Fatalf("declared route must not be rejected as forbidden: %s", recorder.Body.String())
	}
}

// TestAgentReleaseIntentPoint verifies the create-release route swaps to the rollback point by intent; both directions stay restricted and the body remains readable for digesting and handlers.
func TestAgentReleaseIntentPoint(t *testing.T) {
	request := func(body string) *http.Request {
		return httptest.NewRequest(http.MethodPost,
			"/api/v1/workspaces/ws-1/apps/app-1/releases", strings.NewReader(body))
	}
	rollback := request(`{"intent":"rollback","release_id":"release-1"}`)
	if point, ok := agentReleaseIntentPoint(rollback, v1.PermAppRelease); !ok || point != v1.PermAppRollback {
		t.Fatalf("rollback point = %v, ok = %v", point, ok)
	}
	replayed, err := io.ReadAll(rollback.Body)
	if err != nil || !strings.Contains(string(replayed), "release-1") {
		t.Fatalf("body must stay readable: %q, %v", replayed, err)
	}
	release := request(`{"intent":"release"}`)
	if _, ok := agentReleaseIntentPoint(release, v1.PermAppRelease); ok {
		t.Fatal("release intent must keep the release point")
	}
	if _, ok := agentReleaseIntentPoint(request(`{"intent":"rollback"}`), v1.PermAppRestart); ok {
		t.Fatal("only the release route swaps point")
	}
}

// TestAgentRequestParamsBindCall verifies escalation digests bind to the specific request.
func TestAgentRequestParamsBindCall(t *testing.T) {
	first := httptest.NewRequest(http.MethodPost, "/api/v1/workspaces/ws-1/apps/app-1/releases?x=1",
		strings.NewReader(`{"intent":"release"}`))
	params, err := agentRequestParams(first)
	if err != nil {
		t.Fatalf("params: %v", err)
	}
	if params["query"] != "x=1" || params["body_sha256"] == nil {
		t.Fatalf("params = %+v", params)
	}
	replayed, err := io.ReadAll(first.Body)
	if err != nil || string(replayed) != `{"intent":"release"}` {
		t.Fatalf("body must be restored: %q, %v", replayed, err)
	}
	second, err := agentRequestParams(httptest.NewRequest(http.MethodPost,
		"/api/v1/workspaces/ws-1/apps/app-1/releases?x=1", strings.NewReader(`{"intent":"rollback"}`)))
	if err != nil {
		t.Fatalf("params: %v", err)
	}
	if second["body_sha256"] == params["body_sha256"] {
		t.Fatal("different bodies must not share a digest")
	}
}

func TestAgentClusterCreateIntentPoint(t *testing.T) {
	path := "/api/v1/workspaces/ws-1/clusters"
	cases := []struct {
		name string
		body string
		want v1.PermissionPoint
		ok   bool
	}{
		{"default empty body adopts", "", v1.PermClusterAdopt, true},
		{"omitted source adopts", `{"name":"prod"}`, v1.PermClusterAdopt, true},
		{"explicit adopted", `{"source":"adopted","name":"prod"}`, v1.PermClusterAdopt, true},
		{"explicit created", `{"source":"created","name":"prod"}`, v1.PermClusterCreate, true},
		{"unknown source falls back", `{"source":"other"}`, "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(tc.body))
			got, ok := agentClusterCreateIntentPoint(req, path, v1.PermClusterCreate)
			if ok != tc.ok || got != tc.want {
				t.Fatalf("got (%v, %v), want (%v, %v)", got, ok, tc.want, tc.ok)
			}
			replayed, err := io.ReadAll(req.Body)
			if err != nil || string(replayed) != tc.body {
				t.Fatalf("body must be restored intact: got %q, err %v", string(replayed), err)
			}
		})
	}
}

func TestObserveModeAllowedHTTPAndPoints(t *testing.T) {
	incidentTopic := "topic-inc-1"
	allowed := []struct{ method, path string }{
		{http.MethodGet, "/api/v1/workspaces/ws-1/projects"},
		{http.MethodHead, "/api/v1/workspaces/ws-1/apps/app-1"},
		{http.MethodPost, "/api/v1/workspaces/ws-1/topics/" + incidentTopic + "/messages"},
		{http.MethodPost, "/api/v1/workspaces/ws-1/monitoring/configs/validate"},
		{http.MethodPost, "/api/v1/workspaces/ws-1/alerting/rules/preview"},
		{http.MethodPost, "/api/v1/workspaces/ws-1/agents/a-1/bot/memory/recall"},
	}
	for _, tc := range allowed {
		if !isObserveModeAllowedHTTP(tc.method, tc.path, incidentTopic) {
			t.Errorf("%s %s should be allowed in observe mode", tc.method, tc.path)
		}
	}
	blocked := []struct{ method, path string }{
		{http.MethodPost, "/api/v1/workspaces/ws-1/topics/other-topic/messages"},
		{http.MethodPatch, "/api/v1/workspaces/ws-1/topics/" + incidentTopic},
		{http.MethodPost, "/api/v1/workspaces/ws-1/apps/app-1/environments/env-1/restart"},
		{http.MethodPut, "/api/v1/workspaces/ws-1/apps/app-1/environments/env-1/replicas"},
		{http.MethodDelete, "/api/v1/workspaces/ws-1/projects/p-1"},
		{http.MethodPost, "/api/v1/workspaces/ws-1/clusters/c-1/k8s/apply"},
	}
	for _, tc := range blocked {
		if isObserveModeAllowedHTTP(tc.method, tc.path, incidentTopic) {
			t.Errorf("%s %s must be blocked in observe mode", tc.method, tc.path)
		}
	}
	if !isReadOnlyPermissionPoint(v1.PermAppRead) || !isReadOnlyPermissionPoint(v1.PermInfraRead) || !isReadOnlyPermissionPoint(v1.PermAuditRead) {
		t.Fatal("read-only points must be allowed")
	}
	for _, p := range []v1.PermissionPoint{v1.PermMachineShell, v1.PermPodExec, v1.PermAppRestart, v1.PermAppRelease, v1.PermNodeManage} {
		if isReadOnlyPermissionPoint(p) {
			t.Errorf("mutating point %s must not be read-only", p)
		}
	}
	if got := permissionForOperation("cluster.adopt"); got != v1.PermClusterAdopt {
		t.Errorf("cluster.adopt = %s, want %s", got, v1.PermClusterAdopt)
	}
	if got := permissionForOperation("cluster.create"); got != v1.PermClusterCreate {
		t.Errorf("cluster.create = %s, want %s", got, v1.PermClusterCreate)
	}
	if got := permissionForOperation("ingress.apply"); got != v1.PermIngressManage {
		t.Errorf("ingress.apply = %s, want %s", got, v1.PermIngressManage)
	}
	if got := permissionForOperation("unknown.kind"); got != v1.PermClusterAdopt {
		t.Errorf("unknown.kind = %s, want %s", got, v1.PermClusterAdopt)
	}
}

// withRunPrincipal simulates the post-requireAuth context where the request uses run credentials.
func withRunPrincipal(run auth.RunActor) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := contextWithPrincipal(r, auth.Principal{UserID: run.OriginUserID, Run: &run})
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// authorizeAgentRoutesForTest builds a guard-only router with real route declarations and run-credential context.
func (s *Server) authorizeAgentRoutesForTest(t *testing.T, method, pattern string) http.Handler {
	t.Helper()
	router := chi.NewRouter()
	router.Use(withRunPrincipal(auth.RunActor{
		RunID: "run-1", AttemptID: "att-1", AgentID: "agent-1", WorkspaceID: "ws-1", OriginUserID: "u-1",
	}))
	router.Use(s.agentRouteGuard)
	router.Method(method, pattern, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	return router
}

// contextWithPrincipal stores the principal in the request context to simulate post-requireAuth state.
func contextWithPrincipal(r *http.Request, principal auth.Principal) context.Context {
	return context.WithValue(r.Context(), contextKeyPrincipal, principal)
}
