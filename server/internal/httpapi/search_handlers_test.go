package httpapi

import (
	"context"
	"net/http"
	"testing"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/auth"
	"github.com/podgents/podgents/server/internal/ops"
)

func TestScoreSearchMatch(t *testing.T) {
	t.Run("empty tokens match with base score", func(t *testing.T) {
		if got := scoreSearchMatch("", nil, "Any Title"); got != 1 {
			t.Fatalf("score = %d, want 1", got)
		}
	})

	t.Run("ranks exact, prefix, primary, and secondary matches", func(t *testing.T) {
		exact := scoreSearchMatch("alpha", splitSearchTokens("alpha"), "Alpha", "desc")
		prefix := scoreSearchMatch("alpha", splitSearchTokens("alpha"), "Alpha Service", "desc")
		primary := scoreSearchMatch("alpha", splitSearchTokens("alpha"), "My Alpha Service", "desc")
		secondary := scoreSearchMatch("alpha", splitSearchTokens("alpha"), "Beta Service", "uses alpha engine")
		miss := scoreSearchMatch("alpha", splitSearchTokens("alpha"), "Beta Service", "other")

		if !(exact > prefix && prefix > primary && primary > secondary && miss == 0) {
			t.Fatalf("unexpected ranking order: exact=%d prefix=%d primary=%d secondary=%d miss=%d",
				exact, prefix, primary, secondary, miss)
		}
	})

	t.Run("requires all tokens across primary and secondary fields", func(t *testing.T) {
		tokens := splitSearchTokens("prod ingress")
		if got := scoreSearchMatch("prod ingress", tokens, "api.example.com", "prod", "ingress"); got == 0 {
			t.Fatal("expected multi-token match across primary and secondary fields")
		}
		if got := scoreSearchMatch("prod ingress", tokens, "staging", "gateway"); got != 0 {
			t.Fatalf("expected non-matching item to score 0, got %d", got)
		}
	})
}

func TestRankAndCapSearch(t *testing.T) {
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	items := []scoredSearchItem{
		{
			item:      searchResultItem{ID: "3", Title: "Contains api", Kind: "app"},
			score:     2,
			updatedAt: now.Add(2 * time.Minute),
		},
		{
			item:      searchResultItem{ID: "1", Title: "api", Kind: "app"},
			score:     4,
			updatedAt: now,
		},
		{
			item:      searchResultItem{ID: "2", Title: "api-worker", Kind: "app"},
			score:     3,
			updatedAt: now.Add(time.Minute),
		},
		{
			item:      searchResultItem{ID: "4", Title: "Older match", Kind: "app"},
			score:     2,
			updatedAt: now.Add(-time.Minute),
		},
	}

	got := rankAndCapSearch(items, 3)
	if len(got) != 3 {
		t.Fatalf("len = %d, want 3", len(got))
	}
	wantIDs := []string{"1", "2", "3"}
	for i, want := range wantIDs {
		if got[i].ID != want {
			t.Fatalf("index %d id = %s, want %s", i, got[i].ID, want)
		}
	}
}

func TestSearchAppPermissionRequiresPerAppCheckForMembers(t *testing.T) {
	server := &Server{}
	req := &http.Request{}
	ctx := context.WithValue(req.Context(), contextKeyPrincipal, auth.Principal{UserID: "u-member"})
	ctx = context.WithValue(ctx, contextKeyMembership, auth.Membership{
		WorkspaceID: "ws-1",
		Role:        v1.RoleMember,
		Permissions: v1.PresetPermissionPoints(v1.RoleMember),
		AppIDs:      []string{"app-granted"},
	})
	req = req.WithContext(ctx)

	if server.can(req, v1.PermAppRead, "") {
		t.Fatal("empty appID must be denied for member")
	}
	if !server.can(req, v1.PermAppRead, "app-granted") {
		t.Fatal("granted appID must be allowed for member")
	}
	if server.can(req, v1.PermAppRead, "app-other") {
		t.Fatal("ungranted appID must be denied for member")
	}
}

func TestScoreOpsIncidentMatchesTitleAndMultiTokens(t *testing.T) {
	now := time.Date(2026, 12, 2, 11, 0, 0, 0, time.UTC)
	incident := ops.Incident{
		ID:            "inc-1",
		Title:         "Memory saturation triage",
		ObjectKind:    "app",
		ObjectID:      "app-1",
		ObjectName:    "checkout-api",
		AlertRuleName: "High RSS",
		AgentName:     "Ops Bot",
		State:         "investigating",
		UpdatedAt:     now,
	}

	got, ok := scoreOpsIncident("saturation", splitSearchTokens("saturation"), incident)
	if !ok {
		t.Fatal("expected incident title match")
	}
	if got.item.Title != "Memory saturation triage" {
		t.Fatalf("title = %q, want Memory saturation triage", got.item.Title)
	}

	if _, ok := scoreOpsIncident("saturation checkout-api", splitSearchTokens("saturation checkout-api"), incident); !ok {
		t.Fatal("expected multi-token match across incident title and object name")
	}

	fallback := incident
	fallback.Title = ""
	gotFallback, ok := scoreOpsIncident("High RSS", splitSearchTokens("High RSS"), fallback)
	if !ok || gotFallback.item.Title != "High RSS · checkout-api" {
		t.Fatalf("fallback title = %q (ok=%v), want High RSS · checkout-api", gotFallback.item.Title, ok)
	}
}
