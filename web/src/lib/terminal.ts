import { baseUrl, postJson, workspacePath, type ClientConfig } from "./api";

export interface ShellTicket { ticket: string; websocket_path: string }

export function createShellTicket(config: ClientConfig, target: string, cols: number, rows: number, signal?: AbortSignal): Promise<ShellTicket> {
  const ws = config.workspaceId?.trim();
  if (!ws) return Promise.reject(new Error("workspace is required"));
  return postJson<ShellTicket>(config, workspacePath(ws, "/shell/tickets"), { target, cols, rows }, { signal });
}

export function shellWebSocketUrl(config: ClientConfig, path: string, ticket: string): string {
  const parsed = new URL(baseUrl(config) || (typeof window !== "undefined" ? window.location.origin : ""));
  const scheme = parsed.protocol === "https:" ? "wss" : "ws";
  return `${scheme}://${parsed.host}${parsed.pathname.replace(/\/+$/, "")}${path}?ticket=${encodeURIComponent(ticket)}`;
}
