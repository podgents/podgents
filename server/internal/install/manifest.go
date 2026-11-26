package install

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
)

// Manifest is a fixed-version artifact manifest: per-artifact versions, minimum Daemon
// version, and checksum info for each installable target.
//
// Version is always the Daemon artifact version, because install and update both download a
// `podgents-agent-<version>-*` archive. The remaining versions describe what the instance ships
// next to that Daemon and let the control plane detect a partially copied release directory.
//
// It is the single source of truth for "server-pinned version + allowlist": the
// platforms used to generate onboarding instructions, the target checksums served by
// the download endpoint, and the uname mapping in install scripts must all derive from
// this one config; any mismatch is an implementation defect.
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

// Validate checks the manifest structure. allowlist is the server-pinned set of
// installable targets: any target outside the allowlist makes the manifest invalid,
// so scripts and pages never expose an unvetted download surface.
func (m Manifest) Validate(allowlist []string) error {
	if strings.TrimSpace(m.Version) == "" {
		return fmt.Errorf("artifact manifest: missing version")
	}
	for name, version := range map[string]string{
		"version": m.Version, "controlplane_version": m.ControlplaneVersion,
		"web_version": m.WebVersion, "desktop_version": m.DesktopVersion,
		"min_daemon_version": m.MinDaemonVersion,
	} {
		if version == "" {
			continue
		}
		if !validVersion(version) {
			return fmt.Errorf("artifact manifest: invalid %s %q", name, version)
		}
	}
	if len(m.Targets) == 0 {
		return fmt.Errorf("artifact manifest: no targets")
	}
	allowed := make(map[string]bool, len(allowlist))
	for _, target := range allowlist {
		allowed[target] = true
	}
	seen := make(map[string]bool, len(m.Targets))
	for _, target := range m.Targets {
		key := target.OS + "/" + target.Arch
		if !allowed[key] {
			return fmt.Errorf("artifact manifest: target %s is not in the install allowlist", key)
		}
		if seen[key] {
			return fmt.Errorf("artifact manifest: duplicate target %s", key)
		}
		seen[key] = true
		if target.Size <= 0 {
			return fmt.Errorf("artifact manifest: target %s has invalid size", key)
		}
		if len(target.SHA256) != 64 {
			return fmt.Errorf("artifact manifest: target %s has invalid sha256", key)
		}
		if _, err := hex.DecodeString(target.SHA256); err != nil {
			return fmt.Errorf("artifact manifest: target %s has invalid sha256: %w", key, err)
		}
	}
	return nil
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

// ParseManifest decodes and structurally validates the manifest (no allowlist check).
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
