import { execFile } from "node:child_process";
import fs from "node:fs";
import { promisify } from "node:util";

const execFileAsync = promisify(execFile);

/**
 * The bundled agent-desktop CLI scopes snapshots, traces and optional cursor overlays to a session.
 * The shell starts one traced session at boot across macOS, Windows and Linux so the floating live
 * stage can observe desktop automation activity without moving the user's pointer or stealing focus.
 */
export interface AgentCursorOptions {
  /** Bundled `agent-desktop` binary. */
  binary: string;
  /** State root the CLI keeps its sessions in, shared with the rest of the bundled runtime. */
  home: string;
  platform: NodeJS.Platform;
  /** Upper bound for one CLI round trip, so a stuck helper cannot hold up the runtime. */
  timeoutMs?: number;
  run?: AgentCursorRunner;
}

/** Optional styling passed to `agent-desktop cursor-overlay enable`. */
export interface AgentCursorStyle {
  accent?: string;
  fill?: string;
  rim?: string;
  label?: string;
  size?: number;
}

/** A started desktop automation session; closing it seals the session and ends any overlay. */
export interface AgentCursorSession {
  id: string;
  setOverlayEnabled?: (enabled: boolean, style?: AgentCursorStyle) => void;
  close(): void;
}

/** Returns the aurora cursor styling shown while an agent holds an active foreground lease. */
export function foregroundCursorStyleForAgent(agentName?: string): AgentCursorStyle {
  const label = sanitizeCursorLabel(agentName);
  return {
    accent: "#24D1A0",
    fill: "#0B191C",
    rim: "#74FBD8",
    size: 0.9,
    ...(label ? { label } : {}),
  };
}

function sanitizeCursorLabel(raw?: string): string | undefined {
  if (typeof raw !== "string") return undefined;
  const cleaned = raw
    .replace(/[\r\n\t]+/g, " ")
    .trim()
    .replace(/^-+/, "")
    .trim()
    .slice(0, 24);
  return cleaned || undefined;
}

function sanitizeHexColor(raw?: string): string | undefined {
  if (typeof raw !== "string") return undefined;
  const trimmed = raw.trim();
  return /^#[0-9a-fA-F]{6}$/.test(trimmed) ? trimmed : undefined;
}

export type AgentCursorRunner = (
  binary: string,
  args: string[],
  env: NodeJS.ProcessEnv,
  timeoutMs: number,
) => Promise<string>;

/** Only macOS and Windows ship the native OS-level desktop cursor overlay. */
export function supportsAgentCursor(platform: NodeJS.Platform): boolean {
  return platform === "darwin" || platform === "win32";
}

/** All three desktop platforms support traced agent-desktop sessions for the live stage. */
export function supportsAgentDesktopSession(platform: NodeJS.Platform): boolean {
  return platform === "darwin" || platform === "win32" || platform === "linux";
}

/** Starts a traced session for desktop automation, or returns null when the platform or CLI refuses. */
export async function startAgentCursorSession(
  options: AgentCursorOptions,
): Promise<AgentCursorSession | null> {
  if (!supportsAgentDesktopSession(options.platform)) return null;
  ensurePrivateHome(options.home, options.platform);
  const env = { ...process.env, AGENT_DESKTOP_HOME: options.home };
  const run = options.run ?? runAgentDesktop;
  const timeoutMs = options.timeoutMs ?? 10_000;
  let id: string | null = null;
  try {
    id = sessionIdOf(await run(options.binary, ["session", "start"], env, timeoutMs));
  } catch {
    return null;
  }
  if (!id) return null;
  const sessionId = id;
  gcEndedSessions(run, options.binary, env, timeoutMs);
  return {
    id: sessionId,
    setOverlayEnabled: (enabled: boolean, style?: AgentCursorStyle) => {
      if (!supportsAgentCursor(options.platform)) return;
      const args = buildCursorOverlayArgs(sessionId, enabled, style);
      try {
        void run(options.binary, args, env, timeoutMs).catch(() => undefined);
      } catch {
        /* Overlay toggle is best-effort and never interrupts running automation. */
      }
    },
    close: () => endSession(run, options.binary, env, timeoutMs, sessionId),
  };
}

function buildCursorOverlayArgs(sessionId: string, enabled: boolean, style?: AgentCursorStyle): string[] {
  if (!enabled) {
    return ["cursor-overlay", "disable", "--session", sessionId];
  }
  const clampedSize =
    typeof style?.size === "number" && Number.isFinite(style.size)
      ? Math.max(0.5, Math.min(4.0, Math.round(style.size * 10) / 10))
      : 0.5;
  const args = ["cursor-overlay", "enable", "--session", sessionId, "--size", String(clampedSize)];
  const accent = sanitizeHexColor(style?.accent);
  const fill = sanitizeHexColor(style?.fill);
  const rim = sanitizeHexColor(style?.rim);
  const label = sanitizeCursorLabel(style?.label);
  if (accent) args.push("--accent", accent);
  if (fill) args.push("--fill", fill);
  if (rim) args.push("--rim", rim);
  if (label) args.push("--label", label);
  return args;
}

/** Ensures the private state directory exists with owner-only permissions before starting a session. */
function ensurePrivateHome(home: string, platform: NodeJS.Platform): void {
  try {
    fs.mkdirSync(home, { recursive: true, mode: 0o700 });
    if (platform !== "win32") fs.chmodSync(home, 0o700);
  } catch {
    /* Best-effort: tests may pass non-writable virtual paths handled by a fake runner. */
  }
}

/** Reclaims previously ended trace sessions in the background so trace directories stay bounded. */
function gcEndedSessions(
  run: AgentCursorRunner,
  binary: string,
  env: NodeJS.ProcessEnv,
  timeoutMs: number,
): void {
  try {
    void run(binary, ["session", "gc", "--ended"], env, timeoutMs).catch(() => {
      /* Cleanup is best-effort and never blocks session startup. */
    });
  } catch {
    /* Ignore synchronous runner errors from background cleanup. */
  }
}

/** Ends the session in the background: the shell is quitting, nothing waits for the answer. */
function endSession(
  run: AgentCursorRunner,
  binary: string,
  env: NodeJS.ProcessEnv,
  timeoutMs: number,
  sessionId: string,
): void {
  try {
    void run(binary, ["session", "end", sessionId], env, timeoutMs).catch(() => {
      /* The session directory is garbage collected later; the cursor is gone either way. */
    });
  } catch {
    /* The binary disappeared before quitting; the overlay goes with the process tree. */
  }
}

/** Reads `data.session_id` from one CLI envelope; a reported failure yields null. */
function sessionIdOf(output: string): string | null {
  try {
    const parsed = JSON.parse(output) as { ok?: boolean; data?: { session_id?: unknown } };
    if (parsed.ok === false) return null;
    const id = parsed.data?.session_id;
    return typeof id === "string" && id.trim() ? id : null;
  } catch {
    return null;
  }
}

const runAgentDesktop: AgentCursorRunner = async (binary, args, env, timeoutMs) => {
  const { stdout } = await execFileAsync(binary, args, {
    env,
    timeout: timeoutMs,
    maxBuffer: 1024 * 1024,
  });
  return stdout;
};
