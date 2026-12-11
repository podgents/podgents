import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, render, renderHook, screen, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";

import { TopicStagePanel, type TopicStageAgentOption } from "@/components/topics/TopicStagePanel";
import { TopicStageWindow } from "@/components/topics/TopicStageWindow";
import type { RemoteStageController } from "@/hooks/useBot";
import { useTopicRemoteStage, type UseTopicRemoteStageOptions } from "@/hooks/useTopicStage";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";
import * as topicStageApi from "@/lib/topicStage";
import {
  botBrowserSessionName,
  readTopicStageDisplayMode,
  TOPIC_STAGE_MODE_STORAGE_KEY,
  topicBrowserSessionName,
  writeTopicStageDisplayMode,
} from "@/lib/topicStage";

const AGENTS: TopicStageAgentOption[] = [
  {
    id: "849c4ce4-959c-4dd1-a814-2514e6e82485",
    name: "Gemini Neon",
    active: true,
    virtualDesktopEnabled: true,
    machineName: "mac-studio",
    machineState: "online",
  },
  {
    id: "4523938f-2b31-409e-8d8b-c7ced1eb8dd8",
    name: "Static Reviewer",
    active: false,
    virtualDesktopEnabled: false,
    machineName: "vps-tokyo",
    machineState: "online",
  },
];

function makeRemoteStage(overrides: Partial<RemoteStageController> = {}): RemoteStageController {
  return {
    supported: true,
    unsupportedReason: null,
    active: true,
    connectionState: "open",
    streamState: "live",
    sessionName: "topic-394662f9-849c4ce4",
    machineName: "mac-studio",
    viewerCount: 1,
    controller: null,
    youAreController: false,
    frame: {
      seq: 1,
      content_type: "image/jpeg",
      data: "ZmFrZQ==",
      width: 1280,
      height: 720,
      url: "https://github.com/podgents/podgents",
      title: "podgents",
      source: "stream",
      captured_at: "2026-12-09T06:40:00Z",
    },
    frameUrl: "https://github.com/podgents/podgents",
    frameTitle: "podgents",
    frameWidth: 1280,
    frameHeight: 720,
    errorReason: null,
    controlBusy: false,
    screenshotBusy: false,
    acquireControl: vi.fn(),
    releaseControl: vi.fn(),
    sendInput: vi.fn(),
    requestScreenshot: vi.fn(),
    saveScreenshot: vi.fn(async () => "topic-stage.jpg"),
    reconnect: vi.fn(),
    ...overrides,
  };
}

function wrap(node: ReactNode) {
  return (
    <PreferencesProvider>
      <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
        {node}
      </I18nProvider>
    </PreferencesProvider>
  );
}

beforeEach(() => {
  window.localStorage.removeItem(TOPIC_STAGE_MODE_STORAGE_KEY);
});

afterEach(() => {
  window.localStorage.removeItem(TOPIC_STAGE_MODE_STORAGE_KEY);
});

describe("topicStage helpers", () => {
  it("defaults topic stage display mode to embedded and persists window mode", () => {
    expect(readTopicStageDisplayMode()).toBe("embedded");
    writeTopicStageDisplayMode("window");
    expect(readTopicStageDisplayMode()).toBe("window");
    writeTopicStageDisplayMode("embedded");
    expect(readTopicStageDisplayMode()).toBe("embedded");
  });

  it("derives deterministic per-topic, per-agent and unified Bot browser session names", () => {
    expect(
      topicBrowserSessionName("394662f9-ca22-4691-a1b1-084c61d5634e", "849c4ce4-959c-4dd1-a814-2514e6e82485"),
    ).toBe("topic-394662f9-849c4ce4");
    expect(botBrowserSessionName("849c4ce4-959c-4dd1-a814-2514e6e82485")).toBe("bot-849c4ce4959c");
  });
});

