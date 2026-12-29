import { afterEach, describe, expect, it, vi } from "vitest";
import { fireEvent, screen, waitFor } from "@testing-library/react";

import { NewTopicStage } from "@/components/topics/NewTopicStage";
import { ParticipantDialog } from "@/components/topics/ParticipantDialog";
import { buildDirectory } from "@/components/topics/directory";
import {
  draftFromTopicDirectModel,
  resolveDirectModelDraft,
  slugifyPresetId,
  toDirectModelInput,
} from "@/components/topics/directModelResolve";
import type { DirectModelConfig, Machine, ModelService } from "@/lib/catalog";
import { setEditorText } from "./editor";
import { makeAgent, makeTopic, TEST_CONFIG } from "./fixtures";
import { renderApp } from "./harness";

const convMocks = vi.hoisted(() => ({
  createTopic: vi.fn(),
  updateTopic: vi.fn(),
}));

vi.mock("@/lib/conversation", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/lib/conversation")>()),
  createTopic: (...args: unknown[]) => convMocks.createTopic(...args),
  updateTopic: (...args: unknown[]) => convMocks.updateTopic(...args),
}));

const MACHINES: Machine[] = [
  {
    id: "m-1",
    name: "studio-box",
    os: "darwin",
    arch: "arm64",
    daemon_state: "online",
    tools: [
      {
        tool: "claude-code",
        installed: true,
        version: "2.1.0",
        version_supported: true,
        models: [
          {
            id: "claude-opus-4-6",
            label: "Claude Opus 4.6",
            thinking_levels: ["low", "medium", "high"],
            default_thinking_level: "medium",
            fast_tier: "fast",
          },
        ],
      },
      {
        tool: "codex",
        installed: true,
        version: "0.120.0",
        version_supported: true,
        models: [
          {
            id: "gpt-5.4",
            label: "GPT 5.4",
            thinking_levels: ["medium", "high", "xhigh"],
          },
        ],
      },
    ],
    runtime_skills: [],
    registrations: [{ workspace_id: "ws-1", state: "active" }],
    created_at: "2026-12-01T00:00:00Z",
    version: 1,
  },
];

const MODEL_SERVICE: ModelService = {
  base_url: "https://api.example.com/v1",
  api: "openai-completions",
  default_model: "official-fast",
  api_key_configured: true,
  models: [{ id: "official-fast", name: "Official Fast", reasoning: true, thinking_levels: ["low", "high"] }],
};

const DIRECT_MODELS: DirectModelConfig = {
  default_runtime_kind: "machine",
  default_machine_id: "m-1",
  default_tool: "claude-code",
  default_thinking_level: "high",
  default_fast_mode: false,
  default_model_id: "opus",
  models: [
    { id: "opus", label: "Claude Opus 4.6", model: "claude-opus-4-6" },
    { id: "gpt54", label: "GPT 5.4", model: "gpt-5.4", tool: "codex", thinking_level: "xhigh" },
    { id: "local-pi", label: "Local Pi", model: "official-fast", runtime_kind: "local" },
  ],
};

describe("directModelResolve", () => {
  it("inherits workspace defaults and applies preset and per-topic overrides", () => {
    const base = resolveDirectModelDraft(DIRECT_MODELS, { preset_id: "opus" }, MACHINES, MODEL_SERVICE);
    expect(base).toMatchObject({
      label: "Claude Opus 4.6",
      runtime_kind: "machine",
      machine_id: "m-1",
      tool: "claude-code",
      model: "claude-opus-4-6",
      thinking_level: "high",
      fast_mode: false,
      customized: false,
    });

    const codex = resolveDirectModelDraft(DIRECT_MODELS, { preset_id: "gpt54" }, MACHINES, MODEL_SERVICE);
    expect(codex).toMatchObject({
      tool: "codex",
      model: "gpt-5.4",
      thinking_level: "xhigh",
      customized: false,
    });

    const overridden = resolveDirectModelDraft(
      DIRECT_MODELS,
      { preset_id: "opus", thinking_level: "low", fast_mode: true },
      MACHINES,
      MODEL_SERVICE,
    );
    expect(overridden?.customized).toBe(true);
    expect(overridden?.thinking_level).toBe("low");
    expect(overridden?.fast_mode).toBe(true);
    expect(toDirectModelInput({ preset_id: "opus", thinking_level: "low", fast_mode: true })).toEqual({
      preset_id: "opus",
      thinking_level: "low",
      fast_mode: true,
    });
  });

  it("reconstructs only overridden fields from persisted topic direct_model", () => {
    const hydrated = draftFromTopicDirectModel(
      {
        agent_id: "a-dm-1",
        preset_id: "opus",
        label: "Claude Opus 4.6",
        runtime_kind: "machine",
        machine_id: "m-1",
        tool: "claude-code",
        model: "claude-opus-4-6",
        thinking_level: "low",
        fast_mode: false,
      },
      DIRECT_MODELS,
    );
    expect(hydrated).toEqual({ preset_id: "opus", thinking_level: "low" });
  });

  it("generates unique preset slugs", () => {
    expect(slugifyPresetId("Claude Opus 4.6", [])).toBe("claude-opus-4-6");
    expect(slugifyPresetId("Claude Opus 4.6", ["claude-opus-4-6"])).toBe("claude-opus-4-6-2");
  });
});

