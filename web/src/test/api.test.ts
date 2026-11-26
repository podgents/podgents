import { describe, expect, it, vi } from "vitest";

import {
  createInvitation,
  deleteConnection,
  previewInvitation,
  request,
  requestPage,
  updateMemberRole,
  updateMe,
  updateWorkspace,
} from "@/lib/api";
import { ApiFailure } from "@/lib/errors";

/** Contract request rules: side-effect methods require an idempotency key; mutable resources require the current version. */
function capture() {
  const calls: { url: string; init: RequestInit }[] = [];
  const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    calls.push({ url: String(input), init: init ?? {} });
    return new Response(null, { status: 204 });
  });
  vi.stubGlobal("fetch", fetchMock);
  return calls;
}

function headers(init: RequestInit): Record<string, string> {
  return (init.headers ?? {}) as Record<string, string>;
}

describe("统一分页响应", () => {
  it("解析分页头与各筛选维度的总数", async () => {
    vi.stubGlobal("fetch", vi.fn(async () =>
      new Response(JSON.stringify([{ id: "a1" }]), {
        status: 200,
        headers: {
          "X-PodGents-Has-More": "true",
          "X-PodGents-Next-Cursor": "v1:1",
          "X-PodGents-Count-all": "5",
          "X-PodGents-Count-mine": "2",
        },
      }),
    ));

    const page = await requestPage<{ id: string }[]>({ baseUrl: "", token: "t" }, "/api/v1/workspaces/w1/agents?limit=1");

    expect(page.data).toEqual([{ id: "a1" }]);
    expect(page.page.hasMore).toBe(true);
    expect(page.page.nextCursor).toBe("v1:1");
    expect(page.page.counts).toEqual({ all: 5, mine: 2 });
    vi.unstubAllGlobals();
  });
});

describe("契约请求规则", () => {
  it("DELETE 没有请求体也必须带 Idempotency-Key", async () => {
    const calls = capture();
    await deleteConnection({ baseUrl: "https://t.example", token: "t" }, "ws-1", "conn-1");

    expect(calls[0]?.url).toBe("https://t.example/api/v1/workspaces/ws-1/connections/conn-1");
    expect(calls[0]?.init.method).toBe("DELETE");
    expect(headers(calls[0]!.init)["Idempotency-Key"]).toBeTruthy();
    vi.unstubAllGlobals();
  });

  it("成员角色修改带 If-Match 当前版本", async () => {
    const calls = capture();
    await updateMemberRole({ baseUrl: "", token: "t" }, "ws-1", "u-2", "admin", null, 7);

    expect(calls[0]?.init.method).toBe("PUT");
    expect(calls[0]?.url).toBe("/api/v1/workspaces/ws-1/members/u-2/role");
    expect(headers(calls[0]!.init)["If-Match"]).toBe("7");
    expect(JSON.parse(String(calls[0]?.init.body))).toEqual({ role: "admin", role_id: null });
    vi.unstubAllGlobals();
  });

  it("空间改名带 If-Match 与幂等键", async () => {
    const calls = capture();
    await updateWorkspace({ baseUrl: "", token: "t" }, "ws-1", { name: "新名字" }, 3);

    expect(headers(calls[0]!.init)["If-Match"]).toBe("3");
    expect(headers(calls[0]!.init)["Idempotency-Key"]).toBeTruthy();
    vi.unstubAllGlobals();
  });

  it("邀请走 /invitations，生成分享链接时不带邮箱", async () => {
    const calls = capture();
    await createInvitation({ baseUrl: "", token: "t" }, "ws-1", "member");

    expect(calls[0]?.url).toContain("/api/v1/workspaces/ws-1/invitations");
    expect(JSON.parse(String(calls[0]?.init.body))).toEqual({ role: "member" });
    vi.unstubAllGlobals();
  });

  it("邀请预览走匿名接口且不携带令牌", async () => {
    const calls = capture();
    await previewInvitation({ baseUrl: "https://t.example", token: "secret-token" }, "ts_inv_abc");

    expect(calls[0]?.url).toBe("https://t.example/api/v1/auth/invitations/preview?token=ts_inv_abc");
    expect(headers(calls[0]!.init).Authorization).toBeUndefined();
    vi.unstubAllGlobals();
  });

  it("个人偏好走 PATCH /me", async () => {
    const calls = capture();
    await updateMe({ baseUrl: "", token: "t" }, { locale: "zh-CN" });

    expect(calls[0]?.url).toBe("/api/v1/me");
    expect(calls[0]?.init.method).toBe("PATCH");
    vi.unstubAllGlobals();
  });

  it("匿名端点不带令牌，失败按契约错误抛 ApiFailure", async () => {
    const calls: RequestInit[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (_input: RequestInfo | URL, init?: RequestInit) => {
        calls.push(init ?? {});
        return new Response(
          JSON.stringify({
            error: {
              code: "invalid_credentials",
              message_key: "error.invalid_credentials",
              schema_version: "v1",
              retryable: false,
              details: { reason: "password_mismatch" },
            },
          }),
          { status: 401, headers: { "Content-Type": "application/json" } },
        );
      }),
    );

    await expect(
      request({ baseUrl: "", token: "secret-token" }, "/api/v1/auth/login", { method: "POST", body: {}, anonymous: true }),
    ).rejects.toMatchObject({ code: "invalid_credentials" });

    expect((calls[0]?.headers as Record<string, string>).Authorization).toBeUndefined();
    expect((calls[0]?.headers as Record<string, string>)["Idempotency-Key"]).toBeTruthy();
    vi.unstubAllGlobals();
  });

  it("平台错误保留 details 供界面按 reason 解释", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => new Response(
        JSON.stringify({
          error: {
            code: "invitation_invalid",
            message_key: "error.invitation_invalid",
            schema_version: "v1",
            retryable: false,
            details: { reason: "email_mismatch" },
          },
        }),
        { status: 410, headers: { "Content-Type": "application/json" } },
      )),
    );

    const error = await request({ baseUrl: "", token: "t" }, "/api/v1/auth/invitations/accept", {
      method: "POST",
      body: { token: "x" },
    }).catch((value: unknown) => value);

    expect(error).toBeInstanceOf(ApiFailure);
    expect((error as ApiFailure).details.reason).toBe("email_mismatch");
    vi.unstubAllGlobals();
  });
});

