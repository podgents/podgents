import { act, cleanup, fireEvent, render, renderHook, screen, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { BotDesktopTab } from "@/components/bot/BotDesktopTab";
import { BotFloatingStageWindow } from "@/components/bot/BotFloatingStageWindow";
import { BotRemoteStageViewport } from "@/components/bot/BotRemoteStageViewport";
import { BotStageDialog } from "@/components/bot/BotStageDialog";
import { BotTakeoverCard } from "@/components/bot/BotTakeoverCard";
import { ToastProvider } from "@/components/ui/toast";
import { useRemoteStage, type LiveStageController, type RemoteStageController } from "@/hooks/useBot";
import type { ClientConfig } from "@/lib/api";
import {
  compactUrlLabel,
  isHostDesktopStageSession,
  isSafeHttpUrl,
  supportsHostDesktopSurface,
  type BotStatus,
  type BotTakeover,
} from "@/lib/bot";
import type { Agent, Machine } from "@/lib/catalog";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";

const CONFIG: ClientConfig = {
  baseUrl: "https://podgents.test",
  workspaceId: "ws-1",
  token: "tok-1",
};

const AGENT: Agent = {
  id: "bot-1",
  name: "OpsBot",
  description: "",
  visibility: "public",
  public: true,
  enabled: true,
  can_use: true,
  config_version: 1,
  runtime_kind: "machine",
  machine_id: "m-remote",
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
  updated_at: "2026-12-07T00:00:00Z",
  runtime: { machine_state: "online", capabilities: [], blockers: [] },
  bot: {
    enabled: true,
    autonomy_paused: false,
    state: "needs_you",
    home_topic_id: "t-home",
  },
};

const REMOTE_MACHINE: Machine = {
  id: "m-remote",
  kind: "user",
  name: "vps-tokyo",
  os: "linux",
  arch: "amd64",
  daemon_state: "online",
  tools: [],
  runtime_skills: [],
  registrations: [],
  created_at: "2026-12-01T00:00:00Z",
  version: 1,
};

const DESKTOP_MACHINE: Machine = {
  id: "m-desktop",
  kind: "desktop",
  owner_user_id: "u-1",
  name: "macbook-pro",
  os: "darwin",
  arch: "arm64",
  daemon_state: "online",
  tools: [],
  runtime_skills: [],
  registrations: [],
  created_at: "2026-12-01T00:00:00Z",
  version: 1,
};

const BOT_STATUS: BotStatus = {
  state: "needs_you",
  browser_session: "bot-abc123",
  pending_takeover_count: 1,
  open_todo_count: 0,
  pending_followup_count: 0,
  pending_approval_count: 0,
  routine_count: 0,
  watcher_count: 0,
  webhook_count: 0,
  today_wake_count: 2,
  today_token_usage: 1200,
  today_zero_token_skips: 4,
  memory_bytes: 512,
  memory_max_bytes: 32768,
};

function makeTakeover(overrides: Partial<BotTakeover> = {}): BotTakeover {
  return {
    id: "tk-1",
    workspace_id: "ws-1",
    agent_id: "bot-1",
    topic_id: "t-home",
    reason: "Complete GitHub SSO two-factor login",
    target_url: "https://github.com/sessions/two-factor/app",
    session_name: "bot-abc123",
    status: "pending",
    created_by_kind: "agent",
    version: 1,
    expires_at: "2026-12-08T12:00:00Z",
    created_at: "2026-12-07T12:00:00Z",
    updated_at: "2026-12-07T12:00:00Z",
    ...overrides,
  };
}

function makeLiveStage(supported = false): LiveStageController {
  return {
    supported,
    busy: false,
    status: supported
      ? {
          enabled: true,
          visible: false,
          mode: "hidden",
          sessionCount: 1,
          desktopCursorOverlay: false,
          supportsDesktopCursorOverlay: true,
        }
      : null,
    setEnabled: vi.fn(async () => undefined),
    setCursorOverlay: vi.fn(async () => undefined),
    open: vi.fn(async () => undefined),
    hide: vi.fn(async () => undefined),
  };
}

function makeRemoteStage(overrides: Partial<RemoteStageController> = {}): RemoteStageController {
  return {
    supported: true,
    unsupportedReason: null,
    active: true,
    connectionState: "open",
    streamState: "live",
    sessionName: "bot-abc123",
    machineName: "vps-tokyo",
    viewerCount: 1,
    controller: null,
    youAreController: false,
    frame: {
      seq: 1,
      content_type: "image/jpeg",
      width: 1280,
      height: 720,
      data: "AAAA",
      url: "https://github.com/sessions/two-factor/app",
      captured_at: "2026-12-07T12:00:00Z",
    },
    frameUrl: "https://github.com/sessions/two-factor/app",
    frameTitle: "Two-factor authentication",
    frameWidth: 1280,
    frameHeight: 720,
    errorReason: null,
    controlBusy: false,
    screenshotBusy: false,
    acquireControl: vi.fn(),
    releaseControl: vi.fn(),
    sendInput: vi.fn(),
    requestScreenshot: vi.fn(),
    saveScreenshot: vi.fn(async () => "bot-stage.jpg"),
    reconnect: vi.fn(),
    ...overrides,
  };
}

function wrap(ui: ReactNode) {
  return render(
    <I18nProvider preferred="zh-CN">
      <PreferencesProvider>
        <ToastProvider>{ui}</ToastProvider>
      </PreferencesProvider>
    </I18nProvider>,
  );
}

class MockWebSocket {
  static OPEN = 1;
  static CLOSED = 3;
  static instances: MockWebSocket[] = [];

  url: string;
  readyState = 0;
  sent: string[] = [];
  closed = false;
  private listeners = new Map<string, Set<(event: unknown) => void>>();

  constructor(url: string) {
    this.url = url;
    MockWebSocket.instances.push(this);
  }

  addEventListener(type: string, listener: (event: unknown) => void) {
    let set = this.listeners.get(type);
    if (!set) {
      set = new Set();
      this.listeners.set(type, set);
    }
    set.add(listener);
  }

  removeEventListener(type: string, listener: (event: unknown) => void) {
    this.listeners.get(type)?.delete(listener);
  }

  private dispatch(type: string, event: unknown) {
    for (const fn of this.listeners.get(type) ?? []) {
      fn(event);
    }
  }

  send(data: string) {
    this.sent.push(data);
  }

  close() {
    if (this.closed) return;
    this.closed = true;
    this.readyState = MockWebSocket.CLOSED;
    this.dispatch("close", {});
  }

  emitOpen() {
    this.readyState = MockWebSocket.OPEN;
    this.dispatch("open", {});
  }

  emitMessage(payload: unknown) {
    this.dispatch("message", { data: JSON.stringify(payload) });
  }
}

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  MockWebSocket.instances = [];
});

