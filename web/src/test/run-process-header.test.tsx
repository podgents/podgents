import { describe, expect, it, vi } from "vitest";
import { render, screen } from "@testing-library/react";

import { PendingReplyItem } from "@/components/topics/PendingReplyItem";
import { RunActivity } from "@/components/topics/RunActivity";
import { TopicRunHistory } from "@/components/topics/TopicRunHistory";
import { buildDirectory } from "@/components/topics/directory";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";
import type { Agent } from "@/lib/catalog";
import type { Run, Topic } from "@/lib/conversation";

vi.mock("@/lib/conversation", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/conversation")>();
  return { ...actual, listRunLogs: vi.fn(async () => ({ items: [], last_id: 0, has_more: false })), streamRunLogs: vi.fn(async () => undefined) };
});

/**
 * Run activity titles reflect status: running shows "thinking"; queued shows the real wait reason;
 * completed shows a check and duration. Inline spinners are centered in 12px boxes.
 */

const AGENT: Agent = {
  id: "agent-1",
  name: "pi",
  visibility: "public",
  public: true,
  enabled: true,
  config_version: 1,
  machine_id: "machine-1",
  tool: "claude-code",
  model: "claude-sonnet-5",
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
  created_at: "2026-11-05T06:00:00Z",
  avatar: "",
  updated_at: "2026-11-05T06:00:00Z",
  runtime: { machine_state: "online", capabilities: [], blockers: [] },
};

const TOPIC = {
  id: "topic-1",
  workspace_id: "ws-1",
  title: "测试",
  visibility: "public",
  mode: "directed",
  status: "in_progress",
  owner: { kind: "user", id: "u1" },
  participants: [
    { kind: "user", id: "u1", name: "陈鹏", role: "owner" },
    { kind: "agent", id: "agent-1", name: "pi", role: "member" },
  ],
  subtopics: [],
  watermark: 7,
  pending_work: 0,
  created_by: "u1",
  created_at: "2026-11-05T06:00:00Z",
  updated_at: "2026-11-05T06:00:00Z",
  version: 3,
} as unknown as Topic;

const directory = buildDirectory(TOPIC, [], [AGENT]);

function wrap(node: React.ReactNode) {
  return (
    <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
      <PreferencesProvider>{node}</PreferencesProvider>
    </I18nProvider>
  );
}

function run(overrides: Partial<Run> = {}): Run {
  return {
    id: "run-1",
    topic_id: "topic-1",
    agent_id: AGENT.id,
    work_item_id: "work-1",
    trigger: "mention",
    input_watermark: 4,
    state: "running",
    created_at: new Date().toISOString(),
    updated_at: new Date().toISOString(),
    attempts: [
      {
        attempt_id: "attempt-1",
        attempt_no: 1,
        state: "running",
        tool: "claude-code",
        model: "claude-sonnet-5",
        started_at: new Date().toISOString(),
        created_at: new Date().toISOString(),
        duration_ms: 5700,
      },
    ],
    ...overrides,
  } as Run;
}

describe("执行过程的标题就是状态", () => {
  it("运行中写思考中，不再写固定的执行过程", () => {
    render(wrap(<RunActivity run={run()} directory={directory} />));

    const row = screen.getByRole("button", { name: /pi 的运行/ });
    expect(row).toHaveTextContent("思考中");
    expect(row).not.toHaveTextContent("执行过程");
    // Only running rows have a spinner.
    expect(row.querySelector(".mosaic-spin")).not.toBeNull();
  });

  it("排队与等待不转圈，写排队状态", () => {
    render(wrap(<RunActivity run={run({ state: "queued" })} directory={directory} />));

    const row = screen.getByRole("button", { name: /pi 的运行/ });
    expect(row).toHaveTextContent("排队中");
    expect(row.querySelector(".mosaic-spin")).toBeNull();
  });

  it("待回复但还没轮到它时，行内写工作项给出的真实等待原因", () => {
    render(
      wrap(
        <PendingReplyItem
          pending={{ key: "work-1", agentId: AGENT.id, phase: "waiting", reasonKey: "chat.wait.machine_offline", runs: [run({ state: "queued" })] }}
          directory={directory}
        />,
      ),
    );

    const pending = document.querySelector('[data-pending="work-1"]');
    expect(pending?.textContent).toContain("等待中 · 机器离线");
    expect(pending?.querySelector("[data-run]")).not.toBeNull();
  });

  it("成功结束只剩勾与耗时，失败写清结论", () => {
    const { unmount } = render(wrap(<RunActivity run={run({ state: "succeeded", attempts: [] })} directory={directory} />));
    const ok = screen.getByRole("button", { name: /pi 的运行/ });
    expect(ok).not.toHaveTextContent("执行过程");
    expect(ok).not.toHaveTextContent("思考中");
    expect(ok.textContent).toBe("—");
    unmount();

    render(wrap(<RunActivity run={run({ id: "run-fail", state: "failed", failure_reason: "tool_error" })} directory={directory} />));
    expect(screen.getByRole("button", { name: /pi 的运行/ })).toHaveTextContent("失败");
  });
});

describe("加载动画居中对齐", () => {
  it("运行行的状态图标与文字同一条中线", () => {
    render(wrap(<RunActivity run={run()} directory={directory} />));

    // The leading icon is a centered 12px box, not baseline-aligned.
    const icon = document.querySelector("[data-slot=trace-icon]");
    expect(icon?.className).toContain("size-3");
    expect(icon?.className).toContain("items-center");
    expect(icon?.querySelector(".mosaic-spin")?.className).toContain("mosaic-spin");
  });

  it("运行详情里执行中的行把 12px 加载动画装在居中的盒子里", () => {
    render(
      wrap(
        <TopicRunHistory
          history={{
            runs: [run()],
            loading: false,
            failed: false,
            hasMore: false,
            loadMore: async () => undefined,
          }}
          directory={directory}
          onOpenRun={() => undefined}
        />,
      ),
    );

    const state = document.querySelector('[data-slot="run-history-status"][data-state="running"]');
    expect(state).not.toBeNull();
    expect(state?.className).toContain("size-3");
    expect(state?.className).toContain("items-center");
    expect(state?.className).toContain("justify-center");
  });
});

