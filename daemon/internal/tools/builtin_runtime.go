// Built-in runtime CLI provisioning for agent-browser and agent-desktop.
//
// Desktop builds bundle these binaries beside the daemon, while standalone daemons
// auto-download the pinned npm release tarballs on demand into <dataDir>/tools when
// an agent run binds the corresponding built-in skill.
package tools

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha1"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

var (
	// DefaultAgentBrowserVersion matches versions.env AGENT_BROWSER_VERSION.
	DefaultAgentBrowserVersion = "0.45.0"
	// DefaultAgentDesktopVersion matches versions.env AGENT_DESKTOP_VERSION.
	DefaultAgentDesktopVersion = "1.4.0"
)

const (
	defaultNPMRegistry = "https://registry.npmjs.org"
	maxTarballBytes    = 128 << 20
	maxExtractedBytes  = 128 << 20
	builtinCLITimeout  = 2 * time.Minute
)

// BuiltinCLIConfig configures how missing built-in CLIs are provisioned.
type BuiltinCLIConfig struct {
	DataDir             string
	GOOS                string
	GOARCH              string
	RegistryURL         string
	AgentBrowserVersion string
	AgentDesktopVersion string
	HTTPClient          *http.Client
	LookPath            func(string) (string, error)
}

// BuiltinCLIEnv holds the PATH directory and environment variables needed for built-in CLIs.
type BuiltinCLIEnv struct {
	BinDir string
	Env    []string
}

var builtinCLILock sync.Mutex

// NeededBuiltinCLIs returns the canonical built-in CLI names required by bound skill names.
func NeededBuiltinCLIs(skillNames []string) []string {
	var needBrowser, needDesktop bool
	for _, raw := range skillNames {
		switch strings.ToLower(strings.TrimSpace(raw)) {
		case "agent-browser":
			needBrowser = true
		case "agent-desktop":
			needDesktop = true
		}
	}
	var out []string
	if needBrowser {
		out = append(out, "agent-browser")
	}
	if needDesktop {
		out = append(out, "agent-desktop")
	}
	return out
}

// EnsureBuiltinCLIs checks that each requested built-in CLI is available on PATH or in
// the daemon-managed tools directory, downloading pinned packages automatically when absent.
func EnsureBuiltinCLIs(ctx context.Context, cfg BuiltinCLIConfig, needed []string) (BuiltinCLIEnv, error) {
	if len(needed) == 0 {
		return BuiltinCLIEnv{}, nil
	}
	cfg = normalizeBuiltinConfig(cfg)
	needSet := make(map[string]bool, len(needed))
	for _, name := range needed {
		needSet[name] = true
	}

	builtinCLILock.Lock()
	defer builtinCLILock.Unlock()

	toolsRoot := filepath.Join(cfg.DataDir, "tools")
	binDir := filepath.Join(toolsRoot, "bin")
	usedManaged := false
	var extraEnv []string

	if needSet["agent-browser"] {
		exe := executableName(cfg.GOOS, "agent-browser")
		if _, err := cfg.LookPath("agent-browser"); err != nil {
			if cfg.DataDir == "" {
				return BuiltinCLIEnv{}, fmt.Errorf("agent-browser not found on PATH and daemon data_dir is unset")
			}
			if err := ensureAgentBrowser(ctx, cfg, toolsRoot, binDir, exe); err != nil {
				return BuiltinCLIEnv{}, err
			}
			usedManaged = true
		}
		if os.Getenv("AGENT_BROWSER_SKILLS_DIR") == "" && cfg.DataDir != "" {
			skillData := filepath.Join(toolsRoot, "agent-browser", "skill-data")
			if info, err := os.Stat(skillData); err == nil && info.IsDir() {
				extraEnv = append(extraEnv, "AGENT_BROWSER_SKILLS_DIR="+skillData)
			}
		}
	}

	if needSet["agent-desktop"] {
		exe := executableName(cfg.GOOS, "agent-desktop")
		if _, err := cfg.LookPath("agent-desktop"); err != nil {
			if cfg.DataDir == "" {
				return BuiltinCLIEnv{}, fmt.Errorf("agent-desktop not found on PATH and daemon data_dir is unset")
			}
			if err := ensureAgentDesktop(ctx, cfg, toolsRoot, binDir, exe); err != nil {
				return BuiltinCLIEnv{}, err
			}
			usedManaged = true
		}
		if os.Getenv("AGENT_DESKTOP_HOME") == "" && cfg.DataDir != "" {
			extraEnv = append(extraEnv, "AGENT_DESKTOP_HOME="+filepath.Join(cfg.DataDir, "agent-desktop"))
		}
	}

	result := BuiltinCLIEnv{Env: extraEnv}
	if usedManaged {
		result.BinDir = binDir
	}
	return result, nil
}

