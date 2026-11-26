import { request, type ClientConfig } from "./api";

/**
 * Automation delegation credentials and CLI browser pairing.
 *
 * Constraints (matches `server/internal/httpapi/credential_handlers.go`):
 * - Credential management only accepts interactive sessions; the UI cannot fake a server-side revoke with a local one.
 * - The plaintext token appears only once in the create response; the UI never stores it or logs it.
 * - Pairing codes are one-time and valid for 60 seconds; the page forwards challenge/state/redirect_uri verbatim,
 *   allows only loopback callbacks, and rejects any external redirect.
 */

export type AutomationScope = "read" | "write" | "secrets" | "destructive";

/** Scopes expand transitively: secrets/destructive imply write, and write implies read (server is authoritative). */
export const AUTOMATION_SCOPES: AutomationScope[] = ["read", "write", "secrets", "destructive"];

export interface AutomationToken {
  id: string;
  label: string;
  workspace_id: string;
  scopes: AutomationScope[];
  created_at: string;
  expires_at: string;
  last_used_at?: string;
  revoked_at?: string;
  token_hint: string;
}

/** The create response additionally carries the plaintext `token` once; other endpoints never return it. */
export interface CreatedAutomationToken extends AutomationToken {
  token: string;
}

interface AutomationTokenCreate {
  label: string;
  workspace_id: string;
  scopes: AutomationScope[];
  /** Go duration string (`24h`/`720h`); defaults to 30 days on the server when omitted. */
  expires_in?: string;
}

export function listAutomationTokens(config: ClientConfig, signal?: AbortSignal) {
  return request<{ items: AutomationToken[] }>(config, "/api/v1/automation-tokens", { signal });
}

export function createAutomationToken(config: ClientConfig, body: AutomationTokenCreate) {
  return request<CreatedAutomationToken>(config, "/api/v1/automation-tokens", { method: "POST", body });
}

/** Revoking affects only that row; revoking an already-revoked token is idempotent (204). The UI trusts the server result. */
export function revokeAutomationToken(config: ClientConfig, tokenId: string) {
  return request<void>(config, `/api/v1/automation-tokens/${encodeURIComponent(tokenId)}`, { method: "DELETE" });
}

interface CLIPairingCode {
  code: string;
  expires_at: string;
}

/** A logged-in browser session generates a one-time pairing code for the CLI's PKCE challenge. */
export function createCLIPairingCode(
  config: ClientConfig,
  body: { challenge: string; redirect_uri: string },
  signal?: AbortSignal,
) {
  return request<CLIPairingCode>(config, "/api/v1/auth/cli/sessions", { method: "POST", body, signal });
}

/** S256 challenge: base64url(SHA-256(verifier)), always 43 characters with no padding. */
export function isPKCEChallenge(value: string | null | undefined): value is string {
  if (!value || value.length !== 43) return false;
  return /^[A-Za-z0-9_-]{43}$/.test(value);
}

/**
 * Accepts only the CLI's one-time loopback callback: `http://127.0.0.1:<port>/callback` (or `[::1]`).
 * Query/fragment/userinfo, https, remote hosts and arbitrary paths are rejected.
 */
export function isLoopbackRedirect(value: string | null | undefined): value is string {
  if (!value) return false;
  let parsed: URL;
  try {
    parsed = new URL(value);
  } catch {
    return false;
  }
  if (parsed.protocol !== "http:" || parsed.pathname !== "/callback") return false;
  if (parsed.search !== "" || parsed.hash !== "" || parsed.username !== "" || parsed.password !== "") return false;
  const host = parsed.hostname;
  if (host !== "127.0.0.1" && host !== "[::1]") return false;
  const port = Number(parsed.port);
  return Number.isInteger(port) && port > 0 && port <= 65535;
}

/** Sends only the short-lived code and state back to the CLI's loopback callback; tokens never pass through the browser address bar. */
export function pairingCallbackUrl(redirectUri: string, state: string, code: string): string {
  const url = new URL(redirectUri);
  url.searchParams.set("state", state);
  url.searchParams.set("code", code);
  return url.toString();
}
