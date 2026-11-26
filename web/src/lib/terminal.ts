import { baseUrl, request, type ClientConfig } from "./api";

/** A short-lived credential for one browser terminal; the session is created when the socket opens. */
export interface ShellTicket {
  ticket: string;
  websocket_path: string;
}

export function createShellTicket(
  config: ClientConfig,
  target: string,
  cols: number,
  rows: number,
  signal?: AbortSignal,
): Promise<ShellTicket> {
  const workspaceId = config.workspaceId?.trim();
  if (!workspaceId) return Promise.reject(new Error("workspace is required"));
  return request<ShellTicket>(config, `/api/v1/workspaces/${workspaceId}/shell/tickets`, {
    method: "POST",
    body: { target, cols, rows },
    signal,
  });
}

/** Same-origin WebSocket URL for the terminal; the ticket travels in the query string. */
export function shellWebSocketUrl(config: ClientConfig, path: string, ticket: string): string {
  const root = baseUrl(config) || (typeof window !== "undefined" ? window.location.origin : "");
  const parsed = new URL(root);
  const scheme = parsed.protocol === "https:" ? "wss" : "ws";
  const prefix = parsed.pathname.replace(/\/+$/, "");
  return `${scheme}://${parsed.host}${prefix}${path}?ticket=${encodeURIComponent(ticket)}`;
}
