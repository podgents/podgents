import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import type { ReactNode } from "react";

import { TopicStagePanel, type TopicStageAgentOption } from "@/components/topics/TopicStagePanel";
import { TopicStageWindow } from "@/components/topics/TopicStageWindow";
import type { RemoteStageController } from "@/hooks/useBot";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";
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
          localDesktopSession={{
            id: "desktop:s1",
            kind: "desktop",
            title: "Finder",
            appName: "Finder",
            lastCommand: "click",
            recentActions: ["snapshot", "click"],
            active: true,
            updatedAt: Date.now(),
          }}
          localDesktopPreview={null}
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
          localDesktopSession={null}
          localDesktopPreview={null}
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
