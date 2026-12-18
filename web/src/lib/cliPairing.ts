import { isLoopbackRedirect, isPKCEChallenge } from "./automation";
import { readJson, removeStorage, writeJson } from "./storage";

const STORAGE_KEY = "podgents.cliPairingIntent", TTL_MS = 600_000;
export interface CliPairingIntent { state: string; redirectUri: string; challenge: string }

export const saveCliPairingIntent = (intent: CliPairingIntent, now = Date.now()) => writeJson(STORAGE_KEY, { ...intent, savedAt: now }, "session");
export function peekCliPairingIntent(now = Date.now()): CliPairingIntent | null {
  const s = readJson<Partial<CliPairingIntent> & { savedAt?: unknown }>(STORAGE_KEY, "session");
  if (!s || typeof s.savedAt !== "number" || !Number.isFinite(s.savedAt) || now - s.savedAt > TTL_MS || now < s.savedAt) return null;
  return typeof s.state === "string" && s.state && isLoopbackRedirect(s.redirectUri) && isPKCEChallenge(s.challenge)
    ? { state: s.state, redirectUri: s.redirectUri, challenge: s.challenge } : null;
}
export function takeCliPairingIntent(now = Date.now()): CliPairingIntent | null {
  const intent = peekCliPairingIntent(now);
  removeStorage(STORAGE_KEY, "session");
  return intent;
}
export const clearCliPairingIntent = () => removeStorage(STORAGE_KEY, "session");
export const cliLoginRoute = (i: CliPairingIntent) => `cli-login?${new URLSearchParams({ state: i.state, redirect_uri: i.redirectUri, challenge: i.challenge })}`;
