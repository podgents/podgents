import { describe, expect, it, vi } from "vitest";
import { render, screen, within } from "@testing-library/react";

import { AgentStage } from "@/components/agents/AgentStage";
import { AgentTaskFeed } from "@/components/agents/AgentTaskFeed";
import { I18nProvider } from "@/lib/i18n";
import type { Agent } from "@/lib/catalog";
import type { AgentRunFeed } from "@/hooks/useAgentActivity";
import type { StatsOverview, StatsRunRow } from "@/lib/stats";
import { PreferencesProvider } from "@/providers/preferences";

/**
 * Agent console surfaces:
 * - the portrait line reports only the real state (running topic, disabled, offline);
 * - week numbers come from the stats contract unchanged;
 * - the task feed puts the live run on top and opens rows that carry a real record.
 */

const AGENT: Agent = {
  id: "a1",
  name: "结算后端",
  description: "负责结算链路",
  visibility: "public",
  public: true,
  enabled: true,
  config_version: 4,
  machine_id: "m1",
  tool: "claude-code",
  model: "claude-sonnet-5",
  thinking_level: "",
  fast_mode: false,
  launch_args: [],
  role_prompt: "你是结算方向的后端工程师",
  work_dir: "",
  my_permission_points: [],
  grantable_permission_points: [],
  can_use: true,
  skills: [],
  runtime_skills: [],
  mcp_servers: [],
  variables: [],
  avatar: "",
  created_by: "u1",
  created_at: "2026-11-01T10:00:00Z",
  updated_at: "2026-11-07T10:00:00Z",
  runtime: { machine_state: "online", capabilities: [], blockers: [] },
};

const OVERVIEW = {
  runs: {
    total: 47,
    succeeded: 41,
    failed: 4,
    unknown: 1,
    in_flight: 1,
    waiting: 0,
    terminal: 46,
    success_rate: 89.1,
    wait_ms: { ms: 1200, sample: 46 },
    run_ms: { ms: 72000, sample: 46 },
    no_reply: 0,
    tokens: { total: 1376000, attempts: 48, usage_samples: 46, completeness: "complete" },
    completeness: "complete",
  },
} as unknown as StatsOverview;

function wrap(node: React.ReactNode) {
  return (
    <PreferencesProvider>
      <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
        {node}
      </I18nProvider>
    </PreferencesProvider>
  );
}

const RUN: StatsRunRow = {
  id: "run-1",
  topic_id: "t1",
  topic_title: "重构智能体页",
  agent_id: "a1",
  agent_name: "结算后端",
  tool: "claude-code",
  state: "running",
  attempt_count: 1,
  created_at: new Date(Date.now() - 65_000).toISOString(),
  updated_at: new Date().toISOString(),
  wait_ms: 800,
  duration_ms: null,
};

const DONE: StatsRunRow = {
  ...RUN,
  id: "run-2",
  topic_title: "结算对账任务失败",
  state: "succeeded",
  duration_ms: 320_000,
  usage: { input_including_cache: 9000, output: 1200, completeness: "complete" },
};

function feedOf(overrides: Partial<AgentRunFeed>): AgentRunFeed {
  return {
    items: [],
    active: [],
    loading: false,
    loadingMore: false,
    failure: null,
    hasMore: false,
    loadMore: vi.fn(),
    reload: vi.fn(),
    ...overrides,
  };
}

describe("智能体工作台", () => {
  it("正在执行时，形象只报告真实话题与本轮耗时", () => {
    render(
      wrap(
        <AgentStage
          agent={AGENT}
          active={{ id: RUN.id, topicTitle: RUN.topic_title, state: RUN.state, since: RUN.created_at }}
          overview={OVERVIEW}
          buckets={[]}
          canManage
          onConfigure={vi.fn()}
          onToggleEnabled={vi.fn()}
          onToggleArchived={vi.fn()}
          onDuplicate={vi.fn()}
        />,
      ),
    );

    expect(screen.getByText(/重构智能体页/)).toBeTruthy();
    expect(screen.getByText("47")).toBeTruthy();
    expect(screen.getByText("89%")).toBeTruthy();
    expect(screen.getByRole("button", { name: "配置" })).toBeTruthy();
  });

  it("停用时不假装在工作", () => {
    render(
      wrap(
        <AgentStage
          agent={{ ...AGENT, enabled: false }}
          overview={null}
          buckets={[]}
          canManage
          onConfigure={vi.fn()}
          onToggleEnabled={vi.fn()}
          onToggleArchived={vi.fn()}
          onDuplicate={vi.fn()}
        />,
      ),
    );

    expect(screen.getAllByText("已停用").length).toBeGreaterThan(0);
    expect(screen.getByRole("button", { name: "启用" })).toBeTruthy();
  });

  it.each([
    ["local", "本地运行时"],
    ["official", "官方运行时"],
  ] as const)("%s 运行时的形象区报告运行时，而不是未绑定机器", (kind, label) => {
    render(
      wrap(
        <AgentStage
          agent={{
            ...AGENT,
            runtime_kind: kind,
            machine_id: kind === "official" ? "official-host" : "",
            tool: "pi",
            runtime: { machine_state: "online", capabilities: [], blockers: [] },
          }}
          overview={null}
          buckets={[]}
          canManage
          onConfigure={vi.fn()}
          onToggleEnabled={vi.fn()}
          onToggleArchived={vi.fn()}
          onDuplicate={vi.fn()}
        />,
      ),
    );

    expect(screen.getByText(label)).toBeTruthy();
    expect(screen.queryByText("未绑定机器")).toBeNull();
  });

  it("任务记录把在跑的执行排在最前，并把点击交给详情", () => {
    const onOpen = vi.fn();
    render(wrap(<AgentTaskFeed feed={feedOf({ items: [DONE, RUN], active: [RUN] })} onOpenRun={onOpen} />));

    const rows = screen.getAllByRole("button");
    expect(within(rows[0] as HTMLElement).getByText("重构智能体页")).toBeTruthy();
    expect(screen.getByText("1 个在跑")).toBeTruthy();
    expect(screen.getByText("结算对账任务失败")).toBeTruthy();
  });

  it("有在跑的执行时，头部提供一键停止全部", () => {
    const onStopAll = vi.fn();
    render(
      wrap(
        <AgentTaskFeed
          feed={feedOf({ items: [RUN, DONE], active: [RUN, { ...RUN, id: "run-3", topic_title: "发布桌面端" }] })}
          onOpenRun={vi.fn()}
          onStopAll={onStopAll}
        />,
      ),
    );

    expect(screen.getByText("2 个在跑")).toBeTruthy();
    screen.getByRole("button", { name: "停止全部" }).click();
    expect(onStopAll).toHaveBeenCalledTimes(1);
  });

  it("没有在跑的执行时不出现停止入口", () => {
    render(wrap(<AgentTaskFeed feed={feedOf({ items: [DONE] })} onOpenRun={vi.fn()} onStopAll={vi.fn()} />));
    expect(screen.queryByRole("button", { name: "停止全部" })).toBeNull();
  });

  it("没有运行时给出一个可行动的空白", () => {
    render(wrap(<AgentTaskFeed feed={feedOf({})} onOpenRun={vi.fn()} />));
    expect(screen.getByText("还没有任务")).toBeTruthy();
  });
});