func normalizeBuiltinConfig(cfg BuiltinCLIConfig) BuiltinCLIConfig {
	if cfg.GOOS == "" {
		cfg.GOOS = runtime.GOOS
	}
	if cfg.GOARCH == "" {
		cfg.GOARCH = runtime.GOARCH
	}
	if strings.TrimSpace(cfg.RegistryURL) == "" {
		if envReg := strings.TrimSpace(os.Getenv("PODGENTS_NPM_REGISTRY")); envReg != "" {
			cfg.RegistryURL = envReg
		} else {
			cfg.RegistryURL = defaultNPMRegistry
		}
	}
	cfg.RegistryURL = strings.TrimRight(strings.TrimSpace(cfg.RegistryURL), "/")
	if cfg.AgentBrowserVersion == "" {
		cfg.AgentBrowserVersion = DefaultAgentBrowserVersion
	}
	if cfg.AgentDesktopVersion == "" {
		cfg.AgentDesktopVersion = DefaultAgentDesktopVersion
	}
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: builtinCLITimeout}
	}
	if cfg.LookPath == nil {
		cfg.LookPath = exec.LookPath
	}
	return cfg
}

func executableName(goos, name string) string {
	if goos == "windows" {
		return name + ".exe"
	}
	return name
}

func agentBrowserPlatformPackage(goos, goarch string) (string, error) {
	switch goos + "/" + goarch {
	case "darwin/arm64":
		return "@agent-browser/cli-darwin-arm64", nil
	case "darwin/amd64":
		return "@agent-browser/cli-darwin-x64", nil
	case "linux/amd64":
		return "@agent-browser/cli-linux-x64-gnu", nil
	case "linux/arm64":
		return "@agent-browser/cli-linux-arm64-gnu", nil
	case "windows/amd64":
		return "@agent-browser/cli-win32-x64-msvc", nil
	default:
		return "", fmt.Errorf("agent-browser has no prebuilt binary for %s/%s", goos, goarch)
	}
}

func agentDesktopPlatformFiles(goos, goarch string) (binary string, helperSrc string, helperDst string, err error) {
	switch goos + "/" + goarch {
	case "darwin/arm64":
		return "agent-desktop-darwin-arm64", "agent-desktop-macos-helper-darwin-arm64", "agent-desktop-macos-helper", nil
	case "darwin/amd64":
		return "agent-desktop-darwin-x64", "agent-desktop-macos-helper-darwin-x64", "agent-desktop-macos-helper", nil
	case "linux/amd64":
		return "agent-desktop-linux-x64", "agent-desktop-linux-clipboard-owner-linux-x64", "agent-desktop-linux-clipboard-owner", nil
	case "linux/arm64":
		return "agent-desktop-linux-arm64", "agent-desktop-linux-clipboard-owner-linux-arm64", "agent-desktop-linux-clipboard-owner", nil
	case "windows/amd64":
		return "agent-desktop-win32-x64.exe", "", "", nil
	default:
		return "", "", "", fmt.Errorf("agent-desktop has no prebuilt binary for %s/%s", goos, goarch)
	}
}

type managedVersions map[string]string

