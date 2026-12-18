import crypto from "node:crypto";
import http from "node:http";

import {
  MAX_REQUEST_BODY_BYTES,
  type ForegroundAcquireInput,
  type ForegroundAcquireResult,
  type ForegroundBridgeCredentials,
  type ForegroundCheckInput,
  type ForegroundCheckResult,
  type ForegroundReleaseResult,
  type ForegroundStageState,
} from "./types";

export interface ForegroundBridgeHandler {
  isApprovalRequired: () => boolean;
  stageState: () => ForegroundStageState | null;
  acquire: (input: ForegroundAcquireInput, signal?: AbortSignal) => Promise<ForegroundAcquireResult>;
  check: (input: ForegroundCheckInput) => ForegroundCheckResult;
  release: (input: { leaseId?: string; ownerId?: string; restore?: boolean }) => Promise<ForegroundReleaseResult>;
}

/** Loopback-only authenticated HTTP server exposing foreground lease operations to local tools. */
export class ForegroundHttpBridge {
  private server: http.Server | null = null;
  private baseUrl: string | null = null;

  constructor(
    private readonly token: string,
    private readonly handler: ForegroundBridgeHandler,
  ) {}

  credentials(): ForegroundBridgeCredentials | null {
    if (!this.baseUrl) return null;
    return { url: this.baseUrl, token: this.token };
  }

  async start(): Promise<ForegroundBridgeCredentials> {
    if (this.server && this.baseUrl) {
      return { url: this.baseUrl, token: this.token };
    }
    const server = http.createServer((req, res) => {
      void this.handleRequest(req, res);
    });
    await new Promise<void>((resolve, reject) => {
      server.once("error", reject);
      server.listen(0, "127.0.0.1", () => {
        server.off("error", reject);
        resolve();
      });
    });
    const addr = server.address();
    if (!addr || typeof addr === "string") {
      server.close();
      throw new Error("foreground gate failed to bind loopback TCP port");
    }
    this.server = server;
    this.baseUrl = `http://127.0.0.1:${addr.port}`;
    return { url: this.baseUrl, token: this.token };
  }

  async close(): Promise<void> {
    const server = this.server;
    this.server = null;
    this.baseUrl = null;
    if (server) {
      await new Promise<void>((resolve) => {
        server.close(() => resolve());
      });
    }
  }

  private isAuthorized(req: http.IncomingMessage): boolean {
    const header = req.headers.authorization;
    if (typeof header !== "string" || !header.startsWith("Bearer ")) return false;
    const provided = Buffer.from(header.slice("Bearer ".length).trim(), "utf8");
    const expected = Buffer.from(this.token, "utf8");
    if (provided.length !== expected.length) return false;
    return crypto.timingSafeEqual(provided, expected);
  }

  private async handleRequest(req: http.IncomingMessage, res: http.ServerResponse): Promise<void> {
    if (!this.isAuthorized(req)) {
      writeJson(res, 401, { ok: false, error: "unauthorized" });
      return;
    }

    const urlPath = (req.url ?? "").split("?")[0] ?? "";
    const method = (req.method ?? "GET").toUpperCase();

    if (method === "GET" && urlPath === "/v1/foreground/status") {
      writeJson(res, 200, {
        ok: true,
        require_approval: this.handler.isApprovalRequired(),
        state: this.handler.stageState(),
      });
      return;
    }

    if (method !== "POST") {
      writeJson(res, 405, { ok: false, error: "method_not_allowed" });
      return;
    }

    const body = await readJsonBody(req);
    if (body === null) {
      writeJson(res, 400, { ok: false, error: "invalid_json" });
      return;
    }

    if (urlPath === "/v1/foreground/acquire") {
      const controller = new AbortController();
      const onClose = () => {
        if (!res.writableEnded) controller.abort();
      };
      req.once("aborted", onClose);
      res.once("close", onClose);
      try {
        const result = await this.handler.acquire(
          {
            app: strField(body, "app"),
            windowId: strField(body, "window_id"),
            windowTitle: strField(body, "window_title"),
            reason: strField(body, "reason"),
            command: strField(body, "command"),
            ownerId: strField(body, "owner_id"),
            agentId: strField(body, "agent_id"),
            agentName: strField(body, "agent_name"),
            topicId: strField(body, "topic_id"),
            topicTitle: strField(body, "topic_title"),
            timeoutMs: numField(body, "timeout_ms"),
            ttlMs: numField(body, "ttl_ms"),
          },
          controller.signal,
        );
        if (!res.writableEnded) {
          const status = result.ok ? 200 : result.status === "denied" ? 403 : result.status === "timeout" ? 408 : 499;
          writeJson(res, status, result);
        }
      } finally {
        req.off("aborted", onClose);
        res.off("close", onClose);
      }
      return;
    }

    if (urlPath === "/v1/foreground/check" || urlPath === "/v1/foreground/heartbeat") {
      const result = this.handler.check({
        leaseId: strField(body, "lease_id"),
        ownerId: strField(body, "owner_id"),
        app: strField(body, "app"),
        windowId: strField(body, "window_id"),
        windowTitle: strField(body, "window_title"),
        command: strField(body, "command"),
        reason: strField(body, "reason"),
        heartbeat: body.heartbeat !== false,
      });
      writeJson(res, result.revoked ? 403 : 200, result);
      return;
    }

    if (urlPath === "/v1/foreground/release") {
      const result = await this.handler.release({
        leaseId: strField(body, "lease_id"),
        ownerId: strField(body, "owner_id"),
        restore: body.restore !== false,
      });
      writeJson(res, 200, result);
      return;
    }

    writeJson(res, 404, { ok: false, error: "not_found" });
  }
}

function readJsonBody(req: http.IncomingMessage): Promise<Record<string, unknown> | null> {
  return new Promise((resolve) => {
    const chunks: Buffer[] = [];
    let total = 0;
    let failed = false;
    req.on("data", (chunk: Buffer) => {
      total += chunk.length;
      if (total > MAX_REQUEST_BODY_BYTES) {
        failed = true;
        resolve(null);
        req.destroy();
        return;
      }
      chunks.push(chunk);
    });
    req.on("end", () => {
      if (failed) return;
      if (chunks.length === 0) {
        resolve({});
        return;
      }
      try {
        const parsed = JSON.parse(Buffer.concat(chunks).toString("utf8")) as unknown;
        resolve(
          parsed && typeof parsed === "object" && !Array.isArray(parsed) ? (parsed as Record<string, unknown>) : null,
        );
      } catch {
        resolve(null);
      }
    });
    req.on("error", () => {
      if (!failed) resolve(null);
    });
  });
}

function writeJson(res: http.ServerResponse, statusCode: number, payload: unknown): void {
  if (res.writableEnded) return;
  const data = Buffer.from(JSON.stringify(payload), "utf8");
  res.writeHead(statusCode, {
    "Content-Type": "application/json; charset=utf-8",
    "Content-Length": data.length,
    "Cache-Control": "no-store",
  });
  res.end(data);
}

function strField(obj: Record<string, unknown>, key: string): string | undefined {
  const val = obj[key];
  return typeof val === "string" && val.trim() ? val.trim() : undefined;
}

function numField(obj: Record<string, unknown>, key: string): number | undefined {
  const val = obj[key];
  return typeof val === "number" && Number.isFinite(val) ? val : undefined;
}
