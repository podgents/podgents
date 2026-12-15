/**
 * Static host for the PodGents official website (podgents.com).
 *
 * - `www.podgents.com` 301-redirects to the apex domain, preserving path and query.
 * - Everything else is served from the built `web/dist` bundle. Unknown paths fall back to
 *   `index.html` because the app uses the History API for plain paths like `/docs/self-hosting`.
 */
const DESKTOP_MIRROR_URL = "https://dl.podgents.com/desktop";
const DESKTOP_FEED_FILES = ["latest-mac.yml", "latest.yml", "latest-linux.yml", "latest-linux-arm64.yml"];
const MACOS_SOURCE_COMMAND =
  "git clone https://github.com/podgents/podgents.git\ncd podgents\n./scripts/update-desktop.sh --no-pull";
const DESKTOP_VERSION_RE = /^podgents-(\d+\.\d+\.\d+(?:-\d+)?)-/i;
const IGNORED_SUFFIXES = [".blockmap", ".yml", ".yaml", ".json", ".txt", ".sig", ".asc", ".sha256", ".tar.gz", ".sh"];

function unquoteYamlScalar(raw) {
  const value = raw.trim();
  if (
    (value.startsWith("'") && value.endsWith("'") && value.length >= 2) ||
    (value.startsWith('"') && value.endsWith('"') && value.length >= 2)
  ) {
    return value.slice(1, -1).trim();
  }
  return value;
}

/** Parses electron-updater latest*.yml metadata into installer asset entries. */
function parseUpdaterFeedYaml(text) {
  let version = "";
  let publishedAt = "";
  let topPath = "";
  const assets = [];
  let inFiles = false;
  let current = null;

  const flush = () => {
    if (current && current.name) {
      assets.push(current);
    }
    current = null;
  };

  for (const rawLine of text.split(/\r?\n/)) {
    const trimmed = rawLine.trim();
    if (!trimmed || trimmed.startsWith("#")) continue;

    const indent = rawLine.length - rawLine.trimStart().length;
    if (indent === 0) {
      flush();
      inFiles = false;
      const sep = trimmed.indexOf(":");
      if (sep <= 0) continue;
      const key = trimmed.slice(0, sep).trim();
      const val = unquoteYamlScalar(trimmed.slice(sep + 1));
      if (key === "version" && val) version = val;
      else if (key === "releaseDate" && val) publishedAt = val;
      else if (key === "path" && val) topPath = val;
      else if (key === "files") inFiles = true;
      continue;
    }

    if (!inFiles) continue;
    if (trimmed.startsWith("- ")) {
      flush();
      current = { name: "", size: 0 };
      const item = trimmed.slice(2).trim();
      const sep = item.indexOf(":");
      if (sep > 0) {
        const key = item.slice(0, sep).trim();
        const val = unquoteYamlScalar(item.slice(sep + 1));
        if (key === "url") current.name = val;
        else if (key === "size") current.size = Number.parseInt(val, 10) || 0;
      }
      continue;
    }
    if (current) {
      const sep = trimmed.indexOf(":");
      if (sep > 0) {
        const key = trimmed.slice(0, sep).trim();
        const val = unquoteYamlScalar(trimmed.slice(sep + 1));
        if (key === "url") current.name = val;
        else if (key === "size") current.size = Number.parseInt(val, 10) || 0;
      }
    }
  }
  flush();

  if (topPath && !assets.some((item) => item.name === topPath)) {
    assets.push({ name: topPath, size: 0 });
  }
  return { version, publishedAt, assets };
}

function classifyDesktopAsset(asset) {
  const name = typeof asset?.name === "string" ? asset.name.trim() : "";
  const downloadUrl = typeof asset?.browser_download_url === "string" ? asset.browser_download_url.trim() : "";
  if (!name || !downloadUrl.startsWith("https://")) return null;
  if (name.includes("/") || name.includes("\\") || name.includes("..")) return null;

  const lower = name.toLowerCase();
  if (IGNORED_SUFFIXES.some((suffix) => lower.endsWith(suffix))) return null;

  let platform = "";
  let format = "";
  let priority = 0;
  if (lower.endsWith(".dmg")) {
    platform = "macos";
    format = "dmg";
    priority = 2;
  } else if (lower.endsWith(".zip") && (lower.includes("-mac-") || lower.includes("-darwin-"))) {
    platform = "macos";
    format = "zip";
    priority = 1;
  } else if (lower.endsWith(".exe")) {
    platform = "windows";
    format = "exe";
    priority = 2;
  } else if (lower.endsWith(".msi")) {
    platform = "windows";
    format = "msi";
    priority = 1;
  } else if (lower.endsWith(".appimage")) {
    platform = "linux";
    format = "AppImage";
    priority = 3;
  } else if (lower.endsWith(".deb")) {
    platform = "linux";
    format = "deb";
    priority = 2;
  } else if (lower.endsWith(".rpm")) {
    platform = "linux";
    format = "rpm";
    priority = 1;
  } else {
    return null;
  }

  let arch = platform === "macos" ? "arm64" : "x64";
  if (lower.includes("universal")) arch = "universal";
  else if (lower.includes("arm64") || lower.includes("aarch64")) arch = "arm64";
  else if (lower.includes("x86_64") || lower.includes("amd64") || lower.includes("x64")) arch = "x64";

  return {
    priority,
    pkg: {
      platform,
      arch,
      format,
      filename: name,
      size: typeof asset.size === "number" ? asset.size : 0,
      download_url: downloadUrl,
    },
  };
}

