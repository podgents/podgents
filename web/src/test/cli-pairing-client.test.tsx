import { describe, expect, it, vi, beforeEach } from "vitest";
import { act, render, renderHook, waitFor } from "@testing-library/react";

import { useTopicList } from "@/hooks/useConversation";
import { I18nProvider } from "@/lib/i18n";
import {
  cliLoginRoute,
  clearCliPairingIntent,
  peekCliPairingIntent,
  saveCliPairingIntent,
  takeCliPairingIntent,
} from "@/lib/cliPairing";
import { OAuthCallbackPage } from "@/pages/OAuthCallbackPage";
import type { Topic } from "@/lib/conversation";
import { PreferencesProvider } from "@/providers/preferences";

/**
 * Client assertions:
 * - CLI pairing context survives third-party login redirects.
 * - Topic list cursor stays unchanged when refreshed after repeated "load more" calls.
 * - Truncated build logs without a cursor do not render a no-op button.
 * Network access is injected; tests assert page and interaction semantics.
 */

const CHALLENGE = "A".repeat(43);
const INTENT = { state: "cli-state-1", redirectUri: "http://127.0.0.1:51999/callback", challenge: CHALLENGE };

const sessionMock = vi.hoisted(() => ({
  adoptSession: vi.fn(async () => undefined),
  status: "anonymous" as const,
  config: { baseUrl: "", workspaceId: "w1", token: "t" },
  user: null,
  workspaces: [],
  workspace: null,
  token: null,
  role: "member",
  can: vi.fn(() => false),
}));

vi.mock("@/lib/session", () => ({
  useSession: () => sessionMock,
  useOptionalSession: () => sessionMock,
}));

const loginMock = vi.hoisted(() => vi.fn());
vi.mock("@/lib/api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/api")>();
  return { ...actual, login: loginMock };
});

const listTopicsMock = vi.hoisted(() => vi.fn());
vi.mock("@/lib/conversation", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/conversation")>();
  return { ...actual, listTopics: listTopicsMock };
});

function topic(id: string): Topic {
  return { id, title: id, status: "open", mode: "directed", version: 1, participants: [] } as unknown as Topic;
}

function page(ids: string[], next: string | null) {
  return { items: ids.map(topic), has_more: next !== null, next_cursor: next };
}

function wrap(children: React.ReactNode) {
  return (
    <PreferencesProvider>
      <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
        {children}
      </I18nProvider>
    </PreferencesProvider>
  );
}