describe("URL safety and compact labels", () => {
  it("allows only http and https URLs and compacts host/path", () => {
    expect(isSafeHttpUrl("https://github.com/login")).toBe(true);
    expect(isSafeHttpUrl("http://localhost:8080/auth")).toBe(true);
    expect(isSafeHttpUrl("javascript:alert(1)")).toBe(false);
    expect(isSafeHttpUrl("data:text/html,hi")).toBe(false);
    expect(isSafeHttpUrl("")).toBe(false);
    expect(compactUrlLabel("https://github.com/sessions/two-factor/app")).toBe(
      "github.com/sessions/two-factor/app",
    );
  });
});

describe("BotTakeoverCard", () => {
  it("renders pending state, supports inline note Enter submit and skip, and strips unsafe URLs", () => {
    const onTakeScreen = vi.fn();
    const onComplete = vi.fn();
    const onSkip = vi.fn();

    wrap(
      <BotTakeoverCard
        takeover={makeTakeover({ target_url: "javascript:alert(1)" })}
        currentUserId="u-1"
        onTakeScreen={onTakeScreen}
        onComplete={onComplete}
        onSkip={onSkip}
      />,
    );

    expect(screen.getByText("需要你处理")).toBeInTheDocument();
    expect(screen.getByText("Complete GitHub SSO two-factor login")).toBeInTheDocument();
    expect(screen.queryByRole("link")).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "接管屏幕" }));
    expect(onTakeScreen).toHaveBeenCalledTimes(1);

    fireEvent.click(screen.getByRole("button", { name: "附说明" }));
    const noteInput = screen.getByPlaceholderText("附说明（可选）");
    fireEvent.change(noteInput, { target: { value: "  Logged in with passkey  " } });
    fireEvent.keyDown(noteInput, { key: "Enter" });
    expect(onComplete).toHaveBeenCalledWith(expect.objectContaining({ id: "tk-1" }), "Logged in with passkey");

    fireEvent.click(screen.getByRole("button", { name: "跳过" }));
    expect(onSkip).toHaveBeenCalledWith(expect.objectContaining({ id: "tk-1" }), "Logged in with passkey");
  });

  it("hides mutating actions when controlled by another user unless canManage is true", () => {
    const onRelease = vi.fn();
    const onOpenScreen = vi.fn();
    const takeover = makeTakeover({
      status: "in_control",
      controller_user_id: "u-2",
      controller_name: "Alice",
    });

    const { rerender } = wrap(
      <BotTakeoverCard
        takeover={takeover}
        currentUserId="u-1"
        canManage={false}
        onOpenScreen={onOpenScreen}
        onRelease={onRelease}
        onComplete={vi.fn()}
        onSkip={vi.fn()}
      />,
    );

    expect(screen.getByText("Alice 接管中")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "查看画面" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "归还控制" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "我已完成" })).not.toBeInTheDocument();

    rerender(
      <I18nProvider preferred="zh-CN">
        <PreferencesProvider>
          <ToastProvider>
            <BotTakeoverCard
              takeover={takeover}
              currentUserId="u-1"
              canManage={true}
              onOpenScreen={onOpenScreen}
              onRelease={onRelease}
              onComplete={vi.fn()}
              onSkip={vi.fn()}
            />
          </ToastProvider>
        </PreferencesProvider>
      </I18nProvider>,
    );

    fireEvent.click(screen.getByRole("button", { name: "归还控制" }));
    expect(onRelease).toHaveBeenCalledWith(takeover);
    expect(screen.getByRole("button", { name: "我已完成" })).toBeInTheDocument();
  });

  it("renders compact settled state with optional note", () => {
    wrap(
      <BotTakeoverCard
        takeover={makeTakeover({
          status: "completed",
          resolved_by_name: "陈鹏",
          note: "SSO cookie refreshed",
          resolved_at: "2026-12-07T12:05:00Z",
        })}
        currentUserId="u-1"
        onComplete={vi.fn()}
        onSkip={vi.fn()}
      />,
    );

    expect(screen.getByText("已完成")).toBeInTheDocument();
    expect(screen.getByText("陈鹏")).toBeInTheDocument();
    expect(screen.getByText("SSO cookie refreshed")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "接管屏幕" })).not.toBeInTheDocument();
  });
});

