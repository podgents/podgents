import { describe, expect, it, vi } from "vitest";
import { render, screen, waitFor } from "@testing-library/react";

import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";
import type { OpsActionRecord, OpsAssignment } from "@/lib/ops";

/**
 * Agent rail ops panels:
 * - guarded objects and recent records live in separate cards, so a record list never sits
 *   under a "guarded objects" heading with a zero count;
 * - a panel without anything to show stays out of the rail entirely.
 */

const lists = vi.hoisted(() => ({
  assignments: [] as unknown[],
  incidents: [] as unknown[],
  actions: [] as unknown[],
}));

vi.mock("@/lib/session", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/session")>();
  return {
    ...actual,
    useSession: () => ({ config: { baseUrl: "", workspaceId: "w1", token: "t" } }),
  };
});

vi.mock("@/lib/ops", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/ops")>();
  return {
    ...actual,
    listOpsAssignments: async () => lists.assignments,
    listOpsIncidents: async () => lists.incidents,
    listOpsActions: async () => lists.actions,
    subscribeOpsChanges: () => () => undefined,
  };
});

const { AgentOpsSection } = await import("@/components/ops/AgentOpsSection");

const ASSIGNMENT = {
  id: "as1",
  object_kind: "machine",
  object_id: "m-12345678",
  object_name: "edge-01",
  agent_id: "a1",
  agent_name: "值守",
  autonomy_mode: "auto",
  alert_severities: [],
  cooldown_seconds: 0,
  notify_on_action: true,
  created_at: "2026-11-30T00:00:00Z",
  updated_at: "2026-11-30T00:00:00Z",
} as unknown as OpsAssignment;

const ACTION = {
  id: "ac1",
  workspace_id: "w1",
  agent_id: "a1",
  agent_name: "值守",
  permission_point: "app.instance.restart",
  action_label: "Restart instances",
  object_kind: "app",
  object_id: "app-1",
  object_name: "checkout-api",
  auth_mode: "pregranted",
  outcome: "succeeded",
  created_at: new Date(Date.now() - 60_000).toISOString(),
} as unknown as OpsActionRecord;

function wrap(node: React.ReactNode) {
  return render(
    <PreferencesProvider>
      <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
        {node}
      </I18nProvider>
    </PreferencesProvider>,
  );
}

describe("Agent 运维侧栏", () => {
  it("有运维记录但未负责任何对象时只显示记录卡片", async () => {
    lists.assignments = [];
    lists.incidents = [];
    lists.actions = [ACTION];

    wrap(<AgentOpsSection agentId="a1" />);

    await waitFor(() => expect(screen.getByRole("heading", { name: "近期运维记录" })).toBeTruthy());
    expect(screen.queryByRole("heading", { name: "负责的运维对象" })).toBeNull();
    expect(screen.getByText(/checkout-api/)).toBeTruthy();
  });

  it("负责任对象单独成卡片并标出对象名", async () => {
    lists.assignments = [ASSIGNMENT];
    lists.incidents = [];
    lists.actions = [];

    wrap(<AgentOpsSection agentId="a1" />);

    await waitFor(() => expect(screen.getByRole("heading", { name: "负责的运维对象" })).toBeTruthy());
    expect(screen.getByText("edge-01")).toBeTruthy();
    expect(screen.queryByRole("heading", { name: "近期运维记录" })).toBeNull();
  });

  it("没有运维数据时不占位", async () => {
    lists.assignments = [];
    lists.incidents = [];
    lists.actions = [];

    const { container } = wrap(<AgentOpsSection agentId="a1" />);

    await waitFor(() => expect(screen.queryByRole("heading", { name: "负责的运维对象" })).toBeNull());
    expect(container.textContent).not.toContain("近期运维记录");
  });
});
