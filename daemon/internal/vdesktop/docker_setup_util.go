package vdesktop

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
)

// compareSemver compares numeric major.minor.patch prefixes of Docker version strings.
func compareSemver(a, b string) int {
	pa := parseVersionTuple(a)
	pb := parseVersionTuple(b)
	for i := 0; i < 3; i++ {
		if pa[i] < pb[i] {
			return -1
		}
		if pa[i] > pb[i] {
			return 1
		}
	}
	return 0
}

func parseVersionTuple(raw string) [3]int {
	cleaned := strings.TrimPrefix(strings.TrimSpace(raw), "v")
	if cut := strings.IndexAny(cleaned, "-+ "); cut >= 0 {
		cleaned = cleaned[:cut]
	}
	parts := strings.Split(cleaned, ".")
	var out [3]int
	for i := 0; i < 3 && i < len(parts); i++ {
		n, err := strconv.Atoi(parts[i])
		if err == nil && n >= 0 {
			out[i] = n
		}
	}
	return out
}

// decodeWSLOutput normalizes UTF-16LE (common on older Windows inbox wsl.exe) or UTF-8 bytes into plain text.
func decodeWSLOutput(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	hasBOM := len(raw) >= 2 && raw[0] == 0xFF && raw[1] == 0xFE
	nulCount := bytes.Count(raw, []byte{0})
	if hasBOM || (len(raw) >= 4 && nulCount*4 >= len(raw)) {
		data := raw
		if hasBOM {
			data = data[2:]
		}
		if len(data)%2 == 1 {
			data = data[:len(data)-1]
		}
		u16 := make([]uint16, len(data)/2)
		for i := range u16 {
			u16[i] = binary.LittleEndian.Uint16(data[i*2:])
		}
		return strings.TrimSpace(strings.ReplaceAll(string(utf16.Decode(u16)), "\x00", ""))
	}
	return strings.TrimSpace(strings.TrimPrefix(string(raw), "\uFEFF"))
}

// parseWSLDefaultVersion extracts the WSL default version (1 or 2) independently of Windows UI locale.
func parseWSLDefaultVersion(text string) int {
	for _, line := range strings.Split(text, "\n") {
		l := strings.TrimSpace(line)
		if l == "" {
			continue
		}
		_, after, ok := strings.Cut(l, ":")
		if !ok {
			_, after, ok = strings.Cut(l, "：")
		}
		if !ok {
			continue
		}
		val := strings.TrimSpace(after)
		if val == "2" {
			return 2
		}
		if val == "1" {
			return 1
		}
	}
	return 0
}

func parseDockerInfoJSON(raw []byte) (dockerInfoSnapshot, bool) {
	trimmed := strings.TrimSpace(strings.TrimPrefix(string(raw), "\uFEFF"))
	start := strings.IndexByte(trimmed, '{')
	end := strings.LastIndexByte(trimmed, '}')
	if start < 0 || end <= start {
		return dockerInfoSnapshot{}, false
	}
	var snap dockerInfoSnapshot
	if err := json.Unmarshal([]byte(trimmed[start:end+1]), &snap); err != nil {
		return dockerInfoSnapshot{}, false
	}
	return snap, snap.ServerVersion != "" || snap.OSType != "" || snap.NCPU > 0 || snap.SwapLimit != nil || len(snap.ServerErrors) > 0
}

func isDockerPermissionError(text string) bool {
	lower := strings.ToLower(text)
	return strings.Contains(lower, "access is denied") ||
		strings.Contains(lower, "permission denied") ||
		strings.Contains(lower, "got permission denied") ||
		strings.Contains(lower, "docker-users") ||
		strings.Contains(text, "拒绝访问")
}

func isWinUACCancelExitCode(code int) bool {
	u := uint32(code)
	return u == winExitUserCancelled || u == winHResultUserCancelled
}

func isDockerWSLError(text string) bool {
	lower := strings.ToLower(text)
	return strings.Contains(lower, "0x800701bc") ||
		strings.Contains(lower, "wsl 2 installation is incomplete") ||
		strings.Contains(lower, "wsl2 is not supported") ||
		strings.Contains(lower, "wsl distro")
}

