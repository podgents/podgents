package httpapi

import (
	"testing"

	"github.com/podgents/podgents/server/internal/config"
)

// The runtime switch must be readable without authentication so an operator can check it from
// /api/v1/meta during onboarding instead of discovering it from an Agent failure.
func TestMetaAdvertisesOfficialRuntime(t *testing.T) {
	cfg := config.Default()
	cfg.OfficialRuntime.Enabled = true
	if !featureFlags(cfg)["official_runtime"] {
		t.Fatal("meta must advertise the enabled official runtime")
	}
	cfg.OfficialRuntime.Enabled = false
	if featureFlags(cfg)["official_runtime"] {
		t.Fatal("a disabled official runtime must not be advertised")
	}
}

// The desktop download entry is an operator-provided link; the instance never serves updates itself.
func TestMetaAdvertisesDesktopDownload(t *testing.T) {
	cfg := config.Default()
	cfg.Desktop.DownloadURL = "https://downloads.example.com/podgents/"
	if got := instanceMeta(cfg, "0.1.0").DesktopDownloadURL; got != cfg.Desktop.DownloadURL {
		t.Fatalf("desktop download = %q, want %q", got, cfg.Desktop.DownloadURL)
	}
	cfg.Desktop.DownloadURL = ""
	if got := instanceMeta(cfg, "0.1.0").DesktopDownloadURL; got != "" {
		t.Fatalf("empty desktop download must stay empty, got %q", got)
	}
}

// The desktop version pinned in the repository is part of the instance metadata so a client
// that cannot update itself in place can tell whether a newer build exists.
func TestMetaReportsDesktopVersion(t *testing.T) {
	cfg := config.Default()
	cfg.Artifacts.DesktopVersion = "0.1.2-0"
	if got := instanceMeta(cfg, "0.1.0").DesktopVersion; got != cfg.Artifacts.DesktopVersion {
		t.Fatalf("desktop version = %q, want %q", got, cfg.Artifacts.DesktopVersion)
	}
	cfg.Artifacts.DesktopVersion = ""
	if got := instanceMeta(cfg, "0.1.0").DesktopVersion; got != "" {
		t.Fatalf("empty desktop version must stay empty, got %q", got)
	}
}

// The running build version is part of the instance metadata so operators can verify a deployment
// without shell access.
func TestMetaReportsVersion(t *testing.T) {
	if got := instanceMeta(config.Default(), "0.1.0").Version; got != "0.1.0" {
		t.Fatalf("meta version = %q, want 0.1.0", got)
	}
}

// Operator-configured ICP filing info is exposed via /api/v1/meta for rendering in the website footer.
func TestMetaAdvertisesICP(t *testing.T) {
	cfg := config.Default()
	cfg.Site.ICPNumber = " 浙ICP备2026000001号 "
	cfg.Site.ICPURL = " https://beian.miit.gov.cn/ "
	meta := instanceMeta(cfg, "0.1.0")
	if meta.ICPNumber != "浙ICP备2026000001号" || meta.ICPURL != "https://beian.miit.gov.cn/" {
		t.Fatalf("meta icp = (%q, %q)", meta.ICPNumber, meta.ICPURL)
	}
	cfg.Site.ICPNumber = ""
	cfg.Site.ICPURL = ""
	empty := instanceMeta(cfg, "0.1.0")
	if empty.ICPNumber != "" || empty.ICPURL != "" {
		t.Fatalf("empty icp must stay empty, got (%q, %q)", empty.ICPNumber, empty.ICPURL)
	}
}

// /api/v1/meta advertises the recommended virtual desktop OCI image and selectable tags so clients
// can detect updates without hardcoding repository versions.
func TestMetaReportsVirtualDesktopImage(t *testing.T) {
	def := instanceMeta(config.Default(), "0.1.0")
	if def.VirtualDesktop == nil || def.VirtualDesktop.RecommendedTag == "" || def.VirtualDesktop.RecommendedImage == "" {
		t.Fatalf("expected default virtual_desktop meta, got %+v", def.VirtualDesktop)
	}

	cfg := config.Default()
	cfg.Artifacts.VDesktopImageRepository = "registry.example.com/podgents-vdesktop"
	cfg.Artifacts.VDesktopImageTag = "0.2.0"
	cfg.Artifacts.VDesktopImageTags = []string{"0.2.0", "0.1.5", "0.1.0"}
	meta := instanceMeta(cfg, "0.1.0")
	if meta.VirtualDesktop == nil {
		t.Fatal("expected virtual_desktop meta")
	}
	if meta.VirtualDesktop.RecommendedTag != "0.2.0" ||
		meta.VirtualDesktop.RecommendedImage != "registry.example.com/podgents-vdesktop:0.2.0" {
		t.Fatalf("unexpected virtual_desktop meta: %+v", meta.VirtualDesktop)
	}
	if len(meta.VirtualDesktop.AvailableTags) != 3 || meta.VirtualDesktop.AvailableTags[1] != "0.1.5" {
		t.Fatalf("unexpected available_tags: %+v", meta.VirtualDesktop.AvailableTags)
	}
}
