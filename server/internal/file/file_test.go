package file

import (
	"strings"
	"testing"
)

func TestSanitizeNameRejectsPathTraversal(t *testing.T) {
	cases := map[string]string{
		"report.pdf":           "report.pdf",
		"  report.pdf  ":       "report.pdf",
		"../../etc/passwd":     "passwd",
		"..\\..\\windows\\ini": "ini",
		"/absolute/path/a.txt": "a.txt",
	}
	for input, want := range cases {
		got, err := sanitizeName(input)
		if err != nil {
			t.Fatalf("sanitizeName(%q): %v", input, err)
		}
		if got != want {
			t.Errorf("sanitizeName(%q) = %q, want %q", input, got, want)
		}
		if strings.Contains(got, "..") || strings.ContainsAny(got, `/\`) {
			t.Errorf("sanitized name %q must not contain path separators", got)
		}
	}
	for _, bad := range []string{"", "   ", ".", "..", "a/.."} {
		if _, err := sanitizeName(bad); err == nil {
			t.Errorf("sanitizeName(%q) must fail", bad)
		}
	}
}

func TestSanitizeNameTruncatesLongNames(t *testing.T) {
	name := strings.Repeat("名", 200) + ".txt"
	got, err := sanitizeName(name)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) > 255 {
		t.Fatalf("name length = %d bytes, want <= 255", len(got))
	}
	if !strings.HasSuffix(got, ".txt") {
		t.Fatalf("truncation must not split a rune: %q", got)
	}
}

func TestSafePathRejectsEscapes(t *testing.T) {
	service := &Service{root: t.TempDir()}
	if _, err := service.safePath("../outside"); err == nil {
		t.Fatal("path escaping the root must be rejected")
	}
	if _, err := service.safePath("workspace-id/file-id"); err != nil {
		t.Fatalf("valid storage key rejected: %v", err)
	}
}
