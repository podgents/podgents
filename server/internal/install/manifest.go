package install

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Manifest is a fixed-version artifact manifest: per-artifact versions, minimum Daemon
// version, and checksum info for each installable target.
type Manifest struct {
	Version             string           `json:"version"`
	ControlplaneVersion string           `json:"controlplane_version,omitempty"`
	WebVersion          string           `json:"web_version,omitempty"`
	DesktopVersion      string           `json:"desktop_version,omitempty"`
	MinDaemonVersion    string           `json:"min_daemon_version,omitempty"`
	Targets             []ManifestTarget `json:"targets"`
}

// ManifestTarget is the checksum info for a single os/arch artifact.
type ManifestTarget struct {
	OS     string `json:"os"`
	Arch   string `json:"arch"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// Target returns the target matching os/arch.
func (m Manifest) Target(osName, arch string) (ManifestTarget, bool) {
	for _, target := range m.Targets {
		if target.OS == osName && target.Arch == arch {
			return target, true
		}
	}
	return ManifestTarget{}, false
}

// Validate checks the manifest structure against the server-pinned install allowlist.
func (m Manifest) Validate(allowlist []string) error {
	if strings.TrimSpace(m.Version) == "" {
		return fmt.Errorf("artifact manifest: missing version")
	}
	versionFields := [5]struct{ name, version string }{
		{"version", m.Version},
		{"controlplane_version", m.ControlplaneVersion},
		{"web_version", m.WebVersion},
		{"desktop_version", m.DesktopVersion},
		{"min_daemon_version", m.MinDaemonVersion},
	}
	for _, field := range versionFields {
		if field.version != "" && !validVersion(field.version) {
			return fmt.Errorf("artifact manifest: invalid %s %q", field.name, field.version)
		}
	}
	if len(m.Targets) == 0 {
		return fmt.Errorf("artifact manifest: no targets")
	}
	allowed := make(map[string]struct{}, len(allowlist))
	for _, target := range allowlist {
		allowed[target] = struct{}{}
	}
	seen := make(map[string]struct{}, len(m.Targets))
	for _, target := range m.Targets {
		key := target.OS + "/" + target.Arch
		if _, ok := allowed[key]; !ok {
			return fmt.Errorf("artifact manifest: target %s is not in the install allowlist", key)
		}
		if _, dup := seen[key]; dup {
			return fmt.Errorf("artifact manifest: duplicate target %s", key)
		}
		seen[key] = struct{}{}
		if target.Size <= 0 {
			return fmt.Errorf("artifact manifest: target %s has invalid size", key)
		}
		if !isValidSHA256(target.SHA256) {
			return fmt.Errorf("artifact manifest: target %s has invalid sha256", key)
		}
	}
	return nil
}

// isValidSHA256 reports whether s is a 64-character hexadecimal SHA-256 digest.
func isValidSHA256(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

// validVersion accepts x.y.z with an optional fourth numeric segment (server artifacts) or an
// optional semver prerelease (the desktop app).
func validVersion(version string) bool {
	if version == "" || len(version) > 64 {
		return false
	}
	segments := strings.SplitN(version, "-", 2)
	if len(segments) > 1 && !validPrerelease(segments[1]) {
		return false
	}
	parts := strings.Split(segments[0], ".")
	if len(parts) != 3 && len(parts) != 4 {
		return false
	}
	for _, part := range parts {
		if part == "" || len(part) > 9 {
			return false
		}
		for _, r := range part {
			if r < '0' || r > '9' {
				return false
			}
		}
	}
	return true
}

func validPrerelease(value string) bool {
	if value == "" || len(value) > 32 {
		return false
	}
	for _, r := range value {
		switch {
		case r >= '0' && r <= '9', r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r == '.', r == '-':
		default:
			return false
		}
	}
	return true
}

// ParseManifest decodes the manifest JSON without allowlist validation.
func ParseManifest(data []byte) (Manifest, error) {
	var manifest Manifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		return Manifest{}, fmt.Errorf("artifact manifest: decode: %w", err)
	}
	return manifest, nil
}

// ArtifactName is the release package name for a single target. Must match the
// artifact names produced by scripts/release.sh.
func ArtifactName(version, osName, arch string) string {
	return fmt.Sprintf("podgents-agent-%s-%s-%s.tar.gz", version, osName, arch)
}

// TargetKey joins the os/arch key.
func TargetKey(osName, arch string) string { return osName + "/" + arch }