func readManagedVersions(toolsRoot string) managedVersions {
	data, err := os.ReadFile(filepath.Join(toolsRoot, ".versions.json"))
	if err != nil {
		return managedVersions{}
	}
	var versions managedVersions
	if err := json.Unmarshal(data, &versions); err != nil || versions == nil {
		return managedVersions{}
	}
	return versions
}

func writeManagedVersion(toolsRoot, name, version string) error {
	if err := os.MkdirAll(toolsRoot, 0o755); err != nil {
		return err
	}
	versions := readManagedVersions(toolsRoot)
	versions[name] = version
	data, err := json.MarshalIndent(versions, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(toolsRoot, ".versions.json"), data, 0o644)
}

func ensureAgentBrowser(ctx context.Context, cfg BuiltinCLIConfig, toolsRoot, binDir, exe string) error {
	targetBin := filepath.Join(binDir, exe)
	skillDataDir := filepath.Join(toolsRoot, "agent-browser", "skill-data")
	versions := readManagedVersions(toolsRoot)
	if versions["agent-browser"] == cfg.AgentBrowserVersion && executableFile(targetBin) {
		if info, err := os.Stat(skillDataDir); err == nil && info.IsDir() {
			return nil
		}
	}

	pkg, err := agentBrowserPlatformPackage(cfg.GOOS, cfg.GOARCH)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		return fmt.Errorf("create tools bin dir: %w", err)
	}

	// Download the platform CLI binary tarball.
	cliMeta, err := fetchNPMPackageVersion(ctx, cfg, pkg, cfg.AgentBrowserVersion)
	if err != nil {
		return fmt.Errorf("fetch %s@%s metadata: %w", pkg, cfg.AgentBrowserVersion, err)
	}
	cliPrefix := "package/bin/" + exe
	tmpBin := targetBin + ".tmp"
	extracted, err := downloadAndExtractNPM(ctx, cfg, cliMeta, func(tarPath string) (string, os.FileMode, bool) {
		if tarPath == cliPrefix {
			return tmpBin, 0o755, true
		}
		return "", 0, false
	})
	if err != nil {
		_ = os.Remove(tmpBin)
		return fmt.Errorf("install agent-browser binary: %w", err)
	}
	if extracted == 0 {
		_ = os.Remove(tmpBin)
		return fmt.Errorf("agent-browser binary %q missing from %s@%s", cliPrefix, pkg, cfg.AgentBrowserVersion)
	}
	if err := os.Rename(tmpBin, targetBin); err != nil {
		_ = os.Remove(tmpBin)
		return fmt.Errorf("activate agent-browser binary: %w", err)
	}

	// Download skill-data from the main agent-browser package so `agent-browser skills get` works offline.
	baseMeta, err := fetchNPMPackageVersion(ctx, cfg, "agent-browser", cfg.AgentBrowserVersion)
	if err != nil {
		return fmt.Errorf("fetch agent-browser@%s metadata: %w", cfg.AgentBrowserVersion, err)
	}
	tmpSkillDir := skillDataDir + ".tmp"
	_ = os.RemoveAll(tmpSkillDir)
	if err := os.MkdirAll(filepath.Dir(skillDataDir), 0o755); err != nil {
		return fmt.Errorf("create agent-browser dir: %w", err)
	}
	const skillPrefix = "package/skill-data/"
	_, err = downloadAndExtractNPM(ctx, cfg, baseMeta, func(tarPath string) (string, os.FileMode, bool) {
		if !strings.HasPrefix(tarPath, skillPrefix) {
			return "", 0, false
		}
		rel := strings.TrimPrefix(tarPath, skillPrefix)
		if rel == "" || !isSafeRelativePath(rel) {
			return "", 0, false
		}
		return filepath.Join(tmpSkillDir, filepath.FromSlash(rel)), 0o644, true
	})
	if err != nil {
		_ = os.RemoveAll(tmpSkillDir)
		return fmt.Errorf("install agent-browser skill-data: %w", err)
	}
	_ = os.RemoveAll(skillDataDir)
	if info, err := os.Stat(tmpSkillDir); err == nil && info.IsDir() {
		if err := os.Rename(tmpSkillDir, skillDataDir); err != nil {
			_ = os.RemoveAll(tmpSkillDir)
			return fmt.Errorf("activate agent-browser skill-data: %w", err)
		}
	}

	return writeManagedVersion(toolsRoot, "agent-browser", cfg.AgentBrowserVersion)
}

