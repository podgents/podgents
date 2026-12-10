package httpapi_test

import (
	"context"
	"errors"
	"testing"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/auth"
	"github.com/podgents/podgents/server/internal/httpapi"
	"github.com/podgents/podgents/server/internal/shell"
)

// TestAuthorizeSSHUsesRolePermissions covers the terminal authorization path: built-in presets and
// custom roles are judged by their effective permission set, not by the role name.
func TestAuthorizeSSHUsesRolePermissions(t *testing.T) {
	server := &httpapi.Server{}
	machine := shell.Target{Kind: shell.KindMachine, WorkspaceID: "ws-1", MachineID: "machine-1"}
	pod := shell.Target{Kind: shell.KindPod, WorkspaceID: "ws-1", ClusterID: "cluster-1", Pod: "api-0"}

	principal := func(role v1.UserRole, permissions []v1.PermissionPoint) auth.Principal {
		return auth.Principal{UserID: "u-1", Memberships: []auth.Membership{{
			WorkspaceID: "ws-1", Role: role, Permissions: permissions,
		}}}
	}

	cases := []struct {
		name    string
		actor   auth.Principal
		target  shell.Target
		wantErr string
	}{
		{
			name:   "superadmin preset",
			actor:  principal(v1.RoleSuperAdmin, v1.PresetPermissionPoints(v1.RoleSuperAdmin)),
			target: machine,
		},
		{
			name:   "custom role with machine shell",
			actor:  principal(v1.RoleMember, []v1.PermissionPoint{v1.PermMachineShell}),
			target: machine,
		},
		{
			name:    "custom role without machine shell",
			actor:   principal(v1.RoleMember, []v1.PermissionPoint{v1.PermTopicMessage}),
			target:  machine,
			wantErr: string(v1.ErrRoleRequired),
		},
		{
			name:   "custom role with pod exec",
			actor:  principal(v1.RoleMember, []v1.PermissionPoint{v1.PermPodExec}),
			target: pod,
		},
		{
			name:    "machine shell does not grant pod exec",
			actor:   principal(v1.RoleMember, []v1.PermissionPoint{v1.PermMachineShell}),
			target:  pod,
			wantErr: string(v1.ErrRoleRequired),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := server.AuthorizeSSH(context.Background(), tc.actor, tc.target)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("AuthorizeSSH = %v", err)
				}
				return
			}
			var apiErr v1.APIError
			if !errors.As(err, &apiErr) || string(apiErr.Code) != tc.wantErr {
				t.Fatalf("AuthorizeSSH = %v, want %s", err, tc.wantErr)
			}
		})
	}
}

// TestAuthorizeSSHBlocksObserveModeRun verifies observe-mode ops runs cannot open machine or pod shells.
func TestAuthorizeSSHBlocksObserveModeRun(t *testing.T) {
	server := &httpapi.Server{
		ObserveModeCheck: func(_ context.Context, workspaceID, runID, _ string) (bool, error) {
			return workspaceID == "ws-1" && runID == "run-observe", nil
		},
	}
	runPrincipal := auth.Principal{
		UserID: "u-1",
		Run: &auth.RunActor{
			WorkspaceID:  "ws-1",
			RunID:        "run-observe",
			AttemptID:    "att-1",
			AgentID:      "agent-1",
			OriginUserID: "u-1",
		},
	}
	for _, target := range []shell.Target{
		{Kind: shell.KindMachine, WorkspaceID: "ws-1", MachineID: "machine-1"},
		{Kind: shell.KindPod, WorkspaceID: "ws-1", ClusterID: "cluster-1", Pod: "api-0"},
	} {
		err := server.AuthorizeSSH(context.Background(), runPrincipal, target)
		var apiErr v1.APIError
		if !errors.As(err, &apiErr) || apiErr.Code != v1.ErrForbidden {
			t.Fatalf("target %s: err = %v, want forbidden", target.Kind, err)
		}
		if reason, _ := apiErr.Details["reason"].(string); reason != "ops_observe_mode_read_only" {
			t.Fatalf("target %s: reason = %q, want ops_observe_mode_read_only", target.Kind, reason)
		}
	}
}
