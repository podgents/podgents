import { execFile } from "node:child_process";
import { promisify } from "node:util";

const execFileAsync = promisify(execFile);

/**
 * The bundled agent-desktop CLI can draw a pointer over the desktop while an Agent works. The
 * overlay belongs to a session, so the shell starts one at boot and every tool run inherits its
 * id: each click, hover and typed field is shown at the place it targets, while the real pointer
 * and focus stay with the user. Starting a session draws nothing; the runtime turns the overlay
 * on when a run begins.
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

/** A started overlay session; closing it ends the session and the drawn cursor with it. */
export interface AgentCursorSession {
  id: string;
  close(): void;
}

export type AgentCursorRunner = (
  binary: string,
  args: string[],
  env: NodeJS.ProcessEnv,
  timeoutMs: number,
) => Promise<string>;

/** Only the builds that ship the overlay can draw a cursor. */
export function supportsAgentCursor(platform: NodeJS.Platform): boolean {
  return platform === "darwin" || platform === "win32";
}

/** Starts the session the overlay draws from, or returns null when this build has none. */
export async function startAgentCursorSession(
  options: AgentCursorOptions,
): Promise<AgentCursorSession | null> {
  if (!supportsAgentCursor(options.platform)) return null;
  const env = { ...process.env, AGENT_DESKTOP_HOME: options.home };
  const run = options.run ?? runAgentDesktop;
  const timeoutMs = options.timeoutMs ?? 10_000;
  let id: string | null = null;
  try {
    id = sessionIdOf(await run(options.binary, ["session", "start", "--no-trace"], env, timeoutMs));
  } catch {
    return null;
  }
  if (!id) return null;
  const sessionId = id;
  return {
    id: sessionId,
    close: () => endSession(run, options.binary, env, timeoutMs, sessionId),
  };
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
