import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import { useState, type ReactNode } from "react";

import { AgentBasicFields } from "@/components/agents/AgentBasicFields";
import {
  applyDraftPatch,
  countChanges,
  createRuntimeSlotDraft,
  draftFrom,
  emptyDraft,
  toAgentWrite,
  type RuntimePoolDraft,
} from "@/components/agents/draft";
import { RuntimePoolSection } from "@/components/agents/RuntimePoolEditor";
import { QuotaCompactStrip, QuotaWindowGrid } from "@/components/quota/QuotaSummary";
import { QuotaOverviewCard } from "@/components/stats/QuotaOverviewCard";
import { MachineTable } from "@/components/infra/MachineTable";
import { ToastProvider } from "@/components/ui/toast";
import { TooltipProvider } from "@/components/ui/tooltip";
import { I18nProvider } from "@/lib/i18n";
import { SessionProvider } from "@/lib/session";
import { PreferencesProvider } from "@/providers/preferences";
import type { Agent, Machine, ToolQuota, WorkspaceModel } from "@/lib/catalog";

function wrap(node: ReactNode) {
  return (
    <SessionProvider baseUrl="">
      <PreferencesProvider>
        <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
          <TooltipProvider>
            <ToastProvider>{node}</ToastProvider>
          </TooltipProvider>
        </I18nProvider>
      </PreferencesProvider>
    </SessionProvider>
  );
}

const sampleQuotaClaude: ToolQuota = {
  tool: "claude-code",
  provider: "anthropic",
  kind: "subscription",
  plan: "max",
  status: "warning",
  windows: [
    { key: "5h", used_percent: 82, remaining_percent: 18, resets_at: "2026-11-20T12:00:00Z", window_seconds: 18000 },
    { key: "7d", used_percent: 45, remaining_percent: 55, resets_at: "2026-11-25T00:00:00Z", window_seconds: 604800 },
  ],
  source: "oauth_usage",
  detected_at: "2026-11-20T07:00:00Z",
};

const sampleQuotaDeepSeek: ToolQuota = {
  tool: "opencode",
  provider: "deepseek",
  kind: "api_credit",
  status: "ok",
  windows: [],
  balance: { amount: 24.5, currency: "USD" },
  source: "deepseek_balance",
  detected_at: "2026-11-20T07:00:00Z",
};

const machines: Machine[] = [
  {
    id: "m-1",
    name: "mac-studio",
    os: "darwin",
    arch: "arm64",
    daemon_state: "online",
    last_seen_at: "2026-11-20T07:00:00Z",
    tools: [
      {
        tool: "claude-code",
        installed: true,
        version: "2.1.0",
        authenticated: true,
        version_supported: true,
        quota: sampleQuotaClaude,
      },
      {
        tool: "codex",
        installed: true,
        version: "0.4.0",
        authenticated: true,
        version_supported: true,
        models: [
          {
            id: "gpt-5-codex",
            label: "GPT-5 Codex",
            thinking_levels: ["low", "medium", "high"],
            default_thinking_level: "medium",
          },
          {
            id: "gpt-5-mini",
            label: "GPT-5 Mini",
          },
        ],
      },
      {
        tool: "pi",
        installed: true,
        version: "1.9.0",
        authenticated: true,
        version_supported: true,
        models: [
          {
            id: "google-ai-ultra/gemini-4-neon",
            label: "Gemini 4 Neon",
            thinking_levels: ["low", "medium", "high"],
            default_thinking_level: "medium",
          },
        ],
      },
    ],
    tool_quotas: [sampleQuotaClaude],
    runtime_skills: [],
    registrations: [{ workspace_id: "w-1", state: "active" }],
    created_at: "2026-11-01T00:00:00Z",
    version: 1,
  },
  {
    id: "m-2",
    name: "linux-runner",
    os: "linux",
    arch: "amd64",
    daemon_state: "online",
    last_seen_at: "2026-11-20T07:00:00Z",
    tools: [
      {
        tool: "codex",
        installed: true,
        version: "0.4.0",
        authenticated: true,
        version_supported: true,
        models: [
          {
            id: "gpt-5-codex",
            label: "GPT-5 Codex",
            thinking_levels: ["low", "medium"],
            default_thinking_level: "low",
          },
        ],
      },
    ],
    runtime_skills: [],
    registrations: [{ workspace_id: "w-1", state: "active" }],
    created_at: "2026-11-02T00:00:00Z",
    version: 1,
  },
];

