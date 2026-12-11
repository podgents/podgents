import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { AgentIntegrationsPane } from "@/components/agents/AgentIntegrationsPane";
import { FeishuIntegrationModal } from "@/components/agents/FeishuIntegrationModal";
import { encodeQrMatrix, QrCodeSvg } from "@/components/integrations/QrCodeSvg";
import { FeishuPushCard } from "@/components/settings/FeishuPushCard";
import { ToastProvider } from "@/components/ui/toast";
import type { Agent } from "@/lib/catalog";
import { I18nProvider } from "@/lib/i18n";
import { parseRoute } from "@/lib/router";
import { SessionProvider } from "@/lib/session";
import { IntegrationBindPage } from "@/pages/IntegrationBindPage";
import { PreferencesProvider } from "@/providers/preferences";

const WORKSPACE_ID = "ws-intg-1";
const AGENT_ID = "agent-intg-1";

function jsonResponse(body: unknown, status = 200) {
  return new Response(status === 204 ? null : JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

function makeAgent(): Agent {
  return {
    id: AGENT_ID,
    name: "Ops Companion",
    visibility: "public",
    public: true,
    enabled: true,
    config_version: 1,
    runtime_kind: "machine",
    machine_id: "m-1",
    tool: "claude-code",
    model: "claude-sonnet-4-5",
    thinking_level: "",
    fast_mode: false,
    launch_args: [],
    role_prompt: "Platform SRE",
    work_dir: "",
    my_permission_points: [],
    grantable_permission_points: [],
    can_use: true,
    skills: [],
    runtime_skills: [],
    mcp_servers: [],
    variables: [],
    avatar: "",
    created_by: "u-1",
    created_at: "2026-12-10T00:00:00Z",
    updated_at: "2026-12-10T00:00:00Z",
  };
}

function wrapWithProviders(ui: React.ReactNode) {
  window.localStorage.setItem("podgents.sessionToken", "tok-test");
  window.localStorage.setItem("podgents.workspaceId", WORKSPACE_ID);
  return render(
    <PreferencesProvider>
      <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
        <ToastProvider>
          <SessionProvider baseUrl="http://localhost">{ui}</SessionProvider>
        </ToastProvider>
      </I18nProvider>
    </PreferencesProvider>,
  );
}

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  window.localStorage.clear();
});

describe("QR encoder and routing", () => {
  it("encodes valid ISO/IEC 18004 matrix with finder patterns and renders SVG", () => {
    const url = "https://accounts.feishu.cn/oauth/v1/app/registration?code=dev_1234567890";
    const matrix = encodeQrMatrix(url);
    expect(matrix.length).toBeGreaterThanOrEqual(29);
    // Top-left finder pattern outer dark border & center 3x3 dark block.
    expect(matrix[0]?.[0]).toBe(true);
    expect(matrix[0]?.[6]).toBe(true);
    expect(matrix[6]?.[0]).toBe(true);
    expect(matrix[3]?.[3]).toBe(true);
    expect(matrix[1]?.[1]).toBe(false);

    const { container } = render(<QrCodeSvg value={url} size={180} label="Feishu QR" />);
    const svg = container.querySelector("svg");
    expect(svg).not.toBeNull();
    expect(svg?.querySelector("path")?.getAttribute("d")).toBeTruthy();
  });

  it("parses Feishu account bind route from hash and plain path", () => {
    expect(parseRoute("https://podgents.test/#/integrations/feishu/bind?token=tok_abc")).toEqual({
      name: "integration-bind",
      provider: "feishu",
      token: "tok_abc",
    });
    expect(parseRoute("https://podgents.test/integrations/feishu/bind?token=tok_xyz")).toEqual({
      name: "integration-bind",
      provider: "feishu",
      token: "tok_xyz",
    });
  });
});

