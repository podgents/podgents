package naming

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestCopyPicksFirstFreeName(t *testing.T) {
	taken := map[string]bool{"Alpha (1)": true}
	name, ok := Copy("Alpha", 80, func(candidate string) bool { return taken[candidate] })
	if !ok {
		t.Fatal("expected a free copy name")
	}
	if name != "Alpha (2)" {
		t.Fatalf("expected Alpha (2), got %q", name)
	}
}

func TestCopyRespectsRuneLimit(t *testing.T) {
	base := strings.Repeat("结算", 60)
	name, ok := Copy(base, 80, func(string) bool { return false })
	if !ok {
		t.Fatal("expected a free copy name")
	}
	if utf8.RuneCountInString(name) > 80 {
		t.Fatalf("copy name exceeds limit: %d runes", utf8.RuneCountInString(name))
	}
	if !strings.HasSuffix(name, " (1)") {
		t.Fatalf("copy name lost its suffix: %q", name)
	}
}

func TestCopyFailsWhenEveryCandidateIsTaken(t *testing.T) {
	if _, ok := Copy("Alpha", 80, func(string) bool { return true }); ok {
		t.Fatal("expected no free copy name")
	}
}
