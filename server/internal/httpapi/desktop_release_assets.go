package httpapi

import (
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
)

var desktopAssetVersionPattern = regexp.MustCompile(`(?i)^podgents-(\d+\.\d+\.\d+(?:-\d+)?)-`)

// buildDesktopReleaseResponse extracts directly downloadable desktop packages from a GitHub release.
func buildDesktopReleaseResponse(repo string, release githubLatestRelease) desktopReleaseResponse {
	type candidate struct {
		pkg      desktopPackage
		priority int
	}
	bestByKey := map[string]candidate{}
	detectedVersion := ""

	for _, asset := range release.Assets {
		pkg, priority, ok := classifyDesktopAsset(asset)
		if !ok {
			continue
		}
		if detectedVersion == "" {
			if m := desktopAssetVersionPattern.FindStringSubmatch(asset.Name); len(m) == 2 {
				detectedVersion = m[1]
			}
		}
		key := pkg.Platform + "/" + pkg.Arch
		if prev, exists := bestByKey[key]; !exists || priority > prev.priority {
			bestByKey[key] = candidate{pkg: pkg, priority: priority}
		}
	}

	packages := make([]desktopPackage, 0, len(bestByKey))
	hasMacOS := false
	for _, item := range bestByKey {
		if item.pkg.Platform == "macos" {
			hasMacOS = true
		}
		packages = append(packages, item.pkg)
	}

	sort.Slice(packages, func(i, j int) bool {
		if pi, pj := platformRank(packages[i].Platform), platformRank(packages[j].Platform); pi != pj {
			return pi < pj
		}
		if ai, aj := archRank(packages[i].Platform, packages[i].Arch), archRank(packages[j].Platform, packages[j].Arch); ai != aj {
			return ai < aj
		}
		return packages[i].Filename < packages[j].Filename
	})

	version := firstNonEmpty(detectedVersion, strings.TrimPrefix(strings.TrimSpace(release.TagName), "v"))
	result := desktopReleaseResponse{
		Version:     version,
		Tag:         strings.TrimSpace(release.TagName),
		PublishedAt: strings.TrimSpace(release.PublishedAt),
		Source:      "github",
		Repo:        repo,
		Packages:    packages,
	}
	if !hasMacOS {
		result.MacOSCommand = buildMacOSSourceInstallCommand(repo)
	}
	return result
}

func classifyDesktopAsset(asset githubLatestReleaseAsset) (desktopPackage, int, bool) {
	name := strings.TrimSpace(asset.Name)
	downloadURL := strings.TrimSpace(asset.BrowserDownloadURL)
	if name == "" || downloadURL == "" {
		return desktopPackage{}, 0, false
	}
	parsed, err := url.Parse(downloadURL)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
		return desktopPackage{}, 0, false
	}

	lower := strings.ToLower(name)
	for _, ignoredSuffix := range []string{".blockmap", ".yml", ".yaml", ".json", ".txt", ".sig", ".asc", ".sha256", ".tar.gz", ".sh"} {
		if strings.HasSuffix(lower, ignoredSuffix) {
			return desktopPackage{}, 0, false
		}
	}

	var platform, format string
	var priority int
	switch {
	case strings.HasSuffix(lower, ".dmg"):
		platform, format, priority = "macos", "dmg", 2
	case strings.HasSuffix(lower, ".zip") && (strings.Contains(lower, "-mac-") || strings.Contains(lower, "-darwin-")):
		platform, format, priority = "macos", "zip", 1
	case strings.HasSuffix(lower, ".exe"):
		platform, format, priority = "windows", "exe", 2
	case strings.HasSuffix(lower, ".msi"):
		platform, format, priority = "windows", "msi", 1
	case strings.HasSuffix(lower, ".appimage"):
		platform, format, priority = "linux", "AppImage", 3
	case strings.HasSuffix(lower, ".deb"):
		platform, format, priority = "linux", "deb", 2
	case strings.HasSuffix(lower, ".rpm"):
		platform, format, priority = "linux", "rpm", 1
	default:
		return desktopPackage{}, 0, false
	}

	return desktopPackage{
		Platform:    platform,
		Arch:        detectAssetArch(lower, platform),
		Format:      format,
		Filename:    name,
		Size:        asset.Size,
		DownloadURL: downloadURL,
	}, priority, true
}

func detectAssetArch(lowerName, platform string) string {
	switch {
	case strings.Contains(lowerName, "universal"):
		return "universal"
	case strings.Contains(lowerName, "arm64") || strings.Contains(lowerName, "aarch64"):
		return "arm64"
	case strings.Contains(lowerName, "x86_64") || strings.Contains(lowerName, "amd64") || strings.Contains(lowerName, "x64"):
		return "x64"
	case platform == "macos":
		return "arm64"
	default:
		return "x64"
	}
}

func platformRank(platform string) int {
	switch platform {
	case "macos":
		return 0
	case "windows":
		return 1
	case "linux":
		return 2
	default:
		return 3
	}
}

func archRank(platform, arch string) int {
	if platform == "macos" {
		switch arch {
		case "arm64":
			return 0
		case "universal":
			return 1
		case "x64":
			return 2
		default:
			return 3
		}
	}
	switch arch {
	case "x64":
		return 0
	case "arm64":
		return 1
	default:
		return 2
	}
}

// parseGitHubReleasesRepo extracts "owner/repo" from a GitHub releases URL.
func parseGitHubReleasesRepo(rawURL string) (string, bool) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || !strings.EqualFold(parsed.Host, "github.com") {
		return "", false
	}
	parts := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	if len(parts) < 3 || !strings.EqualFold(parts[2], "releases") {
		return "", false
	}
	owner, repo := strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
	if owner == "" || repo == "" || strings.Contains(owner, "..") || strings.Contains(repo, "..") {
		return "", false
	}
	return owner + "/" + repo, true
}

// buildMacOSSourceInstallCommand returns the local build-and-install command for macOS when no packaged binary is published.
func buildMacOSSourceInstallCommand(repo string) string {
	parts := strings.Split(strings.TrimSpace(repo), "/")
	dir := "podgents"
	if len(parts) == 2 && parts[1] != "" {
		dir = parts[1]
	}
	return fmt.Sprintf("git clone https://github.com/%s.git\ncd %s\n./scripts/update-desktop.sh --no-pull", repo, dir)
}