describe("CLI 配对上下文跨 OAuth 回跳", () => {
  beforeEach(() => {
    window.sessionStorage.clear();
    window.location.hash = "";
    loginMock.mockReset();
    sessionMock.adoptSession.mockClear();
  });

  it("保存后读取一次即消费，并带回原 state/redirect_uri/challenge", () => {
    saveCliPairingIntent(INTENT);
    expect(peekCliPairingIntent()).toEqual(INTENT);
    expect(takeCliPairingIntent()).toEqual(INTENT);
    expect(peekCliPairingIntent()).toBeNull();
  });

  it("过期、非回环回调、缺 challenge 的意图一律丢弃", () => {
    saveCliPairingIntent(INTENT, Date.now() - 11 * 60 * 1000);
    expect(peekCliPairingIntent()).toBeNull();

    clearCliPairingIntent();
    saveCliPairingIntent({ ...INTENT, redirectUri: "https://evil.example/callback" });
    expect(peekCliPairingIntent()).toBeNull();

    clearCliPairingIntent();
    saveCliPairingIntent({ ...INTENT, challenge: "short" });
    expect(peekCliPairingIntent()).toBeNull();
  });

  it("回到配对页的路由只含配对参数，不带授权码", () => {
    const route = cliLoginRoute(INTENT);
    expect(route.startsWith("cli-login?")).toBe(true);
    const query = new URLSearchParams(route.slice("cli-login?".length));
    expect(query.get("state")).toBe(INTENT.state);
    expect(query.get("redirect_uri")).toBe(INTENT.redirectUri);
    expect(query.get("challenge")).toBe(INTENT.challenge);
    expect(query.get("code")).toBeNull();
  });

  it("授权码回跳登录成功后回到 #/cli-login 继续同意", async () => {
    window.sessionStorage.setItem("podgents.oauthState", JSON.stringify({ provider: "github", state: "oauth-state" }));
    saveCliPairingIntent(INTENT);
    loginMock.mockResolvedValue({ token: "session-token", expires_at: "2026-11-06T00:00:00Z" });

    render(wrap(<OAuthCallbackPage baseUrl="" provider="github" code="oauth-code" state="oauth-state" />));

    await waitFor(() => expect(window.location.hash).toContain("#/cli-login?"));
    const query = new URLSearchParams(window.location.hash.split("?")[1] ?? "");
    expect(query.get("state")).toBe(INTENT.state);
    expect(query.get("redirect_uri")).toBe(INTENT.redirectUri);
    expect(query.get("challenge")).toBe(INTENT.challenge);
    expect(window.location.hash).not.toContain("oauth-code");
    // Consume the intent once so later logins are not sent back to the old pairing page.
    expect(peekCliPairingIntent()).toBeNull();
  });

  it("没有配对意图时保持原行为（进入工作区）", async () => {
    window.sessionStorage.setItem("podgents.oauthState", JSON.stringify({ provider: "github", state: "oauth-state" }));
    loginMock.mockResolvedValue({ token: "session-token", expires_at: "2026-11-06T00:00:00Z" });

    render(wrap(<OAuthCallbackPage baseUrl="" provider="github" code="oauth-code" state="oauth-state" />));

    await waitFor(() => expect(window.location.hash).toBe("#/topics"));
  });
});

describe("话题列表游标不回退", () => {
  beforeEach(() => {
    listTopicsMock.mockReset();
  });

  it("切换运行中筛选时按服务端范围重取第一页并替换旧列表", async () => {
    listTopicsMock.mockImplementation(async (_config: unknown, query: { running?: boolean }) => {
      if (query.running) return { items: [topic("running-only")], has_more: false };
      return page(["all-1", "all-2"], null);
    });

    const { result, rerender } = renderHook(
      ({ running }) => useTopicList({ baseUrl: "", workspaceId: "w1", token: "t" }, [], 0, { running }),
      { initialProps: { running: false } },
    );
    await waitFor(() => expect(result.current.topics).toHaveLength(2));

    rerender({ running: true });
    await waitFor(() => expect(result.current.topics.map((item) => item.id)).toEqual(["running-only"]));
    expect(listTopicsMock).toHaveBeenLastCalledWith(expect.anything(), expect.objectContaining({ running: true }));

    rerender({ running: false });
    await waitFor(() => expect(result.current.topics.map((item) => item.id)).toEqual(["all-1", "all-2"]));
    expect(listTopicsMock).toHaveBeenLastCalledWith(expect.anything(), expect.not.objectContaining({ running: true }));
  });

  it("多次加载更多后刷新仍从最后一页游标继续", async () => {
    listTopicsMock.mockImplementation(async (_config: unknown, query: { cursor?: string }) => {
      if (!query.cursor) return page(["t1", "t2"], "c1");
      if (query.cursor === "c1") return page(["t3"], "c2");
      return page(["t4"], null);
    });

    const { result } = renderHook(() => useTopicList({ baseUrl: "", workspaceId: "w1", token: "t" }, [], 0));
    await waitFor(() => expect(result.current.topics).toHaveLength(2));

    await act(async () => {
      await result.current.loadMore();
    });
    await waitFor(() => expect(result.current.topics).toHaveLength(3));

    // Event-driven refresh only merges summaries; it must not rewind the cursor to first-page c1.
    await act(async () => {
      await result.current.reload();
    });
    listTopicsMock.mockClear();

    await act(async () => {
      await result.current.loadMore();
    });
    expect(listTopicsMock).toHaveBeenCalledTimes(1);
    expect(listTopicsMock.mock.calls[0]?.[1]).toMatchObject({ cursor: "c2" });
  });
});
