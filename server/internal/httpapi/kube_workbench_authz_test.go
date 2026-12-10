package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/auth"
	"github.com/podgents/podgents/server/internal/infra"
)

func requestWithAuth(principal auth.Principal, membership auth.Membership) *http.Request {
	req := httptest.NewRequest(http.MethodGet, "/api/v1/workspaces/ws-1/clusters/c-1/k8s/resource?kind=Secrets&namespace=prod&name=db", nil)
	ctx := context.WithValue(req.Context(), contextKeyPrincipal, principal)
	ctx = context.WithValue(ctx, contextKeyMembership, membership)
	return req.WithContext(ctx)
}

func TestCanRevealKubeSecretsChecksRoleRunAndDelegatedScope(t *testing.T) {
	srv := &Server{}
	adminMember := auth.Membership{WorkspaceID: "ws-1", Role: v1.RoleAdmin, Permissions: v1.PresetPermissionPoints(v1.RoleAdmin)}
	readMember := auth.Membership{WorkspaceID: "ws-1", Role: v1.RoleMember, Permissions: []v1.PermissionPoint{v1.PermInfraRead}}

	// Interactive admin may reveal Secret values.
	if !srv.canRevealKubeSecrets(requestWithAuth(auth.Principal{UserID: "u-admin"}, adminMember)) {
		t.Fatal("interactive admin must be allowed to reveal secrets")
	}

	// Read-only member must not reveal Secret values.
	if srv.canRevealKubeSecrets(requestWithAuth(auth.Principal{UserID: "u-member"}, readMember)) {
		t.Fatal("read-only member must not reveal secrets")
	}

	// Delegated automation token with read/write but without secrets scope must not reveal Secret values.
	writeOnlyToken := auth.Principal{
		UserID:     "u-admin",
		Credential: &auth.Credential{ID: "cred-1", Kind: "automation", WorkspaceID: "ws-1", Scopes: []string{auth.ScopeRead, auth.ScopeWrite}},
	}
	if srv.canRevealKubeSecrets(requestWithAuth(writeOnlyToken, adminMember)) {
		t.Fatal("delegated token without secrets scope must not reveal secrets")
	}

	// Delegated automation token with secrets scope + admin role may reveal Secret values.
	secretToken := auth.Principal{
		UserID:     "u-admin",
		Credential: &auth.Credential{ID: "cred-2", Kind: "automation", WorkspaceID: "ws-1", Scopes: []string{auth.ScopeRead, auth.ScopeSecrets}},
	}
	if !srv.canRevealKubeSecrets(requestWithAuth(secretToken, adminMember)) {
		t.Fatal("delegated admin token with secrets scope must be allowed to reveal secrets")
	}

	// Agent Run credential without Agents service / PermNodeManage must fail closed (never bypassed by authorize).
	runActor := auth.Principal{
		UserID: "u-admin",
		Run:    &auth.RunActor{WorkspaceID: "ws-1", AgentID: "ag-1", RunID: "run-1", OriginUserID: "u-admin"},
	}
	if srv.canRevealKubeSecrets(requestWithAuth(runActor, adminMember)) {
		t.Fatal("agent run credential without verified PermNodeManage grant must not reveal secrets")
	}

	// Mixed/upper-case kind values must still be treated as secrets and redacted for read-only callers.
	for _, rawKind := range []string{"secrets", "Secrets", "SECRETS", " Secrets "} {
		if srv.shouldRevealKubeSecrets(requestWithAuth(auth.Principal{UserID: "u-member"}, readMember), rawKind) {
			t.Fatalf("read-only member must not reveal %q", rawKind)
		}
		if srv.shouldRevealKubeSecrets(requestWithAuth(writeOnlyToken, adminMember), rawKind) {
			t.Fatalf("write-only delegated token must not reveal %q", rawKind)
		}
		if srv.shouldRevealKubeSecrets(requestWithAuth(runActor, adminMember), rawKind) {
			t.Fatalf("agent run without verified grant must not reveal %q", rawKind)
		}
	}
	if !srv.shouldRevealKubeSecrets(requestWithAuth(auth.Principal{UserID: "u-member"}, readMember), "pods") {
		t.Fatal("non-secret resource must not be redacted")
	}
}

func TestRequireDelegatedScopeRejectsMissingSecretScope(t *testing.T) {
	srv := &Server{}
	adminMember := auth.Membership{WorkspaceID: "ws-1", Role: v1.RoleAdmin, Permissions: v1.PresetPermissionPoints(v1.RoleAdmin)}
	writeOnly := auth.Principal{
		UserID:     "u-admin",
		Credential: &auth.Credential{ID: "cred-1", Kind: "automation", WorkspaceID: "ws-1", Scopes: []string{auth.ScopeRead, auth.ScopeWrite}},
	}
	rec := httptest.NewRecorder()
	req := requestWithAuth(writeOnly, adminMember)
	if srv.requireDelegatedScope(rec, req, ScopeSecrets) {
		t.Fatal("expected write-only delegated credential to be rejected for secrets scope")
	}
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}

	// Interactive user passes through.
	rec2 := httptest.NewRecorder()
	req2 := requestWithAuth(auth.Principal{UserID: "u-admin"}, adminMember)
	if !srv.requireDelegatedScope(rec2, req2, ScopeSecrets) {
		t.Fatal("expected interactive session to pass requireDelegatedScope")
	}
}

