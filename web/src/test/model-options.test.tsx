import { describe, expect, it } from "vitest";
import { render, screen } from "@testing-library/react";
import type { ReactNode } from "react";

import { AgentBasicFields } from "@/components/agents/AgentBasicFields";
import { modelOptionOf, modelOptionsOf, modelSelectionPatch } from "@/components/agents/modelOptions";
import { emptyDraft } from "@/components/agents/draft";
import { I18nProvider } from "@/lib/i18n";
import { SessionProvider } from "@/lib/session";
import { PreferencesProvider } from "@/providers/preferences";
import type { Machine, MachineTool } from "@/lib/catalog";

/**
 * Model catalog: use reported models, thinking levels, and fast tiers; fall back to free input when absent.
 */

const codexTool: MachineTool = {
  tool: "codex",
  installed: true,
  version: "0.164.0",
  version_supported: true,
  capabilities: [{ name: "model_select", status: "supported", note: "-m/--model" }],
  models: [
    {
      id: "gpt-5.6-sol",
      label: "GPT-5.6 Sol",
      thinking_levels: ["low", "medium", "xhigh"],
      default_thinking_level: "xhigh",
      fast_tier: "priority",
    },
    { id: "plain-model" },
  ],
};

const claudeTool: MachineTool = {
  tool: "claude-code",
  installed: true,
  version: "2.1.270",
  version_supported: true,
  capabilities: [{ name: "model_select", status: "supported", note: "--model" }],
};

function machine(tool: MachineTool): Machine {
  return {
    id: "machine-1",
    name: "MacBook-Air.local",
    os: "darwin",
    arch: "arm64",
    daemon_state: "online",
    daemon_version: "0.1.0",
    last_seen_at: "2026-11-06T02:50:00Z",
    tools: [tool],
  } as Machine;
}

function wrap(node: ReactNode) {
  return (
    <SessionProvider baseUrl="">
      <PreferencesProvider>
        <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
          {node}
        </I18nProvider>
      </PreferencesProvider>
    </SessionProvider>
  );
}

describe("模型目录映射", () => {
  it("只取工具上报的模型；没有目录时为空", () => {
    expect(modelOptionsOf(codexTool).map((model) => model.id)).toEqual(["gpt-5.6-sol", "plain-model"]);
    expect(modelOptionsOf(claudeTool)).toEqual([]);
    expect(modelOptionOf(modelOptionsOf(codexTool), "missing")).toBeUndefined();
  });

  it("选模型时带上该模型的默认思考等级，并关闭快速模式", () => {
    expect(modelSelectionPatch(modelOptionOf(modelOptionsOf(codexTool), "gpt-5.6-sol"))).toEqual({
      model: "gpt-5.6-sol",
      thinking_level: "xhigh",
      fast_mode: false,
    });
    expect(modelSelectionPatch(modelOptionOf(modelOptionsOf(codexTool), "plain-model"))).toEqual({
      model: "plain-model",
      thinking_level: "",
      fast_mode: false,
    });
    expect(modelSelectionPatch(undefined)).toEqual({ model: "", thinking_level: "", fast_mode: false });
  });
});

describe("Agent 配置按上报值选择", () => {
  const base = { ...emptyDraft(), machine_id: "machine-1", name: "Forge" };

  it("目录存在时模型是选择项，显示工具给出的展示名", () => {
    render(
      wrap(
        <AgentBasicFields
          draft={{ ...base, tool: "codex", model: "gpt-5.6-sol", thinking_level: "medium", fast_mode: true }}
          machines={[machine(codexTool)]}
          errors={{}}
          onChange={() => {}}
        />,
      ),
    );
    expect(screen.getByText("GPT-5.6 Sol")).toBeTruthy();
    // This model reports thinking levels and a fast tier, so both controls are shown.
    expect(screen.getByText("思考等级")).toBeTruthy();
    expect(screen.getByLabelText("快速模式")).toBeTruthy();
  });

  it("创建表单也能选择模型上报的思考等级", () => {
    render(
      wrap(
        <AgentBasicFields
          layout="create"
          draft={{
            ...base,
            tool: "codex",
            model: "gpt-5.6-sol",
            thinking_level: "medium",
            runtime_kind: "machine",
          }}
          machines={[machine(codexTool)]}
          errors={{}}
          onChange={() => {}}
        />,
      ),
    );
    expect(screen.getByText("思考等级")).toBeTruthy();
    expect((screen.getByLabelText("思考等级") as HTMLElement).textContent).toContain("medium");
  });

  it("创建官方运行时智能体也能选择思考等级", () => {
    render(
      wrap(
        <AgentBasicFields
          layout="create"
          draft={{ ...base, runtime_kind: "official", machine_id: "", model: "reasoner" }}
          machines={[]}
          models={[{ id: "reasoner", name: "Reasoner", reasoning: true, thinking_levels: ["low", "high"] }]}
          modelServiceConfigured
          errors={{}}
          onChange={() => {}}
        />,
      ),
    );
    expect(screen.getByText("思考等级")).toBeTruthy();
  });

  it("没有快速档位的模型不出现快速模式开关", () => {
    render(
      wrap(
        <AgentBasicFields
          draft={{ ...base, tool: "codex", model: "plain-model" }}
          machines={[machine(codexTool)]}
          errors={{}}
          onChange={() => {}}
        />,
      ),
    );
    expect(screen.queryByLabelText("快速模式")).toBeNull();
    expect(screen.queryByText("思考等级")).toBeNull();
  });

  it("工具没有上报目录时退回自由填写，不给伪造选项", () => {
    render(
      wrap(
        <AgentBasicFields
          draft={{ ...base, tool: "claude-code", model: "sonnet" }}
          machines={[machine(claudeTool)]}
          errors={{}}
          onChange={() => {}}
        />,
      ),
    );
    const input = screen.getByPlaceholderText("例如：claude-sonnet-5") as HTMLInputElement;
    expect(input.value).toBe("sonnet");
    expect(screen.queryByLabelText("快速模式")).toBeNull();
  });
});

