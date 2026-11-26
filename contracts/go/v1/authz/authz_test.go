package authz_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/contracts/go/v1/authz"
)

type fixture struct {
	Now    string       `json:"now"`
	Decide []decideCase `json:"decide"`
	Usage  []usageCase  `json:"usage"`
}

type decideCase struct {
	Name    string         `json:"name"`
	Actor   actorFixture   `json:"actor"`
	Request requestFixture `json:"request"`
	Expect  expectFixture  `json:"expect"`
}

type actorFixture struct {
	Kind         string   `json:"kind"`
	ID           string   `json:"id"`
	WorkspaceID  string   `json:"workspace_id"`
	Role         string   `json:"role"`
	AppIDs       []string `json:"app_ids"`
	Capabilities []string `json:"capabilities"`
}

type requestFixture struct {
	WorkspaceID  string        `json:"workspace_id"`
	Point        string        `json:"point"`
	AppID        string        `json:"app_id"`
	Target       string        `json:"target"`
	ParamsDigest string        `json:"params_digest"`
	Grant        *grantFixture `json:"grant"`
}

type grantFixture struct {
	OperationID  string `json:"operation_id"`
	WorkspaceID  string `json:"workspace_id"`
	Point        string `json:"point"`
	Target       string `json:"target"`
	ParamsDigest string `json:"params_digest"`
	State        string `json:"state"`
	ExpiresAt    string `json:"expires_at"`
}

type expectFixture struct {
	Allowed           bool   `json:"allowed"`
	Code              string `json:"code"`
	ElevationRequired bool   `json:"elevation_required"`
	Elevated          bool   `json:"elevated"`
}

type usageCase struct {
	Name   string        `json:"name"`
	Input  usageInput    `json:"input"`
	Expect expectFixture `json:"expect"`
}

type usageInput struct {
	AgentWorkspaceID   string `json:"agent_workspace_id"`
	AgentPublic        bool   `json:"agent_public"`
	AgentOwnerID       string `json:"agent_owner_id"`
	ArrangedByOwner    bool   `json:"arranged_by_owner"`
	RequestUserID      string `json:"request_user_id"`
	RequestWorkspaceID string `json:"request_workspace_id"`
}

func loadFixture(t *testing.T) fixture {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot resolve caller")
	}
	path := filepath.Join(filepath.Dir(file), "..", "..", "..", "fixtures", "authz", "cases.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	var f fixture
	if err := json.Unmarshal(data, &f); err != nil {
		t.Fatalf("decode fixture: %v", err)
	}
	return f
}

// TestDecideAgainstFixtures locks the permission matrix with fixtures: the same input must yield the same decision.
func TestDecideAgainstFixtures(t *testing.T) {
	f := loadFixture(t)
	now, err := time.Parse(time.RFC3339, f.Now)
	if err != nil {
		t.Fatalf("parse now: %v", err)
	}
	if len(f.Decide) == 0 {
		t.Fatal("no decide fixtures")
	}
	for _, tc := range f.Decide {
		t.Run(tc.Name, func(t *testing.T) {
			role := v1.UserRole(tc.Actor.Role)
			actor := authz.Actor{
				Kind:        authz.ActorKind(tc.Actor.Kind),
				ID:          tc.Actor.ID,
				WorkspaceID: tc.Actor.WorkspaceID,
				Role:        role,
				Permissions: v1.PresetPermissionPoints(role),
				AppIDs:      tc.Actor.AppIDs,
			}
			for _, point := range tc.Actor.Capabilities {
				actor.Capabilities = append(actor.Capabilities, v1.PermissionPoint(point))
			}
			req := authz.Request{
				WorkspaceID:  tc.Request.WorkspaceID,
				Point:        v1.PermissionPoint(tc.Request.Point),
				AppID:        tc.Request.AppID,
				Target:       tc.Request.Target,
				ParamsDigest: tc.Request.ParamsDigest,
			}
			if tc.Request.Grant != nil {
				expires, err := time.Parse(time.RFC3339, tc.Request.Grant.ExpiresAt)
				if err != nil {
					t.Fatalf("parse grant expiry: %v", err)
				}
				req.Grant = &authz.ElevationGrant{
					OperationID:  tc.Request.Grant.OperationID,
					WorkspaceID:  tc.Request.Grant.WorkspaceID,
					Point:        v1.PermissionPoint(tc.Request.Grant.Point),
					Target:       tc.Request.Grant.Target,
					ParamsDigest: tc.Request.Grant.ParamsDigest,
					State:        v1.OperationState(tc.Request.Grant.State),
					ExpiresAt:    expires,
				}
			}

			got := authz.Decide(actor, req, now)
			if got.Allowed != tc.Expect.Allowed {
				t.Fatalf("allowed = %v, want %v (reason: %s)", got.Allowed, tc.Expect.Allowed, got.Reason)
			}
			if tc.Expect.Code != "" && string(got.Code) != tc.Expect.Code {
				t.Fatalf("code = %s, want %s", got.Code, tc.Expect.Code)
			}
			if tc.Expect.Code == "" && got.Code != "" && !got.Allowed {
				t.Fatalf("unexpected code %s", got.Code)
			}
			if got.ElevationRequired != tc.Expect.ElevationRequired {
				t.Fatalf("elevation_required = %v, want %v", got.ElevationRequired, tc.Expect.ElevationRequired)
			}
			if got.Elevated != tc.Expect.Elevated {
				t.Fatalf("elevated = %v, want %v", got.Elevated, tc.Expect.Elevated)
			}
		})
	}
}

