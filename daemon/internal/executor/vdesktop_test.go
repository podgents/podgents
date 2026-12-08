package executor

import (
	"path/filepath"
	"testing"
)

func TestShimDirForRunFallbackWhenEnabledDynamically(t *testing.T) {
	dataDir := t.TempDir()
	enabled := false
	exec := &Executor{
		opts: Options{
			DataDir: dataDir,
			VirtualDesktopEnabled: func() bool {
				return enabled
			},
		},
	}
	if got := exec.shimDirForRun(); got != "" {
		t.Fatalf("disabled shimDirForRun() = %q, want empty", got)
	}

	enabled = true
	want := filepath.Join(dataDir, "bin")
	if got := exec.shimDirForRun(); got != want {
		t.Fatalf("enabled shimDirForRun() = %q, want %q", got, want)
	}

	exec.opts.ShimDir = filepath.Join(dataDir, "custom-bin")
	if got := exec.shimDirForRun(); got != exec.opts.ShimDir {
		t.Fatalf("explicit shimDirForRun() = %q, want %q", got, exec.opts.ShimDir)
	}
}
