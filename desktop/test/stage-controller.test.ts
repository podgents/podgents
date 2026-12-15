import { describe, expect, it, vi } from "vitest";

const ipcHandlers = new Map<string, (...args: unknown[]) => unknown>();

const windowMocks = {
  show: vi.fn(),
  showInactive: vi.fn(),
  hide: vi.fn(),
  focus: vi.fn(),
  destroy: vi.fn(),
  isDestroyed: vi.fn(() => false),
  isVisible: vi.fn(() => false),
  setResizable: vi.fn(),
  setMinimumSize: vi.fn(),
  setSkipTaskbar: vi.fn(),
  setAlwaysOnTop: vi.fn(),
  setVisibleOnAllWorkspaces: vi.fn(),
  setBounds: vi.fn(),
  getBounds: vi.fn(() => ({ x: 0, y: 0, width: 344, height: 228 })),
  removeMenu: vi.fn(),
  setMenuBarVisibility: vi.fn(),
  loadFile: vi.fn(async () => undefined),
  on: vi.fn(),
  getMediaSourceId: vi.fn(() => "window:1:0"),
  webContents: {
    id: 1,
    on: vi.fn(),
    send: vi.fn(),
    isDestroyed: vi.fn(() => false),
    session: {},
  },
};

vi.mock("electron", () => ({
  app: {
    getAppPath: () => "/tmp",
  },
  BrowserWindow: vi.fn(() => windowMocks),
  desktopCapturer: {
    getSources: vi.fn(async () => []),
  },
  ipcMain: {
    handle: vi.fn((channel: string, handler: (...args: unknown[]) => unknown) => {
      ipcHandlers.set(channel, handler);
    }),
  },
  nativeTheme: {
    shouldUseDarkColors: false,
  },
  screen: {
    getPrimaryDisplay: () => ({ workArea: { x: 0, y: 0, width: 1440, height: 900 } }),
    getDisplayMatching: () => ({ workArea: { x: 0, y: 0, width: 1440, height: 900 } }),
  },
  shell: {
    openExternal: vi.fn(async () => undefined),
  },
}));

import { StageWindowController } from "../src/stage-window";

