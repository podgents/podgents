import { afterEach, describe, expect, it, vi } from "vitest";
import { fireEvent, screen, waitFor } from "@testing-library/react";

import { DirectModelPresetRow } from "@/components/settings/DirectModelPresetRow";
import { DirectModelsPane } from "@/components/settings/DirectModelsPane";
import { ModelPicker } from "@/components/agents/ModelPicker";
import { DirectModelToolbarControl } from "@/components/topics/DirectModelToolbarControl";
import { NewTopicDialog } from "@/components/topics/NewTopicDialog";
import { NewTopicStage } from "@/components/topics/NewTopicStage";
import { ParticipantDialog } from "@/components/topics/ParticipantDialog";
import { buildDirectory } from "@/components/topics/directory";
import {
  bundledModelsOf,
  draftFromTopicDirectModel,
  isPresetModelInvalid,
  isPresetToolUnsupported,
  modelCapabilitiesOf,
  reconcilePresetPatch,
  reconcilePresetsForDefaultChange,
  reconcileTopicDraftPatch,
  resolveDirectModelDraft,
  runtimeCapabilitiesOf,
  slugifyPresetId,
  toDirectModelInput,
} from "@/components/topics/directModelResolve";
import type { DirectModelConfig, Machine, ModelService } from "@/lib/catalog";
import { writeNewTopicDefaults } from "@/lib/newTopicDefaults";
import { resetSharedReads } from "@/lib/resourceCache";
import { setEditorText } from "./editor";
import { makeAgent, makeTopic, TEST_CONFIG } from "./fixtures";
import { renderApp } from "./harness";

const convMocks = vi.hoisted(() => ({
  createTopic: vi.fn(),
  updateTopic: vi.fn(),
}));

const catalogMocks = vi.hoisted(() => ({
  getDirectModels: vi.fn(),
  saveDirectModels: vi.fn(),
  listMachines: vi.fn(),
  getModelService: vi.fn(),
}));

const desktopMocks = vi.hoisted(() => ({
  bridge: null as { status: () => Promise<unknown>; enable: () => Promise<unknown> } | null,
}));

const apiMocks = vi.hoisted(() => ({
  fetchMeta: vi.fn(),
  getSession: vi.fn(),
}));

vi.mock("@/lib/conversation", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/lib/conversation")>()),
  createTopic: (...args: unknown[]) => convMocks.createTopic(...args),
  updateTopic: (...args: unknown[]) => convMocks.updateTopic(...args),
}));

vi.mock("@/lib/catalog", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/lib/catalog")>()),
  getDirectModels: (...args: unknown[]) => catalogMocks.getDirectModels(...args),
  saveDirectModels: (...args: unknown[]) => catalogMocks.saveDirectModels(...args),
  listMachines: (...args: unknown[]) => catalogMocks.listMachines(...args),
  getModelService: (...args: unknown[]) => catalogMocks.getModelService(...args),
}));

vi.mock("@/lib/desktop", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/lib/desktop")>()),
  localRuntimeBridge: () => desktopMocks.bridge,
}));

