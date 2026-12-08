package vdesktop

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const (
	defaultBoxLiteReleaseBase = "https://github.com/boxlite-ai/boxlite/releases/download"
	maxBoxLiteArchiveBytes    = 160 << 20
	maxBoxLiteExtractedBytes  = 512 << 20
	boxLiteDownloadTimeout    = 10 * time.Minute
)

// BoxLiteProvisionConfig controls on-demand download of the Apache-2.0 boxlite-cli release archive.
type BoxLiteProvisionConfig struct {
	DataDir    string
	Version    string
	GOOS       string
	GOARCH     string
	BaseURL    string
	HTTPClient *http.Client
	LookPath   func(string) (string, error)
}

// boxLiteReleaseTriple maps Go OS/arch pairs to official boxlite-cli GitHub release archive triples.
func boxLiteReleaseTriple(goos, goarch string) (string, bool) {
	switch goos + "/" + goarch {
	case "darwin/arm64":
		return "aarch64-apple-darwin", true
	case "linux/amd64":
		return "x86_64-unknown-linux-gnu", true
	case "linux/arm64":
		return "aarch64-unknown-linux-gnu", true
	default:
		return "", false
	}
}

// BoxLiteSupported reports whether official boxlite-cli binaries exist for the given OS/arch.
func BoxLiteSupported(goos, goarch string) bool {
	_, ok := boxLiteReleaseTriple(goos, goarch)
	return ok
}

// ManagedBoxLitePath returns the binary path under <dataDir>/tools/boxlite.
func ManagedBoxLitePath(dataDir string) string {
	return filepath.Join(strings.TrimSpace(dataDir), "tools", "boxlite", "boxlite")
}

// EnsureBoxLite resolves an existing boxlite binary on PATH or downloads and SHA-256 verifies
// the pinned Apache-2.0 boxlite-cli archive into <dataDir>/tools/boxlite.
func EnsureBoxLite(ctx context.Context, cfg BoxLiteProvisionConfig, onProgress func(Progress)) (string, error) {
	if cfg.GOOS == "" {
		cfg.GOOS = runtime.GOOS
	}
	if cfg.GOARCH == "" {
		cfg.GOARCH = runtime.GOARCH
	}
	if cfg.Version == "" {
		cfg.Version = DefaultBoxLiteVersion
	}
	cfg.Version = strings.TrimPrefix(strings.TrimSpace(cfg.Version), "v")
	if cfg.LookPath == nil {
		cfg.LookPath = exec.LookPath
	}
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: boxLiteDownloadTimeout}
	}
	if strings.TrimSpace(cfg.BaseURL) == "" {
		if mirror := strings.TrimSpace(os.Getenv("PODGENTS_BOXLITE_BASE_URL")); mirror != "" {
			cfg.BaseURL = mirror
		} else {
			cfg.BaseURL = defaultBoxLiteReleaseBase
		}
	}
	cfg.BaseURL = strings.TrimRight(cfg.BaseURL, "/")

	if existing, err := cfg.LookPath("boxlite"); err == nil && existing != "" {
		return existing, nil
	}
	if strings.TrimSpace(cfg.DataDir) == "" {
		return "", fmt.Errorf("boxlite not on PATH and daemon data_dir is empty")
	}

	installDir := filepath.Join(cfg.DataDir, "tools", "boxlite")
	targetBin := filepath.Join(installDir, "boxlite")
	versionFile := filepath.Join(installDir, ".version")
	if rawVer, err := os.ReadFile(versionFile); err == nil && strings.TrimSpace(string(rawVer)) == cfg.Version {
		if info, sErr := os.Stat(targetBin); sErr == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
			return targetBin, nil
		}
	}

	triple, ok := boxLiteReleaseTriple(cfg.GOOS, cfg.GOARCH)
	if !ok {
		return "", fmt.Errorf("boxlite has no prebuilt binary for %s/%s", cfg.GOOS, cfg.GOARCH)
	}
	archiveName := fmt.Sprintf("boxlite-cli-v%s-%s.tar.gz", cfg.Version, triple)
	archiveURL := fmt.Sprintf("%s/v%s/%s", cfg.BaseURL, cfg.Version, archiveName)
	shaURL := archiveURL + ".sha256"

	report := func(pct int, detail string) {
		if onProgress != nil {
			onProgress(Progress{Phase: "runtime", Percent: pct, Detail: detail})
		}
	}
	report(2, "checksum")

	expectedSHA, err := fetchExpectedSHA256(ctx, cfg.HTTPClient, shaURL)
	if err != nil {
		return "", fmt.Errorf("fetch boxlite checksum: %w", err)
	}

	tmpDir, err := os.MkdirTemp("", "podgents-boxlite-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmpDir)

	archivePath := filepath.Join(tmpDir, archiveName)
	if err := downloadFileWithSHA(ctx, cfg.HTTPClient, archiveURL, archivePath, expectedSHA, func(done, total int64) {
		if total > 0 {
			pct := 5 + int((done*30)/total)
			if pct > 35 {
				pct = 35
			}
			report(pct, archiveName)
		}
	}); err != nil {
		return "", err
	}

	stageDir := installDir + ".tmp"
	_ = os.RemoveAll(stageDir)
	if err := os.MkdirAll(stageDir, 0o755); err != nil {
		return "", err
	}
	if err := extractSafeTarGz(archivePath, stageDir, maxBoxLiteExtractedBytes); err != nil {
		_ = os.RemoveAll(stageDir)
		return "", fmt.Errorf("extract boxlite archive: %w", err)
	}

	// Locate the extracted boxlite binary (top-level or nested bin/).
	foundBin := locateExecutable(stageDir, "boxlite")
	if foundBin == "" {
		_ = os.RemoveAll(stageDir)
		return "", fmt.Errorf("boxlite executable missing in %s", archiveName)
	}
	if foundBin != filepath.Join(stageDir, "boxlite") {
		if err := os.Rename(foundBin, filepath.Join(stageDir, "boxlite")); err != nil {
			_ = os.RemoveAll(stageDir)
			return "", err
		}
	}
	if cfg.GOOS == "darwin" {
		ensureMacHypervisorEntitlement(stageDir)
	}
	if err := os.WriteFile(filepath.Join(stageDir, ".version"), []byte(cfg.Version+"\n"), 0o644); err != nil {
		_ = os.RemoveAll(stageDir)
		return "", err
	}

	if err := os.MkdirAll(filepath.Dir(installDir), 0o755); err != nil {
		_ = os.RemoveAll(stageDir)
		return "", err
	}
	_ = os.RemoveAll(installDir)
	if err := os.Rename(stageDir, installDir); err != nil {
		_ = os.RemoveAll(stageDir)
		return "", err
	}
	report(38, "boxlite")
	return targetBin, nil
}

