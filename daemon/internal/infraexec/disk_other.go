//go:build !linux

package infraexec

import "errors"

// diskFreeBytes is only meaningful on Linux; other platforms report it unsupported
// during preflight, before any disk is read.
func diskFreeBytes(string) (int64, error) {
	return 0, errors.New("disk usage probe is only implemented on linux")
}
