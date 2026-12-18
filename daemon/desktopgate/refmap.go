package desktopgate

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// ResolveRefTarget fills missing AppName/WindowTitle from an agent-desktop snapshot refmap on disk.
func ResolveRefTarget(analysis *CommandAnalysis, getenv func(string) string) {
	if analysis == nil || analysis.SnapshotID == "" {
		return
	}
	if analysis.AppName != "" && analysis.WindowTitle != "" {
		return
	}
	if getenv == nil {
		getenv = os.Getenv
	}
	home := strings.TrimSpace(getenv("AGENT_DESKTOP_HOME"))
	if home == "" {
		if userHome, err := os.UserHomeDir(); err == nil {
			home = filepath.Join(userHome, ".agent-desktop")
		}
	}
	if home == "" {
		return
	}
	sessionsRoot := filepath.Join(home, "sessions")
	var candidatePaths []string
	if isSafeIdentifier(analysis.SessionID) {
		candidatePaths = append(candidatePaths, filepath.Join(sessionsRoot, analysis.SessionID, "snapshots", analysis.SnapshotID, "refmap.json"))
	} else if entries, err := os.ReadDir(sessionsRoot); err == nil {
		for _, entry := range entries {
			if !entry.IsDir() || !isSafeIdentifier(entry.Name()) {
				continue
			}
			candidatePaths = append(candidatePaths, filepath.Join(sessionsRoot, entry.Name(), "snapshots", analysis.SnapshotID, "refmap.json"))
		}
	}
	for _, refmapPath := range candidatePaths {
		app, title := readRefmapTarget(refmapPath, analysis.Ref)
		if app != "" || title != "" {
			if analysis.AppName == "" && app != "" {
				analysis.AppName = app
			}
			if analysis.WindowTitle == "" && title != "" {
				analysis.WindowTitle = title
			}
			return
		}
	}
}

func readRefmapTarget(refmapPath, ref string) (string, string) {
	info, err := os.Stat(refmapPath)
	if err != nil || info.IsDir() || info.Size() <= 0 || info.Size() > maxRefmapBytes {
		return "", ""
	}
	raw, err := os.ReadFile(refmapPath)
	if err != nil {
		return "", ""
	}
	var doc struct {
		Inner map[string]struct {
			SourceApp         string `json:"source_app"`
			SourceWindowTitle string `json:"source_window_title"`
			SourceSurface     string `json:"source_surface"`
		} `json:"inner"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil || len(doc.Inner) == 0 {
		return "", ""
	}
	clean := func(s string) string {
		s = strings.TrimSpace(s)
		if s == "" || strings.EqualFold(s, "[redacted]") {
			return ""
		}
		return s
	}
	if ref != "" {
		if entry, ok := doc.Inner[ref]; ok {
			if app, title := clean(entry.SourceApp), clean(entry.SourceWindowTitle); app != "" || title != "" {
				return app, title
			}
		}
		if trimmed := strings.TrimPrefix(ref, "@"); trimmed != ref {
			if entry, ok := doc.Inner[trimmed]; ok {
				if app, title := clean(entry.SourceApp), clean(entry.SourceWindowTitle); app != "" || title != "" {
					return app, title
				}
			}
		}
	}
	var app, title, fallbackApp string
	for _, entry := range doc.Inner {
		eApp := clean(entry.SourceApp)
		eTitle := clean(entry.SourceWindowTitle)
		surface := strings.ToLower(strings.TrimSpace(entry.SourceSurface))
		if surface != "menu" && surface != "menubar" && surface != "popover" && surface != "notification" && surface != "system" {
			if eApp != "" && (app == "" || (eTitle != "" && title == "")) {
				app = eApp
			}
			if eTitle != "" && title == "" {
				title = eTitle
			}
			if app != "" && title != "" {
				return app, title
			}
		} else if fallbackApp == "" && eApp != "" {
			fallbackApp = eApp
		}
	}
	if app == "" {
		app = fallbackApp
	}
	return app, title
}
