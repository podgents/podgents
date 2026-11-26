import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { useState, type ReactNode } from "react";

import { TerminalSheet } from "@/components/terminal/TerminalSheet";
import { I18nProvider } from "@/lib/i18n";
import { SessionProvider, useSession } from "@/lib/session";

/**
 * Opening the sheet must mint a ticket without any further interaction. The grid lives inside a
 * portal that mounts one commit after the sheet opens, so the transport starts from the node
 * that renders it rather than from a ref read by the opening component.
 */

vi.mock("@xterm/xterm", () => ({
  Terminal: class {
    cols = 100;
    rows = 30;
    loadAddon() {}
    open() {}
    write() {}
    focus() {}
    dispose() {}
    onData() {}
    onResize() {}
  },
}));

vi.mock("@xterm/addon-fit", () => ({ FitAddon: class { fit() {} } }));

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

function Host() {
  const session = useSession();
  const [open, setOpen] = useState(false);
  return (
    <>
      <button type="button" onClick={() => setOpen(true)}>
        open
      </button>
      <span data-testid="session">{session.config.token ?? "anonymous"}</span>
      <TerminalSheet open={open} onOpenChange={setOpen} target="machine/m1" label="10-7-132-126" />
    </>
  );
}

function wrap(node: ReactNode) {
  return (
    <SessionProvider baseUrl="">
      <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
        {node}
      </I18nProvider>
    </SessionProvider>
  );
}

describe("终端面板", () => {
  it("打开就开始换取票据并连上 WebSocket", async () => {
    localStorage.setItem("podgents.sessionToken", "tok");
    localStorage.setItem("podgents.workspaceId", "ws-1");
    const json = (body: unknown) =>
      new Response(JSON.stringify(body), { status: 200, headers: { "Content-Type": "application/json" } });
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.endsWith("/auth/session")) {
        return json({ user: { id: "u1", email: "u@example.test", display_name: "U" }, workspaces: [{ id: "ws-1", name: "W" }] });
      }
      if (url.endsWith("/shell/tickets")) {
        return json({ ticket: "ticket-1", websocket_path: "/api/v1/shell/web" });
      }
      return json({});
    });
    vi.stubGlobal("fetch", fetchMock);
    const opened: string[] = [];
    vi.stubGlobal(
      "WebSocket",
      class {
        static OPEN = 1;
        readyState = 0;
        constructor(url: string) {
          opened.push(url);
        }
        send() {}
        close() {}
      },
    );

    render(wrap(<Host />));
    await waitFor(() => expect(screen.getByTestId("session")).toHaveTextContent("tok"));
    fireEvent.click(screen.getByRole("button", { name: "open" }));

    const ticketCall = () =>
      (fetchMock.mock.calls as unknown as [string][]).find(([url]) => url === "/api/v1/workspaces/ws-1/shell/tickets");
    await waitFor(() => expect(ticketCall()).toBeDefined());
    await waitFor(() => expect(opened).toEqual(["ws://localhost:3000/api/v1/shell/web?ticket=ticket-1"]));
  });

  it("换票据卡住时按超时结束，不一直停在连接中", async () => {
    localStorage.setItem("podgents.sessionToken", "tok");
    localStorage.setItem("podgents.workspaceId", "ws-1");
    const json = (body: unknown) =>
      new Response(JSON.stringify(body), { status: 200, headers: { "Content-Type": "application/json" } });
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.endsWith("/auth/session")) {
        return json({ user: { id: "u1", email: "u@example.test", display_name: "U" }, workspaces: [{ id: "ws-1", name: "W" }] });
      }
      // A proxy that never answers the ticket request.
      return new Promise<Response>(() => {});
    });
    vi.stubGlobal("fetch", fetchMock);
    vi.stubGlobal(
      "WebSocket",
      class {
        static OPEN = 1;
        readyState = 0;
        send() {}
        close() {}
      },
    );

    render(wrap(<Host />));
    await waitFor(() => expect(screen.getByTestId("session")).toHaveTextContent("tok"));
    vi.useFakeTimers();
    try {
      fireEvent.click(screen.getByRole("button", { name: "open" }));
      await act(async () => {
        await vi.advanceTimersByTimeAsync(20_000);
      });
      expect(screen.getByText("连接失败")).toBeInTheDocument();
    } finally {
      vi.useRealTimers();
    }
  });
});