/** Resolves desktop installer packages from the Cloudflare R2 mirror metadata feeds. */
async function handleDesktopRelease() {
  try {
    const feeds = await Promise.all(
      DESKTOP_FEED_FILES.map(async (file) => {
        try {
          const upstream = await fetch(`${DESKTOP_MIRROR_URL}/${file}`, {
            headers: { "User-Agent": "podgents-site" },
            cf: { cacheTtl: 300, cacheEverything: true },
          });
          if (!upstream.ok) return null;
          return parseUpdaterFeedYaml(await upstream.text());
        } catch {
          return null;
        }
      }),
    );

    const best = new Map();
    let detectedVersion = "";
    let publishedAt = "";

    for (const feed of feeds) {
      if (!feed) continue;
      if (!detectedVersion && feed.version) detectedVersion = feed.version;
      if (feed.publishedAt && feed.publishedAt > publishedAt) publishedAt = feed.publishedAt;
      for (const asset of feed.assets) {
        const name = asset.name.trim();
        if (!name || name.includes("/") || name.includes("\\") || name.includes("..")) continue;
        const classified = classifyDesktopAsset({
          name,
          size: asset.size,
          browser_download_url: `${DESKTOP_MIRROR_URL}/${encodeURIComponent(name)}`,
        });
        if (!classified) continue;
        if (!detectedVersion) {
          const match = DESKTOP_VERSION_RE.exec(classified.pkg.filename);
          if (match) detectedVersion = match[1];
        }
        const key = `${classified.pkg.platform}/${classified.pkg.arch}`;
        const prev = best.get(key);
        if (!prev || classified.priority > prev.priority) {
          best.set(key, classified);
        }
      }
    }

    const platformOrder = { macos: 0, windows: 1, linux: 2 };
    const packages = [...best.values()]
      .map((entry) => entry.pkg)
      .sort((a, b) => {
        const pd = (platformOrder[a.platform] ?? 3) - (platformOrder[b.platform] ?? 3);
        if (pd !== 0) return pd;
        if (a.arch !== b.arch) return a.platform === "macos" ? (a.arch === "arm64" ? -1 : 1) : (a.arch === "x64" ? -1 : 1);
        return a.filename.localeCompare(b.filename);
      });

    if (packages.length === 0) {
      return Response.json(
        {
          source: "custom",
          custom_url: DESKTOP_MIRROR_URL,
          packages: [],
        },
        { status: 200, headers: { "cache-control": "public, max-age=60" } },
      );
    }

    const hasMacOS = packages.some((pkg) => pkg.platform === "macos");
    return Response.json(
      {
        version: detectedVersion,
        published_at: publishedAt,
        source: "custom",
        custom_url: DESKTOP_MIRROR_URL,
        packages,
        ...(hasMacOS ? {} : { macos_command: MACOS_SOURCE_COMMAND }),
      },
      { status: 200, headers: { "cache-control": "public, max-age=300" } },
    );
  } catch {
    return Response.json(
      {
        source: "custom",
        custom_url: DESKTOP_MIRROR_URL,
        packages: [],
      },
      { status: 200, headers: { "cache-control": "public, max-age=60" } },
    );
  }
}

export default {
  async fetch(request, env) {
    const url = new URL(request.url);

    if (url.hostname === "www.podgents.com") {
      url.hostname = "podgents.com";
      url.protocol = "https:";
      return Response.redirect(url.toString(), 301);
    }

    // Hosting metadata (`_headers`, `_redirects`) is consumed at deploy time, not served.
    if (url.pathname === "/_headers" || url.pathname === "/_redirects") {
      return new Response("Not Found", { status: 404 });
    }

    // Resolve the latest desktop release directly for the website download dialog.
    if (url.pathname === "/api/v1/desktop/release" && (request.method === "GET" || request.method === "HEAD")) {
      return handleDesktopRelease();
    }

    // Static website hosting has no control-plane API; return JSON 404 instead of SPA HTML fallback.
    if (url.pathname === "/api" || url.pathname.startsWith("/api/")) {
      return Response.json(
        {
          error: {
            code: "unavailable",
            message_key: "error.unavailable",
            retryable: false,
            schema_version: "v1",
            details: { reason: "no_server_instance" },
          },
        },
        { status: 404, headers: { "cache-control": "no-store" } },
      );
    }

    const response = await env.ASSETS.fetch(request);

    // Never let a stale HTML shell be cached by browsers or intermediary caches.
    const contentType = response.headers.get("content-type") ?? "";
    if (contentType.includes("text/html")) {
      const headers = new Headers(response.headers);
      headers.set("cache-control", "public, max-age=0, must-revalidate");
      return new Response(response.body, { status: response.status, headers });
    }

    return response;
  },
};
