package vdesktop

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

func argValue(args []string, flag string) (string, bool) {
	for i := 0; i < len(args)-1; i++ {
		if args[i] == flag {
			return args[i+1], true
		}
	}
	return "", false
}

func TestEffectiveDockerCPUsAndFormat(t *testing.T) {
	cases := []struct {
		name      string
		requested int
		hostCPUs  int
		want      string
	}{
		{name: "unknown host keeps requested", requested: 2, hostCPUs: 0, want: "2"},
		{name: "unknown host negative keeps requested", requested: 4, hostCPUs: -1, want: "4"},
		{name: "zero requested uses default", requested: 0, hostCPUs: 0, want: "2"},
		{name: "single core host reserves headroom", requested: 1, hostCPUs: 1, want: "0.75"},
		{name: "single core host clamps higher request", requested: 2, hostCPUs: 1, want: "0.75"},
		{name: "two core host keeps light 1 cpu", requested: 1, hostCPUs: 2, want: "1"},
		{name: "two core host clamps standard 2 cpus", requested: 2, hostCPUs: 2, want: "1.5"},
		{name: "two core host clamps plus 4 cpus", requested: 4, hostCPUs: 2, want: "1.5"},
		{name: "two core host clamps default zero request", requested: 0, hostCPUs: 2, want: "1.5"},
		{name: "three core host keeps 2 cpus", requested: 2, hostCPUs: 3, want: "2"},
		{name: "three core host clamps 4 cpus", requested: 4, hostCPUs: 3, want: "2.25"},
		{name: "four core host keeps 2 cpus", requested: 2, hostCPUs: 4, want: "2"},
		{name: "four core host clamps 4 cpus to leave 1 core", requested: 4, hostCPUs: 4, want: "3"},
		{name: "eight core host keeps 4 cpus", requested: 4, hostCPUs: 8, want: "4"},
		{name: "eight core host clamps 8 cpus to leave 1 core", requested: 8, hostCPUs: 8, want: "7"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := formatDockerCPUs(effectiveDockerCPUs(tc.requested, tc.hostCPUs))
			if got != tc.want {
				t.Fatalf("effectiveDockerCPUs(%d, %d) = %q, want %q", tc.requested, tc.hostCPUs, got, tc.want)
			}
		})
	}
}

func TestBuildDockerRunArgs(t *testing.T) {
	t.Run("disables swap and preserves resource limits", func(t *testing.T) {
		args := buildDockerRunArgs(dockerRunParams{
			Name:           "podgents-vdesktop-pool-abc",
			Volume:         "podgents-vdesktop-data-pool-abc",
			EnvFile:        "/tmp/docker.env",
			Port:           18123,
			Labels:         map[string]string{"b": "2", "a": "1"},
			WorkspaceMount: "/work/dir/../dir",
			EffectiveCPUs:  1.5,
			DisableSwap:    true,
			Spec: Spec{
				CPUs:           2,
				MemoryMiB:      2048,
				ShmSizeMiB:     512,
				PidsLimit:      512,
				MountWorkspace: true,
				Image:          v1.DefaultVirtualDesktopImage,
			},
		})

		if got, ok := argValue(args, "--cpus"); !ok || got != "1.5" {
			t.Fatalf("--cpus = %q (ok=%v), want 1.5", got, ok)
		}
		if got, ok := argValue(args, "--memory"); !ok || got != "2048m" {
			t.Fatalf("--memory = %q (ok=%v), want 2048m", got, ok)
		}
		if got, ok := argValue(args, "--memory-swap"); !ok || got != "2048m" {
			t.Fatalf("--memory-swap = %q (ok=%v), want 2048m", got, ok)
		}
		if got, ok := argValue(args, "--shm-size"); !ok || got != "512m" {
			t.Fatalf("--shm-size = %q (ok=%v), want 512m", got, ok)
		}
		if got, ok := argValue(args, "--pids-limit"); !ok || got != "512" {
			t.Fatalf("--pids-limit = %q (ok=%v), want 512", got, ok)
		}
		if args[len(args)-1] != v1.DefaultVirtualDesktopImage {
			t.Fatalf("last arg = %q, want image %q", args[len(args)-1], v1.DefaultVirtualDesktopImage)
		}
	})

	t.Run("omits memory-swap when swap accounting disabled", func(t *testing.T) {
		args := buildDockerRunArgs(dockerRunParams{
			Name:          "podgents-vdesktop-test",
			Volume:        "podgents-vdesktop-data-test",
			EnvFile:       "/tmp/docker.env",
			Port:          18124,
			EffectiveCPUs: 2,
			DisableSwap:   false,
			Spec: Spec{
				CPUs:      2,
				MemoryMiB: 2048,
				Image:     v1.DefaultVirtualDesktopImage,
			},
		})

		if got, ok := argValue(args, "--memory"); !ok || got != "2048m" {
			t.Fatalf("--memory = %q (ok=%v), want 2048m", got, ok)
		}
		if got, ok := argValue(args, "--memory-swap"); ok {
			t.Fatalf("expected --memory-swap to be omitted, got %q", got)
		}
	})

	t.Run("zero spec resource fields fall back to defaults", func(t *testing.T) {
		args := buildDockerRunArgs(dockerRunParams{
			Name:        "podgents-vdesktop-default",
			Volume:      "podgents-vdesktop-data-default",
			EnvFile:     "/tmp/docker.env",
			Port:        18125,
			DisableSwap: true,
			Spec: Spec{
				Image: v1.DefaultVirtualDesktopImage,
			},
		})

		if got, ok := argValue(args, "--cpus"); !ok || got != "2" {
			t.Fatalf("--cpus = %q (ok=%v), want 2", got, ok)
		}
		if got, ok := argValue(args, "--memory"); !ok || got != "2048m" {
			t.Fatalf("--memory = %q (ok=%v), want 2048m", got, ok)
		}
		if got, ok := argValue(args, "--memory-swap"); !ok || got != "2048m" {
			t.Fatalf("--memory-swap = %q (ok=%v), want 2048m", got, ok)
		}
		if got, ok := argValue(args, "--shm-size"); !ok || got != "512m" {
			t.Fatalf("--shm-size = %q (ok=%v), want 512m", got, ok)
		}
	})
}

