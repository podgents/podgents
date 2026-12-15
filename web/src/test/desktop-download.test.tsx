import { afterEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";

import { DesktopDownloadModal } from "@/components/shell/DesktopDownloadModal";
import { ToastProvider } from "@/components/ui/toast";
import { detectSystemAsync, detectSystemSync, pickRecommendedPackage } from "@/lib/desktopPlatform";
import { clearDesktopReleaseCache, type DesktopRelease } from "@/lib/desktopRelease";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";

const RELEASE_NO_MAC: DesktopRelease = {
  version: "0.1.0-6",
  tag: "v0.1.0.6",
  source: "github",
  repo: "podgents/podgents",
  packages: [
    {
      platform: "windows",
      arch: "x64",
      format: "exe",
      filename: "PodGents-0.1.0-6-win-x64.exe",
      size: 145693612,
      download_url: "https://github.com/podgents/podgents/releases/download/v0.1.0.6/PodGents-0.1.0-6-win-x64.exe",
    },
    {
      platform: "linux",
      arch: "x64",
      format: "AppImage",
      filename: "PodGents-0.1.0-6-linux-x86_64.AppImage",
      size: 159801444,
      download_url: "https://github.com/podgents/podgents/releases/download/v0.1.0.6/PodGents-0.1.0-6-linux-x86_64.AppImage",
    },
    {
      platform: "linux",
      arch: "arm64",
      format: "AppImage",
      filename: "PodGents-0.1.0-6-linux-arm64.AppImage",
      size: 158854702,
      download_url: "https://github.com/podgents/podgents/releases/download/v0.1.0.6/PodGents-0.1.0-6-linux-arm64.AppImage",
    },
  ],
  macos_command: "git clone https://github.com/podgents/podgents.git\ncd podgents\n./scripts/update-desktop.sh --no-pull",
};

const RELEASE_WITH_MAC: DesktopRelease = {
  version: "0.2.0-1",
  tag: "v0.2.0.1",
  source: "github",
  repo: "podgents/podgents",
  packages: [
    {
      platform: "macos",
      arch: "arm64",
      format: "dmg",
      filename: "PodGents-0.2.0-1-mac-arm64.dmg",
      size: 132000000,
      download_url: "https://github.com/podgents/podgents/releases/download/v0.2.0.1/PodGents-0.2.0-1-mac-arm64.dmg",
    },
    ...RELEASE_NO_MAC.packages,
  ],
};

function jsonResponse(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

function renderModal(props: React.ComponentProps<typeof DesktopDownloadModal>) {
  return render(
    <PreferencesProvider>
      <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
        <ToastProvider>
          <DesktopDownloadModal {...props} />
        </ToastProvider>
      </I18nProvider>
    </PreferencesProvider>,
  );
}

afterEach(() => {
  clearDesktopReleaseCache();
  vi.unstubAllGlobals();
});

describe("desktopPlatform detection", () => {
  it("identifies macOS, Windows, Linux, and excludes mobile devices", () => {
    expect(detectSystemSync({ platform: "MacIntel", userAgent: "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)" })).toEqual({
      os: "macos",
      arch: null,
    });
    expect(detectSystemSync({ platform: "Win32", userAgent: "Mozilla/5.0 (Windows NT 10.0; Win64; x64)" })).toEqual({
      os: "windows",
      arch: "x64",
    });
    expect(detectSystemSync({ platform: "Linux aarch64", userAgent: "Mozilla/5.0 (X11; Linux aarch64)" })).toEqual({
      os: "linux",
      arch: "arm64",
    });
    expect(detectSystemSync({ platform: "MacIntel", maxTouchPoints: 5, userAgent: "Mozilla/5.0 (Macintosh)" })).toEqual({
      os: "unknown",
      arch: null,
    });
    expect(detectSystemSync({ platform: "Linux armv8l", userAgent: "Mozilla/5.0 (Linux; Android 14)" })).toEqual({
      os: "unknown",
      arch: null,
    });
  });

  it("refines architecture via Chromium high-entropy client hints", async () => {
    const result = await detectSystemAsync({
      userAgentData: {
        platform: "Linux",
        getHighEntropyValues: async () => ({ architecture: "arm", platform: "Linux" }),
      },
    });
    expect(result).toEqual({ os: "linux", arch: "arm64" });
  });

  it("picks the exact architecture package when available", () => {
    expect(pickRecommendedPackage(RELEASE_NO_MAC.packages, { os: "linux", arch: "arm64" })?.filename).toBe(
      "PodGents-0.1.0-6-linux-arm64.AppImage",
    );
    expect(pickRecommendedPackage(RELEASE_NO_MAC.packages, { os: "macos", arch: "arm64" })).toBeNull();
  });
});

describe("DesktopDownloadModal", () => {
  it("shows macOS CLI command immediately when no macOS package is published and offers direct links for Windows/Linux", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => jsonResponse(RELEASE_NO_MAC)),
    );

    renderModal({ open: true, onClose: vi.fn(), detectedSystem: { os: "macos", arch: "arm64" } });

    const macCard = await screen.findByTestId("desktop-download-macos-cli");
    expect(within(macCard).getByText("macOS")).toBeTruthy();
    expect(within(macCard).getByText(/update-desktop\.sh --no-pull/)).toBeTruthy();

    const winLink = screen.getByRole("link", { name: /Windows/ });
    expect(winLink.getAttribute("href")).toBe(RELEASE_NO_MAC.packages[0]!.download_url);
    expect(winLink.getAttribute("download")).toBe("PodGents-0.1.0-6-win-x64.exe");

    const linuxArmLink = screen.getByRole("link", { name: /Linux.*ARM64/ });
    expect(linuxArmLink.getAttribute("href")).toBe(RELEASE_NO_MAC.packages[2]!.download_url);
  });

  it("recommends Windows direct download and expands macOS CLI command on demand", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => jsonResponse(RELEASE_NO_MAC)),
    );

    renderModal({ open: true, onClose: vi.fn(), detectedSystem: { os: "windows", arch: "x64" } });

    const recommended = await screen.findByTestId("desktop-download-recommended");
    expect(recommended.getAttribute("href")).toBe(RELEASE_NO_MAC.packages[0]!.download_url);
    expect(recommended.getAttribute("download")).toBe("PodGents-0.1.0-6-win-x64.exe");
    expect(within(recommended).getByText("Windows")).toBeTruthy();

    expect(screen.queryByText(/update-desktop\.sh/)).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: /macOS/ }));
    expect(screen.getByText(/update-desktop\.sh --no-pull/)).toBeTruthy();
  });

  it("recommends direct macOS DMG download when a macOS package exists", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => jsonResponse(RELEASE_WITH_MAC)),
    );

    renderModal({ open: true, onClose: vi.fn(), detectedSystem: { os: "macos", arch: "arm64" } });

    const recommended = await screen.findByTestId("desktop-download-recommended");
    expect(recommended.getAttribute("href")).toBe(RELEASE_WITH_MAC.packages[0]!.download_url);
    expect(recommended.getAttribute("download")).toBe("PodGents-0.2.0-1-mac-arm64.dmg");
    expect(screen.queryByTestId("desktop-download-macos-cli")).toBeNull();
  });

  it("falls back to GitHub Releases API when the control-plane route returns 404", async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.endsWith("/api/v1/desktop/release")) {
        return jsonResponse({ error: { code: "unavailable" } }, 404);
      }
      if (url === "https://api.github.com/repos/podgents/podgents/releases/latest") {
        return jsonResponse({
          tag_name: "v0.1.0.6",
          published_at: "2026-12-10T07:26:09Z",
          assets: [
            {
              name: "PodGents-0.1.0-6-linux-x86_64.AppImage",
              size: 159801444,
              browser_download_url:
                "https://github.com/podgents/podgents/releases/download/v0.1.0.6/PodGents-0.1.0-6-linux-x86_64.AppImage",
            },
          ],
        });
      }
      return jsonResponse({}, 404);
    });
    vi.stubGlobal("fetch", fetchMock);

    renderModal({ open: true, onClose: vi.fn(), detectedSystem: { os: "linux", arch: "x64" } });

    await waitFor(() => {
      const recommended = screen.getByTestId("desktop-download-recommended");
      expect(recommended.getAttribute("href")).toBe(
        "https://github.com/podgents/podgents/releases/download/v0.1.0.6/PodGents-0.1.0-6-linux-x86_64.AppImage",
      );
    });
  });

  it("renders direct mirror package links when a custom mirror provides packages", async () => {
    const mirrorRelease: DesktopRelease = {
      version: "0.1.0-7",
      source: "custom",
      custom_url: "https://dl.podgents.com/desktop",
      packages: [
        {
          platform: "windows",
          arch: "x64",
          format: "exe",
          filename: "PodGents-0.1.0-7-win-x64.exe",
          size: 145725193,
          download_url: "https://dl.podgents.com/desktop/PodGents-0.1.0-7-win-x64.exe",
        },
        {
          platform: "linux",
          arch: "x64",
          format: "AppImage",
          filename: "PodGents-0.1.0-7-linux-x86_64.AppImage",
          size: 159851048,
          download_url: "https://dl.podgents.com/desktop/PodGents-0.1.0-7-linux-x86_64.AppImage",
        },
      ],
      macos_command: RELEASE_NO_MAC.macos_command,
    };
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => jsonResponse(mirrorRelease)),
    );

    renderModal({
      open: true,
      onClose: vi.fn(),
      downloadUrl: "https://dl.podgents.com/desktop",
      detectedSystem: { os: "windows", arch: "x64" },
    });

    const recommended = await screen.findByTestId("desktop-download-recommended");
    expect(recommended.getAttribute("href")).toBe("https://dl.podgents.com/desktop/PodGents-0.1.0-7-win-x64.exe");
    expect(screen.getByRole("link", { name: /Linux/ }).getAttribute("href")).toBe(
      "https://dl.podgents.com/desktop/PodGents-0.1.0-7-linux-x86_64.AppImage",
    );
  });

  it("falls back to the custom mirror URL when /api/v1/desktop/release is unavailable", async () => {
    const fetchMock = vi.fn(async () => jsonResponse({ error: { code: "unavailable" } }, 404));
    vi.stubGlobal("fetch", fetchMock);

    renderModal({
      open: true,
      onClose: vi.fn(),
      downloadUrl: "https://dl.podgents.com/desktop",
      detectedSystem: { os: "linux", arch: "x64" },
    });

    const link = await screen.findByRole("link", { name: /下载/ });
    expect(link.getAttribute("href")).toBe("https://dl.podgents.com/desktop");
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });
});
