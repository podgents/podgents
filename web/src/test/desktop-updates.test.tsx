import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";

import { DesktopPane } from "@/components/settings/DesktopPane";
import { DesktopUpdateHost } from "@/components/shell/DesktopUpdateHost";
import { ToastProvider } from "@/components/ui/toast";
import type { AppUpdateState, LocalRuntimeSettings, LocalRuntimeStatus } from "@/lib/desktop";
import { I18nProvider } from "@/lib/i18n";
import { SessionProvider } from "@/lib/session";
import { PreferencesProvider } from "@/providers/preferences";

const appListeners = new Set<(state: AppUpdateState) => void>();
const runtimeListeners = new Set<(state: LocalRuntimeStatus) => void>();
const settingsListeners = new Set<() => void>();

let appState: AppUpdateState;
let runtimeState: LocalRuntimeStatus;
let runtimeSettings: LocalRuntimeSettings;

const bridge = {
  version: "0.1.2",
  platform: "darwin",
  checkForUpdates: vi.fn(async () => undefined),
  updates: {
    state: vi.fn(async () => appState),
    check: vi.fn(async () => appState),
    download: vi.fn(async () => appState),
    install: vi.fn(async () => undefined),
    apply: vi.fn(async () => appState),
    cancel: vi.fn(async () => appState),
    getAutoUpdate: vi.fn(async () => true),
    setAutoUpdate: vi.fn(async (value: boolean) => value),
    onState: (listener: (state: AppUpdateState) => void) => {
      appListeners.add(listener);
      return () => appListeners.delete(listener);
    },
  },
  localRuntime: {
    status: vi.fn(async () => runtimeState),
    enable: vi.fn(async () => runtimeState),
    disable: vi.fn(async () => ({ ...runtimeState, state: "idle" as const })),
    onStatus: (listener: (state: LocalRuntimeStatus) => void) => {
      runtimeListeners.add(listener);
      return () => runtimeListeners.delete(listener);
    },
    settings: vi.fn(async () => runtimeSettings),
    saveSettings: vi.fn(async (input: LocalRuntimeSettings) => ({ ...runtimeSettings, ...input })),
  },
  onOpenSettings: (listener: () => void) => {
    settingsListeners.add(listener);
    return () => settingsListeners.delete(listener);
  },
};

function emitApp(next: Partial<AppUpdateState>) {
  appState = { ...appState, ...next };
  act(() => {
    for (const listener of appListeners) listener(appState);
  });
}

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
  appState = { phase: "idle", currentVersion: "0.1.2", requestId: 0, manual: false };
  runtimeState = { state: "idle", piVersion: "1.5.2" };
  runtimeSettings = { capacity: 1, runTimeoutMinutes: 0, idleTimeoutMinutes: 120 };
  appListeners.clear();
  runtimeListeners.clear();
  settingsListeners.clear();
  (window as Window & { podgentsDesktop?: typeof bridge }).podgentsDesktop = bridge;
  window.location.hash = "";
  for (const method of [
    bridge.updates.state,
    bridge.updates.check,
    bridge.updates.download,
    bridge.updates.install,
    bridge.updates.apply,
    bridge.updates.cancel,
    bridge.updates.getAutoUpdate,
    bridge.updates.setAutoUpdate,
    bridge.localRuntime.status,
    bridge.localRuntime.enable,
    bridge.localRuntime.disable,
    bridge.localRuntime.settings,
    bridge.localRuntime.saveSettings,
  ]) {
    method.mockClear();
  }
});

afterEach(() => {
  delete (window as Window & { podgentsDesktop?: typeof bridge }).podgentsDesktop;
});

