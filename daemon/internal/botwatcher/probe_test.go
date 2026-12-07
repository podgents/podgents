package botwatcher

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProbeFileLifecycleAndErrors(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "status.txt")
	if err := os.WriteFile(target, []byte("ok\nversion=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	first := Run(context.Background(), Task{Kind: "file", Target: target})
	if first.Error != "" || len(first.Digest) != 64 || first.Diff != "" {
		t.Fatalf("unexpected first probe result: %+v", first)
	}

	// Unchanged file yields identical digest and empty diff.
	same := Run(context.Background(), Task{
		Kind:         "file",
		Target:       target,
		LastDigest:   first.Digest,
		LastSnapshot: first.Snapshot,
	})
	if same.Error != "" || same.Digest != first.Digest || same.Diff != "" {
		t.Fatalf("unexpected unchanged probe result: %+v", same)
	}

	// Changed file produces new digest and compact diff.
	if err := os.WriteFile(target, []byte("ok\nversion=2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	changed := Run(context.Background(), Task{
		Kind:         "file",
		Target:       target,
		LastDigest:   first.Digest,
		LastSnapshot: first.Snapshot,
	})
	if changed.Error != "" || changed.Digest == first.Digest {
		t.Fatalf("expected changed digest, got %+v", changed)
	}
	if !strings.Contains(changed.Diff, "- version=1") || !strings.Contains(changed.Diff, "+ version=2") {
		t.Fatalf("expected compact diff, got %q", changed.Diff)
	}

	// Missing file.
	missing := Run(context.Background(), Task{Kind: "file", Target: filepath.Join(dir, "missing.txt")})
	if missing.Error != "file_not_found" {
		t.Fatalf("expected file_not_found, got %+v", missing)
	}

	// Directory rejected.
	isDir := Run(context.Background(), Task{Kind: "file", Target: dir})
	if isDir.Error != "path_is_directory" {
		t.Fatalf("expected path_is_directory, got %+v", isDir)
	}

	// Oversized file rejected.
	big := filepath.Join(dir, "big.bin")
	if err := os.WriteFile(big, make([]byte, 256), 0o600); err != nil {
		t.Fatal(err)
	}
	tooBig := Run(context.Background(), Task{Kind: "file", Target: big, MaxBytes: 128})
	if tooBig.Error != "file_too_large" {
		t.Fatalf("expected file_too_large, got %+v", tooBig)
	}
}

func TestProbeCommandSuccessFailureTimeoutAndSizeCap(t *testing.T) {
	dir := t.TempDir()
	res := Run(context.Background(), Task{
		Kind:   "command",
		Target: "pwd && echo line=1",
		CWD:    dir,
	})
	if res.Error != "" || len(res.Digest) != 64 || !strings.Contains(res.Snapshot, "line=1") {
		t.Fatalf("unexpected command result: %+v", res)
	}

	changed := Run(context.Background(), Task{
		Kind:         "command",
		Target:       "pwd && echo line=2",
		CWD:          dir,
		LastDigest:   res.Digest,
		LastSnapshot: res.Snapshot,
	})
	if changed.Error != "" || changed.Digest == res.Digest || !strings.Contains(changed.Diff, "+ line=2") {
		t.Fatalf("expected command diff, got %+v", changed)
	}

	failed := Run(context.Background(), Task{
		Kind:   "command",
		Target: "echo boom >&2 && exit 3",
	})
	if !strings.HasPrefix(failed.Error, "command_failed:") || !strings.Contains(failed.Error, "boom") {
		t.Fatalf("expected command_failed with stderr, got %+v", failed)
	}

	timedOut := Run(context.Background(), Task{
		Kind:           "command",
		Target:         "sleep 5",
		TimeoutSeconds: 1,
	})
	if timedOut.Error != "command_timeout" {
		t.Fatalf("expected command_timeout, got %+v", timedOut)
	}

	oversized := Run(context.Background(), Task{
		Kind:     "command",
		Target:   "head -c 256 /dev/zero | tr '\\0' 'x'",
		MaxBytes: 128,
	})
	if oversized.Error != "command_output_too_large" {
		t.Fatalf("expected command_output_too_large, got %+v", oversized)
	}

	badKind := Run(context.Background(), Task{Kind: "http", Target: "https://example.com"})
	if badKind.Error != "unsupported_watcher_kind" {
		t.Fatalf("expected unsupported_watcher_kind, got %+v", badKind)
	}
}
