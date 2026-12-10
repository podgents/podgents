import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";

import { DesktopPane } from "@/components/settings/DesktopPane";
import {
  DesktopLiveStageProvider,
  EmbeddedLiveStageDock,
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
    setEmbeddedBounds: vi.fn(async () => true),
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
    bridge.liveStage.setEmbeddedBounds,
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

    fireEvent.click(floatingTab);
    await waitFor(() => expect(bridge.liveStage.setPresentation).toHaveBeenCalledWith("floating"));

    const openBtn = screen.getByRole("button", { name: "打开视窗" });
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

  it("内嵌模式活跃时在顶栏渲染动态胶囊并挂载内嵌视窗槽位", async () => {
    stageStatus = {
      ...stageStatus,
      visible: true,
      mode: "mini",
      presentation: "embedded",
      sessionCount: 1,
      activeSessionTitle: "github.com",
      activeSessionKind: "browser",
    };

    render(
      wrap(
        <DesktopLiveStageProvider>
          <TopbarLiveStagePill />
          <EmbeddedLiveStageDock />
        </DesktopLiveStageProvider>,
      ),
    );

    const pill = await screen.findByRole("button", { name: "github.com" });
    expect(pill).toHaveAttribute("aria-pressed", "true");
    expect(document.querySelector('[data-live-stage-slot="embedded"]')).not.toBeNull();

    fireEvent.click(pill);
    await waitFor(() => expect(bridge.liveStage.hide).toHaveBeenCalledTimes(1));
  });

  it("忽略 Tooltip 不误遮挡内嵌视窗，且在顶栏显隐变化时重新上报坐标", async () => {
    stageStatus = {
      ...stageStatus,
      visible: true,
      mode: "mini",
      presentation: "embedded",
      sessionCount: 1,
      activeSessionTitle: "github.com",
      activeSessionKind: "browser",
    };

    let mockTop = 68;
    const origRect = HTMLElement.prototype.getBoundingClientRect;
    vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(function (this: HTMLElement) {
      if (this.dataset?.liveStageSlot === "embedded") {
        return {
          x: 900,
          y: mockTop,
          left: 900,
          top: mockTop,
          right: 1348,
          bottom: mockTop + 320,
          width: 448,
          height: 320,
          toJSON: () => ({}),
        } as DOMRect;
      }
      if (this.hasAttribute?.("data-radix-popper-content-wrapper")) {
        return {
          x: 100,
          y: 100,
          left: 100,
          top: 100,
          right: 200,
          bottom: 130,
          width: 100,
          height: 30,
          toJSON: () => ({}),
        } as DOMRect;
      }
      return origRect.call(this);
    });

    const { rerender } = render(
      wrap(
        <DesktopLiveStageProvider>
          <EmbeddedLiveStageDock hasDesktopHeader={true} />
        </DesktopLiveStageProvider>,
      ),
    );

    await waitFor(() =>
      expect(bridge.liveStage.setEmbeddedBounds).toHaveBeenCalledWith({
        x: 900,
        y: 68,
        width: 448,
        height: 320,
        visible: true,
      }),
    );

    // Mount a Radix Tooltip popper wrapper; it must NOT occlude the embedded stage.
    const tooltipWrapper = document.createElement("div");
    tooltipWrapper.setAttribute("data-radix-popper-content-wrapper", "");
    const tooltipNode = document.createElement("div");
    tooltipNode.setAttribute("data-slot", "tooltip-content");
    tooltipNode.setAttribute("role", "tooltip");
    tooltipWrapper.appendChild(tooltipNode);
    document.body.appendChild(tooltipWrapper);

    await new Promise((resolve) => setTimeout(resolve, 20));
    expect(bridge.liveStage.setEmbeddedBounds).not.toHaveBeenCalledWith(
      expect.objectContaining({ visible: false }),
    );
    tooltipWrapper.remove();

    // Switching desktop header visibility (e.g. navigating to/from Console) re-syncs y coordinate.
    mockTop = 14;
    rerender(
      wrap(
        <DesktopLiveStageProvider>
          <EmbeddedLiveStageDock hasDesktopHeader={false} />
        </DesktopLiveStageProvider>,
      ),
    );

    await waitFor(() =>
      expect(bridge.liveStage.setEmbeddedBounds).toHaveBeenCalledWith({
        x: 900,
        y: 14,
        width: 448,
        height: 320,
        visible: true,
      }),
    );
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
