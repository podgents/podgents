import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import type { ReactNode } from "react";

import { AgentBasicFields } from "@/components/agents/AgentBasicFields";
import { emptyDraft } from "@/components/agents/draft";
import { I18nProvider } from "@/lib/i18n";
import { SessionProvider } from "@/lib/session";
import { PreferencesProvider } from "@/providers/preferences";
import type { Machine, MachineTool } from "@/lib/catalog";

/**
 * A reported catalog can be large (pi lists hundreds of models), so picking one needs a search box;
 * and because the catalog comes from machine detection, the picker can ask for a re-detection.
 */

const piTool: MachineTool = {
  tool: "pi",
  installed: true,
  version: "1.0.0",
  version_supported: true,
  capabilities: [{ name: "model_select", status: "supported", note: "--model" }],
  models: [
    { id: "magpie/opencode-go/glm-5.2", label: "GLM 5.2", thinking_levels: ["low", "high"] },
    { id: "magpie/opencode-go/kimi-k3", label: "Kimi K3" },
    { id: "codex-custom/gpt-6-sol", label: "GPT-6 Sol" },
  ],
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

const base = { ...emptyDraft(), machine_id: "machine-1", name: "Forge", tool: "pi" as const };

describe("模型选择", () => {
  it("打开后可以按片段搜索目录里的模型", () => {
    render(wrap(<AgentBasicFields draft={{ ...base }} machines={[machine(piTool)]} errors={{}} onChange={() => {}} />));

    fireEvent.click(screen.getByRole("combobox", { name: "模型" }));
    fireEvent.change(screen.getByPlaceholderText("搜索模型"), { target: { value: "glm" } });

    expect(screen.getByText("GLM 5.2")).toBeTruthy();
    expect(screen.queryByText("GPT-6 Sol")).toBeNull();
  });

  it("选中模型时带上该模型的默认思考等级", () => {
    const onChange = vi.fn();
    render(wrap(<AgentBasicFields draft={{ ...base }} machines={[machine(piTool)]} errors={{}} onChange={onChange} />));

    fireEvent.click(screen.getByRole("combobox", { name: "模型" }));
    fireEvent.click(screen.getByText("Kimi K3"));

    expect(onChange).toHaveBeenCalledWith({
      model: "magpie/opencode-go/kimi-k3",
      thinking_level: "",
      fast_mode: false,
    });
  });

  it("刷新按钮请机器重新探测工具目录", () => {
    const onProbeTools = vi.fn();
    render(
      wrap(
        <AgentBasicFields
          draft={{ ...base }}
          machines={[machine(piTool)]}
          errors={{}}
          onChange={() => {}}
          onProbeTools={onProbeTools}
        />,
      ),
    );

    fireEvent.click(screen.getByLabelText("重新探测模型"));
    expect(onProbeTools).toHaveBeenCalledTimes(1);
  });

  it("探测进行中时刷新按钮禁用，不会重复发起", () => {
    render(
      wrap(
        <AgentBasicFields
          draft={{ ...base }}
          machines={[machine(piTool)]}
          errors={{}}
          onChange={() => {}}
          onProbeTools={() => {}}
          probingTools
        />,
      ),
    );

    expect((screen.getByLabelText("重新探测模型") as HTMLButtonElement).disabled).toBe(true);
  });
});
