import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import type { ReactNode } from "react";

import {
  applyDraftPatch,
  countChanges,
  draftFrom,
  emptyDraft,
  toAgentWrite,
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
import type { Agent, Machine, ToolQuota } from "@/lib/catalog";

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
      },
    ],
    tool_quotas: [sampleQuotaClaude],
    runtime_skills: [],
    registrations: [{ workspace_id: "w-1", state: "active" }],
    created_at: "2026-11-01T00:00:00Z",
    version: 1,
  },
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
});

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
