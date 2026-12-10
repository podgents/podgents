import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";
import { toast as sonnerToast } from "sonner";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { BotDesktopTab } from "@/components/bot/BotDesktopTab";
import { VirtualDesktopCard } from "@/components/settings/VirtualDesktopCard";
import { ToastProvider } from "@/components/ui/toast";
import type { LiveStageController, RemoteStageController } from "@/hooks/useBot";
import type { BotStatus } from "@/lib/bot";
import type { Agent, Machine } from "@/lib/catalog";
import type { DesktopVirtualDesktopBridge, VirtualDesktopStatus } from "@/lib/desktop";
import { I18nProvider } from "@/lib/i18n";
import { SessionProvider } from "@/lib/session";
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

function makeBridge(initial: VirtualDesktopStatus) {
  let current = initial;
  const bridge: DesktopVirtualDesktopBridge = {
    status: vi.fn(async () => current),
    updateConfig: vi.fn(async (patch) => {
      current = {
        ...current,
        ...(patch.enabled !== undefined ? { enabled: patch.enabled, state: patch.enabled ? "sleeping" : "off" } : {}),
        ...(patch.backend !== undefined ? { preferred_backend: patch.backend } : {}),
        ...(patch.resolution !== undefined ? { resolution: patch.resolution } : {}),
        ...(patch.profile !== undefined ? { profile: patch.profile } : {}),
        ...(patch.idle_sleep_minutes !== undefined ? { idle_sleep_minutes: patch.idle_sleep_minutes } : {}),
        ...(patch.mount_workspace !== undefined ? { mount_workspace: patch.mount_workspace } : {}),
        ...(patch.image !== undefined ? { image: patch.image } : {}),
      };
      return current;
    }),
    setup: vi.fn(async () => {
      current = { ...current, state: current.enabled ? "sleeping" : "off", can_setup: false, error_reason: undefined };
      return current;
    }),
    openDockerDownload: vi.fn(async () => true),
    prepare: vi.fn(async () => {
      current = { ...current, progress: 100 };
      return current;
    }),
    start: vi.fn(async () => {
      current = { ...current, enabled: true, state: "running", running_image: current.image, progress: 100 };
      return current;
    }),
    stop: vi.fn(async () => {
      current = { ...current, state: "sleeping", running_image: undefined };
      return current;
    }),
    restart: vi.fn(async () => {
      current = { ...current, state: "running", running_image: current.image };
      return current;
    }),
    reset: vi.fn(async () => {
      current = { ...current, state: "sleeping" };
      return current;
    }),
    cancelPrepare: vi.fn(async () => true),
    openInStage: vi.fn(async () => ({
      enabled: true,
      visible: true,
      mode: "expanded" as const,
      sessionCount: 1,
      desktopCursorOverlay: false,
      supportsDesktopCursorOverlay: false,
    })),
    onStatus: vi.fn(() => () => undefined),
  };
  return bridge;
}

const dummyAgent = {
  id: "agent-1",
  name: "Ops Bot",
  tool: "pi",
  model: "default",
  runtime_kind: "machine",
  machine_id: "m-1",
  enabled: true,
  public: false,
  created_by: "u-1",
} as unknown as Agent;

const dummyStatus = {
  state: "sleeping",
  browser_session: "bot-agent1",
} as unknown as BotStatus;

const dummyLiveStage: LiveStageController = {
  supported: false,
  status: null,
  busy: false,
  open: vi.fn(async () => undefined),
  hide: vi.fn(async () => undefined),
  setEnabled: vi.fn(async () => undefined),
  setCursorOverlay: vi.fn(async () => undefined),
};

const dummyRemoteStage: RemoteStageController = {
  active: true,
  supported: true,
  unsupportedReason: null,
  sessionName: "bot-agent1",
  connectionState: "open",
  streamState: "live",
  machineName: "MacBook",
  viewerCount: 1,
  controller: null,
  youAreController: false,
  frame: null,
  frameUrl: "",
  frameTitle: "",
  frameWidth: 1280,
  frameHeight: 800,
  errorReason: null,
  controlBusy: false,
  screenshotBusy: false,
  acquireControl: vi.fn(),
  releaseControl: vi.fn(),
  sendInput: vi.fn(),
  requestScreenshot: vi.fn(),
  saveScreenshot: vi.fn(async () => ""),
  reconnect: vi.fn(),
};

