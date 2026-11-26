//go:build windows

package daemoncli

import "errors"

// replaceProcess cannot replace the process image on Windows, and the managed launcher that uses
// it is not installed there: updates replace the binary and restart the service instead.
func replaceProcess(string, []string, []string) error {
	return errors.New("the managed launcher is not supported on Windows; replace the binary and restart the service")
}
