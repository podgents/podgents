import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";

import { DesktopPane } from "@/components/settings/DesktopPane";
import {
  DesktopLiveStageProvider,
  ForegroundRequestToastHost,
  TopbarLiveStagePill,
} from "@/components/shell/DesktopLiveStageHost";
import { MessageStream } from "@/components/topics/MessageStream";
import { buildDirectory } from "@/components/topics/directory";
import { ToastProvider } from "@/components/ui/toast";
import type { Topic } from "@/lib/conversation";
import type { DesktopLiveStagePresentation, DesktopLiveStageStatus } from "@/lib/desktop";
import { I18nProvider } from "@/lib/i18n";
import { SessionProvider } from "@/lib/session";
import { PreferencesProvider } from "@/providers/preferences";

let stageStatus: DesktopLiveStageStatus;

const bridge = {
  version: "0.1.0",
  platform: "darwin",
  checkForUpdates: vi.fn(async () => undefined),
  liveStage: {
    status: vi.fn(async () => stageStatus),
    setEnabled: vi.fn(async (enabled: boolean) => {
      stageStatus = { ...stageStatus, enabled };
      return stageStatus;
    }),
    setPresentation: vi.fn(async (presentation: DesktopLiveStagePresentation) => {
      stageStatus = { ...stageStatus, presentation };
      return stageStatus;
    }),
    setDesktopCursorOverlay: vi.fn(async (desktopCursorOverlay: boolean) => {
      stageStatus = { ...stageStatus, desktopCursorOverlay };
      return stageStatus;
    }),
    setForegroundApprovalRequired: vi.fn(async (foregroundApprovalRequired: boolean) => {
      stageStatus = { ...stageStatus, foregroundApprovalRequired };
      return stageStatus;
    }),
    approveForeground: vi.fn(async () => true),
    denyForeground: vi.fn(async () => true),
    reclaimForeground: vi.fn(async () => true),
    open: vi.fn(async (mode: "mini" | "expanded" = "mini") => {
      stageStatus = { ...stageStatus, visible: true, mode };
      return stageStatus;
    }),
    hide: vi.fn(async () => {
      stageStatus = { ...stageStatus, visible: false, mode: "hidden" };
      return stageStatus;
    }),
    onStatus: vi.fn(() => () => undefined),
  },
};

function wrap(node: ReactNode) {
  return (
    <SessionProvider baseUrl="">
      <PreferencesProvider>
        <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
          <ToastProvider>{node}</ToastProvider>
        </I18nProvider>
      </PreferencesProvider>
    </SessionProvider>
  );
}

beforeEach(() => {
  stageStatus = {
    enabled: true,
    visible: false,
    mode: "hidden",
    presentation: "embedded",
    sessionCount: 0,
    desktopCursorOverlay: false,
    supportsDesktopCursorOverlay: true,
    foregroundApprovalRequired: true,
  };
  (window as Window & { podgentsDesktop?: typeof bridge }).podgentsDesktop = bridge;
  for (const fn of [
    bridge.liveStage.status,
    bridge.liveStage.setEnabled,
    bridge.liveStage.setPresentation,
    bridge.liveStage.setDesktopCursorOverlay,
    bridge.liveStage.setForegroundApprovalRequired,
    bridge.liveStage.approveForeground,
    bridge.liveStage.denyForeground,
    bridge.liveStage.reclaimForeground,
    bridge.liveStage.open,
    bridge.liveStage.hide,
  ]) {
    fn.mockClear();
  }
});

afterEach(() => {
  delete (window as Window & { podgentsDesktop?: typeof bridge }).podgentsDesktop;
  vi.restoreAllMocks();
});