const workspaceModels: WorkspaceModel[] = [
  { id: "reasoner-1", name: "Reasoner 1", reasoning: true, thinking_levels: ["low", "high"] },
  { id: "fast-1", name: "Fast 1", reasoning: false },
];

describe("runtime pool draft synchronization", () => {
  it("hydrates runtime pool from agent and serializes edits into AgentWrite", () => {
    const baseAgent = {
      id: "agent-1",
      name: "Builder",
      visibility: "private",
      public: false,
      enabled: true,
      config_version: 2,
      runtime_kind: "machine",
      machine_id: "m-1",
      tool: "claude-code",
      model: "claude-sonnet-4-5",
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
      avatar: "",
      created_by: "u-1",
      created_at: "2026-11-01T00:00:00Z",
      updated_at: "2026-11-01T00:00:00Z",
      runtime_pool: {
        scheduling_mode: "quota_aware",
        failover: { enabled: true, allow_cross_tool: true, max_attempts: 3, cooldown_seconds: 180 },
        slots: [
          {
            id: "primary",
            enabled: true,
            priority: 0,
            weight: 1,
            runtime_kind: "machine",
            machine_id: "m-1",
            tool: "claude-code",
            model: "claude-sonnet-4-5",
            thinking_level: "",
            fast_mode: false,
            launch_args: [],
            quota: sampleQuotaClaude,
          },
          {
            id: "backup",
            enabled: true,
            priority: 1,
            weight: 2,
            runtime_kind: "machine",
            machine_id: "m-1",
            tool: "codex",
            model: "gpt-5-codex",
            thinking_level: "",
            fast_mode: false,
            launch_args: [],
          },
        ],
      },
    } as Agent;

    const base = draftFrom(baseAgent);
    expect(countChanges(base, base)).toBe(0);

    const updated = applyDraftPatch(base, {
      runtime_pool: {
        ...base.runtime_pool,
        scheduling_mode: "weighted",
      },
    });
    expect(countChanges(base, updated)).toBe(1);

    const write = toAgentWrite(updated);
    expect(write.runtime_pool?.scheduling_mode).toBe("weighted");
    expect(write.runtime_pool?.slots).toHaveLength(2);
    expect(write.runtime_pool?.failover.allow_cross_tool).toBe(true);
  });

  it("reads and writes independent thinking_level values for primary and backup slots", () => {
    const baseAgent = {
      id: "agent-2",
      name: "Planner",
      visibility: "private",
      public: false,
      enabled: true,
      config_version: 3,
      runtime_kind: "machine",
      machine_id: "m-1",
      tool: "pi",
      model: "google-ai-ultra/gemini-4-neon",
      thinking_level: "medium",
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
      avatar: "",
      created_by: "u-1",
      created_at: "2026-11-01T00:00:00Z",
      updated_at: "2026-11-01T00:00:00Z",
      runtime_pool: {
        scheduling_mode: "priority",
        failover: { enabled: true, allow_cross_tool: true, max_attempts: 3, cooldown_seconds: 300 },
        slots: [
          {
            id: "primary",
            enabled: true,
            priority: 0,
            weight: 1,
            runtime_kind: "machine",
            machine_id: "m-1",
            tool: "pi",
            model: "google-ai-ultra/gemini-4-neon",
            thinking_level: "medium",
            fast_mode: false,
            launch_args: [],
          },
          {
            id: "backup",
            enabled: true,
            priority: 1,
            weight: 1,
            runtime_kind: "machine",
            machine_id: "m-1",
            tool: "codex",
            model: "gpt-5-codex",
            thinking_level: "high",
            fast_mode: false,
            launch_args: [],
          },
        ],
      },
    } as Agent;

    const base = draftFrom(baseAgent);
    expect(base.thinking_level).toBe("medium");
    expect(base.runtime_pool.slots[0]?.thinking_level).toBe("medium");
    expect(base.runtime_pool.slots[1]?.thinking_level).toBe("high");

    // Editing backup slot thinking level keeps primary unchanged and marks draft dirty.
    const editedBackup = applyDraftPatch(base, {
      runtime_pool: {
        ...base.runtime_pool,
        slots: [
          base.runtime_pool.slots[0]!,
          { ...base.runtime_pool.slots[1]!, thinking_level: "low" },
        ],
      },
    });
    expect(editedBackup.thinking_level).toBe("medium");
    expect(editedBackup.runtime_pool.slots[1]?.thinking_level).toBe("low");
    expect(countChanges(base, editedBackup)).toBe(1);

    // Editing primary thinking level keeps backup unchanged.
    const editedPrimary = applyDraftPatch(editedBackup, { thinking_level: "high" });
    expect(editedPrimary.thinking_level).toBe("high");
    expect(editedPrimary.runtime_pool.slots[0]?.thinking_level).toBe("high");
    expect(editedPrimary.runtime_pool.slots[1]?.thinking_level).toBe("low");

    const write = toAgentWrite(editedPrimary);
    expect(write.thinking_level).toBe("high");
    expect(write.runtime_pool?.slots[0]?.thinking_level).toBe("high");
    expect(write.runtime_pool?.slots[1]?.thinking_level).toBe("low");
  });
});

