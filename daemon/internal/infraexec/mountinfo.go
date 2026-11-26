package infraexec

import "strings"

// parseMountPoints returns mount points under prefix from mountinfo, ordered by appearance (parents first).
func parseMountPoints(mountinfo []byte, prefix string) []string {
	prefix = strings.TrimRight(prefix, "/")
	out := make([]string, 0, 4)
	for _, line := range strings.Split(string(mountinfo), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 5 {
			continue
		}
		// mountinfo mount point fields may use octal escapes (e.g. spaces); unescape them before comparing.
		point := strings.ReplaceAll(fields[4], `\040`, " ")
		if point == prefix || strings.HasPrefix(point, prefix+"/") {
			out = append(out, point)
		}
	}
	return out
}