vi.mock("@/lib/api", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/lib/api")>()),
  fetchMeta: (...args: unknown[]) => apiMocks.fetchMeta(...args),
  getSession: (...args: unknown[]) => apiMocks.getSession(...args),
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
          {
            id: "claude-haiku-3",
            label: "Claude Haiku 3",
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

  it("preserves explicit fast_mode=false when preset default has fast_mode enabled", () => {
    const fastConfig: DirectModelConfig = {
      ...DIRECT_MODELS,
      default_fast_mode: true,
    };
    const hydrated = draftFromTopicDirectModel(
      {
        agent_id: "a-dm-2",
        preset_id: "opus",
        label: "Claude Opus 4.6",
        runtime_kind: "machine",
        machine_id: "m-1",
        tool: "claude-code",
        model: "claude-opus-4-6",
        thinking_level: "high",
        fast_mode: false,
      },
      fastConfig,
    );
    expect(hydrated).toEqual({ preset_id: "opus", fast_mode: false });
    const resolved = resolveDirectModelDraft(fastConfig, hydrated, MACHINES, MODEL_SERVICE);
    expect(resolved?.fast_mode).toBe(false);
    expect(resolved?.customized).toBe(true);
  });

  it("does not inherit workspace machine_id for shared local presets", () => {
    const localConfig: DirectModelConfig = {
      default_runtime_kind: "local",
      default_machine_id: "m-other-user",
      default_fast_mode: false,
      default_model_id: "local-pi",
      models: [{ id: "local-pi", label: "Local Pi", model: "official-fast", machine_id: "m-other-user" }],
    };
    const resolved = resolveDirectModelDraft(localConfig, { preset_id: "local-pi" }, MACHINES, MODEL_SERVICE);
    expect(resolved?.runtime_kind).toBe("local");
    expect(resolved?.machine_id).toBe("");
  });

  it("generates unique preset slugs", () => {
    expect(slugifyPresetId("Claude Opus 4.6", [])).toBe("claude-opus-4-6");
    expect(slugifyPresetId("Claude Opus 4.6", ["claude-opus-4-6"])).toBe("claude-opus-4-6-2");
  });

  it("derives exact runtime and model capabilities without hardcoded fallbacks", () => {
    const claudeCaps = runtimeCapabilitiesOf("machine", "m-1", "claude-code", MACHINES, null);
    expect(claudeCaps.thinkingLevels).toEqual(["low", "medium", "high"]);
    expect(claudeCaps.supportsFastMode).toBe(true);

    const codexCaps = runtimeCapabilitiesOf("machine", "m-1", "codex", MACHINES, null);
    expect(codexCaps.thinkingLevels).toEqual(["medium", "high", "xhigh"]);
    expect(codexCaps.supportsFastMode).toBe(false);

    const haikuCaps = modelCapabilitiesOf("machine", "m-1", "claude-code", "claude-haiku-3", MACHINES, null);
    expect(haikuCaps.thinkingLevels).toEqual([]);
    expect(haikuCaps.fastTier).toBe("");

    // Falls back to config.service_models when modelService is unavailable for regular members.
    const cfgWithService: DirectModelConfig = {
      ...DIRECT_MODELS,
      service_models: [
        { id: "deepseek-r1", name: "DeepSeek R1", reasoning: true, thinking_levels: ["low", "high"] },
        { id: "gpt-4o-mini", name: "GPT-4o Mini", reasoning: false },
      ],
    };
    expect(bundledModelsOf(cfgWithService, null)).toHaveLength(2);
    const officialCaps = runtimeCapabilitiesOf("official", "", "pi", MACHINES, null, cfgWithService);
    expect(officialCaps.thinkingLevels).toEqual(["off", "low", "high"]);
    expect(officialCaps.supportsFastMode).toBe(false);
    expect(
      modelCapabilitiesOf("official", "", "pi", "gpt-4o-mini", MACHINES, null, cfgWithService).thinkingLevels,
    ).toEqual([]);
  });

  it("reconciles preset edits when runtime, tool, or model changes", () => {
    const preset = {
      id: "opus",
      label: "Claude Opus 4.6",
      model: "claude-opus-4-6",
      thinking_level: "low",
      fast_mode: true,
    };
    // Switching tool to codex clears incompatible model, matching auto-label, thinking, and fast mode.
    const switchedTool = reconcilePresetPatch(DIRECT_MODELS, preset, { tool: "codex" }, MACHINES, MODEL_SERVICE);
    expect(switchedTool).toMatchObject({
      tool: "codex",
      model: "",
      label: "",
      thinking_level: undefined,
      fast_mode: undefined,
    });

    // Picking a non-reasoning, non-fast model strips unsupported thinking and fast mode and updates auto-label.
    const switchedModel = reconcilePresetPatch(
      DIRECT_MODELS,
      preset,
      { model: "claude-haiku-3" },
      MACHINES,
      MODEL_SERVICE,
    );
    expect(switchedModel).toMatchObject({
      model: "claude-haiku-3",
      label: "Claude Haiku 3",
      thinking_level: undefined,
      fast_mode: undefined,
    });

    // Switching runtime to official clears machine, tool, and fast mode.
    const switchedOfficial = reconcilePresetPatch(
      DIRECT_MODELS,
      preset,
      { runtime_kind: "official" },
      MACHINES,
      MODEL_SERVICE,
    );
    expect(switchedOfficial).toMatchObject({
      runtime_kind: "official",
      machine_id: undefined,
      tool: undefined,
      model: "",
      fast_mode: undefined,
    });
  });

  it("reconciles topic runtime overrides and avoids marking clamped defaults as customized", () => {
    const baseResolved = resolveDirectModelDraft(
      { ...DIRECT_MODELS, default_fast_mode: true },
      { preset_id: "opus" },
      MACHINES,
      MODEL_SERVICE,
    )!;
    // Switching tool to codex auto-picks gpt-5.4, keeps compatible high thinking, and disables fast mode.
    const patched = reconcileTopicDraftPatch(
      { ...DIRECT_MODELS, default_fast_mode: true },
      { preset_id: "opus" },
      baseResolved,
      { tool: "codex" },
      MACHINES,
      MODEL_SERVICE,
    );
    expect(patched).toMatchObject({
      preset_id: "opus",
      tool: "codex",
      model: "gpt-5.4",
      thinking_level: "high",
      fast_mode: false,
    });

    // Clamped inherited default_fast_mode on a non-fast preset does not show as customized.
    const fastDefaultsConfig: DirectModelConfig = { ...DIRECT_MODELS, default_fast_mode: true };
    const gptHydrated = draftFromTopicDirectModel(
      {
        agent_id: "a-dm-gpt",
        preset_id: "gpt54",
        label: "GPT 5.4",
        runtime_kind: "machine",
        machine_id: "m-1",
        tool: "codex",
        model: "gpt-5.4",
        thinking_level: "xhigh",
        fast_mode: false,
      },
      fastDefaultsConfig,
    );
    const gptResolved = resolveDirectModelDraft(fastDefaultsConfig, gptHydrated, MACHINES, MODEL_SERVICE);
    expect(gptResolved?.fast_mode).toBe(false);
    expect(gptResolved?.customized).toBe(false);

    // An invalidated empty model draft resolves in-popover without serializing a mismatched payload.
    const emptyModelDraft = { runtime_kind: "official" as const, machine_id: "", tool: "pi" as const, model: "" };
    expect(resolveDirectModelDraft(DIRECT_MODELS, emptyModelDraft, MACHINES, null)?.model).toBe("");
    expect(toDirectModelInput({ preset_id: "opus", runtime_kind: "official", tool: "pi", model: "" })).toBeUndefined();
  });

  it("reconciles inheriting presets on default tool change and flags stale or empty preset models", () => {
    const nextDefaults: DirectModelConfig = {
      ...DIRECT_MODELS,
      default_tool: "codex",
      default_fast_mode: false,
    };
    const reconciled = reconcilePresetsForDefaultChange(
      DIRECT_MODELS,
      nextDefaults,
      DIRECT_MODELS.models,
      MACHINES,
      MODEL_SERVICE,
    );
    // Inheriting Opus preset is cleared for reselection under codex, while explicit presets stay intact.
    expect(reconciled[0]).toMatchObject({ id: "opus", model: "", label: "" });
    expect(reconciled[1]).toMatchObject({ id: "gpt54", model: "gpt-5.4", tool: "codex" });
    expect(reconciled[2]).toMatchObject({ id: "local-pi", model: "official-fast", runtime_kind: "local" });

    expect(isPresetModelInvalid(nextDefaults, reconciled[0]!, MACHINES, MODEL_SERVICE)).toBe(true);
    expect(isPresetModelInvalid(nextDefaults, { id: "stale", label: "Opus", model: "claude-opus-4-6" }, MACHINES, MODEL_SERVICE)).toBe(true);
    // When machines catalog is unavailable, a saved non-empty preset is not falsely flagged invalid.
    expect(isPresetModelInvalid(DIRECT_MODELS, DIRECT_MODELS.models[0]!, [], null)).toBe(false);
    expect(isPresetToolUnsupported(DIRECT_MODELS, DIRECT_MODELS.models[1]!, [])).toBe(false);

    // Dual-machine check: switching default machine to one without codex flags explicit codex presets.
    const claudeOnlyMachine: Machine = {
      ...MACHINES[0]!,
      id: "m-claude-only",
      name: "claude-box",
      tools: [MACHINES[0]!.tools[0]!],
    };
    const switchedMachineDefaults: DirectModelConfig = {
      ...DIRECT_MODELS,
      default_machine_id: "m-claude-only",
    };
    expect(isPresetToolUnsupported(switchedMachineDefaults, DIRECT_MODELS.models[1]!, [MACHINES[0]!, claudeOnlyMachine])).toBe(true);
    expect(isPresetToolUnsupported(switchedMachineDefaults, DIRECT_MODELS.models[0]!, [MACHINES[0]!, claudeOnlyMachine])).toBe(false);
  });
});

