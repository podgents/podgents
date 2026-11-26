import { describe, expect, it, vi, beforeEach } from "vitest";
import { act, render, renderHook, screen, waitFor } from "@testing-library/react";

import { ConnectionsPane } from "@/components/settings/ConnectionsPane";
import { ElevationCard } from "@/components/topics/ElevationCard";
import { ToastProvider } from "@/components/ui/toast";
import { useConversation } from "@/hooks/useConversation";
import { usePagedList } from "@/hooks/usePagedList";
import { I18nProvider } from "@/lib/i18n";
import { isLoopbackRedirect, isPKCEChallenge, pairingCallbackUrl } from "@/lib/automation";
import type { Message, Operation, Topic } from "@/lib/conversation";
import { PreferencesProvider } from "@/providers/preferences";

/**
 * Page delivery assertions for pairing input validation and unified pagination fallback.
 * The network layer is fully injected, so assertions target page and interaction semantics, not server behavior.
 */

const mockSession = vi.hoisted(() => ({
  can: vi.fn(() => true),
  status: "authenticated" as const,
  config: { baseUrl: "", workspaceId: "w1", token: "t" },
  user: { id: "u1", email: "u1@example.dev", display_name: "U1", locale: "zh-CN", timezone: "UTC" },
  workspaces: [{ id: "w1", name: "空间", role: "admin" }],
  workspace: { id: "w1", name: "空间", role: "admin" },
  token: "t",
  role: "admin",
}));

vi.mock("@/lib/session", () => ({
  useSession: () => mockSession,
  useOptionalSession: () => mockSession,
}));

const conversationMocks = vi.hoisted(() => ({
  listMessages: vi.fn(),
  getTopic: vi.fn(),
  listTopicWorkItems: vi.fn(),
  listTopicRuns: vi.fn(),
  listOperations: vi.fn(),
}));

vi.mock("@/lib/conversation", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/conversation")>();
  return { ...actual, ...conversationMocks };
});

const listConnectionsMock = vi.hoisted(() => vi.fn());
vi.mock("@/lib/api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/api")>();
  return { ...actual, listConnections: listConnectionsMock };
});

function message(sequence: number): Message {
  return {
    id: `m-${sequence}`,
    topic_id: "t1",
    state: "delivered",
    sequence,
    author_kind: "user",
    author_id: "u1",
    body_format: "markdown",
    body: `第 ${sequence} 条`,
    created_at: "2026-11-05T10:00:00Z",
  };
}

function topic(watermark: number): Topic {
  return {
    id: "t1",
    workspace_id: "w1",
    title: "长话题",
    visibility: "public",
    status: "in_progress",
    mode: "free",
    owner: { kind: "user", id: "u1" },
    participants: [],
    subtopics: [],
    watermark,
    pending_work: 0,
    created_by: "u1",
    created_at: "2026-11-05T10:00:00Z",
    updated_at: "2026-11-05T10:00:00Z",
    version: 1,
  };
}

function operation(overrides: Partial<Operation>): Operation {
  return {
    id: "op-1",
    run_id: "run-1",
    permission_point: "infra.cluster.create",
    state: "requested",
    expires_at: "2026-11-05T11:00:00Z",
    ...overrides,
  };
}

function wrap(node: React.ReactNode) {
  return (
    <PreferencesProvider>
      <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
        <ToastProvider>{node}</ToastProvider>
      </I18nProvider>
    </PreferencesProvider>
  );
}

describe("CLI 配对输入校验（AUTH-03）", () => {
  it("只接受本机 127.0.0.1/[::1] 的 /callback", () => {
    expect(isLoopbackRedirect("http://127.0.0.1:41234/callback")).toBe(true);
    expect(isLoopbackRedirect("http://[::1]:41234/callback")).toBe(true);
    expect(isLoopbackRedirect("https://127.0.0.1:41234/callback")).toBe(false);
    expect(isLoopbackRedirect("http://127.0.0.1:41234/steal")).toBe(false);
    expect(isLoopbackRedirect("http://127.0.0.1:41234/callback?next=evil")).toBe(false);
    expect(isLoopbackRedirect("http://evil.example.com:41234/callback")).toBe(false);
    expect(isLoopbackRedirect("http://127.0.0.1/callback")).toBe(false);
  });

  it("只接受 43 位 base64url challenge，并原样回传 state/code", () => {
    expect(isPKCEChallenge("a".repeat(43))).toBe(true);
    expect(isPKCEChallenge("a".repeat(42))).toBe(false);
    expect(isPKCEChallenge("a".repeat(43) + "=")).toBe(false);
    expect(isPKCEChallenge("a".repeat(43).replace(/a/, "+"))).toBe(false);
    const url = new URL(pairingCallbackUrl("http://127.0.0.1:4321/callback", "state-1", "code-1"));
    expect(url.searchParams.get("state")).toBe("state-1");
    expect(url.searchParams.get("code")).toBe("code-1");
  });
});

