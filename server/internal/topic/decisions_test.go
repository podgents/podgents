package topic

import (
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestValidateDecisionTitle(t *testing.T) {
	if _, err := validateDecisionTitle("   "); err == nil {
		t.Fatal("expected error for blank title")
	}
	if _, err := validateDecisionTitle("line1\nline2"); err == nil {
		t.Fatal("expected error for control char in title")
	}
	if _, err := validateDecisionTitle(strings.Repeat("a", maxDecisionTitle+1)); err == nil {
		t.Fatal("expected error for oversized title")
	}
	got, err := validateDecisionTitle("  Adopt PostgreSQL advisory locks  ")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "Adopt PostgreSQL advisory locks" {
		t.Fatalf("got %q", got)
	}
}

func TestNormalizeDecisionReferences(t *testing.T) {
	refs, err := normalizeDecisionReferences([]DecisionReference{
		{URL: "https://github.com/podgents/podgents/pull/165", Title: "Mermaid lazy load"},
		{URL: "https://github.com/podgents/podgents/pull/165", Title: "Duplicate"},
		{URL: "https://github.com/podgents/podgents/issues/42"},
		{URL: "https://github.com/podgents/podgents/commit/92eae03"},
		{URL: "https://docs.example.com/rfc/decision-ledger"},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(refs) != 4 {
		t.Fatalf("len(refs) = %d, want 4", len(refs))
	}
	wantKinds := []string{"pull_request", "issue", "commit", "link"}
	for i, want := range wantKinds {
		if refs[i].Kind != want {
			t.Fatalf("refs[%d].Kind = %q, want %q", i, refs[i].Kind, want)
		}
	}
	if refs[0].Title != "Mermaid lazy load" {
		t.Fatalf("refs[0].Title = %q", refs[0].Title)
	}

	for _, bad := range []DecisionReference{
		{URL: "javascript:alert(1)"},
		{URL: "ftp://example.com/file"},
		{URL: "https:///no-host"},
		{URL: "https://example.com/ok", Kind: "unknown"},
	} {
		if _, err := normalizeDecisionReferences([]DecisionReference{bad}); err == nil {
			t.Fatalf("expected error for %+v", bad)
		}
	}
}

func TestDeriveDecisionExcerpt(t *testing.T) {
	if got := deriveDecisionExcerpt("  \n\t  "); got != "" {
		t.Fatalf("got %q, want empty", got)
	}
	if got := deriveDecisionExcerpt("First   line\n\nsecond\tline"); got != "First line second line" {
		t.Fatalf("got %q", got)
	}
	long := strings.Repeat("字", autoDecisionExcerpt+20)
	got := deriveDecisionExcerpt(long)
	if !strings.HasSuffix(got, "…") {
		t.Fatalf("expected ellipsis suffix, got %q", got)
	}
	if len([]rune(got)) != autoDecisionExcerpt {
		t.Fatalf("len(runes) = %d, want %d", len([]rune(got)), autoDecisionExcerpt)
	}
}

func TestDefaultDeciderFromSource(t *testing.T) {
	userID := uuid.NewString()
	agentID := uuid.NewString()

	kind, id, ok := defaultDeciderFromSource(sourceMessageInfo{AuthorKind: "agent", AuthorID: agentID})
	if !ok || kind != "agent" || id != agentID {
		t.Fatalf("got (%q, %q, %v)", kind, id, ok)
	}
	kind, id, ok = defaultDeciderFromSource(sourceMessageInfo{AuthorKind: "system", AuthorID: "system", CausedBy: userID})
	if !ok || kind != "user" || id != userID {
		t.Fatalf("got (%q, %q, %v)", kind, id, ok)
	}
	if _, _, ok := defaultDeciderFromSource(sourceMessageInfo{AuthorKind: "system", AuthorID: "system"}); ok {
		t.Fatal("expected ok=false when no valid author or caused_by")
	}
}