func ensureAgentDesktop(ctx context.Context, cfg BuiltinCLIConfig, toolsRoot, binDir, exe string) error {
	binarySrc, helperSrc, helperDst, err := agentDesktopPlatformFiles(cfg.GOOS, cfg.GOARCH)
	if err != nil {
		return err
	}
	targetBin := filepath.Join(binDir, exe)
	versions := readManagedVersions(toolsRoot)
	if versions["agent-desktop"] == cfg.AgentDesktopVersion && executableFile(targetBin) {
		if helperDst == "" || executableFile(filepath.Join(binDir, helperDst)) {
			return nil
		}
	}
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		return fmt.Errorf("create tools bin dir: %w", err)
	}
	meta, err := fetchNPMPackageVersion(ctx, cfg, "agent-desktop", cfg.AgentDesktopVersion)
	if err != nil {
		return fmt.Errorf("fetch agent-desktop@%s metadata: %w", cfg.AgentDesktopVersion, err)
	}

	tmpBin := targetBin + ".tmp"
	tmpHelper := ""
	if helperDst != "" {
		tmpHelper = filepath.Join(binDir, helperDst+".tmp")
	}
	binEntry := "package/bin/" + binarySrc
	helperEntry := ""
	if helperSrc != "" {
		helperEntry = "package/bin/" + helperSrc
	}

	extracted, err := downloadAndExtractNPM(ctx, cfg, meta, func(tarPath string) (string, os.FileMode, bool) {
		switch tarPath {
		case binEntry:
			return tmpBin, 0o755, true
		case helperEntry:
			if tmpHelper != "" {
				return tmpHelper, 0o755, true
			}
		}
		return "", 0, false
	})
	if err != nil {
		_ = os.Remove(tmpBin)
		if tmpHelper != "" {
			_ = os.Remove(tmpHelper)
		}
		return fmt.Errorf("install agent-desktop: %w", err)
	}
	if extracted == 0 {
		_ = os.Remove(tmpBin)
		return fmt.Errorf("agent-desktop binary %q missing from agent-desktop@%s", binEntry, cfg.AgentDesktopVersion)
	}
	if err := os.Rename(tmpBin, targetBin); err != nil {
		_ = os.Remove(tmpBin)
		if tmpHelper != "" {
			_ = os.Remove(tmpHelper)
		}
		return fmt.Errorf("activate agent-desktop binary: %w", err)
	}
	if tmpHelper != "" {
		if _, err := os.Stat(tmpHelper); err == nil {
			if err := os.Rename(tmpHelper, filepath.Join(binDir, helperDst)); err != nil {
				_ = os.Remove(tmpHelper)
				return fmt.Errorf("activate agent-desktop helper: %w", err)
			}
		}
	}
	return writeManagedVersion(toolsRoot, "agent-desktop", cfg.AgentDesktopVersion)
}

type npmDistMeta struct {
	Tarball   string `json:"tarball"`
	Shasum    string `json:"shasum"`
	Integrity string `json:"integrity"`
}

