import { execFile } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { promisify } from "node:util";

import type { NotificationShowResult } from "./system-notifications";

const execFileAsync = promisify(execFile);

export type DesktopPermissionId = "notifications" | "accessibility" | "screen_recording";
export type DesktopPermissionState = "granted" | "prompt" | "denied" | "unsupported";
export type AgentDesktopPermissionState = "granted" | "denied" | "unknown";

export interface AgentDesktopPermissions {
  accessibility?: AgentDesktopPermissionState;
  screenRecording?: AgentDesktopPermissionState;
}

export interface DesktopPermissionItem {
  id: DesktopPermissionId;
  state: DesktopPermissionState;
  canRequest: boolean;
  canOpenSettings: boolean;
  error?: string;
}

export interface DesktopPermissionsSnapshot {
  platform: NodeJS.Platform;
  onboardingCompleted: boolean;
  items: DesktopPermissionItem[];
}

export interface DesktopPermissionActionResult {
  snapshot: DesktopPermissionsSnapshot;
  needsSettings: boolean;
  error?: string;
}

export interface DesktopPermissionsBackend {
  platform: NodeJS.Platform;
  bundleId: string;
  isNotificationSupported(): boolean;
  hasNotificationShown(): boolean;
  lastNotificationError(): string | null;
  sendTestNotification(): Promise<NotificationShowResult>;
  isAccessibilityTrusted(prompt: boolean): boolean;
  isScreenRecordingGranted?: () => boolean;
  readMacAgentDesktopPermissions?: () => Promise<AgentDesktopPermissions | null>;
  requestMacDesktopGuide?: () => Promise<boolean>;
  openExternal(url: string): Promise<void>;
  readMacNotificationAuth?: (bundleId: string) => Promise<"granted" | "denied" | "unknown">;
  isOnboardingCompleted(): boolean;
  setOnboardingCompleted(completed: boolean): void;
}

const MAC_SETTINGS_URLS: Record<DesktopPermissionId, string> = {
  notifications: "x-apple.systempreferences:com.apple.preference.notifications",
  accessibility: "x-apple.systempreferences:com.apple.preference.security?Privacy_Accessibility",
  screen_recording: "x-apple.systempreferences:com.apple.preference.security?Privacy_ScreenCapture",
};

const WIN_SETTINGS_URLS: Partial<Record<DesktopPermissionId, string>> = {
  notifications: "ms-settings:notifications",
};

/**
 * Probes macOS Notification Center preferences for the desktop app bundle.
 * Falls back to "unknown" when the plist entry does not exist yet or cannot be read.
 */
export async function probeMacNotificationAuth(bundleId: string): Promise<"granted" | "denied" | "unknown"> {
  const plistPath = path.join(os.homedir(), "Library", "Preferences", "com.apple.ncprefs.plist");
  try {
    const { stdout } = await execFileAsync("plutil", ["-convert", "xml1", "-o", "-", plistPath], {
      timeout: 1_500,
      maxBuffer: 2 * 1024 * 1024,
    });
    return parseMacNotificationAuthXml(stdout, bundleId);
  } catch {
    return "unknown";
  }
}

/**
 * Executes `agent-desktop` via the desktop Helper Node runtime when provided so macOS TCC
 * evaluates the same helper bundle identity that executes agent commands.
 */
async function runAgentDesktopCommand(
  agentDesktopPath: string,
  args: string[],
  agentDesktopHome: string,
  helperNodePath?: string,
): Promise<string> {
  if (helperNodePath && fs.existsSync(helperNodePath)) {
    const script =
      "const { execFileSync } = require('node:child_process');" +
      "process.stdout.write(execFileSync(process.argv[1], process.argv.slice(2), { encoding: 'utf8' }));";
    const { stdout } = await execFileAsync(helperNodePath, ["-e", script, agentDesktopPath, ...args], {
      env: { ...process.env, ELECTRON_RUN_AS_NODE: "1", AGENT_DESKTOP_HOME: agentDesktopHome },
      timeout: 2_500,
      maxBuffer: 512 * 1024,
    });
    return stdout;
  }
  const { stdout } = await execFileAsync(agentDesktopPath, args, {
    env: { ...process.env, AGENT_DESKTOP_HOME: agentDesktopHome },
    timeout: 2_500,
    maxBuffer: 512 * 1024,
  });
  return stdout;
}

/**
 * Probes the bundled `agent-desktop` CLI for macOS Accessibility and Screen Recording grants.
 * Returns null when the binary is not present or fails to report JSON.
 */
