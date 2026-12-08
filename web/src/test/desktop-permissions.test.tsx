import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";

import { DesktopPane } from "@/components/settings/DesktopPane";
import { NotificationsPane } from "@/components/settings/NotificationsPane";
import { DesktopPermissionHost } from "@/components/shell/DesktopPermissionHost";
import { ToastProvider } from "@/components/ui/toast";
import type {
  DesktopPermissionActionResult,
  DesktopPermissionId,
  DesktopPermissionsSnapshot,
} from "@/lib/desktop";
import { I18nProvider } from "@/lib/i18n";
import { SessionProvider } from "@/lib/session";
import { PreferencesProvider } from "@/providers/preferences";

let snapshot: DesktopPermissionsSnapshot;
const statusListeners = new Set<(next: DesktopPermissionsSnapshot) => void>();

const bridge = {
  version: "0.1.2",
  platform: "darwin",
  checkForUpdates: vi.fn(async () => undefined),
  notifications: {
    show: vi.fn(async () => true),
    test: vi.fn(async () => ({ ok: true })),
    onOpen: vi.fn(() => () => undefined),
  },
  permissions: {
    status: vi.fn(async () => snapshot),
    request: vi.fn(async (id: DesktopPermissionId): Promise<DesktopPermissionActionResult> => {
      snapshot = {
        ...snapshot,
        items: snapshot.items.map((item) => (item.id === id ? { ...item, state: "granted" } : item)),
      };
      return { snapshot, needsSettings: false };
    }),
    openSettings: vi.fn(async () => true),
    completeOnboarding: vi.fn(async () => {
      snapshot = { ...snapshot, onboardingCompleted: true };
      return snapshot;
    }),
    onStatus: (listener: (next: DesktopPermissionsSnapshot) => void) => {
      statusListeners.add(listener);
      return () => statusListeners.delete(listener);
    },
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
  snapshot = {
    platform: "darwin",
    onboardingCompleted: false,
    items: [
      { id: "notifications", state: "prompt", canRequest: true, canOpenSettings: true },
      { id: "accessibility", state: "denied", canRequest: true, canOpenSettings: true },
      { id: "screen_recording", state: "denied", canRequest: true, canOpenSettings: true },
    ],
  };
  statusListeners.clear();
  (window as Window & { podgentsDesktop?: typeof bridge }).podgentsDesktop = bridge;
  for (const fn of [
    bridge.notifications.show,
    bridge.notifications.test,
    bridge.permissions.status,
    bridge.permissions.request,
    bridge.permissions.openSettings,
    bridge.permissions.completeOnboarding,
  ]) {
    fn.mockClear();
  }
});

afterEach(() => {
  delete (window as Window & { podgentsDesktop?: typeof bridge }).podgentsDesktop;
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe("桌面端统一授权引导与设置", () => {
  it("首次打开存在未授权项时弹出授权向导并显示步骤指引", async () => {
    render(wrap(<DesktopPermissionHost enabled />));

    expect(await screen.findByText("授权本机权限")).toBeInTheDocument();
    expect(screen.getByText("0 / 3 已就绪")).toBeInTheDocument();
    expect(screen.getByText("系统通知")).toBeInTheDocument();
    expect(screen.getByText("辅助功能")).toBeInTheDocument();
    expect(screen.getByText("屏幕录制")).toBeInTheDocument();

    fireEvent.click(screen.getAllByRole("button", { name: "去授权" })[0]!);
    await waitFor(() => expect(bridge.permissions.request).toHaveBeenCalledWith("accessibility"));
    expect(await screen.findByText("1 / 3 已就绪")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "去授权" }));
    await waitFor(() => expect(bridge.permissions.request).toHaveBeenCalledWith("screen_recording"));
    expect(await screen.findByText("2 / 3 已就绪")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "稍后设置" }));
    await waitFor(() => expect(bridge.permissions.completeOnboarding).toHaveBeenCalledTimes(1));
  });

  it("权限未就绪时自动轮询更新并在全部就绪后停止轮询", async () => {
    render(wrap(<DesktopPermissionHost enabled />));

    expect(await screen.findByText("0 / 3 已就绪")).toBeInTheDocument();
    const initialCalls = bridge.permissions.status.mock.calls.length;

    snapshot = {
      ...snapshot,
      items: snapshot.items.map((item) => ({ ...item, state: "granted" })),
    };

    await waitFor(
      () => {
        expect(screen.getByText("所有本机权限已就绪")).toBeInTheDocument();
      },
      { timeout: 3_500 },
    );
    expect(bridge.permissions.status.mock.calls.length).toBeGreaterThan(initialCalls);
  });

  it("已授权通知但测试投递失败时仍提示失败", async () => {
    snapshot = {
      platform: "darwin",
      onboardingCompleted: true,
      items: [
        { id: "notifications", state: "granted", canRequest: true, canOpenSettings: true },
        { id: "accessibility", state: "granted", canRequest: true, canOpenSettings: true },
        { id: "screen_recording", state: "granted", canRequest: true, canOpenSettings: true },
      ],
    };
    bridge.permissions.request.mockResolvedValueOnce({
      snapshot,
      needsSettings: true,
      error: "timeout",
    });

    render(wrap(<DesktopPane />));
    fireEvent.click(await screen.findByRole("button", { name: "测试通知" }));
    expect(await screen.findByText(/系统通知未能弹出/)).toBeInTheDocument();
  });

  it("全部权限已就绪时自动跳过首次引导", async () => {
    snapshot = {
      platform: "darwin",
      onboardingCompleted: false,
      items: [
        { id: "notifications", state: "granted", canRequest: true, canOpenSettings: true },
        { id: "accessibility", state: "granted", canRequest: true, canOpenSettings: true },
        { id: "screen_recording", state: "granted", canRequest: true, canOpenSettings: true },
      ],
    };
    render(wrap(<DesktopPermissionHost enabled />));

    await waitFor(() => expect(bridge.permissions.completeOnboarding).toHaveBeenCalledTimes(1));
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("桌面设置页展示设备权限并在回到窗口时同步状态", async () => {
    render(wrap(<DesktopPane />));

    expect(await screen.findByText("设备权限")).toBeInTheDocument();
    expect(screen.getByText("0 / 3 已就绪")).toBeInTheDocument();

    act(() => {
      const updated: DesktopPermissionsSnapshot = {
        ...snapshot,
        items: snapshot.items.map((item) =>
          item.id === "accessibility" ? { ...item, state: "granted" } : item,
        ),
      };
      for (const listener of statusListeners) listener(updated);
    });
    expect(await screen.findByText("1 / 3 已就绪")).toBeInTheDocument();
  });

  it("Web 非安全 HTTP 环境在通知设置页给出明确提示", async () => {
    delete (window as Window & { podgentsDesktop?: typeof bridge }).podgentsDesktop;
    vi.stubGlobal("isSecureContext", false);
    render(wrap(<NotificationsPane />));

    expect(await screen.findByText("系统通知")).toBeInTheDocument();
    expect(screen.getByText("需 HTTPS")).toBeInTheDocument();
    expect(screen.getByText(/HTTP 访问/)).toBeInTheDocument();
  });

  it("支持在通知设置页开启前台弹窗选项", async () => {
    render(wrap(<NotificationsPane />));

    const toggle = await screen.findByRole("switch", { name: "窗口在前台时也弹出" });
    expect(toggle).toHaveAttribute("aria-checked", "false");
    fireEvent.click(toggle);
    expect(toggle).toHaveAttribute("aria-checked", "true");
  });
});
