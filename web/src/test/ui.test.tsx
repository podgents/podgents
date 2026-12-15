import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { useState } from "react";

import { Modal } from "@/components/ui/modal";
import { ToastProvider } from "@/components/ui/toast";
import { I18nProvider } from "@/lib/i18n";
import { SessionProvider } from "@/lib/session";
import { LoginPage } from "@/pages/LoginPage";
import { RegisterPage } from "@/pages/RegisterPage";
import { ResetPasswordPage } from "@/pages/ResetPasswordPage";
import { PreferencesProvider } from "@/providers/preferences";
import type { Plane } from "@/hooks/useControlPlane";
import type { Meta } from "@/lib/api";

/**
 * UI behavior:
 * - Overlays can be closed by keyboard and return focus to the trigger.
 * - Failed login preserves entered values and shows a stable error code inline.
 * - Password recovery is offered based on instance capabilities; if email is not configured, state that instead of claiming the message was sent.
 */

export const META: Meta = {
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

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
}

function failure(code: string, messageKey: string, details: Record<string, unknown> = {}, status = 400): Response {
  return json(
    {
      error: {
        code,
        message_key: messageKey,
        schema_version: "v1",
        retryable: false,
        details,
      },
    },
    status,
  );
}

export function fakePlane(overrides: Partial<Plane> = {}): Plane {
  return {
    config: { baseUrl: "" },
    meta: { meta: META, loading: false, failure: null, reload: () => {} },
    stream: {
      status: "idle",
      events: [],
      cursor: 0,
      heartbeatAt: null,
      resetReason: null,
      failure: null,
      attempts: 0,
      retry: () => {},
    },
    baseUrl: "",
    connect: async () => META,
    reset: () => {},
    ...overrides,
  } as Plane;
}

function renderLogin(plane: Plane = fakePlane()) {
  return render(
    <PreferencesProvider>
      <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
        <ToastProvider>
          <SessionProvider baseUrl="">
            <LoginPage plane={plane} />
          </SessionProvider>
        </ToastProvider>
      </I18nProvider>
    </PreferencesProvider>,
  );
}

describe("浮层可访问性", () => {
  function Harness() {
    const [open, setOpen] = useState(false);
    return (
      <div>
        <button type="button" onClick={() => setOpen(true)}>
          打开
        </button>
        <Modal open={open} onClose={() => setOpen(false)} title="邀请成员" footer={<button type="button">提交</button>}>
          <input aria-label="邮箱" />
        </Modal>
      </div>
    );
  }

  function renderHarness() {
    return render(
      <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
        <Harness />
      </I18nProvider>,
    );
  }

  it("打开后焦点进入浮层，Esc 关闭并归还焦点", async () => {
    renderHarness();
    const trigger = screen.getByRole("button", { name: "打开" });
    trigger.focus();
    fireEvent.click(trigger);

    const dialog = await screen.findByRole("dialog");
    await waitFor(() => expect(dialog.contains(document.activeElement)).toBe(true));

    fireEvent.keyDown(document, { key: "Escape" });
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(document.activeElement).toBe(trigger);
  });

  it("Tab 在浮层内循环，不会跑到背景", async () => {
    renderHarness();
    fireEvent.click(screen.getByRole("button", { name: "打开" }));
    const dialog = await screen.findByRole("dialog");
    await waitFor(() => expect(dialog.contains(document.activeElement)).toBe(true));

    const focusables = [...dialog.querySelectorAll<HTMLElement>("input, button")];
    const last = focusables[focusables.length - 1] as HTMLElement;
    last.focus();
    fireEvent.keyDown(document, { key: "Tab" });
    expect(dialog.contains(document.activeElement)).toBe(true);
  });
});

describe("登录失败保留输入", () => {
  it("显示稳定错误码，邮箱和密码不丢失", async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.endsWith("/auth/login/providers")) {
        return json({ providers: ["password"], forgot_password: true, registration: true, oauth: [] });
      }
      if (url.endsWith("/auth/login")) {
        return failure("invalid_credentials", "error.invalid_credentials", { reason: "password_mismatch" }, 401);
      }
      if (url.endsWith("/auth/session")) {
        return failure("unauthorized", "error.unauthorized", {}, 401);
      }
      return json({});
    });
    vi.stubGlobal("fetch", fetchMock);

    renderLogin();

    const email = screen.getByLabelText("邮箱") as HTMLInputElement;
    const password = screen.getByLabelText("密码") as HTMLInputElement;
    fireEvent.change(email, { target: { value: "lin@example.com" } });
    fireEvent.change(password, { target: { value: "secret-value" } });

    fireEvent.click(screen.getAllByRole("button", { name: "登录" })[0] as HTMLElement);

    const alert = await screen.findByRole("alert");
    expect(alert.textContent).toContain("邮箱或密码不正确");
    expect(alert.textContent).toContain("invalid_credentials");

    expect((screen.getByLabelText("邮箱") as HTMLInputElement).value).toBe("lin@example.com");
    expect((screen.getByLabelText("密码") as HTMLInputElement).value).toBe("secret-value");

    vi.unstubAllGlobals();
  });
});

