// Package selfupdate implements version convergence for the daemon binary itself:
// download, verify, write to disk, activate and roll back.
//
// Boundaries:
//   - Only accept artifact references from the control plane (version + sha256 + control-plane download URL), never arbitrary URLs;
//   - Artifacts are written to data_dir/bin/versions/<version>-<sha12> without overwriting the binary in the install directory;
//   - Activation writes the persistent selector state.json and exits; the service manager then starts the launcher into the new version;
//   - After 3 consecutive failed readiness checks, roll back to the previous version and add the failing hash to blocked so it is not retried automatically;
//   - Never kill in-flight work: before activation, stop claiming work and wait for in-flight work to finish (see draingate).
package selfupdate

import (
	"strconv"
	"strings"
)

// CapabilityUpdateV1 declares to the control plane that this host supports managed updates.
// Older daemons lack it, so the control plane does not push updates and shows "one-time migration required" instead.
const CapabilityUpdateV1 = "update-v1"

// Update phases. They map one-to-one to the control plane's machine.UpdateState enum.
const (
	PhaseIdle       = "idle"
	PhasePending    = "pending"
	PhaseDownload   = "downloading"
	PhaseVerifying  = "verifying"
	PhaseActivating = "activating"
	PhaseFailed     = "failed"
	PhaseRolledBack = "rolled_back"
	// PhaseAwaiting means waiting for an explicit admin push under the notify policy.
	PhaseAwaiting = "awaiting_approval"
	// PhaseDeferred means deferred because the host is busy or outside the maintenance window; not a failure.
	PhaseDeferred = "deferred"
	// PhaseBlocked means the local policy (off) rejects automatic updates.
	PhaseBlocked = "blocked"
)

// Stable error codes. The control plane accepts only these values; the UI localizes by code and never parses free text.
const (
	CodeDownloadFailed      = "update_download_failed"
	CodeChecksumMismatch    = "update_checksum_mismatch"
	CodeUnpackFailed        = "update_unpack_failed"
	CodeProbeMismatch       = "update_probe_mismatch"
	CodeDiskFull            = "update_disk_full"
	CodePermissionDenied    = "update_permission_denied"
	CodeActivateFailed      = "update_activate_failed"
	CodeReadinessFailed     = "update_readiness_failed"
	CodeArtifactQuarantine  = "update_artifact_quarantined"
	CodeUnsupportedScope    = "update_unsupported_scope"
	CodeArtifactUnavailable = "update_artifact_unavailable"
	// CodeTargetMismatch means the expected version differs from the version the artifact reports:
	// this is a control-plane reference error, not a corrupt artifact, so the hash is not quarantined.
	CodeTargetMismatch = "update_target_mismatch"
	// CodeDeferredTimeout means busy-state deferral exceeded the local limit: stop retrying automatically and wait for a new push.
	CodeDeferredTimeout = "update_deferred_timeout"
)

// ParseVersion parses dotted numeric versions, x.y.z with an optional fourth revision segment. ok=false when
// unparsable: local builds take no part in "who is newer" decisions and must not claim to be up to date.
func ParseVersion(raw string) ([]int, bool) {
	trimmed := strings.TrimPrefix(strings.TrimSpace(raw), "v")
	parts := strings.Split(trimmed, ".")
	if len(parts) < 2 || len(parts) > 4 {
		return nil, false
	}
	out := make([]int, len(parts))
	for index, part := range parts {
		if part == "" || len(part) > 9 {
			return nil, false
		}
		value, err := strconv.Atoi(part)
		if err != nil || value < 0 {
			return nil, false
		}
		out[index] = value
	}
	return out, true
}

// CompareVersion compares two versions; ok=false if either is unparsable.
// Missing trailing segments count as 0, so 0.1.2 and 0.1.2.0 are the same release.
func CompareVersion(a, b string) (int, bool) {
	left, okLeft := ParseVersion(a)
	right, okRight := ParseVersion(b)
	if !okLeft || !okRight {
		return 0, false
	}
	length := len(left)
	if len(right) > length {
		length = len(right)
	}
	for i := 0; i < length; i++ {
		var leftValue, rightValue int
		if i < len(left) {
			leftValue = left[i]
		}
		if i < len(right) {
			rightValue = right[i]
		}
		if leftValue != rightValue {
			if leftValue < rightValue {
				return -1, true
			}
			return 1, true
		}
	}
	return 0, true
}

// NormalizeVersionName reduces a version string to a form usable as a directory name (safe characters only).
func NormalizeVersionName(version string) string {
	trimmed := strings.TrimSpace(version)
	if trimmed == "" {
		return "unknown"
	}
	var builder strings.Builder
	for _, char := range trimmed {
		switch {
		case char >= '0' && char <= '9', char >= 'a' && char <= 'z', char >= 'A' && char <= 'Z':
			builder.WriteRune(char)
		case char == '.', char == '-', char == '_':
			builder.WriteRune(char)
		default:
			builder.WriteRune('_')
		}
	}
	name := builder.String()
	if len(name) > 40 {
		name = name[:40]
	}
	return name
}