describe("Direct model UI flows", () => {
  afterEach(() => {
    convMocks.createTopic.mockReset();
    convMocks.updateTopic.mockReset();
    catalogMocks.getDirectModels.mockReset();
    catalogMocks.saveDirectModels.mockReset();
    catalogMocks.listMachines.mockReset();
    catalogMocks.getModelService.mockReset();
    apiMocks.fetchMeta.mockReset();
    apiMocks.getSession.mockReset();
    desktopMocks.bridge = null;
    resetSharedReads();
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

  it("clears stale saved direct_model_preset_id when workspace empties presets in stage and dialog", async () => {
    const emptyModels: DirectModelConfig = {
      default_runtime_kind: "machine",
      default_fast_mode: false,
      models: [],
    };
    writeNewTopicDefaults(TEST_CONFIG.workspaceId, {
      visibility: "public",
      mode: "free",
      participants: [],
      direct_model_preset_id: "removed-preset",
    });
    convMocks.createTopic.mockResolvedValue(makeTopic({ id: "t-clean-1" }));

    const stage = renderApp(
      <NewTopicStage
        config={TEST_CONFIG}
        currentUserId="u1"
        agents={[]}
        members={[]}
        machines={MACHINES}
        directModels={emptyModels}
        modelService={MODEL_SERVICE}
        groups={[]}
        projects={[]}
        onCreated={() => undefined}
      />,
      { locale: "zh-CN", withSession: false },
    );
    setEditorText(screen.getByRole("textbox", { name: "首条内容" }), "普通话题内容");
    fireEvent.click(screen.getByRole("button", { name: "创建并发送" }));
    await waitFor(() => expect(convMocks.createTopic).toHaveBeenCalledTimes(1));
    expect(convMocks.createTopic.mock.calls[0]?.[1]?.direct_model).toBeUndefined();
    stage.unmount();

    writeNewTopicDefaults(TEST_CONFIG.workspaceId, {
      visibility: "public",
      mode: "free",
      participants: [],
      direct_model_preset_id: "removed-preset",
    });
    convMocks.createTopic.mockReset();
    convMocks.createTopic.mockResolvedValue(makeTopic({ id: "t-clean-2" }));

    renderApp(
      <NewTopicDialog
        open
        config={TEST_CONFIG}
        currentUserId="u1"
        agents={[]}
        members={[]}
        machines={MACHINES}
        directModels={emptyModels}
        modelService={MODEL_SERVICE}
        groups={[]}
        projects={[]}
        onClose={() => undefined}
        onCreated={() => undefined}
      />,
      { locale: "zh-CN", withSession: false },
    );
    setEditorText(screen.getByRole("textbox", { name: "首条内容" }), "弹窗普通话题");
    fireEvent.click(screen.getByRole("button", { name: "创建并发送" }));
    await waitFor(() => expect(convMocks.createTopic).toHaveBeenCalledTimes(1));
    expect(convMocks.createTopic.mock.calls[0]?.[1]?.direct_model).toBeUndefined();
  });

  it("holds submit while a restored preset is loading and lets user cancel when config fails", async () => {
    writeNewTopicDefaults(TEST_CONFIG.workspaceId, {
      visibility: "public",
      mode: "free",
      participants: [],
      direct_model_preset_id: "opus",
    });
    convMocks.createTopic.mockResolvedValue(makeTopic({ id: "t-dm-loaded" }));

    const view = renderApp(
      <NewTopicStage
        config={TEST_CONFIG}
        currentUserId="u1"
        agents={[]}
        members={[]}
        machines={MACHINES}
        directModels={null}
        directModelsLoading
        modelService={MODEL_SERVICE}
        groups={[]}
        projects={[]}
        onCreated={() => undefined}
      />,
      { locale: "zh-CN", withSession: false },
    );

    setEditorText(screen.getByRole("textbox", { name: "首条内容" }), "等预设加载完再发");
    const submitBtn = screen.getByRole("button", { name: "创建并发送" }) as HTMLButtonElement;
    expect(submitBtn.disabled).toBe(true);

    // Once workspace presets finish loading, submit unlocks and sends the restored preset.
    view.rerender(
      <NewTopicStage
        config={TEST_CONFIG}
        currentUserId="u1"
        agents={[]}
        members={[]}
        machines={MACHINES}
        directModels={DIRECT_MODELS}
        directModelsLoading={false}
        modelService={MODEL_SERVICE}
        groups={[]}
        projects={[]}
        onCreated={() => undefined}
      />,
    );
    await waitFor(() => expect((screen.getByRole("button", { name: "创建并发送" }) as HTMLButtonElement).disabled).toBe(false));
    fireEvent.click(screen.getByRole("button", { name: "创建并发送" }));
    await waitFor(() => expect(convMocks.createTopic).toHaveBeenCalledTimes(1));
    expect(convMocks.createTopic.mock.calls[0]?.[1]?.direct_model).toEqual({ preset_id: "opus" });
    view.unmount();

    // If direct-models fails to load (loading=false, data=null), user can explicitly cancel direct chat.
    convMocks.createTopic.mockReset();
    convMocks.createTopic.mockResolvedValue(makeTopic({ id: "t-plain-after-cancel" }));
    renderApp(
      <NewTopicStage
        config={TEST_CONFIG}
        currentUserId="u1"
        agents={[]}
        members={[]}
        machines={MACHINES}
        directModels={null}
        directModelsLoading={false}
        modelService={MODEL_SERVICE}
        groups={[]}
        projects={[]}
        onCreated={() => undefined}
      />,
      { locale: "zh-CN", withSession: false },
    );
    setEditorText(screen.getByRole("textbox", { name: "首条内容" }), "取消直聊后发送");
    expect((screen.getByRole("button", { name: "创建并发送" }) as HTMLButtonElement).disabled).toBe(true);
    fireEvent.click(screen.getByRole("button", { name: "不选模型" }));
    await waitFor(() => expect((screen.getByRole("button", { name: "创建并发送" }) as HTMLButtonElement).disabled).toBe(false));
    fireEvent.click(screen.getByRole("button", { name: "创建并发送" }));
    await waitFor(() => expect(convMocks.createTopic).toHaveBeenCalledTimes(1));
    expect(convMocks.createTopic.mock.calls[0]?.[1]?.direct_model).toBeUndefined();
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

  it("renders selectable model pickers and hides unsupported thinking/fast controls in settings rows", () => {
    const onChange = vi.fn();
    const view = renderApp(
      <ul>
        <DirectModelPresetRow
          preset={{ id: "opus", label: "Claude Opus 4.6", model: "claude-opus-4-6" }}
          defaults={DIRECT_MODELS}
          isDefault
          expanded
          machines={MACHINES}
          modelService={MODEL_SERVICE}
          officialRuntimeEnabled
          localRuntimeAvailable={false}
          onToggleExpand={() => undefined}
          onSetDefault={() => undefined}
          onChange={onChange}
          onRemove={() => undefined}
        />
      </ul>,
      { locale: "zh-CN", withSession: false },
    );

    // Model field is always a selectable combobox (never a free-text input).
    const modelCombo = screen.getByRole("combobox", { name: "模型" });
    expect(modelCombo.textContent).toContain("Claude Opus 4.6");
    // Both thinking and fast mode appear for claude-opus-4-6 (supports both).
    expect(screen.getByRole("combobox", { name: "思考等级" })).toBeTruthy();
    expect(screen.getByRole("combobox", { name: "快速模式" })).toBeTruthy();

    // Re-render with non-reasoning, non-fast claude-haiku-3: both thinking and fast mode hide.
    view.rerender(
      <ul>
        <DirectModelPresetRow
          preset={{ id: "haiku", label: "Claude Haiku 3", model: "claude-haiku-3" }}
          defaults={DIRECT_MODELS}
          isDefault={false}
          expanded
          machines={MACHINES}
          modelService={MODEL_SERVICE}
          officialRuntimeEnabled
          localRuntimeAvailable={false}
          onToggleExpand={() => undefined}
          onSetDefault={() => undefined}
          onChange={onChange}
          onRemove={() => undefined}
        />
      </ul>,
    );
    expect(screen.queryByRole("combobox", { name: "思考等级" })).toBeNull();
    expect(screen.queryByRole("combobox", { name: "快速模式" })).toBeNull();

    // Re-render with codex gpt-5.4: thinking appears, fast mode stays hidden.
    view.rerender(
      <ul>
        <DirectModelPresetRow
          preset={{ id: "gpt54", label: "GPT 5.4", model: "gpt-5.4", tool: "codex" }}
          defaults={DIRECT_MODELS}
          isDefault={false}
          expanded
          machines={MACHINES}
          modelService={MODEL_SERVICE}
          officialRuntimeEnabled
          localRuntimeAvailable={false}
          onToggleExpand={() => undefined}
          onSetDefault={() => undefined}
          onChange={onChange}
          onRemove={() => undefined}
        />
      </ul>,
    );
    expect(screen.getByRole("combobox", { name: "思考等级" })).toBeTruthy();
    expect(screen.queryByRole("combobox", { name: "快速模式" })).toBeNull();
  });

  it("links model picker, thinking levels, and fast mode inside DirectModelToolbarControl", async () => {
    const configWithService: DirectModelConfig = {
      ...DIRECT_MODELS,
      models: [
        ...DIRECT_MODELS.models,
        { id: "official-plain", label: "GPT-4o Mini", model: "gpt-4o-mini", runtime_kind: "official" },
      ],
      service_models: [
        { id: "official-fast", name: "Official Fast", reasoning: true, thinking_levels: ["low", "high"] },
        { id: "gpt-4o-mini", name: "GPT-4o Mini", reasoning: false },
      ],
    };

    const view = renderApp(
      <DirectModelToolbarControl
        config={configWithService}
        machines={MACHINES}
        modelService={null}
        value={{ preset_id: "opus" }}
        onChange={() => undefined}
      />,
      { locale: "zh-CN", withSession: false },
    );

    fireEvent.click(screen.getByRole("button", { name: "模型运行配置" }));
    // Model field is a combobox, and Opus displays both thinking and fast mode controls.
    expect(await screen.findByRole("combobox", { name: "模型" })).toBeTruthy();
    expect(screen.getByRole("combobox", { name: "思考等级" })).toBeTruthy();
    expect(screen.getByRole("switch", { name: "快速模式" })).toBeTruthy();

    // Switching to an official non-reasoning preset uses config.service_models even with modelService=null,
    // and hides both thinking and fast mode.
    view.rerender(
      <DirectModelToolbarControl
        config={configWithService}
        machines={MACHINES}
        modelService={null}
        value={{ preset_id: "official-plain" }}
        onChange={() => undefined}
      />,
    );
    expect(screen.getByRole("combobox", { name: "模型" }).textContent).toContain("GPT-4o Mini");
    expect(screen.queryByRole("combobox", { name: "思考等级" })).toBeNull();
    expect(screen.queryByRole("switch", { name: "快速模式" })).toBeNull();
  });

  it("hides stale model options when allowStale is false", async () => {
    renderApp(
      <ModelPicker
        models={[{ id: "gpt-5.4", label: "GPT 5.4" }]}
        value="claude-opus-4-6"
        allowDefault={false}
        allowStale={false}
        invalid
        ariaLabel="模型"
        onChange={() => undefined}
      />,
      { locale: "zh-CN", withSession: false },
    );
    const trigger = screen.getByRole("combobox", { name: "模型" });
    expect(trigger.getAttribute("aria-invalid")).toBe("true");
    fireEvent.click(trigger);
    expect(await screen.findByRole("option", { name: "GPT 5.4" })).toBeTruthy();
    expect(screen.queryByRole("option", { name: "claude-opus-4-6" })).toBeNull();
  });

  it("blocks saving invalid presets without dropping them and preserves defaults when machines fail to load", async () => {
    localStorage.setItem("podgents.sessionToken", "tok-test");
    localStorage.setItem("podgents.workspaceId", "ws-1");
    apiMocks.getSession.mockResolvedValue({
      user: { id: "u1", email: "a@b.test", display_name: "Owner", locale: "zh-CN", timezone: "UTC" },
      workspaces: [{ id: "ws-1", name: "WS", role: "superadmin", role_name: "Superadmin", permissions: ["workspace.settings.update"] }],
    });
    apiMocks.fetchMeta.mockResolvedValue({
      api_version: "v1",
      server_version: "0.1.0",
      instance_mode: "hosted",
      locales: ["zh-CN", "en"],
      default_locale: "zh-CN",
      features: { official_runtime: true },
      limits: {},
    });
    const savedCfg: DirectModelConfig = {
      default_runtime_kind: "machine",
      default_machine_id: "m-1",
      default_tool: "claude-code",
      default_thinking_level: "high",
      default_fast_mode: true,
      default_model_id: "opus",
      models: [{ id: "opus", label: "Claude Opus 4.6", model: "claude-opus-4-6" }],
      updated_at: "2026-12-29T00:00:00Z",
    };
    catalogMocks.getDirectModels.mockResolvedValue(savedCfg);
    catalogMocks.listMachines.mockRejectedValue(new Error("network down"));
    catalogMocks.getModelService.mockRejectedValue(new Error("network down"));
    catalogMocks.saveDirectModels.mockImplementation(async (_cfg, _ws, payload) => ({
      ...payload,
      updated_at: "2026-12-29T01:00:00Z",
    }));

    renderApp(<DirectModelsPane />, { locale: "zh-CN", withSession: true });

    // Wait for config to load even though machines failed.
    const labelInput = await screen.findByRole("textbox", { name: "名称" });
    fireEvent.change(labelInput, { target: { value: "Opus Renamed" } });
    fireEvent.click(screen.getByRole("button", { name: "保存" }));

    await waitFor(() => expect(catalogMocks.saveDirectModels).toHaveBeenCalledTimes(1));
    // Existing default thinking level and fast mode are preserved when machine capabilities are unknown.
    expect(catalogMocks.saveDirectModels.mock.calls[0]?.[2]).toMatchObject({
      default_thinking_level: "high",
      default_fast_mode: true,
      models: [expect.objectContaining({ id: "opus", label: "Opus Renamed", model: "claude-opus-4-6" })],
    });

    // Adding an empty row and clicking Save blocks submission and keeps the row instead of dropping it.
    catalogMocks.saveDirectModels.mockClear();
    fireEvent.click(screen.getByRole("button", { name: "添加模型" }));
    fireEvent.click(screen.getByRole("button", { name: "保存" }));
    await waitFor(() => expect(screen.getAllByRole("textbox", { name: "名称" })).toHaveLength(2));
    expect(catalogMocks.saveDirectModels).not.toHaveBeenCalled();
    expect(document.getElementById("dm-preset-model-1")?.getAttribute("aria-invalid")).toBe("true");
  });

  it("clears inheriting preset model and blocks saving when default tool changes in DirectModelsPane", async () => {
    localStorage.setItem("podgents.sessionToken", "tok-test");
    localStorage.setItem("podgents.workspaceId", "ws-1");
    apiMocks.getSession.mockResolvedValue({
      user: { id: "u1", email: "a@b.test", display_name: "Owner", locale: "zh-CN", timezone: "UTC" },
      workspaces: [{ id: "ws-1", name: "WS", role: "superadmin", role_name: "Superadmin", permissions: ["workspace.settings.update"] }],
    });
    apiMocks.fetchMeta.mockResolvedValue({
      api_version: "v1",
      server_version: "0.1.0",
      instance_mode: "hosted",
      locales: ["zh-CN", "en"],
      default_locale: "zh-CN",
      features: { official_runtime: true },
      limits: {},
    });
    catalogMocks.getDirectModels.mockResolvedValue({
      ...DIRECT_MODELS,
      models: [
        { id: "opus", label: "Claude Opus 4.6", model: "claude-opus-4-6" },
        { id: "gpt54", label: "GPT 5.4", model: "gpt-5.4", tool: "codex" },
      ],
      updated_at: "2026-12-29T00:00:00Z",
    });
    catalogMocks.listMachines.mockResolvedValue(MACHINES);
    catalogMocks.getModelService.mockResolvedValue(MODEL_SERVICE);
    catalogMocks.saveDirectModels.mockImplementation(async (_cfg, _ws, payload) => payload);

    renderApp(<DirectModelsPane />, { locale: "zh-CN", withSession: true });

    const defaultTool = await screen.findByRole("combobox", { name: "执行工具" });
    await waitFor(() => expect(defaultTool.textContent).toContain("Claude Code"));

    // Switching workspace default tool to Codex invalidates inheriting Opus row without dropping it.
    fireEvent.click(defaultTool);
    fireEvent.click(await screen.findByRole("option", { name: /Codex/ }));

    await waitFor(() => expect(document.getElementById("dm-preset-model-0")?.getAttribute("aria-invalid")).toBe("true"));
    expect(document.getElementById("dm-preset-model-0")?.textContent).toContain("选择模型");
    expect(document.getElementById("dm-preset-model-1")?.textContent).toContain("GPT 5.4");

    // Save is blocked while row 0 needs reselection.
    fireEvent.click(screen.getByRole("button", { name: "保存" }));
    expect(catalogMocks.saveDirectModels).not.toHaveBeenCalled();

    // Selecting a valid Codex model unlocks saving with both presets intact.
    fireEvent.click(document.getElementById("dm-preset-model-0")!);
    fireEvent.click(await screen.findByRole("option", { name: "GPT 5.4" }));
    fireEvent.click(screen.getByRole("button", { name: "保存" }));
    await waitFor(() => expect(catalogMocks.saveDirectModels).toHaveBeenCalledTimes(1));
    expect(catalogMocks.saveDirectModels.mock.calls[0]?.[2]?.models).toHaveLength(2);
    expect(catalogMocks.saveDirectModels.mock.calls[0]?.[2]?.models[0]?.model).toBe("gpt-5.4");
  });

  it("reuses session runtime availability and clamps thinking badges in preset list", async () => {
    localStorage.setItem("podgents.sessionToken", "tok-test");
    localStorage.setItem("podgents.workspaceId", "ws-1");
    desktopMocks.bridge = { status: async () => ({}), enable: async () => ({}) };
    apiMocks.getSession.mockResolvedValue({
      user: { id: "u1", email: "a@b.test", display_name: "Owner", locale: "zh-CN", timezone: "UTC" },
      workspaces: [{ id: "ws-1", name: "WS", role: "member", role_name: "Member", permissions: ["infra.runtime.local"] }],
    });
    apiMocks.fetchMeta.mockResolvedValue({
      api_version: "v1",
      server_version: "0.1.0",
      instance_mode: "hosted",
      locales: ["zh-CN", "en"],
      default_locale: "zh-CN",
      features: { official_runtime: false },
      limits: {},
    });

    const cfg: DirectModelConfig = {
      ...DIRECT_MODELS,
      default_thinking_level: "high",
      models: [
        { id: "opus", label: "Claude Opus 4.6", model: "claude-opus-4-6" },
        { id: "haiku", label: "Claude Haiku 3", model: "claude-haiku-3" },
      ],
      service_models: [{ id: "official-fast", name: "Official Fast", reasoning: true, thinking_levels: ["low", "high"] }],
    };

    renderApp(
      <DirectModelToolbarControl
        config={cfg}
        machines={MACHINES}
        modelService={null}
        value={{ preset_id: "opus" }}
        onChange={() => undefined}
      />,
      { locale: "zh-CN", withSession: true },
    );

    // Preset picker shows clamped thinking level: Opus displays "high", non-reasoning Haiku displays none.
    fireEvent.click(screen.getByRole("button", { name: /模型 Claude Opus 4\.6/ }));
    const opusOpt = await screen.findByRole("option", { name: /Claude Opus 4\.6/ });
    const haikuOpt = screen.getByRole("option", { name: /Claude Haiku 3/ });
    expect(opusOpt.textContent).toContain("high");
    expect(haikuOpt.textContent).not.toContain("high");
    fireEvent.keyDown(opusOpt, { key: "Escape" });

    // Runtime selector respects meta.features.official_runtime=false and desktop localRuntimeBridge.
    fireEvent.click(screen.getByRole("button", { name: "模型运行配置" }));
    const runtimeTrigger = await screen.findByRole("combobox", { name: "运行时" });
    await waitFor(() => expect(apiMocks.fetchMeta).toHaveBeenCalled());
    fireEvent.click(runtimeTrigger);
    expect(await screen.findByRole("option", { name: "本地运行时" })).toBeTruthy();
    expect(screen.queryByRole("option", { name: "官方运行时" })).toBeNull();
  });

  it("blocks saving when switching default machine leaves a preset on an uninstalled tool (dual-machine)", async () => {
    localStorage.setItem("podgents.sessionToken", "tok-test");
    localStorage.setItem("podgents.workspaceId", "ws-1");
    apiMocks.getSession.mockResolvedValue({
      user: { id: "u1", email: "a@b.test", display_name: "Owner", locale: "zh-CN", timezone: "UTC" },
      workspaces: [{ id: "ws-1", name: "WS", role: "superadmin", role_name: "Superadmin", permissions: ["workspace.settings.update"] }],
    });
    apiMocks.fetchMeta.mockResolvedValue({
      api_version: "v1",
      server_version: "0.1.0",
      instance_mode: "hosted",
      locales: ["zh-CN", "en"],
      default_locale: "zh-CN",
      features: { official_runtime: true },
      limits: {},
    });
    const claudeOnlyMachine: Machine = {
      ...MACHINES[0]!,
      id: "m-2",
      name: "claude-only-box",
      tools: [MACHINES[0]!.tools[0]!],
    };
    catalogMocks.getDirectModels.mockResolvedValue({
      ...DIRECT_MODELS,
      models: [
        { id: "opus", label: "Claude Opus 4.6", model: "claude-opus-4-6" },
        { id: "gpt54", label: "GPT 5.4", model: "gpt-5.4", tool: "codex" },
      ],
      updated_at: "2026-12-29T00:00:00Z",
    });
    catalogMocks.listMachines.mockResolvedValue([MACHINES[0]!, claudeOnlyMachine]);
    catalogMocks.getModelService.mockResolvedValue(MODEL_SERVICE);
    catalogMocks.saveDirectModels.mockImplementation(async (_cfg, _ws, payload) => payload);

    renderApp(<DirectModelsPane />, { locale: "zh-CN", withSession: true });

    const defaultMachine = await screen.findByRole("combobox", { name: "执行机器" });
    await waitFor(() => expect(defaultMachine.textContent).toContain("studio-box"));

    // Switch default machine from studio-box (claude-code + codex) to claude-only-box (claude-code only).
    fireEvent.click(defaultMachine);
    fireEvent.click(await screen.findByRole("option", { name: /claude-only-box/ }));

    // Row 1 (codex) auto-expands with invalid tool marker, and saving is blocked.
    await waitFor(() => expect(document.getElementById("dm-preset-tool-1")?.getAttribute("aria-invalid")).toBe("true"));
    fireEvent.click(screen.getByRole("button", { name: "保存" }));
    expect(catalogMocks.saveDirectModels).not.toHaveBeenCalled();

    // Pinning row 1's machine back to studio-box clears the unsupported-tool state and allows saving.
    const machinePickers = screen.getAllByRole("combobox", { name: "执行机器" });
    fireEvent.click(machinePickers[1]!);
    fireEvent.click(await screen.findByRole("option", { name: /studio-box/ }));
    await waitFor(() => expect(document.getElementById("dm-preset-tool-1")?.getAttribute("aria-invalid")).toBeNull());

    fireEvent.click(screen.getByRole("button", { name: "保存" }));
    await waitFor(() => expect(catalogMocks.saveDirectModels).toHaveBeenCalledTimes(1));
    expect(catalogMocks.saveDirectModels.mock.calls[0]?.[2]?.models[1]).toMatchObject({
      id: "gpt54",
      machine_id: "m-1",
      tool: "codex",
      model: "gpt-5.4",
    });
  });

  it("disables local presets and local runtime option on public topic detail", async () => {
    const onCommit = vi.fn();
    const cfg: DirectModelConfig = {
      ...DIRECT_MODELS,
      service_models: [{ id: "official-fast", name: "Official Fast", reasoning: true, thinking_levels: ["low", "high"] }],
    };

    renderApp(
      <DirectModelToolbarControl
        variant="detail"
        allowClear={false}
        allowLocalRuntime={false}
        officialRuntimeEnabled
        localRuntimeAvailable
        config={cfg}
        machines={MACHINES}
        modelService={null}
        value={{ preset_id: "opus" }}
        onCommit={onCommit}
      />,
      { locale: "zh-CN", withSession: false },
    );

    // Local preset is marked disabled in the preset picker on a public topic.
    fireEvent.click(screen.getByRole("button", { name: /模型 Claude Opus 4\.6/ }));
    const localPresetOpt = await screen.findByRole("option", { name: /Local Pi/ });
    expect(localPresetOpt.getAttribute("aria-disabled")).toBe("true");
    fireEvent.click(localPresetOpt);
    expect(onCommit).not.toHaveBeenCalled();
    fireEvent.keyDown(localPresetOpt, { key: "Escape" });

    // Local runtime option is disabled inside the runtime popover on a public topic.
    fireEvent.click(screen.getByRole("button", { name: "模型运行配置" }));
    fireEvent.click(await screen.findByRole("combobox", { name: "运行时" }));
    const localRuntimeOpt = await screen.findByRole("option", { name: /本地运行时/ });
    expect(localRuntimeOpt.getAttribute("aria-disabled")).toBe("true");
  });
});
