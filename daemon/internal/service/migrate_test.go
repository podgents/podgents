package service

import (
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"testing"
)

// TestCheckDataOwner covers migration preconditions: missing/empty dirs are allowed, foreign owners are rejected.
func TestCheckDataOwner(t *testing.T) {
	dir := t.TempDir()
	manager := New(Options{GOOS: "linux"})

	if err := manager.checkDataOwner(filepath.Join(dir, "missing"), nil); err != nil {
		t.Fatalf("missing data dir should be allowed: %v", err)
	}
	if err := manager.checkDataOwner(dir, nil); err != nil {
		t.Fatalf("empty data dir should be allowed: %v", err)
	}

	file, err := os.CreateTemp(dir, "state-*")
	if err != nil {
		t.Fatal(err)
	}
	_ = file.Close()

	// A file owned by the current user with a different expected UID must report data owner mixed.
	foreign := &user.User{Username: "podgents", Uid: "999999"}
	if err := manager.checkDataOwner(dir, foreign); err == nil {
		t.Fatal("mixed ownership must be rejected")
	} else if !strings.Contains(err.Error(), "data owner mixed") {
		t.Fatalf("unexpected error: %v", err)
	}

	// Allow when the expected owner is the current user (valid ownerUID on Linux; -1 on other platforms is also allowed).
	current, err := user.Current()
	if err != nil {
		t.Skip("no current user")
	}
	if err := manager.checkDataOwner(dir, current); err != nil {
		t.Fatalf("owning user should be allowed: %v", err)
	}
}