describe("桌面端设置", () => {
  it("检查应用更新并只读展示随包内置 Pi 版本，不开放 Pi 自主或自动升级", async () => {
    render(wrap(<DesktopPane />));

    await waitFor(() => expect(screen.getByText("v1.5.2")).toBeInTheDocument());
    expect(screen.getByText("v0.1.2")).toBeInTheDocument();
    expect(screen.getByText("内置 Pi")).toBeInTheDocument();
    // Only the app auto-update switch exists; Pi has no update button or auto-update toggle.
    expect(screen.getAllByRole("switch")).toHaveLength(1);
    expect(screen.getAllByRole("button", { name: "检查更新" })).toHaveLength(1);

    fireEvent.click(screen.getByRole("button", { name: "检查更新" }));
    expect(bridge.updates.check).toHaveBeenCalledTimes(1);

    fireEvent.click(screen.getByRole("switch", { name: "自动更新" }));
    await waitFor(() => expect(bridge.updates.setAutoUpdate).toHaveBeenCalledWith(false));
  });

  it("支持切换关闭窗口时隐藏到后台，默认开启", async () => {
    const getCloseToBackground = vi.fn(async () => true);
    const setCloseToBackground = vi.fn(async (value: boolean) => value);
    (window as Window & { podgentsDesktop?: typeof bridge & { window?: unknown } }).podgentsDesktop = {
      ...bridge,
      window: { getCloseToBackground, setCloseToBackground },
    };

    render(wrap(<DesktopPane />));

    const toggle = await screen.findByRole("switch", { name: "关闭时隐藏到后台" });
    await waitFor(() => expect(getCloseToBackground).toHaveBeenCalledTimes(1));
    expect(toggle).toHaveAttribute("aria-checked", "true");

    fireEvent.click(toggle);
    await waitFor(() => expect(setCloseToBackground).toHaveBeenCalledWith(false));
    expect(toggle).toHaveAttribute("aria-checked", "false");
  });

  it("按当前配置展示本地运行时并保存新的限值", async () => {
    runtimeState = { state: "enrolled", piVersion: "1.5.2" };
    runtimeSettings = { capacity: 2, runTimeoutMinutes: 60, idleTimeoutMinutes: 120 };
    render(wrap(<DesktopPane />));

    expect(await screen.findByText("已连接")).toBeInTheDocument();
    expect(await screen.findByRole("combobox", { name: "并发执行" })).toHaveTextContent("2 个任务");
    expect(screen.getByRole("combobox", { name: "单次运行上限" })).toHaveTextContent("1 小时");
    expect(screen.getByRole("button", { name: "保存" })).toBeDisabled();

    fireEvent.click(screen.getByRole("combobox", { name: "并发执行" }));
    fireEvent.click(await screen.findByText("4 个任务"));
    fireEvent.click(screen.getByRole("combobox", { name: "无输出停止" }));
    expect(await screen.findByRole("option", { name: "关闭" })).toBeInTheDocument();
    fireEvent.click(screen.getByRole("option", { name: "30 分钟" }));
    fireEvent.click(screen.getByRole("button", { name: "保存" }));

    await waitFor(() =>
      expect(bridge.localRuntime.saveSettings).toHaveBeenCalledWith({
        capacity: 4,
        runTimeoutMinutes: 60,
        idleTimeoutMinutes: 30,
      }),
    );
  });

  it("说明本地运行时被另一个 daemon 占用", async () => {
    runtimeState = {
      state: "enrolled",
      piVersion: "1.5.2",
      error: { reason: "already_running", holder: { pid: 42234, version: "0.1.57" } },
    };
    render(wrap(<DesktopPane />));

    expect(
      await screen.findByText("本地运行时未连接，已被 pid 42234（v0.1.57）的另一个 daemon 占用"),
    ).toBeInTheDocument();
  });

  it("未签名 macOS 隐藏自动更新开关但仍可直接检查更新", async () => {
    appState = {
      phase: "unsupported",
      unsupportedReason: "unsigned_mac",
      currentVersion: "0.1.2-0",
      requestId: 0,
      manual: false,
    };
    render(wrap(<DesktopPane />));

    expect(await screen.findByRole("button", { name: "检查更新" })).toBeInTheDocument();
    expect(screen.queryByRole("switch", { name: "自动更新" })).toBeNull();
  });

  it("未签名 macOS 检查完成后仍不展示自动更新开关", async () => {
    appState = {
      phase: "available",
      install: "script",
      canApply: true,
      unsupportedReason: "unsigned_mac",
      currentVersion: "0.1.2-0",
      version: "0.1.3-0",
      requestId: 1,
      manual: true,
    };
    render(wrap(<DesktopPane />));

    expect(await screen.findByRole("button", { name: "检查更新" })).toBeInTheDocument();
    expect(screen.queryByRole("switch", { name: "自动更新" })).toBeNull();
    expect(screen.getByText(/未签名 macOS 构建/)).toBeInTheDocument();
  });
});