describe("AgentIntegrationsPane", () => {
  it("renders connected Feishu integration and extensible provider catalog", async () => {
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
      if (url.includes("/auth/session")) {
        return jsonResponse({
          user: { id: "u-1", email: "owner@test.dev", display_name: "Owner", locale: "zh-CN", timezone: "Asia/Shanghai" },
          workspaces: [{ id: WORKSPACE_ID, name: "Lab", role: "superadmin", permissions: ["workspace.agent.manage_any"] }],
        });
      }
      if (url.endsWith(`/agents/${AGENT_ID}/integrations`)) {
        return jsonResponse({
          items: [
            {
              id: "intg-1",
              workspace_id: WORKSPACE_ID,
              agent_id: AGENT_ID,
              provider: "feishu",
              name: "运维飞书机器人",
              enabled: true,
              connection_mode: "websocket",
              config: { region: "feishu", app_id: "cli_123" },
              secret_configured: true,
              secret_version: 1,
              secret_fields: ["app_secret"],
              external_name: "PodGents Ops Bot",
              status: "connected",
              inbound_count: 14,
              outbound_count: 11,
              thread_count: 3,
              version: 1,
              created_at: "2026-12-10T00:00:00Z",
              updated_at: "2026-12-10T00:00:00Z",
            },
          ],
          providers: [
            {
              provider: "feishu",
              category: "messaging",
              name: { "zh-CN": "飞书 / Lark", en: "Feishu / Lark" },
              available: true,
              supports_qr: true,
              capabilities: ["dm", "group", "cards", "approvals"],
            },
            {
              provider: "slack",
              category: "messaging",
              name: { "zh-CN": "Slack", en: "Slack" },
              available: false,
            },
          ],
        });
      }
      if (url.includes("/feishu/qr/begin")) {
        return jsonResponse({
          region: "feishu",
          device_code: "dev_1",
          verification_uri: "https://accounts.feishu.cn/v",
          verification_uri_complete: "https://accounts.feishu.cn/v?code=dev_1",
          expires_in: 300,
          interval: 5,
        });
      }
      return jsonResponse({});
    });

    wrapWithProviders(
      <AgentIntegrationsPane agent={makeAgent()} members={[]} canManage onChanged={vi.fn()} />,
    );

    await waitFor(() => {
      expect(screen.getByText("运维飞书机器人")).toBeInTheDocument();
    });
    expect(screen.getByText("PodGents Ops Bot")).toBeInTheDocument();
    expect(screen.getByText("已连接")).toBeInTheDocument();
    expect(screen.getByText("飞书 / Lark")).toBeInTheDocument();
    expect(screen.getByText("Slack")).toBeInTheDocument();
    expect(screen.getByText("即将支持")).toBeInTheDocument();

    // Open Feishu setup modal via "接入" button and confirm QR flow renders.
    fireEvent.click(screen.getByRole("button", { name: "接入" }));
    await waitFor(() => {
      expect(screen.getByText("使用飞书扫一扫确认创建机器人")).toBeInTheDocument();
    });
  });

  it("does not starve QR polling or drop approval when parent re-renders with new callbacks", async () => {
    let beginCount = 0;
    let pollCount = 0;
    let resolvePoll: ((resp: Response) => void) | null = null;

    vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
      if (url.includes("/auth/session")) {
        return jsonResponse({
          user: { id: "u-1", email: "owner@test.dev", display_name: "Owner", locale: "zh-CN", timezone: "Asia/Shanghai" },
          workspaces: [{ id: WORKSPACE_ID, name: "Lab", role: "superadmin", permissions: ["workspace.agent.manage_any"] }],
        });
      }
      if (url.includes("/feishu/qr/begin")) {
        beginCount += 1;
        return jsonResponse({
          region: "feishu",
          device_code: "dev_rerender_1",
          verification_uri: "https://accounts.feishu.cn/v",
          verification_uri_complete: "https://accounts.feishu.cn/v?code=dev_rerender_1",
          expires_in: 300,
          interval: 2,
        });
      }
      if (url.includes("/feishu/qr/poll")) {
        pollCount += 1;
        return await new Promise<Response>((resolve) => {
          resolvePoll = resolve;
        });
      }
      return jsonResponse({});
    });

    vi.useFakeTimers();
    try {
      const savedCalls: number[] = [];
      const closedCalls: number[] = [];
      const renderModal = (tick: number) => (
        <PreferencesProvider>
          <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
            <ToastProvider>
              <SessionProvider baseUrl="http://localhost">
                <FeishuIntegrationModal
                  open
                  agentId={AGENT_ID}
                  agentName="Ops Companion"
                  editing={null}
                  members={[]}
                  onClose={() => {
                    closedCalls.push(tick);
                  }}
                  onSaved={() => {
                    savedCalls.push(tick);
                  }}
                />
              </SessionProvider>
            </ToastProvider>
          </I18nProvider>
        </PreferencesProvider>
      );

      window.localStorage.setItem("podgents.sessionToken", "tok-test");
      window.localStorage.setItem("podgents.workspaceId", WORKSPACE_ID);
      const { rerender } = render(renderModal(0));

      // Flush session bootstrap + qr/begin microtasks.
      await act(async () => {
        await Promise.resolve();
        await Promise.resolve();
        await Promise.resolve();
      });
      expect(beginCount).toBe(1);
      expect(pollCount).toBe(0);

      // Re-render parent every 500ms with fresh inline callbacks while poll interval is 2000ms.
      for (let tick = 1; tick <= 4; tick += 1) {
        rerender(renderModal(tick));
        await act(async () => {
          await vi.advanceTimersByTimeAsync(500);
        });
      }

      // Polling must still fire at 2000ms instead of being reset on each parent re-render.
      expect(pollCount).toBe(1);
      expect(resolvePoll).not.toBeNull();

      // Re-render parent again while the approved poll request is in flight.
      rerender(renderModal(5));
      await act(async () => {
        resolvePoll?.(
          jsonResponse({
            status: "approved",
            integration: {
              id: "intg-qr-1",
              workspace_id: WORKSPACE_ID,
              agent_id: AGENT_ID,
              provider: "feishu",
              name: "Ops Companion · Feishu",
              enabled: true,
              connection_mode: "websocket",
              config: { region: "feishu", app_id: "cli_qr_1" },
              secret_configured: true,
              secret_version: 1,
              status: "connecting",
              inbound_count: 0,
              outbound_count: 0,
              thread_count: 0,
              version: 1,
              created_at: "2026-12-11T08:12:00Z",
              updated_at: "2026-12-11T08:12:00Z",
            },
          }),
        );
        await Promise.resolve();
      });

      // The in-flight approval must not be discarded, and no duplicate poll may fire afterward.
      expect(savedCalls).toHaveLength(1);
      expect(closedCalls).toHaveLength(1);

      await act(async () => {
        await vi.advanceTimersByTimeAsync(5000);
      });
      expect(pollCount).toBe(1);
      expect(beginCount).toBe(1);
    } finally {
      vi.useRealTimers();
    }
  });
});

