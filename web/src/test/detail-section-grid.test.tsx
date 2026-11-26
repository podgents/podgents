import { describe, expect, it, vi } from "vitest";
import { render, screen } from "@testing-library/react";
import type { ReactNode } from "react";

import { MachineDetailPage } from "@/components/infra/MachineDetail";
import { ClusterDetailPage } from "@/components/infra/ClusterDetail";
import { SectionCard } from "@/components/shell/ModulePage";
import { ToastProvider } from "@/components/ui/toast";
import { I18nProvider } from "@/lib/i18n";
import { SessionProvider } from "@/lib/session";
import { PreferencesProvider } from "@/providers/preferences";
import type { Agent, Machine, MachineTool } from "@/lib/catalog";
import type { Cluster, ClusterNode } from "@/lib/infra";

/**
 * Detail pages built from several section cards keep every card on a fixed row height and scroll
 * its body, so a long tool or node list cannot push the neighbouring cards out of line.
 */

function wrap(node: ReactNode) {
  return render(
    <SessionProvider baseUrl="">
      <PreferencesProvider>
        <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
          <ToastProvider>{node}</ToastProvider>
        </I18nProvider>
      </PreferencesProvider>
    </SessionProvider>,
  );
}

const tool: MachineTool = {
  tool: "claude-code",
  installed: true,
  version: "2.1.270",
  authenticated: true,
  version_supported: true,
};

const machine = {
  id: "machine-1",
  name: "构建机",
  hostname: "build-01.lan",
  os: "linux",
  arch: "amd64",
  daemon_state: "online",
  daemon_version: "0.1.0",
  last_seen_at: "2026-11-09T08:00:00Z",
  created_at: "2026-11-01T08:00:00Z",
  tools: [tool],
} as Machine;

const agents = [{ id: "agent-1", name: "pi", machine_id: "machine-1" } as Agent];

const node = { id: "node-1", cluster_id: "cluster-1", name: "build-01.lan", role: "worker", state: "ready", ready: true } as ClusterNode;

const cluster = { id: "cluster-1", name: "hz-c1", origin: "created", state: "ready" } as Cluster;

function sectionBodies() {
  const grid = document.querySelector("[data-section-grid]");
  expect(grid).toBeTruthy();
  return { grid: grid as HTMLElement, bodies: [...(grid as HTMLElement).querySelectorAll("[data-section-body]")] as HTMLElement[] };
}

describe("区块卡片的固定尺寸与内部滚动", () => {
  it("标题留在卡片顶部，内容区在卡片内滚动", () => {
    wrap(
      <SectionCard scroll title="执行工具" count={2}>
        <p>row</p>
      </SectionCard>,
    );

    const body = screen.getByText("row").closest("[data-section-body]") as HTMLElement;
    expect(body).toHaveClass("min-h-0", "overflow-y-auto", "overscroll-contain");
    expect(body.contains(screen.getByRole("heading", { level: 2, name: "执行工具" }))).toBe(false);
  });

  it("机器详情页的四个分区等高，各自内部滚动", () => {
    wrap(
      <MachineDetailPage
        machine={machine}
        agents={agents}
        nodes={[node]}
        clusters={[cluster]}
        onBack={() => {}}
        onChanged={() => {}}
      />,
    );

    const { grid, bodies } = sectionBodies();
    expect(grid).toHaveClass("desk:auto-rows-[360px]", "desk:grid-cols-2");
    expect(bodies).toHaveLength(4);
    for (const body of bodies) expect(body).toHaveClass("overflow-y-auto");
  });

  it("集群详情页的分区同样等高并在内部滚动", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => new Response(JSON.stringify([]), { status: 200, headers: { "Content-Type": "application/json" } })),
    );

    wrap(
      <ClusterDetailPage
        cluster={cluster}
        clusters={[cluster]}
        machines={[machine]}
        environments={[]}
        onBack={() => {}}
        onChanged={() => {}}
      />,
    );

    await screen.findByRole("heading", { level: 2, name: "节点" });
    const { grid, bodies } = sectionBodies();
    expect(grid).toHaveClass("desk:auto-rows-[360px]");
    expect(bodies).toHaveLength(5);
    for (const body of bodies) expect(body).toHaveClass("overflow-y-auto");
  });
});
