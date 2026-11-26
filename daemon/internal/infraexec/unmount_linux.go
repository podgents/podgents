//go:build linux

package infraexec

import (
	"os"

	"syscall"
	"time"
)

// unmountUnder lazily unmounts leftover mount points under prefix (e.g. kubelet
// projected volumes after k3s uninstall) and returns the ones actually unmounted.
// Called by destroy only when the platform install marker exists, so other
// mounts are left alone.
func unmountUnder(prefix string) ([]string, []string) {
	payload, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return nil, []string{"读取挂载表失败：" + err.Error()}
	}
	points := parseMountPoints(payload, prefix)
	unmounted := make([]string, 0, len(points))
	failed := make([]string, 0)
	for index := len(points) - 1; index >= 0; index-- {
		if err := syscall.Unmount(points[index], syscall.MNT_DETACH); err != nil {
			failed = append(failed, points[index]+": "+err.Error())
			continue
		}
		unmounted = append(unmounted, points[index])
	}
	return unmounted, failed
}

// removeAllWithRetry retries removal after unmount: the kernel may release
// references slightly later than MNT_DETACH.
func removeAllWithRetry(remove func(string) error, path string) error {
	var err error
	for attempt := 0; attempt < 5; attempt++ {
		if err = remove(path); err == nil {
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return err
}
