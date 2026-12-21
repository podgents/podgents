import fs from "node:fs";
import path from "node:path";

import { resolveAgentCursorAssets, type AgentCursorSession } from "../agent-cursor";
import { bundledPiDir, piScript } from "../lib/pi-versions";
import { getCachedUserShellPath, mergeEnvPath } from "../shell-path";
import { resolveDesktopNodePath } from "./helpers";
import type { LocalRuntimeOptions } from "./types";

export interface ChildEnvInput {
  platform: NodeJS.Platform;
  runtimeRoot: string;
  binDir: string;
  dataDir: string;
  opts: LocalRuntimeOptions;
  agentCursor: AgentCursorSession | null;
  agentBrowserNamespace: string;
  desktopCursorOverlay: boolean;
}

/** Builds the environment passed to the bundled Daemon and its CLI subcommands. */
export function buildLocalRuntimeChildEnv(input: ChildEnvInput): NodeJS.ProcessEnv {
  const { platform, runtimeRoot, binDir, dataDir, opts, agentCursor, agentBrowserNamespace, desktopCursorOverlay } =
    input;
  const shellPath =
    platform === "win32"
      ? ""
      : (opts.resolveUserShellPath?.() ?? getCachedUserShellPath({ platform }));
  const mergedPath = mergeEnvPath({
    platform,
    prependDirs: [binDir],
    processPath: process.env.PATH,
    shellPath,
  });
  const nodePath = resolveDesktopNodePath(opts.execPath, platform, opts.fsExists ?? fs.existsSync);
  const env: NodeJS.ProcessEnv = {
    ...process.env,
    PODGENTS_DAEMON_DESKTOP: "1",
    PATH: mergedPath,
    // The launcher reuses Electron's own Node to run the pinned bundled Pi build.
    PODGENTS_DESKTOP_NODE: nodePath,
    PODGENTS_DESKTOP_PI_SCRIPT: piScript(bundledPiDir(opts.resourcesPath)),
    AGENT_BROWSER_SKILLS_DIR: path.join(runtimeRoot, "agent-browser", "skill-data"),
    AGENT_BROWSER_NAMESPACE: agentBrowserNamespace,
    // Keep desktop automation state inside the app directory instead of the user's home.
    AGENT_DESKTOP_HOME: path.join(dataDir, "agent-desktop"),
    PODGENTS_DESKTOP_CURSOR_OVERLAY: desktopCursorOverlay ? "1" : "0",
  };
  if (platform === "win32") {
    for (const key of Object.keys(env)) {
      if (key !== "PATH" && key.toLowerCase() === "path") delete env[key];
    }
  }
  // Every bundled tool run draws on the session started with the runtime; without one the
  // variable stays off so a shell-level value cannot make runs report to another session.
  if (agentCursor) env.AGENT_DESKTOP_SESSION = agentCursor.id;
  else delete env.AGENT_DESKTOP_SESSION;
  const cursorAssets = resolveAgentCursorAssets(opts.resourcesPath);
  if (cursorAssets) {
    env.PODGENTS_DESKTOP_CURSOR_IMAGE = cursorAssets.arrowPath;
    env.PODGENTS_DESKTOP_CURSOR_POINTER_IMAGE = cursorAssets.pointerPath;
  } else {
    delete env.PODGENTS_DESKTOP_CURSOR_IMAGE;
    delete env.PODGENTS_DESKTOP_CURSOR_POINTER_IMAGE;
  }
  const bridge = opts.foregroundBridge?.() ?? null;
  if (bridge?.url && bridge.token) {
    env.PODGENTS_FOREGROUND_URL = bridge.url;
    env.PODGENTS_FOREGROUND_TOKEN = bridge.token;
  } else {
    delete env.PODGENTS_FOREGROUND_URL;
    delete env.PODGENTS_FOREGROUND_TOKEN;
  }
  delete env.ELECTRON_RUN_AS_NODE;
  // The Daemon itself never needs the one-time enrollment token.
  delete env.PODGENTS_DAEMON_CONNECT_TOKEN;
  // The Daemon sets this only for the Pi it ships; machine tools must read their own config.
  delete env.PI_CODING_AGENT_DIR;
  return env;
}
