import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { BotDesktopTab } from "@/components/bot/BotDesktopTab";
import { VirtualDesktopPoolCard } from "@/components/infra/VirtualDesktopPoolCard";
import { ToastProvider } from "@/components/ui/toast";
import type { LiveStageController, RemoteStageController } from "@/hooks/useBot";
import type { BotStatus } from "@/lib/bot";
import type { Agent, Machine } from "@/lib/catalog";
import { I18nProvider } from "@/lib/i18n";
import { SessionProvider } from "@/lib/session";
import { isBotRemoteVirtualDesktopMode, type MachineVirtualDesktopPool } from "@/lib/vdesktop";
import { PreferencesProvider } from "@/providers/preferences";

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

const sampleMachine: Machine = {
  id: "m-pool-1",
  kind: "user",
  name: "gpu-linux-01",
  hostname: "gpu-linux-01.internal",
  os: "linux",
  arch: "amd64",
  daemon_state: "online",
  tools: [],
  runtime_skills: [],
  runtime_mcp_servers: [],
  registrations: [],
  created_at: "2026-12-01T00:00:00Z",
  version: 1,
};

function makePoolSnapshot(overrides: Partial<MachineVirtualDesktopPool> = {}): MachineVirtualDesktopPool {
  return {
    machine_id: "m-pool-1",
    connected: true,
    config: {
      enabled: true,
      max_instances: 4,
      cpus_per_desktop: 2,
      memory_mib_per_desktop: 2048,
      shm_size_mib: 512,
      pids_limit: 512,
      resolution: "1280x800",
      image: "ghcr.io/podgents/podgents-vdesktop:0.1.0",
      idle_sleep_minutes: 30,
      revision: 3,
    },
    observed: {
      revision: 3,
      docker_available: true,
      running_count: 1,
    },
    instances: [
      {
        id: "11111111-1111-1111-1111-111111111111",
        workspace_id: "ws-1",
        machine_id: "m-pool-1",
        machine_name: "gpu-linux-01",
        machine_online: true,
        agent_id: "ag-bot-1",
        agent_name: "Ops Bot",
        backend: "docker",
        state: "running",
        stage_session: "vdesktop-11111111111111111111111111111111",
        cpus: 2,
        memory_mib: 2048,
        shm_size_mib: 512,
        pids_limit: 512,
        resolution: "1280x800",
        image: "ghcr.io/podgents/podgents-vdesktop:0.1.0",
        idle_sleep_minutes: 30,
        last_activity_at: "2026-12-09T02:00:00Z",
        created_at: "2026-12-09T01:00:00Z",
        updated_at: "2026-12-09T02:00:00Z",
      },
    ],
    ...overrides,
  };
}