describe("PAGE-11 提权按钮资格", () => {
  const renderCard = (op: Operation) =>
    render(wrap(<ElevationCard operation={op} agentName="小助手" onDecide={vi.fn()} />));

  it("can_decide=false 时不显示决定按钮，并说明原因", () => {
    renderCard(operation({ can_decide: false, decision_blocked_reason: "role_insufficient" }));
    expect(screen.queryByText("同意本次")).toBeNull();
    expect(screen.getByText("需要更高角色才能批准")).toBeInTheDocument();
  });

  it("can_decide=true 时可处理", () => {
    renderCard(operation({ can_decide: true }));
    expect(screen.getByText("同意本次")).toBeInTheDocument();
    expect(screen.queryByText("需要更高角色才能批准")).toBeNull();
  });

  it("旧服务端未下发字段时保持可操作（不凭空禁用）", () => {
    renderCard(operation({}));
    expect(screen.getByText("同意本次")).toBeInTheDocument();
  });

  it("未知原因不外泄机器码", () => {
    renderCard(operation({ can_decide: false, decision_blocked_reason: "brand_new_reason" }));
    expect(screen.getByText("此刻不能处理这次申请")).toBeInTheDocument();
    expect(screen.queryByText("brand_new_reason")).toBeNull();
  });
});

describe("PAGE-07 消息窗口", () => {
  beforeEach(() => {
    conversationMocks.listMessages.mockReset();
    conversationMocks.getTopic.mockReset();
    conversationMocks.listTopicWorkItems.mockReset().mockResolvedValue([]);
    conversationMocks.listTopicRuns.mockReset().mockResolvedValue([]);
    conversationMocks.listOperations.mockReset().mockResolvedValue([]);
  });

  it("首屏取最新窗口，再向前加载更早并合并去重", async () => {
    conversationMocks.getTopic.mockResolvedValue(topic(250));
    conversationMocks.listMessages.mockImplementation(
      (_config: unknown, _topicId: string, options: { afterSequence?: number; limit?: number }) => {
        const after = options.afterSequence ?? 0;
        if (after === 150) {
          return Promise.resolve({ items: Array.from({ length: 100 }, (_, i) => message(151 + i)), has_more: false, after_sequence: after });
        }
        if (after === 50) {
          return Promise.resolve({ items: Array.from({ length: 100 }, (_, i) => message(51 + i)), has_more: false, after_sequence: after });
        }
        return Promise.resolve({ items: [], has_more: false, after_sequence: after });
      },
    );

    const { result } = renderHook(() =>
      useConversation(
        { baseUrl: "", workspaceId: "w1", token: "t" },
        "t1",
        { events: [], cursor: 0, status: "open", attempts: 0, resetReason: null },
      ),
    );

    await waitFor(() => expect(result.current.messages.length).toBe(100));
    expect(result.current.messages[0]?.sequence).toBe(151);
    expect(result.current.messages[99]?.sequence).toBe(250);
    expect(result.current.hasEarlier).toBe(true);

    await act(async () => {
      await result.current.actions.loadEarlier();
    });
    expect(result.current.messages.length).toBe(200);
    expect(result.current.messages[0]?.sequence).toBe(51);
    expect(result.current.hasEarlier).toBe(true);
  });

  it("断档超过一轮补读上限时自动继续补读，不漏最新", async () => {
    conversationMocks.getTopic.mockResolvedValueOnce(topic(250)).mockResolvedValue(topic(1350));
    conversationMocks.listMessages.mockImplementation(
      (_config: unknown, _topicId: string, options: { afterSequence?: number; limit?: number }) => {
        const after = options.afterSequence ?? 0;
        const limit = options.limit ?? 100;
        const items = Array.from(
          { length: Math.max(0, Math.min(after + limit, 1350) - after) },
          (_, index) => message(after + 1 + index),
        );
        return Promise.resolve({ items, has_more: after + limit < 1350, after_sequence: after });
      },
    );

    const { result } = renderHook(() =>
      useConversation(
        { baseUrl: "", workspaceId: "w1", token: "t" },
        "t1",
        { events: [], cursor: 0, status: "open", attempts: 0, resetReason: null },
      ),
    );
    await waitFor(() => expect(result.current.messages.length).toBe(100));

    // Gap of 1100 messages: one round backfills at most 1000, so the remainder must continue automatically instead of stopping silently at 1250.
    await act(async () => {
      await result.current.actions.sync("delta");
    });
    await waitFor(() => expect(result.current.messages.length).toBe(1200));
    expect(result.current.messages[0]?.sequence).toBe(151);
    expect(result.current.messages[1199]?.sequence).toBe(1350);
    expect(conversationMocks.getTopic.mock.calls.length).toBeGreaterThanOrEqual(3);
  });

  it("已到第 1 条时不再声称还有更早", async () => {
    conversationMocks.getTopic.mockResolvedValue(topic(5));
    conversationMocks.listMessages.mockResolvedValue({
      items: Array.from({ length: 5 }, (_, i) => message(i + 1)),
      has_more: false,
      after_sequence: 0,
    });

    const { result } = renderHook(() =>
      useConversation(
        { baseUrl: "", workspaceId: "w1", token: "t" },
        "t1",
        { events: [], cursor: 0, status: "open", attempts: 0, resetReason: null },
      ),
    );
    await waitFor(() => expect(result.current.messages.length).toBe(5));
    expect(result.current.hasEarlier).toBe(false);
  });
});