function ControlledPool({
  initial,
  serviceModels,
  modelServiceConfigured,
}: {
  initial: RuntimePoolDraft;
  serviceModels?: WorkspaceModel[];
  modelServiceConfigured?: boolean;
}) {
  const [pool, setPool] = useState(initial);
  return (
    <>
      <RuntimePoolSection
        pool={pool}
        machines={machines}
        serviceModels={serviceModels}
        modelServiceConfigured={modelServiceConfigured}
        onChange={setPool}
      />
      <output data-testid="slot-1-thinking">{pool.slots[1]?.thinking_level ?? ""}</output>
      <output data-testid="slot-1-model">{pool.slots[1]?.model ?? ""}</output>
    </>
  );
}

describe("RuntimePoolEditor component", () => {
  it("adds a backup slot when clicking add backup button", () => {
    const draft = applyDraftPatch(emptyDraft(), { machine_id: "m-1", tool: "claude-code" });
    const onChange = vi.fn();

    render(
      wrap(
        <RuntimePoolSection
          pool={draft.runtime_pool}
          machines={machines}
          onChange={onChange}
        />,
      ),
    );

    expect(screen.getByText("1 个槽位")).toBeInTheDocument();
    expect(screen.getByText("82%")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "添加备选" }));
    expect(onChange).toHaveBeenCalledTimes(1);
    const nextPool = onChange.mock.calls[0]![0];
    expect(nextPool.slots).toHaveLength(2);
    expect(nextPool.slots[1].tool).toBe("codex");
  });

  it("shows thinking level selector for backup slots whose model supports it and resets on model or tool change", () => {
    const base = applyDraftPatch(emptyDraft(), {
      machine_id: "m-1",
      tool: "pi",
      model: "google-ai-ultra/gemini-4-neon",
      thinking_level: "medium",
    });
    const initialPool: RuntimePoolDraft = {
      ...base.runtime_pool,
      slots: [
        base.runtime_pool.slots[0]!,
        createRuntimeSlotDraft(
          {
            id: "backup-1",
            machine_id: "m-1",
            tool: "codex",
            model: "gpt-5-codex",
            thinking_level: "high",
          },
          1,
        ),
      ],
    };

    render(wrap(<ControlledPool initial={initialPool} />));

    const thinkingTrigger = screen.getByRole("combobox", { name: "思考等级" });
    expect(thinkingTrigger).toHaveTextContent("high");

    // Pick a different thinking level on the backup slot.
    fireEvent.click(thinkingTrigger);
    fireEvent.click(screen.getByRole("option", { name: "low" }));
    expect(screen.getByTestId("slot-1-thinking")).toHaveTextContent("low");

    // Switch back to tool default.
    fireEvent.click(screen.getByRole("combobox", { name: "思考等级" }));
    fireEvent.click(screen.getByRole("option", { name: "工具默认" }));
    expect(screen.getByTestId("slot-1-thinking")).toHaveTextContent("");

    // Set high again, then switch to a model without thinking levels: selector hides and value clears.
    fireEvent.click(screen.getByRole("combobox", { name: "思考等级" }));
    fireEvent.click(screen.getByRole("option", { name: "high" }));
    expect(screen.getByTestId("slot-1-thinking")).toHaveTextContent("high");

    fireEvent.click(screen.getByRole("combobox", { name: "模型" }));
    fireEvent.click(screen.getByText("GPT-5 Mini"));
    expect(screen.getByTestId("slot-1-model")).toHaveTextContent("gpt-5-mini");
    expect(screen.getByTestId("slot-1-thinking")).toHaveTextContent("");
    expect(screen.queryByRole("combobox", { name: "思考等级" })).toBeNull();

    // Pick GPT-5 Codex again: default_thinking_level ("medium") is restored.
    fireEvent.click(screen.getByRole("combobox", { name: "模型" }));
    fireEvent.click(screen.getByText("GPT-5 Codex"));
    expect(screen.getByTestId("slot-1-thinking")).toHaveTextContent("medium");
    expect(screen.getByRole("combobox", { name: "思考等级" })).toHaveTextContent("medium");

    // Switch tool to claude-code: model and thinking level clear cleanly.
    fireEvent.click(screen.getByRole("combobox", { name: "执行工具" }));
    fireEvent.click(screen.getByRole("option", { name: "Claude Code" }));
    expect(screen.getByTestId("slot-1-model")).toHaveTextContent("");
    expect(screen.getByTestId("slot-1-thinking")).toHaveTextContent("");
    expect(screen.queryByRole("combobox", { name: "思考等级" })).toBeNull();
  });

  it("falls back incompatible thinking_level when switching a backup slot to another machine", () => {
    const base = applyDraftPatch(emptyDraft(), { machine_id: "m-1", tool: "claude-code" });
    const initialPool: RuntimePoolDraft = {
      ...base.runtime_pool,
      slots: [
        base.runtime_pool.slots[0]!,
        createRuntimeSlotDraft(
          {
            id: "backup-1",
            machine_id: "m-1",
            tool: "codex",
            model: "gpt-5-codex",
            thinking_level: "high",
          },
          1,
        ),
      ],
    };

    render(wrap(<ControlledPool initial={initialPool} />));
    expect(screen.getByTestId("slot-1-thinking")).toHaveTextContent("high");

    // m-2 only supports ["low", "medium"] with default "low", so "high" falls back to "low".
    fireEvent.click(screen.getByRole("combobox", { name: "执行机器" }));
    fireEvent.click(screen.getByRole("option", { name: /linux-runner/ }));
    expect(screen.getByTestId("slot-1-thinking")).toHaveTextContent("low");

    // Switching back to m-1 after explicitly choosing tool default ("") preserves "".
    fireEvent.click(screen.getByRole("combobox", { name: "思考等级" }));
    fireEvent.click(screen.getByRole("option", { name: "工具默认" }));
    expect(screen.getByTestId("slot-1-thinking")).toHaveTextContent("");

    fireEvent.click(screen.getByRole("combobox", { name: "执行机器" }));
    fireEvent.click(screen.getByRole("option", { name: /mac-studio/ }));
    expect(screen.getByTestId("slot-1-thinking")).toHaveTextContent("");
  });

  it("shows thinking level for bundled reasoning models on backup slots", () => {
    const base = applyDraftPatch(emptyDraft(), { machine_id: "m-1", tool: "claude-code" });
    const initialPool: RuntimePoolDraft = {
      ...base.runtime_pool,
      slots: [
        base.runtime_pool.slots[0]!,
        createRuntimeSlotDraft(
          {
            id: "backup-official",
            runtime_kind: "official",
            machine_id: "",
            tool: "pi",
            model: "reasoner-1",
            thinking_level: "high",
          },
          1,
        ),
      ],
    };

    render(wrap(<ControlledPool initial={initialPool} serviceModels={workspaceModels} modelServiceConfigured />));
    expect(screen.getByRole("combobox", { name: "思考等级" })).toHaveTextContent("high");

    // Switching to non-reasoning model clears thinking_level and hides selector.
    fireEvent.click(screen.getByRole("combobox", { name: "模型" }));
    fireEvent.click(screen.getByRole("option", { name: "Fast 1" }));
    expect(screen.getByTestId("slot-1-thinking")).toHaveTextContent("");
    expect(screen.queryByRole("combobox", { name: "思考等级" })).toBeNull();
  });

  it("keeps model and thinking level label rows at uniform height when model refresh button is shown", () => {
    const draft = applyDraftPatch(emptyDraft(), {
      machine_id: "m-1",
      tool: "pi",
      model: "google-ai-ultra/gemini-4-neon",
      thinking_level: "medium",
    });

    render(
      wrap(
        <AgentBasicFields
          draft={draft}
          machines={machines}
          errors={{}}
          onChange={() => {}}
          onProbeTools={() => {}}
        />,
      ),
    );

    const refreshBtn = screen.getByRole("button", { name: "重新探测模型" });
    const modelHeader = refreshBtn.parentElement?.parentElement;
    const thinkingLabel = screen.getByText("思考等级");
    const thinkingHeader = thinkingLabel.parentElement;

    expect(modelHeader?.className).toContain("min-h-5");
    expect(thinkingHeader?.className).toContain("min-h-5");
    expect(refreshBtn.className).toContain("-my-0.5");
  });
});