describe("桌面端运行视窗设置与内嵌宿主", () => {
  it("默认选中内嵌模式，支持切换小窗与各项开关", async () => {
    render(wrap(<DesktopPane />));

    expect(await screen.findByText("运行视窗")).toBeInTheDocument();
    const embeddedTab = screen.getByRole("tab", { name: "内嵌" });
    const floatingTab = screen.getByRole("tab", { name: "小窗" });
    expect(embeddedTab).toHaveAttribute("aria-selected", "true");
    expect(floatingTab).toHaveAttribute("aria-selected", "false");
    expect(screen.queryByRole("button", { name: "打开视窗" })).not.toBeInTheDocument();
    expect(screen.queryByRole("switch", { name: "自动显示" })).not.toBeInTheDocument();

    fireEvent.click(floatingTab);
    await waitFor(() => expect(bridge.liveStage.setPresentation).toHaveBeenCalledWith("floating"));

    const openBtn = await screen.findByRole("button", { name: "打开视窗" });
    fireEvent.click(openBtn);
    await waitFor(() => expect(bridge.liveStage.open).toHaveBeenCalledWith("mini"));
    expect(await screen.findByRole("button", { name: "隐藏视窗" })).toBeInTheDocument();

    const autoSwitch = screen.getByRole("switch", { name: "自动显示" });
    fireEvent.click(autoSwitch);
    await waitFor(() => expect(bridge.liveStage.setEnabled).toHaveBeenCalledWith(false));

    const approvalSwitch = screen.getByRole("switch", { name: "前台操作前询问" });
    expect(approvalSwitch).toHaveAttribute("aria-checked", "true");
    fireEvent.click(approvalSwitch);
    await waitFor(() => expect(bridge.liveStage.setForegroundApprovalRequired).toHaveBeenCalledWith(false));

    const cursorSwitch = screen.getByRole("switch", { name: "主桌面光标" });
    fireEvent.click(cursorSwitch);
    await waitFor(() => expect(bridge.liveStage.setDesktopCursorOverlay).toHaveBeenCalledWith(true));
  });

  it("不支持主桌面光标的平台（如 Linux）不展示主桌面光标开关", async () => {
    stageStatus = {
      ...stageStatus,
      supportsDesktopCursorOverlay: false,
    };
    render(wrap(<DesktopPane />));

    expect(await screen.findByText("运行视窗")).toBeInTheDocument();
    expect(screen.queryByRole("switch", { name: "主桌面光标" })).not.toBeInTheDocument();
  });

  it("内嵌模式活跃时顶栏胶囊跳转到对应话题，不触发全局小窗开关", async () => {
    window.location.hash = "#/agents";
    stageStatus = {
      ...stageStatus,
      visible: false,
      mode: "hidden",
      presentation: "embedded",
      sessionCount: 1,
      activeSessionTitle: "Notes",
      activeSessionKind: "desktop",
      activeSessionAgentId: "agent-1",
      activeSessionAgentName: "OpsBot",
      activeSessionTopicId: "topic-9",
      activeSessionTopicTitle: "自动化排查",
    };

    render(
      wrap(
        <DesktopLiveStageProvider>
          <TopbarLiveStagePill />
        </DesktopLiveStageProvider>,
      ),
    );

    const pill = await screen.findByRole("button", { name: "OpsBot · 自动化排查" });
    fireEvent.click(pill);
    expect(window.location.hash).toBe("#/topics/topic-9");
    expect(bridge.liveStage.open).not.toHaveBeenCalled();
    expect(bridge.liveStage.hide).not.toHaveBeenCalled();
  });

  it("小窗模式活跃时在顶栏渲染动态胶囊并控制独立小窗显隐", async () => {
    stageStatus = {
      ...stageStatus,
      visible: true,
      mode: "mini",
      presentation: "floating",
      sessionCount: 1,
      activeSessionTitle: "github.com",
      activeSessionKind: "browser",
    };

    render(
      wrap(
        <DesktopLiveStageProvider>
          <TopbarLiveStagePill />
        </DesktopLiveStageProvider>,
      ),
    );

    const pill = await screen.findByRole("button", { name: "github.com" });
    expect(pill).toHaveAttribute("aria-pressed", "true");

    fireEvent.click(pill);
    await waitFor(() => expect(bridge.liveStage.hide).toHaveBeenCalledTimes(1));
  });

  it("在消息流内渲染前台操作审批卡片并抑制重复全局浮条，离开对应话题时展示兜底浮条", async () => {
    const topic: Topic = {
      id: "topic-fg-1",
      workspace_id: "ws-1",
      title: "自动化排查",
      mode: "free",
      status: "in_progress",
      visibility: "public",
      owner: { kind: "user", id: "u-1" },
      participants: [{ kind: "agent", id: "agent-1", role: "member" }],
      subtopics: [],
      watermark: 0,
      pending_work: 0,
      created_by: "u-1",
      version: 1,
      created_at: "2026-12-10T00:00:00Z",
      updated_at: "2026-12-10T00:00:00Z",
    };
    const directory = buildDirectory(topic, [], []);

    stageStatus = {
      ...stageStatus,
      visible: false,
      mode: "hidden",
      presentation: "embedded",
      foregroundPending: true,
      foreground: {
        kind: "pending",
        id: "fg-req-1",
        appName: "Notes",
        previousApp: "Code",
        reason: "Export summary PDF",
        command: "click",
        agentId: "agent-1",
        agentName: "OpsBot",
        topicId: "topic-fg-1",
        topicTitle: "自动化排查",
        requestedAt: Date.now(),
        expiresAt: Date.now() + 90_000,
        queuedCount: 2,
      },
    };

    const { rerender } = render(
      wrap(
        <DesktopLiveStageProvider>
          <MessageStream
            topic={topic}
            messages={[]}
            workStates={[]}
            runs={[]}
            operations={[]}
            directory={directory}
            currentUserId="u-1"
            decidingId={null}
            decideFailure={null}
            onDecide={vi.fn()}
            onOpenSubtopic={vi.fn()}
            onDownload={vi.fn()}
            onPreviewAttachment={vi.fn()}
            hasEarlier={false}
            loadingEarlier={false}
            onLoadEarlier={vi.fn()}
          />
          <ForegroundRequestToastHost />
        </DesktopLiveStageProvider>,
      ),
    );

    const allowBtn = await screen.findByRole("button", { name: "允许切换" });
    expect(document.querySelector('[data-foreground-card="pending"]')).not.toBeNull();
    expect(screen.getByText("+2")).toBeInTheDocument();
    expect(document.querySelector("[data-foreground-toast]")).toBeNull();

    fireEvent.click(allowBtn);
    await waitFor(() => expect(bridge.liveStage.approveForeground).toHaveBeenCalledWith("fg-req-1"));

    // Verify notice settlement outcomes map cleanly (reclaimed / restored / denied / expired).
    for (const [outcome, expectedText] of [
      ["reclaimed", "已切回 Code"],
      ["restored", "已切回 Code"],
      ["denied", "已拒绝切到 Notes"],
      ["expired", "切到 Notes 已超时"],
    ] as const) {
      stageStatus = {
        ...stageStatus,
        foregroundPending: false,
        foregroundActive: false,
        foreground: {
          kind: "notice",
          outcome,
          appName: "Notes",
          previousApp: "Code",
          agentId: "agent-1",
          agentName: "OpsBot",
          topicId: "topic-fg-1",
          at: Date.now(),
        },
      };
      rerender(
        wrap(
          <DesktopLiveStageProvider key={outcome}>
            <MessageStream
              topic={topic}
              messages={[]}
              workStates={[]}
              runs={[]}
              operations={[]}
              directory={directory}
              currentUserId="u-1"
              decidingId={null}
              decideFailure={null}
              onDecide={vi.fn()}
              onOpenSubtopic={vi.fn()}
              onDownload={vi.fn()}
              onPreviewAttachment={vi.fn()}
              hasEarlier={false}
              loadingEarlier={false}
              onLoadEarlier={vi.fn()}
            />
          </DesktopLiveStageProvider>,
        ),
      );
      expect(await screen.findByText(expectedText)).toBeInTheDocument();
    }

    // Restore pending state and unmount MessageStream: fallback toast renders for actionability.
    stageStatus = {
      ...stageStatus,
      foregroundPending: true,
      foreground: {
        kind: "pending",
        id: "fg-req-2",
        appName: "Notes",
        previousApp: "Code",
        reason: "Export summary PDF",
        command: "click",
        agentId: "agent-1",
        agentName: "OpsBot",
        topicId: "topic-fg-1",
        topicTitle: "自动化排查",
        requestedAt: Date.now(),
        expiresAt: Date.now() + 90_000,
        queuedCount: 0,
      },
    };
    rerender(
      wrap(
        <DesktopLiveStageProvider key="toast-fallback">
          <ForegroundRequestToastHost />
        </DesktopLiveStageProvider>,
      ),
    );

    const toastAllow = await screen.findByRole("button", { name: "允许切换" });
    expect(document.querySelector("[data-foreground-toast]")).not.toBeNull();
    fireEvent.click(toastAllow);
    await waitFor(() => expect(bridge.liveStage.approveForeground).toHaveBeenCalledWith("fg-req-2"));
  });
});
