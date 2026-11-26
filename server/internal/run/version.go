package run

import (
	"strconv"
	"strings"
)

// BelowMinDaemonVersion reports whether the daemon version is below the minimum declared by the control plane.
//
// Same rules as the machine module (same threshold, same comparison): only dotted numeric versions are comparable;
// local builds (commit hash, dev) skip the gate and are shown as not comparable rather than blocking work.
func BelowMinDaemonVersion(version, minimum string) bool {
	minimum = strings.TrimSpace(minimum)
	if minimum == "" {
		return false
	}
	comparison, ok := compareVersion(version, minimum)
	if !ok {
		return false
	}
	return comparison < 0
}

// compareVersion compares dotted versions; missing trailing segments count as 0, so 0.1.2 and 0.1.2.0 are equal.
func compareVersion(a, b string) (int, bool) {
	left, okLeft := parseVersionParts(a)
	right, okRight := parseVersionParts(b)
	if !okLeft || !okRight {
		return 0, false
	}
	length := len(left)
	if len(right) > length {
		length = len(right)
	}
	for i := 0; i < length; i++ {
		var aValue, bValue int
		if i < len(left) {
			aValue = left[i]
		}
		if i < len(right) {
			bValue = right[i]
		}
		if aValue != bValue {
			if aValue < bValue {
				return -1, true
			}
			return 1, true
		}
	}
	return 0, true
}

// parseVersionParts accepts x.y.z with an optional fourth numeric segment.
func parseVersionParts(raw string) ([]int, bool) {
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