describe("VirtualDesktopPoolCard", () => {
  afterEach(() => {
    vi.useRealTimers();
    vi.restoreAllMocks();
  });

  it("collapses to a single header row when disabled with no instances", () => {
    const disabled = makePoolSnapshot({
      config: { ...makePoolSnapshot().config, enabled: false },
      instances: [],
    });
    render(
      wrap(
        <VirtualDesktopPoolCard
          config={{ baseUrl: "", workspaceId: "ws-1", token: "tok" }}
          machine={sampleMachine}
          canEdit
          initialData={disabled}
        />,
      ),
    );
    expect(screen.getByText("虚拟桌面池")).toBeTruthy();
    expect(screen.queryByLabelText("最大实例数")).toBeNull();
  });

  it("renders configured limits, active instances, and submits updated settings", async () => {
    const fetchSpy = vi.spyOn(globalThis, "fetch").mockResolvedValue(
      new Response(
        JSON.stringify(
          makePoolSnapshot({
            config: { ...makePoolSnapshot().config, max_instances: 6, revision: 4 },
          }),
        ),
        { status: 200, headers: { "Content-Type": "application/json" } },
      ),
    );

    render(
      wrap(
        <VirtualDesktopPoolCard
          config={{ baseUrl: "", workspaceId: "ws-1", token: "tok" }}
          machine={sampleMachine}
          canEdit
          initialData={makePoolSnapshot()}
        />,
      ),
    );

    expect(screen.getByText("1 / 4")).toBeTruthy();
    expect(screen.getByRole("link", { name: "Ops Bot" })).toHaveAttribute("href", "#/agents/ag-bot-1/bot");
    expect(screen.getByText("2C · 2G · 1280x800")).toBeTruthy();

    const maxInput = screen.getByLabelText("最大实例数") as HTMLInputElement;
    fireEvent.change(maxInput, { target: { value: "6" } });
    fireEvent.click(screen.getByRole("button", { name: "保存" }));

    await waitFor(() => {
      expect(fetchSpy).toHaveBeenCalledTimes(1);
    });
    const firstCall = fetchSpy.mock.calls[0];
    expect(firstCall).toBeTruthy();
    const [url, init] = firstCall!;
    expect(String(url)).toContain("/machines/m-pool-1/virtual-desktop-pool");
    expect(init?.method).toBe("PUT");
    const sent = JSON.parse(String(init?.body)) as Record<string, unknown>;
    expect(sent.max_instances).toBe(6);
    expect(sent.revision).toBe(3);
  });

  it("preserves unsaved draft edits across periodic background polls", async () => {
    vi.useFakeTimers();
    const fetchSpy = vi
      .spyOn(globalThis, "fetch")
      .mockResolvedValueOnce(
        new Response(JSON.stringify(makePoolSnapshot()), {
          status: 200,
          headers: { "Content-Type": "application/json" },
        }),
      )
      .mockResolvedValueOnce(
        new Response(
          JSON.stringify(
            makePoolSnapshot({
              observed: { revision: 3, docker_available: true, running_count: 2 },
            }),
          ),
          { status: 200, headers: { "Content-Type": "application/json" } },
        ),
      );

    render(
      wrap(
        <VirtualDesktopPoolCard
          config={{ baseUrl: "", workspaceId: "ws-1", token: "tok" }}
          machine={sampleMachine}
          canEdit
        />,
      ),
    );

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });
    expect(fetchSpy).toHaveBeenCalledTimes(1);

    const maxInput = screen.getByLabelText("最大实例数") as HTMLInputElement;
    expect(maxInput.value).toBe("4");
    fireEvent.change(maxInput, { target: { value: "8" } });
    expect(maxInput.value).toBe("8");

    await act(async () => {
      vi.advanceTimersByTime(15_000);
      await Promise.resolve();
      await Promise.resolve();
    });
    expect(fetchSpy).toHaveBeenCalledTimes(2);
    expect((screen.getByLabelText("最大实例数") as HTMLInputElement).value).toBe("8");
  });

  it("shows update prompt for outdated pool config and upgrades to recommended image in one click", async () => {
    const fetchSpy = vi.spyOn(globalThis, "fetch").mockResolvedValue(
      new Response(
        JSON.stringify(
          makePoolSnapshot({
            config: {
              ...makePoolSnapshot().config,
              image: "ghcr.io/podgents/podgents-vdesktop:0.2.0",
              revision: 4,
            },
          }),
        ),
        { status: 200, headers: { "Content-Type": "application/json" } },
      ),
    );

    render(
      wrap(
        <VirtualDesktopPoolCard
          config={{ baseUrl: "", workspaceId: "ws-1", token: "tok" }}
          machine={sampleMachine}
          canEdit
          initialData={makePoolSnapshot()}
          vdesktopMeta={{
            repository: "ghcr.io/podgents/podgents-vdesktop",
            recommended_tag: "0.2.0",
            recommended_image: "ghcr.io/podgents/podgents-vdesktop:0.2.0",
            available_tags: ["0.2.0", "0.1.0"],
          }}
        />,
      ),
    );

    expect(screen.getByTestId("vdesktop-pool-update-badge")).toHaveTextContent("可更新 0.2.0");
    fireEvent.click(screen.getByRole("button", { name: "升级至 0.2.0" }));

    await waitFor(() => {
      expect(fetchSpy).toHaveBeenCalledTimes(1);
    });
    const [, init] = fetchSpy.mock.calls[0]!;
    const sent = JSON.parse(String(init?.body)) as Record<string, unknown>;
    expect(sent.image).toBe("ghcr.io/podgents/podgents-vdesktop:0.2.0");
  });

  it("highlights outdated pool instances and upgrades them via the upgrade endpoint", async () => {
    const base = makePoolSnapshot({
      config: {
        ...makePoolSnapshot().config,
        image: "ghcr.io/podgents/podgents-vdesktop:0.2.0",
        revision: 4,
      },
    });
    const fetchSpy = vi
      .spyOn(globalThis, "fetch")
      .mockResolvedValueOnce(
        new Response(
          JSON.stringify({
            ...base.instances[0]!,
            image: "ghcr.io/podgents/podgents-vdesktop:0.2.0",
          }),
          { status: 200, headers: { "Content-Type": "application/json" } },
        ),
      )
      .mockResolvedValueOnce(
        new Response(
          JSON.stringify({
            ...base,
            instances: [{ ...base.instances[0]!, image: "ghcr.io/podgents/podgents-vdesktop:0.2.0" }],
          }),
          { status: 200, headers: { "Content-Type": "application/json" } },
        ),
      );

    render(
      wrap(
        <VirtualDesktopPoolCard
          config={{ baseUrl: "", workspaceId: "ws-1", token: "tok" }}
          machine={sampleMachine}
          canEdit
          initialData={base}
          vdesktopMeta={{
            repository: "ghcr.io/podgents/podgents-vdesktop",
            recommended_tag: "0.2.0",
            recommended_image: "ghcr.io/podgents/podgents-vdesktop:0.2.0",
            available_tags: ["0.2.0", "0.1.0"],
          }}
        />,
      ),
    );

    expect(screen.getByText("0.1.0 → 0.2.0")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "更新全部实例" }));

    await waitFor(() => {
      expect(fetchSpy).toHaveBeenCalledTimes(2);
    });
    const [upgradeUrl, upgradeInit] = fetchSpy.mock.calls[0]!;
    expect(String(upgradeUrl)).toContain("/virtual-desktops/11111111-1111-1111-1111-111111111111/upgrade");
    expect(upgradeInit?.method).toBe("POST");
    expect(JSON.parse(String(upgradeInit?.body))).toEqual({
      image: "ghcr.io/podgents/podgents-vdesktop:0.2.0",
      force_pull: true,
    });
  });
});

