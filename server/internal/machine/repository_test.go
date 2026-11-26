package machine

import (
	"testing"

	"github.com/podgents/podgents/server/internal/repository"
)

func TestNormalizeRepositoriesKeepsNilAndEmptySemantics(t *testing.T) {
	nilItems, err := normalizeRepositories(nil)
	if err != nil || nilItems != nil {
		t.Fatalf("nil report = (%v, %v), want (nil, nil)", nilItems, err)
	}
	empty, err := normalizeRepositories([]repository.Report{})
	if err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("empty report = (%v, %v), want non-nil empty", empty, err)
	}
}

func TestNormalizeRepositoriesDedupesAndRejectsInvalid(t *testing.T) {
	items, err := normalizeRepositories([]repository.Report{
		{URL: " https://example.com/repo.git ", Name: " repo ", WorktreeCount: 2},
		{URL: "https://example.com/repo.git", Name: "repo", WorktreeCount: 1},
	})
	if err != nil || len(items) != 1 || items[0].Name != "repo" {
		t.Fatalf("dedupe = (%+v, %v)", items, err)
	}
	if _, err := normalizeRepositories([]repository.Report{{URL: "", Name: "repo"}}); err == nil {
		t.Fatal("empty url must be rejected")
	}
	if _, err := normalizeRepositories([]repository.Report{{URL: "https://example.com/repo", Name: "repo", WorktreeCount: -1}}); err == nil {
		t.Fatal("negative worktree count must be rejected")
	}
}