describe("BotDesktopTab and BotStageDialog", () => {
  it("shows remote preview status badges, takeover controls, and screenshot save for user machines", () => {
    const remoteStage = makeRemoteStage();
    const onExpand = vi.fn();
    const onSaveScreenshot = vi.fn();

    wrap(
      <BotDesktopTab
        agent={AGENT}
        machine={REMOTE_MACHINE}
        status={BOT_STATUS}
        liveStage={makeLiveStage(true)}
        remoteStage={remoteStage}
        activeTakeover={makeTakeover()}
        currentUserId="u-1"
        onExpandRemoteStage={onExpand}
        onSaveScreenshot={onSaveScreenshot}
      />,
    );

    expect(screen.getByText("需要你处理")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "接管" }));
    expect(remoteStage.acquireControl).toHaveBeenCalledWith("tk-1");

    fireEvent.click(screen.getByRole("button", { name: "保存截图" }));
    expect(onSaveScreenshot).toHaveBeenCalledTimes(1);

    fireEvent.click(screen.getByRole("button", { name: "展开" }));
    expect(onExpand).toHaveBeenCalledTimes(1);
  });

  it("renders unified embedded stage with browser, virtual, and host desktop surfaces on owned desktop hosts", () => {
    const liveStage = makeLiveStage(true);
    const onSurface = vi.fn();
    const remoteStage = makeRemoteStage({ sessionName: "desktop", streamState: "waiting_session", frame: null });
    wrap(
      <BotDesktopTab
        agent={{ ...AGENT, machine_id: "m-desktop" }}
        machine={DESKTOP_MACHINE}
        status={{
          ...BOT_STATUS,
          virtual_desktop: {
            available: true,
            mode: "remote",
            source: "pool",
            pool_ready: true,
            pool_machines: 1,
            pool_capacity: 4,
            pool_in_use: 0,
            instance: null,
          },
        }}
        liveStage={liveStage}
        remoteStage={remoteStage}
        stageSurface="desktop"
        onStageSurfaceChange={onSurface}
        currentUserId="u-1"
      />,
    );

    expect(screen.queryByRole("button", { name: "打开视窗" })).toBeNull();
    expect(screen.getByRole("tab", { name: "浏览器" })).toHaveAttribute("aria-selected", "false");
    expect(screen.getByRole("tab", { name: "虚拟桌面" })).toHaveAttribute("aria-selected", "false");
    expect(screen.getByRole("tab", { name: "本机桌面" })).toHaveAttribute("aria-selected", "true");
    expect(screen.getAllByText("等待本机桌面画面").length).toBeGreaterThan(0);

    fireEvent.click(screen.getByRole("tab", { name: "浏览器" }));
    expect(onSurface).toHaveBeenCalledWith("browser");
    expect(liveStage.open).not.toHaveBeenCalled();
  });

  it("displays screen recording permission error clearly for host desktop relay", () => {
    wrap(
      <BotDesktopTab
        agent={{ ...AGENT, machine_id: "m-desktop" }}
        machine={DESKTOP_MACHINE}
        status={BOT_STATUS}
        liveStage={makeLiveStage(true)}
        remoteStage={makeRemoteStage({
          sessionName: "desktop",
          streamState: "error",
          errorReason: "screen_recording_required",
          frame: null,
        })}
        stageSurface="desktop"
        onStageSurfaceChange={vi.fn()}
        currentUserId="u-1"
      />,
    );

    expect(screen.getAllByText("需要屏幕录制权限").length).toBeGreaterThan(0);
    expect(screen.getByRole("button", { name: "重连" })).toBeInTheDocument();
  });

  it("exposes only virtual surface when viewing another user's desktop host with remote pool enabled", () => {
    wrap(
      <BotDesktopTab
        agent={{ ...AGENT, machine_id: "m-desktop" }}
        machine={DESKTOP_MACHINE}
        status={{
          ...BOT_STATUS,
          virtual_desktop: {
            available: true,
            mode: "remote",
            source: "pool",
            pool_ready: true,
            pool_machines: 1,
            pool_capacity: 4,
            pool_in_use: 1,
            instance: null,
          },
        }}
        liveStage={makeLiveStage(false)}
        remoteStage={makeRemoteStage({ sessionName: "vdesktop", streamState: "waiting_session", frame: null })}
        stageSurface="virtual"
        onStageSurfaceChange={vi.fn()}
        currentUserId="u-other"
      />,
    );

    expect(screen.queryByRole("tab", { name: "浏览器" })).toBeNull();
    expect(screen.queryByRole("tab", { name: "本机桌面" })).toBeNull();
    expect(screen.queryByRole("tab", { name: "虚拟桌面" })).toBeNull();
    expect(screen.getAllByText("等待虚拟桌面启动").length).toBeGreaterThan(0);
  });

  it("supports floating PiP mini-window collapse, restore, and docking back to embedded", () => {
    const onDock = vi.fn();
    const onExpand = vi.fn();
    const onClose = vi.fn();
    const stage = makeRemoteStage();

    wrap(
      <BotFloatingStageWindow
        open={true}
        agentName="OpsBot"
        stage={stage}
        activeTakeover={makeTakeover()}
        onDock={onDock}
        onExpand={onExpand}
        onClose={onClose}
      />,
    );

    expect(document.querySelector('[data-bot-floating-stage=""]')).toHaveAttribute("data-collapsed", "false");
    fireEvent.click(screen.getByRole("button", { name: "收起为胶囊" }));
    expect(document.querySelector('[data-bot-floating-stage=""]')).toHaveAttribute("data-collapsed", "true");

    fireEvent.click(screen.getByRole("button", { name: "展开小窗" }));
    expect(document.querySelector('[data-bot-floating-stage=""]')).toHaveAttribute("data-collapsed", "false");

    fireEvent.click(screen.getByRole("button", { name: "切回内嵌" }));
    expect(onDock).toHaveBeenCalledTimes(1);
  });

  it("shows unsupported notice for official runtime hosts", () => {
    wrap(
      <BotDesktopTab
        agent={{ ...AGENT, runtime_kind: "official", machine_id: "" }}
        status={{ ...BOT_STATUS, state: "sleeping", pending_takeover_count: 0 }}
        liveStage={makeLiveStage(false)}
        remoteStage={makeRemoteStage({ supported: false, unsupportedReason: "official_runtime_host" })}
        currentUserId="u-1"
      />,
    );

    expect(screen.getByText("官方运行时暂不支持远程桌面")).toBeInTheDocument();
  });

  it("suppresses Escape dismissal in BotStageDialog while holding control", () => {
    const onOpenChange = vi.fn();
    const onComplete = vi.fn();
    const stage = makeRemoteStage({
      youAreController: true,
      controller: { user_id: "u-1", user_name: "陈鹏", takeover_id: "tk-1", acquired_at: "2026-12-07T12:01:00Z" },
    });

    wrap(
      <BotStageDialog
        open={true}
        onOpenChange={onOpenChange}
        agentName="OpsBot"
        stage={stage}
        activeTakeover={makeTakeover({ status: "in_control", controller_user_id: "u-1" })}
        currentUserId="u-1"
        onSaveScreenshot={vi.fn()}
        onCompleteTakeover={onComplete}
        onSkipTakeover={vi.fn()}
      />,
    );

    expect(screen.getByText("接管中")).toBeInTheDocument();
    const dialog = screen.getByRole("dialog");
    fireEvent.keyDown(dialog, { key: "Escape", code: "Escape" });
    expect(onOpenChange).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole("button", { name: "归还控制" }));
    expect(stage.releaseControl).toHaveBeenCalledTimes(1);

    fireEvent.click(screen.getByRole("button", { name: "我已完成" }));
    expect(onComplete).toHaveBeenCalledWith(expect.objectContaining({ id: "tk-1" }), "");
  });

  it("supports switching across browser, virtual desktop, and host desktop surfaces in BotStageDialog", () => {
    const onSurfaceChange = vi.fn();
    wrap(
      <BotStageDialog
        open={true}
        onOpenChange={vi.fn()}
        agentName="OpsBot"
        stage={makeRemoteStage({ sessionName: "desktop", streamState: "waiting_session", frame: null })}
        stageSurfaces={["browser", "virtual", "desktop"]}
        stageSurface="desktop"
        onStageSurfaceChange={onSurfaceChange}
        activeTakeover={null}
        currentUserId="u-1"
        onSaveScreenshot={vi.fn()}
      />,
    );

    expect(screen.getByRole("tab", { name: "本机桌面" })).toHaveAttribute("aria-selected", "true");
    fireEvent.click(screen.getByRole("tab", { name: "虚拟桌面" }));
    expect(onSurfaceChange).toHaveBeenCalledWith("virtual");
  });

  it("evaluates host desktop surface availability by machine kind, OS, and ownership", () => {
    expect(isHostDesktopStageSession("desktop")).toBe(true);
    expect(isHostDesktopStageSession(" desktop ")).toBe(true);
    expect(isHostDesktopStageSession("vdesktop")).toBe(false);
    expect(isHostDesktopStageSession("bot-123")).toBe(false);

    expect(supportsHostDesktopSurface({ kind: "desktop", os: "darwin" })).toBe(true);
    expect(supportsHostDesktopSurface({ kind: "desktop", os: "linux" })).toBe(true);
    expect(supportsHostDesktopSurface({ kind: "user", os: "darwin" })).toBe(true);
    expect(supportsHostDesktopSurface({ kind: "user", os: "windows" })).toBe(true);
    expect(supportsHostDesktopSurface({ kind: "user", os: "linux" })).toBe(false);
    expect(supportsHostDesktopSurface({ kind: "user", os: "linux" }, { hasLocalDesktopSession: true })).toBe(true);
    expect(supportsHostDesktopSurface({ kind: "desktop", os: "darwin" }, { isOfficial: true })).toBe(false);
    expect(supportsHostDesktopSurface({ kind: "desktop", os: "darwin" }, { isOtherUsersDesktop: true })).toBe(false);
  });
});

