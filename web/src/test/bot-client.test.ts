import { afterEach, describe, expect, it, vi } from "vitest";

import {
  DEFAULT_MEMORY_MAX_BYTES,
  botStateTone,
  cancelBotFollowup,
  clearBotMemory,
  createBotFollowup,
  createBotTodo,
  deleteBotTodo,
  disableBot,
  enableBot,
  formatBytesCompact,
  getBot,
  getBotMemory,
  isSkippedWakeup,
  listBotFollowups,
  listBotRoutines,
  listBotTodos,
  listBotWakeups,
  pauseBot,
  resumeBot,
  setBotMemory,
  updateBot,
  updateBotTodo,
  utf8ByteLength,
  wakeBot,
} from "@/lib/bot";
import { parseRoute, sectionListPath } from "@/lib/router";

const CONFIG = { baseUrl: "http://example.test", workspaceId: "ws-1", token: "tok-1" };

function mockFetch(payload: unknown = {}, status = 200) {
  const spy = vi.fn(async (_url: RequestInfo | URL, _init?: RequestInit) =>
    new Response(status === 204 ? null : JSON.stringify(payload), {
      status,
      headers: { "Content-Type": "application/json" },
    }),
  );
  vi.stubGlobal("fetch", spy);
  return spy;
}

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe("bot routing and helpers", () => {
  it("parses #/agents/{id}/bot and maps it to the agents section", () => {
    expect(parseRoute("http://localhost/#/agents/agent-42/bot")).toEqual({ name: "bot", id: "agent-42" });
    expect(parseRoute("http://localhost/#/agent/agent-42/bot")).toEqual({ name: "bot", id: "agent-42" });
    expect(parseRoute("http://localhost/#/agents/agent-42")).toEqual({ name: "agent", id: "agent-42" });
    expect(sectionListPath({ name: "bot", id: "agent-42" })).toBe("agents");
  });

  it("computes UTF-8 byte lengths and compact labels accurately", () => {
    expect(utf8ByteLength("abc")).toBe(3);
    expect(utf8ByteLength("记忆")).toBe(6);
    expect(formatBytesCompact(512)).toBe("512 B");
    expect(formatBytesCompact(1024)).toBe("1 KB");
    expect(formatBytesCompact(1536)).toBe("1.5 KB");
    expect(formatBytesCompact(8192)).toBe("8 KB");
    expect(formatBytesCompact(DEFAULT_MEMORY_MAX_BYTES)).toBe("32 KB");
    expect(DEFAULT_MEMORY_MAX_BYTES).toBe(32768);
  });

  it("maps derived bot states and skipped wakeup statuses", () => {
    expect(botStateTone("working")).toBe("run");
    expect(botStateTone("queued")).toBe("run");
    expect(botStateTone("needs_you")).toBe("warn");
    expect(botStateTone("budget_reached")).toBe("warn");
    expect(botStateTone("paused")).toBe("idle");
    expect(botStateTone("sleeping")).toBe("ok");
    expect(botStateTone("offline")).toBe("off");
    expect(botStateTone("disabled")).toBe("off");

    expect(isSkippedWakeup("skipped_quiet_hours")).toBe(true);
    expect(isSkippedWakeup("skipped_budget")).toBe(true);
    expect(isSkippedWakeup("skipped_done")).toBe(true);
    expect(isSkippedWakeup("silent")).toBe(false);
    expect(isSkippedWakeup("completed")).toBe(false);
  });
});

