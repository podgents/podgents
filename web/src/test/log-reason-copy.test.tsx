import { renderHook, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { useLogStream } from "@/hooks/useLogStream";
import { logFailureTone, logReasonKey, logRetryable } from "@/lib/delivery";
import { translate } from "@/lib/i18n";

/**
 * Log stream error contract: each cause has its own reason code; retry uses the server's explicit
 * `retryable` (`false` preserved, missing falls back); empty logs are `eof`; lines, filters, and
 * retention notes survive a broken stream.
 */

const CONFIG = { baseUrl: "", workspaceId: "w1", token: "t1" };
const PARAMS = { appId: "app-1", environmentId: "env-1", pod: "web-0", query: { tail: 100 } };

describe("日志原因码 → 文案", () => {
  it("六种新原因各自一个文案键，不再共用“上限或超时”", () => {
    expect(logReasonKey("log_stream_timeout")).toBe("apps.ops.logError.reason.log_stream_timeout");
    expect(logReasonKey("log_stream_canceled")).toBe("apps.ops.logError.reason.log_stream_canceled");
    expect(logReasonKey("log_stream_truncated")).toBe("apps.ops.logError.reason.log_stream_truncated");
    expect(logReasonKey("log_stream_broken")).toBe("apps.ops.logError.reason.log_stream_broken");
    expect(logReasonKey("log_forbidden")).toBe("apps.ops.logError.reason.log_forbidden");
    expect(logReasonKey("pod_or_container_not_found")).toBe("apps.ops.logError.reason.not_found");
  });

  it("中英文案把超时与行数上限分开，权限提示指向 pods/log", () => {
    const zhTimeout = translate("zh-CN", logReasonKey("log_stream_timeout"));
    const zhTruncated = translate("zh-CN", logReasonKey("log_stream_truncated"));
    expect(zhTimeout).not.toBe(zhTruncated);
    expect(zhTimeout).not.toMatch(/上限/);
    expect(zhTruncated).not.toMatch(/超时/);
    expect(translate("zh-CN", logReasonKey("log_forbidden"))).toMatch(/pods\/log/);

    const enTimeout = translate("en", logReasonKey("log_stream_timeout"));
    const enTruncated = translate("en", logReasonKey("log_stream_truncated"));
    expect(enTimeout).not.toBe(enTruncated);
    expect(enTimeout).not.toMatch(/limit/i);
    expect(enTruncated).not.toMatch(/timed out/i);
    expect(translate("en", logReasonKey("log_forbidden"))).toMatch(/pods\/log/);
  });

  it("权限的旧错误码与原因码取同一条文案；未知原因安全兜底", () => {
    expect(logReasonKey("forbidden")).toBe(logReasonKey("log_forbidden"));
    expect(logReasonKey("not_found")).toBe(logReasonKey("pod_or_container_not_found"));
    expect(logReasonKey("brand_new_reason")).toBe("apps.ops.logError.reason.unknown");
    expect(translate("zh-CN", logReasonKey("brand_new_reason"))).not.toMatch(/[{}]/);
  });
});

describe("重试语义", () => {
  it("服务端显式 retryable 优先，false 不被原因码兜底覆盖", () => {
    expect(logRetryable("log_stream_broken", false)).toBe(false);
    expect(logRetryable("log_stream_timeout", false)).toBe(false);
    expect(logRetryable("log_forbidden", true)).toBe(true);
    expect(logRetryable("log_stream_canceled", true)).toBe(true);
  });

  it("字段缺省时权限/取消/不存在不提示重试，超时/上限/断流可重试", () => {
    expect(logRetryable("log_forbidden", null)).toBe(false);
    expect(logRetryable("forbidden")).toBe(false);
    expect(logRetryable("log_stream_canceled")).toBe(false);
    expect(logRetryable("pod_or_container_not_found")).toBe(false);
    expect(logRetryable("streaming_unsupported")).toBe(false);
    expect(logRetryable("log_stream_timeout")).toBe(true);
    expect(logRetryable("log_stream_truncated")).toBe(true);
    expect(logRetryable("log_stream_broken")).toBe(true);
    expect(logRetryable("log_unavailable")).toBe(true);
  });

  it("非布尔 retryable 不按 truthy 解释，退回原因码判断", () => {
    expect(logRetryable("log_forbidden", "true" as unknown as boolean)).toBe(false);
    expect(logRetryable("log_stream_broken", "false" as unknown as boolean)).toBe(true);
  });

  it("取消不是失败，行数上限是提示，其余按失败呈现", () => {
    expect(logFailureTone("log_stream_canceled")).toBe("neutral");
    expect(logFailureTone("log_stream_truncated")).toBe("warn");
    expect(logFailureTone("log_stream_timeout")).toBe("err");
    expect(logFailureTone("log_forbidden")).toBe("err");
    expect(logFailureTone("log_stream_broken")).toBe("err");
  });
});

function sseResponse(chunks: string[]) {
  const encoder = new TextEncoder();
  const queue = chunks.map((chunk) => encoder.encode(chunk));
  return {
    ok: true,
    status: 200,
    body: {
      getReader: () => ({
        read: async () => (queue.length > 0 ? { value: queue.shift(), done: false } : { value: undefined, done: true }),
        cancel: async () => undefined,
      }),
    },
    json: async () => ({}),
  } as unknown as Response;
}

function httpErrorResponse(status: number, envelope: unknown) {
  return {
    ok: false,
    status,
    body: null,
    json: async () => envelope,
  } as unknown as Response;
}

function lineFrame(text: string, timestamp: string) {
  return `event: line\nid: ${timestamp}\ndata: ${JSON.stringify({ timestamp, text })}\n\n`;
}

function errorFrame(payload: unknown) {
  return `event: error\ndata: ${JSON.stringify(payload)}\n\n`;
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("跟随中的错误帧", () => {
  it("断流保留断流前的行与 retention，并用服务端的 retryable", async () => {
    const fetchMock = vi.fn(async () =>
      sseResponse([
        lineFrame("first line", "2026-11-05T01:00:00Z"),
        lineFrame("second line", "2026-11-05T01:00:01Z"),
        errorFrame({
          reason: "log_stream_broken",
          code: "unavailable",
          retryable: true,
          detail: "unexpected EOF",
          retention_note: "仅保留最近 24 小时",
        }),
      ]),
    );
    vi.stubGlobal("fetch", fetchMock);

    const { result } = renderHook(() => useLogStream(CONFIG, PARAMS, true));
    await waitFor(() => expect(result.current.status).toBe("error"));
    expect(result.current.reason).toBe("log_stream_broken");
    expect(result.current.retryable).toBe(true);
    expect(result.current.retention).toBe("仅保留最近 24 小时");
    expect(result.current.detail).toBe("unexpected EOF");
    expect(result.current.lines.map((line) => line.text)).toEqual(["first line", "second line"]);
  });

  it("超时单独成码，不落到行数上限", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () =>
        sseResponse([errorFrame({ reason: "log_stream_timeout", code: "timeout", retryable: true, detail: "context deadline exceeded" })]),
      ),
    );

    const { result } = renderHook(() => useLogStream(CONFIG, PARAMS, true));
    await waitFor(() => expect(result.current.status).toBe("error"));
    expect(result.current.reason).toBe("log_stream_timeout");
    expect(logReasonKey(result.current.reason)).toBe("apps.ops.logError.reason.log_stream_timeout");
  });

  it("取消与权限的显式 retryable=false 原样保留", async () => {
    for (const reason of ["log_stream_canceled", "log_forbidden"]) {
      vi.stubGlobal(
        "fetch",
        vi.fn(async () => sseResponse([errorFrame({ reason, code: "unavailable", retryable: false, detail: "x" })])),
      );
      const { result } = renderHook(() => useLogStream(CONFIG, { ...PARAMS, pod: `pod-${reason}` }, true));
      await waitFor(() => expect(result.current.status).toBe("error"));
      expect(result.current.reason).toBe(reason);
      expect(result.current.retryable).toBe(false);
      expect(logRetryable(result.current.reason, result.current.retryable)).toBe(false);
    }
  });

  it("错误帧缺 retryable 时留 null，交给原因码兜底", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => sseResponse([errorFrame({ reason: "log_stream_truncated", code: "unavailable" })])));

    const { result } = renderHook(() => useLogStream(CONFIG, PARAMS, true));
    await waitFor(() => expect(result.current.status).toBe("error"));
    expect(result.current.retryable).toBeNull();
    expect(logRetryable(result.current.reason, result.current.retryable)).toBe(true);
  });

  it("真正空日志是 eof 不是错误", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => sseResponse(['event: eof\ndata: {"retention_note":"仅保留最近 24 小时","next_since":""}\n\n'])),
    );

    const { result } = renderHook(() => useLogStream(CONFIG, PARAMS, true));
    await waitFor(() => expect(result.current.status).toBe("ended"));
    expect(result.current.reason).toBeNull();
    expect(result.current.lines).toHaveLength(0);
    expect(result.current.retention).toBe("仅保留最近 24 小时");
  });

  it("跟随请求被 403 拒绝时用 error.details.reason 与 error.retryable", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () =>
        httpErrorResponse(403, {
          error: {
            code: "forbidden",
            message_key: "error.forbidden",
            retryable: false,
            schema_version: "v1",
            details: { reason: "log_forbidden", detail: "集群拒绝读取实例日志（HTTP 403）" },
          },
        }),
      ),
    );

    const { result } = renderHook(() => useLogStream(CONFIG, PARAMS, true));
    await waitFor(() => expect(result.current.status).toBe("error"));
    expect(result.current.reason).toBe("log_forbidden");
    expect(result.current.retryable).toBe(false);
  });
});