describe("Quota UI components", () => {
  it("renders compact quota bar and multi-window grid with balance", () => {
    render(
      wrap(
        <div>
          <QuotaCompactStrip quota={sampleQuotaClaude} />
          <QuotaWindowGrid quota={sampleQuotaClaude} />
          <QuotaWindowGrid quota={sampleQuotaDeepSeek} />
        </div>,
      ),
    );

    expect(screen.getAllByText("82%").length).toBeGreaterThanOrEqual(2);
    expect(screen.getByText("45%")).toBeInTheDocument();
    expect(screen.getByText("$24.50")).toBeInTheDocument();
  });

  it("renders machine tool tiles with quota warning dot and stats QuotaOverviewCard", () => {
    render(
      wrap(
        <div>
          <MachineTable machines={machines} agents={[]} nodes={[]} onChanged={vi.fn()} />
          <QuotaOverviewCard
            quotas={{
              summary: { total: 2, healthy: 1, warning: 1, exhausted: 0, unavailable: 0, unconfigured: 0 },
              machine_quotas: [
                {
                  machine_id: "m-1",
                  machine_name: "mac-studio",
                  machine_kind: "user",
                  daemon_state: "online",
                  quota: sampleQuotaClaude,
                },
                {
                  machine_id: "m-1",
                  machine_name: "mac-studio",
                  machine_kind: "user",
                  daemon_state: "online",
                  quota: sampleQuotaDeepSeek,
                },
              ],
            }}
          />
        </div>,
      ),
    );

    expect(screen.getByText("运行时与额度概览")).toBeInTheDocument();
    expect(screen.getByText("$24.50")).toBeInTheDocument();
    expect(screen.getByText("max")).toBeInTheDocument();
  });
});
