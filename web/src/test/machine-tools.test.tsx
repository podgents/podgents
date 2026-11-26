import { describe, expect, it } from "vitest";
import { fireEvent, render, screen, within } from "@testing-library/react";
import type { ReactNode } from "react";

import { MachineTable } from "@/components/infra/MachineTable";
import { ToastProvider } from "@/components/ui/toast";
import { installedTools } from "@/components/agents/runtime";
import { I18nProvider } from "@/lib/i18n";
import { SessionProvider } from "@/lib/session";
import { PreferencesProvider } from "@/providers/preferences";
import type { Machine, MachineTool } from "@/lib/catalog";

/**
 * The machine list only shows execution tools actually installed on this machine;
 * uninstalled clients stay hidden as the supported tool set keeps growing.
 */

function machine(tools: MachineTool[]): Machine {
  return {
    id: "machine-1",
    name: "MacBook-Air.local",
    os: "darwin",
    arch: "arm64",
    daemon_state: "online",
    daemon_version: "0.1.0",
    last_seen_at: "2026-11-06T02:50:00Z",
    tools,
  } as Machine;
}

const claude: MachineTool = {
  tool: "claude-code",
  installed: true,
  version: "2.1.270",
  authenticated: true,
  version_supported: true,
};
const codex: MachineTool = { tool: "codex", installed: false, reason: "not_installed" };
const pi: MachineTool = { tool: "pi", installed: true, version: "1.4.3", version_supported: true };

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

describe("installedTools", () => {
  it("只返回已安装的工具，未安装的客户端不进入界面数据", () => {
    expect(installedTools(machine([claude, codex, pi])).map((tool) => tool.tool)).toEqual(["claude-code", "pi"]);
  });

  it("版本未验证但已安装的工具仍然展示", () => {
    const candidate: MachineTool = { tool: "pi", installed: true, version: "1.3.0", version_supported: false };
    expect(installedTools(machine([candidate])).map((tool) => tool.tool)).toEqual(["pi"]);
  });

  it("没有已安装工具时为空，交给界面的空状态", () => {
    expect(installedTools(machine([codex]))).toEqual([]);
    expect(installedTools(machine([]))).toEqual([]);
    expect(installedTools(undefined)).toEqual([]);
  });
});

describe("机器工具列", () => {
  it("只渲染已安装的工具，未安装不出现「未安装」标记", () => {
    render(wrap(<MachineTable machines={[machine([claude, codex, pi])]} agents={[]} nodes={[]} onChanged={() => {}} />));
    expect(screen.getByRole("button", { name: "查看 Claude Code 详情" })).toBeTruthy();
    expect(screen.getByRole("button", { name: "查看 Pi 详情" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: /Codex/ })).toBeNull();
    expect(screen.queryByText("未安装")).toBeNull();
  });

  it("每个已安装工具只渲染一枚可打开的图标，不再展开能力层", () => {
    render(wrap(<MachineTable machines={[machine([claude, codex, pi])]} agents={[]} nodes={[]} onChanged={() => {}} />));
    expect(screen.getByRole("button", { name: "查看 Claude Code 详情" })).toBeTruthy();
    expect(screen.getByRole("button", { name: "查看 Pi 详情" })).toBeTruthy();
    expect(screen.queryByText("工具能力")).toBeNull();
    expect(screen.queryByText("收起")).toBeNull();
  });

  it("点击工具图标在弹窗里看版本、能力与统计", () => {
    render(wrap(<MachineTable machines={[machine([claude, codex, pi])]} agents={[]} nodes={[]} onChanged={() => {}} />));
    fireEvent.click(screen.getByRole("button", { name: "查看 Claude Code 详情" }));
    const dialog = screen.getByRole("dialog");
    expect(within(dialog).getByText("Claude Code")).toBeTruthy();
    expect(within(dialog).getByText("2.1.270")).toBeTruthy();
    expect(within(dialog).getByText("可用")).toBeTruthy();
    expect(within(dialog).getByText("统计")).toBeTruthy();
    expect(within(dialog).getByText("近 7 天 · 当前空间")).toBeTruthy();
    expect(within(dialog).getByText("运行")).toBeTruthy();
    expect(within(dialog).getByText("成功率")).toBeTruthy();
    expect(within(dialog).getByText("中位耗时")).toBeTruthy();
    expect(within(dialog).getByText("运行活动")).toBeTruthy();
    expect(within(dialog).getByText("Token 用量")).toBeTruthy();
    expect(within(dialog).getByText("缓存创建")).toBeTruthy();
    expect(within(dialog).getByText("按智能体")).toBeTruthy();
  });

  it("工具超过上限时折叠成 +N，列宽不随工具数量增长", () => {
    const many = ["claude-code", "pi", "qoder", "cursor", "kimi", "grok", "dsh"].map((tool) => ({
      tool: tool as MachineTool["tool"],
      installed: true,
      version: "1.0.0",
      authenticated: true,
      version_supported: true,
    }));
    render(wrap(<MachineTable machines={[machine(many)]} agents={[]} nodes={[]} onChanged={() => {}} />));
    // Show the first 5 directly; collapse the rest into +N.
    expect(screen.getAllByRole("button", { name: /^查看 .+ 详情$/ })).toHaveLength(5);
    const more = screen.getByRole("button", { name: "另外 2 个执行工具" });
    fireEvent.click(more);
    expect(screen.getAllByRole("button", { name: /^查看 .+ 详情$/ })).toHaveLength(7);
  });

  it("从 +N 浮层里点工具，同样打开详情", () => {
    const many = ["claude-code", "pi", "qoder", "cursor", "kimi", "grok"].map((tool) => ({
      tool: tool as MachineTool["tool"],
      installed: true,
      version: "1.0.0",
      authenticated: true,
      version_supported: true,
    }));
    render(wrap(<MachineTable machines={[machine(many)]} agents={[]} nodes={[]} onChanged={() => {}} />));
    fireEvent.click(screen.getByRole("button", { name: "另外 1 个执行工具" }));
    fireEvent.click(screen.getByRole("button", { name: "查看 Grok Build CLI 详情" }));
    expect(within(screen.getByRole("dialog")).getByText("Grok Build CLI")).toBeTruthy();
  });

  it("全部未安装时给出空状态，不列三个未安装客户端", () => {
    render(wrap(<MachineTable machines={[machine([codex])]} agents={[]} nodes={[]} onChanged={() => {}} />));
    expect(screen.getByText("未检测到已安装工具")).toBeTruthy();
    expect(screen.queryByText("未安装")).toBeNull();
  });
});