describe("FeishuPushCard and IntegrationBindPage", () => {
  it("displays personal Feishu push status and bound account", async () => {
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
      if (url.includes("/auth/session")) {
        return jsonResponse({
          user: { id: "u-1", email: "owner@test.dev", display_name: "Owner", locale: "zh-CN", timezone: "Asia/Shanghai" },
          workspaces: [{ id: WORKSPACE_ID, name: "Lab", role: "superadmin", permissions: [] }],
        });
      }
      if (url.includes("/notification-channels/feishu")) {
        return jsonResponse({
          id: "push-1",
          workspace_id: WORKSPACE_ID,
          user_id: "u-1",
          provider: "feishu",
          name: "飞书推送",
          enabled: true,
          mode: "webhook",
          config: { min_severity: "warning", categories: ["alert", "collaboration"] },
          secret_configured: true,
          secret_fields: ["webhook_url"],
          bound_identity: {
            id: "ext-1",
            workspace_id: WORKSPACE_ID,
            user_id: "u-1",
            provider: "feishu",
            external_user_id: "ou_alice",
            display_name: "Alice Chen",
            created_at: "2026-12-10T00:00:00Z",
            updated_at: "2026-12-10T00:00:00Z",
          },
          available_integrations: [],
        });
      }
      return jsonResponse({});
    });

    wrapWithProviders(<FeishuPushCard />);

    await waitFor(() => {
      expect(screen.getByText("飞书推送")).toBeInTheDocument();
    });
    expect(screen.getByRole("switch", { name: "飞书推送" })).toBeChecked();
    expect(screen.getByText("飞书账号")).toBeInTheDocument();
    expect(screen.getByText("Alice Chen")).toBeInTheDocument();
  });

  it("deselects a single category from all-active state and saves critical severity", async () => {
    let savedPayload: Record<string, unknown> | null = null;
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
      if (url.includes("/auth/session")) {
        return jsonResponse({
          user: { id: "u-1", email: "owner@test.dev", display_name: "Owner", locale: "zh-CN", timezone: "Asia/Shanghai" },
          workspaces: [{ id: WORKSPACE_ID, name: "Lab", role: "superadmin", permissions: [] }],
        });
      }
      if (url.includes("/notification-channels/feishu") && init?.method === "PUT") {
        savedPayload = JSON.parse(String(init.body ?? "{}")) as Record<string, unknown>;
        return jsonResponse({
          id: "push-1",
          workspace_id: WORKSPACE_ID,
          user_id: "u-1",
          provider: "feishu",
          name: "飞书推送",
          enabled: true,
          mode: "webhook",
          config: savedPayload.config,
          secret_configured: true,
          secret_fields: ["webhook_url"],
          available_integrations: [],
        });
      }
      if (url.includes("/notification-channels/feishu")) {
        return jsonResponse({
          id: "push-1",
          workspace_id: WORKSPACE_ID,
          user_id: "u-1",
          provider: "feishu",
          name: "飞书推送",
          enabled: true,
          mode: "webhook",
          config: { min_severity: "info", categories: [] },
          secret_configured: true,
          secret_fields: ["webhook_url"],
          available_integrations: [],
        });
      }
      return jsonResponse({});
    });

    wrapWithProviders(<FeishuPushCard />);

    await waitFor(() => {
      expect(screen.getByRole("button", { name: "配置" })).toBeInTheDocument();
    });

    fireEvent.click(screen.getByRole("button", { name: "配置" }));
    await waitFor(() => {
      expect(screen.getByRole("button", { name: "系统" })).toBeInTheDocument();
    });

    // When all categories are active (categories=[]), clicking "系统" unchecks only "系统".
    fireEvent.click(screen.getByRole("button", { name: "系统" }));
    fireEvent.click(screen.getByRole("radio", { name: "仅严重" }));
    fireEvent.click(screen.getByRole("button", { name: "保存" }));

    await waitFor(() => {
      expect(savedPayload).not.toBeNull();
    });
    const cfg = (savedPayload as unknown as { config: { min_severity: string; categories: string[] } }).config;
    expect(cfg.min_severity).toBe("critical");
    expect(cfg.categories).toEqual(["collaboration", "runs", "alert", "security"]);
  });

  it("previews and completes Feishu account binding", async () => {
    const fetchMock = vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
      if (url.includes("/auth/session")) {
        return jsonResponse({
          user: { id: "u-1", email: "owner@test.dev", display_name: "Owner", locale: "zh-CN", timezone: "Asia/Shanghai" },
          workspaces: [{ id: WORKSPACE_ID, name: "Lab", role: "superadmin", permissions: [] }],
        });
      }
      if (url.includes("/integrations/bind/preview")) {
        return jsonResponse({
          provider: "feishu",
          workspace_id: WORKSPACE_ID,
          workspace_name: "Production Lab",
          agent_name: "Ops Companion",
          external_user_id: "ou_alice",
          display_name: "Alice Chen",
          expires_at: "2026-12-10T09:00:00Z",
        });
      }
      if (url.includes("/integrations/bind/complete") && init?.method === "POST") {
        return jsonResponse({
          id: "ext-1",
          workspace_id: WORKSPACE_ID,
          user_id: "u-1",
          provider: "feishu",
          external_user_id: "ou_alice",
          display_name: "Alice Chen",
        });
      }
      return jsonResponse({});
    });

    wrapWithProviders(<IntegrationBindPage provider="feishu" token="tok_bind_1" />);

    await waitFor(() => {
      expect(screen.getByText("Production Lab")).toBeInTheDocument();
    });
    expect(screen.getByText("Alice Chen")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "确认绑定" }));
    await waitFor(() => {
      expect(screen.getByText("飞书账号已绑定")).toBeInTheDocument();
    });
    expect(fetchMock).toHaveBeenCalledWith(
      expect.stringContaining("/integrations/bind/complete"),
      expect.objectContaining({ method: "POST" }),
    );
  });

  it("reports an error toast when connection test returns ok=false and refreshes connecting status", async () => {
    let listCalls = 0;
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
      if (url.includes("/auth/session")) {
        return jsonResponse({
          user: { id: "u-1", email: "owner@test.dev", display_name: "Owner", locale: "zh-CN", timezone: "Asia/Shanghai" },
          workspaces: [{ id: WORKSPACE_ID, name: "Lab", role: "superadmin", permissions: ["workspace.agent.manage_any"] }],
        });
      }
      if (url.endsWith(`/agents/${AGENT_ID}/integrations`)) {
        listCalls += 1;
        return jsonResponse({
          items: [
            {
              id: "intg-conn-1",
              workspace_id: WORKSPACE_ID,
              agent_id: AGENT_ID,
              provider: "feishu",
              name: "飞书测试机器人",
              enabled: true,
              connection_mode: "websocket",
              config: { region: "feishu", app_id: "cli_123" },
              secret_configured: true,
              secret_version: 1,
              secret_fields: ["app_secret"],
              status: listCalls === 1 ? "connecting" : "connected",
              inbound_count: 0,
              outbound_count: 0,
              thread_count: 0,
              version: 1,
              created_at: "2026-12-10T00:00:00Z",
              updated_at: "2026-12-10T00:00:00Z",
            },
          ],
          providers: [],
        });
      }
      if (url.endsWith(`/agents/${AGENT_ID}/integrations/intg-conn-1/test`) && init?.method === "POST") {
        return jsonResponse({ ok: false, detail: "feishu api error 99991663: invalid token" });
      }
      return jsonResponse({});
    });

    wrapWithProviders(
      <AgentIntegrationsPane agent={makeAgent()} members={[]} canManage onChanged={vi.fn()} />,
    );

    await waitFor(() => {
      expect(screen.getByText("连接中")).toBeInTheDocument();
    });

    // Clicking test when backend returns ok=false must surface the failure detail, never "连接正常".
    fireEvent.click(screen.getByRole("button", { name: "测试连接" }));
    await waitFor(() => {
      expect(screen.getByText("feishu api error 99991663: invalid token")).toBeInTheDocument();
    });
    expect(screen.queryByText("连接正常")).not.toBeInTheDocument();

    // Connecting status auto-polls and transitions to "已连接" without manual reload.
    await waitFor(
      () => {
        expect(screen.getByText("已连接")).toBeInTheDocument();
      },
      { timeout: 3500 },
    );
  });
});
