import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { AlertChannelDialog } from "@/components/alerting/AlertChannelDialog";
import { AlertsView } from "@/components/alerting/AlertsView";
import { AlertRuleSheet } from "@/components/alerting/AlertRuleSheet";
import { AlertSilenceDialog } from "@/components/alerting/AlertSilenceDialog";
import { EmbeddedAlertingSection } from "@/components/alerting/EmbeddedAlertingSection";
import { ToastProvider } from "@/components/ui/toast";
import { I18nProvider } from "@/lib/i18n";
import { SessionProvider } from "@/lib/session";
import { PreferencesProvider } from "@/providers/preferences";

const WORKSPACE_ID = "ws-alert-test";

function jsonResponse(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

function renderAlerts() {
  const fetchMock = vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
    const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
    const method = (init?.method ?? "GET").toUpperCase();

    if (url.includes("/api/v1/auth/session")) {
      return jsonResponse({
        user: { id: "u-1", email: "ops@example.test", display_name: "Ops Admin", locale: "zh-CN", timezone: "UTC" },
        workspaces: [
          {
            id: WORKSPACE_ID,
            name: "Prod Space",
            role: "superadmin",
            permissions: ["infra.read", "infra.alert.manage", "infra.alert.respond", "infra.machine.collector.configure"],
          },
        ],
      });
    }
    if (url.endsWith("/alerting/summary")) {
      return jsonResponse({
        firing_total: 1,
        firing_critical: 1,
        firing_warning: 0,
        firing_info: 0,
        acknowledged: 0,
        resolved_24h: 2,
        active_silences: 1,
        total_rules: 2,
        enabled_rules: 2,
        by_scope: { machine: 1, cluster: 0, environment: 0, app: 0, system: 0 },
      });
    }
    if (url.includes("/alerting/events/ev-1/metrics")) {
      return jsonResponse({
        event_id: "ev-1",
        from: "2026-11-24T01:30:00Z",
        to: "2026-11-24T02:30:00Z",
        primary: {
          metric_name: "cpu_usage_active",
          from: "2026-11-24T01:30:00Z",
          to: "2026-11-24T02:30:00Z",
          step_seconds: 60,
          aggregation: "avg",
          series: [
            {
              series_id: 1,
              metric_name: "cpu_usage_active",
              target_kind: "machine",
              target_id: "m-1",
              plugin: "cpu",
              labels: { cpu: "cpu-total" },
              latest: 94.2,
              points: [
                { ts: Date.parse("2026-11-24T02:00:00Z"), value: 72.1 },
                { ts: Date.parse("2026-11-24T02:15:00Z"), value: 94.2 },
              ],
            },
          ],
        },
        companions: [],
      });
    }
    if (url.includes("/alerting/events/ev-1/ack") && method === "POST") {
      return jsonResponse({
        event: {
          id: "ev-1",
          workspace_id: WORKSPACE_ID,
          rule_id: "r-builtin",
          fingerprint: "fp-1",
          rule_name: "CPU 使用率过高",
          scope_kind: "machine",
          scope_id: "m-1",
          target_name: "prod-gpu-01",
          severity: "critical",
          state: "acknowledged",
          metric_name: "cpu_usage_active",
          trigger_expr: "avg_over_time(cpu_usage_active[5m]) >= 90",
          trigger_value: 94.2,
          threshold: 90,
          operator: ">=",
          labels: { cpu: "cpu-total" },
          annotations: {},
          started_at: "2026-11-24T02:10:00Z",
          last_eval_at: "2026-11-24T02:15:00Z",
          notify_count: 1,
          silenced: false,
          created_at: "2026-11-24T02:10:00Z",
          updated_at: "2026-11-24T02:16:00Z",
        },
        activities: [
          { id: "a-1", event_id: "ev-1", action: "triggered", actor_kind: "system", created_at: "2026-11-24T02:10:00Z" },
          { id: "a-2", event_id: "ev-1", action: "acknowledged", actor_kind: "user", actor_name: "Ops Admin", created_at: "2026-11-24T02:16:00Z" },
        ],
        deliveries: [],
      });
    }
    if (url.endsWith("/alerting/events/ev-1")) {
      return jsonResponse({
        event: {
          id: "ev-1",
          workspace_id: WORKSPACE_ID,
          rule_id: "r-builtin",
          fingerprint: "fp-1",
          rule_name: "CPU 使用率过高",
          scope_kind: "machine",
          scope_id: "m-1",
          target_name: "prod-gpu-01",
          severity: "critical",
          state: "firing",
          metric_name: "cpu_usage_active",
          trigger_expr: "avg_over_time(cpu_usage_active[5m]) >= 90",
          trigger_value: 94.2,
          threshold: 90,
          operator: ">=",
          labels: { cpu: "cpu-total" },
          annotations: {},
          started_at: "2026-11-24T02:10:00Z",
          last_eval_at: "2026-11-24T02:15:00Z",
          notify_count: 1,
          silenced: false,
          created_at: "2026-11-24T02:10:00Z",
          updated_at: "2026-11-24T02:15:00Z",
        },
        activities: [
          { id: "a-1", event_id: "ev-1", action: "triggered", actor_kind: "system", message: "94.2 >= 90", created_at: "2026-11-24T02:10:00Z" },
        ],
        deliveries: [],
      });
    }
    if (url.includes("/alerting/events")) {
      return jsonResponse([
        {
          id: "ev-1",
          workspace_id: WORKSPACE_ID,
          rule_id: "r-builtin",
          fingerprint: "fp-1",
          rule_name: "CPU 使用率过高",
          scope_kind: "machine",
          scope_id: "m-1",
          target_name: "prod-gpu-01",
          severity: "critical",
          state: "firing",
          metric_name: "cpu_usage_active",
          trigger_expr: "avg_over_time(cpu_usage_active[5m]) >= 90",
          trigger_value: 94.2,
          threshold: 90,
          operator: ">=",
          labels: { cpu: "cpu-total" },
          annotations: {},
          started_at: "2026-11-24T02:10:00Z",
          last_eval_at: "2026-11-24T02:15:00Z",
          notify_count: 1,
          silenced: false,
          created_at: "2026-11-24T02:10:00Z",
          updated_at: "2026-11-24T02:15:00Z",
        },
      ]);
    }
    if (url.includes("/alerting/rules/preview") && method === "POST") {
      return jsonResponse({
        valid: true,
        compiled_promql: "avg_over_time(cpu_usage_active[5m]) >= 85",
        series_count: 1,
        firing_count: 1,
        series: [{ target_kind: "machine", target_id: "m-1", labels: { cpu: "cpu-total" }, value: 94.2, firing: true }],
      });
    }
    if (url.includes("/alerting/rules")) {
      return jsonResponse([
        {
          id: "r-builtin",
          workspace_id: WORKSPACE_ID,
          name: "CPU 使用率过高",
          description: "",
          scope_kind: "machine",
          scope_id: "m-1",
          target_name: "prod-gpu-01",
          is_builtin: true,
          builtin_key: "machine.cpu_high",
          enabled: true,
          severity: "critical",
          query_mode: "visual",
          metric_name: "cpu_usage_active",
          aggregation: "avg",
          window_seconds: 300,
          label_matchers: [],
          operator: ">=",
          threshold: 90,
          no_data_behavior: "ignore",
          promql_expr: "",
          compiled_promql: "avg_over_time(cpu_usage_active[5m]) >= 90",
          eval_interval_seconds: 30,
          for_seconds: 180,
          repeat_interval_seconds: 1800,
          notify_on_resolve: true,
          labels: {},
          annotations: {},
          active_alert_count: 1,
          subscribed: false,
          created_at: "2026-11-24T00:00:00Z",
          updated_at: "2026-11-24T00:00:00Z",
        },
        {
          id: "r-custom",
          workspace_id: WORKSPACE_ID,
          name: "API 延迟过高",
          description: "",
          scope_kind: "app",
          scope_id: "app-1",
          target_name: "orders-api",
          is_builtin: false,
          enabled: true,
          severity: "warning",
          query_mode: "visual",
          metric_name: "http_response_response_time",
          aggregation: "avg",
          window_seconds: 300,
          label_matchers: [],
          operator: ">=",
          threshold: 2,
          no_data_behavior: "ignore",
          promql_expr: "",
          compiled_promql: "avg_over_time(http_response_response_time[5m]) >= 2",
          eval_interval_seconds: 30,
          for_seconds: 60,
          repeat_interval_seconds: 1800,
          notify_on_resolve: true,
          labels: {},
          annotations: {},
          active_alert_count: 0,
          subscribed: true,
          created_at: "2026-11-24T00:00:00Z",
          updated_at: "2026-11-24T00:00:00Z",
        },
      ]);
    }
    if (url.includes("/alerting/presets")) {
      return jsonResponse([]);
    }
    if (url.includes("/alerting/silences")) {
      return jsonResponse([]);
    }
    if (url.includes("/alerting/subscriptions/batch") && method === "POST") {
      return jsonResponse({ affected: 1 });
    }
    if (url.includes("/alerting/subscriptions")) {
      return jsonResponse([]);
    }
    if (url.includes("/alerting/channels")) {
      return jsonResponse({
        channels: [
          {
            id: "ch-1",
            workspace_id: WORKSPACE_ID,
            name: "站内信",
            channel_type: "in_app",
            enabled: true,
            is_default: true,
            config: {},
            has_secrets: false,
            created_at: "2026-11-24T00:00:00Z",
            updated_at: "2026-11-24T00:00:00Z",
          },
        ],
        catalog: [
          { type: "in_app", name: { "zh-CN": "站内信", en: "In-App Inbox" }, available: true, built_in: true },
          { type: "feishu", name: { "zh-CN": "飞书", en: "Feishu / Lark" }, available: false, built_in: false },
          { type: "wecom", name: { "zh-CN": "企业微信", en: "WeCom" }, available: false, built_in: false },
        ],
      });
    }
    return jsonResponse({});
  });

  window.localStorage.setItem("podgents.sessionToken", "tok-test");
  window.localStorage.setItem("podgents.workspaceId", WORKSPACE_ID);

  render(
    <PreferencesProvider>
      <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
        <ToastProvider>
          <SessionProvider baseUrl="http://localhost">
            <AlertsView
              refreshTick={0}
              canEdit
              targets={{
                machines: [{ id: "m-1", name: "prod-gpu-01" }],
                clusters: [],
                environments: [],
                apps: [{ id: "app-1", name: "orders-api" }],
              }}
              observedMetrics={[]}
            />
          </SessionProvider>
        </ToastProvider>
      </I18nProvider>
    </PreferencesProvider>,
  );

  return fetchMock;
}

