import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";

import { App } from "@/App";
import { ToastProvider } from "@/components/ui/toast";
import type { Plane } from "@/hooks/useControlPlane";
import { fetchMeta, request, type Meta } from "@/lib/api";
import { ApiFailure } from "@/lib/errors";
import { I18nProvider } from "@/lib/i18n";
import { resetSharedReads } from "@/lib/resourceCache";
import { SessionProvider } from "@/lib/session";
import { LoginPage } from "@/pages/LoginPage";
import { RegisterPage } from "@/pages/RegisterPage";
import { PreferencesProvider } from "@/providers/preferences";

const META: Meta = {
  version: "0.1.0",
  product: "podgents",
  api_version: "v1",
  schema_version: "v1",
  instance_mode: "self_hosted",
  locales: ["zh-CN", "en"],
  default_locale: "en",
  features: { password_login: true, github_login: false, forgot_password: true },
  support: { min_daemon_version: "1.0.0", min_web_version: "1.0.0", min_kubernetes_version: "1.27" },
  limits: {
    run_retry_max_attempts: 5,
    run_heartbeat_timeout_seconds: 45,
    event_stream_heartbeat_seconds: 15,
    run_context_budget_tokens: 200000,
    result_submit_window_hours: 24,
    log_retention_days: 14,
    metrics_sample_interval_seconds: 15,
    event_replay_max: 100,
    max_upload_bytes: 67108864,
  },
};

function makePlane(overrides: Partial<Plane> = {}): Plane {
  return {
    config: { baseUrl: "" },
    meta: { meta: META, loading: false, failure: null, reload: vi.fn() },
    stream: {
      status: "idle",
      events: [],
      cursor: 0,
      heartbeatAt: null,
      resetReason: null,
      failure: null,
      attempts: 0,
      retry: vi.fn(),
    },
    baseUrl: "",
    connect: vi.fn(async () => {}),
    reset: vi.fn(),
    ...overrides,
  };
}

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

function htmlFallback(status = 200): Response {
  return new Response("<!doctype html><html><body><div id='root'></div></body></html>", {
    status,
    headers: { "Content-Type": "text/html" },
  });
}

beforeEach(() => {
  resetSharedReads();
  window.localStorage.clear();
  window.localStorage.setItem("podgents.locale", "zh-CN");
  window.sessionStorage.clear();
  window.history.replaceState(null, "", "/");
});

afterEach(() => {
  vi.unstubAllGlobals();
  delete (window as Window & { podgentsDesktop?: unknown }).podgentsDesktop;
});

describe("API 不可用与静态回退识别", () => {
  it("当 /api/v1/meta 返回 HTML 或 404/503 时映射为 unavailable", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => htmlFallback(200)));
    await expect(fetchMeta({ baseUrl: "" })).rejects.toMatchObject({
      name: "ApiFailure",
      code: "unavailable",
    });

    vi.stubGlobal("fetch", vi.fn(async () => htmlFallback(404)));
    await expect(fetchMeta({ baseUrl: "" })).rejects.toMatchObject({
      name: "ApiFailure",
      code: "unavailable",
    });

    vi.stubGlobal("fetch", vi.fn(async () => new Response("bad gateway", { status: 502 })));
    await expect(fetchMeta({ baseUrl: "" })).rejects.toMatchObject({
      name: "ApiFailure",
      code: "unavailable",
    });

    vi.stubGlobal("fetch", vi.fn(async () => htmlFallback(200)));
    await expect(request({ baseUrl: "" }, "/api/v1/auth/session")).rejects.toBeInstanceOf(ApiFailure);
    await expect(request({ baseUrl: "" }, "/api/v1/auth/session")).rejects.toMatchObject({ code: "unavailable" });
  });
});

