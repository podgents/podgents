import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";
import { toast as sonnerToast } from "sonner";

import { DesktopPane } from "@/components/settings/DesktopPane";
import { DesktopRuntimeSync } from "@/components/shell/DesktopRuntimeSync";
import { ToastProvider } from "@/components/ui/toast";
import type {
  DesktopPermissionsSnapshot,
  LocalRuntimeStatus,
  StopStandaloneResult,
} from "@/lib/desktop";
import { I18nProvider } from "@/lib/i18n";
import type { ServerLocalRuntimeStatus } from "@/lib/infra";
import { PreferencesProvider } from "@/providers/preferences";

const mockSession = {
  status: "authenticated" as const,
  user: { id: "user-1", email: "owner@example.com", display_name: "Owner" },
  workspace: { id: "ws-1", name: "Core" },
  config: { baseUrl: "https://podgents.example.com", workspaceId: "ws-1", token: "session-token" },
  can: (point: string) => point === "infra.runtime.local",
};

const getLocalRuntimeStatusMock = vi.fn<() => Promise<ServerLocalRuntimeStatus>>();
const createLocalRuntimeTokenMock = vi.fn(async () => ({
  token: "connect-token-1",
  expires_at: "2026-12-07T13:00:00Z",
}));

vi.mock("@/lib/session", () => ({
  useSession: () => mockSession,
}));

vi.mock("@/lib/infra", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/infra")>();
  return {
    ...actual,
    getLocalRuntimeStatus: (...args: unknown[]) => getLocalRuntimeStatusMock(...(args as [])),
    createLocalRuntimeToken: (...args: unknown[]) => createLocalRuntimeTokenMock(...(args as [])),
  };
});

let runtimeState: LocalRuntimeStatus;
let stopStandaloneResult: StopStandaloneResult;
let permissionsSnapshot: DesktopPermissionsSnapshot | null;
const runtimeListeners = new Set<(state: LocalRuntimeStatus) => void>();
const permissionsListeners = new Set<(snapshot: DesktopPermissionsSnapshot) => void>();

const localRuntimeBridgeMock = {
  status: vi.fn(async () => runtimeState),
  enable: vi.fn(async () => {
    runtimeState = {
      ...runtimeState,
      state: "enrolled",
      serverUrl: "https://podgents.example.com",
      machineId: "machine-1",
      machineIds: { "ws-1": "machine-1" },
      workspaces: ["ws-1"],
      owners: { "ws-1": "user-1" },
      standaloneWorkspaces: undefined,
    };
    return runtimeState;
  }),
  disable: vi.fn(async () => runtimeState),
  keepStandalone: vi.fn(async (workspaceId: string) => {
    runtimeState = { ...runtimeState, standaloneWorkspaces: [workspaceId] };
    return runtimeState;
  }),
  stopStandalone: vi.fn(async () => stopStandaloneResult),
  onStatus: (listener: (state: LocalRuntimeStatus) => void) => {
    runtimeListeners.add(listener);
    return () => runtimeListeners.delete(listener);
  },
  settings: vi.fn(async () => ({ capacity: 1, runTimeoutMinutes: 0, idleTimeoutMinutes: 120 })),
  saveSettings: vi.fn(async (next: { capacity: number; runTimeoutMinutes: number; idleTimeoutMinutes: number }) => next),
};

function installDesktopBridge(withPermissions = false) {
  (window as Window & { podgentsDesktop?: unknown }).podgentsDesktop = {
    version: "0.2.0",
    platform: "darwin",
    checkForUpdates: vi.fn(async () => undefined),
    localRuntime: localRuntimeBridgeMock,
    ...(withPermissions
      ? {
          permissions: {
            status: vi.fn(async () => permissionsSnapshot!),
            request: vi.fn(),
            openSettings: vi.fn(),
            completeOnboarding: vi.fn(),
            onStatus: (listener: (snapshot: DesktopPermissionsSnapshot) => void) => {
              permissionsListeners.add(listener);
              return () => permissionsListeners.delete(listener);
            },
          },
        }
      : {}),
  };
}

function wrap(node: ReactNode) {
  return (
    <PreferencesProvider>
      <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
        <ToastProvider>{node}</ToastProvider>
      </I18nProvider>
    </PreferencesProvider>
  );
}

beforeEach(() => {
  window.localStorage.clear();
  runtimeState = { state: "idle", deviceId: "device-abc", piVersion: "1.5.2" };
  stopStandaloneResult = { outcome: "stopped" };
  permissionsSnapshot = null;
  runtimeListeners.clear();
  permissionsListeners.clear();
  getLocalRuntimeStatusMock.mockReset();
  createLocalRuntimeTokenMock.mockClear();
  localRuntimeBridgeMock.status.mockClear();
  localRuntimeBridgeMock.enable.mockClear();
  localRuntimeBridgeMock.disable.mockClear();
  localRuntimeBridgeMock.keepStandalone.mockClear();
  localRuntimeBridgeMock.stopStandalone.mockClear();
  installDesktopBridge(false);
});

afterEach(() => {
  sonnerToast.dismiss();
  delete (window as Window & { podgentsDesktop?: unknown }).podgentsDesktop;
});

