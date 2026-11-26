import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";

import { MessageItem } from "@/components/topics/MessageItem";
import { RunActivity } from "@/components/topics/RunActivity";
import { TopicDetail } from "@/components/topics/TopicDetail";
import { buildDirectory } from "@/components/topics/directory";
import { I18nProvider } from "@/lib/i18n";
import { messages } from "@/lib/messages";
import { PreferencesProvider } from "@/providers/preferences";
import type { Agent } from "@/lib/catalog";
import type { Message, Run, Topic } from "@/lib/conversation";

vi.mock("@/lib/conversation", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/conversation")>();
  return { ...actual, listRunLogs: vi.fn(), streamRunLogs: vi.fn() };
});

/**
 * Topic page interactions and information hierarchy:
 * - Message stats and run entry points are secondary: one small line, zero values omitted, no bordered boxes;
 * - Owner, visibility, speaking mode, and project are editable inline; message watermark is not shown;
 * - Redundant hints such as "next message starts the next round" do not appear.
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
  created_at: "2026-11-04T10:00:00Z",
  avatar: "",
  updated_at: "2026-11-04T10:00:00Z",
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

function baseRun(overrides: Partial<Run> = {}): Run {
  return {
    id: "run-1",
    topic_id: "topic-1",
    agent_id: AGENT.id,
    work_item_id: "work-1",
    trigger: "mention",
    input_watermark: 3,
    state: "succeeded",
    created_at: new Date(Date.now() - 4000).toISOString(),
    updated_at: new Date().toISOString(),
    attempts: [
      {
        attempt_id: "attempt-1",
        attempt_no: 1,
        state: "succeeded",
        tool: "claude-code",
        model: "claude-sonnet-5",
        started_at: new Date(Date.now() - 3000).toISOString(),
        created_at: new Date(Date.now() - 3000).toISOString(),
        duration_ms: 2800,
        tool_calls: [],
      },
    ],
    usage: { input_tokens: 1200, output_tokens: 130, cache_read_tokens: 900, cache_creation_tokens: 0, completeness: "complete" },
    ...overrides,
  } as Run;
}

const MESSAGE = {
  id: "msg-1",
  topic_id: "topic-1",
  sequence: 3,
  author_kind: "user",
  author_id: "u1",
  body: "你好",
  body_format: "markdown",
  state: "delivered",
  created_at: "2026-11-05T06:10:00Z",
} as unknown as Message;

const noop = () => undefined;

/** Menu is shadcn DropdownMenu (Radix): open with keyboard; pointerdown is not involved. */
function openMenu(name: RegExp) {
  const trigger = screen.getByRole("button", { name });
  trigger.focus();
  fireEvent.keyDown(trigger, { key: "Enter" });
}

describe("执行条目的信息层级", () => {
  it("成功摘要只留过程与耗时，用量仍在可访问名称里", () => {
    render(wrap(<RunActivity run={baseRun()} directory={directory} />));

    const row = screen.getByRole("button", { name: /成功/ });
    expect(screen.queryByText("成功")).toBeNull();
    expect(screen.queryByText(/次工具调用/)).toBeNull();
    expect(row).not.toHaveTextContent("1.3k");
    expect(row).toHaveAccessibleName(/1.3k Token/);
    expect(row).toHaveTextContent("2.8s");
    // One small line: does not occupy a whole bordered box.
    expect(row.closest("[data-run]")).not.toBeNull();
  });

  it("工具数量在可访问名称，点击摘要展开过程", () => {
    const run = baseRun();
    (run.attempts[0] as unknown as { tool_calls: unknown[] }).tool_calls = [{ id: "call-1", name: "Bash", status: "ok", summary: "go test", duration_ms: 900 }];
    render(wrap(<RunActivity run={run} directory={directory} />));

    const row = screen.getByRole("button", { name: /1 次工具调用/ });
    expect(screen.queryByText(/次工具调用/)).toBeNull();
    // Successful runs show only a check and duration, not a fixed "execution process" title.
    expect(row).not.toHaveTextContent("执行过程");
    expect(row).toHaveTextContent("2.8s");
    fireEvent.click(row);
    expect(row).toHaveAttribute("aria-expanded", "true");
    expect(screen.queryByRole("button", { name: "pi 的运行" })).toBeNull();
  });

  it("运行摘要只提供过程展开", () => {
    render(
      wrap(<RunActivity run={baseRun({ state: "running" })} directory={directory} />),
    );
    expect(screen.queryByRole("button", { name: /^中止$/ })).toBeNull();
  });
});

