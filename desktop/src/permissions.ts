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
  darwinRelease?: string;
  isNotificationSupported(): boolean;
  hasNotificationShown(): boolean;
  lastNotificationError(): string | null;
  sendTestNotification(): Promise<NotificationShowResult>;
  isAccessibilityTrusted(prompt: boolean): boolean;
  isScreenRecordingGranted?: () => boolean;
  requestScreenRecording?: () => Promise<void>;
  readMacAgentDesktopPermissions?: () => Promise<AgentDesktopPermissions | null>;
  openExternal(url: string): Promise<void>;
  readMacNotificationAuth?: (bundleId: string) => Promise<"granted" | "denied" | "unknown">;
  isOnboardingCompleted(): boolean;
  setOnboardingCompleted(completed: boolean): void;
}

const DARWIN_VENTURA_MAJOR = 22;

const LEGACY_MAC_SETTINGS_URLS: Record<DesktopPermissionId, string> = {
  notifications: "x-apple.systempreferences:com.apple.preference.notifications",
  accessibility: "x-apple.systempreferences:com.apple.preference.security?Privacy_Accessibility",
  screen_recording: "x-apple.systempreferences:com.apple.preference.security?Privacy_ScreenCapture",
};

const WIN_SETTINGS_URLS: Partial<Record<DesktopPermissionId, string>> = {
  notifications: "ms-settings:notifications",
};

/**
 * Returns the macOS System Settings deep link for a permission.
 * Uses native ExtensionKit URLs on macOS 13+ (Darwin >= 22) so System Settings switches panes reliably.
 */
export function macSettingsUrl(
  id: DesktopPermissionId,
  bundleId: string,
  darwinRelease: string = os.release(),
): string {
  const major = Number.parseInt(darwinRelease.split(".")[0] ?? "", 10);
  if (Number.isFinite(major) && major >= DARWIN_VENTURA_MAJOR) {
    if (id === "notifications") {
      return `x-apple.systempreferences:com.apple.Notifications-Settings.extension?id=${encodeURIComponent(bundleId)}`;
    }
    if (id === "accessibility") {
      return "x-apple.systempreferences:com.apple.settings.PrivacySecurity.extension?Privacy_Accessibility";
    }
    return "x-apple.systempreferences:com.apple.settings.PrivacySecurity.extension?Privacy_ScreenCapture";
  }
  return LEGACY_MAC_SETTINGS_URLS[id];
}

/**
 * Probes macOS Notification Center preferences for the desktop app bundle.
 * Prefers `defaults export` to read live cfprefsd state, falling back to the on-disk plist.
 */
export async function probeMacNotificationAuth(bundleId: string): Promise<"granted" | "denied" | "unknown"> {
  try {
    const { stdout } = await execFileAsync("defaults", ["export", "com.apple.ncprefs", "-"], {
      timeout: 1_500,
      maxBuffer: 2 * 1024 * 1024,
    });
    return parseMacNotificationAuthXml(stdout, bundleId);
  } catch {
    // Fall back to reading the plist directly when defaults export is unavailable.
  }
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
      timeout: 5_000,
      maxBuffer: 512 * 1024,
    });
    return stdout;
  }
  const { stdout } = await execFileAsync(agentDesktopPath, args, {
    env: { ...process.env, AGENT_DESKTOP_HOME: agentDesktopHome },
    timeout: 5_000,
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

const SNAPSHOT_CACHE_TTL_MS = 5_000;

/**
 * Coordinates desktop OS permission checks, native prompts, test notifications, and System Settings
 * deep links so both first-launch onboarding and Desktop Settings share one source of truth.
 */
export class DesktopPermissionsService {
  private cachedSnapshot: DesktopPermissionsSnapshot | null = null;
  private cachedAt = 0;
  private inFlightSnapshot: Promise<DesktopPermissionsSnapshot> | null = null;

  constructor(private readonly backend: DesktopPermissionsBackend) {}

  /** Fast screen-recording check without running notification or helper-process probes. */
  screenRecordingState(): DesktopPermissionState {
    if (this.backend.platform !== "darwin") return "granted";
    const cached = this.cachedSnapshot?.items.find((item) => item.id === "screen_recording");
    if (cached && Date.now() - this.cachedAt < SNAPSHOT_CACHE_TTL_MS) {
      return cached.state;
    }
    return this.backend.isScreenRecordingGranted?.() ? "granted" : "denied";
  }

  async snapshot(options?: { force?: boolean }): Promise<DesktopPermissionsSnapshot> {
    const force = options?.force === true;
    const now = Date.now();
    if (!force && this.cachedSnapshot && now - this.cachedAt < SNAPSHOT_CACHE_TTL_MS) {
      return this.cachedSnapshot;
    }
    if (!force && this.inFlightSnapshot) {
      return this.inFlightSnapshot;
    }
    const pending = this.computeSnapshot();
    this.inFlightSnapshot = pending;
    try {
      const result = await pending;
      this.cachedSnapshot = result;
      this.cachedAt = Date.now();
      return result;
    } finally {
      if (this.inFlightSnapshot === pending) {
        this.inFlightSnapshot = null;
      }
    }
  }

  private async computeSnapshot(): Promise<DesktopPermissionsSnapshot> {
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
        return { snapshot: await this.snapshot({ force: true }), needsSettings: false, error: "unsupported" };
      }
      const result = await this.backend.sendTestNotification();
      const snapshot = await this.snapshot({ force: true });
      const current = snapshot.items.find((item) => item.id === "notifications");
      const needsSettings = !result.ok || current?.state === "denied";
      return {
        snapshot,
        needsSettings,
        ...(result.error ? { error: result.error } : {}),
      };
    }

    if (this.backend.platform === "darwin" && (id === "accessibility" || id === "screen_recording")) {
      if (id === "accessibility") {
        this.backend.isAccessibilityTrusted(true);
      } else {
        await this.backend.requestScreenRecording?.();
      }
      const snapshot = await this.snapshot({ force: true });
      const current = snapshot.items.find((item) => item.id === id);
      const needsSettings = current?.state !== "granted";
      if (needsSettings) {
        await this.openSettings(id);
      }
      return { snapshot, needsSettings };
    }

    return { snapshot: await this.snapshot({ force: true }), needsSettings: false };
  }

  async openSettings(id: DesktopPermissionId): Promise<boolean> {
    const url =
      this.backend.platform === "darwin"
        ? macSettingsUrl(id, this.backend.bundleId, this.backend.darwinRelease)
        : this.backend.platform === "win32"
          ? WIN_SETTINGS_URLS[id]
          : undefined;
    if (!url) return false;
    await this.backend.openExternal(url);
    return true;
  }

  async completeOnboarding(): Promise<DesktopPermissionsSnapshot> {
    this.backend.setOnboardingCompleted(true);
    return this.snapshot({ force: true });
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
      if (macAuth === "granted") {
        return { id: "notifications", state: "granted", canRequest: true, canOpenSettings };
      }
      if (macAuth === "denied" || lastError) {
        return {
          id: "notifications",
          state: "denied",
          canRequest: true,
          canOpenSettings,
          ...(lastError ? { error: lastError } : {}),
        };
      }
      if (this.backend.hasNotificationShown()) {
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
