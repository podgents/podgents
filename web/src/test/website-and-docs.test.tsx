import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";

import { App } from "@/App";
import { DocsPage } from "@/pages/DocsPage";
import { HomePage } from "@/pages/HomePage";
import { ToastProvider } from "@/components/ui/toast";
import type { Plane } from "@/hooks/useControlPlane";
import type { Meta } from "@/lib/api";
import { I18nProvider } from "@/lib/i18n";
import { parseRoute } from "@/lib/router";
import { SessionProvider } from "@/lib/session";
import { PreferencesProvider } from "@/providers/preferences";

const BASE_META: Meta = {
  version: "0.1.0.0",
  product: "podgents",
  api_version: "v1",
  schema_version: "v1",
  instance_mode: "self_hosted",
  locales: ["zh-CN", "en"],
  default_locale: "en",
  features: { password_login: true, github_login: false, forgot_password: true },
  support: { min_daemon_version: "0.1.0", min_web_version: "0.1.0", min_kubernetes_version: "1.27" },
  limits: {
    run_retry_max_attempts: 5,
    run_heartbeat_timeout_seconds: 45,
    event_stream_heartbeat_seconds: 20,
    run_context_budget_tokens: 12000,
    result_submit_window_hours: 24,
    log_retention_days: 14,
    metrics_sample_interval_seconds: 15,
    event_replay_max: 2000,
    max_upload_bytes: 67108864,
  },
};

function makePlane(meta: Meta = BASE_META): Plane {
  return {
    config: { baseUrl: "" },
    meta: { meta, loading: false, failure: null, reload: () => {} },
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
    connect: async () => undefined,
    reset: () => {},
  } as unknown as Plane;
}

afterEach(() => {
  cleanup();
  delete (window as Window & { podgentsDesktop?: unknown }).podgentsDesktop;
  window.history.replaceState(null, "", "/");
  vi.unstubAllGlobals();
});

function renderWithProviders(ui: React.ReactNode, preferred: "zh-CN" | "en" = "en") {
  return render(
    <PreferencesProvider>
      <I18nProvider available={["zh-CN", "en"]} preferred={preferred}>
        <ToastProvider>
          <SessionProvider baseUrl="">{ui}</SessionProvider>
        </ToastProvider>
      </I18nProvider>
    </PreferencesProvider>,
  );
}

describe("Website and docs routing", () => {
  it("maps root to home and /docs to docs with optional slug", () => {
    expect(parseRoute("https://podgents.com/")).toEqual({ name: "home" });
    expect(parseRoute("https://podgents.com/#/")).toEqual({ name: "home" });
    expect(parseRoute("https://podgents.com/login")).toEqual({ name: "login" });
    expect(parseRoute("https://podgents.com/#/login")).toEqual({ name: "login" });
    expect(parseRoute("https://podgents.com/docs")).toEqual({ name: "docs", slug: null });
    expect(parseRoute("https://podgents.com/docs/quickstart")).toEqual({ name: "docs", slug: "quickstart" });
    expect(parseRoute("https://podgents.com/#/docs/self-hosting")).toEqual({ name: "docs", slug: "self-hosting" });
    expect(parseRoute("https://podgents.com/docs/quickstart#/")).toEqual({ name: "home" });
  });
});