describe("用户消息上不写执行结果", () => {
  it("交付、处理中与失败都不压在发送者自己的消息下面", () => {
    render(
      wrap(
        <MessageItem
          message={MESSAGE}
          directory={directory}
          currentUserId="u1"
          runs={[]}
          onDownload={noop}
        />,
      ),
    );

    expect(screen.queryByText(/已处理/)).toBeNull();
    expect(screen.queryByText(/已交付/)).toBeNull();
    expect(screen.queryByText(/处理中/)).toBeNull();
    expect(screen.queryByText(/处理失败/)).toBeNull();
    expect(document.querySelector('[data-slot="message-delivery"]')).toBeNull();
  });
});

describe("话题信息可就地修改", () => {
  const baseProps = {
    topic: TOPIC,
    directory,
    runs: [],
    runHistory: { runs: [], hasMore: false, loading: false, failed: false, loadMore: async () => undefined },
    onOpenRun: noop,
    canManage: true,
    people: [
      { kind: "user" as const, id: "u1", name: "陈鹏" },
      { kind: "agent" as const, id: "agent-1", name: "pi" },
    ],
    projects: [
      { id: "p1", name: "示例项目" },
      { id: "p2", name: "运维" },
    ],
    onStatusChange: noop,
    onOpenSubtopic: noop,
    onInvite: noop,
    onConclusion: noop,
  };

  it("运行详情放在侧栏最后，包含自定义字段时也不改变顺序", () => {
    const { container } = render(wrap(<TopicDetail {...baseProps} topic={{ ...TOPIC, fields: [{ field_id: "f1", key: "group", field_type: "text", label: "分组", value: "体验", definition_removed: false }] }} />));
    const aside = container.querySelector('[data-slot="topic-detail"]');
    expect(aside?.lastElementChild).toHaveAttribute("data-slot", "topic-run-history");
    expect(screen.getByText("分组")).toBeInTheDocument();
  });

  it("消息水位不再出现", () => {
    render(wrap(<TopicDetail {...baseProps} />));
    expect(screen.queryByText("消息水位")).toBeNull();
    // Internal sequence 7 is not exposed as a "watermark".
    expect(screen.queryByText("7")).toBeNull();
  });

  it("负责人可以改成其他 Agent 或成员", async () => {
    const onOwnerChange = vi.fn();
    render(wrap(<TopicDetail {...baseProps} onOwnerChange={onOwnerChange} />));

    openMenu(/^负责人/);
    fireEvent.click(await screen.findByRole("menuitem", { name: /pi/ }));
    expect(onOwnerChange).toHaveBeenCalledWith({ kind: "agent", id: "agent-1" });
  });

  it("可见性可以改，改的是当前话题", async () => {
    const onVisibilityChange = vi.fn();
    render(wrap(<TopicDetail {...baseProps} onVisibilityChange={onVisibilityChange} />));

    openMenu(/^可见性/);
    fireEvent.click(await screen.findByRole("menuitem", { name: /私有/ }));
    expect(onVisibilityChange).toHaveBeenCalledWith("private");
  });

  it("发言模式与项目也在同一处修改", async () => {
    const onModeChange = vi.fn();
    const onProjectChange = vi.fn();
    render(
      wrap(<TopicDetail {...baseProps} onModeChange={onModeChange} onProjectChange={onProjectChange} />),
    );

    openMenu(/^发言模式/);
    fireEvent.click(await screen.findByRole("menuitem", { name: "自由发言" }));
    expect(onModeChange).toHaveBeenCalledWith("free");
    await waitFor(() => expect(screen.queryByRole("menuitem", { name: "自由发言" })).toBeNull());

    openMenu(/^项目/);
    fireEvent.click(await screen.findByRole("menuitem", { name: "运维" }));
    expect(onProjectChange).toHaveBeenCalledWith("p2");
  });

  it("子话题的可见性随父话题，只展示不可改（TP-11）", () => {
    render(wrap(<TopicDetail {...baseProps} topic={{ ...TOPIC, parent_topic_id: "parent-1" }} onVisibilityChange={noop} />));
    expect(screen.queryByRole("button", { name: /^可见性/ })).toBeNull();
    expect(screen.getByText("子话题一致")).toBeInTheDocument();
  });

  it("没有管理权限时不提供修改入口", () => {
    render(wrap(<TopicDetail {...baseProps} canManage={false} onVisibilityChange={noop} onOwnerChange={noop} />));
    expect(screen.queryByRole("button", { name: /^可见性/ })).toBeNull();
    expect(screen.queryByRole("button", { name: /^负责人/ })).toBeNull();
    // Values are still shown, but are not clickable editors.
    expect(screen.getAllByText("陈鹏").length).toBeGreaterThan(0);
  });
});

describe("删掉的冗余文案", () => {
  it("“下一条消息开启下一轮”不再作为文案存在", () => {
    expect("chat.roundNext" in messages["zh-CN"]).toBe(false);
    expect("chat.roundNext" in messages.en).toBe(false);
  });

  it("话题详情不再有消息水位", () => {
    expect("detail.watermark" in messages["zh-CN"]).toBe(false);
    expect("detail.watermark" in messages.en).toBe(false);
  });
});