describe("桌面端更新弹窗", () => {
  it("展示版本与更新介绍，下载后显示进度并提示重启", async () => {
    render(wrap(<DesktopUpdateHost />));
    await waitFor(() => expect(appListeners.size).toBe(1));

    emitApp({
      phase: "available",
      version: "0.2.0",
      releaseNotes: "- Faster startup\n- New settings",
      requestId: 1,
      manual: true,
    });
    expect(await screen.findByText("发现新版本")).toBeInTheDocument();
    expect(screen.getByText(/Faster startup/)).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "下载更新" }));
    expect(bridge.updates.download).toHaveBeenCalledTimes(1);

    emitApp({ phase: "downloading", percent: 42 });
    await waitFor(() =>
      expect(screen.getByRole("progressbar").getAttribute("aria-valuenow")).toBe("42"),
    );

    emitApp({ phase: "downloaded", percent: 100 });
    expect(await screen.findByText("更新已准备好")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "重启并安装" }));
    expect(bridge.updates.install).toHaveBeenCalledTimes(1);
  });

  it("下载中再次检查更新时显示当前进度", async () => {
    appState = { phase: "downloading", currentVersion: "0.1.2", version: "0.2.0", percent: 30, requestId: 0, manual: false };
    render(wrap(<DesktopUpdateHost />));
    await waitFor(() => expect(appListeners.size).toBe(1));
    expect(screen.queryByRole("progressbar")).toBeNull();

    emitApp({ manual: true, requestId: 1, percent: 44 });
    await waitFor(() =>
      expect(screen.getByRole("progressbar").getAttribute("aria-valuenow")).toBe("44"),
    );
  });

  it("后台下载后不会因为进度事件重新打开弹窗，新检查请求才会", async () => {
    appState = { phase: "idle", currentVersion: "0.1.2", requestId: 0, manual: false };
    render(wrap(<DesktopUpdateHost />));
    await waitFor(() => expect(appListeners.size).toBe(1));

    emitApp({ phase: "available", version: "0.2.0", requestId: 1, manual: true });
    fireEvent.click(await screen.findByRole("button", { name: "稍后" }));
    expect(screen.queryByRole("dialog")).toBeNull();

    emitApp({ phase: "downloading", percent: 20, requestId: 1, manual: true });
    expect(screen.queryByRole("dialog")).toBeNull();

    emitApp({ phase: "downloading", percent: 35, requestId: 2, manual: true });
    expect(await screen.findByRole("dialog")).toBeInTheDocument();
    expect(screen.getByRole("progressbar").getAttribute("aria-valuenow")).toBe("35");
  });

  it("菜单栏设置跳转到平台设置页", async () => {
    render(wrap(<DesktopUpdateHost />));
    await waitFor(() => expect(settingsListeners.size).toBe(1));
    act(() => {
      for (const listener of settingsListeners) listener();
    });
    await waitFor(() => expect(window.location.hash).toBe("#/settings/desktop"));
  });

  it("未签名 macOS 无内建更新器时给出安装脚本命令", async () => {
    render(wrap(<DesktopUpdateHost />));
    await waitFor(() => expect(appListeners.size).toBe(1));

    emitApp({
      phase: "available",
      install: "script",
      scriptKind: "install",
      canApply: false,
      version: "0.1.3-0",
      requestId: 1,
      manual: true,
    });
    expect(await screen.findByText("发现新版本")).toBeInTheDocument();
    expect(
      screen.getByText(
        /https:\/\/dl\.podgents\.com\/desktop\/install-desktop\.sh.*--feed https:\/\/dl\.podgents\.com\/desktop.*--version 0\.1\.3-0/,
      ),
    ).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "复制命令" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "下载更新" })).toBeNull();
  });

  it("未签名 macOS 发行包支持一键后台下载并替换安装", async () => {
    render(wrap(<DesktopUpdateHost />));
    await waitFor(() => expect(appListeners.size).toBe(1));

    emitApp({
      phase: "available",
      install: "script",
      scriptKind: "install",
      canApply: true,
      version: "0.1.3-0",
      requestId: 1,
      manual: true,
    });
    expect(await screen.findByText("发现新版本")).toBeInTheDocument();
    expect(screen.getByText(/发布源下载并校验安装包/)).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "立即更新" }));
    expect(bridge.updates.apply).toHaveBeenCalledTimes(1);

    emitApp({ phase: "applying", step: "download" });
    expect(await screen.findByText("正在安装更新")).toBeInTheDocument();
    expect(screen.getByText("正在下载并校验安装包")).toBeInTheDocument();
  });

  it("未签名 macOS 仓库在本机时一键后台重建", async () => {
    render(wrap(<DesktopUpdateHost />));
    await waitFor(() => expect(appListeners.size).toBe(1));

    emitApp({
      phase: "available",
      install: "script",
      scriptKind: "rebuild",
      canApply: true,
      version: "0.1.3-0",
      requestId: 1,
      manual: true,
    });
    expect(await screen.findByText("发现新版本")).toBeInTheDocument();
    expect(screen.queryByText(/scripts\/update-desktop\.sh/)).toBeNull();

    fireEvent.click(screen.getByRole("button", { name: "立即更新" }));
    expect(bridge.updates.apply).toHaveBeenCalledTimes(1);
  });

  it("后台重建时展示当前阶段并可取消", async () => {
    render(wrap(<DesktopUpdateHost />));
    await waitFor(() => expect(appListeners.size).toBe(1));

    emitApp({ phase: "available", install: "script", canApply: true, version: "0.1.3-0", requestId: 1, manual: true });
    await screen.findByText("发现新版本");

    emitApp({ phase: "applying", step: "build" });
    expect(await screen.findByText("正在重新打包")).toBeInTheDocument();
    expect(screen.getByText("重新打包应用")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "取消" }));
    expect(bridge.updates.cancel).toHaveBeenCalledTimes(1);
  });

  it("安装阶段不提供取消，避免替换半个应用", async () => {
    render(wrap(<DesktopUpdateHost />));
    await waitFor(() => expect(appListeners.size).toBe(1));

    emitApp({ phase: "available", install: "script", canApply: true, version: "0.1.3-0", requestId: 1, manual: true });
    await screen.findByText("发现新版本");

    emitApp({ phase: "applying", step: "install" });
    expect(await screen.findByText("安装并重启")).toBeInTheDocument();
    expect(screen.getByText(/这一步不能取消/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "取消" })).toBeNull();
  });

  it("检查失败时打开面板并显示原因，而不是只弹一句失败", async () => {
    render(wrap(<DesktopUpdateHost />));
    await waitFor(() => expect(appListeners.size).toBe(1));

    emitApp({
      phase: "error",
      install: "script",
      canApply: true,
      currentVersion: "0.1.2-1",
      message: "the instance does not publish a desktop version",
      requestId: 1,
      manual: true,
    });

    expect(await screen.findByRole("dialog")).toBeInTheDocument();
    expect(screen.getByText("失败原因")).toBeInTheDocument();
    expect(screen.getByText(/does not publish a desktop version/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "重试" })).toBeInTheDocument();
  });

  it("后台重建失败时保留构建日志并可重试", async () => {
    render(wrap(<DesktopUpdateHost />));
    await waitFor(() => expect(appListeners.size).toBe(1));

    emitApp({ phase: "available", install: "script", canApply: true, version: "0.1.3-0", requestId: 1, manual: true });
    await screen.findByText("发现新版本");

    emitApp({ phase: "error", log: "npm ci failed\nzip not found" });
    expect(await screen.findByText("构建日志")).toBeInTheDocument();
    expect(screen.getByText(/npm ci failed/)).toBeInTheDocument();
    expect(screen.getByRole("dialog")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "重试" }));
    expect(bridge.updates.apply).toHaveBeenCalledTimes(1);
  });

  it("未签名 macOS 已是最新版本时只提示最新", async () => {
    render(wrap(<DesktopUpdateHost />));
    await waitFor(() => expect(appListeners.size).toBe(1));

    emitApp({ phase: "not-available", install: "script", version: "0.1.2-0", requestId: 1, manual: true });
    expect(await screen.findByText("当前已是最新版本")).toBeInTheDocument();
    expect(screen.queryByRole("dialog")).toBeNull();
  });
});
