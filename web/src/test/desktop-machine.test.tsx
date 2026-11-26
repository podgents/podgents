import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import type { ReactNode } from "react";

import { AgentBasicFields } from "@/components/agents/AgentBasicFields";
import { activeMachines } from "@/components/agents/runtime";
import { managesOwnDaemon } from "@/components/infra/DaemonUpdate";
import { emptyDraft } from "@/components/agents/draft";
import { I18nProvider } from "@/lib/i18n";
import type { Machine } from "@/lib/catalog";
import { SessionProvider } from "@/lib/session";
import { PreferencesProvider } from "@/providers/preferences";

/**
 * The Daemon bundled with the desktop app is a machine like any other: an Agent binds to it and
 * picks a tool. Its catalog only lists the clients the user installed, because the app's own Pi
 * belongs to the local runtime; every machine tool, Pi included, keeps its own model catalog.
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

const models = [{ id: "fast", name: "Fast" }];

const desktopMachine: Machine = {
  id: "desk",
  kind: "desktop",
  name: "MacBook",
  os: "darwin",
  arch: "arm64",
  daemon_state: "online",
  tools: [
    {
      tool: "pi",
      installed: true,
      version: "1.5.2",
      capabilities: [{ name: "model_select", status: "supported" }],
      models: [{ id: "pi-pro", label: "Pi Pro", thinking_levels: ["low", "high"] }],
    },
  ],
  runtime_skills: [],
  registrations: [],
  created_at: "",
  version: 1,
};

const unboundMachine: Machine = {
  ...desktopMachine,
  id: "gone",
  daemon_state: "offline",
  registrations: [{ workspace_id: "ws", state: "revoked" }],
};

describe("桌面端自带的机器", () => {
  it("已解绑的机器不出现在执行机器选择里", () => {
    expect(activeMachines([desktopMachine, unboundMachine]).map((machine) => machine.id)).toEqual(["desk"]);

    const draft = { ...emptyDraft(), name: "Scout", runtime_kind: "machine" as const, machine_id: "" };
    render(
      wrap(
        <AgentBasicFields
          draft={draft}
          machines={[unboundMachine]}
          models={models}
          modelServiceConfigured
          errors={{}}
          onChange={() => {}}
        />,
      ),
    );

    expect(screen.getByLabelText("执行机器").hasAttribute("disabled")).toBe(true);
  });

  it("已绑在解绑机器上的 Agent 仍显示当前机器", () => {
    // Hiding the bound machine would leave the field blank while the saved value stays behind.
    const draft = { ...emptyDraft(), name: "Scout", runtime_kind: "machine" as const, machine_id: unboundMachine.id };
    render(
      wrap(
        <AgentBasicFields
          draft={draft}
          machines={[unboundMachine]}
          models={models}
          modelServiceConfigured
          errors={{}}
          onChange={() => {}}
        />,
      ),
    );

    const trigger = screen.getByLabelText("执行机器");
    expect(trigger.hasAttribute("disabled")).toBe(false);
    fireEvent.keyDown(trigger, { key: "ArrowDown" });
    const option = screen
      .getAllByText("MacBook · 离线")
      .map((node) => node.closest("[data-slot='select-item']"))
      .find(Boolean);
    expect(option?.getAttribute("data-disabled")).not.toBeNull();
  });

  it("绑定这台机器时仍可选择机器与工具", () => {
    const draft = { ...emptyDraft(), name: "Scout", runtime_kind: "machine" as const, machine_id: "desk", tool: "pi" as const };
    render(
      wrap(
        <AgentBasicFields draft={draft} machines={[desktopMachine]} models={models} modelServiceConfigured errors={{}} onChange={() => {}} />,
      ),
    );

    expect(screen.getByLabelText("执行机器")).toBeTruthy();
    expect(screen.getByText("执行工具")).toBeTruthy();
  });

  it("自选机器上的 Pi 使用机器探测到的模型", () => {
    const draft = {
      ...emptyDraft(),
      name: "Scout",
      runtime_kind: "machine" as const,
      machine_id: "desk",
      tool: "pi" as const,
      model: "pi-pro",
    };
    render(
      wrap(
        <AgentBasicFields draft={draft} machines={[desktopMachine]} models={models} modelServiceConfigured errors={{}} onChange={() => {}} />,
      ),
    );

    expect(screen.getByText("Pi Pro")).toBeTruthy();
    expect(screen.queryByText("Fast")).toBeNull();
  });

  it("桌面机器的工具提示说明自带 Pi 只服务本地运行时", () => {
    const draft = { ...emptyDraft(), name: "Scout", runtime_kind: "machine" as const, machine_id: "desk", tool: "pi" as const };
    render(
      wrap(
        <AgentBasicFields draft={draft} machines={[desktopMachine]} models={models} modelServiceConfigured errors={{}} onChange={() => {}} />,
      ),
    );

    expect(screen.getByRole("button", { name: /桌面端自带的 Pi/ })).toBeTruthy();
  });

  it("桌面端的 Daemon 不进入更新范围", () => {
    // The app replaces the binary, so even a device that reports the update capability stays out.
    expect(managesOwnDaemon({ ...desktopMachine, update_capabilities: ["update-v1"] })).toBe(false);
    expect(managesOwnDaemon({ ...desktopMachine, kind: "user", update_capabilities: ["update-v1"] })).toBe(true);
  });

  it("这台机器上的 Agent 可以是公开的", () => {
    const draft = { ...emptyDraft(), name: "Scout", runtime_kind: "machine" as const, machine_id: "desk", tool: "pi" as const };
    const onChange = vi.fn();
    render(
      wrap(
        <AgentBasicFields
          draft={draft}
          machines={[desktopMachine]}
          models={models}
          modelServiceConfigured
          errors={{}}
          onChange={onChange}
        />,
      ),
    );

    fireEvent.click(screen.getByText("公开"));
    expect(onChange).toHaveBeenCalledWith({ visibility: "public" });
  });
});