func TestKubeWorkbenchReadAndSecretDeleteAuthorization(t *testing.T) {
	srv := &Server{Infra: &infra.Service{}}
	noInfraRead := auth.Membership{WorkspaceID: "ws-1", Role: v1.RoleMember, Permissions: []v1.PermissionPoint{}}
	caller := auth.Principal{UserID: "u-1"}

	readCases := []struct {
		name    string
		path    string
		handler func(http.ResponseWriter, *http.Request)
	}{
		{"summary", "/api/v1/workspaces/ws-1/clusters/c-1/k8s/summary", srv.handleGetKubeSummary},
		{"list", "/api/v1/workspaces/ws-1/clusters/c-1/k8s/resources/pods", srv.handleListKubeResources},
		{"get", "/api/v1/workspaces/ws-1/clusters/c-1/k8s/resource?kind=pods&namespace=default&name=web-0", srv.handleGetKubeResource},
	}
	for _, tc := range readCases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			req.SetPathValue("workspace_id", "ws-1")
			req.SetPathValue("cluster_id", "c-1")
			req.SetPathValue("kind", "pods")
			ctx := context.WithValue(req.Context(), contextKeyPrincipal, caller)
			ctx = context.WithValue(ctx, contextKeyMembership, noInfraRead)
			rec := httptest.NewRecorder()
			tc.handler(rec, req.WithContext(ctx))
			if rec.Code != http.StatusForbidden {
				t.Fatalf("%s without PermInfraRead = %d, want 403", tc.name, rec.Code)
			}
		})
	}

	// Deleting a Kubernetes Secret through a delegated credential without ScopeSecrets must fail with 403.
	adminMember := auth.Membership{WorkspaceID: "ws-1", Role: v1.RoleAdmin, Permissions: v1.PresetPermissionPoints(v1.RoleAdmin)}
	writeOnlyToken := auth.Principal{
		UserID:     "u-admin",
		Credential: &auth.Credential{ID: "cred-1", Kind: "automation", WorkspaceID: "ws-1", Scopes: []string{auth.ScopeRead, auth.ScopeWrite}},
	}
	delReq := httptest.NewRequest(http.MethodDelete, "/api/v1/workspaces/ws-1/clusters/c-1/k8s/resource?kind=secrets&namespace=prod&name=db", nil)
	delReq.SetPathValue("workspace_id", "ws-1")
	delReq.SetPathValue("cluster_id", "c-1")
	ctx := context.WithValue(delReq.Context(), contextKeyPrincipal, writeOnlyToken)
	ctx = context.WithValue(ctx, contextKeyMembership, adminMember)
	rec := httptest.NewRecorder()
	srv.handleDeleteKubeResource(rec, delReq.WithContext(ctx))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("delete secret without ScopeSecrets = %d, want 403", rec.Code)
	}
}

func TestInfraReadScopeAndOperationAuthorization(t *testing.T) {
	srv := &Server{Infra: &infra.Service{}}
	noInfraRead := auth.Membership{WorkspaceID: "ws-1", Role: v1.RoleMember, Permissions: []v1.PermissionPoint{}}
	caller := auth.Principal{UserID: "u-1"}

	readHandlers := []struct {
		name    string
		handler func(http.ResponseWriter, *http.Request)
	}{
		{"support-matrix", srv.handleInfraSupportMatrix},
		{"list-clusters", srv.handleListClusters},
		{"get-cluster", srv.handleGetCluster},
		{"list-nodes", srv.handleListNodes},
		{"list-operations", srv.handleListOperations},
		{"get-operation", srv.handleGetOperation},
		{"list-environments", srv.handleListEnvironments},
		{"get-environment", srv.handleGetEnvironment},
		{"list-scopes", srv.handleListScopes},
		{"list-targets", srv.handleListDeploymentTargets},
		{"list-ingresses", srv.handleListIngresses},
		{"get-ingress", srv.handleGetIngress},
		{"list-certs", srv.handleListCertificates},
		{"get-cert", srv.handleGetCertificate},
		{"get-scope", srv.handleGetScope},
	}
	for _, tc := range readHandlers {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/workspaces/ws-1/test", nil)
			req.SetPathValue("workspace_id", "ws-1")
			req.SetPathValue("cluster_id", "c-1")
			req.SetPathValue("operation_id", "op-1")
			req.SetPathValue("environment_id", "env-1")
			req.SetPathValue("app_id", "app-1")
			req.SetPathValue("ingress_id", "ing-1")
			req.SetPathValue("certificate_id", "cert-1")
			ctx := context.WithValue(req.Context(), contextKeyPrincipal, caller)
			ctx = context.WithValue(ctx, contextKeyMembership, noInfraRead)
			rec := httptest.NewRecorder()
			tc.handler(rec, req.WithContext(ctx))
			if rec.Code != http.StatusForbidden {
				t.Fatalf("%s without read permission = %d, want 403", tc.name, rec.Code)
			}
		})
	}

	opCases := map[string]v1.PermissionPoint{
		"ingress.apply":     v1.PermIngressManage,
		"cluster.create":    v1.PermClusterCreate,
		"cluster.precheck":  v1.PermClusterCreate,
		"cluster.reconcile": v1.PermClusterCreate,
		"cluster.destroy":   v1.PermClusterDestroy,
		"cluster.detach":    v1.PermClusterDetach,
		"node.join":         v1.PermNodeManage,
		"node.drain":        v1.PermNodeManage,
		"node.remove":       v1.PermNodeManage,
		"cluster.adopt":     v1.PermClusterAdopt,
		"unknown.kind":      v1.PermClusterAdopt,
	}
	for kind, want := range opCases {
		if got := permissionForOperation(kind); got != want {
			t.Fatalf("permissionForOperation(%q) = %q, want %q", kind, got, want)
		}
	}
}