// TestAgentUsageEligibility locks eligibility for public and private agents, independent of resource permission points.
func TestAgentUsageEligibility(t *testing.T) {
	f := loadFixture(t)
	if len(f.Usage) == 0 {
		t.Fatal("no usage fixtures")
	}
	for _, tc := range f.Usage {
		t.Run(tc.Name, func(t *testing.T) {
			got := authz.CanUseAgent(authz.UsageEligibility{
				AgentWorkspaceID:   tc.Input.AgentWorkspaceID,
				AgentPublic:        tc.Input.AgentPublic,
				AgentOwnerID:       tc.Input.AgentOwnerID,
				ArrangedByOwner:    tc.Input.ArrangedByOwner,
				RequestUserID:      tc.Input.RequestUserID,
				RequestWorkspaceID: tc.Input.RequestWorkspaceID,
			})
			if got.Allowed != tc.Expect.Allowed {
				t.Fatalf("allowed = %v, want %v", got.Allowed, tc.Expect.Allowed)
			}
			if tc.Expect.Code != "" && string(got.Code) != tc.Expect.Code {
				t.Fatalf("code = %s, want %s", got.Code, tc.Expect.Code)
			}
		})
	}
}

// TestDecisionCodesAreRegistered verifies all decision codes are registered in the contract error code table.
func TestDecisionCodesAreRegistered(t *testing.T) {
	f := loadFixture(t)
	now, _ := time.Parse(time.RFC3339, f.Now)
	for _, tc := range f.Decide {
		role := v1.UserRole(tc.Actor.Role)
		actor := authz.Actor{Kind: authz.ActorKind(tc.Actor.Kind), WorkspaceID: tc.Actor.WorkspaceID,
			Role: role, Permissions: v1.PresetPermissionPoints(role)}
		got := authz.Decide(actor, authz.Request{WorkspaceID: tc.Request.WorkspaceID, Point: v1.PermissionPoint(tc.Request.Point)}, now)
		if got.Code != "" {
			if _, ok := v1.Spec(got.Code); !ok {
				t.Errorf("%s: unregistered error code %s", tc.Name, got.Code)
			}
		}
	}
	// Unregistered codes must fall back to internal_error; arbitrary strings must not reach clients.
	fallback := v1.NewAPIError("totally-made-up", nil)
	if fallback.Code != v1.ErrInternal {
		t.Errorf("unknown code must fall back to internal_error, got %s", fallback.Code)
	}
	if fallback.SchemaVersion != v1.SchemaVersion {
		t.Error("API error must carry schema_version")
	}
}
