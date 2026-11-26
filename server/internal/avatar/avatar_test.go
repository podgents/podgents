package avatar

import (
	"errors"
	"os"
	"regexp"
	"strings"
	"testing"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

func TestParseAvatarValues(t *testing.T) {
	cases := []struct {
		name  string
		kind  Kind
		raw   string
		want  string
		fails string
	}{
		{name: "empty means unset", kind: KindAgent, raw: "", want: ""},
		{name: "agent preset", kind: KindAgent, raw: "set:agent:agent-03-glasses-sky", want: "set:agent:agent-03-glasses-sky"},
		{name: "group preset", kind: KindGroup, raw: "set:group:group-32-lead-pine", want: "set:group:group-32-lead-pine"},
		{name: "emoji", kind: KindProject, raw: "emoji:🌱", want: "emoji:🌱"},
		{name: "compound emoji", kind: KindApp, raw: "emoji:👨‍👩‍👧‍👦", want: "emoji:👨‍👩‍👧‍👦"},
		{name: "whitespace trimmed", kind: KindAgent, raw: "  emoji:🚀  ", want: "emoji:🚀"},
		{name: "upload uuid normalized", kind: KindApp, raw: "upload:2F1D7C4E-1111-2222-3333-444455556666",
			want: "upload:2f1d7c4e-1111-2222-3333-444455556666"},
		{name: "shared preset across objects", kind: KindAgent, raw: "set:group:group-01-duo-terra",
			want: "set:group:group-01-duo-terra"},
		{name: "retired app preset", kind: KindApp, raw: "set:app:app-09-auth", fails: "unknown_preset"},
		{name: "unknown preset", kind: KindAgent, raw: "set:agent:agent-99-nope", fails: "unknown_preset"},
		{name: "icon", kind: KindProject, raw: "icon:rocket", want: "icon:rocket"},
		{name: "unknown icon", kind: KindAgent, raw: "icon:not-an-icon", fails: "unknown_icon"},
		{name: "preset path escape", kind: KindAgent, raw: "set:agent:../../etc/passwd", fails: "unknown_preset"},
		{name: "missing scheme", kind: KindAgent, raw: "agent-01-ball-terra", fails: "invalid_format"},
		{name: "unknown scheme", kind: KindAgent, raw: "svg:agent-01-ball-terra", fails: "invalid_format"},
		{name: "empty value after scheme", kind: KindAgent, raw: "emoji:", fails: "invalid_format"},
		{name: "ascii text emoji", kind: KindAgent, raw: "emoji:hello", fails: "invalid_emoji"},
		{name: "emoji with space", kind: KindAgent, raw: "emoji:🌱 🌱", fails: "invalid_emoji"},
		{name: "emoji too long", kind: KindAgent, raw: "emoji:" + strings.Repeat("🌱", 9), fails: "invalid_emoji"},
		{name: "bad file id", kind: KindAgent, raw: "upload:not-a-uuid", fails: "invalid_file_id"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			got, err := Parse(test.kind, test.raw)
			if test.fails != "" {
				if err == nil {
					t.Fatalf("Parse(%q) = %q, want error %s", test.raw, got.String(), test.fails)
				}
				if reason := errorReason(err); reason != test.fails {
					t.Fatalf("Parse(%q) reason = %q, want %q", test.raw, reason, test.fails)
				}
				return
			}
			if err != nil {
				t.Fatalf("Parse(%q): unexpected error %v", test.raw, err)
			}
			if got.String() != test.want {
				t.Fatalf("Parse(%q) = %q, want %q", test.raw, got.String(), test.want)
			}
		})
	}
}

// TestParseAccount checks that account avatars accept presets, icons and emoji but no uploads:
// an account avatar is shown in every workspace, a file belongs to one.
func TestParseAccount(t *testing.T) {
	cases := []struct {
		name  string
		raw   string
		want  string
		fails string
	}{
		{name: "unset", raw: "", want: ""},
		{name: "agent preset", raw: "set:agent:agent-03-glasses-sky", want: "set:agent:agent-03-glasses-sky"},
		{name: "group preset", raw: "set:group:group-01-duo-terra", want: "set:group:group-01-duo-terra"},
		{name: "icon", raw: "icon:rocket", want: "icon:rocket"},
		{name: "emoji", raw: "emoji:🌱", want: "emoji:🌱"},
		{name: "unknown preset", raw: "set:agent:agent-99-nope", fails: "unknown_preset"},
		{name: "unknown icon", raw: "icon:not-an-icon", fails: "unknown_icon"},
		{name: "text emoji", raw: "emoji:hello", fails: "invalid_emoji"},
		{name: "upload", raw: "upload:2f1d7c4e-1111-2222-3333-444455556666", fails: "upload_not_supported"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			got, err := ParseAccount(test.raw)
			if test.fails != "" {
				if err == nil {
					t.Fatalf("ParseAccount(%q) = %q, want error %s", test.raw, got.String(), test.fails)
				}
				if reason := errorReason(err); reason != test.fails {
					t.Fatalf("ParseAccount(%q) reason = %q, want %q", test.raw, reason, test.fails)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseAccount(%q): unexpected error %v", test.raw, err)
			}
			if got.String() != test.want {
				t.Fatalf("ParseAccount(%q) = %q, want %q", test.raw, got.String(), test.want)
			}
		})
	}
}

// TestPresetCatalogMatchesWebAssets checks that the server preset catalog matches
// the assets shipped with the web build, so the frontend and server accept the same presets.
func TestPresetCatalogMatchesWebAssets(t *testing.T) {
	if len(presetNames) != 3 {
		t.Fatalf("preset catalog has %d families, want 3", len(presetNames))
	}
	for _, family := range []Kind{KindAgent, KindGroup, KindProject} {
		if len(presetNames[family]) != 32 {
			t.Fatalf("family %s has %d presets, want 32", family, len(presetNames[family]))
		}
		for name := range presetNames[family] {
			if !strings.HasPrefix(name, string(family)+"-") {
				t.Fatalf("preset %q does not belong to family %s", name, family)
			}
		}
	}
	if _, retired := presetNames[KindApp]; retired {
		t.Fatal("app preset family must be retired")
	}
}

// TestIconCatalogMatchesWebList checks that the avatar icon list matches the web list,
// so the frontend and server accept the same icons.
func TestIconCatalogMatchesWebList(t *testing.T) {
	source, err := os.ReadFile("../../../web/src/lib/avatarIcons.ts")
	if err != nil {
		t.Fatalf("read web icon catalog: %v", err)
	}
	webIcons := map[string]struct{}{}
	for _, match := range iconEntryPattern.FindAllStringSubmatch(string(source), -1) {
		webIcons[match[1]] = struct{}{}
	}
	if len(webIcons) == 0 {
		t.Fatal("no icons found in web/src/lib/avatarIcons.ts")
	}
	if len(webIcons) != len(iconNames) {
		t.Fatalf("web has %d icons, server has %d", len(webIcons), len(iconNames))
	}
	for name := range webIcons {
		if _, exists := iconNames[name]; !exists {
			t.Fatalf("icon %q is selectable in web but unknown to the server", name)
		}
	}
}

// iconEntryPattern matches the name field in the web icon catalog.
var iconEntryPattern = regexp.MustCompile(`\{ name: "([a-z0-9-]+)"`)

func errorReason(err error) string {
	var apiErr v1.APIError
	if errors.As(err, &apiErr) {
		reason, _ := apiErr.Details["reason"].(string)
		return reason
	}
	return ""
}

