package selfupdate

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// maxArtifactBytes is the hard limit for a single artifact: artifacts are compressed binaries, normally far smaller.
// The limit only guards against an infinite stream; it is not used for business decisions.
const maxArtifactBytes = 512 << 20

// Artifact is an artifact reference issued by the control plane. The URL may only come from the control plane and cannot be overridden externally.
type Artifact struct {
	Version string
	SHA256  string
	URL     string
	Size    int64
	// Token is the machine credential used for downloads; kept in local memory only, never written to disk or logs.
	Token string
}

// versionDirName is the on-disk directory name: a readable version plus hash prefix, human-checkable without memorizing hashes.
func versionDirName(artifact Artifact) string {
	short := artifact.SHA256
	if len(short) > 12 {
		short = short[:12]
	}
	if short == "" {
		short = "nosha"
	}
	return NormalizeVersionName(artifact.Version) + "-" + short
}

// stage downloads and verifies an artifact and returns the path of an executable binary.
//
// The order is fixed: size → sha256 → unpack (single podgents file only) → version probe.
// The probe runs last because "file written correctly but not the target version" can only be caught by probing.
func (c *Controller) stage(ctx context.Context, artifact Artifact) (string, string, error) {
	if artifact.Version == "" || artifact.SHA256 == "" || artifact.URL == "" {
		return "", CodeArtifactUnavailable, errors.New("artifact reference is incomplete")
	}
	if IsBlocked(c.opts.StatePath, artifact.SHA256) {
		return "", CodeArtifactQuarantine, fmt.Errorf("artifact %s is quarantined", artifact.SHA256)
	}
	dir := filepath.Join(c.versionsDir(), versionDirName(artifact))
	binaryPath := filepath.Join(dir, "podgents")
	metaPath := filepath.Join(dir, "meta.json")
	if meta, err := readMeta(metaPath); err == nil && meta.SHA256 == artifact.SHA256 && isExecutable(binaryPath) {
		// Already downloaded and verified: reuse it to save traffic and avoid rewriting the disk.
		return binaryPath, "", nil
	}

	c.setPhase(PhaseDownload, artifact.Version, "")
	if err := os.MkdirAll(c.tempDir(), 0o700); err != nil {
		return "", CodePermissionDenied, fmt.Errorf("create update temp dir: %w", err)
	}
	archivePath := filepath.Join(c.tempDir(), versionDirName(artifact)+".tar.gz")
	defer func() { _ = os.Remove(archivePath) }()
	if err := c.download(ctx, artifact, archivePath); err != nil {
		return "", classifyError(err, CodeDownloadFailed), err
	}

	c.setPhase(PhaseVerifying, artifact.Version, "")
	if err := verifyFile(archivePath, artifact.SHA256, artifact.Size); err != nil {
		return "", classifyError(err, CodeChecksumMismatch), err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", CodePermissionDenied, fmt.Errorf("create version dir: %w", err)
	}
	tempBinary := binaryPath + ".tmp"
	if err := extractBinary(archivePath, tempBinary); err != nil {
		return "", classifyError(err, CodeUnpackFailed), err
	}
	if err := os.Chmod(tempBinary, 0o755); err != nil {
		return "", CodePermissionDenied, fmt.Errorf("chmod staged binary: %w", err)
	}
	if err := os.Rename(tempBinary, binaryPath); err != nil {
		_ = os.Remove(tempBinary)
		return "", CodeActivateFailed, fmt.Errorf("move staged binary into place: %w", err)
	}

	probeCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	probed, probeErr := c.probeVersion(probeCtx, binaryPath)
	cancel()
	if probeErr != nil || probed != artifact.Version {
		// Quarantine the failed hash: the same artifact is no longer auto-downloaded or restarted; a new version or manual check is required.
		_ = Block(c.opts.StatePath, artifact.SHA256)
		_ = os.Remove(binaryPath)
		if probeErr != nil {
			return "", CodeProbeMismatch, fmt.Errorf("probe staged binary: %w", probeErr)
		}
		return "", CodeProbeMismatch, fmt.Errorf("staged binary reports %q, expected %q", probed, artifact.Version)
	}
	if err := writeMeta(metaPath, artifactMeta{
		Version: artifact.Version, SHA256: artifact.SHA256, InstalledAt: time.Now().UTC(),
	}); err != nil {
		return "", CodeActivateFailed, fmt.Errorf("write artifact metadata: %w", err)
	}
	return binaryPath, "", nil
}

type artifactMeta struct {
	Version     string    `json:"version"`
	SHA256      string    `json:"sha256"`
	InstalledAt time.Time `json:"installed_at"`
}

func readMeta(path string) (artifactMeta, error) {
	var meta artifactMeta
	data, err := os.ReadFile(path)
	if err != nil {
		return meta, err
	}
	err = json.Unmarshal(data, &meta)
	return meta, err
}

