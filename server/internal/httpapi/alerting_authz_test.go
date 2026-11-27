package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/alerting"
	"github.com/podgents/podgents/server/internal/auth"
)

// alertingAuthzRequest builds a request with the workspace membership the permission check reads.
func alertingAuthzRequest(method, path string, membership auth.Membership) *http.Request {
	req := httptest.NewRequest(method, path, strings.NewReader(`{}`))
	ctx := context.WithValue(req.Context(), contextKeyPrincipal, auth.Principal{UserID: "u-1"})
	ctx = context.WithValue(ctx, contextKeyMembership, membership)
	return req.WithContext(ctx)
}

func alertingMembership(role v1.UserRole, points ...v1.PermissionPoint) auth.Membership {
	return auth.Membership{WorkspaceID: "ws-1", Role: role, Permissions: points}
}

// TestAlertingHandlersEnforcePermissionPoints verifies write handlers reject readers before touching the service.
// A handler that falls back to infra.read lets the request through and panics on the nil pool, so the check is observable.
func TestAlertingHandlersEnforcePermissionPoints(t *testing.T) {
	srv := &Server{Alerting: alerting.New(nil, nil, nil, nil, nil)}
	readOnly := alertingMembership(v1.RoleMember, v1.PermInfraRead)
	responder := alertingMembership(v1.RoleMember, v1.PermInfraRead, v1.PermAlertRespond)

	cases := []struct {
		name    string
		handler http.HandlerFunc
		method  string
		path    string
	}{
		{"rule create", srv.handleAlertingRuleCreate, http.MethodPost, "/api/v1/workspaces/ws-1/alerting/rules"},
		{"rule update", srv.handleAlertingRuleUpdate, http.MethodPut, "/api/v1/workspaces/ws-1/alerting/rules/rule-1"},
		{"silence create", srv.handleAlertingSilenceCreate, http.MethodPost, "/api/v1/workspaces/ws-1/alerting/silences"},
		{"channel update", srv.handleAlertingChannelUpdate, http.MethodPut, "/api/v1/workspaces/ws-1/alerting/channels/ch-1"},
		{"event ack", srv.handleAlertingEventAction("ack"), http.MethodPost, "/api/v1/workspaces/ws-1/alerting/events/ev-1/ack"},
		{"event resolve", srv.handleAlertingEventAction("resolve"), http.MethodPost, "/api/v1/workspaces/ws-1/alerting/events/ev-1/resolve"},
	}
	for _, tc := range cases {
		recorder := httptest.NewRecorder()
		tc.handler(recorder, alertingAuthzRequest(tc.method, tc.path, readOnly))
		if recorder.Code != http.StatusForbidden {
			t.Fatalf("%s as infra.read-only member = %d, want 403 (body %s)", tc.name, recorder.Code, recorder.Body.String())
		}
	}

	// Event actions are the member-level point; rule editing stays admin-level.
	recorder := httptest.NewRecorder()
	srv.handleAlertingRuleCreate(recorder, alertingAuthzRequest(http.MethodPost, "/api/v1/workspaces/ws-1/alerting/rules", responder))
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("responder creating a rule = %d, want 403 (body %s)", recorder.Code, recorder.Body.String())
	}
}

// TestAlertingPermissionPointsByRole verifies the role presets map triage and rule management to different points.
func TestAlertingPermissionPointsByRole(t *testing.T) {
	member := alertingMembership(v1.RoleMember, v1.PresetPermissionPoints(v1.RoleMember)...)
	admin := alertingMembership(v1.RoleAdmin, v1.PresetPermissionPoints(v1.RoleAdmin)...)
	srv := &Server{}

	authorize := func(membership auth.Membership, point v1.PermissionPoint) bool {
		return srv.authorize(alertingAuthzRequest(http.MethodPost, "/api/v1/workspaces/ws-1/alerting/x", membership), point, "") == nil
	}
	if !authorize(member, v1.PermAlertRespond) {
		t.Fatal("member preset must allow alert event triage")
	}
	if authorize(member, v1.PermAlertManage) {
		t.Fatal("member preset must not allow alert rule management")
	}
	if !authorize(admin, v1.PermAlertManage) || !authorize(admin, v1.PermAlertRespond) {
		t.Fatal("admin preset must allow both alert management and triage")
	}
}
