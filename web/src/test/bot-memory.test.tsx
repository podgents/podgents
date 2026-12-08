import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";

import { BotMemoryTab } from "@/components/bot/BotMemoryTab";
import { ToastProvider } from "@/components/ui/toast";
import type { ClientConfig } from "@/lib/api";
import type { BotMemory, BotMemoryEntry } from "@/lib/bot";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";

const CONFIG: ClientConfig = {
  baseUrl: "http://api.test",
  token: "tok-1",
  workspaceId: "ws-1",
};

const CORE_MEMORY: BotMemory = {
  workspace_id: "ws-1",
  agent_id: "bot-1",
  content: "# Core\n- Always verify canary error rate before expanding traffic.",
  size_bytes: 67,
  max_bytes: 32768,
  remaining_bytes: 32701,
  version: 2,
  updated_at: "2026-12-08T02:00:00Z",
};

const SAMPLE_ENTRIES: BotMemoryEntry[] = [
  {
    id: "m-1",
    workspace_id: "ws-1",
    agent_id: "bot-1",
    kind: "semantic",
    summary: "生产发布窗口在周四晚 20:00",
    content: "周五避免生产变更，除非紧急热修。",
    tags: ["release", "ops"],
    importance: 5,
    pinned: true,
    status: "active",
    recall_count: 6,
    retention: 1.0,
    source_kind: "user",
    has_embedding: true,
    version: 1,
    created_at: "2026-12-01T00:00:00Z",
    updated_at: "2026-12-07T00:00:00Z",
  },
  {
    id: "m-2",
    workspace_id: "ws-1",
    agent_id: "bot-1",
    kind: "procedural",
    summary: "Redis 延迟排查顺序",
    content: "先查 slowlog 和大 key，再检查连接池饱和度。",
    tags: ["redis"],
    importance: 4,
    pinned: false,
    status: "active",
    recall_count: 2,
    retention: 0.78,
    source_kind: "agent",
    has_embedding: false,
    version: 1,
    created_at: "2026-12-03T00:00:00Z",
    updated_at: "2026-12-06T00:00:00Z",
  },
  {
    id: "m-old",
    workspace_id: "ws-1",
    agent_id: "bot-1",
    kind: "semantic",
    summary: "旧版发布窗口在周三",
    content: "已被周四窗口取代。",
    tags: ["release"],
    importance: 3,
    pinned: false,
    status: "superseded",
    superseded_by: "m-1",
    recall_count: 0,
    retention: 0.25,
    source_kind: "user",
    has_embedding: false,
    version: 2,
    created_at: "2026-11-01T00:00:00Z",
    updated_at: "2026-12-01T00:00:00Z",
    archived_at: "2026-12-01T00:00:00Z",
  },
];

function wrap(node: ReactNode) {
  return render(
    <PreferencesProvider>
      <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
        <ToastProvider>{node}</ToastProvider>
      </I18nProvider>
    </PreferencesProvider>,
  );
}