describe("VirtualDesktopCard", () => {
  beforeEach(() => {
    sonnerToast.dismiss();
  });

  it("stays collapsed while disabled and auto-starts when toggled on", async () => {
    const bridge = makeBridge({
      enabled: false,
      state: "off",
      backend: "boxlite",
      preferred_backend: "auto",
      supported_backends: ["boxlite", "docker"],
      resolution: "1280x800",
      profile: "standard",
      idle_sleep_minutes: 30,
      mount_workspace: true,
    });

    render(wrap(<VirtualDesktopCard bridge={bridge} />));
    const toggle = await screen.findByRole("switch", { name: "虚拟桌面" });
    expect(toggle).toHaveAttribute("aria-checked", "false");
    expect(screen.queryByText("分辨率")).not.toBeInTheDocument();

    fireEvent.click(toggle);
    await waitFor(() => {
      expect(bridge.updateConfig).toHaveBeenCalledWith({ enabled: true });
      expect(bridge.start).toHaveBeenCalled();
    });
    expect(await screen.findByText("运行中")).toBeInTheDocument();
    expect(screen.getByText("分辨率")).toBeInTheDocument();
    expect(screen.getByText("资源档位")).toBeInTheDocument();
  });

  it("hides resource profile row on native Linux Xvfb backend", async () => {
    const bridge = makeBridge({
      enabled: true,
      state: "running",
      backend: "xvfb",
      preferred_backend: "auto",
      supported_backends: ["xvfb", "docker"],
      resolution: "1280x800",
      idle_sleep_minutes: 30,
      mount_workspace: true,
    });

    render(wrap(<VirtualDesktopCard bridge={bridge} />));
    expect(await screen.findByText("分辨率")).toBeInTheDocument();
    expect(screen.queryByText("资源档位")).not.toBeInTheDocument();
    expect(screen.queryByText("镜像版本")).not.toBeInTheDocument();
  });

  it("shows progress bar and cancel button during first-time preparation", async () => {
    const bridge = makeBridge({
      enabled: true,
      state: "preparing",
      backend: "boxlite",
      progress: 64,
    });

    render(wrap(<VirtualDesktopCard bridge={bridge} />));
    expect(await screen.findByText("准备中 · 64%")).toBeInTheDocument();
    expect(screen.getByRole("progressbar")).toHaveAttribute("aria-valuenow", "64");

    fireEvent.click(screen.getByRole("button", { name: "取消" }));
    expect(bridge.cancelPrepare).toHaveBeenCalledTimes(1);
  });

  it("shows compact requirement label and disables toggle when Docker is missing", async () => {
    const bridge = makeBridge({
      enabled: false,
      state: "unavailable",
      error_reason: "docker_required",
    });

    render(wrap(<VirtualDesktopCard bridge={bridge} />));
    expect(await screen.findByText("需安装 Docker")).toBeInTheDocument();
    expect(screen.getByRole("switch", { name: "虚拟桌面" })).toBeDisabled();
  });

  it("guides Windows Docker install with confirmation, then auto-enables and starts", async () => {
    const bridge = makeBridge({
      enabled: false,
      state: "unavailable",
      can_setup: true,
      error_reason: "docker_required",
    });

    render(wrap(<VirtualDesktopCard bridge={bridge} />));
    const installBtn = await screen.findByRole("button", { name: "安装 Docker" });
    fireEvent.click(installBtn);

    expect(await screen.findByText("自动安装 Docker Desktop")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "官网下载" })).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "继续" }));
    await waitFor(() => {
      expect(bridge.setup).toHaveBeenCalledTimes(1);
      expect(bridge.updateConfig).toHaveBeenCalledWith({ enabled: true });
      expect(bridge.start).toHaveBeenCalledTimes(1);
    });
  });

  it("starts stopped Docker and switches Windows containers immediately without confirmation", async () => {
    const stoppedBridge = makeBridge({
      enabled: false,
      state: "unavailable",
      can_setup: true,
      error_reason: "docker_not_running",
    });
    const { unmount } = render(wrap(<VirtualDesktopCard bridge={stoppedBridge} />));
    fireEvent.click(await screen.findByRole("button", { name: "启动 Docker" }));
    await waitFor(() => expect(stoppedBridge.setup).toHaveBeenCalledTimes(1));
    unmount();

    const modeBridge = makeBridge({
      enabled: false,
      state: "unavailable",
      can_setup: true,
      error_reason: "docker_windows_containers",
    });
    render(wrap(<VirtualDesktopCard bridge={modeBridge} />));
    fireEvent.click(await screen.findByRole("button", { name: "切换模式" }));
    await waitFor(() => expect(modeBridge.setup).toHaveBeenCalledTimes(1));
  });

  it("renders phase progress while setup runs before enabled and handles restart/virtualization states", async () => {
    const dlBridge = makeBridge({
      enabled: false,
      state: "preparing",
      progress: 42,
      progress_phase: "download",
    });
    const { unmount: unmountDl } = render(wrap(<VirtualDesktopCard bridge={dlBridge} />));
    expect(await screen.findByText("下载 Docker · 42%")).toBeInTheDocument();
    expect(screen.getByRole("switch", { name: "虚拟桌面" })).toBeDisabled();
    fireEvent.click(screen.getByRole("button", { name: "取消" }));
    expect(dlBridge.cancelPrepare).toHaveBeenCalledTimes(1);
    unmountDl();

    const restartBridge = makeBridge({
      enabled: false,
      state: "unavailable",
      error_reason: "docker_restart_required",
    });
    const { unmount: unmountRestart } = render(wrap(<VirtualDesktopCard bridge={restartBridge} />));
    expect(await screen.findByText("重启电脑后生效")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "重新检测" }));
    await waitFor(() => expect(restartBridge.status).toHaveBeenCalledTimes(2));
    unmountRestart();

    const virtBridge = makeBridge({
      enabled: false,
      state: "unavailable",
      error_reason: "docker_virtualization_disabled",
    });
    const { unmount: unmountVirt } = render(wrap(<VirtualDesktopCard bridge={virtBridge} />));
    fireEvent.click(await screen.findByRole("button", { name: "指引" }));
    expect(await screen.findByText("开启硬件虚拟化")).toBeInTheDocument();
    unmountVirt();

    const errBridge = makeBridge({
      enabled: false,
      state: "error",
      error_reason: "setup_failed",
    });
    render(wrap(<VirtualDesktopCard bridge={errBridge} />));
    expect(await screen.findByText("异常")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "官网下载" }));
    expect(errBridge.openDockerDownload).toHaveBeenCalledTimes(1);

    // Returning focus to the window after installing Docker manually rechecks setup_failed automatically.
    vi.mocked(errBridge.status).mockResolvedValueOnce({
      enabled: false,
      state: "off",
      backend: "docker",
    });
    window.dispatchEvent(new Event("focus"));
    await waitFor(() => {
      expect(screen.queryByText("异常")).not.toBeInTheDocument();
      expect(screen.getByRole("switch", { name: "虚拟桌面" })).not.toBeDisabled();
    });
  });

  it("shows image update badge and upgrades running desktop with force pull while preserving data", async () => {
    const bridge = makeBridge({
      enabled: true,
      state: "running",
      backend: "docker",
      preferred_backend: "docker",
      supported_backends: ["docker"],
      resolution: "1280x800",
      profile: "standard",
      idle_sleep_minutes: 30,
      mount_workspace: true,
      image: "ghcr.io/podgents/podgents-vdesktop:0.1.0",
      running_image: "ghcr.io/podgents/podgents-vdesktop:0.1.0",
    });

    render(
      wrap(
        <VirtualDesktopCard
          bridge={bridge}
          vdesktopMeta={{
            repository: "ghcr.io/podgents/podgents-vdesktop",
            recommended_tag: "0.2.0",
            recommended_image: "ghcr.io/podgents/podgents-vdesktop:0.2.0",
            available_tags: ["0.2.0", "0.1.0"],
          }}
        />,
      ),
    );

    expect(await screen.findByTestId("vdesktop-update-badge")).toHaveTextContent("可更新 0.2.0");
    fireEvent.click(screen.getByRole("button", { name: "升级至 0.2.0" }));

    await waitFor(() => {
      expect(bridge.updateConfig).toHaveBeenCalledWith({
        image: "ghcr.io/podgents/podgents-vdesktop:0.2.0",
      });
      expect(bridge.restart).toHaveBeenCalledWith({ pull: true });
    });
    expect(bridge.reset).not.toHaveBeenCalled();
    expect(screen.queryByTestId("vdesktop-update-badge")).not.toBeInTheDocument();
  });

  it("supports custom image input and resolves bare version tags to the official repository", async () => {
    const bridge = makeBridge({
      enabled: true,
      state: "sleeping",
      backend: "docker",
      preferred_backend: "docker",
      supported_backends: ["docker"],
      resolution: "1280x800",
      profile: "standard",
      idle_sleep_minutes: 30,
      mount_workspace: true,
      image: "registry.internal/team/vdesktop:dev",
    });

    render(
      wrap(
        <VirtualDesktopCard
          bridge={bridge}
          vdesktopMeta={{
            repository: "ghcr.io/podgents/podgents-vdesktop",
            recommended_tag: "0.2.0",
            recommended_image: "ghcr.io/podgents/podgents-vdesktop:0.2.0",
            available_tags: ["0.2.0", "0.1.0"],
          }}
        />,
      ),
    );

    const input = (await screen.findByLabelText("版本号或镜像地址")) as HTMLInputElement;
    expect(input.value).toBe("registry.internal/team/vdesktop:dev");
    fireEvent.change(input, { target: { value: "0.1.5" } });
    fireEvent.click(screen.getByRole("button", { name: "应用" }));

    await waitFor(() => {
      expect(bridge.updateConfig).toHaveBeenCalledWith({
        image: "ghcr.io/podgents/podgents-vdesktop:0.1.5",
      });
      expect(bridge.prepare).toHaveBeenCalledWith({ pull: true });
    });
  });

  it("rolls back image config and shows error toast when pull fails during upgrade", async () => {
    const bridge = makeBridge({
      enabled: true,
      state: "running",
      backend: "docker",
      preferred_backend: "docker",
      supported_backends: ["docker"],
      resolution: "1280x800",
      profile: "standard",
      idle_sleep_minutes: 30,
      mount_workspace: true,
      image: "ghcr.io/podgents/podgents-vdesktop:0.1.0",
      running_image: "ghcr.io/podgents/podgents-vdesktop:0.1.0",
    });
    vi.mocked(bridge.restart).mockRejectedValueOnce(new Error("manifest unknown"));

    render(
      wrap(
        <VirtualDesktopCard
          bridge={bridge}
          vdesktopMeta={{
            repository: "ghcr.io/podgents/podgents-vdesktop",
            recommended_tag: "0.2.0",
            recommended_image: "ghcr.io/podgents/podgents-vdesktop:0.2.0",
            available_tags: ["0.2.0", "0.1.0"],
          }}
        />,
      ),
    );

    fireEvent.click(await screen.findByRole("button", { name: "升级至 0.2.0" }));

    await waitFor(() => {
      expect(bridge.updateConfig).toHaveBeenNthCalledWith(1, {
        image: "ghcr.io/podgents/podgents-vdesktop:0.2.0",
      });
      expect(bridge.restart).toHaveBeenCalledWith({ pull: true });
      expect(bridge.updateConfig).toHaveBeenNthCalledWith(2, {
        image: "ghcr.io/podgents/podgents-vdesktop:0.1.0",
      });
    });
    expect(await screen.findByText("操作失败，请重试")).toBeInTheDocument();
    expect(screen.queryByText("镜像已更新")).not.toBeInTheDocument();
    expect(screen.getByTestId("vdesktop-update-badge")).toHaveTextContent("可更新 0.2.0");
  });
});

