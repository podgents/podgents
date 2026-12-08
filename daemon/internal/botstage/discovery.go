// Package botstage relays local agent-browser live frames and authorized human takeover inputs
// to the control plane strictly while viewers are connected.
package botstage

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

var validSessionPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)

// DiscoveredSession describes one active local agent-browser session located on disk.
type DiscoveredSession struct {
	SessionName string
	RunDir      string
	Namespace   string
	StreamPort  int
	StreamToken string
	PID         int
	URL         string
	Title       string
	Engine      string
}

// IsValidSessionName guards against path traversal in agent-browser session filenames.
func IsValidSessionName(name string) bool {
	return len(name) > 0 && len(name) <= 64 && validSessionPattern.MatchString(name)
}

// DefaultBrowserRunDirs returns candidate directories where agent-browser writes .stream/.pid/.target files.
func DefaultBrowserRunDirs(homeDir string) []string {
	if homeDir == "" {
		homeDir, _ = os.UserHomeDir()
	}
	seen := map[string]bool{}
	dirs := make([]string, 0, 4)
	add := func(dir string) {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			return
		}
		clean := filepath.Clean(dir)
		if seen[clean] {
			return
		}
		seen[clean] = true
		dirs = append(dirs, clean)
	}
	if sockDir := os.Getenv("AGENT_BROWSER_SOCKET_DIR"); sockDir != "" {
		add(sockDir)
	}
	if ns := strings.TrimSpace(os.Getenv("AGENT_BROWSER_NAMESPACE")); ns != "" && homeDir != "" {
		add(filepath.Join(homeDir, ".agent-browser", "namespaces", ns, "run"))
	}
	if homeDir != "" {
		add(filepath.Join(homeDir, ".agent-browser", "namespaces", "podgents", "run"))
		add(filepath.Join(homeDir, ".agent-browser"))
	}
	return dirs
}

// DiscoverSession locates an active agent-browser session matching sessionName without launching a browser.
// Sessions exposing a live .stream port are preferred over socket/pid-only fallback sessions.
func DiscoverSession(sessionName string, runDirs []string, isPIDAlive func(int) bool) (DiscoveredSession, bool) {
	if !IsValidSessionName(sessionName) {
		return DiscoveredSession{}, false
	}
	if isPIDAlive == nil {
		isPIDAlive = defaultIsPIDAlive
	}
	if len(runDirs) == 0 {
		runDirs = DefaultBrowserRunDirs("")
	}

	var fallback *DiscoveredSession
	for _, dir := range runDirs {
		if dir == "" {
			continue
		}
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			continue
		}
		pidPath := filepath.Join(dir, sessionName+".pid")
		pid := 0
		if rawPID := readTrimmed(pidPath); rawPID != "" {
			parsed, err := strconv.Atoi(rawPID)
			if err != nil || parsed <= 0 || !isPIDAlive(parsed) {
				continue
			}
			pid = parsed
		}

		streamPort := 0
		streamPath := filepath.Join(dir, sessionName+".stream")
		if rawPort := readTrimmed(streamPath); rawPort != "" {
			if p, err := strconv.Atoi(rawPort); err == nil && p >= 1 && p <= 65535 {
				streamPort = p
			}
		}

		sockExists := fileExists(filepath.Join(dir, sessionName+".sock")) || fileExists(filepath.Join(dir, sessionName+".port"))
		if streamPort == 0 && pid == 0 && !sockExists {
			continue
		}

		targetURL := ""
		if targetData, err := os.ReadFile(filepath.Join(dir, sessionName+".target")); err == nil {
			var parsed map[string]any
			if json.Unmarshal(targetData, &parsed) == nil {
				if u, ok := parsed["url"].(string); ok {
					targetURL = strings.TrimSpace(u)
				}
			}
		}
		engine := readTrimmed(filepath.Join(dir, sessionName+".engine"))
		cand := DiscoveredSession{
			SessionName: sessionName,
			RunDir:      dir,
			Namespace:   inferNamespaceFromDir(dir),
			StreamPort:  streamPort,
			PID:         pid,
			URL:         targetURL,
			Title:       FormatBrowserTitle(targetURL, sessionName),
			Engine:      engine,
		}
		if streamPort > 0 {
			return cand, true
		}
		if fallback == nil {
			cp := cand
			fallback = &cp
		}
	}
	if fallback != nil {
		return *fallback, true
	}
	return DiscoveredSession{}, false
}

// FormatBrowserTitle derives a compact hostname label from url, falling back to sessionName.
func FormatBrowserTitle(rawURL, sessionName string) string {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed != "" && trimmed != "about:blank" {
		if parsed, err := url.Parse(trimmed); err == nil && parsed.Hostname() != "" {
			return strings.TrimPrefix(strings.ToLower(parsed.Hostname()), "www.")
		}
	}
	return sessionName
}

func inferNamespaceFromDir(dir string) string {
	clean := filepath.Clean(dir)
	if filepath.Base(clean) != "run" {
		return ""
	}
	nsDir := filepath.Dir(clean)
	if filepath.Base(filepath.Dir(nsDir)) != "namespaces" {
		return ""
	}
	ns := filepath.Base(nsDir)
	if IsValidSessionName(ns) {
		return ns
	}
	return ""
}

func readTrimmed(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