export async function probeAgentDesktopPermissions(
  agentDesktopPath: string,
  agentDesktopHome: string,
  helperNodePath?: string,
): Promise<AgentDesktopPermissions | null> {
  if (!fs.existsSync(agentDesktopPath)) return null;
  try {
    const stdout = await runAgentDesktopCommand(agentDesktopPath, ["permissions"], agentDesktopHome, helperNodePath);
    const parsed = JSON.parse(stdout) as {
      ok?: boolean;
      data?: {
        accessibility?: { state?: unknown };
        screen_recording?: { state?: unknown };
      };
    };
    if (!parsed.ok || !parsed.data) return null;
    return {
      accessibility: normalizeAgentDesktopState(parsed.data.accessibility?.state),
      screenRecording: normalizeAgentDesktopState(parsed.data.screen_recording?.state),
    };
  } catch {
    return null;
  }
}

/** Launches the bundled `agent-desktop` macOS permission guide when available. */
export async function runAgentDesktopPermissionGuide(
  agentDesktopPath: string,
  agentDesktopHome: string,
  helperNodePath?: string,
): Promise<boolean> {
  if (!fs.existsSync(agentDesktopPath)) return false;
  try {
    const stdout = await runAgentDesktopCommand(
      agentDesktopPath,
      ["permissions", "--guide"],
      agentDesktopHome,
      helperNodePath,
    );
    const parsed = JSON.parse(stdout) as { ok?: boolean };
    return parsed.ok === true;
  } catch {
    return false;
  }
}

function normalizeAgentDesktopState(value: unknown): AgentDesktopPermissionState {
  if (value === "granted" || value === "denied") return value;
  return "unknown";
}

/**
 * Parses `plutil -convert xml1` output for `<bundle-id>`.
 * Only `auth` carries the allow/deny decision: it is 0 when the app is turned off in
 * System Settings and non-zero otherwise. Other keys such as `flags` vary per app and
 * platform version, so they are ignored.
 */
export function parseMacNotificationAuthXml(xml: string, bundleId: string): "granted" | "denied" | "unknown" {
  const block = extractTopLevelDictForBundle(xml, bundleId);
  if (!block) return "unknown";
  const topLevel = stripNestedCollections(block);
  const authMatch = topLevel.match(/<key>auth<\/key>\s*<integer>(\d+)<\/integer>/);
  if (!authMatch?.[1]) return "unknown";
  const auth = Number.parseInt(authMatch[1], 10);
  if (!Number.isFinite(auth)) return "unknown";
  return auth > 0 ? "granted" : "denied";
}

function extractTopLevelDictForBundle(xml: string, bundleId: string): string | null {
  const marker = `<string>${bundleId}</string>`;
  const index = xml.indexOf(marker);
  if (index < 0) return null;

  const tagPattern = /<\/?dict>/g;
  const openStack: number[] = [];
  let match: RegExpExecArray | null;
  while ((match = tagPattern.exec(xml)) !== null) {
    if (match[0] === "<dict>") {
      openStack.push(match.index);
    } else {
      const start = openStack.pop();
      if (start !== undefined && start <= index && match.index >= index) {
        return xml.slice(start, match.index + "</dict>".length);
      }
    }
  }
  return null;
}

/** Removes nested `<dict>` and `<array>` elements so key lookups only inspect the app's own keys. */
function stripNestedCollections(dictXml: string): string {
  const innerStart = dictXml.indexOf(">") + 1;
  const innerEnd = dictXml.lastIndexOf("</dict>");
  if (innerStart <= 0 || innerEnd <= innerStart) return dictXml;
  const body = dictXml.slice(innerStart, innerEnd);

  const tokenPattern = /<\/?(?:dict|array)>/g;
  let depth = 0;
  let cursor = 0;
  let out = "";
  let match: RegExpExecArray | null;
  while ((match = tokenPattern.exec(body)) !== null) {
    const isClose = match[0].startsWith("</");
    if (!isClose) {
      if (depth === 0) out += body.slice(cursor, match.index);
      depth += 1;
    } else if (depth > 0) {
      depth -= 1;
      if (depth === 0) cursor = match.index + match[0].length;
    }
  }
  if (depth === 0) out += body.slice(cursor);
  return out;
}

/**
 * Coordinates desktop OS permission checks, native prompts, test notifications, and System Settings
 * deep links so both first-launch onboarding and Desktop Settings share one source of truth.
 */
export class DesktopPermissionsService {
  constructor(private readonly backend: DesktopPermissionsBackend) {}