describe("Direct model UI flows", () => {
  afterEach(() => {
    convMocks.createTopic.mockReset();
    convMocks.updateTopic.mockReset();
    localStorage.clear();
  });

  it("submits direct_model when creating a topic from NewTopicStage and enforces private on local runtime", async () => {
    convMocks.createTopic.mockResolvedValue(makeTopic({ id: "t-dm-1" }));
    const onCreated = vi.fn();

    renderApp(
      <NewTopicStage
        config={TEST_CONFIG}
        currentUserId="u1"
        agents={[]}
        members={[]}
        machines={MACHINES}
        directModels={DIRECT_MODELS}
        modelService={MODEL_SERVICE}
        groups={[]}
        projects={[]}
        onCreated={onCreated}
      />,
      { locale: "zh-CN", withSession: false },
    );

    // Default model preset is preselected on first visit in a configured workspace.
    const modelButton = await screen.findByRole("button", { name: /模型 Claude Opus 4\.6/ });
    expect(modelButton).toBeTruthy();

    // Runtime settings button stays collapsed until opened.
    const configTrigger = screen.getByRole("button", { name: "模型运行配置" });
    expect(configTrigger.getAttribute("aria-expanded")).toBe("false");

    // Switching to the local preset automatically locks visibility to private.
    fireEvent.click(modelButton);
    fireEvent.click(await screen.findByText("Local Pi"));
    await waitFor(() => {
      const visBtn = screen.getByRole("button", { name: /可见性 私有/ }) as HTMLButtonElement;
      expect(visBtn.disabled).toBe(true);
    });

    setEditorText(screen.getByRole("textbox", { name: "首条内容" }), "你好，本地模型");
    fireEvent.click(screen.getByRole("button", { name: "创建并发送" }));

    await waitFor(() => expect(convMocks.createTopic).toHaveBeenCalledTimes(1));
    expect(convMocks.createTopic).toHaveBeenCalledWith(
      TEST_CONFIG,
      expect.objectContaining({
        visibility: "private",
        direct_model: { preset_id: "local-pi" },
      }),
    );
    expect(onCreated).toHaveBeenCalledTimes(1);
  });

  it("marks direct-model participants in buildDirectory and preserves them in ParticipantDialog", async () => {
    const stdAgent = makeAgent({ id: "a-std", name: "Reviewer" });
    const topic = makeTopic({
      id: "t-dm-2",
      participants: [
        { kind: "user", id: "u1", name: "Owner", role: "owner" },
        { kind: "agent", id: "a-dm-9", name: "Claude Opus 4.6", role: "member", is_direct_model: true },
      ],
      direct_model: {
        agent_id: "a-dm-9",
        preset_id: "opus",
        label: "Claude Opus 4.6",
        runtime_kind: "machine",
        machine_id: "m-1",
        tool: "claude-code",
        model: "claude-opus-4-6",
        thinking_level: "high",
        fast_mode: false,
      },
    });

    const dir = buildDirectory(topic, [], [stdAgent]);
    const dmEntry = dir.get("agent", "a-dm-9");
    expect(dmEntry.isDirectModel).toBe(true);
    expect(dmEntry.directModelTool).toBe("claude-code");
    expect(dmEntry.name).toBe("Claude Opus 4.6");

    convMocks.updateTopic.mockResolvedValue(topic);
    renderApp(
      <ParticipantDialog
        open
        config={TEST_CONFIG}
        topic={topic}
        agents={[stdAgent]}
        members={[]}
        currentUserId="u1"
        onClose={() => undefined}
        onUpdated={() => undefined}
        onFailure={() => undefined}
      />,
      { locale: "zh-CN", withSession: false },
    );

    fireEvent.click(screen.getByRole("button", { name: /Reviewer/ }));
    fireEvent.click(screen.getByRole("button", { name: "保存" }));

    await waitFor(() => expect(convMocks.updateTopic).toHaveBeenCalledTimes(1));
    expect(convMocks.updateTopic).toHaveBeenCalledWith(
      TEST_CONFIG,
      "t-dm-2",
      {
        participants: [
          { kind: "agent", id: "a-std" },
          { kind: "user", id: "u1" },
          { kind: "agent", id: "a-dm-9" },
        ],
      },
      topic.version,
    );
  });
});