func writeMeta(path string, meta artifactMeta) error {
	data, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	temp := path + ".tmp"
	if err := os.WriteFile(temp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(temp, path)
}

// download fetches the artifact with the machine credential and limits the size while writing.
func (c *Controller) download(ctx context.Context, artifact Artifact, dest string) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, artifact.URL, nil)
	if err != nil {
		return err
	}
	request.Header.Set("Accept", "application/gzip")
	switch {
	case artifact.Token != "":
		request.Header.Set("Authorization", "Bearer "+artifact.Token)
	case c.opts.MachineToken != "":
		request.Header.Set("Authorization", "Bearer "+c.opts.MachineToken)
	}
	client := c.opts.HTTP
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Minute}
	}
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("download artifact: HTTP %d", response.StatusCode)
	}
	file, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	limit := int64(maxArtifactBytes)
	if artifact.Size > 0 {
		limit = artifact.Size + 1
	}
	written, err := io.Copy(file, io.LimitReader(response.Body, limit))
	if err != nil {
		return err
	}
	if artifact.Size > 0 && written != artifact.Size {
		return fmt.Errorf("download artifact: got %d bytes, expected %d", written, artifact.Size)
	}
	return file.Sync()
}

func verifyFile(path, expected string, expectedSize int64) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	hasher := sha256.New()
	size, err := io.Copy(hasher, file)
	if err != nil {
		return err
	}
	if expectedSize > 0 && size != expectedSize {
		return fmt.Errorf("artifact size mismatch: got %d, expected %d", size, expectedSize)
	}
	actual := hex.EncodeToString(hasher.Sum(nil))
	if !strings.EqualFold(actual, expected) {
		return fmt.Errorf("artifact checksum mismatch: got %s, expected %s", actual, expected)
	}
	return nil
}

// extractBinary extracts the single podgents file from a tar.gz.
//
// Only regular files with the exact target name are accepted: no symlinks, device files, or path traversal,
// so the extracted file cannot be something other than the artifact.
func extractBinary(archivePath, dest string) error {
	file, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	gzipReader, err := gzip.NewReader(file)
	if err != nil {
		return err
	}
	defer func() { _ = gzipReader.Close() }()
	reader := tar.NewReader(gzipReader)
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return errors.New("artifact has no podgents binary")
		}
		if err != nil {
			return err
		}
		name := filepath.Base(header.Name)
		if name != "podgents" || header.Typeflag != tar.TypeReg {
			continue
		}
		out, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o700)
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, io.LimitReader(reader, maxArtifactBytes)); err != nil {
			_ = out.Close()
			return err
		}
		if err := out.Sync(); err != nil {
			_ = out.Close()
			return err
		}
		return out.Close()
	}
}

// probeVersion runs `<binary> daemon version` and reads the version.
// A probe failure is not treated as a "version change": it more likely means the file is incomplete or busy.
func (c *Controller) probeVersion(ctx context.Context, path string) (string, error) {
	if c.opts.ProbeVersion != nil {
		return c.opts.ProbeVersion(ctx, path)
	}
	command := exec.CommandContext(ctx, path, "daemon", "version")
	command.WaitDelay = 2 * time.Second
	output, err := command.Output()
	if err != nil {
		return "", err
	}
	var payload struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(output, &payload); err != nil {
		return "", fmt.Errorf("decode version output: %w", err)
	}
	if payload.Version == "" {
		return "", errors.New("version output has no version field")
	}
	return payload.Version, nil
}

// classifyError maps underlying errors to stable error codes; pages render codes rather than upstream diagnostics.
func classifyError(err error, fallback string) string {
	if err == nil {
		return ""
	}
	message := strings.ToLower(err.Error())
	switch {
	case strings.Contains(message, "no space left"), strings.Contains(message, "disk full"):
		return CodeDiskFull
	case strings.Contains(message, "permission denied"):
		return CodePermissionDenied
	case strings.Contains(message, "checksum mismatch"), strings.Contains(message, "size mismatch"):
		return CodeChecksumMismatch
	case strings.Contains(message, "quarantined"):
		return CodeArtifactQuarantine
	default:
		return fallback
	}
}

// collectGarbage removes unreferenced old versions, keeping keep copies (including current/previous/pending).
func (c *Controller) collectGarbage(keep int) {
	if keep <= 0 {
		return
	}
	entries, err := os.ReadDir(c.versionsDir())
	if err != nil {
		return
	}
	state, err := LoadState(c.opts.StatePath)
	if err != nil {
		return
	}
	protected := map[string]bool{}
	for _, path := range []string{state.Current, state.Previous, pendingPath(state)} {
		if path != "" {
			protected[filepath.Dir(path)] = true
		}
	}
	type candidate struct {
		path    string
		modTime time.Time
	}
	candidates := make([]candidate, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		full := filepath.Join(c.versionsDir(), entry.Name())
		if protected[full] {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		candidates = append(candidates, candidate{path: full, modTime: info.ModTime()})
	}
	sort.Slice(candidates, func(i, j int) bool { return candidates[i].modTime.After(candidates[j].modTime) })
	// Among unprotected candidates, keep the newest keep-1 as room for manual rollback.
	allowed := keep - 1
	if allowed < 0 {
		allowed = 0
	}
	for index, item := range candidates {
		if index < allowed {
			continue
		}
		_ = os.RemoveAll(item.path)
	}
}

func pendingPath(state State) string {
	if state.Pending == nil {
		return ""
	}
	return state.Pending.Path
}