describe("BotDesktopTab remote virtual desktop pool", () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  const officialAgent = {
    id: "ag-official-1",
    name: "Cloud Bot",
    runtime_kind: "official",
    tool: "pi",
    model: "gpt-5",
    enabled: true,
    visibility: "private",
    created_by: "u-1",
  } as unknown as Agent;

  const liveStage: LiveStageController = {
    supported: false,
    status: null,
    busy: false,
    open: vi.fn(async () => {}),
    hide: vi.fn(async () => {}),
    setEnabled: vi.fn(async () => {}),
    setCursorOverlay: vi.fn(async () => {}),
    setPresentation: vi.fn(async () => {}),
  };

  const remoteStage: RemoteStageController = {
    supported: true,
    unsupportedReason: null,
    active: true,
    sessionName: "vdesktop-11111111111111111111111111111111",
    machineName: "gpu-linux-01",
    connectionState: "open",
    streamState: "live",
    frame: null,
    frameUrl: "",
    frameTitle: "Linux",
    frameWidth: 1280,
    frameHeight: 800,
    viewerCount: 1,
    controller: null,
    youAreController: false,
    controlBusy: false,
    screenshotBusy: false,
    errorReason: null,
    acquireControl: vi.fn(),
    releaseControl: vi.fn(),
    sendInput: vi.fn(),
    requestScreenshot: vi.fn(),
    saveScreenshot: vi.fn(async () => "file-1"),
    reconnect: vi.fn(),
  };

  it("shows remote virtual desktop stage and leased host for Official Runtime Bots", () => {
    const status: BotStatus = {
      state: "sleeping",
      today_wake_count: 0,
      today_token_usage: 0,
      open_todo_count: 0,
      pending_followup_count: 0,
      routine_count: 0,
      pending_approval_count: 0,
      memory_bytes: 0,
      memory_max_bytes: 32768,
      browser_session: "bot-official",
      virtual_desktop: {
        available: true,
        mode: "remote",
        source: "auto",
        pool_ready: true,
        pool_machines: 1,
        pool_capacity: 4,
        pool_in_use: 1,
        instance: makePoolSnapshot().instances[0],
      },
    };

    render(
      wrap(
        <BotDesktopTab
          agent={officialAgent}
          status={status}
          liveStage={liveStage}
          remoteStage={remoteStage}
          stageSurface="virtual"
          canManage
          config={{ baseUrl: "", workspaceId: "ws-1", token: "tok" }}
        />,
      ),
    );

    expect(screen.queryByText("官方运行时暂不支持远程桌面")).toBeNull();
    expect(screen.getByText("gpu-linux-01")).toBeTruthy();
    expect(screen.getByText("2C·2G")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "启动" })).toBeNull();
  });

  it("shows start button to wake sleeping or errored leased remote desktops", async () => {
    const fetchSpy = vi.spyOn(globalThis, "fetch").mockResolvedValue(
      new Response(JSON.stringify(makePoolSnapshot().instances[0]), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      }),
    );
    const onBotMutated = vi.fn();
    const sleepingStatus: BotStatus = {
      state: "sleeping",
      today_wake_count: 0,
      today_token_usage: 0,
      open_todo_count: 0,
      pending_followup_count: 0,
      routine_count: 0,
      pending_approval_count: 0,
      memory_bytes: 0,
      memory_max_bytes: 32768,
      browser_session: "bot-official",
      virtual_desktop: {
        available: true,
        mode: "remote",
        source: "pool",
        pool_ready: true,
        pool_machines: 1,
        pool_capacity: 4,
        pool_in_use: 1,
        instance: { ...makePoolSnapshot().instances[0]!, state: "sleeping" },
      },
    };

    const { rerender } = render(
      wrap(
        <BotDesktopTab
          agent={officialAgent}
          status={sleepingStatus}
          liveStage={liveStage}
          remoteStage={remoteStage}
          stageSurface="virtual"
          canManage
          config={{ baseUrl: "", workspaceId: "ws-1", token: "tok" }}
          onBotMutated={onBotMutated}
        />,
      ),
    );

    fireEvent.click(screen.getByRole("button", { name: "启动" }));
    await waitFor(() => {
      expect(fetchSpy).toHaveBeenCalledTimes(1);
    });
    expect(String(fetchSpy.mock.calls[0]?.[0])).toContain("/agents/ag-official-1/bot/virtual-desktop/acquire");
    expect(onBotMutated).toHaveBeenCalledTimes(1);

    rerender(
      wrap(
        <BotDesktopTab
          agent={officialAgent}
          status={{
            ...sleepingStatus,
            virtual_desktop: {
              ...sleepingStatus.virtual_desktop!,
              instance: { ...makePoolSnapshot().instances[0]!, state: "error" },
            },
          }}
          liveStage={liveStage}
          remoteStage={remoteStage}
          stageSurface="virtual"
          canManage
          config={{ baseUrl: "", workspaceId: "ws-1", token: "tok" }}
        />,
      ),
    );
    expect(screen.getByRole("button", { name: "启动" })).toBeTruthy();

    rerender(
      wrap(
        <BotDesktopTab
          agent={officialAgent}
          status={{
            ...sleepingStatus,
            virtual_desktop: {
              ...sleepingStatus.virtual_desktop!,
              instance: { ...makePoolSnapshot().instances[0]!, state: "starting" },
            },
          }}
          liveStage={liveStage}
          remoteStage={remoteStage}
          stageSurface="virtual"
          canManage
          config={{ baseUrl: "", workspaceId: "ws-1", token: "tok" }}
        />,
      ),
    );
    expect(screen.queryByRole("button", { name: "启动" })).toBeNull();
  });

  it("shows disconnected badge instead of waiting when remote virtual desktop stream errors on a local desktop host", () => {
    const localMachineAgent = {
      id: "ag-local-pool-1",
      name: "Personal Bot",
      runtime_kind: "machine",
      machine_id: "m-local-mac",
      tool: "antigravity",
      model: "gemini-4-neon-medium",
      enabled: true,
      visibility: "private",
      created_by: "u-1",
    } as unknown as Agent;

    const localMacMachine: Machine = {
      ...sampleMachine,
      id: "m-local-mac",
      kind: "desktop",
      owner_user_id: "u-1",
      name: "MacBook-Air.local",
      os: "darwin",
      arch: "arm64",
      daemon_state: "offline",
    };

    const status: BotStatus = {
      state: "sleeping",
      today_wake_count: 0,
      today_token_usage: 0,
      open_todo_count: 0,
      pending_followup_count: 0,
      routine_count: 0,
      pending_approval_count: 0,
      memory_bytes: 0,
      memory_max_bytes: 32768,
      browser_session: "bot-local",
      virtual_desktop: {
        available: true,
        mode: "remote",
        source: "pool",
        pool_ready: true,
        pool_machines: 1,
        pool_capacity: 2,
        pool_in_use: 1,
        instance: makePoolSnapshot().instances[0],
      },
    };

    const disconnectedStage: RemoteStageController = {
      ...remoteStage,
      connectionState: "error",
      streamState: "stopped",
      errorReason: null,
    };

    const localLiveStage: LiveStageController = {
      ...liveStage,
      supported: true,
    };

    render(
      wrap(
        <BotDesktopTab
          agent={localMachineAgent}
          machine={localMacMachine}
          status={status}
          liveStage={localLiveStage}
          remoteStage={disconnectedStage}
          stageSurface="virtual"
          currentUserId="u-1"
          canManage
          config={{ baseUrl: "", workspaceId: "ws-1", token: "tok" }}
        />,
      ),
    );

    const badge = document.querySelector("[data-stage-status-badge='panel']");
    expect(badge?.textContent).toBe("已断开");
    expect(screen.queryByText("等待虚拟桌面启动")).toBeNull();
    expect(screen.getByRole("button", { name: "重连" })).toBeTruthy();
  });

  it("displays pinned host status when no instance is leased and warns when active lease host mismatches", () => {
    const pinnedIdleStatus: BotStatus = {
      state: "sleeping",
      today_wake_count: 0,
      today_token_usage: 0,
      open_todo_count: 0,
      pending_followup_count: 0,
      routine_count: 0,
      pending_approval_count: 0,
      memory_bytes: 0,
      memory_max_bytes: 32768,
      browser_session: "bot-official",
      virtual_desktop: {
        available: true,
        mode: "remote",
        source: "pool",
        pinned_machine_id: "m-pool-2",
        pinned_machine_name: "gpu-linux-02",
        pinned_machine_ready: true,
        pool_ready: true,
        pool_machines: 1,
        pool_capacity: 2,
        pool_in_use: 1,
        instance: null,
      },
    };

    const { rerender } = render(
      wrap(
        <BotDesktopTab
          agent={officialAgent}
          status={pinnedIdleStatus}
          liveStage={liveStage}
          remoteStage={remoteStage}
          stageSurface="virtual"
          canManage
          config={{ baseUrl: "", workspaceId: "ws-1", token: "tok" }}
        />,
      ),
    );
    expect(screen.getByText("gpu-linux-02")).toBeTruthy();
    expect(screen.getByText("1/2")).toBeTruthy();
    expect(screen.getByRole("button", { name: "启动" })).toBeTruthy();

    rerender(
      wrap(
        <BotDesktopTab
          agent={officialAgent}
          status={{
            ...pinnedIdleStatus,
            virtual_desktop: {
              ...pinnedIdleStatus.virtual_desktop!,
              instance: makePoolSnapshot().instances[0],
            },
          }}
          liveStage={liveStage}
          remoteStage={remoteStage}
          stageSurface="virtual"
          canManage
          config={{ baseUrl: "", workspaceId: "ws-1", token: "tok" }}
        />,
      ),
    );
    expect(screen.getByLabelText("已切换指定宿主机，释放当前实例后生效")).toBeTruthy();
  });

  it("resolves remote pool mode consistently for pinned auto bots and offline official pinned hosts", () => {
    // Non-official bot with source="auto" and a pinned remote host always targets remote mode (even if offline/unleased).
    expect(
      isBotRemoteVirtualDesktopMode(false, {
        available: false,
        mode: "none",
        source: "auto",
        pinned_machine_id: "m-pool-2",
        pinned_machine_name: "gpu-linux-02",
        pinned_machine_ready: false,
        pool_ready: false,
        pool_machines: 0,
        pool_capacity: 0,
        pool_in_use: 0,
        instance: null,
      }),
    ).toBe(true);

    // Non-official bot with source="auto" and no pinned host stays local when local virtual desktop is active.
    expect(
      isBotRemoteVirtualDesktopMode(false, {
        available: true,
        mode: "local",
        source: "auto",
        pool_ready: true,
        pool_machines: 1,
        pool_capacity: 2,
        pool_in_use: 0,
        instance: null,
      }),
    ).toBe(false);

    // Official bot with an offline pinned host and no lease still stays in remote pool mode across parent and child views.
    expect(
      isBotRemoteVirtualDesktopMode(true, {
        available: false,
        mode: "none",
        source: "auto",
        pinned_machine_id: "m-pool-2",
        pinned_machine_name: "gpu-linux-02",
        pinned_machine_ready: false,
        pool_ready: false,
        pool_machines: 0,
        pool_capacity: 0,
        pool_in_use: 0,
        instance: null,
      }),
    ).toBe(true);

    // Local-only source never enters remote pool mode.
    expect(
      isBotRemoteVirtualDesktopMode(false, {
        available: true,
        mode: "local",
        source: "local",
        pool_ready: true,
        pool_machines: 1,
        pool_capacity: 2,
        pool_in_use: 0,
        instance: null,
      }),
    ).toBe(false);
  });
});