func dockerDaemonConfigCandidates(goos string, h dockerHost) []string {
	var paths []string
	if home := strings.TrimSpace(h.UserHomeDir()); home != "" {
		paths = append(paths, filepath.Join(home, ".docker", "daemon.json"))
	}
	if goos == "windows" {
		if pd := strings.TrimSpace(h.ProgramDataDir()); pd != "" {
			paths = append(paths, filepath.Join(pd, "docker", "config", "daemon.json"))
		}
	}
	return paths
}

// findCorruptDockerDaemonJSON reports the first existing daemon.json that has a UTF-8 BOM or invalid JSON syntax.
func findCorruptDockerDaemonJSON(paths []string) string {
	for _, p := range paths {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		if len(bytes.TrimSpace(raw)) == 0 {
			continue
		}
		// Docker Engine rejects UTF-8 BOM written by Windows Notepad/PowerShell.
		if bytes.HasPrefix(raw, utf8BOM) {
			return p
		}
		var obj map[string]any
		if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
			return p
		}
	}
	return ""
}

// repairDockerDaemonJSON strips a UTF-8 BOM when the remaining JSON is valid, or backs up invalid
// content and writes an empty JSON object so Docker Engine can start cleanly.
func repairDockerDaemonJSON(path string, now time.Time) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	backup := fmt.Sprintf("%s.bak.%s", path, now.UTC().Format("20060102-150405"))
	if err := os.WriteFile(backup, raw, 0o600); err != nil {
		return "", fmt.Errorf("backup daemon.json: %w", err)
	}
	replacement := []byte("{}\n")
	if bytes.HasPrefix(raw, utf8BOM) {
		stripped := bytes.TrimPrefix(raw, utf8BOM)
		var obj map[string]any
		if json.Unmarshal(stripped, &obj) == nil && obj != nil {
			replacement = stripped
		}
	}
	if err := os.WriteFile(path, replacement, 0o600); err != nil {
		return backup, fmt.Errorf("rewrite daemon.json: %w", err)
	}
	return backup, nil
}

func windowsDockerInstallerURL(goarch, override string) (string, error) {
	if trimmed := strings.TrimSpace(override); trimmed != "" {
		u, err := url.Parse(trimmed)
		if err != nil || (u.Scheme != "https" && !isLoopbackHTTP(u)) {
			return "", fmt.Errorf("invalid docker installer URL %q", trimmed)
		}
		return trimmed, nil
	}
	if envURL := strings.TrimSpace(os.Getenv("PODGENTS_DOCKER_INSTALLER_URL")); envURL != "" {
		u, err := url.Parse(envURL)
		if err != nil || u.Scheme != "https" {
			return "", fmt.Errorf("invalid PODGENTS_DOCKER_INSTALLER_URL %q (https required)", envURL)
		}
		return envURL, nil
	}
	switch goarch {
	case "amd64":
		return "https://desktop.docker.com/win/main/amd64/Docker%20Desktop%20Installer.exe", nil
	case "arm64":
		return "https://desktop.docker.com/win/main/arm64/Docker%20Desktop%20Installer.exe", nil
	default:
		return "", fmt.Errorf("unsupported Windows architecture %q", goarch)
	}
}

func isLoopbackHTTP(u *url.URL) bool {
	if u.Scheme != "http" {
		return false
	}
	host := u.Hostname()
	return host == "127.0.0.1" || host == "localhost" || host == "::1"
}

func downloadInstaller(
	ctx context.Context,
	client *http.Client,
	rawURL, destPath string,
	onBytes func(done, total int64),
) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d downloading Docker Desktop installer", resp.StatusCode)
	}
	f, err := os.OpenFile(destPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()

	limited := io.LimitReader(resp.Body, maxDockerInstallerBytes+1)
	buf := make([]byte, 128*1024)
	var written int64
	for {
		n, rErr := limited.Read(buf)
		if n > 0 {
			written += int64(n)
			if written > maxDockerInstallerBytes {
				return fmt.Errorf("docker installer exceeds %d byte cap", maxDockerInstallerBytes)
			}
			if _, wErr := f.Write(buf[:n]); wErr != nil {
				return wErr
			}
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
	return f.Close()
}
