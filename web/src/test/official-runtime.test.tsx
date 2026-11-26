import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import type { ReactNode } from "react";

import { AgentBasicFields } from "@/components/agents/AgentBasicFields";
import { emptyDraft } from "@/components/agents/draft";
import { I18nProvider } from "@/lib/i18n";
import { SessionProvider } from "@/lib/session";
import { PreferencesProvider } from "@/providers/preferences";

/**
 * The official runtime replaces machine and tool with the workspace model endpoint: the form must
 * offer only models that endpoint lists, and switching to it pins the tool to Pi.
 */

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

const models = [
  { id: "fast", name: "Fast" },
  { id: "reasoner", name: "Reasoner", reasoning: true },
];

describe("官方运行时", () => {
  it("选官方运行时后不再要求机器，模型来自工作空间模型服务", () => {
    const draft = { ...emptyDraft(), name: "Forge", runtime_kind: "official" as const, tool: "pi" as const };
    render(wrap(<AgentBasicFields
          draft={draft}
          machines={[]}
          models={models}
          modelServiceConfigured
          errors={{}}
          onChange={() => {}}
        />));

    expect(screen.queryByLabelText("执行机器")).toBeNull();
    expect(screen.queryByLabelText("执行工具")).toBeNull();

    fireEvent.click(screen.getByRole("combobox", { name: "模型" }));
    expect(screen.getByRole("option", { name: "Reasoner" })).toBeTruthy();
  });

  it("从自选机器切到官方运行时会固定使用 Pi", () => {
    const draft = { ...emptyDraft(), name: "Forge" };
    const onChange = vi.fn();
    render(
      wrap(
        <AgentBasicFields
          draft={draft}
          machines={[]}
          models={models}
          modelServiceConfigured
          errors={{}}
          onChange={onChange}
        />,
      ),
    );

    fireEvent.click(screen.getByText("官方运行时"));
    expect(onChange).toHaveBeenCalledWith(
      expect.objectContaining({ runtime_kind: "official", tool: "pi", machine_id: "" }),
    );
  });

  it("平台关闭官方运行时后不再提供该选项", () => {
    const draft = { ...emptyDraft(), name: "Forge" };
    render(
      wrap(
        <AgentBasicFields
          draft={draft}
          machines={[]}
          models={models}
          modelServiceConfigured
          officialRuntimeEnabled={false}
          errors={{}}
          onChange={() => {}}
        />,
      ),
    );

    expect(screen.queryByText("官方运行时")).toBeNull();
    expect(screen.getByText("自选机器")).toBeTruthy();
  });

  it("从官方切回自选机器时清掉官方机器 id", () => {
    const draft = {
      ...emptyDraft(),
      name: "Forge",
      runtime_kind: "official" as const,
      tool: "pi" as const,
      machine_id: "official-machine",
    };
    const onChange = vi.fn();
    render(
      wrap(
        <AgentBasicFields
          draft={draft}
          machines={[]}
          models={models}
          modelServiceConfigured
          errors={{}}
          onChange={onChange}
        />,
      ),
    );

    fireEvent.click(screen.getByText("自选机器"));
    expect(onChange).toHaveBeenCalledWith(expect.objectContaining({ runtime_kind: "machine", machine_id: "" }));
  });
});