describe("BotDesktopTab dual surface switch", () => {
  it("renders no surface switch when machine virtual desktop is off", () => {
    const machine = {
      id: "m-1",
      name: "Workstation",
      kind: "user",
      daemon_state: "online",
    } as unknown as Machine;

    render(
      wrap(
        <BotDesktopTab
          agent={dummyAgent}
          machine={machine}
          status={dummyStatus}
          liveStage={dummyLiveStage}
          remoteStage={dummyRemoteStage}
          onStageSurfaceChange={vi.fn()}
        />,
      ),
    );
    expect(screen.queryByRole("tab", { name: "虚拟桌面" })).not.toBeInTheDocument();
  });

  it("switches between browser and virtual desktop surfaces when enabled", () => {
    const onSurface = vi.fn();
    const machine = {
      id: "m-1",
      name: "Workstation",
      kind: "user",
      daemon_state: "online",
      virtual_desktop: { enabled: true, state: "running", backend: "boxlite", resolution: "1280x800" },
    } as unknown as Machine;

    render(
      wrap(
        <BotDesktopTab
          agent={dummyAgent}
          machine={machine}
          status={dummyStatus}
          liveStage={dummyLiveStage}
          remoteStage={dummyRemoteStage}
          stageSurface="browser"
          onStageSurfaceChange={onSurface}
        />,
      ),
    );
    const virtualTab = screen.getByRole("tab", { name: "虚拟桌面" });
    expect(screen.getByRole("tab", { name: "浏览器" })).toHaveAttribute("aria-selected", "true");
    fireEvent.click(virtualTab);
    expect(onSurface).toHaveBeenCalledWith("virtual");
  });
});
