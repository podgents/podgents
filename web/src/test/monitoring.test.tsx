import { afterEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";

import { I18nProvider } from "@/lib/i18n";
import { parseRoute } from "@/lib/router";
import { visibleNav } from "@/components/shell/nav";
import { DynamicPluginForm } from "@/components/monitoring/DynamicPluginForm";
import { formatMetricValue } from "@/components/monitoring/MetricChart";
import { ToastProvider } from "@/components/ui/toast";
import type { PluginSchema } from "@/lib/monitoring";
import { SessionProvider } from "@/lib/session";
import { MonitoringPage } from "@/pages/MonitoringPage";
import { PreferencesProvider } from "@/providers/preferences";
import {
  fromApiMonitoringFilter,
  monitoringFiltersEqual,
  normalizeMonitoringFilterState,
  resolvePanelQueryFilter,
  resolvePanelUnit,
  toApiMonitoringFilter,
} from "@/lib/monitoringPanels";

describe("monitoring routing and navigation", () => {
  it("parses monitoring top-level and app monitoring routes", () => {
    expect(parseRoute("http://localhost/#/monitoring")).toEqual({ name: "monitoring", tab: "overview" });
    expect(parseRoute("http://localhost/#/monitoring/configs")).toEqual({ name: "monitoring", tab: "configs" });
    expect(parseRoute("http://localhost/#/monitoring/explorer")).toEqual({ name: "monitoring", tab: "explorer" });
    expect(parseRoute("http://localhost/#/apps/app-1/env-1/monitoring")).toMatchObject({
      name: "app",
      id: "app-1",
      environment: "env-1",
      tab: "monitoring",
    });
    expect(parseRoute("http://localhost/#/apps/app-1/env-1/alerts")).toMatchObject({
      name: "app",
      id: "app-1",
      environment: "env-1",
      tab: "alerts",
    });
  });

  it("exposes monitoring as a first-level nav item gated by infra.read", () => {
    const withRead = visibleNav((point) => point === "infra.read");
    expect(withRead.some((item) => item.key === "monitoring")).toBe(true);
    const withoutRead = visibleNav(() => false);
    expect(withoutRead.some((item) => item.key === "monitoring")).toBe(false);
  });
});

describe("monitoring dynamic form adapter and formatters", () => {
  it("renders plugin schema fields dynamically", () => {
    const schema: PluginSchema = {
      id: "prometheus",
      category: "app",
      name: { "zh-CN": "Prometheus 指标", en: "Prometheus Metrics" },
      default_enabled: false,
      scopes: ["workspace", "app"],
      instance_wrapper: true,
      supports_native_toml: true,
      sample_toml: "",
      fields: [
        {
          key: "urls",
          type: "string_list",
          required: true,
          placeholder: "http://127.0.0.1:9090/metrics",
          label: { "zh-CN": "指标地址", en: "Endpoints" },
        },
        {
          key: "insecure_skip_verify",
          type: "boolean",
          default: false,
          advanced: true,
          label: { "zh-CN": "跳过 TLS 校验", en: "Skip TLS Verify" },
        },
      ],
    };

    render(
      <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
        <DynamicPluginForm
          schema={schema}
          values={{ urls: ["http://127.0.0.1:9090/metrics"] }}
          onChange={() => {}}
        />
      </I18nProvider>,
    );

    expect(screen.getByText("指标地址")).toBeInTheDocument();
    expect(screen.getByDisplayValue("http://127.0.0.1:9090/metrics")).toBeInTheDocument();
    expect(screen.getByText("高级参数")).toBeInTheDocument();
  });

  it("formats percent, millicores, and bytes cleanly", () => {
    expect(formatMetricValue(42.56, "percent")).toBe("42.6%");
    expect(formatMetricValue(1500, "millicores")).toBe("1.50 core");
    expect(formatMetricValue(256, "millicores")).toBe("256 m");
    expect(formatMetricValue(512 * 1024 * 1024, "bytes")).toBe("512.0 MiB");
  });
});

describe("monitoring dashboard and panel filters", () => {
  it("intersects panel targets with dashboard targets and short-circuits empty overlaps", () => {
    const resolved = resolvePanelQueryFilter(
      { targetKind: "machine", targetIds: ["m1", "m2"] },
      { machineIds: ["m2", "m3"] },
    );
    expect(resolved).toMatchObject({ targetKind: "machine", targetIds: ["m2"], impossible: false });

    const empty = resolvePanelQueryFilter(
      { targetKind: "machine", targetIds: ["m1"] },
      { machineIds: ["m3"] },
    );
    expect(empty.impossible).toBe(true);
  });

  it("inherits dashboard targets by panel kind and narrows app series by cluster labels", () => {
    const machine = resolvePanelQueryFilter({ targetKind: "all" }, { machineIds: ["m1"] });
    expect(machine.targetIds).toEqual(["m1"]);

    const hostByCluster = resolvePanelQueryFilter({ targetKind: "machine" }, { clusterIds: ["c1"] });
    expect(hostByCluster.targetKind).toBe("machine");
    expect(hostByCluster.targetIds).toBeUndefined();
    expect(hostByCluster.clusterIds).toEqual(["c1"]);

    const allByCluster = resolvePanelQueryFilter({ targetKind: "all" }, { clusterIds: ["c1"] });
    expect(allByCluster.targetIds).toBeUndefined();
    expect(allByCluster.clusterIds).toEqual(["c1"]);

    const app = resolvePanelQueryFilter(
      { targetKind: "app", labels: { namespace: ["prod"] } },
      { clusterIds: ["c1"], labels: { namespace: ["prod", "staging"], cpu: ["cpu-total"] } },
    );
    expect(app.targetIds).toBeUndefined();
    expect(app.labels).toEqual({ namespace: ["prod"], cpu: ["cpu-total"], cluster_id: ["c1"] });
    expect(app.clusterIds).toEqual(["c1"]);
    expect(app.impossible).toBe(false);
  });

  it("reports impossible label intersections instead of querying", () => {
    const resolved = resolvePanelQueryFilter(
      { targetKind: "machine", labels: { cpu: ["cpu0"] } },
      { labels: { cpu: ["cpu-total"] } },
    );
    expect(resolved.impossible).toBe(true);
  });

  it("round-trips dashboard filters between API and UI shapes", () => {
    const api = toApiMonitoringFilter({
      clusterIds: [" c1 ", "c1"],
      environmentIds: ["env-1"],
      machineIds: ["m1"],
      labels: { cpu: ["cpu-total", "cpu-total"] },
    });
    const back = fromApiMonitoringFilter(api);
    expect(back).toEqual({
      clusterIds: ["c1"],
      environmentIds: ["env-1"],
      machineIds: ["m1"],
      labels: { cpu: ["cpu-total"] },
    });
    expect(monitoringFiltersEqual(back, normalizeMonitoringFilterState(api))).toBe(true);
  });

  it("classifies disk_inodes_* metrics as count instead of bytes and supports environment/system targets", () => {
    expect(resolvePanelUnit("auto", "disk_inodes_used")).toBe("number");
    expect(resolvePanelUnit("auto", "disk_inodes_free")).toBe("number");
    expect(resolvePanelUnit("auto", "disk_used")).toBe("bytes");
    expect(resolvePanelUnit("auto", "disk_used_percent")).toBe("percent");

    const envResolved = resolvePanelQueryFilter({ targetKind: "environment" }, { environmentIds: ["env-prod"] });
    expect(envResolved).toMatchObject({ targetKind: "environment", targetIds: ["env-prod"], impossible: false });

    const appEnvNarrow = resolvePanelQueryFilter({ targetKind: "app" }, { environmentIds: ["env-prod"] });
    expect(appEnvNarrow.labels).toEqual({ environment_id: ["env-prod"] });

    const sysResolved = resolvePanelQueryFilter({ targetKind: "system" }, { clusterIds: ["c1"], machineIds: ["m1"] });
    expect(sysResolved).toMatchObject({ targetKind: "system", targetIds: undefined, clusterIds: undefined, impossible: false });

    const allEnvIsolated = resolvePanelQueryFilter({ targetKind: "all" }, { environmentIds: ["env-prod"], machineIds: ["m1"] });
    expect(allEnvIsolated.targetIds).toEqual(["m1"]);
  });
});

describe("MonitoringPage alert drill-down time range", () => {
  afterEach(() => {
    vi.restoreAllMocks();
    window.localStorage.clear();
  });

  it("allows clicking default 1h preset directly to exit pinned alert window", async () => {
    const wsId = "ws-drilldown-test";
    const pinnedFrom = "2026-11-24T01:30:00Z";
    const pinnedTo = "2026-11-24T02:30:00Z";
    const explorerQueries: URL[] = [];

    vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
      const rawUrl = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
      const parsed = new URL(rawUrl, "http://localhost");
      const ok = (body: unknown) =>
        new Response(JSON.stringify(body), { status: 200, headers: { "Content-Type": "application/json" } });

      if (parsed.pathname.endsWith("/api/v1/auth/session")) {
        return ok({
          user: { id: "u-1", email: "ops@example.test", display_name: "Ops", locale: "zh-CN", timezone: "UTC" },
          workspaces: [{ id: wsId, name: "Prod", role: "superadmin", permissions: ["infra.read"] }],
        });
      }
      if (parsed.pathname.endsWith("/monitoring/overview")) {
        return ok({
          online_machines: 1,
          total_machines: 1,
          ready_clusters: 0,
          total_clusters: 0,
          active_apps: 0,
          retention_days: 15,
          targets: [],
        });
      }
      if (parsed.pathname.endsWith("/monitoring/plugins")) return ok({ plugins: [] });
      if (parsed.pathname.endsWith("/monitoring/configs")) return ok([]);
      if (parsed.pathname.endsWith("/monitoring/metrics")) {
        return ok([{ metric_name: "cpu_usage_active", target_kind: "machine", plugin: "cpu", series_count: 1 }]);
      }
      if (parsed.pathname.endsWith("/monitoring/query")) {
        if (parsed.searchParams.get("target_id") === "m-1") {
          explorerQueries.push(parsed);
        }
        return ok({
          metric_name: parsed.searchParams.get("metric") ?? "cpu_usage_active",
          from: parsed.searchParams.get("from") ?? pinnedFrom,
          to: parsed.searchParams.get("to") ?? pinnedTo,
          step_seconds: 60,
          aggregation: "avg",
          series: [],
        });
      }
      if (parsed.pathname.endsWith("/alerting/summary")) {
        return ok({
          firing_total: 0,
          firing_critical: 0,
          firing_warning: 0,
          firing_info: 0,
          acknowledged: 0,
          resolved_24h: 0,
          active_silences: 0,
          total_rules: 0,
          enabled_rules: 0,
          by_scope: {},
        });
      }
      if (parsed.pathname.endsWith("/machines") || parsed.pathname.endsWith("/clusters") || parsed.pathname.endsWith("/environments") || parsed.pathname.endsWith("/apps")) {
        return ok([]);
      }
      return ok({});
    });

    window.localStorage.setItem("podgents.sessionToken", "tok-test");
    window.localStorage.setItem("podgents.workspaceId", wsId);

    render(
      <PreferencesProvider>
        <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
          <ToastProvider>
            <SessionProvider baseUrl="http://localhost">
              <MonitoringPage
                tab="explorer"
                initialMetric="cpu_usage_active"
                initialTargetKind="machine"
                initialTargetId="m-1"
                initialFrom={pinnedFrom}
                initialTo={pinnedTo}
              />
            </SessionProvider>
          </ToastProvider>
        </I18nProvider>
      </PreferencesProvider>,
    );

    await waitFor(() => {
      expect(explorerQueries.some((u) => u.searchParams.get("from") === pinnedFrom && u.searchParams.get("to") === pinnedTo)).toBe(true);
    });

    const oneHourBtn = screen.getByRole("radio", { name: "1 小时" });
    expect(oneHourBtn).toHaveAttribute("aria-checked", "false");
    fireEvent.click(oneHourBtn);

    await waitFor(() => {
      expect(explorerQueries.some((u) => u.searchParams.get("from") !== pinnedFrom)).toBe(true);
    });
    expect(oneHourBtn).toHaveAttribute("aria-checked", "true");
  });
});
