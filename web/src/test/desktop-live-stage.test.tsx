import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";

import { DesktopPane } from "@/components/settings/DesktopPane";
import { ToastProvider } from "@/components/ui/toast";
import type { DesktopLiveStageStatus } from "@/lib/desktop";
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
    setDesktopCursorOverlay: vi.fn(async (desktopCursorOverlay: boolean) => {
      stageStatus = { ...stageStatus, desktopCursorOverlay };
      return stageStatus;
    }),
    setForegroundApprovalRequired: vi.fn(async (foregroundApprovalRequired: boolean) => {
      stageStatus = { ...stageStatus, foregroundApprovalRequired };
      return stageStatus;
    }),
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
    sessionCount: 0,
    desktopCursorOverlay: false,
    supportsDesktopCursorOverlay: true,
    foregroundApprovalRequired: true,
  };
  (window as Window & { podgentsDesktop?: typeof bridge }).podgentsDesktop = bridge;
  for (const fn of [
    bridge.liveStage.status,
    bridge.liveStage.setEnabled,
    bridge.liveStage.setDesktopCursorOverlay,
    bridge.liveStage.setForegroundApprovalRequired,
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

describe("桌面端运行视窗设置", () => {
  it("展示运行视窗开关、打开操作与主桌面光标开关", async () => {
    render(wrap(<DesktopPane />));

    expect(await screen.findByText("运行视窗")).toBeInTheDocument();
    const openBtn = screen.getByRole("button", { name: "打开小窗" });
    fireEvent.click(openBtn);
    await waitFor(() => expect(bridge.liveStage.open).toHaveBeenCalledWith("mini"));
    expect(await screen.findByRole("button", { name: "隐藏小窗" })).toBeInTheDocument();

    const autoSwitch = screen.getByRole("switch", { name: "自动弹出小窗" });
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
});