func fetchNPMPackageVersion(ctx context.Context, cfg BuiltinCLIConfig, pkg, version string) (npmDistMeta, error) {
	segments := strings.Split(pkg, "/")
	for i, seg := range segments {
		segments[i] = url.PathEscape(seg)
	}
	metaURL := fmt.Sprintf("%s/%s/%s", cfg.RegistryURL, strings.Join(segments, "/"), url.PathEscape(version))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, metaURL, nil)
	if err != nil {
		return npmDistMeta{}, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := cfg.HTTPClient.Do(req)
	if err != nil {
		return npmDistMeta{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return npmDistMeta{}, fmt.Errorf("registry status %d for %s@%s", resp.StatusCode, pkg, version)
	}
	var payload struct {
		Dist npmDistMeta `json:"dist"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&payload); err != nil {
		return npmDistMeta{}, err
	}
	if strings.TrimSpace(payload.Dist.Tarball) == "" {
		return npmDistMeta{}, errors.New("missing dist.tarball in registry metadata")
	}
	return payload.Dist, nil
}

func downloadAndExtractNPM(
	ctx context.Context,
	cfg BuiltinCLIConfig,
	meta npmDistMeta,
	selectTarget func(tarPath string) (dest string, mode os.FileMode, keep bool),
) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, meta.Tarball, nil)
	if err != nil {
		return 0, err
	}
	resp, err := cfg.HTTPClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("tarball status %d", resp.StatusCode)
	}

	tmpTar, err := os.CreateTemp("", "podgents-pkg-*.tgz")
	if err != nil {
		return 0, err
	}
	tmpTarPath := tmpTar.Name()
	defer func() {
		_ = tmpTar.Close()
		_ = os.Remove(tmpTarPath)
	}()

	s1 := sha1.New()
	s512 := sha512.New()
	writer := io.MultiWriter(tmpTar, s1, s512)
	n, err := io.Copy(writer, io.LimitReader(resp.Body, maxTarballBytes+1))
	if err != nil {
		return 0, err
	}
	if n > maxTarballBytes {
		return 0, fmt.Errorf("tarball exceeds limit (%d bytes)", maxTarballBytes)
	}
	if err := verifyTarballDigest(meta, s1.Sum(nil), s512.Sum(nil)); err != nil {
		return 0, err
	}
	if _, err := tmpTar.Seek(0, io.SeekStart); err != nil {
		return 0, err
	}

	gz, err := gzip.NewReader(tmpTar)
	if err != nil {
		return 0, fmt.Errorf("open gzip stream: %w", err)
	}
	defer func() { _ = gz.Close() }()

	tr := tar.NewReader(gz)
	var totalWritten int64
	extracted := 0
	for {
		header, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return extracted, fmt.Errorf("read tar entry: %w", err)
		}
		if header.Typeflag != tar.TypeReg {
			continue
		}
		cleanTar := path.Clean(strings.TrimPrefix(header.Name, "./"))
		dest, mode, keep := selectTarget(cleanTar)
		if !keep {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return extracted, err
		}
		out, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
		if err != nil {
			return extracted, err
		}
		written, copyErr := io.Copy(out, io.LimitReader(tr, maxExtractedBytes-totalWritten+1))
		closeErr := out.Close()
		if copyErr != nil {
			return extracted, copyErr
		}
		if closeErr != nil {
			return extracted, closeErr
		}
		totalWritten += written
		if totalWritten > maxExtractedBytes {
			return extracted, fmt.Errorf("extracted payload exceeds limit (%d bytes)", maxExtractedBytes)
		}
		extracted++
	}
	return extracted, nil
}

func verifyTarballDigest(meta npmDistMeta, sha1Sum, sha512Sum []byte) error {
	if strings.HasPrefix(meta.Integrity, "sha512-") {
		want, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(meta.Integrity, "sha512-"))
		if err != nil {
			return fmt.Errorf("invalid integrity digest: %w", err)
		}
		if !hmacEqual(sha512Sum, want) {
			return errors.New("tarball sha512 mismatch")
		}
		return nil
	}
	if strings.TrimSpace(meta.Shasum) != "" {
		if !strings.EqualFold(hex.EncodeToString(sha1Sum), strings.TrimSpace(meta.Shasum)) {
			return errors.New("tarball shasum mismatch")
		}
		return nil
	}
	return errors.New("tarball digest missing sha512 integrity or shasum")
}

func hmacEqual(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	var diff byte
	for i := range a {
		diff |= a[i] ^ b[i]
	}
	return diff == 0
}

func isSafeRelativePath(rel string) bool {
	if rel == "" || strings.HasPrefix(rel, "/") || strings.Contains(rel, "\x00") {
		return false
	}
	for _, seg := range strings.Split(rel, "/") {
		if seg == ".." || seg == "." {
			return false
		}
	}
	return true
}
