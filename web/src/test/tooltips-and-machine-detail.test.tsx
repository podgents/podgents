import { describe, expect, it, vi } from "vitest";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";

import { MachineDetailPage, MachineRenameDialog } from "@/components/infra/MachineDetail";
import { MachineTable } from "@/components/infra/MachineTable";
import { ToastProvider } from "@/components/ui/toast";
import { I18nProvider } from "@/lib/i18n";
import { SessionProvider } from "@/lib/session";
import { PreferencesProvider } from "@/providers/preferences";
import type { Agent, Machine, MachineTool } from "@/lib/catalog";
import type { Cluster, ClusterNode } from "@/lib/infra";

const claude: MachineTool = {
  tool: "claude-code",
  installed: true,
  version: "2.1.270",
  authenticated: true,
  version_supported: true,
};

function machine(overrides: Partial<Machine> = {}): Machine {
  return {
    id: "machine-1",
    name: "构建机",
    hostname: "build-01.lan",
    os: "linux",
    arch: "amd64",
    daemon_state: "online",
    daemon_version: "0.1.0",
    last_seen_at: "2026-11-09T08:00:00Z",
    created_at: "2026-11-01T08:00:00Z",
    tools: [claude],
    registrations: [{ workspace_id: "w1", state: "active" }],
    ...overrides,
  } as Machine;
}

function agent(overrides: Partial<Agent> = {}): Agent {
  return { id: "agent-1", name: "pi", machine_id: "machine-1", ...overrides } as Agent;
}

const cluster: Cluster = { id: "cluster-1", name: "hz-c1", origin: "created", state: "ready" } as Cluster;

const node: ClusterNode = {
  id: "node-1",
  cluster_id: "cluster-1",
  name: "build-01.lan",
  role: "worker",
  state: "ready",
  machine_id: "machine-1",
  machine_daemon_state: "online",
  ready: true,
  schedulable: true,
  version: 1,
  created_at: "2026-11-01T00:00:00Z",
  updated_at: "2026-11-01T00:00:00Z",
} as ClusterNode;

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

describe("悬停展示名称", () => {
  it("执行工具图标悬停时给出工具名与版本", async () => {
    render(wrap(<MachineTable machines={[machine()]} agents={[]} nodes={[]} onChanged={() => {}} />));
    const tile = screen.getByRole("button", { name: "查看 Claude Code 详情" });

    fireEvent.focus(tile);

    const tip = await screen.findByRole("tooltip");
    expect(tip.textContent).toBe("Claude Code 2.1.270");
    // Avoid slow native browser title tooltips.
    expect(tile.getAttribute("title")).toBeNull();
  });

  it("绑定 Agent 头像悬停时给出 Agent 名", async () => {
    render(wrap(<MachineTable machines={[machine()]} agents={[agent()]} nodes={[]} onChanged={() => {}} />));
    const avatar = screen.getByRole("link", { name: "查看 pi 详情" });

    fireEvent.focus(avatar);

    const tip = await screen.findByRole("tooltip");
    expect(tip.textContent).toBe("pi");
  });
});

describe("机器详情", () => {
  it("机器卡片整块链接到详情页", () => {
    render(
      wrap(
        <MachineTable
          machines={[machine()]}
          agents={[agent()]}
          nodes={[node]}
          onChanged={() => {}}
        />,
      ),
    );

    const link = screen.getByRole("link", { name: "查看机器 构建机 详情" });
    expect(link.getAttribute("href")).toBe("#/infra/machines/machine-1");
  });

  it("详情页保留主机名、执行工具、集群节点与绑定 Agent", () => {
    render(
      wrap(
        <MachineDetailPage
          machine={machine()}
          agents={[agent()]}
          nodes={[node]}
          clusters={[cluster]}
          onBack={() => {}}
          onChanged={() => {}}
        />,
      ),
    );

    // Hostname appears in both the header subtitle and the Hostname field.
    expect(screen.getAllByText("build-01.lan").length).toBeGreaterThan(0);
    expect(screen.getByText("Claude Code")).toBeTruthy();
    expect(screen.getByText("2.1.270")).toBeTruthy();
    expect(screen.getByText("hz-c1")).toBeTruthy();
    expect(screen.getByText("pi")).toBeTruthy();
  });

  it("没有绑定关系时给出明确的空状态，不留空面板", () => {
    render(
      wrap(
        <MachineDetailPage
          machine={machine()}
          agents={[]}
          nodes={[]}
          clusters={[]}
          onBack={() => {}}
          onChanged={() => {}}
        />,
      ),
    );
    expect(screen.getByText("还没有加入集群")).toBeTruthy();
    expect(screen.getByText("未绑定智能体")).toBeTruthy();
  });
});

describe("机器重命名", () => {
  it("保存时只提交新的显示名", async () => {
    const fetchMock = vi.fn(async () => new Response(JSON.stringify({ machine_id: "machine-1", name: "打包机", version: 2 }), { status: 200, headers: { "Content-Type": "application/json" } }));
    vi.stubGlobal("fetch", fetchMock);
    const onRenamed = vi.fn();
    const onClose = vi.fn();

    render(wrap(<MachineRenameDialog machine={machine()} onClose={onClose} onRenamed={onRenamed} />));

    const input = screen.getByLabelText("机器名称") as HTMLInputElement;
    expect(input.value).toBe("构建机");
    // Nothing to save when unchanged.
    expect((screen.getByRole("button", { name: "保存" }) as HTMLButtonElement).disabled).toBe(true);

    fireEvent.change(input, { target: { value: "  打包机  " } });
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: "保存" }));
    });

    await waitFor(() => expect(onRenamed).toHaveBeenCalled());
    const [url, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    expect(url).toContain("/machines/machine-1");
    expect(init.method).toBe("PATCH");
    expect(JSON.parse(String(init.body))).toEqual({ name: "打包机" });
    expect(onClose).toHaveBeenCalled();
  });

  it("清空名称时不给保存，避免提交空名", () => {
    render(wrap(<MachineRenameDialog machine={machine()} onClose={() => {}} onRenamed={() => {}} />));
    const input = screen.getByLabelText("机器名称");
    fireEvent.change(input, { target: { value: "   " } });
    expect((screen.getByRole("button", { name: "保存" }) as HTMLButtonElement).disabled).toBe(true);
  });
});