describe("TopicStagePanel (embedded mode)", () => {
  it("renders agent switcher, embedded/window mode toggle, surface tabs, and takeover controls", () => {
    const onSelectAgent = vi.fn();
    const onDisplayModeChange = vi.fn();
    const onSurfaceChange = vi.fn();
    const onExpand = vi.fn();
    const onSaveScreenshot = vi.fn();
    const onClose = vi.fn();
    const remoteStage = makeRemoteStage();

    render(
      wrap(
        <TopicStagePanel
          agents={AGENTS}
          selectedAgentId={AGENTS[0]!.id}
          onSelectAgent={onSelectAgent}
          displayMode="embedded"
          onDisplayModeChange={onDisplayModeChange}
          surface="browser"
          surfaces={["browser", "virtual", "desktop"]}
          onSurfaceChange={onSurfaceChange}
          remoteStage={remoteStage}
          onExpand={onExpand}
          onSaveScreenshot={onSaveScreenshot}
          onClose={onClose}
        />,
      ),
    );

    // Embedded mode is active by default; switching to window invokes callback.
    expect(screen.getByRole("tab", { name: "内嵌" })).toHaveAttribute("aria-selected", "true");
    fireEvent.click(screen.getByRole("tab", { name: "窗口" }));
    expect(onDisplayModeChange).toHaveBeenCalledWith("window");

    // Multi-agent selector shows both agents and allows switching.
    fireEvent.click(screen.getByRole("tab", { name: /Static Reviewer/ }));
    expect(onSelectAgent).toHaveBeenCalledWith(AGENTS[1]!.id);

    // Surface switcher supports browser, virtual desktop, and local desktop.
    fireEvent.click(screen.getByRole("tab", { name: "虚拟桌面" }));
    expect(onSurfaceChange).toHaveBeenCalledWith("virtual");
    fireEvent.click(screen.getByRole("tab", { name: "本机桌面" }));
    expect(onSurfaceChange).toHaveBeenCalledWith("desktop");

    // Takeover and screenshot actions forward to controller.
    fireEvent.click(screen.getByRole("button", { name: "接管" }));
    expect(remoteStage.acquireControl).toHaveBeenCalledTimes(1);
    fireEvent.click(screen.getByRole("button", { name: "保存截图" }));
    expect(onSaveScreenshot).toHaveBeenCalledTimes(1);
    fireEvent.click(screen.getByRole("button", { name: "展开" }));
    expect(onExpand).toHaveBeenCalledTimes(1);
    fireEvent.click(screen.getByRole("button", { name: "关闭视窗" }));
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it("renders unified remote viewport, screenshot, and takeover controls on the host desktop surface", () => {
    const onSaveScreenshot = vi.fn();
    const remoteStage = makeRemoteStage({ sessionName: "desktop", streamState: "waiting_session", frame: null });

    render(
      wrap(
        <TopicStagePanel
          agents={AGENTS}
          selectedAgentId={AGENTS[0]!.id}
          onSelectAgent={vi.fn()}
          displayMode="embedded"
          onDisplayModeChange={vi.fn()}
          surface="desktop"
          surfaces={["browser", "virtual", "desktop"]}
          onSurfaceChange={vi.fn()}
          remoteStage={remoteStage}
          onExpand={vi.fn()}
          onSaveScreenshot={onSaveScreenshot}
          onClose={vi.fn()}
        />,
      ),
    );

    expect(screen.getByRole("tab", { name: "本机桌面" })).toHaveAttribute("aria-selected", "true");
    expect(screen.getAllByText("等待本机桌面画面").length).toBeGreaterThan(0);
    fireEvent.click(screen.getByRole("button", { name: "接管" }));
    expect(remoteStage.acquireControl).toHaveBeenCalledTimes(1);
    fireEvent.click(screen.getByRole("button", { name: "保存截图" }));
    expect(onSaveScreenshot).toHaveBeenCalledTimes(1);
  });
});

describe("TopicStageWindow (window mode)", () => {
  it("shows owning agent and topic title in floating window and docks back to embedded mode", () => {
    const onDockEmbedded = vi.fn();
    const onToggleExpanded = vi.fn();
    const onClose = vi.fn();

    render(
      wrap(
        <TopicStageWindow
          presentation="floating"
          topicTitle="话题小窗支持内嵌与窗口模式"
          agent={AGENTS[0]!}
          agents={AGENTS}
          onSelectAgent={vi.fn()}
          surface="browser"
          surfaces={["browser", "virtual"]}
          onSurfaceChange={vi.fn()}
          remoteStage={makeRemoteStage()}
          onDockEmbedded={onDockEmbedded}
          onToggleExpanded={onToggleExpanded}
          onSaveScreenshot={vi.fn()}
          onClose={onClose}
        />,
      ),
    );

    expect(screen.getByText("话题小窗支持内嵌与窗口模式")).toBeInTheDocument();
    expect(screen.getAllByText("Gemini Neon").length).toBeGreaterThan(0);

    fireEvent.click(screen.getByRole("button", { name: "内嵌" }));
    expect(onDockEmbedded).toHaveBeenCalledTimes(1);

    fireEvent.click(screen.getByRole("button", { name: "展开" }));
    expect(onToggleExpanded).toHaveBeenCalledWith(true);
  });
});

class FakeStageWebSocket {
  static CONNECTING = 0;
  static OPEN = 1;
  static CLOSING = 2;
  static CLOSED = 3;
  static instances: FakeStageWebSocket[] = [];

  readyState = FakeStageWebSocket.CONNECTING;
  sent: string[] = [];
  private listeners = new Map<string, Array<(ev: { data?: string }) => void>>();

  constructor(public url: string) {
    FakeStageWebSocket.instances.push(this);
  }

  addEventListener(type: string, cb: (ev: { data?: string }) => void) {
    const list = this.listeners.get(type) ?? [];
    list.push(cb);
    this.listeners.set(type, list);
  }

  send(data: string) {
    this.sent.push(data);
  }

  close() {
    this.readyState = FakeStageWebSocket.CLOSED;
  }

  emitOpen() {
    this.readyState = FakeStageWebSocket.OPEN;
    for (const cb of this.listeners.get("open") ?? []) cb({});
  }
}

describe("useTopicRemoteStage pending acquireControl lifecycle", () => {
  const originalWebSocket = globalThis.WebSocket;
  const baseConfig = { baseUrl: "http://localhost:8080", token: "tok", workspaceId: "ws-1" };

  beforeEach(() => {
    FakeStageWebSocket.instances = [];
    vi.stubGlobal("WebSocket", FakeStageWebSocket);
    vi.spyOn(topicStageApi, "createTopicStageTicket").mockImplementation(async (_cfg, _ws, _topic, body) => ({
      ticket: "tkt",
      expires_at: "2026-12-11T00:00:00Z",
      websocket_path: "/ws/stage",
      machine_id: "m1",
      machine_name: "mac-studio",
      session_name: body.session_name ?? "bot-849c4ce4959c",
    }));
  });

  afterEach(() => {
    vi.restoreAllMocks();
    vi.stubGlobal("WebSocket", originalWebSocket);
  });

  it("ignores acquireControl while unsupported and clears queued requests when closing or switching topics", async () => {
    const { result, rerender } = renderHook((props: UseTopicRemoteStageOptions) => useTopicRemoteStage(props), {
      initialProps: {
        config: baseConfig,
        topicId: "t1",
        agentId: "a1",
        sessionName: "bot-a1",
        supported: false,
        active: true,
        expanded: false,
      },
    });

    // Clicking takeover while offline/unsupported must not queue a future auto-acquire.
    act(() => {
      result.current.acquireControl("tk-offline");
    });

    rerender({
      config: baseConfig,
      topicId: "t1",
      agentId: "a1",
      sessionName: "bot-a1",
      supported: true,
      active: true,
      expanded: false,
    });
    await waitFor(() => expect(FakeStageWebSocket.instances.length).toBe(1));
    act(() => {
      FakeStageWebSocket.instances[0]!.emitOpen();
    });
    expect(FakeStageWebSocket.instances[0]!.sent).toEqual([]);

    // Queueing takeover while closed and then closing again clears stale pending acquire.
    rerender({
      config: baseConfig,
      topicId: "t1",
      agentId: "a1",
      sessionName: "bot-a1",
      supported: true,
      active: false,
      expanded: false,
    });
    act(() => {
      result.current.acquireControl("tk-stale", "bot-a1", "a1");
    });
    rerender({
      config: baseConfig,
      topicId: "t2",
      agentId: "a1",
      sessionName: "bot-a1",
      supported: true,
      active: true,
      expanded: false,
    });
    await waitFor(() => expect(FakeStageWebSocket.instances.length).toBe(2));
    act(() => {
      FakeStageWebSocket.instances[1]!.emitOpen();
    });
    expect(FakeStageWebSocket.instances[1]!.sent).toEqual([]);
  });

  it("preserves queued takeover acquire across surface and target-agent switch on open", async () => {
    const { result, rerender } = renderHook((props: UseTopicRemoteStageOptions) => useTopicRemoteStage(props), {
      initialProps: {
        config: baseConfig,
        topicId: "t1",
        agentId: "a1",
        sessionName: "topic-t1-a1",
        supported: false,
        active: false,
        expanded: false,
      } as UseTopicRemoteStageOptions,
    });

    // Clicking BotTakeoverCard for another online bot queues acquire for that target agent and virtual session.
    act(() => {
      result.current.acquireControl("tk-vdesktop", "__virtual_desktop__", "bot-2");
    });
    rerender({
      config: baseConfig,
      topicId: "t1",
      agentId: "bot-2",
      sessionName: "__virtual_desktop__",
      takeoverId: "tk-vdesktop",
      supported: true,
      active: true,
      expanded: true,
    });

    await waitFor(() => expect(FakeStageWebSocket.instances.length).toBe(1));
    act(() => {
      FakeStageWebSocket.instances[0]!.emitOpen();
    });
    expect(FakeStageWebSocket.instances[0]!.sent).toEqual([
      JSON.stringify({ type: "control_acquire", takeover_id: "tk-vdesktop" }),
    ]);
  });
});
