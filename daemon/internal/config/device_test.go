package config

import "testing"

// TestParseIOPlatformUUID reads the identity from real ioreg output. The value is hashed before it
// leaves the process, so only the parsed field must be exact.
func TestParseIOPlatformUUID(t *testing.T) {
	output := `+-o J314sAP  <class IOPlatformExpertDevice, id 0x100000100, registered, matched, active, busy 0 (0 ms), retain 11>
    {
      "IOPlatformSerialNumber" = "C02ABCDEFGHI"
      "IOPlatformUUID" = "7A3C0F7E-1234-4B5A-9C6D-1E2F3A4B5C6D"
      "model" = "MacBookAir10,1"
    }
`
	if got := parseIOPlatformUUID(output); got != "7a3c0f7e-1234-4b5a-9c6d-1e2f3a4b5c6d" {
		t.Fatalf("uuid = %q, want the normalized IOPlatformUUID", got)
	}
	if got := parseIOPlatformUUID("no identity here"); got != "" {
		t.Fatalf("missing field = %q, want empty", got)
	}
}

// TestParseMachineGuid reads the identifier from the record line of `reg query` output, where the
// value type sits between the name and the identifier.
func TestParseMachineGuid(t *testing.T) {
	output := "\r\nHKEY_LOCAL_MACHINE\\SOFTWARE\\Microsoft\\Cryptography\r\n" +
		"    MachineGuid    REG_SZ    3f2504e0-4f89-11d3-9a0c-0305e82c3301\r\n\r\n"
	if got := parseMachineGuid(output); got != "3f2504e0-4f89-11d3-9a0c-0305e82c3301" {
		t.Fatalf("guid = %q, want the identifier", got)
	}
	if got := parseMachineGuid("reg: unable to find the specified registry key"); got != "" {
		t.Fatalf("missing record = %q, want empty", got)
	}
}

// TestPlaceholderIdentitiesAreIgnored keeps computers that share a firmware default from sharing
// one machine record.
func TestPlaceholderIdentitiesAreIgnored(t *testing.T) {
	for _, value := range []string{
		"",
		"00000000-0000-0000-0000-000000000000",
		"03000200-0400-0500-0006-000700080009",
		"ffffffff-ffff-ffff-ffff-ffffffffffff",
	} {
		if !placeholderIdentity(value) {
			t.Fatalf("%q must be treated as a hardware placeholder", value)
		}
	}
	if placeholderIdentity("7a3c0f7e-1234-4b5a-9c6d-1e2f3a4b5c6d") {
		t.Fatal("a real hardware identity must be used")
	}
}

// TestHasContainerMarker recognizes the runtime names that cgroup v2 leaves in the mount table.
func TestHasContainerMarker(t *testing.T) {
	if !hasContainerMarker("0::/kubepods/burstable/pod1234/abc") {
		t.Fatal("a kubelet pod cgroup must be detected")
	}
	if !hasContainerMarker("/var/lib/containerd/io.containerd.runtime.v2.task/...") {
		t.Fatal("a containerd mount must be detected")
	}
	if hasContainerMarker("12 34 0:8 / / rw,relatime - ext4 /dev/sda1 rw") {
		t.Fatal("a plain host mount must not be detected")
	}
}

// TestOverlayRoot only counts an overlay root, not an overlay mounted somewhere on a real host.
func TestOverlayRoot(t *testing.T) {
	container := `1284 1261 0:96 / / rw,relatime - overlay overlay rw,lowerdir=/var/lib/docker/overlay2/l/abc,upperdir=/var/lib/docker/overlay2/def/diff`
	if !overlayRoot(container) {
		t.Fatal("an overlay root filesystem must be detected as a container")
	}
	host := `26 1 1:3 / / rw,relatime shared:1 - ext4 /dev/sda1 rw
147 26 0:52 / /var/lib/docker/overlay2/abc/merged rw,relatime - overlay overlay rw,lowerdir=/a,upperdir=/b`
	if overlayRoot(host) {
		t.Fatal("an overlay mount outside the root must not mark the host as a container")
	}
	if overlayRoot("") {
		t.Fatal("an unreadable mount table must not mark the host as a container")
	}
}

// TestNormalizeIdentity trims the quoting and line endings each platform writes around its value.
func TestNormalizeIdentity(t *testing.T) {
	for input, want := range map[string]string{
		"  \"ABC-123\"\n": "abc-123",
		"def\n":           "def",
		"":                "",
		"   ":             "",
	} {
		if got := normalizeIdentity(input); got != want {
			t.Fatalf("normalizeIdentity(%q) = %q, want %q", input, got, want)
		}
	}
}

// TestDeviceIDIsAnOpaqueHash keeps raw hardware identifiers out of the control plane.
func TestDeviceIDIsAnOpaqueHash(t *testing.T) {
	first := DeviceID()
	second := DeviceID()
	if first != second {
		t.Fatal("device id must be stable for the same computer")
	}
	if first != "" && len(first) != 64 {
		t.Fatalf("device id length = %d, want a sha256 hex digest", len(first))
	}
}
