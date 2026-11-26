import { describe, expect, it } from "vitest";
import { render, screen } from "@testing-library/react";
import type { ReactNode } from "react";

import { MachineTable } from "@/components/infra/MachineTable";
import { ToastProvider } from "@/components/ui/toast";
import { I18nProvider } from "@/lib/i18n";
import { SessionProvider } from "@/lib/session";
import { PreferencesProvider } from "@/providers/preferences";
import type { Agent, Machine } from "@/lib/catalog";

/**
 * Bound-agent and version columns in the machine list keep minimal information.
 *
 * - Bound agent shows only an avatar; its name stays in the tooltip/accessible name, and clicking opens the agent detail page.
 * - Version column shows only the version and whether an update exists; local update policy is not repeated per row.
 */

function machine(overrides: Partial<Machine> = {}): Machine {
  return {
    id: "machine-1",
    name: "MacBook-Air.local",
    os: "darwin",
    arch: "arm64",
    daemon_state: "online",
    daemon_version: "0.1.0",
    tools: [],
    registrations: [{ workspace_id: "w1", state: "active" }],
    update_capabilities: ["update-v1"],
    update_policy: "notify",
    update_state: "idle",
    ...overrides,
  } as Machine;
}

function agent(overrides: Partial<Agent> = {}): Agent {
  return {
    id: "agent-1",
    name: "pi",
    machine_id: "machine-1",
    ...overrides,
  } as Agent;
}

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

describe("机器列表 · 绑定 Agent 列", () => {
  it("只渲染头像，Agent 名字不占表格文字", () => {
    render(wrap(<MachineTable machines={[machine()]} agents={[agent()]} nodes={[]} onChanged={() => {}} />));
    expect(screen.queryByText("pi")).toBeNull();
    expect(screen.getByRole("link", { name: "查看 pi 详情" })).toBeTruthy();
  });

  it("点击头像进入该 Agent 的详情页", () => {
    render(wrap(<MachineTable machines={[machine()]} agents={[agent()]} nodes={[]} onChanged={() => {}} />));
    const link = screen.getByRole("link", { name: "查看 pi 详情" });
    expect(link.getAttribute("href")).toBe("#/agents/agent-1");
  });

  it("多台绑定 Agent 各自可点，未绑定时保留空状态", () => {
    const { unmount } = render(
      wrap(
        <MachineTable
          machines={[machine()]}
          agents={[agent(), agent({ id: "agent-2", name: "claude" })]}
          nodes={[]}
          onChanged={() => {}}
        />,
      ),
    );
    expect(screen.getByRole("link", { name: "查看 pi 详情" }).getAttribute("href")).toBe("#/agents/agent-1");
    expect(screen.getByRole("link", { name: "查看 claude 详情" }).getAttribute("href")).toBe("#/agents/agent-2");
    unmount();

    render(wrap(<MachineTable machines={[machine()]} agents={[]} nodes={[]} onChanged={() => {}} />));
    expect(screen.getByText("未绑定智能体")).toBeTruthy();
  });
});

describe("机器列表 · 版本列", () => {
  it("只展示版本号与更新提示，不重复本机更新策略", () => {
    render(
      wrap(
        <MachineTable
          machines={[machine({ daemon_version: "0.1.0" })]}
          agents={[]}
          nodes={[]}
          updateTarget={{ target_version: "0.2.0", artifact_available: true }}
          onChanged={() => {}}
        />,
      ),
    );
    expect(screen.getAllByText("0.1.0").length).toBeGreaterThan(0);
    expect(screen.getByText("可更新到 0.2.0")).toBeTruthy();
    expect(screen.queryByText("仅通知")).toBeNull();
    expect(screen.queryByText("自动更新")).toBeNull();
  });

  it("已是最新版本时只留一句已最新", () => {
    render(
      wrap(
        <MachineTable
          machines={[machine({ daemon_version: "0.2.0" })]}
          agents={[]}
          nodes={[]}
          updateTarget={{ target_version: "0.2.0", artifact_available: true }}
          onChanged={() => {}}
        />,
      ),
    );
    expect(screen.getAllByText("0.2.0").length).toBeGreaterThan(0);
    expect(screen.getByText("已最新")).toBeTruthy();
    expect(screen.queryByText("仅通知")).toBeNull();
  });
});
