import { deleteJson, encodeSegment, getJson, postJson, type ClientConfig } from "./api";

export type AutomationScope = "read" | "write" | "secrets" | "destructive";
export const AUTOMATION_SCOPES: AutomationScope[] = ["read", "write", "secrets", "destructive"];
export interface AutomationToken { id: string; label: string; workspace_id: string; scopes: AutomationScope[]; created_at: string; expires_at: string; last_used_at?: string; revoked_at?: string; token_hint: string }
export interface CreatedAutomationToken extends AutomationToken { token: string }

export const listAutomationTokens = (c: ClientConfig, s?: AbortSignal) => getJson<{ items: AutomationToken[] }>(c, "/api/v1/automation-tokens", s);
export const createAutomationToken = (c: ClientConfig, body: { label: string; workspace_id: string; scopes: AutomationScope[]; expires_in?: string }) => postJson<CreatedAutomationToken>(c, "/api/v1/automation-tokens", body);
export const revokeAutomationToken = (c: ClientConfig, tokenId: string) => deleteJson<void>(c, `/api/v1/automation-tokens/${encodeSegment(tokenId)}`);
export const createCLIPairingCode = (c: ClientConfig, body: { challenge: string; redirect_uri: string }, s?: AbortSignal) => postJson<{ code: string; expires_at: string }>(c, "/api/v1/auth/cli/sessions", body, { signal: s });
export const isPKCEChallenge = (v: string | null | undefined): v is string => Boolean(v && /^[A-Za-z0-9_-]{43}$/.test(v));

export function isLoopbackRedirect(value: string | null | undefined): value is string {
  if (!value) return false;
  try {
    const u = new URL(value), port = Number(u.port);
    return u.protocol === "http:" && u.pathname === "/callback" && !u.search && !u.hash && !u.username && !u.password &&
      (u.hostname === "127.0.0.1" || u.hostname === "[::1]") && Number.isInteger(port) && port > 0 && port <= 65535;
  } catch { return false; }
}
export function pairingCallbackUrl(redirectUri: string, state: string, code: string): string {
  const url = new URL(redirectUri);
  url.searchParams.set("state", state); url.searchParams.set("code", code);
  return url.toString();
}