describe("桌面端同空间独立 Daemon 冲突处理", () => {
  it("同空间检测到独立 Daemon 时不自动接管，弹窗支持保留独立 Daemon", async () => {
    getLocalRuntimeStatusMock.mockResolvedValue({
      state: "none",
      standalone_machine: {
        id: "m-standalone",
        name: "dev-mac",
        daemon_version: "0.2.0",
        daemon_state: "online",
      },
    });

    render(wrap(<DesktopRuntimeSync />));

    expect(await screen.findByRole("dialog")).toBeInTheDocument();
    expect(screen.getByText("本机已接入独立 Daemon")).toBeInTheDocument();
    expect(screen.getByText("dev-mac")).toBeInTheDocument();
    expect(screen.getByText("v0.2.0")).toBeInTheDocument();
    expect(localRuntimeBridgeMock.enable).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole("button", { name: "保留独立 Daemon" }));

    await waitFor(() => expect(localRuntimeBridgeMock.keepStandalone).toHaveBeenCalledWith("ws-1"));
    expect(localRuntimeBridgeMock.enable).not.toHaveBeenCalled();
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("选择切换为桌面端时接管本空间并停用未在其它空间使用的独立 Daemon", async () => {
    getLocalRuntimeStatusMock.mockResolvedValue({
      state: "none",
      standalone_machine: {
        id: "m-standalone",
        name: "dev-mac",
        daemon_version: "0.2.0",
        daemon_state: "online",
      },
    });

    render(wrap(<DesktopRuntimeSync />));
    expect(await screen.findByRole("dialog")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("radio", { name: /切换为桌面端运行/ }));
    fireEvent.click(screen.getByRole("button", { name: "切换为桌面端" }));

    await waitFor(() => expect(localRuntimeBridgeMock.enable).toHaveBeenCalledTimes(1));
    await waitFor(() => expect(localRuntimeBridgeMock.stopStandalone).toHaveBeenCalledWith("ws-1"));
    expect(await screen.findByText("已切换为桌面端运行，原独立 Daemon 已停用")).toBeInTheDocument();
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("原独立 Daemon 仍在服务其它空间时提示保留运行", async () => {
    stopStandaloneResult = { outcome: "kept_for_other_workspaces", otherWorkspaces: 1 };
    getLocalRuntimeStatusMock.mockResolvedValue({
      state: "none",
      standalone_machine: {
        id: "m-standalone",
        name: "dev-mac",
        daemon_state: "online",
      },
    });

    render(wrap(<DesktopRuntimeSync />));
    expect(await screen.findByRole("dialog")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("radio", { name: /切换为桌面端运行/ }));
    fireEvent.click(screen.getByRole("button", { name: "切换为桌面端" }));

    expect(await screen.findByText("已切换为桌面端运行，原 Daemon 仍服务其它空间")).toBeInTheDocument();
  });

  it("已选择保留独立 Daemon 的空间不再弹窗也不自动接管", async () => {
    runtimeState = { state: "idle", deviceId: "device-abc", standaloneWorkspaces: ["ws-1"] };
    getLocalRuntimeStatusMock.mockResolvedValue({
      state: "none",
      standalone_machine: {
        id: "m-standalone",
        name: "dev-mac",
        daemon_state: "online",
      },
    });

    render(wrap(<DesktopRuntimeSync />));

    await waitFor(() => expect(getLocalRuntimeStatusMock).toHaveBeenCalledTimes(1));
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(localRuntimeBridgeMock.enable).not.toHaveBeenCalled();
  });

  it("当前空间无独立 Daemon 时直接静默接入桌面端运行时", async () => {
    getLocalRuntimeStatusMock.mockResolvedValue({ state: "none" });

    render(wrap(<DesktopRuntimeSync />));

    await waitFor(() => expect(localRuntimeBridgeMock.enable).toHaveBeenCalledTimes(1));
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("权限引导未完成时先阻塞自动接管，引导结束后再展示选择弹窗", async () => {
    permissionsSnapshot = {
      platform: "darwin",
      onboardingCompleted: false,
      items: [{ id: "notifications", state: "prompt", canRequest: true, canOpenSettings: true }],
    };
    installDesktopBridge(true);
    getLocalRuntimeStatusMock.mockResolvedValue({
      state: "none",
      standalone_machine: {
        id: "m-standalone",
        name: "dev-mac",
        daemon_state: "online",
      },
    });

    render(wrap(<DesktopRuntimeSync />));

    await waitFor(() => expect(getLocalRuntimeStatusMock).toHaveBeenCalledTimes(1));
    expect(localRuntimeBridgeMock.enable).not.toHaveBeenCalled();
    expect(screen.queryByRole("dialog")).toBeNull();

    act(() => {
      for (const listener of permissionsListeners) {
        listener({ ...permissionsSnapshot!, onboardingCompleted: true });
      }
    });

    expect(await screen.findByRole("dialog")).toBeInTheDocument();
  });

  it("桌面端设置页展示当前保留的独立 Daemon 状态并支持一键切换", async () => {
    runtimeState = { state: "idle", deviceId: "device-abc", piVersion: "1.5.2", standaloneWorkspaces: ["ws-1"] };
    getLocalRuntimeStatusMock
      .mockResolvedValueOnce({
        state: "none",
        standalone_machine: {
          id: "m-standalone",
          name: "dev-mac",
          daemon_version: "0.2.0",
          daemon_state: "online",
        },
      })
      .mockResolvedValue({ state: "active", machine_id: "machine-1" });

    render(wrap(<DesktopPane />));

    expect(await screen.findByText("使用独立 Daemon")).toBeInTheDocument();
    expect(screen.getByText("dev-mac")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "切换为桌面端" }));

    await waitFor(() => expect(localRuntimeBridgeMock.enable).toHaveBeenCalledTimes(1));
    await waitFor(() => expect(localRuntimeBridgeMock.stopStandalone).toHaveBeenCalledWith("ws-1"));
    expect(await screen.findByText("已切换为桌面端运行，原独立 Daemon 已停用")).toBeInTheDocument();
  });
});
