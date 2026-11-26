package infraexec

import "testing"

// TestParseMountPoints covers teardown cleanup: only leftover mount points under the kubelet directory, returned parent-first.
func TestParseMountPoints(t *testing.T) {
	mountinfo := "36 25 0:32 / /var/lib/kubelet rw,relatime - tmpfs tmpfs rw\n" +
		"37 36 0:33 / /var/lib/kubelet/pods/a/volumes/kube-api-access rw - tmpfs tmpfs rw\n" +
		"38 25 0:34 / /var/lib/rancher rw - tmpfs tmpfs rw\n" +
		"39 25 0:35 / /var/lib/kubeletx rw - tmpfs tmpfs rw\n"
	points := parseMountPoints([]byte(mountinfo), "/var/lib/kubelet")
	if len(points) != 2 {
		t.Fatalf("mount points = %v", points)
	}
	if points[0] != "/var/lib/kubelet" || points[1] != "/var/lib/kubelet/pods/a/volumes/kube-api-access" {
		t.Fatalf("mount points order = %v", points)
	}
	if got := parseMountPoints([]byte(mountinfo), "/var/lib/kubelet/"); len(got) != 2 {
		t.Fatalf("trailing slash prefix = %v", got)
	}
}

