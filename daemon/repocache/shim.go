package repocache

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// CloneSpec is a clone request parsed from `git clone` arguments that the platform can safely handle.
type CloneSpec struct {
	URL    string
	Dir    string
	Branch string
}

// supportedCloneFlags are cosmetic flags that can be ignored: they do not affect repository objects or worktree contents.
var supportedCloneFlags = map[string]bool{
	"-v": true, "--verbose": true, "-q": true, "--quiet": true,
	"--progress": true, "--no-progress": true,
}

// fallbackCloneFlags must be passed to real git: options that change clone semantics are never simulated.
var fallbackCloneFlags = map[string]bool{
	"--depth": true, "--deepen": true, "--shallow-since": true, "--shallow-exclude": true,
	"--filter": true, "--reference": true, "--reference-if-able": true, "--dissociate": true,
	"--shared": true, "--local": true, "-l": true, "--no-hardlinks": true, "--hardlinks": true,
	"--bare": true, "--mirror": true, "--recurse-submodules": true, "--recursive": true,
	"--separate-git-dir": true, "--template": true, "--config": true, "-c": true,
	"--upload-pack": true, "--server-option": true, "--jobs": true, "-j": true,
	"--no-checkout": true, "-n": true, "--sparse": true, "--also-filter-submodules": true,
	"--reject-shallow": true, "--origin": true, "-o": true, "--no-tags": true,
}

// ParseCloneArgs parses the arguments after `git clone`. It returns false when an option the
// platform does not handle is present; callers must pass the arguments to real git unchanged.
func ParseCloneArgs(args []string) (CloneSpec, bool) {
	spec := CloneSpec{}
	positionals := make([]string, 0, 2)
	for index := 0; index < len(args); index++ {
		arg := args[index]
		if arg == "--" {
			positionals = append(positionals, args[index+1:]...)
			break
		}
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			positionals = append(positionals, arg)
			continue
		}
		if supportedCloneFlags[arg] {
			continue
		}
		name, value, inline := strings.Cut(arg, "=")
		if name == "-b" || name == "--branch" {
			if inline {
				spec.Branch = value
				continue
			}
			if index+1 >= len(args) {
				return CloneSpec{}, false
			}
			index++
			spec.Branch = args[index]
			continue
		}
		if fallbackCloneFlags[name] {
			return CloneSpec{}, false
		}
		// Unknown flag: fall back to real git rather than guess its semantics.
		return CloneSpec{}, false
	}
	if len(positionals) < 1 || len(positionals) > 2 {
		return CloneSpec{}, false
	}
	spec.URL = positionals[0]
	if len(positionals) == 2 {
		spec.Dir = positionals[1]
	}
	return spec, true
}

// RunGitShim is the main function when the platform intercepts the `git` entry point. It returns the process exit code.
//
// Only `git clone` is handled; other subcommands (fetch/pull/commit/push/...) run unchanged.
// When the cache is unavailable, fall back to real git clone and best-effort register the full worktree as a cache after success.
func RunGitShim(args []string) int {
	real := strings.TrimSpace(os.Getenv("PODGENTS_REAL_GIT"))
	if real == "" {
		fmt.Fprintln(os.Stderr, "fatal: podgents repository shim: PODGENTS_REAL_GIT is not configured")
		return 128
	}
	if !filepath.IsAbs(real) {
		// A bare name would be resolved through PATH, where `git` is the shim again.
		fmt.Fprintln(os.Stderr, "fatal: podgents repository shim: PODGENTS_REAL_GIT must be an absolute path")
		return 128
	}
	if isPlatformBinary(real) {
		// The shim is a link to the platform binary: passing it back as real git would recurse without bound.
		fmt.Fprintln(os.Stderr, "fatal: podgents repository shim: PODGENTS_REAL_GIT points at the shim itself")
		return 128
	}
	if len(args) == 0 || args[0] != "clone" {
		return runRealGit(real, args)
	}
	spec, ok := ParseCloneArgs(args[1:])
	root := strings.TrimSpace(os.Getenv("PODGENTS_REPO_ROOT"))
	if !ok || root == "" {
		code := runRealGit(real, args)
		if code == 0 && spec.URL != "" {
			adoptAfterClone(real, root, spec)
		}
		return code
	}

	cwd, err := os.Getwd()
	if err != nil {
		return runRealGit(real, args)
	}
	target := spec.Dir
	if target == "" {
		_, name, normalizeErr := NormalizeURL(spec.URL)
		if normalizeErr != nil {
			return runRealGit(real, args)
		}
		target = name
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(cwd, target)
	}
	display := spec.Dir
	if display == "" {
		display = filepath.Base(target)
	}
	fmt.Fprintf(os.Stderr, "Cloning into '%s'...\n", display)

	ctx, cancel := context.WithTimeout(context.Background(), cloneTimeout)
	defer cancel()
	result, err := Checkout(ctx, CheckoutOptions{
		Root: root, URL: spec.URL, Dir: target, Branch: spec.Branch, Git: real,
	})
	if err != nil {
		if errors.Is(err, ErrTargetExists) {
			return runRealGit(real, args)
		}
		fmt.Fprintf(os.Stderr, "warning: workspace repository cache unavailable: %s\n", err)
		code := runRealGit(real, args)
		if code == 0 {
			adoptAfterClone(real, root, spec)
		}
		return code
	}
	if result.Warning != "" {
		fmt.Fprintf(os.Stderr, "warning: %s\n", result.Warning)
	}
	fmt.Fprintln(os.Stderr, "done.")
	return 0
}

// isPlatformBinary reports whether path resolves to the running platform binary. The shim is a link to
// that binary, so a git setting pointing at it must be rejected instead of spawning an endless chain of
// shim processes; an unreadable path is not treated as the platform binary.
func isPlatformBinary(path string) bool {
	self, err := os.Executable()
	if err != nil {
		return false
	}
	selfInfo, err := os.Stat(self)
	if err != nil {
		return false
	}
	pathInfo, err := os.Stat(path)
	if err != nil {
		return false
	}
	return os.SameFile(selfInfo, pathInfo)
}

func adoptAfterClone(real, root string, spec CloneSpec) {
	if root == "" {
		return
	}
	cwd, err := os.Getwd()
	if err != nil {
		return
	}
	target := spec.Dir
	if target == "" {
		_, name, normalizeErr := NormalizeURL(spec.URL)
		if normalizeErr != nil {
			return
		}
		target = name
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(cwd, target)
	}
	ctx, cancel := context.WithTimeout(context.Background(), worktreeTimeout)
	defer cancel()
	_ = RegisterExisting(ctx, CheckoutOptions{Root: root, URL: spec.URL, Dir: target, Git: real})
}

func runRealGit(real string, args []string) int {
	command := exec.Command(real, args...)
	command.Stdin = os.Stdin
	command.Stdout = os.Stdout
	command.Stderr = os.Stderr
	err := command.Run()
	if err == nil {
		return 0
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		code := exitErr.ExitCode()
		if code >= 0 {
			return code
		}
	}
	fmt.Fprintf(os.Stderr, "fatal: %s\n", err)
	return 1
}