  async snapshot(): Promise<DesktopPermissionsSnapshot> {
    const items: DesktopPermissionItem[] = [await this.notificationItem()];

    if (this.backend.platform === "darwin") {
      const agentDesktop = (await this.backend.readMacAgentDesktopPermissions?.()) ?? null;
      items.push(this.accessibilityItem(agentDesktop));
      items.push(this.screenRecordingItem(agentDesktop));
    }

    return {
      platform: this.backend.platform,
      onboardingCompleted: this.backend.isOnboardingCompleted(),
      items,
    };
  }

  async request(id: DesktopPermissionId): Promise<DesktopPermissionActionResult> {
    if (id === "notifications") {
      if (!this.backend.isNotificationSupported()) {
        return { snapshot: await this.snapshot(), needsSettings: false, error: "unsupported" };
      }
      const result = await this.backend.sendTestNotification();
      const snapshot = await this.snapshot();
      const current = snapshot.items.find((item) => item.id === "notifications");
      const needsSettings = !result.ok || current?.state === "denied";
      return {
        snapshot,
        needsSettings,
        ...(result.error ? { error: result.error } : {}),
      };
    }

    if (this.backend.platform === "darwin" && (id === "accessibility" || id === "screen_recording")) {
      const guided = (await this.backend.requestMacDesktopGuide?.()) ?? false;
      if (!guided) {
        if (id === "accessibility") {
          this.backend.isAccessibilityTrusted(true);
        } else {
          await this.openSettings("screen_recording");
        }
      }
      const snapshot = await this.snapshot();
      const current = snapshot.items.find((item) => item.id === id);
      return { snapshot, needsSettings: current?.state !== "granted" };
    }

    return { snapshot: await this.snapshot(), needsSettings: false };
  }

  async openSettings(id: DesktopPermissionId): Promise<boolean> {
    const url =
      this.backend.platform === "darwin"
        ? MAC_SETTINGS_URLS[id]
        : this.backend.platform === "win32"
          ? WIN_SETTINGS_URLS[id]
          : undefined;
    if (!url) return false;
    await this.backend.openExternal(url);
    return true;
  }

  async completeOnboarding(): Promise<DesktopPermissionsSnapshot> {
    this.backend.setOnboardingCompleted(true);
    return this.snapshot();
  }

  private async notificationItem(): Promise<DesktopPermissionItem> {
    const canOpenSettings = this.backend.platform === "darwin" || this.backend.platform === "win32";
    if (!this.backend.isNotificationSupported()) {
      return { id: "notifications", state: "unsupported", canRequest: false, canOpenSettings: false };
    }

    const lastError = this.backend.lastNotificationError();
    if (this.backend.platform === "darwin") {
      const probe = this.backend.readMacNotificationAuth ?? probeMacNotificationAuth;
      const macAuth = await probe(this.backend.bundleId);
      if (macAuth === "denied" || lastError) {
        return {
          id: "notifications",
          state: "denied",
          canRequest: true,
          canOpenSettings,
          ...(lastError ? { error: lastError } : {}),
        };
      }
      if (macAuth === "granted" || this.backend.hasNotificationShown()) {
        return { id: "notifications", state: "granted", canRequest: true, canOpenSettings };
      }
      return { id: "notifications", state: "prompt", canRequest: true, canOpenSettings };
    }

    if (lastError) {
      return {
        id: "notifications",
        state: "denied",
        canRequest: true,
        canOpenSettings,
        error: lastError,
      };
    }

    return {
      id: "notifications",
      state: this.backend.hasNotificationShown() ? "granted" : "prompt",
      canRequest: true,
      canOpenSettings,
    };
  }

  private accessibilityItem(agentDesktop: AgentDesktopPermissions | null): DesktopPermissionItem {
    const trusted =
      agentDesktop?.accessibility === "granted" || agentDesktop?.accessibility === "denied"
        ? agentDesktop.accessibility === "granted"
        : this.backend.isAccessibilityTrusted(false);
    return {
      id: "accessibility",
      state: trusted ? "granted" : "denied",
      canRequest: true,
      canOpenSettings: true,
    };
  }

  private screenRecordingItem(agentDesktop: AgentDesktopPermissions | null): DesktopPermissionItem {
    const granted =
      agentDesktop?.screenRecording === "granted" || agentDesktop?.screenRecording === "denied"
        ? agentDesktop.screenRecording === "granted"
        : (this.backend.isScreenRecordingGranted?.() ?? false);
    return {
      id: "screen_recording",
      state: granted ? "granted" : "denied",
      canRequest: true,
      canOpenSettings: true,
    };
  }
}
