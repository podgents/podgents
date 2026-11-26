import { describe, expect, it, vi } from "vitest";

import {
  DesktopPermissionsService,
  parseMacNotificationAuthXml,
  type DesktopPermissionsBackend,
} from "../src/permissions";

function makeBackend(overrides: Partial<DesktopPermissionsBackend> = {}): DesktopPermissionsBackend {
  let onboardingCompleted = false;
  return {
    platform: "darwin",
    bundleId: "ai.podgents.desktop",
    isNotificationSupported: () => true,
    hasNotificationShown: () => false,
    lastNotificationError: () => null,
    sendTestNotification: vi.fn(async () => ({ ok: true })),
    isAccessibilityTrusted: vi.fn(() => false),
    openExternal: vi.fn(async () => undefined),
    readMacNotificationAuth: vi.fn<NonNullable<DesktopPermissionsBackend["readMacNotificationAuth"]>>(async () => "unknown"),
    isOnboardingCompleted: () => onboardingCompleted,
    setOnboardingCompleted: (completed) => {
      onboardingCompleted = completed;
    },
    ...overrides,
  };
}

describe("macOS notification plist parser", () => {
  it("reads the auth state of the matching bundle id", () => {
    const xml = `
      <dict>
        <key>auth</key><integer>7</integer>
        <key>bundle-id</key><string>ai.podgents.desktop</string>
        <key>flags</key><integer>310386702</integer>
        <key>src</key>
        <array>
          <dict><key>flags</key><integer>33554432</integer></dict>
        </array>
      </dict>
      <dict>
        <key>auth</key><integer>0</integer>
        <key>bundle-id</key><string>ai.podgents.disabled</string>
        <key>flags</key><integer>268443662</integer>
      </dict>
    `;
    expect(parseMacNotificationAuthXml(xml, "ai.podgents.desktop")).toBe("granted");
    expect(parseMacNotificationAuthXml(xml, "ai.podgents.disabled")).toBe("denied");
    expect(parseMacNotificationAuthXml(xml, "missing.bundle")).toBe("unknown");
  });

  it("treats any non-zero auth as allowed whatever the flags are", () => {
    const xml = `
      <dict>
        <key>auth</key><integer>7</integer>
        <key>bundle-id</key><string>ai.podgents.desktop</string>
        <key>flags</key><integer>310386702</integer>
      </dict>
      <dict>
        <key>auth</key><integer>4</integer>
        <key>bundle-id</key><string>ai.podgents.desktop.alt</string>
        <key>flags</key><integer>276832270</integer>
      </dict>
    `;
    expect(parseMacNotificationAuthXml(xml, "ai.podgents.desktop")).toBe("granted");
    expect(parseMacNotificationAuthXml(xml, "ai.podgents.desktop.alt")).toBe("granted");
  });
});