describe("StageWindowController attribution and open-topic routing", () => {
  it("exposes topic and agent provenance on status snapshots and routes open-topic IPC", () => {
    ipcHandlers.clear();
    const openedTopics: string[] = [];

    const controller = new StageWindowController({
      platform: "darwin",
      locale: () => "zh-CN",
      initialEnabled: true,
      initialPresentation: "embedded",
      initialDesktopCursorOverlay: false,
      agentDesktopBinary: "/bin/true",
      agentDesktopHome: "/tmp",
      getScreenRecordingState: async () => "granted",
      requestScreenRecordingPermission: async () => undefined,
      onSavePreferences: () => undefined,
      onDesktopCursorOverlayChange: () => undefined,
      onOpenTopic: (topicId) => openedTopics.push(topicId),
      onStatusChange: () => undefined,
    });
    controller.registerIpc();

    expect(controller.status().presentation).toBe("embedded");

    controller.updateSnapshot({
      sessions: [
        {
          id: "browser:topic-394662f9-849c4ce4",
          kind: "browser",
          sessionName: "topic-394662f9-849c4ce4",
          title: "github.com",
          url: "https://github.com",
          streamPort: 62000,
          topicId: "394662f9-ca22-4691-a1b1-084c61d5634e",
          topicTitle: "话题小窗支持内嵌与窗口模式",
          agentId: "849c4ce4-959c-4dd1-a814-2514e6e82485",
          agentName: "Gemini Neon",
          updatedAt: Date.now(),
          active: true,
        },
      ],
      hasActiveSessions: true,
      lastActivityAt: Date.now(),
    });

    const status = controller.status();
    expect(status.activeSessionTopicId).toBe("394662f9-ca22-4691-a1b1-084c61d5634e");
    expect(status.activeSessionTopicTitle).toBe("话题小窗支持内嵌与窗口模式");
    expect(status.activeSessionAgentId).toBe("849c4ce4-959c-4dd1-a814-2514e6e82485");
    expect(status.activeSessionAgentName).toBe("Gemini Neon");
    expect(status.sessions).toHaveLength(1);
    expect(status.sessions[0]).toMatchObject({
      topicId: "394662f9-ca22-4691-a1b1-084c61d5634e",
      topicTitle: "话题小窗支持内嵌与窗口模式",
      agentName: "Gemini Neon",
    });

    // Switch to floating window so windowMocks becomes a trusted stage sender, then invoke open-topic IPC.
    controller.setPresentation("floating", true);
    const handler = ipcHandlers.get("podgents:stage:open-topic");
    expect(handler).toBeTypeOf("function");
    expect(handler?.({ sender: windowMocks.webContents }, "394662f9-ca22-4691-a1b1-084c61d5634e")).toBe(true);
    expect(openedTopics).toEqual(["394662f9-ca22-4691-a1b1-084c61d5634e"]);
  });

  it("never auto-opens floating or docked overlays in embedded mode for sessions or foreground prompts", () => {
    windowMocks.showInactive.mockClear();
    windowMocks.show.mockClear();

    const controller = new StageWindowController({
      platform: "darwin",
      locale: () => "zh-CN",
      initialEnabled: true,
      initialPresentation: "embedded",
      initialDesktopCursorOverlay: false,
      agentDesktopBinary: "/bin/true",
      agentDesktopHome: "/tmp",
      getScreenRecordingState: async () => "granted",
      requestScreenRecordingPermission: async () => undefined,
      onSavePreferences: () => undefined,
      onDesktopCursorOverlayChange: () => undefined,
      onStatusChange: () => undefined,
    });

    controller.updateSnapshot({
      sessions: [
        {
          id: "desktop:s1",
          kind: "desktop",
          sessionId: "s1",
          title: "Notes",
          appName: "Notes",
          lastCommand: "snapshot",
          status: "running",
          recentActions: [],
          agentId: "agent-1",
          agentName: "OpsBot",
          topicId: "topic-1",
          updatedAt: Date.now(),
          active: true,
        },
      ],
      hasActiveSessions: true,
      lastActivityAt: Date.now(),
    });

    expect(controller.status().visible).toBe(false);
    expect(controller.status().mode).toBe("hidden");
    expect(windowMocks.showInactive).not.toHaveBeenCalled();

    controller.updateForegroundState({
      kind: "pending",
      id: "fg-1",
      appName: "Notes",
      agentId: "agent-1",
      agentName: "OpsBot",
      topicId: "topic-1",
      requestedAt: 1000,
      expiresAt: 121_000,
      queuedCount: 0,
    });

    const status = controller.status();
    expect(status.visible).toBe(false);
    expect(status.mode).toBe("hidden");
    expect(status.foregroundPending).toBe(true);
    expect(status.foreground).toMatchObject({ kind: "pending", id: "fg-1", appName: "Notes", topicId: "topic-1" });
    expect(windowMocks.showInactive).not.toHaveBeenCalled();

    // Explicit open() and toggle() in embedded mode stay hidden rather than popping a floating window.
    expect(controller.open("mini").visible).toBe(false);
    expect(controller.open("expanded").visible).toBe(false);
    expect(controller.toggle().visible).toBe(false);
    expect(windowMocks.show).not.toHaveBeenCalled();
    expect(windowMocks.showInactive).not.toHaveBeenCalled();

    // Floating mode still auto-opens when active sessions arrive and hides cleanly when returning to embedded.
    controller.setPresentation("floating", true);
    expect(controller.status().visible).toBe(true);
    expect(controller.status().mode).toBe("mini");

    controller.open("expanded");
    expect(controller.status().mode).toBe("expanded");

    controller.setPresentation("embedded", true);
    expect(controller.status().visible).toBe(false);
    expect(controller.status().mode).toBe("hidden");
  });

  it("reports zero active sessions when only idle background browser or virtual desktop sessions remain", () => {
    const controller = new StageWindowController({
      platform: "darwin",
      locale: () => "zh-CN",
      initialEnabled: true,
      initialPresentation: "embedded",
      initialDesktopCursorOverlay: false,
      agentDesktopBinary: "/bin/true",
      agentDesktopHome: "/tmp",
      getScreenRecordingState: async () => "granted",
      requestScreenRecordingPermission: async () => undefined,
      onSavePreferences: () => undefined,
      onDesktopCursorOverlayChange: () => undefined,
      onStatusChange: () => undefined,
    });

    controller.updateSnapshot({
      sessions: [
        {
          id: "browser:bot-1",
          kind: "browser",
          sessionName: "bot-1",
          title: "mail.podgents.com",
          url: "https://mail.podgents.com",
          streamPort: 62000,
          topicId: "topic-home",
          agentId: "bot-1",
          agentName: "OpsBot",
          updatedAt: Date.now(),
          active: false,
        },
      ],
      hasActiveSessions: false,
      lastActivityAt: 0,
    });

    const status = controller.status();
    expect(status.sessionCount).toBe(0);
    expect(status.activeSessionTopicId).toBeUndefined();
    expect(status.activeSessionAgentId).toBeUndefined();
    expect(status.sessions).toHaveLength(1);
    expect(status.sessions[0]?.active).toBe(false);
  });
});
