package skill

import (
	"context"
	"errors"
	"net/netip"
	"strings"
	"testing"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

func TestRepoFetchTarget(t *testing.T) {
	cases := []struct {
		name     string
		raw      string
		wantURL  string
		wantRef  string
		wantPath string
	}{
		{
			name:     "blob file",
			raw:      "https://github.com/acme/skills/blob/main/go/review/SKILL.md",
			wantURL:  "https://raw.githubusercontent.com/acme/skills/main/go/review/SKILL.md",
			wantRef:  "main",
			wantPath: "go/review/SKILL.md",
		},
		{
			name:     "tree directory appends SKILL.md",
			raw:      "https://github.com/acme/skills/tree/main/go/review",
			wantURL:  "https://raw.githubusercontent.com/acme/skills/main/go/review/SKILL.md",
			wantRef:  "main",
			wantPath: "go/review/SKILL.md",
		},
		{
			name:     "bare repo defaults to SKILL.md",
			raw:      "https://github.com/acme/skills",
			wantURL:  "https://raw.githubusercontent.com/acme/skills/HEAD/SKILL.md",
			wantRef:  "HEAD",
			wantPath: "SKILL.md",
		},
		{
			name:     "raw url is passed through",
			raw:      "https://raw.githubusercontent.com/acme/skills/main/go/review/SKILL.md",
			wantURL:  "https://raw.githubusercontent.com/acme/skills/main/go/review/SKILL.md",
			wantRef:  "main",
			wantPath: "go/review/SKILL.md",
		},
	}
	for _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			gotURL, origin, err := repoFetchTarget(item.raw)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if gotURL != item.wantURL {
				t.Fatalf("url = %q, want %q", gotURL, item.wantURL)
			}
			if origin["ref"] != item.wantRef || origin["path"] != item.wantPath {
				t.Fatalf("origin = %#v", origin)
			}
			if origin["kind"] != SourceRepo {
				t.Fatalf("kind = %v, want repo", origin["kind"])
			}
		})
	}
}

func TestRepoFetchTargetRejectsUnsafe(t *testing.T) {
	cases := []string{
		"",
		"http://github.com/acme/skills/tree/main/x",
		"https://example.com/acme/skills",
		"https://github.com/acme/skills/tree/main/../../etc/passwd",
		"https://github.com/acme",
	}
	for _, raw := range cases {
		t.Run(raw, func(t *testing.T) {
			if _, _, err := repoFetchTarget(raw); err == nil {
				t.Fatalf("unsafe url accepted: %s", raw)
			} else {
				var apiErr v1.APIError
				if !errors.As(err, &apiErr) || apiErr.Code != v1.ErrInvalidArgument {
					t.Fatalf("code = %v, want invalid_argument", err)
				}
			}
		})
	}
}

func TestParseSkillFile(t *testing.T) {
	body := []byte("---\nname: \"发布检查\"\ndescription: 发布前的最小检查\n---\n\n先跑测试，再检查变更。\n")
	name, description, content := parseSkillFile(body, "ignored")
	if name != "发布检查" || description != "发布前的最小检查" {
		t.Fatalf("frontmatter not parsed: %q %q", name, description)
	}
	if content != "先跑测试，再检查变更。" {
		t.Fatalf("content = %q", content)
	}

	name, _, content = parseSkillFile([]byte("没有 frontmatter 的内容"), "dir-name")
	if name != "dir-name" {
		t.Fatalf("fallback name = %q", name)
	}
	if content != "没有 frontmatter 的内容" {
		t.Fatalf("content = %q", content)
	}
}

func TestImportRejectsInvalidInput(t *testing.T) {
	service := New(nil)
	cases := []struct {
		name string
		in   ImportRequest
		key  string
	}{
		{"unknown source", ImportRequest{Source: "web", URL: "https://github.com/a/b"}, "source"},
		{"unknown conflict", ImportRequest{Source: SourceRepo, URL: "https://github.com/a/b", OnConflict: "merge"}, "on_conflict"},
		{"missing runtime machine", ImportRequest{Source: SourceRuntime, Path: "/x"}, "machine_id"},
		{"missing runtime path", ImportRequest{Source: SourceRuntime, MachineID: "01a1aee3-141c-70ba-957d-68cd8cfe61b4"}, "path"},
	}
	for _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			_, err := service.Import(context.Background(), "w", "u", item.in, RequestMeta{})
			if err == nil {
				t.Fatal("invalid import must be rejected")
			}
			var apiErr v1.APIError
			if !errors.As(err, &apiErr) || apiErr.Code != v1.ErrInvalidArgument {
				t.Fatalf("code = %v, want invalid_argument", err)
			}
			if got, _ := apiErr.Details["field"].(string); got != item.key {
				t.Fatalf("field = %q, want %q", got, item.key)
			}
		})
	}
}

func TestImportFetchesAndValidatesContent(t *testing.T) {
	service := New(nil)
	service.SetFetcher(func(_ context.Context, url string) ([]byte, error) {
		if !strings.HasSuffix(url, "/SKILL.md") {
			t.Fatalf("unexpected fetch url: %s", url)
		}
		return []byte("---\nname: fetched\n---\n正文"), nil
	})
	// Without a database, import should resolve the source first and fail at persistence; this only checks the source stage succeeds.
	content, err := service.importFromRepo(context.Background(), "https://github.com/acme/skills/tree/main/x")
	if err != nil {
		t.Fatalf("importFromRepo: %v", err)
	}
	if content.write.Name != "fetched" || content.write.Content != "正文" {
		t.Fatalf("content = %#v", content.write)
	}
}

func TestDefaultFetchBlocksUnsafeFirstHopAndPrivateIPs(t *testing.T) {
	disallowed := []string{
		"http://169.254.169.254/latest/meta-data/",
		"https://127.0.0.1/skill.md",
		"https://internal.corp/SKILL.md",
		"https://raw.githubusercontent.com:8443/acme/skills/main/SKILL.md",
		"https://user@raw.githubusercontent.com/acme/skills/main/SKILL.md",
	}
	for _, raw := range disallowed {
		if _, err := defaultFetch(context.Background(), raw); err == nil {
			t.Fatalf("expected defaultFetch to reject %q", raw)
		}
	}

	blockedIPs := []string{
		"127.0.0.1",
		"10.0.0.5",
		"172.16.0.1",
		"192.168.1.10",
		"169.254.169.254",
		"100.64.0.1",
		"::1",
		"fe80::1",
		"fd00::1",
	}
	for _, ip := range blockedIPs {
		addr := netip.MustParseAddr(ip)
		if !isBlockedIP(addr) {
			t.Fatalf("expected %s to be blocked", ip)
		}
	}
	if isBlockedIP(netip.MustParseAddr("185.199.108.133")) {
		t.Fatal("public GitHub IP should not be blocked")
	}
}