describe("已登录访问首页跳转工作空间", () => {
  it("未登录访问首页显示官网", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL) => {
        const url = String(input);
        if (url.endsWith("/api/v1/meta")) return json(META);
        return json({});
      }),
    );

    render(<App />);
    expect(await screen.findByTestId("hero-showcase")).toBeInTheDocument();
  });

  it("已登录访问首页默认进入工作空间而不是官网", async () => {
    window.localStorage.setItem("podgents.sessionToken", "valid-token");
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL) => {
        const url = String(input);
        if (url.endsWith("/api/v1/meta")) return json(META);
        if (url.endsWith("/api/v1/auth/session")) {
          return json({
            user: {
              id: "u1",
              email: "chen@example.com",
              display_name: "陈鹏",
              locale: "zh-CN",
              timezone: "Asia/Shanghai",
            },
            workspaces: [{ id: "ws-1", name: "PodGents 研发", role: "superadmin", permissions: ["collab.topic.message"] }],
          });
        }
        if (url.includes("/topics")) return json([]);
        if (url.includes("/events/stream")) return new Response("", { status: 200, headers: { "Content-Type": "text/event-stream" } });
        return json([]);
      }),
    );

    render(<App />);

    await waitFor(() => expect(window.location.hash).toBe("#/topics"));
    expect(screen.queryByTestId("hero-showcase")).toBeNull();
  });

  it("已登录但暂无工作空间时访问首页进入创建工作空间", async () => {
    window.localStorage.setItem("podgents.sessionToken", "valid-token");
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL) => {
        const url = String(input);
        if (url.endsWith("/api/v1/meta")) return json(META);
        if (url.endsWith("/api/v1/auth/session")) {
          return json({
            user: {
              id: "u1",
              email: "chen@example.com",
              display_name: "陈鹏",
              locale: "zh-CN",
              timezone: "Asia/Shanghai",
            },
            workspaces: [],
          });
        }
        return json({});
      }),
    );

    render(<App />);

    expect(await screen.findByLabelText("名称")).toBeInTheDocument();
    expect(screen.queryByTestId("hero-showcase")).toBeNull();
  });
});

describe("服务端未就绪或无实例时展示联系我们", () => {
  it("网页端无服务端实例时访问登录与注册均展示联系我们入口而非异常错误", async () => {
    window.location.hash = "#/login";
    vi.stubGlobal("fetch", vi.fn(async () => htmlFallback(200)));

    render(<App />);

    const contactPage = await screen.findByTestId("server-contact-page");
    expect(contactPage).toBeInTheDocument();
    expect(screen.getByTestId("contact-section")).toBeInTheDocument();
    expect(screen.getAllByText("info@podgents.com").length).toBeGreaterThanOrEqual(1);
    expect(screen.getByText("7 个工作日内响应")).toBeInTheDocument();
    expect(screen.queryByText("服务暂不可用")).toBeNull();
    expect(screen.queryByLabelText("密码")).toBeNull();
  });

  it("服务端未就绪后恢复时点击重试可进入登录", async () => {
    window.location.hash = "#/login";
    let ready = false;
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL) => {
        const url = String(input);
        if (!ready) return new Response("starting", { status: 503 });
        if (url.endsWith("/api/v1/meta")) return json(META);
        if (url.endsWith("/api/v1/auth/login/providers")) {
          return json({ providers: ["password"], forgot_password: false, registration: false, oauth: [] });
        }
        return json({});
      }),
    );

    render(<App />);
    expect(await screen.findByTestId("server-contact-page")).toBeInTheDocument();

    ready = true;
    fireEvent.click(screen.getByRole("button", { name: "重试" }));

    expect(await screen.findByLabelText("邮箱")).toBeInTheDocument();
    expect(screen.queryByTestId("server-contact-page")).toBeNull();
  });

  it("会话恢复遇到服务端未就绪时展示联系我们而非报错屏", async () => {
    window.localStorage.setItem("podgents.sessionToken", "saved-token");
    window.location.hash = "#/topics";
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL) => {
        const url = String(input);
        if (url.endsWith("/api/v1/meta")) return json(META);
        if (url.endsWith("/api/v1/auth/session")) return new Response("unavailable", { status: 503 });
        return json({});
      }),
    );

    render(<App />);

    expect(await screen.findByTestId("server-contact-page")).toBeInTheDocument();
    expect(screen.queryByText("服务暂不可用")).toBeNull();
  });

  it("独立渲染 LoginPage 和 RegisterPage 且实例不可用时展示联系我们", () => {
    const unavailablePlane = makePlane({
      meta: {
        meta: null,
        loading: false,
        failure: new ApiFailure({ code: "unavailable", message_key: "error.unavailable", retryable: true, schema_version: "v1" }),
        reload: vi.fn(),
      },
    });

    const view = render(
      <PreferencesProvider>
        <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
          <ToastProvider>
            <SessionProvider baseUrl="">
              <LoginPage plane={unavailablePlane} />
            </SessionProvider>
          </ToastProvider>
        </I18nProvider>
      </PreferencesProvider>,
    );
    expect(screen.getByTestId("server-contact-page")).toBeInTheDocument();
    expect(screen.queryByText("无法读取实例信息，登录方式暂时不可用。")).toBeNull();

    view.rerender(
      <PreferencesProvider>
        <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
          <ToastProvider>
            <SessionProvider baseUrl="">
              <RegisterPage plane={unavailablePlane} />
            </SessionProvider>
          </ToastProvider>
        </I18nProvider>
      </PreferencesProvider>,
    );
    expect(screen.getByTestId("server-contact-page")).toBeInTheDocument();
  });
});