describe("DesktopPermissionsService", () => {
  it("returns darwin permissions and persists onboarding completion", async () => {
    const backend = makeBackend({
      readMacNotificationAuth: async () => "granted",
      isAccessibilityTrusted: () => false,
      isScreenRecordingGranted: () => true,
    });
    const service = new DesktopPermissionsService(backend);

    const first = await service.snapshot();
    expect(first.onboardingCompleted).toBe(false);
    expect(first.items.map((item) => [item.id, item.state])).toEqual([
      ["notifications", "granted"],
      ["accessibility", "denied"],
      ["screen_recording", "granted"],
    ]);

    const done = await service.completeOnboarding();
    expect(done.onboardingCompleted).toBe(true);
  });

  it("does not treat prior session delivery as granted when macOS notifications are disabled or failed", async () => {
    const deniedBackend = makeBackend({
      hasNotificationShown: () => true,
      readMacNotificationAuth: async () => "denied",
    });
    const deniedSnap = await new DesktopPermissionsService(deniedBackend).snapshot();
    expect(deniedSnap.items[0]?.state).toBe("denied");

    const failedBackend = makeBackend({
      hasNotificationShown: () => true,
      lastNotificationError: () => "notifications disabled",
      readMacNotificationAuth: async () => "unknown",
    });
    const failedSnap = await new DesktopPermissionsService(failedBackend).snapshot();
    expect(failedSnap.items[0]?.state).toBe("denied");
  });

  it("prefers agent-desktop accessibility state over electron main process state", async () => {
    const deniedBackend = makeBackend({
      isAccessibilityTrusted: () => true,
      readMacAgentDesktopPermissions: async () => ({
        accessibility: "denied",
        screenRecording: "granted",
      }),
    });
    const deniedSnap = await new DesktopPermissionsService(deniedBackend).snapshot();
    expect(deniedSnap.items.map((item) => [item.id, item.state])).toEqual([
      ["notifications", "prompt"],
      ["accessibility", "denied"],
      ["screen_recording", "granted"],
    ]);

    const grantedBackend = makeBackend({
      isAccessibilityTrusted: () => false,
      readMacAgentDesktopPermissions: async () => ({
        accessibility: "granted",
        screenRecording: "granted",
      }),
    });
    const grantedSnap = await new DesktopPermissionsService(grantedBackend).snapshot();
    expect(grantedSnap.items.map((item) => [item.id, item.state])).toEqual([
      ["notifications", "prompt"],
      ["accessibility", "granted"],
      ["screen_recording", "granted"],
    ]);
  });

  it("omits macOS-only permissions on non-darwin platforms", async () => {
    const backend = makeBackend({ platform: "linux" });
    const service = new DesktopPermissionsService(backend);
    const snap = await service.snapshot();
    expect(snap.items).toHaveLength(1);
    expect(snap.items[0]?.id).toBe("notifications");
    expect(snap.items[0]?.canOpenSettings).toBe(false);
  });

  it("triggers native prompts and opens OS settings panes", async () => {
    const openExternal = vi.fn(async () => undefined);
    let accessibilityTrusted = false;
    const isAccessibilityTrusted = vi.fn((prompt: boolean) => {
      if (prompt) accessibilityTrusted = true;
      return accessibilityTrusted;
    });
    const sendTestNotification = vi.fn(async () => ({ ok: false, error: "denied" }));
    const requestMacDesktopGuide = vi.fn(async () => false);
    const backend = makeBackend({
      openExternal,
      isAccessibilityTrusted,
      sendTestNotification,
      requestMacDesktopGuide,
      readMacNotificationAuth: async () => "denied",
    });
    const service = new DesktopPermissionsService(backend);

    const notifResult = await service.request("notifications");
    expect(sendTestNotification).toHaveBeenCalledTimes(1);
    expect(notifResult.needsSettings).toBe(true);
    expect(notifResult.error).toBe("denied");

    const accessResult = await service.request("accessibility");
    expect(requestMacDesktopGuide).toHaveBeenCalledTimes(1);
    expect(isAccessibilityTrusted).toHaveBeenCalledWith(true);
    expect(accessResult.needsSettings).toBe(false);

    const screenResult = await service.request("screen_recording");
    expect(requestMacDesktopGuide).toHaveBeenCalledTimes(2);
    expect(openExternal).toHaveBeenCalledWith(
      "x-apple.systempreferences:com.apple.preference.security?Privacy_ScreenCapture",
    );
    expect(screenResult.needsSettings).toBe(true);

    const guidedService = new DesktopPermissionsService(
      makeBackend({
        isAccessibilityTrusted,
        requestMacDesktopGuide: async () => true,
      }),
    );
    isAccessibilityTrusted.mockClear();
    await guidedService.request("accessibility");
    expect(isAccessibilityTrusted).not.toHaveBeenCalledWith(true);

    await service.openSettings("accessibility");
    expect(openExternal).toHaveBeenCalledWith(
      "x-apple.systempreferences:com.apple.preference.security?Privacy_Accessibility",
    );
  });
});