describe("HomePage and ICP footer", () => {
  it("displays ICP filing link when configured in meta and omits it when empty", () => {
    const withIcp: Meta = {
      ...BASE_META,
      icp_number: "浙ICP备2026000001号-1",
      icp_url: "https://beian.miit.gov.cn/",
    };
    const { unmount } = renderWithProviders(<HomePage plane={makePlane(withIcp)} />, "zh-CN");

    const icpLink = screen.getByTestId("site-icp-link") as HTMLAnchorElement;
    expect(icpLink.textContent).toBe("浙ICP备2026000001号-1");
    expect(icpLink.href).toBe("https://beian.miit.gov.cn/");
    expect(screen.getAllByText("official@podgents.com").length).toBeGreaterThan(0);

    unmount();

    renderWithProviders(<HomePage plane={makePlane()} />, "en");
    expect(screen.queryByTestId("site-icp-link")).toBeNull();
  });

  it("supports interactive elevation approval, live console switching, failover simulation, and runtime filtering", () => {
    renderWithProviders(<HomePage plane={makePlane()} />, "en");

    fireEvent.click(screen.getByRole("button", { name: /Approve/i }));
    expect(screen.getByText(/Multi-cluster rollout live/i)).toBeTruthy();

    fireEvent.click(screen.getByRole("tab", { name: "Live Console" }));
    expect(screen.getByText(/Payments · Production/i)).toBeTruthy();

    fireEvent.click(screen.getByRole("button", { name: "Simulate Limit" }));
    expect(screen.getByText(/Failover active/i)).toBeTruthy();

    fireEvent.click(screen.getByRole("button", { name: "Simulate Rollback to v14" }));
    expect(screen.getByText(/commit 6e204b1/i)).toBeTruthy();

    fireEvent.click(screen.getByRole("button", { name: "Open command playground" }));
    expect(screen.getByRole("dialog", { name: "PodGents Command Playground" })).toBeTruthy();
    fireEvent.keyDown(window, { key: "Escape" });
    expect(screen.queryByRole("dialog", { name: "PodGents Command Playground" })).toBeNull();

    const runtimesSection = document.getElementById("runtimes") as HTMLElement;
    fireEvent.click(within(runtimesSection).getByRole("button", { name: "ACP v1" }));
    expect(within(runtimesSection).getByText("Gemini CLI")).toBeTruthy();
    expect(within(runtimesSection).queryByText("Claude Code")).toBeNull();
  });

  it("renders dedicated licensing tiers and interactive FAQ accordion", () => {
    renderWithProviders(<HomePage plane={makePlane()} />, "zh-CN");

    const licenseSection = document.getElementById("license") as HTMLElement;
    expect(licenseSection).toBeTruthy();
    expect(within(licenseSection).getByText("个人使用")).toBeTruthy();
    expect(within(licenseSection).getByText("组织内部使用")).toBeTruthy();
    expect(within(licenseSection).getByText("商业化使用")).toBeTruthy();

    const secondQuestion = within(licenseSection).getByRole("button", {
      name: /哪些使用方式属于“商用”并需要获取官方授权/,
    });
    expect(secondQuestion.getAttribute("aria-expanded")).toBe("false");
    fireEvent.click(secondQuestion);
    expect(secondQuestion.getAttribute("aria-expanded")).toBe("true");
    expect(within(licenseSection).getByText(/严禁未经授权|以下三种情形需提前获取书面商业授权/)).toBeTruthy();
  });
});

describe("DocsPage", () => {
  it("renders requested bilingual doc and table of contents", () => {
    renderWithProviders(<DocsPage plane={makePlane()} slug="self-hosting" />, "zh-CN");
    expect(screen.getByRole("heading", { level: 1, name: "自部署、反向代理与 ICP 配置" })).toBeTruthy();
    expect(screen.getAllByText("官网 ICP 备案配置").length).toBeGreaterThan(0);
  });

  it("renders licensing doc page in both locales", () => {
    const { unmount } = renderWithProviders(<DocsPage plane={makePlane()} slug="licensing" />, "zh-CN");
    expect(screen.getByRole("heading", { level: 1, name: "许可协议与商业授权" })).toBeTruthy();
    expect(screen.getAllByText("授权边界一览").length).toBeGreaterThan(0);
    unmount();

    renderWithProviders(<DocsPage plane={makePlane()} slug="licensing" />, "en");
    expect(screen.getByRole("heading", { level: 1, name: "License & Commercial Licensing" })).toBeTruthy();
    expect(screen.getAllByText("Usage Matrix").length).toBeGreaterThan(0);
  });
});

describe("Desktop skips website root", () => {
  it("renders LoginPage instead of HomePage when running inside the desktop shell", async () => {
    (window as Window & { podgentsDesktop?: unknown }).podgentsDesktop = {
      version: "0.1.2-8",
      platform: "darwin",
      checkForUpdates: async () => undefined,
    };

    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.endsWith("/api/v1/meta")) {
        return new Response(JSON.stringify(BASE_META), { status: 200, headers: { "Content-Type": "application/json" } });
      }
      if (url.endsWith("/auth/login/providers")) {
        return new Response(JSON.stringify({ providers: ["password"], forgot_password: true, registration: true, oauth: [] }), {
          status: 200,
          headers: { "Content-Type": "application/json" },
        });
      }
      return new Response(
        JSON.stringify({ error: { code: "unauthorized", message_key: "error.unauthorized", schema_version: "v1", retryable: false, details: {} } }),
        { status: 401, headers: { "Content-Type": "application/json" } },
      );
    });
    vi.stubGlobal("fetch", fetchMock);
    window.history.replaceState(null, "", "/");

    render(<App />);

    await waitFor(() => {
      expect(screen.getByLabelText(/Email|邮箱/)).toBeTruthy();
    });
    expect(document.getElementById("runtimes")).toBeNull();
    expect(screen.queryByText(/Fix together, approve once/i)).toBeNull();
  });
});
