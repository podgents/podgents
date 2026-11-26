import { describe, expect, it } from "vitest";

import {
  isAllowedMainNavigation,
  isPodGentsMeta,
  normalizeServerUrl,
  serverHost,
  serverMetaUrl,
} from "../src/lib/url";

describe("instance address", () => {
  it("keeps http(s) addresses and drops trailing slashes, query and hash", () => {
    expect(normalizeServerUrl("https://podgents.example.com/")).toBe("https://podgents.example.com");
    expect(normalizeServerUrl(" https://podgents.example.com/base/?x=1#/topics ")).toBe(
      "https://podgents.example.com/base",
    );
    expect(normalizeServerUrl("http://127.0.0.1:8080/")).toBe("http://127.0.0.1:8080");
  });

  it("adds https by default and http for loopback development", () => {
    expect(normalizeServerUrl("podgents.example.com")).toBe("https://podgents.example.com");
    expect(normalizeServerUrl("localhost:5173")).toBe("http://localhost:5173");
    expect(normalizeServerUrl("127.0.0.1:8080")).toBe("http://127.0.0.1:8080");
  });

  it("rejects empty, non-web and credential-bearing addresses", () => {
    expect(normalizeServerUrl("")).toBeNull();
    expect(normalizeServerUrl("   ")).toBeNull();
    expect(normalizeServerUrl("ftp://podgents.example.com")).toBeNull();
    expect(normalizeServerUrl("javascript:alert(1)")).toBeNull();
    expect(normalizeServerUrl("https://user:secret@podgents.example.com")).toBeNull();
  });

  it("builds the meta probe address and a short host label", () => {
    expect(serverMetaUrl("https://podgents.example.com")).toBe("https://podgents.example.com/api/v1/meta");
    expect(serverHost("https://podgents.example.com/base")).toBe("podgents.example.com");
  });
});

describe("instance probe response", () => {
  it("accepts only the PodGents meta shape", () => {
    expect(isPodGentsMeta({ product: "podgents" })).toBe(true);
    expect(isPodGentsMeta({ product: "other" })).toBe(false);
    expect(isPodGentsMeta(null)).toBe(false);
    expect(isPodGentsMeta([])).toBe(false);
    expect(isPodGentsMeta("podgents")).toBe(false);
  });
});

describe("main window navigation allowlist", () => {
  const base = "https://podgents.example.com";

  it("allows same-origin instance routes and built-in OAuth authorize flows", () => {
    expect(isAllowedMainNavigation("https://podgents.example.com/#/login", base)).toBe(true);
    expect(isAllowedMainNavigation("https://podgents.example.com/workspaces/1", base)).toBe(true);
    expect(isAllowedMainNavigation("https://github.com/login/oauth/authorize?client_id=1", base)).toBe(true);
    expect(isAllowedMainNavigation("https://github.com/sessions/two-factor", base)).toBe(true);
    expect(isAllowedMainNavigation("https://accounts.google.com/o/oauth2/v2/auth", base)).toBe(true);
    expect(isAllowedMainNavigation("https://gitlab.com/oauth/authorize", base)).toBe(true);
  });

  it("rejects arbitrary external sites, repository pages, credentials, and non-web schemes", () => {
    expect(isAllowedMainNavigation("https://evil.example/phish", base)).toBe(false);
    expect(isAllowedMainNavigation("https://github.com/podgents/podgents", base)).toBe(false);
    expect(isAllowedMainNavigation("https://github.com/login-phish", base)).toBe(false);
    expect(isAllowedMainNavigation("http://github.com/login/oauth/authorize", base)).toBe(false);
    expect(isAllowedMainNavigation("https://user:pass@podgents.example.com/", base)).toBe(false);
    expect(isAllowedMainNavigation("file:///etc/passwd", base)).toBe(false);
  });
});
