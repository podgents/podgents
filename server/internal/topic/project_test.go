package topic

import (
	"errors"
	"strings"
	"testing"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// TestNormalizeProjectLinks covers project public link edge cases: only absolute
// http/https URLs are accepted; blank entries are dropped, duplicates removed,
// order preserved, and count and per-item length are limited.
func TestNormalizeProjectLinks(t *testing.T) {
	cases := []struct {
		name   string
		input  []string
		want   []string
		reason string
	}{
		{
			name:  "keeps order and drops blanks",
			input: []string{" https://github.com/org/repo ", "", "  ", "http://git.example.com/team/app.git"},
			want:  []string{"https://github.com/org/repo", "http://git.example.com/team/app.git"},
		},
		{
			name:  "dedupes identical links",
			input: []string{"https://github.com/org/repo", "https://github.com/org/repo"},
			want:  []string{"https://github.com/org/repo"},
		},
		{
			name:  "empty list stays empty",
			input: []string{},
			want:  []string{},
		},
		{name: "rejects relative path", input: []string{"/org/repo"}, reason: "link_invalid"},
		{name: "rejects ssh git url", input: []string{"git@github.com:org/repo.git"}, reason: "link_invalid"},
		{name: "rejects missing scheme", input: []string{"github.com/org/repo"}, reason: "link_invalid"},
		{name: "rejects other scheme", input: []string{"ftp://files.example.com/repo"}, reason: "link_invalid"},
		{
			name:   "rejects too long link",
			input:  []string{"https://example.com/" + strings.Repeat("a", maxProjectLinkLen)},
			reason: "link_too_long",
		},
		{
			name: "rejects too many links",
			input: []string{
				"https://example.com/1", "https://example.com/2", "https://example.com/3",
				"https://example.com/4", "https://example.com/5", "https://example.com/6",
				"https://example.com/7", "https://example.com/8", "https://example.com/9",
				"https://example.com/10", "https://example.com/11",
			},
			reason: "too_many_links",
		},
	}

	for _, tc := range cases {
		got, err := normalizeProjectLinks(tc.input)
		if tc.reason != "" {
			if err == nil {
				t.Fatalf("%s: expected %s, got %v", tc.name, tc.reason, got)
			}
			var apiErr v1.APIError
			if !errors.As(err, &apiErr) {
				t.Fatalf("%s: unexpected error type %v", tc.name, err)
			}
			if apiErr.Details["field"] != "links" || apiErr.Details["reason"] != tc.reason {
				t.Fatalf("%s: details = %v, want field=links reason=%s", tc.name, apiErr.Details, tc.reason)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%s: unexpected error %v", tc.name, err)
		}
		if len(got) != len(tc.want) {
			t.Fatalf("%s: got %v, want %v", tc.name, got, tc.want)
		}
		for i := range tc.want {
			if got[i] != tc.want[i] {
				t.Fatalf("%s: got %v, want %v", tc.name, got, tc.want)
			}
		}
	}
}

// TestNormalizeProjectWriteKeepsOmittedLinks verifies omitted (nil) links are
// left untouched so Update keeps existing values; only an explicit empty slice clears them.
func TestNormalizeProjectWriteKeepsOmittedLinks(t *testing.T) {
	omitted := ProjectWrite{Name: "项目"}
	if err := normalizeProjectWrite(&omitted); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if omitted.Links != nil {
		t.Fatalf("omitted links must stay nil, got %v", omitted.Links)
	}

	cleared := ProjectWrite{Name: "项目", Links: []string{}}
	if err := normalizeProjectWrite(&cleared); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cleared.Links == nil || len(cleared.Links) != 0 {
		t.Fatalf("explicit empty links must stay an empty slice, got %v", cleared.Links)
	}
}