describe("AlertsView", () => {
  afterEach(() => {
    vi.restoreAllMocks();
    window.localStorage.clear();
  });

  it("renders active alert events, opens detail drawer with metric drilldown, and switches to rules/channels", async () => {
    renderAlerts();

    await waitFor(() => {
      expect(screen.getByText("CPU 使用率过高")).toBeTruthy();
      expect(screen.getByText("prod-gpu-01")).toBeTruthy();
    });

    // Click event row -> opens AlertDetailSheet with metric drilldown
    fireEvent.click(screen.getByText("CPU 使用率过高"));
    await waitFor(() => {
      expect(screen.getByText("关联指标趋势")).toBeTruthy();
      expect(screen.getByText("处理记录")).toBeTruthy();
    });

    // Close sheet before switching sub-views
    fireEvent.keyDown(document.body, { key: "Escape" });
    await waitFor(() => {
      expect(screen.queryByText("关联指标趋势")).toBeNull();
    });

    // Switch to Rules tab and verify built-in rule cannot be deleted while custom rule can
    fireEvent.click(screen.getByRole("radio", { name: "告警规则" }));
    await waitFor(() => {
      expect(screen.getByText("API 延迟过高")).toBeTruthy();
    });
    expect(screen.getAllByLabelText("删除")).toHaveLength(1);

    // Switch to Subscriptions & Channels tab and verify In-App + upcoming channel cards
    fireEvent.click(screen.getByRole("radio", { name: "订阅与通道" }));
    await waitFor(() => {
      expect(screen.getByText("站内信")).toBeTruthy();
      expect(screen.getByText("飞书")).toBeTruthy();
      expect(screen.getByText("企业微信")).toBeTruthy();
    });
  });

  it("renders embedded object alerting section with object & per-rule subscription controls", async () => {
    let subscribedObject = false;
    let rulesFetchCount = 0;
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
      const method = (init?.method ?? "GET").toUpperCase();

      if (url.includes("/api/v1/auth/session")) {
        return jsonResponse({
          user: { id: "u-1", email: "ops@example.test", display_name: "Ops Admin", locale: "zh-CN", timezone: "UTC" },
          workspaces: [
            {
              id: WORKSPACE_ID,
              name: "Prod Space",
              role: "superadmin",
              permissions: ["infra.read", "infra.alert.manage", "infra.alert.respond", "infra.machine.collector.configure"],
            },
          ],
        });
      }
      if (url.includes("/alerting/rules")) {
        rulesFetchCount += 1;
        return jsonResponse([
          {
            id: "r-app-1",
            workspace_id: WORKSPACE_ID,
            name: "实例可用数为 0",
            description: "",
            scope_kind: "app",
            scope_id: "app-1",
            target_name: "orders-api",
            is_builtin: true,
            builtin_key: "app.pods_unavailable",
            enabled: true,
            severity: "critical",
            query_mode: "visual",
            metric_name: "app_pods_ready",
            aggregation: "min",
            window_seconds: 180,
            label_matchers: [],
            operator: "<=",
            threshold: 0,
            no_data_behavior: "ignore",
            promql_expr: "",
            compiled_promql: "min_over_time(app_pods_ready[3m]) <= 0",
            eval_interval_seconds: 30,
            for_seconds: 60,
            repeat_interval_seconds: 1800,
            notify_on_resolve: true,
            labels: {},
            annotations: {},
            active_alert_count: 0,
            subscribed: subscribedObject,
            created_at: "2026-11-24T00:00:00Z",
            updated_at: "2026-11-24T00:00:00Z",
          },
        ]);
      }
      if (url.includes("/alerting/events")) return jsonResponse([]);
      if (url.includes("/alerting/presets")) return jsonResponse([]);
      if (url.includes("/alerting/silences")) return jsonResponse([]);
      if (url.includes("/monitoring/metrics")) return jsonResponse([]);
      if (url.includes("/alerting/subscriptions") && method === "POST") {
        subscribedObject = true;
        return jsonResponse({
          id: "sub-obj-1",
          workspace_id: WORKSPACE_ID,
          user_id: "u-1",
          target_type: "object",
          scope_kind: "app",
          scope_id: "app-1",
          severities: [],
          channel_ids: [],
          enabled: true,
          created_at: "2026-11-24T00:00:00Z",
          updated_at: "2026-11-24T00:00:00Z",
        });
      }
      if (url.includes("/alerting/subscriptions")) {
        return jsonResponse(
          subscribedObject
            ? [
                {
                  id: "sub-obj-1",
                  workspace_id: WORKSPACE_ID,
                  user_id: "u-1",
                  target_type: "object",
                  scope_kind: "app",
                  scope_id: "app-1",
                  severities: [],
                  channel_ids: [],
                  enabled: true,
                  created_at: "2026-11-24T00:00:00Z",
                  updated_at: "2026-11-24T00:00:00Z",
                },
              ]
            : [],
        );
      }
      return jsonResponse({});
    });

    window.localStorage.setItem("podgents.sessionToken", "tok-test");
    window.localStorage.setItem("podgents.workspaceId", WORKSPACE_ID);

    render(
      <PreferencesProvider>
        <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
          <ToastProvider>
            <SessionProvider baseUrl="http://localhost">
              <EmbeddedAlertingSection scopeKind="app" scopeId="app-1" scopeName="orders-api" showObjectSubscribe />
            </SessionProvider>
          </ToastProvider>
        </I18nProvider>
      </PreferencesProvider>,
    );

    await waitFor(() => {
      expect(screen.getByText("实例可用数为 0")).toBeTruthy();
      expect(screen.getByText("订阅告警")).toBeTruthy();
    });
    expect(rulesFetchCount).toBe(1);

    fireEvent.click(screen.getByText("订阅告警"));
    await waitFor(() => {
      expect(screen.getByText("已订阅告警")).toBeTruthy();
    });
    // Per-rule bell strictly reflects direct rule-level subscription even when object is subscribed.
    expect(screen.getByLabelText("订阅此规则")).toBeTruthy();
  });

  it("preserves label matchers and rate/increase syntax when switching visual preset to PromQL", async () => {
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
      if (url.includes("/api/v1/auth/session")) {
        return jsonResponse({
          user: { id: "u-1", email: "ops@example.test", display_name: "Ops Admin", locale: "zh-CN", timezone: "UTC" },
          workspaces: [{ id: WORKSPACE_ID, name: "Prod Space", role: "superadmin", permissions: [] }],
        });
      }
      return jsonResponse({});
    });

    window.localStorage.setItem("podgents.sessionToken", "tok-test");
    window.localStorage.setItem("podgents.workspaceId", WORKSPACE_ID);

    render(
      <PreferencesProvider>
        <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
          <ToastProvider>
            <SessionProvider baseUrl="http://localhost">
              <AlertRuleSheet
                open
                presets={[
                  {
                    id: "preset-host-net-rx-high",
                    is_builtin: false,
                    scope_kind: "machine",
                    category: "host",
                    name: { "zh-CN": "入站网络流量突增", en: "High Inbound Network Traffic" },
                    summary: { "zh-CN": "物理网卡入站速率超过 100 MB/s", en: "Physical NIC receive rate exceeded 100 MB/s" },
                    severity: "warning",
                    query_mode: "visual",
                    metric_name: "net_bytes_recv",
                    aggregation: "rate",
                    window_seconds: 300,
                    label_matchers: [{ key: "interface", op: "!~", value: "lo|docker.*" }],
                    operator: ">=",
                    threshold: 104857600,
                    unit: "bytes",
                    for_seconds: 120,
                    repeat_interval_seconds: 14400,
                  },
                ]}
                observedMetrics={[]}
                targets={{ machines: [], clusters: [], environments: [], apps: [] }}
                onClose={() => {}}
                onSaved={() => {}}
              />
            </SessionProvider>
          </ToastProvider>
        </I18nProvider>
      </PreferencesProvider>,
    );

    fireEvent.click(screen.getByText("入站网络流量突增"));
    fireEvent.click(screen.getByRole("radio", { name: "PromQL" }));

    const promqlBox = (await screen.findByLabelText("PromQL")) as HTMLTextAreaElement;
    expect(promqlBox.value).toBe('rate(net_bytes_recv{interface!~"lo|docker.*"}[5m]) >= 104857600');
  });

  it("supports custom time window in AlertSilenceDialog and dynamic fields in AlertChannelDialog", async () => {
    const posted: { url: string; body: Record<string, unknown> }[] = [];
    let sessionFetched = false;
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
      if (url.includes("/api/v1/auth/session")) {
        sessionFetched = true;
        return jsonResponse({
          user: { id: "u-1", email: "ops@example.test", display_name: "Ops Admin", locale: "zh-CN", timezone: "UTC" },
          workspaces: [{ id: WORKSPACE_ID, name: "Prod Space", role: "superadmin", permissions: ["infra.alert.manage"] }],
        });
      }
      if ((init?.method ?? "GET").toUpperCase() === "POST") {
        posted.push({ url, body: JSON.parse(String(init?.body ?? "{}")) });
        return jsonResponse({ id: "created-1", name: "x" }, 201);
      }
      return jsonResponse({});
    });

    window.localStorage.setItem("podgents.sessionToken", "tok-test");
    window.localStorage.setItem("podgents.workspaceId", WORKSPACE_ID);

    const { unmount } = render(
      <PreferencesProvider>
        <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
          <ToastProvider>
            <SessionProvider baseUrl="http://localhost">
              <AlertSilenceDialog open onClose={() => {}} onSaved={() => {}} />
            </SessionProvider>
          </ToastProvider>
        </I18nProvider>
      </PreferencesProvider>,
    );

    await waitFor(() => expect(sessionFetched).toBe(true));
    fireEvent.click(screen.getByRole("radio", { name: "时间窗口" }));
    expect(screen.getByLabelText("开始时间")).toBeInTheDocument();
    expect(screen.getByLabelText("结束时间")).toBeInTheDocument();
    const confirmBtn = screen.getByRole("button", { name: "确认屏蔽" });
    expect(confirmBtn).not.toBeDisabled();
    fireEvent.submit(document.getElementById("alert-silence-form")!);

    await waitFor(() => {
      expect(posted.some((p) => p.url.endsWith("/alerting/silences"))).toBe(true);
    });
    const silencePayload = posted.find((p) => p.url.endsWith("/alerting/silences"))!.body;
    expect(typeof silencePayload.starts_at).toBe("string");
    expect(typeof silencePayload.ends_at).toBe("string");
    expect(silencePayload.duration_minutes).toBeUndefined();

    unmount();

    sessionFetched = false;
    render(
      <PreferencesProvider>
        <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
          <ToastProvider>
            <SessionProvider baseUrl="http://localhost">
              <AlertChannelDialog
                open
                editing={null}
                channelDescriptor={{
                  type: "webhook",
                  name: { "zh-CN": "Webhook", en: "Webhook" },
                  available: true,
                  built_in: false,
                  fields: [
                    { key: "url", type: "string", required: true, placeholder: "https://hooks.example.com/alerts", label: { "zh-CN": "回调地址", en: "Endpoint URL" } },
                    { key: "secret", type: "secret", label: { "zh-CN": "签名密钥", en: "Signing Secret" } },
                  ],
                }}
                onClose={() => {}}
                onSaved={() => {}}
              />
            </SessionProvider>
          </ToastProvider>
        </I18nProvider>
      </PreferencesProvider>,
    );

    await waitFor(() => expect(sessionFetched).toBe(true));

    fireEvent.change(screen.getByPlaceholderText("例如：线上告警通知群"), { target: { value: "Pager Hook" } });
    fireEvent.change(screen.getByPlaceholderText("https://hooks.example.com/alerts"), { target: { value: "https://hooks.example.com/v1" } });
    fireEvent.click(screen.getByRole("button", { name: "保存" }));

    await waitFor(() => {
      expect(posted.some((p) => p.url.endsWith("/alerting/channels"))).toBe(true);
    });
    const chPayload = posted.find((p) => p.url.endsWith("/alerting/channels"))!.body;
    expect(chPayload.channel_type).toBe("webhook");
    expect(chPayload.config).toEqual({ url: "https://hooks.example.com/v1" });
  });
});
