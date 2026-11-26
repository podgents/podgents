/** Normalizes a user-entered instance address into an origin plus optional path prefix. */
export function normalizeServerUrl(input: string): string | null {
  const value = input.trim();
  if (!value) return null;

  const bare = value.replace(/\s+/g, "");
  const hasScheme = /^[a-z][a-z0-9+.-]*:\/\//i.test(bare);
  // Local development usually runs the web dev server over http; everything else defaults to https.
  const scheme = /^(localhost|127\.0\.0\.1|\[::1\])(?::|\/|$)/i.test(bare) ? "http" : "https";
  const candidate = hasScheme ? bare : `${scheme}://${bare}`;

  let parsed: URL;
  try {
    parsed = new URL(candidate);
  } catch {
    return null;
  }
  if (parsed.protocol !== "https:" && parsed.protocol !== "http:") return null;
  if (!parsed.hostname) return null;
  // Instance addresses never carry credentials; treating them as part of a host would hide a typo.
  if (parsed.username || parsed.password) return null;

  parsed.search = "";
  parsed.hash = "";
  const path = parsed.pathname.replace(/\/+$/, "");
  return `${parsed.origin}${path}`;
}

/** Health/meta endpoint used to confirm an address is a PodGents instance before opening it. */
export function serverMetaUrl(base: string): string {
  return `${base}/api/v1/meta`;
}

/** Minimal proof that the response belongs to PodGents; the desktop shell does not consume the rest before login. */
export function isPodGentsMeta(value: unknown): boolean {
  if (!value || typeof value !== "object" || Array.isArray(value)) return false;
  return (value as { product?: unknown }).product === "podgents";
}

/** Host shown to the user when the full address is too long. */
export function serverHost(base: string): string {
  try {
    return new URL(base).host;
  } catch {
    return base;
  }
}

const OAUTH_ALLOWED_HOSTS: ReadonlyArray<{ host: string; paths: readonly string[] }> = [
  { host: "github.com", paths: ["/login", "/session", "/sessions"] },
  { host: "accounts.google.com", paths: ["/o/oauth2", "/v3/signin", "/signin"] },
  { host: "gitlab.com", paths: ["/oauth", "/users/sign_in"] },
];

/** Reports whether the main desktop window may navigate in-app rather than opening externally. */
export function isAllowedMainNavigation(targetUrl: string, serverBaseUrl: string | null): boolean {
  let target: URL;
  try {
    target = new URL(targetUrl);
  } catch {
    return false;
  }
  if (target.username || target.password) return false;
  if (target.protocol !== "https:" && target.protocol !== "http:") return false;

  if (serverBaseUrl) {
    try {
      const server = new URL(serverBaseUrl);
      if (target.origin === server.origin) return true;
    } catch {
      /* Ignore malformed server base URL and fall through to HTTPS OAuth checks. */
    }
  }

  if (target.protocol !== "https:") return false;
  const host = target.hostname.toLowerCase();
  return OAUTH_ALLOWED_HOSTS.some(
    (entry) =>
      entry.host === host &&
      entry.paths.some((prefix) => target.pathname === prefix || target.pathname.startsWith(`${prefix}/`)),
  );
}
