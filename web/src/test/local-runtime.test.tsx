import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import type { ReactNode } from "react";

import { AgentBasicFields } from "@/components/agents/AgentBasicFields";
import { emptyDraft, toAgentWrite } from "@/components/agents/draft";
import { agentRuntimeLabel } from "@/components/agents/runtime";
import { I18nProvider } from "@/lib/i18n";
import { describeWork } from "@/lib/workQueue";
import type { Agent, Machine } from "@/lib/catalog";
import type { WorkItem } from "@/lib/conversation";
import { SessionProvider } from "@/lib/session";
import { PreferencesProvider } from "@/providers/preferences";

/**
 * The local runtime is the Pi bundled with the desktop app: it replaces machine and tool with the
 * workspace model service, pins Pi and keeps the Agent private because it runs on its owner's
 * computer. A browser has no such runtime, so the option is desktop-only.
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

describe("本地运行时", () => {
  it("桌面端提供本地运行时，机器与工具不再出现", () => {
    const draft = { ...emptyDraft(), name: "Scout", runtime_kind: "local" as const, tool: "pi" as const };
    render(
      wrap(
        <AgentBasicFields
          draft={draft}
          machines={[]}
          models={models}
          modelServiceConfigured
          localRuntimeAvailable
          errors={{}}
          onChange={() => {}}
        />,
      ),
    );

    expect(screen.getByText("本地运行时")).toBeTruthy();
    expect(screen.queryByLabelText("执行机器")).toBeNull();
    expect(screen.queryByLabelText("执行工具")).toBeNull();
  });

  it("网页版没有本地运行时选项", () => {
    const draft = { ...emptyDraft(), name: "Scout" };
    render(
      wrap(<AgentBasicFields draft={draft} machines={[]} models={models} modelServiceConfigured errors={{}} onChange={() => {}} />),
    );

    expect(screen.queryByText("本地运行时")).toBeNull();
    expect(screen.getByText("自选机器")).toBeTruthy();
  });

  it("切到本地运行时固定 Pi 并保持私有", () => {
    const draft = { ...emptyDraft(), name: "Scout", visibility: "public" as const };
    const onChange = vi.fn();
    render(
      wrap(
        <AgentBasicFields
          draft={draft}
          machines={[]}
          models={models}
          modelServiceConfigured
          localRuntimeAvailable
          errors={{}}
          onChange={onChange}
        />,
      ),
    );

    fireEvent.click(screen.getByText("本地运行时"));
    expect(onChange).toHaveBeenCalledWith(
      expect.objectContaining({ runtime_kind: "local", tool: "pi", visibility: "private", machine_id: "" }),
    );
  });

  it("本地运行时保留所选桌面设备，官方运行时清空机器 id", () => {
    const localDraft = {
      ...emptyDraft(),
      name: "Scout",
      runtime_kind: "local" as const,
      tool: "pi" as const,
      machine_id: "mac-1",
    };
    expect(toAgentWrite(localDraft).machine_id).toBe("mac-1");

    const officialDraft = {
      ...emptyDraft(),
      name: "Scout",
      runtime_kind: "official" as const,
      tool: "pi" as const,
      machine_id: "leftover-machine",
    };
    expect(toAgentWrite(officialDraft).machine_id).toBe("");
  });

  it("同一账号有多台桌面设备时可选择具体执行设备并仅显示本人的桌面设备", () => {
    const makeDesktop = (id: string, name: string, ownerUserId: string): Machine => ({
      id,
      kind: "desktop",
      owner_user_id: ownerUserId,
      name,
      os: ownerUserId === "u1" && id === "win-1" ? "windows" : "darwin",
      arch: "arm64",
      daemon_state: "online",
      tools: [],
      runtime_skills: [],
      registrations: [],
      created_at: "",
      version: 1,
    });
    const machines = [
      makeDesktop("mac-1", "MacBook", "u1"),
      makeDesktop("win-1", "Windows-PC", "u1"),
      makeDesktop("other-1", "Other-Mac", "u2"),
    ];
    const draft = {
      ...emptyDraft(),
      name: "Scout",
      runtime_kind: "local" as const,
      tool: "pi" as const,
      machine_id: "mac-1",
    };
    const onChange = vi.fn();
    render(
      wrap(
        <AgentBasicFields
          draft={draft}
          machines={machines}
          models={models}
          modelServiceConfigured
          localRuntimeAvailable
          localMachineId="mac-1"
          localOwnerId="u1"
          errors={{}}
          onChange={onChange}
        />,
      ),
    );

    const trigger = screen.getByLabelText("执行设备");
    fireEvent.keyDown(trigger, { key: "ArrowDown" });
    expect(screen.getAllByText(/MacBook \(当前设备\)/).length).toBeGreaterThan(0);
    expect(screen.getByText(/Windows-PC/)).toBeTruthy();
    expect(screen.queryByText(/Other-Mac/)).toBeNull();

    fireEvent.click(screen.getByText(/Windows-PC/));
    expect(onChange).toHaveBeenCalledWith({ machine_id: "win-1" });
  });

  it("本地运行时标签带上绑定设备名称", () => {
    const t = (key: string) => (key === "agent.runtime.local" ? "本地运行时" : key);
    const localAgent = { runtime_kind: "local" } as Agent;
    expect(agentRuntimeLabel(localAgent, "MacBook", t)).toBe("本地运行时 · MacBook");
    expect(agentRuntimeLabel(localAgent, undefined, t)).toBe("本地运行时");
  });
});

describe("本地运行时的等待原因", () => {
  const workItem: WorkItem = {
    id: "work-1",
    workspace_id: "w1",
    topic_id: "topic-1",
    round_id: "round-1",
    agent_id: "agent-1",
    source_event_key: "message:message-1",
    triggers: ["mention"],
    trigger_message_id: "message-1",
    input_watermark: 4,
    origin_user_id: "u1",
    state: "pending",
    created_at: "2026-11-04T10:00:00Z",
  };
  const agent: Agent = {
    id: "agent-1",
    name: "Scout",
    visibility: "private",
    public: false,
    enabled: true,
    config_version: 1,
    machine_id: "",
    runtime_kind: "local",
    tool: "pi",
    model: "fast",
    thinking_level: "",
    fast_mode: false,
    launch_args: [],
    role_prompt: "",
    work_dir: "",
    my_permission_points: [],
    grantable_permission_points: [],
    can_use: true,
    skills: [],
    runtime_skills: [],
    mcp_servers: [],
    variables: [],
    created_by: "u1",
    created_at: "2026-11-04T10:00:00Z",
    updated_at: "2026-11-04T10:00:00Z",
    avatar: "",
    runtime: {
      machine_state: "offline",
      capabilities: [],
      blockers: [{ field: "runtime_kind", reason: "local_runtime_offline", detail: "" }],
    },
  };

  it("本机离线时不再报告机器未登记", () => {
    const progress = describeWork(workItem, undefined, agent, undefined);
    expect(progress).toMatchObject({ phase: "waiting", reasonKey: "chat.wait.local_offline" });
  });

  it("未启用本地运行时时给出对应的等待原因", () => {
    const blocked: Agent = {
      ...agent,
      runtime: {
        machine_state: "missing",
        capabilities: [],
        blockers: [{ field: "runtime_kind", reason: "local_runtime_unavailable", detail: "" }],
      },
    };
    const progress = describeWork(workItem, undefined, blocked, undefined);
    expect(progress.reasonKey).toBe("chat.wait.local_unavailable");
  });
});
