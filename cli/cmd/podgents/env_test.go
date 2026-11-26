package main

import (
	"os"
	"testing"
)

// TestMain clears the ambient control-plane environment so tests exercise the
// config files and servers they create instead of the caller's session.
func TestMain(m *testing.M) {
	for _, key := range []string{"PODGENTS_SERVER", "PODGENTS_TOKEN", "PODGENTS_WORKSPACE"} {
		_ = os.Unsetenv(key)
	}
	os.Exit(m.Run())
}
