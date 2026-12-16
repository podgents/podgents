import { app } from "electron";
import fs from "node:fs";
import path from "node:path";

export interface WindowBounds {
  x?: number;
  y?: number;
  width: number;
  height: number;
  maximized: boolean;
}

export type StagePresentation = "embedded" | "floating";

export interface StageBoundsState {
  miniX?: number;
  miniY?: number;
  expandedWidth?: number;
  expandedHeight?: number;
}

export interface PersistedState {
  serverUrl?: string;
  window?: WindowBounds;
  /** Background app updates; absent means enabled. */
  autoUpdate?: boolean;
  /** Hide the main window to the background on close instead of quitting; absent means enabled. */
  closeToBackground?: boolean;
  /** True after the user completes or dismisses the first-run permissions guide. */
  permissionsOnboardingCompleted?: boolean;
  /** Automatic live stage visibility when agents run; absent means enabled. */
  liveStageEnabled?: boolean;
  /** Live stage display mode: embedded inside the main window by default, or floating above OS windows. */
  liveStagePresentation?: StagePresentation;
  /** System-wide OS cursor overlay; absent means off so the cursor stays inside the live stage. */
  desktopCursorOverlay?: boolean;
  /** Ask for confirmation before agents switch foreground focus to a native app; absent means enabled. */
  foregroundApprovalRequired?: boolean;
  /** Last remembered mini position and expanded size for the floating live stage window. */
  stageBounds?: StageBoundsState;
}

let cached: PersistedState | null = null;

function statePath(): string {
  return path.join(app.getPath("userData"), "desktop-state.json");
}

/** Reads the shell's local state once; malformed or missing state is treated as a first launch. */
export function loadState(): PersistedState {
  if (cached) return cached;
  try {
    const parsed = JSON.parse(fs.readFileSync(statePath(), "utf8")) as PersistedState;
    cached = parsed && typeof parsed === "object" ? parsed : {};
  } catch {
    cached = {};
  }
  return cached;
}

/** Persists the shell's local state atomically; failures only affect remembering the last window. */
export function saveState(patch: Partial<PersistedState>): void {
  const next = loadState();
  Object.assign(next, patch);
  try {
    const target = statePath();
    fs.mkdirSync(path.dirname(target), { recursive: true });
    const temporary = `${target}.tmp`;
    fs.writeFileSync(temporary, JSON.stringify(next, null, 2), { mode: 0o600 });
    fs.renameSync(temporary, target);
  } catch {
    /* Keep running with the in-memory state. */
  }
}