describe("bot API client", () => {
  it("omits If-Match for unpersisted version 0 and sends it when version >= 1", async () => {
    const spy = mockFetch({ version: 1 });
    await setBotMemory(CONFIG, "ws-1", "ag-1", "hello", 0);
    const firstInit = spy.mock.calls[0]?.[1] as RequestInit;
    const firstHeaders = firstInit.headers as Record<string, string>;
    expect(firstHeaders["If-Match"]).toBeUndefined();
    expect(firstHeaders["Idempotency-Key"]).toBeTruthy();

    await setBotMemory(CONFIG, "ws-1", "ag-1", "hello v2", 3);
    const secondInit = spy.mock.calls[1]?.[1] as RequestInit;
    const secondHeaders = secondInit.headers as Record<string, string>;
    expect(secondHeaders["If-Match"]).toBe("3");
  });

  it("calls expected endpoints and query parameters", async () => {
    const spy = mockFetch([]);

    await getBot(CONFIG, "ws-1", "ag-1");
    await enableBot(CONFIG, "ws-1", "ag-1", undefined, 0);
    await disableBot(CONFIG, "ws-1", "ag-1", 2);
    await pauseBot(CONFIG, "ws-1", "ag-1", 2);
    await resumeBot(CONFIG, "ws-1", "ag-1", 3);
    await updateBot(CONFIG, "ws-1", "ag-1", { daily_wake_limit: 24 }, 4);
    await wakeBot(CONFIG, "ws-1", "ag-1", { prompt: "check" });
    await getBotMemory(CONFIG, "ws-1", "ag-1");
    await clearBotMemory(CONFIG, "ws-1", "ag-1", 2);
    await listBotTodos(CONFIG, "ws-1", "ag-1", "open");
    await createBotTodo(CONFIG, "ws-1", "ag-1", { title: "ship" });
    await updateBotTodo(CONFIG, "ws-1", "ag-1", "td-1", { status: "done" }, 1);
    await listBotFollowups(CONFIG, "ws-1", "ag-1", { status: "scheduled", limit: 20 });
    await createBotFollowup(CONFIG, "ws-1", "ag-1", { prompt: "ping", in_seconds: 900 });
    await cancelBotFollowup(CONFIG, "ws-1", "ag-1", "wk-1");
    await listBotWakeups(CONFIG, "ws-1", "ag-1", { source: "routine", status: "silent", limit: 10 });
    await listBotRoutines(CONFIG, "ws-1", "ag-1");

    const calls = spy.mock.calls.map(([url, init]) => `${(init as RequestInit)?.method ?? "GET"} ${String(url)}`);
    expect(calls).toEqual([
      "GET http://example.test/api/v1/workspaces/ws-1/agents/ag-1/bot",
      "POST http://example.test/api/v1/workspaces/ws-1/agents/ag-1/bot/enable",
      "POST http://example.test/api/v1/workspaces/ws-1/agents/ag-1/bot/disable",
      "POST http://example.test/api/v1/workspaces/ws-1/agents/ag-1/bot/pause",
      "POST http://example.test/api/v1/workspaces/ws-1/agents/ag-1/bot/resume",
      "PATCH http://example.test/api/v1/workspaces/ws-1/agents/ag-1/bot",
      "POST http://example.test/api/v1/workspaces/ws-1/agents/ag-1/bot/wake",
      "GET http://example.test/api/v1/workspaces/ws-1/agents/ag-1/bot/memory",
      "DELETE http://example.test/api/v1/workspaces/ws-1/agents/ag-1/bot/memory",
      "GET http://example.test/api/v1/workspaces/ws-1/agents/ag-1/bot/todos?status=open",
      "POST http://example.test/api/v1/workspaces/ws-1/agents/ag-1/bot/todos",
      "PATCH http://example.test/api/v1/workspaces/ws-1/agents/ag-1/bot/todos/td-1",
      "GET http://example.test/api/v1/workspaces/ws-1/agents/ag-1/bot/followups?status=scheduled&limit=20",
      "POST http://example.test/api/v1/workspaces/ws-1/agents/ag-1/bot/followups",
      "DELETE http://example.test/api/v1/workspaces/ws-1/agents/ag-1/bot/followups/wk-1",
      "GET http://example.test/api/v1/workspaces/ws-1/agents/ag-1/bot/wakeups?source=routine&status=silent&limit=10",
      "GET http://example.test/api/v1/workspaces/ws-1/automations?bot_agent_id=ag-1",
    ]);

    const delSpy = mockFetch(undefined, 204);
    await deleteBotTodo(CONFIG, "ws-1", "ag-1", "td-1");
    expect(delSpy).toHaveBeenCalledWith(
      "http://example.test/api/v1/workspaces/ws-1/agents/ag-1/bot/todos/td-1",
      expect.objectContaining({ method: "DELETE" }),
    );
  });
});
