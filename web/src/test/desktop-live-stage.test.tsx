import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";

import { DesktopPane } from "@/components/settings/DesktopPane";
import {
  DesktopLiveStageProvider,
  ForegroundRequestToastHost,
  resolveLiveStageTarget,
  TopbarLiveStagePill,
} from "@/components/shell/DesktopLiveStageHost";
import { MessageStream } from "@/components/topics/MessageStream";
import { TopicConversationPane } from "@/components/topics/TopicConversationPane";
import { buildDirectory } from "@/components/topics/directory";
import { ToastProvider } from "@/components/ui/toast";
import type { Agent, Machine } from "@/lib/catalog";
import type { Topic } from "@/lib/conversation";
import type { DesktopLiveStagePresentation, DesktopLiveStageStatus } from "@/lib/desktop";
import { I18nProvider } from "@/lib/i18n";
import { SessionProvider } from "@/lib/session";
import { BotDockProvider, useOptionalBotDock } from "@/providers/botDock";
import { PreferencesProvider } from "@/providers/preferences";
import { TopicDrawerProvider, useOptionalTopicDrawer } from "@/providers/topicDrawer";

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

  it("内嵌模式点击图标时：Agent 话题打开话题侧栏、Bot 打开 Bot 侧栏，均不跳转页面，且悬停展示详情", async () => {
    const botAgent: Agent = {
      id: "bot-1",
      name: "PodGents 官方运营",
      description: "",
      visibility: "public",
      public: true,
      enabled: true,
      can_use: true,
      config_version: 1,
      runtime_kind: "machine",
      machine_id: "m1",
      tool: "claude-code",
      model: "claude-sonnet-4",
      thinking_level: "",
      fast_mode: false,
      launch_args: [],
      role_prompt: "",
      work_dir: "",
      my_permission_points: [],
      grantable_permission_points: [],
      skills: [],
      runtime_skills: [],
      mcp_servers: [],
      variables: [],
      avatar: "",
      created_by: "u-1",
      created_at: "2026-12-10T00:00:00Z",
      updated_at: "2026-12-10T00:00:00Z",
      runtime: { machine_state: "online", capabilities: [], blockers: [] },
      bot: {
        enabled: true,
        autonomy_paused: false,
        state: "working",
        home_topic_id: "topic-bot-home",
      },
    };

    expect(
      resolveLiveStageTarget({ agentId: "bot-1", topicId: "topic-bot-home", kind: "browser" }, [botAgent]),
    ).toEqual({ kind: "bot", agentId: "bot-1", surface: "browser" });
    expect(
      resolveLiveStageTarget({ topicId: "topic-bot-home", kind: "virtual" }, [botAgent]),
    ).toEqual({ kind: "bot", agentId: "bot-1", surface: "virtual" });
    expect(
      resolveLiveStageTarget({ agentId: "agent-2", topicId: "topic-9", kind: "desktop" }, [botAgent]),
    ).toEqual({ kind: "topic", topicId: "topic-9", agentId: "agent-2", surface: "desktop" });
    expect(
      resolveLiveStageTarget({ agentId: "bot-1", topicId: "topic-shared-7", kind: "browser" }, [botAgent]),
    ).toEqual({ kind: "topic", topicId: "topic-shared-7", agentId: "bot-1", surface: "browser" });

    window.location.hash = "#/agents";
    stageStatus = {
      ...stageStatus,
      visible: false,
      mode: "hidden",
      presentation: "embedded",
      sessionCount: 2,
      activeSessionTitle: "Notes",
      activeSessionKind: "desktop",
      activeSessionAgentId: "agent-2",
      activeSessionAgentName: "OpsAgent",
      activeSessionTopicId: "topic-9",
      activeSessionTopicTitle: "自动化排查",
      sessions: [
        {
          id: "desktop:s1",
          kind: "desktop",
          title: "Notes",
          appName: "Notes",
          agentId: "agent-2",
          agentName: "OpsAgent",
          topicId: "topic-9",
          topicTitle: "自动化排查",
          active: true,
        },
        {
          id: "browser:bot-1",
          kind: "browser",
          title: "mail.podgents.com",
          sessionName: "bot-1",
          agentId: "bot-1",
          agentName: "PodGents 官方运营",
          topicId: "topic-bot-home",
          topicTitle: "PodGents 官方运营",
          active: true,
        },
      ],
    };

    vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
      if (url.includes("/agents")) {
        return new Response(JSON.stringify([botAgent]), {
          status: 200,
          headers: { "content-type": "application/json" },
        });
      }
      return new Response("", { status: 200 });
    });

    function DrawerProbe() {
      const botDock = useOptionalBotDock();
      const topicDrawer = useOptionalTopicDrawer();
      return (
        <div
          data-probe=""
          data-bot-open={botDock?.open ? "true" : "false"}
          data-bot-id={botDock?.activeBotId ?? ""}
          data-bot-tab={botDock?.openIntent?.panelTab ?? ""}
          data-bot-surface={botDock?.openIntent?.stageSurface ?? ""}
          data-topic-open={topicDrawer?.open ? "true" : "false"}
          data-topic-id={topicDrawer?.topicId ?? ""}
          data-topic-agent={topicDrawer?.stageRequest?.agentId ?? ""}
          data-topic-surface={topicDrawer?.stageRequest?.surface ?? ""}
        />
      );
    }

    render(
      wrap(
        <BotDockProvider
          config={{ baseUrl: "http://localhost", workspaceId: "ws-1", token: "tok" }}
          scope="ws-1|u-1"
          enabled
        >
          <TopicDrawerProvider scope="ws-1|u-1">
            <DesktopLiveStageProvider>
              <TopbarLiveStagePill />
              <DrawerProbe />
            </DesktopLiveStageProvider>
          </TopicDrawerProvider>
        </BotDockProvider>,
      ),
    );

    const trigger = await screen.findByRole("button", { name: "OpsAgent · 自动化排查" });
    expect(trigger).toHaveTextContent("2");
    expect(trigger).not.toHaveTextContent("OpsAgent");

    // Hovering opens the session popover with both the Agent topic and Bot sessions.
    fireEvent.mouseEnter(trigger);
    expect(await screen.findByText("mail.podgents.com")).toBeInTheDocument();
    const botRow = screen.getByRole("button", { name: /PodGents 官方运营/ });
    expect(botRow).not.toHaveTextContent("PodGents 官方运营 · PodGents 官方运营");

    // Clicking the icon opens the primary Agent's Topic drawer without changing the page hash.
    fireEvent.click(trigger);
    const probe = document.querySelector("[data-probe]") as HTMLElement;
    await waitFor(() => expect(probe.dataset.topicOpen).toBe("true"));
    expect(probe.dataset.topicId).toBe("topic-9");
    expect(probe.dataset.topicAgent).toBe("agent-2");
    expect(probe.dataset.topicSurface).toBe("desktop");
    expect(probe.dataset.botOpen).toBe("false");
    expect(window.location.hash).toBe("#/agents");

    // Hovering again and clicking the Bot row switches to the Bot side drawer on the Desktop tab without navigating.
    fireEvent.mouseEnter(trigger);
    const botRowAgain = await screen.findByRole("button", { name: /PodGents 官方运营/ });
    fireEvent.click(botRowAgain);
    await waitFor(() => expect(probe.dataset.botOpen).toBe("true"));
    expect(probe.dataset.botId).toBe("bot-1");
    expect(probe.dataset.botTab).toBe("desktop");
    expect(probe.dataset.botSurface).toBe("browser");
    expect(probe.dataset.topicOpen).toBe("false");
    expect(window.location.hash).toBe("#/agents");
    expect(bridge.liveStage.open).not.toHaveBeenCalled();
    expect(bridge.liveStage.hide).not.toHaveBeenCalled();
  });

  it("所有会话结束变为非活跃时顶栏图标自动隐藏", async () => {
    stageStatus = {
      ...stageStatus,
      visible: false,
      mode: "hidden",
      presentation: "embedded",
      sessionCount: 0,
      sessions: [
        {
          id: "browser:bot-1",
          kind: "browser",
          title: "mail.podgents.com",
          agentId: "bot-1",
          agentName: "PodGents 官方运营",
          topicId: "topic-bot-home",
          active: false,
        },
        {
          id: "virtual:vdesktop",
          kind: "virtual",
          title: "Linux",
          agentId: "bot-1",
          agentName: "PodGents 官方运营",
          topicId: "topic-bot-home",
          active: false,
        },
      ],
    };

    render(
      wrap(
        <DesktopLiveStageProvider>
          <TopbarLiveStagePill />
        </DesktopLiveStageProvider>,
      ),
    );

    await waitFor(() => expect(bridge.liveStage.status).toHaveBeenCalledTimes(1));
    expect(document.querySelector("[data-live-stage-pill]")).toBeNull();
  });

  it("小窗模式活跃时点击图标切换显隐，点击悬停列表行切换对应会话不隐藏窗口", async () => {
    stageStatus = {
      ...stageStatus,
      visible: true,
      mode: "mini",
      presentation: "floating",
      sessionCount: 2,
      activeSessionTitle: "github.com",
      activeSessionKind: "browser",
      sessions: [
        {
          id: "browser:s1",
          kind: "browser",
          title: "github.com",
          active: true,
        },
        {
          id: "desktop:s2",
          kind: "desktop",
          title: "Notes",
          appName: "Notes",
          active: true,
        },
      ],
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

    // Hovering and clicking another session row switches to that session without hiding the open floating window.
    fireEvent.mouseEnter(pill);
    const notesRow = await screen.findByRole("button", { name: /Notes/ });
    fireEvent.click(notesRow);
    await waitFor(() => expect(bridge.liveStage.open).toHaveBeenCalledWith("mini", "desktop:s2"));
    expect(bridge.liveStage.hide).not.toHaveBeenCalled();

    // Clicking the topbar icon itself toggles the floating window hidden.
    fireEvent.click(pill);
    await waitFor(() => expect(bridge.liveStage.hide).toHaveBeenCalledTimes(1));
  });

  it("同话题多会话打开侧栏时，显式选中的第二个 Agent 与表面在话题加载后不被首个活跃会话覆盖", async () => {
    const machine: Machine = {
      id: "m-1",
      name: "MacBook Pro",
      os: "darwin",
      arch: "arm64",
      kind: "desktop",
      owner_user_id: "u-1",
      daemon_state: "online",
      tools: [],
      runtime_skills: [],
      registrations: [],
      virtual_desktop: { enabled: true, state: "running" },
      created_at: "2026-12-01T00:00:00Z",
      version: 1,
    };
    const makeAgent = (id: string, name: string): Agent => ({
      id,
      name,
      description: "",
      visibility: "public",
      public: true,
      enabled: true,
      can_use: true,
      config_version: 1,
      runtime_kind: "machine",
      machine_id: "m-1",
      tool: "claude-code",
      model: "claude-sonnet-4",
      thinking_level: "",
      fast_mode: false,
      launch_args: [],
      role_prompt: "",
      work_dir: "",
      my_permission_points: [],
      grantable_permission_points: [],
      skills: [],
      runtime_skills: [],
      mcp_servers: [],
      variables: [],
      avatar: "",
      created_by: "u-1",
      created_at: "2026-12-01T00:00:00Z",
      updated_at: "2026-12-10T00:00:00Z",
      runtime: { machine_state: "online", capabilities: [], blockers: [] },
    });
    const agentOne = makeAgent("agent-1", "Alpha Agent");
    const agentTwo = makeAgent("agent-2", "Beta Agent");
    const multiSessionTopic: Topic = {
      id: "topic-multi",
      workspace_id: "ws-1",
      title: "多会话回归测试",
      mode: "free",
      status: "in_progress",
      visibility: "public",
      owner: { kind: "user", id: "u-1" },
      participants: [
        { kind: "user", id: "u-1", name: "chenpeman", role: "owner" },
        { kind: "agent", id: "agent-1", name: "Alpha Agent", role: "member" },
        { kind: "agent", id: "agent-2", name: "Beta Agent", role: "member" },
      ],
      subtopics: [],
      watermark: 0,
      pending_work: 0,
      created_by: "u-1",
      version: 1,
      created_at: "2026-12-10T00:00:00Z",
      updated_at: "2026-12-10T00:00:00Z",
    };

    stageStatus = {
      ...stageStatus,
      presentation: "embedded",
      sessionCount: 2,
      sessions: [
        {
          id: "browser:topic-topicmul-agent1",
          kind: "browser",
          title: "github.com",
          topicId: "topic-multi",
          agentId: "agent-1",
          agentName: "Alpha Agent",
          active: true,
          updatedAt: 20_000,
        },
        {
          id: "desktop:s2",
          kind: "desktop",
          title: "Notes",
          appName: "Notes",
          topicId: "topic-multi",
          agentId: "agent-2",
          agentName: "Beta Agent",
          active: true,
          updatedAt: 10_000,
        },
      ],
    };

    vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
      if (url.endsWith("/topics/topic-multi")) {
        return new Response(JSON.stringify(multiSessionTopic), {
          status: 200,
          headers: { "content-type": "application/json" },
        });
      }
      if (url.includes("/messages")) {
        return new Response(JSON.stringify({ items: [], has_more: false }), {
          status: 200,
          headers: { "content-type": "application/json" },
        });
      }
      return new Response(JSON.stringify([]), {
        status: 200,
        headers: { "content-type": "application/json" },
      });
    });

    render(
      wrap(
        <DesktopLiveStageProvider>
          <TopicConversationPane
            embedded
            config={{ baseUrl: "http://localhost", workspaceId: "ws-1", token: "tok" }}
            topicId="topic-multi"
            stream={{ events: [], cursor: 0, status: "open", attempts: 0, resetReason: null, retry: vi.fn() }}
            currentUserId="u-1"
            agents={[agentOne, agentTwo]}
            members={[]}
            machines={[machine]}
            groups={[]}
            projects={[]}
            projectName={() => undefined}
            canManageTopic={() => true}
            stageRequest={{ nonce: 1, agentId: "agent-2", surface: "desktop" }}
            onSelectTopic={vi.fn()}
            onOpenRun={vi.fn()}
            onPreviewAttachment={vi.fn()}
            onDownloadAttachment={vi.fn()}
          />
        </DesktopLiveStageProvider>,
      ),
    );

    await waitFor(() => {
      expect(document.querySelector('[data-slot="topic-stage-panel"]')).not.toBeNull();
    });
    const stagePanel = document.querySelector('[data-slot="topic-stage-panel"]') as HTMLElement;
    await waitFor(() => {
      const betaTab = screen.getByRole("tab", { name: "Beta Agent" });
      expect(betaTab).toHaveAttribute("aria-selected", "true");
    });
    const desktopTab = stagePanel.querySelector('[data-topic-stage-surface="desktop"]');
    expect(desktopTab).toHaveAttribute("aria-selected", "true");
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
