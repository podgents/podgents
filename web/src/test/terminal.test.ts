import { afterEach, describe, expect, it, vi } from "vitest";

import { createShellTicket, shellWebSocketUrl } from "@/lib/terminal";

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("terminal transport", () => {
  it("uses the same origin over wss for https control planes", () => {
    expect(shellWebSocketUrl({ baseUrl: "https://ctrl.example.test", workspaceId: "ws" }, "/api/v1/shell/web", "t 1")).toBe(
      "wss://ctrl.example.test/api/v1/shell/web?ticket=t%201",
    );
    expect(shellWebSocketUrl({ baseUrl: "http://127.0.0.1:8080", workspaceId: "ws" }, "/api/v1/shell/web", "abc")).toBe(
      "ws://127.0.0.1:8080/api/v1/shell/web?ticket=abc",
    );
  });

  it("exchanges the session for a short-lived ticket", async () => {
    const fetchMock = vi.fn(async () =>
      new Response(JSON.stringify({ ticket: "ticket-1", websocket_path: "/api/v1/shell/web" }), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      }),
    );
    vi.stubGlobal("fetch", fetchMock);
    const result = await createShellTicket(
      { baseUrl: "https://ctrl.example.test", workspaceId: "ws-1", token: "tok" },
      "machine/m1",
      100,
      30,
    );
    expect(result.ticket).toBe("ticket-1");
    const [url, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    expect(url).toBe("https://ctrl.example.test/api/v1/workspaces/ws-1/shell/tickets");
    expect(new Headers(init.headers).get("Authorization")).toBe("Bearer tok");
    expect(JSON.parse(String(init.body))).toEqual({ target: "machine/m1", cols: 100, rows: 30 });
  });
});