describe("BotRemoteStageViewport", () => {
  it("expands on click when read-only in compact mode and forwards keyboard/paste only while controlling", () => {
    const onExpand = vi.fn();
    const readonlyStage = makeRemoteStage({ youAreController: false });
    const { rerender } = wrap(
      <BotRemoteStageViewport stage={readonlyStage} compact onExpand={onExpand} />,
    );

    const canvas = document.querySelector("canvas") as HTMLCanvasElement;
    expect(canvas).not.toBeNull();
    fireEvent.click(canvas);
    expect(onExpand).toHaveBeenCalledTimes(1);

    fireEvent.keyDown(canvas, { key: "Enter", code: "Enter" });
    expect(readonlyStage.sendInput).not.toHaveBeenCalled();

    const activeStage = makeRemoteStage({ youAreController: true });
    rerender(
      <I18nProvider preferred="zh-CN">
        <PreferencesProvider>
          <ToastProvider>
            <BotRemoteStageViewport stage={activeStage} />
          </ToastProvider>
        </PreferencesProvider>
      </I18nProvider>,
    );

    const activeCanvas = document.querySelector("canvas") as HTMLCanvasElement;
    fireEvent.keyDown(activeCanvas, { key: "Enter", code: "Enter" });
    expect(activeStage.sendInput).toHaveBeenCalledWith(
      expect.objectContaining({ type: "input_keyboard", event_type: "keyDown", key: "Enter" }),
    );

    fireEvent.paste(activeCanvas, {
      clipboardData: { getData: () => "654321" },
    });
    expect(activeStage.sendInput).toHaveBeenCalledWith(
      expect.objectContaining({ type: "input_keyboard", event_type: "char", text: "654321" }),
    );
  });
});

