import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { describe, expect, it, vi, beforeEach } from "vitest";

import { AlertAgentStrip } from "@/components/ops/AlertAgentStrip";
import { AutoOpsView } from "@/components/ops/AutoOpsView";
import { OpsIncidentDrawer } from "@/components/ops/OpsIncidentDrawer";
import { ResponsibleAgentControl } from "@/components/ops/ResponsibleAgentControl";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";
import { ToastProvider } from "@/components/ui/toast";

const mockSession = {
  config: { baseUrl: "http://localhost:8080", token: "tok", workspaceId: "ws-1" },
  user: { id: "u-1", display_name: "Alice" },
  can: () => true,
};

vi.mock("@/lib/session", () => ({
  useSession: () => mockSession,
  useOptionalSession: () => mockSession,
}));

function wrap(ui: React.ReactNode) {
  return (
    <PreferencesProvider>
      <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
        <ToastProvider>{ui}</ToastProvider>
      </I18nProvider>
    </PreferencesProvider>
  );
}

describe("Autonomous Ops UI", () => {
  beforeEach(() => {
    vi.restoreAllMocks();
  });

  it("renders ResponsibleAgentControl chip with live agent status", async () => {
    vi.spyOn(globalThis, "fetch").mockResolvedValueOnce(
      new Response(
        JSON.stringify({
          resolved: {
            inherited: false,
            assignment: {
              id: "asgn-1",
              workspace_id: "ws-1",
              object_kind: "app",
              object_id: "app-1",
              object_name: "checkout-api",
              agent_id: "ag-1",
              agent_name: "Sentinel SRE",
              agent_enabled: true,
              assigned_by: "u-1",
              autonomy_mode: "auto",
              alert_severities: ["critical", "warning"],
              cooldown_seconds: 300,
              notify_on_action: true,
              relevant_permissions: ["app.read", "app.instance.restart"],
              granted_permissions: ["app.read", "app.instance.restart"],
              active_incident: {
                id: "inc-1",
                state: "acting",
                trigger_kind: "alert",
                title: "[Auto-Ops] Pods Unavailable · checkout-api",
                actions_count: 1,
                started_at: new Date().toISOString(),
                updated_at: new Date().toISOString(),
              },
              recent_incidents_count: 2,
              recent_actions_count: 3,
              created_at: new Date().toISOString(),
              updated_at: new Date().toISOString(),
            },
          },
          relevant_permissions: ["app.read", "app.instance.restart"],
          recent_incidents: [],
          recent_actions: [],
        }),
        { status: 200, headers: { "Content-Type": "application/json" } },
      ),
    );

    render(wrap(<ResponsibleAgentControl objectKind="app" objectId="app-1" objectName="checkout-api" />));
    await waitFor(() => {
      expect(screen.getByText("Sentinel SRE")).toBeInTheDocument();
      expect(screen.getByText("处置中")).toBeInTheDocument();
    });
  });

  it("renders AutoOpsView overview KPIs, on-duty agent, and incident list", async () => {
    vi.spyOn(globalThis, "fetch").mockImplementation((input) => {
      const url = String(input);
      if (url.includes("/ops/overview")) {
        return Promise.resolve(
          new Response(
            JSON.stringify({
              assigned_objects: 4,
              active_agents: 2,
              active_incidents: 1,
              resolved_incidents_24h: 5,
              autonomous_actions_24h: 9,
              awaiting_approvals: 0,
              on_duty_agents: [
                {
                  agent_id: "ag-1",
                  agent_name: "Sentinel SRE",
                  agent_enabled: true,
                  guarded_count: 3,
                  active_incidents: 1,
                  actions_24h: 7,
                  live_state: "acting",
                },
              ],
            }),
            { status: 200, headers: { "Content-Type": "application/json" } },
          ),
        );
      }
      if (url.includes("/ops/incidents")) {
        return Promise.resolve(
          new Response(
            JSON.stringify([
              {
                id: "inc-1",
                workspace_id: "ws-1",
                object_kind: "machine",
                object_id: "m-1",
                object_name: "prod-node-01",
                agent_id: "ag-1",
                agent_name: "Sentinel SRE",
                delegated_by: "u-1",
                trigger_kind: "alert",
                state: "resolved",
                title: "[Auto-Ops] High CPU · prod-node-01",
                actions_count: 2,
                started_at: new Date().toISOString(),
                created_at: new Date().toISOString(),
                updated_at: new Date().toISOString(),
              },
            ]),
            { status: 200, headers: { "Content-Type": "application/json" } },
          ),
        );
      }
      return Promise.resolve(
        new Response(JSON.stringify([]), { status: 200, headers: { "Content-Type": "application/json" } }),
      );
    });

    render(wrap(<AutoOpsView />));
    await waitFor(() => {
      expect(screen.getByText("[Auto-Ops] High CPU · prod-node-01")).toBeInTheDocument();
      expect(screen.getAllByText("Sentinel SRE").length).toBeGreaterThan(0);
    });
  });

  it("renders friendly localized permission labels instead of raw permission IDs in replay drawer", async () => {
    vi.spyOn(globalThis, "fetch").mockResolvedValueOnce(
      new Response(
        JSON.stringify({
          id: "inc-1",
          workspace_id: "ws-1",
          object_kind: "app",
          object_id: "app-1",
          object_name: "checkout-api",
          agent_id: "ag-1",
          agent_name: "Sentinel SRE",
          delegated_by: "u-1",
          trigger_kind: "alert",
          state: "resolved",
          title: "[Auto-Ops] Pods Unavailable · checkout-api",
          actions_count: 1,
          started_at: new Date().toISOString(),
          created_at: new Date().toISOString(),
          updated_at: new Date().toISOString(),
          actions: [
            {
              id: "act-1",
              workspace_id: "ws-1",
              agent_id: "ag-1",
              agent_name: "Sentinel SRE",
              permission_point: "app.instance.restart",
              http_method: "POST",
              target_path: "/api/v1/workspaces/ws-1/apps/app-1/environments/env-1/restart",
              object_kind: "app",
              object_id: "app-1",
              object_name: "checkout-api",
              action_label: "Restart app instances",
              auth_mode: "pregranted",
              status_code: 200,
              outcome: "succeeded",
              duration_ms: 150,
              notified: true,
              created_at: new Date().toISOString(),
            },
          ],
        }),
        { status: 200, headers: { "Content-Type": "application/json" } },
      ),
    );

    render(wrap(<OpsIncidentDrawer incidentId="inc-1" onClose={() => undefined} />));
    await waitFor(() => {
      expect(screen.getByText("重启实例")).toBeInTheDocument();
    });
    expect(screen.queryByText("app.instance.restart")).not.toBeInTheDocument();
  });

  it("keeps hero non-shrinking, renders Markdown resolution, and maps action outcomes onto timeline nodes", async () => {
    vi.spyOn(globalThis, "fetch").mockResolvedValueOnce(
      new Response(
        JSON.stringify({
          id: "inc-2",
          workspace_id: "ws-1",
          object_kind: "app",
          object_id: "app-1",
          object_name: "podgents",
          agent_id: "ag-1",
          agent_name: "Pi",
          agent_avatar: "set:agent:agent-16-heart-amber",
          delegated_by: "u-1",
          trigger_kind: "alert",
          state: "resolved",
          title: "[Auto-Ops] 容器异常重启 · podgents",
          resolution: "**根因**: 遗留诊断负载 `podgents-netprobe` 持续重启。",
          actions_count: 3,
          started_at: new Date().toISOString(),
          created_at: new Date().toISOString(),
          updated_at: new Date().toISOString(),
          actions: [
            {
              id: "act-fail",
              workspace_id: "ws-1",
              agent_id: "ag-1",
              agent_name: "Pi",
              permission_point: "infra.node.manage",
              http_method: "POST",
              target_path: "/nodes",
              object_kind: "machine",
              object_id: "m-1",
              object_name: "hk-hongkong",
              action_label: "Manage nodes",
              auth_mode: "pregranted",
              status_code: 500,
              outcome: "failed",
              duration_ms: 5,
              notified: false,
              created_at: new Date().toISOString(),
            },
            {
              id: "act-denied",
              workspace_id: "ws-1",
              agent_id: "ag-1",
              agent_name: "Pi",
              permission_point: "infra.node.manage",
              http_method: "POST",
              target_path: "/nodes",
              object_kind: "machine",
              object_id: "m-1",
              object_name: "hk-hongkong",
              action_label: "Manage nodes",
              auth_mode: "elevated",
              status_code: 403,
              outcome: "denied",
              duration_ms: 8,
              notified: false,
              created_at: new Date().toISOString(),
            },
            {
              id: "act-ok",
              workspace_id: "ws-1",
              agent_id: "ag-1",
              agent_name: "Pi",
              permission_point: "infra.alert.respond",
              http_method: "POST",
              target_path: "/alerts",
              action_label: "Respond alert",
              auth_mode: "pregranted",
              status_code: 200,
              outcome: "succeeded",
              duration_ms: 14,
              notified: true,
              created_at: new Date().toISOString(),
            },
          ],
        }),
        { status: 200, headers: { "Content-Type": "application/json" } },
      ),
    );

    render(wrap(<OpsIncidentDrawer incidentId="inc-2" onClose={() => undefined} />));
    await waitFor(() => {
      expect(screen.getByText("podgents-netprobe")).toBeInTheDocument();
    });

    const hero = document.querySelector('[data-slot="incident-hero"]');
    expect(hero).toHaveClass("flex-none");

    // Markdown renders strong & inline code instead of raw delimiters.
    expect(screen.getByText("根因").tagName).toBe("STRONG");
    expect(screen.getByText("podgents-netprobe").tagName).toBe("CODE");
    expect(document.body.textContent).not.toContain("**根因**");

    // Each action sits on the shared timeline with distinct semantic indicator tones and labels.
    const nodes = Array.from(document.querySelectorAll('[data-slot="timeline-indicator"]')).map((el) => ({
      tone: el.getAttribute("data-tone"),
      title: el.getAttribute("title"),
    }));
    expect(nodes).toEqual([
      { tone: "err", title: "失败" },
      { tone: "neutral", title: "已拒绝" },
      { tone: "ok", title: "成功" },
    ]);
    expect(screen.getByText("失败")).toBeInTheDocument();
    expect(screen.getByText("已拒绝")).toBeInTheDocument();
    expect(screen.getByText("审批执行")).toHaveClass("text-info");
  });

  it("allows re-dispatching failed incidents in AlertAgentStrip and shows cooldown + recent actions in ResponsibleAgentControl", async () => {
    let savedBody: Record<string, unknown> | null = null;
    let redispatched = false;
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
      const url = String(input);
      const method = (init?.method ?? "GET").toUpperCase();
      if (url.includes("/ops/alerts/ev-fail/dispatch") && method === "POST") {
        redispatched = true;
        return new Response(
          JSON.stringify({
            id: "inc-new", workspace_id: "ws-1", object_kind: "app", object_id: "app-1", object_name: "orders",
            agent_id: "ag-1", agent_name: "Sentinel SRE", delegated_by: "u-1", trigger_kind: "alert",
            state: "queued", title: "Retry", actions_count: 0,
            started_at: new Date().toISOString(), created_at: new Date().toISOString(), updated_at: new Date().toISOString(),
          }),
          { status: 201, headers: { "Content-Type": "application/json" } },
        );
      }
      if (url.includes("/ops/incidents")) {
        return new Response(
          JSON.stringify([{
            id: "inc-fail", workspace_id: "ws-1", object_kind: "app", object_id: "app-1", object_name: "orders",
            agent_id: "ag-1", agent_name: "Sentinel SRE", delegated_by: "u-1", trigger_kind: "alert",
            state: "failed", title: "Failed run", actions_count: 0,
            started_at: new Date().toISOString(), created_at: new Date().toISOString(), updated_at: new Date().toISOString(),
          }]),
          { status: 200, headers: { "Content-Type": "application/json" } },
        );
      }
      if (url.includes("/ops/objects/app/app-1")) {
        return new Response(
          JSON.stringify({
            resolved: {
              inherited: false,
              assignment: {
                id: "asgn-1", workspace_id: "ws-1", object_kind: "app", object_id: "app-1", object_name: "orders",
                agent_id: "ag-1", agent_name: "Sentinel SRE", agent_enabled: true, assigned_by: "u-1",
                autonomy_mode: "auto", alert_severities: ["critical"], cooldown_seconds: 600, notify_on_action: true,
                recent_incidents_count: 0, recent_actions_count: 1,
                created_at: new Date().toISOString(), updated_at: new Date().toISOString(),
              },
            },
            relevant_permissions: [],
            recent_incidents: [],
            recent_actions: [{
              id: "act-9", workspace_id: "ws-1", agent_id: "ag-1", agent_name: "Sentinel SRE",
              permission_point: "app.instance.restart", http_method: "POST", target_path: "/restart",
              action_label: "Restart orders pods", auth_mode: "pregranted", status_code: 200,
              outcome: "succeeded", duration_ms: 40, notified: true, created_at: new Date().toISOString(),
            }],
          }),
          { status: 200, headers: { "Content-Type": "application/json" } },
        );
      }
      if (url.includes("/agents") && !url.includes("/permissions")) {
        return new Response(JSON.stringify([{ id: "ag-1", name: "Sentinel SRE", enabled: true }]), {
          status: 200, headers: { "Content-Type": "application/json" },
        });
      }
      if (url.includes("/ops/assignments") && method === "PUT") {
        savedBody = JSON.parse(String(init?.body ?? "{}"));
        return new Response(JSON.stringify({ id: "asgn-1" }), { status: 200, headers: { "Content-Type": "application/json" } });
      }
      return new Response(JSON.stringify({}), { status: 200, headers: { "Content-Type": "application/json" } });
    });

    const { unmount } = render(
      wrap(
        <AlertAgentStrip
          event={{
            id: "ev-fail", workspace_id: "ws-1", fingerprint: "fp", rule_name: "CPU High",
            scope_kind: "app", scope_id: "app-1", target_name: "orders", severity: "critical", state: "firing",
            metric_name: "app_cpu_millicores", trigger_expr: "", trigger_value: 100, threshold: 80, operator: ">=",
            labels: {}, annotations: {}, started_at: new Date().toISOString(), last_eval_at: new Date().toISOString(),
            notify_count: 1, silenced: false, created_at: new Date().toISOString(), updated_at: new Date().toISOString(),
          }}
        />,
      ),
    );

    const redispatchBtn = await screen.findByRole("button", { name: "重新派发" });
    fireEvent.click(redispatchBtn);
    await waitFor(() => expect(redispatched).toBe(true));
    unmount();

    render(wrap(<ResponsibleAgentControl objectKind="app" objectId="app-1" objectName="orders" />));
    const chip = await screen.findByText("Sentinel SRE");
    fireEvent.click(chip);

    await waitFor(() => {
      expect(screen.getByText("Restart orders pods")).toBeInTheDocument();
      expect((screen.getByLabelText("派发冷却") as HTMLInputElement).value).toBe("600");
    });
    fireEvent.click(screen.getByRole("button", { name: "保存" }));
    await waitFor(() => expect(savedBody?.cooldown_seconds).toBe(600));
  });
});
