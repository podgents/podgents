import { act, fireEvent, render, renderHook, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { useTopicRunHistory } from "@/hooks/useTopicRunHistory";
import { TopicRunHistory } from "@/components/topics/TopicRunHistory";
import { buildDirectory } from "@/components/topics/directory";
import { listTopicRuns, type Run, type Topic } from "@/lib/conversation";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";

vi.mock("@/lib/conversation", async (original) => ({ ...await original<typeof import("@/lib/conversation")>(), listTopicRuns: vi.fn() }));
const list = vi.mocked(listTopicRuns);
const config = { baseUrl: "", workspaceId: "ws", token: "token" };
const run = (id: number, state: Run["state"] = "succeeded", topic = "topic"): Run => ({ id: `run-${String(id).padStart(3, "0")}`, topic_id: topic, agent_id: id % 2 ? "one" : "two", state, trigger: "mention", created_at: new Date(Date.UTC(2026, 10, 9, 8, 0, id)).toISOString(), updated_at: "2026-11-09T08:01:00Z", attempts: [], usage: {} } as unknown as Run);
const recent = Array.from({ length: 30 }, (_, i) => run(60 - i));
const wrap = (children: React.ReactNode) => <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN"><PreferencesProvider>{children}</PreferencesProvider></I18nProvider>;
beforeEach(() => list.mockReset());

describe("侧栏运行历史", () => {
  it("每次运行独立列出，保留所有 Agent 与终态，点击进入指定运行", () => {
    const topic = { participants: [{ kind: "agent", id: "one", name: "开发" }, { kind: "agent", id: "two", name: "测试" }] } as unknown as Topic;
    const runs = [run(8, "running"), run(7, "failed"), run(6, "cancelled"), run(5), { ...run(4), result_outcome: "no_reply" as const }, run(3, "queued"), run(2, "waiting")];
    const open = vi.fn();
    const { container } = render(wrap(<TopicRunHistory history={{ runs, hasMore: false, loading: false, failed: false, loadMore: vi.fn() }} directory={buildDirectory(topic, [], [])} onOpenRun={open} />));
    const rows = container.querySelectorAll("[data-history-run]");
    expect(rows).toHaveLength(7);
    const list = rows[0]?.parentElement;
    expect(list).not.toHaveClass("overflow-y-auto", "max-h-72", "-mx-1");
    for (const row of rows) {
      expect(row).not.toHaveTextContent(/成功|失败|已停止|判断后不发言|执行中|等待中/);
      expect(row).toHaveClass("h-8", "px-1.5");
      expect(row).toHaveAttribute("title", row.getAttribute("aria-label"));
    }
    expect(container.querySelector('[data-state="succeeded"]')).toHaveClass("lucide-check");
    expect(container.querySelector('[data-state="no_reply"]')).toHaveClass("lucide-message-square-off");
    expect(container.querySelector('[data-state="failed"]')).toHaveClass("lucide-triangle-alert");
    expect(container.querySelector('[data-state="cancelled"]')).toHaveClass("lucide-circle-stop");
    expect(container.querySelector('[data-state="running"] .mosaic-spin')).toBeInTheDocument();
    expect(container.querySelector('[data-state="queued"]')).toHaveClass("lucide-clock");
    expect(container.querySelector('[data-state="waiting"]')).toHaveClass("lucide-clock");
    expect(screen.getByRole("button", { name: /判断后不发言/ })).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: /开发 的运行.*成功/ }));
    expect(open).toHaveBeenCalledWith("run-005");
  });

  it("显示最终回复摘要，限制单行宽度且不渲染为 HTML；没有回复不伪造文案", () => {
    const topic = { participants: [{ kind: "agent", id: "one", name: "开发" }] } as unknown as Topic;
    const preview = "消息排版已核对。<img src=x onerror=alert(1)> 这是一段较长的最终回复。";
    const runs = [{ ...run(5), result_preview: preview }, run(3)];
    const { container } = render(wrap(<TopicRunHistory history={{ runs, hasMore: false, loading: false, failed: false, loadMore: vi.fn() }} directory={buildDirectory(topic, [], [])} onOpenRun={vi.fn()} />));
    const summary = container.querySelector('[data-slot="run-result-preview"]');
    expect(summary).toHaveTextContent(preview);
    expect(summary).toHaveClass("truncate", "max-w-48", "min-w-0");
    expect(container.querySelector('[data-history-run="run-005"]')).toHaveAccessibleName(new RegExp("消息排版已核对"));
    expect(container.querySelector('[data-history-run="run-005"]')).toHaveAttribute("title", expect.stringContaining(preview));
    expect(container.querySelector('[data-history-run="run-003"] [data-slot="run-result-preview"]')).toBeNull();
    expect(summary?.querySelector("img")).toBeNull();
  });

  it("更早分页去重，最新快照更新状态但不丢掉已加载历史和游标", async () => {
    list.mockResolvedValueOnce(Array.from({ length: 30 }, (_, i) => run(31 - i))).mockResolvedValueOnce([run(1)]);
    const { result, rerender } = renderHook(({ latest }) => useTopicRunHistory(config, "topic", latest), { initialProps: { latest: recent } });
    await act(async () => result.current.loadMore());
    expect(result.current.runs).toHaveLength(59);
    expect(list).toHaveBeenCalledWith(config, "topic", 30, expect.any(AbortSignal), "run-031");
    rerender({ latest: [run(61, "running"), ...recent.slice(0, 29)] });
    expect(result.current.runs).toHaveLength(60);
    expect(result.current.runs[0]?.id).toBe("run-061");
    await act(async () => result.current.loadMore());
    expect(list).toHaveBeenLastCalledWith(config, "topic", 30, expect.any(AbortSignal), "run-002");
    expect(result.current.runs).toHaveLength(61);
    expect(result.current.hasMore).toBe(false);
  });

  it("断线新增超过一页时从新窗口补缺口，不跳到缓存历史之后", async () => {
    list.mockResolvedValueOnce([run(30)]).mockResolvedValueOnce(Array.from({ length: 30 }, (_, i) => run(70 - i)));
    const { result, rerender } = renderHook(({ latest }) => useTopicRunHistory(config, "topic", latest), { initialProps: { latest: recent } });
    await act(async () => result.current.loadMore());
    expect(result.current.hasMore).toBe(false);
    rerender({ latest: Array.from({ length: 30 }, (_, i) => run(100 - i)) });
    expect(result.current.hasMore).toBe(true);
    await act(async () => result.current.loadMore());
    expect(list).toHaveBeenLastCalledWith(config, "topic", 30, expect.any(AbortSignal), "run-071");
    expect(result.current.runs.find(r => r.id === "run-070")).toBeDefined();
  });

  it("微秒时间与省略小数秒保持服务端倒序，不把较早记录排到前面", () => {
    const latest = [
      { ...run(3), created_at: "2026-11-09T08:00:00.123456Z" },
      { ...run(2), created_at: "2026-11-09T08:00:00.12Z" },
      { ...run(1), created_at: "2026-11-09T08:00:00Z" },
    ];
    const { result } = renderHook(() => useTopicRunHistory(config, "topic", latest));
    expect(result.current.runs.map(r => r.id)).toEqual(["run-003", "run-002", "run-001"]);
    expect(result.current.hasMore).toBe(false);
  });

  it("分页失败保留记录可重试，切换话题中断请求并忽略迟到结果", async () => {
    list.mockRejectedValueOnce(new Error("offline"));
    const { result, rerender } = renderHook(({ topic, latest }) => useTopicRunHistory(config, topic, latest), { initialProps: { topic: "topic", latest: recent } });
    await act(async () => result.current.loadMore());
    expect(result.current.failed).toBe(true);
    expect(result.current.runs).toHaveLength(30);
    let resolve!: (runs: Run[]) => void;
    list.mockImplementationOnce(() => new Promise((r) => { resolve = r; }));
    let pending!: Promise<void>;
    act(() => { pending = result.current.loadMore(); });
    await waitFor(() => expect(list).toHaveBeenCalledTimes(2));
    const signal = list.mock.calls[1]?.[3];
    rerender({ topic: "other", latest: [run(100, "failed", "other")] });
    expect(signal?.aborted).toBe(true);
    await act(async () => { resolve([run(1)]); await pending; });
    expect(result.current.runs.map(r => r.id)).toEqual(["run-100"]);
    expect(result.current.failed).toBe(false);
  });
});