describe("useRemoteStage", () => {
  it("streams only while active, upgrades config in place on expand, queues control acquire, and closes on hide", async () => {
    vi.stubGlobal("WebSocket", MockWebSocket);
    const fetchSpy = vi.fn(async () =>
      new Response(
        JSON.stringify({
          ticket: "signed-ticket-1",
          websocket_path: "/api/v1/bot/stage/web",
          expires_at: "2026-12-07T12:01:00Z",
          session_name: "bot-abc123",
          machine_id: "m-remote",
          machine_name: "vps-tokyo",
        }),
        { status: 200, headers: { "Content-Type": "application/json" } },
      ),
    );
    vi.stubGlobal("fetch", fetchSpy);

    const { result, rerender } = renderHook(
      ({ active, expanded }: { active: boolean; expanded: boolean }) =>
        useRemoteStage({
          config: CONFIG,
          agentId: "bot-1",
          sessionName: "bot-abc123",
          supported: true,
          active,
          expanded,
        }),
      { initialProps: { active: false, expanded: false } },
    );

    expect(fetchSpy).not.toHaveBeenCalled();
    expect(MockWebSocket.instances).toHaveLength(0);

    // Queue control acquisition while activating the stage.
    act(() => {
      result.current.acquireControl("tk-1");
    });
    rerender({ active: true, expanded: false });

    await waitFor(() => expect(MockWebSocket.instances).toHaveLength(1));
    const ws = MockWebSocket.instances[0]!;
    expect(ws.url).toBe("wss://podgents.test/api/v1/bot/stage/web?ticket=signed-ticket-1");

    act(() => {
      ws.emitOpen();
    });
    expect(ws.sent.map((raw) => JSON.parse(raw))).toEqual([
      { type: "control_acquire", takeover_id: "tk-1" },
    ]);

    // Receive live frame and controller grant.
    act(() => {
      ws.emitMessage({
        type: "state",
        stream_state: "live",
        viewer_count: 1,
        you_are_controller: true,
        controller: { user_id: "u-1", user_name: "陈鹏", takeover_id: "tk-1", acquired_at: "2026-12-07T12:01:00Z" },
      });
      ws.emitMessage({
        type: "frame",
        seq: 7,
        content_type: "image/jpeg",
        width: 1280,
        height: 720,
        data: "QUJD",
        url: "https://example.com/login",
      });
    });

    expect(result.current.youAreController).toBe(true);
    expect(result.current.streamState).toBe("live");
    expect(result.current.frameUrl).toBe("https://example.com/login");

    // Expand updates config in place without reconnecting.
    rerender({ active: true, expanded: true });
    expect(MockWebSocket.instances).toHaveLength(1);
    const parsed = ws.sent.map((raw) => JSON.parse(raw));
    expect(parsed).toContainEqual({ type: "config", max_fps: 10, max_width: 1280, quality: 82 });

    // Hiding immediately closes the WebSocket so the Daemon stops capturing.
    rerender({ active: false, expanded: false });
    expect(ws.closed).toBe(true);
    expect(result.current.connectionState).toBe("idle");
  });

  it("queues acquireControl for the new session instead of sending on the old socket when switching sessions", async () => {
    vi.stubGlobal("WebSocket", MockWebSocket);
    let ticketIdx = 0;
    const fetchSpy = vi.fn(async (_url: string, init?: RequestInit) => {
      ticketIdx += 1;
      const body = init?.body ? (JSON.parse(String(init.body)) as { session_name?: string }) : {};
      return new Response(
        JSON.stringify({
          ticket: `ticket-${ticketIdx}`,
          websocket_path: "/api/v1/bot/stage/web",
          expires_at: "2026-12-07T12:01:00Z",
          session_name: body.session_name ?? "bot-default",
          machine_id: "m-remote",
          machine_name: "vps-tokyo",
        }),
        { status: 200, headers: { "Content-Type": "application/json" } },
      );
    });
    vi.stubGlobal("fetch", fetchSpy);

    const { result, rerender } = renderHook(
      ({ sessionName }: { sessionName: string }) =>
        useRemoteStage({
          config: CONFIG,
          agentId: "bot-1",
          sessionName,
          supported: true,
          active: true,
          expanded: false,
        }),
      { initialProps: { sessionName: "bot-default" } },
    );

    await waitFor(() => expect(MockWebSocket.instances).toHaveLength(1));
    const oldWs = MockWebSocket.instances[0]!;
    act(() => {
      oldWs.emitOpen();
    });

    // Request takeover on a different session before React switches sessionName.
    act(() => {
      result.current.acquireControl("tk-custom", "bot-custom");
    });
    expect(oldWs.sent).toEqual([]);

    rerender({ sessionName: "bot-custom" });
    await waitFor(() => expect(MockWebSocket.instances).toHaveLength(2));
    expect(oldWs.closed).toBe(true);

    const newWs = MockWebSocket.instances[1]!;
    act(() => {
      newWs.emitOpen();
    });
    expect(newWs.sent.map((raw) => JSON.parse(raw))).toEqual([
      { type: "control_acquire", takeover_id: "tk-custom" },
    ]);
  });

  it("delivers steady-state live frames via subscriber without re-rendering host components", async () => {
    vi.stubGlobal("WebSocket", MockWebSocket);
    vi.stubGlobal(
      "fetch",
      vi.fn(async () =>
        new Response(
          JSON.stringify({
            ticket: "signed-ticket-perf",
            websocket_path: "/api/v1/bot/stage/web",
            expires_at: "2026-12-07T12:01:00Z",
            session_name: "bot-abc123",
            machine_id: "m-remote",
            machine_name: "vps-tokyo",
          }),
          { status: 200, headers: { "Content-Type": "application/json" } },
        ),
      ),
    );

    let renderCount = 0;
    const receivedSeqs: number[] = [];
    const { result } = renderHook(() => {
      renderCount += 1;
      return useRemoteStage({
        config: CONFIG,
        agentId: "bot-1",
        sessionName: "bot-abc123",
        supported: true,
        active: true,
        expanded: false,
      });
    });

    await waitFor(() => expect(MockWebSocket.instances).toHaveLength(1));
    const ws = MockWebSocket.instances[0]!;
    const unsubscribe = result.current.subscribeFrame?.((frame) => {
      if (frame) receivedSeqs.push(frame.seq);
    });

    act(() => {
      ws.emitOpen();
      ws.emitMessage({
        type: "frame",
        seq: 1,
        content_type: "image/jpeg",
        width: 1280,
        height: 800,
        data: "QUJD",
        url: "https://example.com/desktop",
      });
    });

    expect(result.current.hasFrame).toBe(true);
    const rendersAfterFirstFrame = renderCount;

    act(() => {
      for (let seq = 2; seq <= 25; seq += 1) {
        ws.emitMessage({
          type: "frame",
          seq,
          content_type: "image/jpeg",
          width: 1280,
          height: 800,
          data: "QUJD",
          url: "https://example.com/desktop",
        });
      }
    });

    expect(receivedSeqs).toHaveLength(25);
    expect(renderCount).toBe(rendersAfterFirstFrame);
    unsubscribe?.();
  });

  it("omits embedded remote canvas while the expanded stage modal is open", () => {
    wrap(
      <BotDesktopTab
        agent={AGENT}
        machine={REMOTE_MACHINE}
        status={BOT_STATUS}
        liveStage={makeLiveStage(false)}
        remoteStage={makeRemoteStage()}
        remoteStageExpanded={true}
        currentUserId="u-1"
      />,
    );

    expect(document.querySelector("canvas")).toBeNull();
  });

  it("matches generic vdesktop takeover acquire onto pooled instance session and notifies reconnect/error callbacks", async () => {
    vi.stubGlobal("WebSocket", MockWebSocket);
    const onReconnect = vi.fn();
    const onStageError = vi.fn();
    let attempt = 0;
    const fetchSpy = vi.fn(async () => {
      attempt += 1;
      if (attempt === 1) {
        return new Response(
          JSON.stringify({
            ticket: "pool-ticket-1",
            websocket_path: "/api/v1/bot/stage/web",
            expires_at: "2026-12-09T12:01:00Z",
            session_name: "vdesktop-22222222222222222222222222222222",
            machine_id: "m-hk",
            machine_name: "HongKong",
          }),
          { status: 200, headers: { "Content-Type": "application/json" } },
        );
      }
      return new Response(
        JSON.stringify({
          error: {
            code: "precondition_failed",
            message_key: "error.precondition_failed",
            retryable: false,
            schema_version: "v1",
            details: { reason: "vdesktop_not_leased" },
          },
        }),
        { status: 412, headers: { "Content-Type": "application/json" } },
      );
    });
    vi.stubGlobal("fetch", fetchSpy);

    const { result } = renderHook(() =>
      useRemoteStage({
        config: CONFIG,
        agentId: "bot-1",
        sessionName: "vdesktop-22222222222222222222222222222222",
        supported: true,
        active: true,
        expanded: false,
        onReconnect,
        onStageError,
      }),
    );

    await waitFor(() => expect(MockWebSocket.instances).toHaveLength(1));
    const ws = MockWebSocket.instances[0]!;
    act(() => {
      ws.emitOpen();
    });

    // Acquiring with generic "vdesktop" must immediately send control_acquire on the connected pooled session.
    act(() => {
      result.current.acquireControl("tk-vd-1", "vdesktop");
    });
    expect(ws.sent.map((raw) => JSON.parse(raw))).toEqual([
      { type: "control_acquire", takeover_id: "tk-vd-1" },
    ]);

    // Reconnecting notifies parent to refresh lease status and propagates ticket error reasons.
    act(() => {
      result.current.reconnect();
    });
    expect(onReconnect).toHaveBeenCalledTimes(1);
    await waitFor(() => expect(onStageError).toHaveBeenCalledWith("vdesktop_not_leased"));
    expect(result.current.connectionState).toBe("error");
    expect(result.current.errorReason).toBe("vdesktop_not_leased");
  });
});