describe("邮箱验证码登录", () => {
  it("发送验证码后用验证码建立会话", async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url.endsWith("/auth/login/providers")) {
        return json({ providers: ["password", "email"], forgot_password: true, registration: true, oauth: [] });
      }
      if (url.endsWith("/auth/email/code")) {
        return json({ accepted: true, expires_in_seconds: 600, resend_after_seconds: 60 }, 202);
      }
      if (url.endsWith("/auth/login")) {
        expect(JSON.parse(String(init?.body)).provider).toBe("email");
        return json({
          token: "ts_sess_code",
          expires_at: "2099-01-01T00:00:00Z",
          user: { id: "u1", email: "lin@example.com", display_name: "lin", locale: "zh-CN", timezone: "UTC" },
        });
      }
      if (url.endsWith("/auth/session")) {
        return json({
          user: { id: "u1", email: "lin@example.com", display_name: "lin", locale: "zh-CN", timezone: "UTC" },
          workspaces: [],
        });
      }
      return json({});
    });
    vi.stubGlobal("fetch", fetchMock);

    renderLogin();
    fireEvent.click(await screen.findByRole("radio", { name: "验证码" }));
    fireEvent.change(screen.getByLabelText("邮箱"), { target: { value: "lin@example.com" } });
    fireEvent.click(screen.getByRole("button", { name: "发送验证码" }));

    await waitFor(() => expect(screen.getByText(/验证码已发送/)).toBeTruthy());
    fireEvent.change(screen.getByLabelText("验证码"), { target: { value: "123456" } });
    fireEvent.click(screen.getByRole("button", { name: "登录 / 注册" }));

    await waitFor(() => {
      const loginCall = fetchMock.mock.calls.find(([input]) => String(input).endsWith("/auth/login"));
      expect(loginCall).toBeTruthy();
      expect(JSON.parse(String(loginCall?.[1]?.body)).code).toBe("123456");
    });
    vi.unstubAllGlobals();
  });

  it("实例启用 Google 时显示入口", async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.endsWith("/auth/login/providers")) {
        return json({
          providers: ["password", "google"],
          forgot_password: true,
          registration: true,
          oauth: [{
            provider: "google",
            authorize_url: "https://accounts.google.com/o/oauth2/v2/auth",
            client_id: "client-id",
            scopes: ["openid", "email", "profile"],
            redirect_path: "/login/oauth/google",
          }],
        });
      }
      if (url.endsWith("/auth/session")) {
        return failure("unauthorized", "error.unauthorized", {}, 401);
      }
      return json({});
    });
    vi.stubGlobal("fetch", fetchMock);

    renderLogin();
    expect(await screen.findByRole("button", { name: "Google" })).toBeTruthy();
    vi.unstubAllGlobals();
  });
});

describe("找回密码", () => {
  it("邮件通道可用时显示已受理，不透露邮箱是否存在", async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.endsWith("/auth/login/providers")) {
        return json({ providers: ["password"], forgot_password: true, registration: true, oauth: [] });
      }
      if (url.endsWith("/auth/password/forgot")) return json({ accepted: true }, 202);
      if (url.endsWith("/auth/session")) {
        return failure("unauthorized", "error.unauthorized", {}, 401);
      }
      return json({});
    });
    vi.stubGlobal("fetch", fetchMock);

    renderLogin();
    fireEvent.click(await screen.findByRole("button", { name: "忘记密码？" }));
    const dialog = await screen.findByRole("dialog");
    fireEvent.change(within(dialog).getByLabelText("邮箱"), { target: { value: "lin@example.com" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "发送链接" }));

    await waitFor(() => expect(within(dialog).getByText(/重置链接已发送/)).toBeTruthy());
    vi.unstubAllGlobals();
  });

  it("实例未配置邮件通道时如实说明，不显示已发送", async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.endsWith("/auth/login/providers")) {
        return json({ providers: ["password"], forgot_password: true, registration: true, oauth: [] });
      }
      if (url.endsWith("/auth/password/forgot")) {
        return failure("unsupported", "error.unsupported", { reason: "email_not_configured", operation_id: "POST /api/v1/auth/password/forgot" }, 422);
      }
      if (url.endsWith("/auth/session")) {
        return failure("unauthorized", "error.unauthorized", {}, 401);
      }
      return json({});
    });
    vi.stubGlobal("fetch", fetchMock);

    renderLogin();
    fireEvent.click(await screen.findByRole("button", { name: "忘记密码？" }));
    const dialog = await screen.findByRole("dialog");
    fireEvent.change(within(dialog).getByLabelText("邮箱"), { target: { value: "lin@example.com" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "发送链接" }));

    await waitFor(() => expect(within(dialog).getByText(/未配置邮件通道/)).toBeTruthy());
    expect(within(dialog).queryByText(/重置链接已发送/)).toBeNull();
    vi.unstubAllGlobals();
  });
});


