import { describe, expect, it } from "vitest";
import { render, screen } from "@testing-library/react";
import type { ReactNode } from "react";

import { MachineDetailPage } from "@/components/infra/MachineDetail";
import { ToastProvider } from "@/components/ui/toast";
import { I18nProvider } from "@/lib/i18n";
import { SessionProvider } from "@/lib/session";
import { PreferencesProvider } from "@/providers/preferences";
import type { Agent, Machine } from "@/lib/catalog";
import type { ClusterNode } from "@/lib/infra";

/**
 * A machine detail is scoped to one machine: the workspace-wide Agent and node lists contain every
 * record, and only the ones naming this machine belong on the page.
 */

function wrap(node: ReactNode) {
  return (
    <SessionProvider baseUrl="">
      <PreferencesProvider>
        <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
          <ToastProvider>{node}</ToastProvider>
        </I18nProvider>
      </PreferencesProvider>
    </SessionProvider>
  );
}

function machine(id: string, name: string): Machine {
  return {
    id,
    name,
    os: "linux",
    arch: "amd64",
    daemon_state: "online",
    daemon_version: "0.1.2",
    tools: [],
    runtime_skills: [],
    registrations: [{ workspace_id: "w1", state: "active" }],
    created_at: "",
    version: 1,
  };
}

function agent(id: string, name: string, machineId: string): Agent {
  return { id, name, machine_id: machineId, tool: "claude-code", enabled: true } as Agent;
}

function node(id: string, name: string, machineId: string): ClusterNode {
  return {
    id,
    name,
    cluster_id: "cluster-1",
    machine_id: machineId,
    role: "worker",
    state: "ready",
    ready: true,
  } as ClusterNode;
}

describe("机器详情", () => {
  it("只列出属于这台机器的 Agent 与集群节点", () => {
    render(
      wrap(
        <MachineDetailPage
          machine={machine("m1", "build-01")}
          agents={[agent("a1", "Scout", "m1"), agent("a2", "Elsewhere", "m2")]}
          nodes={[node("n1", "node-01", "m1"), node("n2", "node-02", "m2")]}
          clusters={[]}
          onBack={() => {}}
          onChanged={() => {}}
        />,
      ),
    );

    expect(screen.getByText("Scout")).toBeTruthy();
    expect(screen.getByText("node-01")).toBeTruthy();
    expect(screen.queryByText("Elsewhere")).toBeNull();
    expect(screen.queryByText("node-02")).toBeNull();
  });
});
