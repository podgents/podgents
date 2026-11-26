//go:build !linux

package infraexec

// unmountUnder does not apply on non-Linux platforms (self-hosted clusters only support Linux).
func unmountUnder(string) ([]string, []string) { return nil, nil }

func removeAllWithRetry(remove func(string) error, path string) error { return remove(path) }
