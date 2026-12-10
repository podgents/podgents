package v1

import (
	"encoding/json"
	"testing"
)

func TestParseAndCompareVirtualDesktopImage(t *testing.T) {
	ref := ParseVirtualDesktopImage("ghcr.io/podgents/podgents-vdesktop:0.1.0")
	if ref.Repository != "ghcr.io/podgents/podgents-vdesktop" || ref.Tag != "0.1.0" || ref.Digest != "" {
		t.Fatalf("unexpected parsed GHCR ref: %+v", ref)
	}

	portRef := ParseVirtualDesktopImage("localhost:5000/team/vdesktop:1.2.3")
	if portRef.Repository != "localhost:5000/team/vdesktop" || portRef.Tag != "1.2.3" {
		t.Fatalf("unexpected parsed registry-with-port ref: %+v", portRef)
	}

	digestRef := ParseVirtualDesktopImage("ghcr.io/podgents/podgents-vdesktop@sha256:abcdef123456")
	if digestRef.Repository != "ghcr.io/podgents/podgents-vdesktop" || digestRef.Tag != "" || digestRef.Digest != "sha256:abcdef123456" {
		t.Fatalf("unexpected parsed digest ref: %+v", digestRef)
	}

	cases := []struct {
		left, right string
		want        int
		ok          bool
	}{
		{"0.1.0", "0.2.0", -1, true},
		{"0.2.0", "0.1.0", 1, true},
		{"0.1.0", "0.1.0.0", 0, true},
		{"0.2.0-rc1", "0.2.0", -1, true},
		{"latest", "0.2.0", 0, false},
	}
	for _, tc := range cases {
		got, ok := CompareVirtualDesktopTags(tc.left, tc.right)
		if ok != tc.ok || got != tc.want {
			t.Fatalf("CompareVirtualDesktopTags(%q, %q) = (%d, %v), want (%d, %v)", tc.left, tc.right, got, ok, tc.want, tc.ok)
		}
	}
}

func TestBuildVirtualDesktopMeta(t *testing.T) {
	def := BuildVirtualDesktopMeta("", "", nil)
	if def.Repository != DefaultVirtualDesktopImageRepository || def.RecommendedTag != DefaultVirtualDesktopImageTag || def.RecommendedImage != DefaultVirtualDesktopImage {
		t.Fatalf("unexpected default meta: %+v", def)
	}
	if len(def.AvailableTags) != 1 || def.AvailableTags[0] != DefaultVirtualDesktopImageTag {
		t.Fatalf("unexpected default tags: %+v", def.AvailableTags)
	}

	custom := BuildVirtualDesktopMeta("registry.example.com/podgents-vdesktop/", "0.2.0", []string{"0.2.0", "0.1.5", "bad tag", "0.1.0"})
	if custom.Repository != "registry.example.com/podgents-vdesktop" || custom.RecommendedImage != "registry.example.com/podgents-vdesktop:0.2.0" {
		t.Fatalf("unexpected custom meta: %+v", custom)
	}
	wantTags := []string{"0.2.0", "0.1.5", "0.1.0"}
	if len(custom.AvailableTags) != len(wantTags) {
		t.Fatalf("AvailableTags = %v, want %v", custom.AvailableTags, wantTags)
	}
	for i := range wantTags {
		if custom.AvailableTags[i] != wantTags[i] {
			t.Fatalf("AvailableTags[%d] = %q, want %q", i, custom.AvailableTags[i], wantTags[i])
		}
	}
}

func TestVirtualDesktopPoolConfigActiveInstanceIDsJSON(t *testing.T) {
	// Empty non-nil ActiveInstanceIDs must serialize as [] so daemons reconcile all orphaned instances.
	empty := VirtualDesktopPoolConfig{
		VirtualDesktopPoolSettings: DefaultVirtualDesktopPoolSettings(),
		Revision:                   2,
		ActiveInstanceIDs:          []string{},
	}
	raw, err := json.Marshal(empty)
	if err != nil {
		t.Fatalf("marshal empty ActiveInstanceIDs: %v", err)
	}
	var decoded VirtualDesktopPoolConfig
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal empty ActiveInstanceIDs: %v", err)
	}
	if decoded.ActiveInstanceIDs == nil || len(decoded.ActiveInstanceIDs) != 0 {
		t.Fatalf("expected non-nil empty ActiveInstanceIDs after round-trip, got %#v (raw=%s)", decoded.ActiveInstanceIDs, string(raw))
	}

	// Nil ActiveInstanceIDs remains nil after round-trip so callers without reconciliation context skip cleanup.
	unset := VirtualDesktopPoolConfig{
		VirtualDesktopPoolSettings: DefaultVirtualDesktopPoolSettings(),
		Revision:                   1,
	}
	rawNil, err := json.Marshal(unset)
	if err != nil {
		t.Fatalf("marshal nil ActiveInstanceIDs: %v", err)
	}
	var decodedNil VirtualDesktopPoolConfig
	if err := json.Unmarshal(rawNil, &decodedNil); err != nil {
		t.Fatalf("unmarshal nil ActiveInstanceIDs: %v", err)
	}
	if decodedNil.ActiveInstanceIDs != nil {
		t.Fatalf("expected nil ActiveInstanceIDs after round-trip, got %#v", decodedNil.ActiveInstanceIDs)
	}
}
