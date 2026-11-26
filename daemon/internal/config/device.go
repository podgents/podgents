package config

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

// deviceIDPrefix namespaces the hash, so a hardware value hashed for another purpose cannot
// produce the same identifier.
const deviceIDPrefix = "podgents-device:"

// runCommand is a seam for tests; reading the platform identity normally shells out.
var runCommand = exec.Command

// DeviceID returns the identity of the physical computer this Daemon runs on.
//
// It is read from the platform hardware identity rather than from the Daemon data directory, so a
// reinstall, a new data directory, or a switch between the Daemon installed by the user and the one
// shipped with the desktop app keeps the same identity. The control plane uses it to keep one
// machine record per computer instead of one per Daemon install.
//
// Only a hash of the hardware value leaves this process: the control plane needs to tell computers
// apart, not to learn their serial numbers. An empty result means the platform exposes no hardware
// identity, and the machine then keeps using its Daemon-generated host id.
func DeviceID() string {
	serial := hardwareSerial()
	if serial == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(deviceIDPrefix + serial))
	return hex.EncodeToString(sum[:])
}

// hardwareSerial reads the platform-specific hardware identifier, normalized to lower case.
func hardwareSerial() string {
	switch runtime.GOOS {
	case "darwin":
		return darwinSerial()
	case "linux":
		// product_uuid is set per machine or per VM instance. A few hosts hardcode a placeholder
		// instead, and machine-id is cloned with an image, so neither may identify two computers as
		// one: a placeholder is ignored, and machine-id only counts outside containers, where it is
		// shared with the host.
		if uuid := readIdentityFile("/sys/class/dmi/id/product_uuid"); !placeholderIdentity(uuid) {
			return uuid
		}
		if containerized() {
			return ""
		}
		return firstIdentity(
			readIdentityFile("/etc/machine-id"),
			readIdentityFile("/var/lib/dbus/machine-id"),
		)
	case "windows":
		return windowsSerial()
	}
	return ""
}

func firstIdentity(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func readIdentityFile(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return normalizeIdentity(string(data))
}

func darwinSerial() string {
	out, err := runCommand("ioreg", "-rd1", "-c", "IOPlatformExpertDevice").Output()
	if err != nil {
		return ""
	}
	return parseIOPlatformUUID(string(out))
}

// parseIOPlatformUUID extracts the value of the IOPlatformUUID field from ioreg output.
func parseIOPlatformUUID(output string) string {
	for _, line := range strings.Split(output, "\n") {
		key, value, found := strings.Cut(line, "=")
		if !found || !strings.Contains(key, "IOPlatformUUID") {
			continue
		}
		return normalizeIdentity(value)
	}
	return ""
}

func windowsSerial() string {
	out, err := runCommand("reg", "query", `HKLM\SOFTWARE\Microsoft\Cryptography`, "/v", "MachineGuid").Output()
	if err != nil {
		return ""
	}
	return parseMachineGuid(string(out))
}

// parseMachineGuid extracts the identifier from `reg query ... /v MachineGuid` output, where the
// record line reads `    MachineGuid    REG_SZ    <identifier>` and earlier lines hold the key path.
func parseMachineGuid(output string) string {
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 || !strings.EqualFold(fields[0], "MachineGuid") {
			continue
		}
		return normalizeIdentity(fields[len(fields)-1])
	}
	return ""
}

// placeholderIdentities are values firmware or images ship for every instance instead of per machine.
var placeholderIdentities = map[string]bool{
	"":                                     true,
	"00000000-0000-0000-0000-000000000000": true,
	"03000200-0400-0500-0006-000700080009": true,
	"ffffffff-ffff-ffff-ffff-ffffffffffff": true,
}

func placeholderIdentity(value string) bool {
	return placeholderIdentities[value]
}

// containerRuntimeMarkers name the runtimes that leave a trace in the cgroup or mount tables.
var containerRuntimeMarkers = []string{"docker", "kubepods", "containerd", "podman", "lxc", "gvisor"}

// containerized reports whether this Daemon runs inside a container, where the machine identity of
// the host does not describe a separate computer.
//
// cgroup v2 collapses the process view to `0::/`, so a runtime running there is only visible in the
// mount table; an overlay root filesystem is also treated as a container, since falling back to
// host identity is safer than reporting the identity the image was built with. Only the root mount
// counts: an overlay mounted somewhere on a real host says nothing about where this process runs.
func containerized() bool {
	for _, marker := range []string{"/.dockerenv", "/run/.containerenv"} {
		if _, err := os.Stat(marker); err == nil {
			return true
		}
	}
	if hasContainerMarker(readFileString("/proc/1/cgroup")) {
		return true
	}
	mounts := readFileString("/proc/self/mountinfo")
	return overlayRoot(mounts) || hasContainerMarker(mounts)
}

// overlayRoot reports whether the root filesystem of this process is an overlay, which containers
// use as their writable layer.
//
// A mountinfo line reads `<id> <parent> <major:minor> <root> <mount point> <options> [optional...] -
// <fstype> <source> <super options>`, so the filesystem type only follows the `-` separator.
func overlayRoot(mountinfo string) bool {
	for _, line := range strings.Split(mountinfo, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 7 || fields[4] != "/" {
			continue
		}
		for index, field := range fields {
			if field != "-" || index+1 >= len(fields) {
				continue
			}
			return fields[index+1] == "overlay"
		}
	}
	return false
}

func hasContainerMarker(data string) bool {
	for _, marker := range containerRuntimeMarkers {
		if strings.Contains(data, marker) {
			return true
		}
	}
	return false
}

func readFileString(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(data)
}

func normalizeIdentity(value string) string {
	trimmed := strings.Trim(strings.TrimSpace(value), "\"")
	if trimmed == "" {
		return ""
	}
	return strings.ToLower(trimmed)
}
