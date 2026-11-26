import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";
import { ToastProvider } from "@/components/ui/toast";
import { RunDetailDialog } from "@/components/topics/RunDetailDialog";
import type { Run } from "@/lib/conversation";

const RUN_ID = "5f0c6f2e-9a1d-4c7b-8f10-2d3c4b5a6e7f";
const state = vi.hoisted(() => ({
  run: null as unknown as Run,
  reload: vi.fn(async () => undefined),
  cancelRun: vi.fn(async () => ({ run: null, settled: true })),
}));

vi.mock("@/hooks/useRunDetail", () => ({
  useTopicRun: () => ({ run: state.run, loading: false, failure: null, missing: false, reload: state.reload }),
}));
vi.mock("@/hooks/useCatalog", () => ({
  useAgents: () => ({ data: [{ id: "agent", name: "pi" }] }),
  useMachines: () => ({ data: [] }),
}));
vi.mock("@/lib/conversation", async (original) => ({
  ...await original<typeof import("@/lib/conversation")>(),
  cancelRun: state.cancelRun,
  listRunLogs: vi.fn(async () => ({ items: [], last_id: 0, has_more: false })),
  streamRunLogs: vi.fn(async () => undefined),
}));

const run = (patch: Partial<Run> = {}): Run => ({
  id: RUN_ID,
  topic_id: "topic",
  agent_id: "agent",
  state: "running",
  trigger: "mention",
  attempts: [],
  created_at: "2026-11-09T04:00:00Z",
  updated_at: "2026-11-09T04:00:03Z",
  usage: {},
  ...patch,
} as unknown as Run);

const CONFIG = { baseUrl: "", workspaceId: "ws", token: "test" };
const wrap = (node: React.ReactNode) => (
  <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
    <PreferencesProvider><ToastProvider>{node}</ToastProvider></PreferencesProvider>
  </I18nProvider>
);
const open = (onClose = vi.fn()) => render(wrap(<RunDetailDialog topicId="topic" runId={RUN_ID} config={CONFIG} onClose={onClose} />));

beforeEach(() => {
  state.run = run();
  state.reload.mockClear();
  state.cancelRun.mockReset();
  state.cancelRun.mockResolvedValue({ run: null, settled: true });
  Object.defineProperty(navigator, "clipboard", {
    value: { writeText: vi.fn(async () => undefined) },
    configurable: true,
  });
});

describe("运行详情", () => {
  it("运行信息里显示完整运行 ID，并可复制", async () => {
    open();
    const dialog = screen.getByRole("dialog", { name: "pi 的运行" });
    const details = within(dialog).getByRole("tab", { name: "运行信息" });
    fireEvent.mouseDown(details, { button: 0, ctrlKey: false });
    expect(within(dialog).getByText("运行 ID")).toBeInTheDocument();
    expect(within(dialog).getByText(RUN_ID)).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: "复制" }));
    await waitFor(() => expect(navigator.clipboard.writeText).toHaveBeenCalledWith(RUN_ID));
    expect(await within(dialog).findByRole("button", { name: "已复制" })).toBeInTheDocument();
  });

  it("执行中的运行可以停止，停止后刷新一次快照", async () => {
    open();
    const stop = screen.getByRole("button", { name: "停止这次执行" });
    fireEvent.click(stop);
    await waitFor(() => expect(state.cancelRun).toHaveBeenCalledWith(CONFIG, RUN_ID));
    await waitFor(() => expect(state.reload).toHaveBeenCalledTimes(1));
  });

  it("已请求取消的运行在状态里显示停止中，停止按钮仍可再次点击", () => {
    state.run = run({ cancel_requested_at: "2026-11-09T04:00:04Z" });
    open();
    expect(screen.getByText("正在停止…")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "停止这次执行" })).toBeEnabled();
  });

  it("结束的运行不显示停止按钮", () => {
    state.run = run({ state: "succeeded" });
    open();
    expect(screen.queryByRole("button", { name: "停止这次执行" })).toBeNull();
  });

  it("打开详情时焦点落在弹窗上，回车不会误触停止", async () => {
    open();
    const dialog = screen.getByRole("dialog", { name: "pi 的运行" });
    await waitFor(() => expect(dialog).toHaveFocus());
    fireEvent.keyDown(dialog, { key: "Enter" });
    expect(state.cancelRun).not.toHaveBeenCalled();
  });

  it("停止失败时提示，不静默吞掉", async () => {
    state.cancelRun.mockRejectedValue(new Error("network"));
    open();
    fireEvent.click(screen.getByRole("button", { name: "停止这次执行" }));
    expect(await screen.findByText("停止失败，请重试")).toBeInTheDocument();
    expect(state.reload).not.toHaveBeenCalled();
  });
});