describe("桌面端入口", () => {
  it("实例提供下载地址时在登录页显示入口并打开下载弹窗", async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.endsWith("/auth/login/providers")) {
        return json({ providers: ["password"], forgot_password: true, registration: true, oauth: [] });
      }
      if (url.endsWith("/api/v1/desktop/release")) {
        return json({
          version: "0.1.0-6",
          source: "github",
          repo: "podgents/podgents",
          packages: [
            {
              platform: "windows",
              arch: "x64",
              format: "exe",
              filename: "PodGents-0.1.0-6-win-x64.exe",
              size: 145693612,
              download_url: "https://github.com/podgents/podgents/releases/download/v0.1.0.6/PodGents-0.1.0-6-win-x64.exe",
            },
          ],
          macos_command: "git clone https://github.com/podgents/podgents.git\ncd podgents\n./scripts/update-desktop.sh --no-pull",
        });
      }
      return json({});
    });
    vi.stubGlobal("fetch", fetchMock);
    try {
      const meta: Meta = { ...META, desktop_download_url: "https://github.com/podgents/podgents/releases" };
      renderLogin(fakePlane({ meta: { meta, loading: false, failure: null, reload: () => {} } }));
      const trigger = screen.getByRole("button", { name: "下载桌面端" });
      fireEvent.click(trigger);
      const dialog = await screen.findByRole("dialog");
      expect(within(dialog).getByText("Windows")).toBeTruthy();
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it("桌面端内显示版本而不是下载入口", () => {
    const bridge = { version: "0.1.0", platform: "darwin", checkForUpdates: async () => {} };
    (window as Window & { podgentsDesktop?: typeof bridge }).podgentsDesktop = bridge;
    try {
      renderLogin();
      expect(screen.getByText("桌面端 v0.1.0")).toBeTruthy();
      expect(screen.queryByRole("button", { name: "下载桌面端" })).toBeNull();
    } finally {
      delete (window as Window & { podgentsDesktop?: typeof bridge }).podgentsDesktop;
    }
  });
});

describe("认证页表单交互", () => {
  it("密码输入框支持切换明文可见性", () => {
    renderLogin();
    const input = screen.getByLabelText("密码") as HTMLInputElement;
    expect(input.type).toBe("password");
    const toggle = screen.getByRole("button", { name: "显示密码" });
    fireEvent.click(toggle);
    expect(input.type).toBe("text");
    expect(screen.getByRole("button", { name: "隐藏密码" })).toHaveAttribute("aria-pressed", "true");
  });

  it("注册页支持密码与验证码切换及输入校验", async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.endsWith("/auth/login/providers")) {
        return json({ providers: ["password", "email"], forgot_password: true, registration: true, oauth: [] });
      }
      return json({});
    });
    vi.stubGlobal("fetch", fetchMock);

    render(
      <PreferencesProvider>
        <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
          <ToastProvider>
            <SessionProvider baseUrl="">
              <RegisterPage plane={fakePlane()} />
            </SessionProvider>
          </ToastProvider>
        </I18nProvider>
      </PreferencesProvider>,
    );

    fireEvent.click(await screen.findByRole("radio", { name: "验证码" }));
    expect(screen.getByRole("button", { name: "发送验证码" })).toBeInTheDocument();

    fireEvent.click(screen.getByRole("radio", { name: "密码" }));
    fireEvent.click(screen.getByRole("button", { name: "创建账号" }));
    expect(await screen.findByText("请填写工作空间名称。")).toBeInTheDocument();
    vi.unstubAllGlobals();
  });

  it("重置密码页校验两次密码一致", async () => {
    render(
      <PreferencesProvider>
        <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
          <ToastProvider>
            <SessionProvider baseUrl="">
              <ResetPasswordPage baseUrl="" token="reset-token-1" />
            </SessionProvider>
          </ToastProvider>
        </I18nProvider>
      </PreferencesProvider>,
    );

    fireEvent.change(screen.getByLabelText("新密码"), { target: { value: "password-123" } });
    fireEvent.change(screen.getByLabelText("确认新密码"), { target: { value: "password-456" } });
    fireEvent.click(screen.getByRole("button", { name: "保存新密码" }));
    expect(await screen.findByText("两次输入的密码不一致。")).toBeInTheDocument();
  });
});
