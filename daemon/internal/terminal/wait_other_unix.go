//go:build !windows && !linux && !darwin

package terminal

func waitExitBeforeReap(_ int) bool {
	return false
}