describe("统一分页（PAGE-07 契约）", () => {
  it("端点没有分页头时退回完整读取，不截断成 50 条", async () => {
    const load = vi.fn(async (window: { limit?: number; cursor?: string }) => {
      if (window.limit !== undefined) return { data: Array.from({ length: 50 }, (_, i) => i), page: { hasMore: false, nextCursor: null, declared: false } };
      return { data: Array.from({ length: 120 }, (_, i) => i), page: { hasMore: false, nextCursor: null, declared: false } };
    });

    const { result } = renderHook(() => usePagedList<number>("k", load));
    await waitFor(() => expect(result.current.loading).toBe(false));
    expect(result.current.items).toHaveLength(120);
    expect(result.current.hasMore).toBe(false);
    expect(load).toHaveBeenCalledTimes(2);
  });

  it("首屏带回服务端总数，供筛选标签使用", async () => {
    const load = vi.fn(async (window: { limit?: number; cursor?: string }) => {
      if (!window.cursor) return { data: [1, 2], page: { hasMore: true, nextCursor: "c1", declared: true, counts: { all: 7, mine: 3 } } };
      return { data: [3], page: { hasMore: false, nextCursor: null, declared: true, counts: { all: 7, mine: 3 } } };
    });

    const { result } = renderHook(() => usePagedList<number>("counts", load));
    await waitFor(() => expect(result.current.items).toHaveLength(2));
    expect(result.current.counts).toEqual({ all: 7, mine: 3 });

    await act(async () => {
      result.current.loadMore();
    });
    await waitFor(() => expect(result.current.items).toEqual([1, 2, 3]));
    expect(result.current.counts).toEqual({ all: 7, mine: 3 });
  });

  it("有分页头时按 cursor 加载更多", async () => {
    const load = vi.fn(async (window: { limit?: number; cursor?: string }) => {
      if (!window.cursor) return { data: [1, 2], page: { hasMore: true, nextCursor: "c1", declared: true } };
      return { data: [3], page: { hasMore: false, nextCursor: null, declared: true } };
    });

    const { result } = renderHook(() => usePagedList<number>("k2", load));
    await waitFor(() => expect(result.current.items).toHaveLength(2));
    expect(result.current.hasMore).toBe(true);
    await act(async () => {
      result.current.loadMore();
    });
    await waitFor(() => expect(result.current.items).toEqual([1, 2, 3]));
    expect(result.current.hasMore).toBe(false);
  });
});

describe("PAGE-04 成员只读连接", () => {
  beforeEach(() => {
    listConnectionsMock.mockReset();
    listConnectionsMock.mockResolvedValue([
      {
        id: "c1",
        kind: "git",
        name: "主仓库",
        endpoint: "https://git.example.com",
        secret_configured: true,
        secret_version: 2,
        created_at: "2026-11-01T00:00:00Z",
        updated_at: "2026-11-01T00:00:00Z",
        version: 2,
      },
    ]);
  });

  it("管理员看到新增入口", async () => {
    mockSession.can = vi.fn(() => true);
    render(wrap(<ConnectionsPane />));
    expect(await screen.findByText("主仓库")).toBeInTheDocument();
    expect(screen.getByText("新建连接")).toBeInTheDocument();
  });

  it("成员只读：无新增入口、秘密不回显", async () => {
    mockSession.can = vi.fn(() => false);
    render(wrap(<ConnectionsPane />));
    expect(await screen.findByText("主仓库")).toBeInTheDocument();
    expect(screen.queryByText("新建连接")).toBeNull();
    expect(screen.getByText("已配置")).toBeInTheDocument();
    mockSession.can = vi.fn(() => true);
  });
});