func TestParseDockerInfoJSONHostLimits(t *testing.T) {
	snap, ok := parseDockerInfoJSON([]byte(`{"ServerVersion":"27.3.1","OSType":"linux","NCPU":2,"MemTotal":4194304000,"SwapLimit":true,"CgroupVersion":"2"}`))
	if !ok {
		t.Fatal("expected valid docker info snapshot")
	}
	if snap.NCPU != 2 || snap.SwapLimit == nil || !*snap.SwapLimit || snap.CgroupVersion != "2" {
		t.Fatalf("unexpected snapshot: %+v", snap)
	}

	snapFalse, ok := parseDockerInfoJSON([]byte(`{"NCPU":4,"SwapLimit":false,"CgroupVersion":"1"}`))
	if !ok {
		t.Fatal("expected minimal docker info snapshot to parse")
	}
	if snapFalse.NCPU != 4 || snapFalse.SwapLimit == nil || *snapFalse.SwapLimit {
		t.Fatalf("unexpected false swap snapshot: %+v", snapFalse)
	}

	snapOmitted, ok := parseDockerInfoJSON([]byte(`{"ServerVersion":"24.0.7","OSType":"linux"}`))
	if !ok {
		t.Fatal("expected omitted swap snapshot to parse")
	}
	if snapOmitted.SwapLimit != nil {
		t.Fatalf("expected nil SwapLimit when omitted, got %v", *snapOmitted.SwapLimit)
	}
}

func TestIsDockerSwapLimitUnsupportedError(t *testing.T) {
	positives := []string{
		"docker: Error response from daemon: Your kernel does not support swap limit capabilities or the cgroup is not mounted.",
		"WARNING: No swap limit support",
		"OCI runtime create failed: openat2 /sys/fs/cgroup/system.slice/docker-123.scope/memory.swap.max: no such file or directory",
		"failed to write memory.memsw.limit_in_bytes: permission denied",
		"cannot set memory-swap on cgroup v2 without swap controller",
		"Error: swap limit is not supported in rootless mode",
	}
	for _, msg := range positives {
		if !isDockerSwapLimitUnsupportedError(msg) {
			t.Errorf("expected swap-limit unsupported match for %q", msg)
		}
	}

	negatives := []string{
		"Unable to find image 'ghcr.io/podgents/podgents-vdesktop:0.1.0' locally",
		"Bind for 127.0.0.1:18123 failed: port is already allocated",
		"Conflict. The container name \"/podgents-vdesktop-abc\" is already in use",
		"Minimum memoryswap limit should be larger than memory limit, see usage",
	}
	for _, msg := range negatives {
		if isDockerSwapLimitUnsupportedError(msg) {
			t.Errorf("unexpected swap-limit unsupported match for %q", msg)
		}
	}
}