beforeEach(() => {
  vi.restoreAllMocks();
});

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("BotMemoryTab long-term memory entries", () => {
  it("filters by kind/history, creates an entry, pins, consolidates, and runs non-reinforcing recall search", async () => {
    const fetchSpy = vi.fn(async (url: RequestInfo | URL, init?: RequestInit) => {
      const target = String(url);
      if (target.endsWith("/bot/memory/entries") && init?.method === "POST") {
        return new Response(
          JSON.stringify({
            ...SAMPLE_ENTRIES[0],
            id: "m-new",
            summary: "新记忆条目",
            content: "详细记录",
          }),
          { status: 201 },
        );
      }
      if (target.endsWith("/bot/memory/entries/m-2") && init?.method === "PATCH") {
        return new Response(JSON.stringify({ ...SAMPLE_ENTRIES[1], pinned: true, version: 2 }), { status: 200 });
      }
      if (target.endsWith("/bot/memory/consolidate") && init?.method === "POST") {
        return new Response(
          JSON.stringify({ archived_count: 1, superseded_count: 0, distilled_count: 0 }),
          { status: 200 },
        );
      }
      if (target.endsWith("/bot/memory/recall") && init?.method === "POST") {
        return new Response(
          JSON.stringify({
            query: "发布窗口",
            mode: "hybrid",
            candidate_count: 2,
            items: [
              {
                entry: SAMPLE_ENTRIES[0],
                score: 0.91,
                relevance: 0.93,
                retention: 1.0,
                salience: 1.0,
              },
            ],
          }),
          { status: 200 },
        );
      }
      return new Response(JSON.stringify({}), { status: 200 });
    });
    vi.stubGlobal("fetch", fetchSpy);

    const onReloadEntries = vi.fn();
    wrap(
      <BotMemoryTab
        config={CONFIG}
        agentId="bot-1"
        memory={CORE_MEMORY}
        loading={false}
        failure={null}
        entries={SAMPLE_ENTRIES}
        onReload={vi.fn()}
        onReloadEntries={onReloadEntries}
        onUpdated={vi.fn()}
      />,
    );

    // Active entries visible; superseded hidden until toggling History.
    expect(screen.getByText("生产发布窗口在周四晚 20:00")).toBeInTheDocument();
    expect(screen.getByText("Redis 延迟排查顺序")).toBeInTheDocument();
    expect(screen.queryByText("旧版发布窗口在周三")).toBeNull();

    // Kind filter pill.
    fireEvent.click(screen.getByRole("button", { name: "经验" }));
    expect(screen.getByText("Redis 延迟排查顺序")).toBeInTheDocument();
    expect(screen.queryByText("生产发布窗口在周四晚 20:00")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "全部" }));

    // History toggle reveals superseded entry.
    fireEvent.click(screen.getByRole("button", { name: /历史/ }));
    expect(screen.getByText("旧版发布窗口在周三")).toBeInTheDocument();
    expect(screen.getByText("已替代")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: /历史/ }));

    // Pin an entry.
    const pinButtons = screen.getAllByRole("button", { name: "置顶" });
    fireEvent.click(pinButtons[0]!);
    await waitFor(() =>
      expect(fetchSpy).toHaveBeenCalledWith(
        "http://api.test/api/v1/workspaces/ws-1/agents/bot-1/bot/memory/entries/m-2",
        expect.objectContaining({ method: "PATCH" }),
      ),
    );

    // Consolidate.
    fireEvent.click(screen.getByRole("button", { name: "整理记忆" }));
    await waitFor(() =>
      expect(fetchSpy).toHaveBeenCalledWith(
        "http://api.test/api/v1/workspaces/ws-1/agents/bot-1/bot/memory/consolidate",
        expect.objectContaining({ method: "POST" }),
      ),
    );

    // Inline create form.
    fireEvent.click(screen.getByRole("button", { name: "记一条" }));
    fireEvent.change(screen.getByPlaceholderText("一句话摘要…"), { target: { value: "新记忆条目" } });
    fireEvent.change(screen.getByPlaceholderText("具体内容、背景或结论…"), { target: { value: "详细记录" } });
    fireEvent.change(screen.getByPlaceholderText("标签（逗号或空格分隔）"), { target: { value: "ops, canary" } });
    fireEvent.click(screen.getByRole("button", { name: "保存" }));

    await waitFor(() =>
      expect(fetchSpy).toHaveBeenCalledWith(
        "http://api.test/api/v1/workspaces/ws-1/agents/bot-1/bot/memory/entries",
        expect.objectContaining({ method: "POST" }),
      ),
    );

    // Live recall search sends reinforce=false and renders score & mode.
    fireEvent.change(screen.getByPlaceholderText("回忆或检索记忆…"), { target: { value: "发布窗口" } });
    await waitFor(() => expect(screen.getByText("匹配 91%")).toBeInTheDocument());
    expect(screen.getByText("混合")).toBeInTheDocument();
    const recallCallsBefore = fetchSpy.mock.calls.filter(([u]) => String(u).endsWith("/bot/memory/recall"));
    expect(recallCallsBefore.length).toBe(1);
    expect(JSON.parse(String(recallCallsBefore[0]?.[1]?.body))).toMatchObject({
      query: "发布窗口",
      reinforce: false,
    });

    // Mutating a recalled card while search is active automatically refreshes the recall results.
    fireEvent.click(screen.getByRole("button", { name: "取消置顶" }));
    await waitFor(() => {
      const recallCallsAfter = fetchSpy.mock.calls.filter(([u]) => String(u).endsWith("/bot/memory/recall"));
      expect(recallCallsAfter.length).toBe(2);
    });
  });

  it("displays 32 KB default capacity and accepts core memory larger than 8 KB", () => {
    const content12k = "中".repeat(4000); // 12000 UTF-8 bytes
    wrap(
      <BotMemoryTab
        config={CONFIG}
        agentId="bot-1"
        memory={null}
        loading={false}
        failure={null}
        entries={[]}
        onReload={vi.fn()}
        onUpdated={vi.fn()}
      />,
    );

    expect(screen.getByText("0 B / 32 KB")).toBeInTheDocument();
    expect(screen.getByRole("progressbar")).toHaveAttribute("aria-valuemax", "32768");

    fireEvent.click(screen.getByRole("button", { name: "编辑" }));
    fireEvent.change(screen.getByLabelText("MEMORY.md"), { target: { value: content12k } });
    expect(screen.getByText("12 KB / 32 KB")).toBeInTheDocument();
    expect(screen.queryByText(/超出/)).toBeNull();
    expect(screen.getByRole("button", { name: "保存" })).not.toBeDisabled();
  });
});
