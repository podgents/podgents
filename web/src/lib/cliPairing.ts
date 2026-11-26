import { isLoopbackRedirect, isPKCEChallenge } from "./automation";

const STORAGE_KEY = "podgents.cliPairingIntent";
/** Auth-code login may pass through third-party pages; once expired, stop carrying the old pairing intent back to the consent page. */
const TTL_MS = 10 * 60 * 1000;

export interface CliPairingIntent {
  state: string;
  redirectUri: string;
  challenge: string;
}

/**
 * Pending CLI browser-pairing intent.
 *
 * After the user starts third-party login from `#/cli-login`, the auth-code
 * redirect lands on `#/login/oauth/<provider>`, so the original
 * state/redirect_uri/challenge are no longer in the URL. Only these three
 * params are stashed in `sessionStorage`; after the redirect login succeeds the
 * user returns to the same `#/cli-login` to confirm authorization themselves —
 * the consent page is not skipped, no auth code is stored, and the CLI one-time
 * code never touches any storage.
 */
export function saveCliPairingIntent(intent: CliPairingIntent, now = Date.now()): void {
  try {
    window.sessionStorage.setItem(STORAGE_KEY, JSON.stringify({ ...intent, savedAt: now }));
  } catch {
    /* If storage is unavailable, fall back to the original flow: the user reopens the link and no pairing context is fabricated. */
  }
}

/** Read without consuming: decides whether the login-success page stays on this route when the redirect lands. */
export function peekCliPairingIntent(now = Date.now()): CliPairingIntent | null {
  let raw: string | null = null;
  try {
    raw = window.sessionStorage.getItem(STORAGE_KEY);
  } catch {
    return null;
  }
  return parseIntent(raw, now);
}

/** Consume once: drop expired, invalid, or non-loopback entries so bad data never reaches the consent page. */
export function takeCliPairingIntent(now = Date.now()): CliPairingIntent | null {
  const intent = peekCliPairingIntent(now);
  try {
    window.sessionStorage.removeItem(STORAGE_KEY);
  } catch {
    /* Failure to clear does not affect this return; the next expiry discards it. */
  }
  return intent;
}

export function clearCliPairingIntent(): void {
  try {
    window.sessionStorage.removeItem(STORAGE_KEY);
  } catch {
    /* Same as above: nothing was written when storage is unavailable. */
  }
}

/** Route back to the original pairing page (without any third-party auth code/state). */
export function cliLoginRoute(intent: CliPairingIntent): string {
  const query = new URLSearchParams({
    state: intent.state,
    redirect_uri: intent.redirectUri,
    challenge: intent.challenge,
  });
  return `cli-login?${query.toString()}`;
}

function parseIntent(raw: string | null, now: number): CliPairingIntent | null {
  if (!raw) return null;
  let saved: Partial<CliPairingIntent> & { savedAt?: unknown };
  try {
    saved = JSON.parse(raw) as Partial<CliPairingIntent> & { savedAt?: unknown };
  } catch {
    return null;
  }
  if (typeof saved.savedAt !== "number" || !Number.isFinite(saved.savedAt)) return null;
  if (now - saved.savedAt > TTL_MS || now < saved.savedAt) return null;
  const { state, redirectUri, challenge } = saved;
  if (typeof state !== "string" || state === "") return null;
  if (typeof redirectUri !== "string" || !isLoopbackRedirect(redirectUri)) return null;
  if (typeof challenge !== "string" || !isPKCEChallenge(challenge)) return null;
  return { state, redirectUri, challenge };
}