func fetchExpectedSHA256(ctx context.Context, client *http.Client, url string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %d from %s", resp.StatusCode, url)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if err != nil {
		return "", err
	}
	fields := strings.Fields(string(raw))
	if len(fields) == 0 || len(fields[0]) != 64 {
		return "", fmt.Errorf("malformed sha256 file")
	}
	if _, err := hex.DecodeString(fields[0]); err != nil {
		return "", fmt.Errorf("invalid sha256 hex: %w", err)
	}
	return strings.ToLower(fields[0]), nil
}

func downloadFileWithSHA(
	ctx context.Context,
	client *http.Client,
	url, destPath, expectedSHA string,
	onBytes func(done, total int64),
) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download boxlite failed: HTTP %d", resp.StatusCode)
	}
	f, err := os.OpenFile(destPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()

	hasher := sha256.New()
	limited := io.LimitReader(resp.Body, maxBoxLiteArchiveBytes+1)
	buf := make([]byte, 64*1024)
	var written int64
	for {
		n, rErr := limited.Read(buf)
		if n > 0 {
			written += int64(n)
			if written > maxBoxLiteArchiveBytes {
				return fmt.Errorf("boxlite archive exceeds size cap (%d bytes)", maxBoxLiteArchiveBytes)
			}
			if _, wErr := f.Write(buf[:n]); wErr != nil {
				return wErr
			}
			_, _ = hasher.Write(buf[:n])
			if onBytes != nil {
				onBytes(written, resp.ContentLength)
			}
		}
		if rErr == io.EOF {
			break
		}
		if rErr != nil {
			return rErr
		}
	}
	actual := hex.EncodeToString(hasher.Sum(nil))
	if actual != expectedSHA {
		return fmt.Errorf("boxlite sha256 mismatch: got %s, want %s", actual, expectedSHA)
	}
	return nil
}

func extractSafeTarGz(archivePath, destDir string, maxBytes int64) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()

	tr := tar.NewReader(gz)
	var total int64
	cleanRoot := filepath.Clean(destDir) + string(filepath.Separator)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		rel := path.Clean("/" + strings.ReplaceAll(hdr.Name, "\\", "/"))
		rel = strings.TrimPrefix(rel, "/")
		if rel == "" || rel == "." {
			continue
		}
		target := filepath.Join(destDir, filepath.FromSlash(rel))
		if !strings.HasPrefix(filepath.Clean(target)+string(filepath.Separator), cleanRoot) && filepath.Clean(target) != filepath.Clean(destDir) {
			return fmt.Errorf("unsafe archive entry %q", hdr.Name)
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			mode := os.FileMode(hdr.Mode) & 0o755
			if mode == 0 {
				mode = 0o644
			}
			out, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
			if err != nil {
				return err
			}
			n, cErr := io.Copy(out, io.LimitReader(tr, maxBytes-total+1))
			closeErr := out.Close()
			if cErr != nil {
				return cErr
			}
			if closeErr != nil {
				return closeErr
			}
			total += n
			if total > maxBytes {
				return fmt.Errorf("extracted archive exceeds size limit")
			}
		}
	}
	return nil
}

func locateExecutable(root, name string) string {
	var found string
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if d.Name() == name {
			_ = os.Chmod(p, 0o755)
			found = p
			return filepath.SkipAll
		}
		return nil
	})
	return found
}

// ensureMacHypervisorEntitlement checks boxlite binaries for com.apple.security.hypervisor
// and applies an ad-hoc entitlement signature when missing on local macOS installs.
func ensureMacHypervisorEntitlement(dir string) {
	const entitlementPlist = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>com.apple.security.hypervisor</key>
  <true/>
  <key>com.apple.security.cs.disable-library-validation</key>
  <true/>
</dict>
</plist>`

	codesignPath, err := exec.LookPath("codesign")
	if err != nil {
		return
	}
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if d.Name() != "boxlite" && d.Name() != "boxlite-shim" {
			return nil
		}
		out, _ := exec.Command(codesignPath, "-d", "--entitlements", ":-", p).CombinedOutput()
		if strings.Contains(string(out), "com.apple.security.hypervisor") {
			return nil
		}
		plistPath := filepath.Join(dir, ".entitlements.plist")
		if wErr := os.WriteFile(plistPath, []byte(entitlementPlist), 0o600); wErr != nil {
			return nil
		}
		defer os.Remove(plistPath)
		_ = exec.Command(codesignPath, "-s", "-", "--force", "--entitlements", plistPath, p).Run()
		return nil
	})
}