func TestExtractDockerContainerID(t *testing.T) {
	if got := extractDockerContainerID([]byte("  abcdef123456\n")); got != "abcdef123456" {
		t.Fatalf("got %q, want abcdef123456", got)
	}
	merged := []byte("WARNING: Your kernel does not support swap limit capabilities.\nabcdef123456\n")
	if got := extractDockerContainerID(merged); got != "abcdef123456" {
		t.Fatalf("got %q, want abcdef123456", got)
	}
}

func TestDockerBackendStartSwapAndCPUClamping(t *testing.T) {
	newSpec := func(cpus, memMiB int) Spec {
		return Spec{
			Enabled:          true,
			PreferredBackend: v1.VirtualDesktopBackendDocker,
			Resolution:       DefaultResolution,
			Width:            1280,
			Height:           800,
			CPUs:             cpus,
			MemoryMiB:        memMiB,
			ShmSizeMiB:       v1.DefaultVirtualDesktopShmSizeMiB,
			PidsLimit:        v1.DefaultVirtualDesktopPidsLimit,
			Image:            v1.DefaultVirtualDesktopImage,
		}
	}

	t.Run("2-core host clamps 2 vCPU to 1.5 and disables swap", func(t *testing.T) {
		fh := newFakeDockerHost(t)
		fh.paths["docker"] = "/usr/bin/docker"
		var runCalls [][]string
		fh.runFn = func(_ context.Context, _ string, args ...string) ([]byte, int, error) {
			if len(args) > 0 && args[0] == "info" {
				return []byte(`{"ServerVersion":"27.3.1","OSType":"linux","NCPU":2,"SwapLimit":true,"CgroupVersion":"2"}`), 0, nil
			}
			return nil, 0, nil
		}
		fh.runSplitFn = func(_ context.Context, _ string, args ...string) ([]byte, []byte, int, error) {
			runCalls = append(runCalls, append([]string(nil), args...))
			return []byte("cid-2c4g\n"), []byte("WARNING: benign daemon notice\n"), 0, nil
		}

		b := &DockerBackend{
			DataDir:      t.TempDir(),
			InstanceKey:  "pool-test",
			GOOS:         "linux",
			GOARCH:       "amd64",
			hostImpl:     fh,
			waitHealthFn: func(_ context.Context, _ int, _ time.Duration) error { return nil },
		}

		inst, err := b.Start(context.Background(), newSpec(2, 2048), "")
		if err != nil {
			t.Fatalf("Start failed: %v", err)
		}
		if inst.InstanceID != "cid-2c4g" {
			t.Fatalf("InstanceID = %q, want cid-2c4g", inst.InstanceID)
		}
		if len(runCalls) != 1 {
			t.Fatalf("expected 1 docker run call, got %d", len(runCalls))
		}
		if got, ok := argValue(runCalls[0], "--cpus"); !ok || got != "1.5" {
			t.Fatalf("--cpus = %q (ok=%v), want 1.5", got, ok)
		}
		if got, ok := argValue(runCalls[0], "--memory"); !ok || got != "2048m" {
			t.Fatalf("--memory = %q (ok=%v), want 2048m", got, ok)
		}
		if got, ok := argValue(runCalls[0], "--memory-swap"); !ok || got != "2048m" {
			t.Fatalf("--memory-swap = %q (ok=%v), want 2048m", got, ok)
		}
	})

	t.Run("host without swap accounting omits memory-swap", func(t *testing.T) {
		fh := newFakeDockerHost(t)
		fh.paths["docker"] = "/usr/bin/docker"
		var runCalls [][]string
		fh.runFn = func(_ context.Context, _ string, args ...string) ([]byte, int, error) {
			if len(args) > 0 && args[0] == "info" {
				return []byte(`{"ServerVersion":"24.0.7","OSType":"linux","NCPU":4,"SwapLimit":false,"CgroupVersion":"1"}`), 0, nil
			}
			return nil, 0, nil
		}
		fh.runSplitFn = func(_ context.Context, _ string, args ...string) ([]byte, []byte, int, error) {
			runCalls = append(runCalls, append([]string(nil), args...))
			return []byte("cid-noswap\n"), nil, 0, nil
		}

		b := &DockerBackend{
			DataDir:      t.TempDir(),
			InstanceKey:  "pool-noswap",
			GOOS:         "linux",
			GOARCH:       "amd64",
			hostImpl:     fh,
			waitHealthFn: func(_ context.Context, _ int, _ time.Duration) error { return nil },
		}

		if _, err := b.Start(context.Background(), newSpec(2, 2048), ""); err != nil {
			t.Fatalf("Start failed: %v", err)
		}
		if len(runCalls) != 1 {
			t.Fatalf("expected 1 docker run call, got %d", len(runCalls))
		}
		if got, ok := argValue(runCalls[0], "--cpus"); !ok || got != "2" {
			t.Fatalf("--cpus = %q (ok=%v), want 2", got, ok)
		}
		if got, ok := argValue(runCalls[0], "--memory"); !ok || got != "2048m" {
			t.Fatalf("--memory = %q (ok=%v), want 2048m", got, ok)
		}
		if got, ok := argValue(runCalls[0], "--memory-swap"); ok {
			t.Fatalf("expected --memory-swap omitted when SwapLimit=false, got %q", got)
		}
	})

	t.Run("docker info failure falls back to numCPU and retries on swap error", func(t *testing.T) {
		fh := newFakeDockerHost(t)
		fh.paths["docker"] = "/usr/bin/docker"
		var rmCount int
		var runCalls [][]string
		fh.runFn = func(_ context.Context, _ string, args ...string) ([]byte, int, error) {
			if len(args) > 0 && args[0] == "info" {
				return nil, 1, errors.New("info timeout")
			}
			if len(args) > 0 && args[0] == "rm" {
				rmCount++
			}
			return nil, 0, nil
		}
		fh.runSplitFn = func(_ context.Context, _ string, args ...string) ([]byte, []byte, int, error) {
			runCalls = append(runCalls, append([]string(nil), args...))
			if len(runCalls) == 1 {
				return nil, []byte("OCI runtime create failed: openat2 /sys/fs/cgroup/memory.swap.max: no such file or directory"), 125, errors.New("exit 125")
			}
			return []byte("cid-retry\n"), nil, 0, nil
		}

		b := &DockerBackend{
			DataDir:      t.TempDir(),
			InstanceKey:  "pool-retry",
			GOOS:         "linux",
			GOARCH:       "amd64",
			hostImpl:     fh,
			numCPUFn:     func() int { return 2 },
			waitHealthFn: func(_ context.Context, _ int, _ time.Duration) error { return nil },
		}

		inst, err := b.Start(context.Background(), newSpec(2, 2048), "")
		if err != nil {
			t.Fatalf("Start failed: %v", err)
		}
		if inst.InstanceID != "cid-retry" {
			t.Fatalf("InstanceID = %q, want cid-retry", inst.InstanceID)
		}
		if len(runCalls) != 2 {
			t.Fatalf("expected 2 docker run calls, got %d", len(runCalls))
		}
		if rmCount != 2 {
			t.Fatalf("expected 2 docker rm calls (pre-start + pre-retry), got %d", rmCount)
		}
		if got, ok := argValue(runCalls[0], "--cpus"); !ok || got != "1.5" {
			t.Fatalf("first attempt --cpus = %q (ok=%v), want 1.5", got, ok)
		}
		if got, ok := argValue(runCalls[0], "--memory-swap"); !ok || got != "2048m" {
			t.Fatalf("first attempt --memory-swap = %q (ok=%v), want 2048m", got, ok)
		}
		if got, ok := argValue(runCalls[1], "--memory-swap"); ok {
			t.Fatalf("retry attempt expected --memory-swap omitted, got %q", got)
		}
		if got, ok := argValue(runCalls[1], "--memory"); !ok || got != "2048m" {
			t.Fatalf("retry attempt --memory = %q (ok=%v), want 2048m", got, ok)
		}
	})

	t.Run("non-swap docker run error does not retry", func(t *testing.T) {
		fh := newFakeDockerHost(t)
		fh.paths["docker"] = "/usr/bin/docker"
		var runCalls int
		fh.runFn = func(_ context.Context, _ string, args ...string) ([]byte, int, error) {
			if len(args) > 0 && args[0] == "info" {
				return []byte(`{"ServerVersion":"27.3.1","OSType":"linux","NCPU":4,"SwapLimit":true}`), 0, nil
			}
			return nil, 0, nil
		}
		fh.runSplitFn = func(_ context.Context, _ string, _ ...string) ([]byte, []byte, int, error) {
			runCalls++
			return nil, []byte("Unable to find image locally"), 125, errors.New("exit 125")
		}

		b := &DockerBackend{
			DataDir:      t.TempDir(),
			InstanceKey:  "pool-err",
			GOOS:         "linux",
			GOARCH:       "amd64",
			hostImpl:     fh,
			waitHealthFn: func(_ context.Context, _ int, _ time.Duration) error { return nil },
		}

		_, err := b.Start(context.Background(), newSpec(2, 2048), "")
		if err == nil || !strings.Contains(err.Error(), "Unable to find image locally") {
			t.Fatalf("unexpected error: %v", err)
		}
		if runCalls != 1 {
			t.Fatalf("expected 1 docker run attempt without retry, got %d", runCalls)
		}
	})
}
