import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";

import { MessageItem } from "@/components/topics/MessageItem";
import { TopicDetail } from "@/components/topics/TopicDetail";
import { buildDirectory } from "@/components/topics/directory";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";
import type { Agent } from "@/lib/catalog";
import type { Message, Topic } from "@/lib/conversation";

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
    expect(screen.queryByRole("button", { name: /^状态/ })).toBeNull();
    expect(screen.queryByRole("button", { name: /^可见性/ })).toBeNull();
    expect(screen.queryByRole("button", { name: /^负责人/ })).toBeNull();
    // Values are still shown, but are not clickable editors.
    expect(screen.getAllByText("陈鹏").length).toBeGreaterThan(0);
  });

  it("renders participant chips with inline names, owner cues, and bot indicators", () => {
    const botAgent: Agent = {
      ...AGENT,
      id: "agent-bot",
      name: "黄晨鹏的个人助理",
      bot: { enabled: true },
    } as Agent;
    const topicWithBot = {
      ...TOPIC,
      participants: [
        { kind: "user", id: "u1", name: "陈鹏", role: "owner" },
        { kind: "agent", id: "agent-1", name: "pi", role: "member" },
        { kind: "agent", id: "agent-bot", name: "黄晨鹏的个人助理", role: "member" },
      ],
    } as unknown as Topic;
    const dirWithBot = buildDirectory(topicWithBot, [], [AGENT, botAgent]);

    const { container } = render(wrap(<TopicDetail {...baseProps} topic={topicWithBot} directory={dirWithBot} />));
    const chips = Array.from(container.querySelectorAll(".ppl-stack .ppl-chip"));
    expect(chips).toHaveLength(3);
    const [ownerChip, agentChip, botChip] = chips;

    // Owner chip carries owner marker and inline avatar class.
    expect(ownerChip).toHaveClass("is-owner");
    expect(ownerChip?.querySelector(".ppl-ava")).not.toBeNull();
    expect(ownerChip?.querySelector(".ppl-name")?.textContent).toBe("陈鹏");

    // Agent chip links to the agent without elevating into a sibling-covering z-20 layer.
    expect(agentChip?.tagName).toBe("A");
    expect(agentChip).not.toHaveClass("z-20");
    expect(agentChip?.querySelector(".ppl-name")?.textContent).toBe("pi");
    expect(agentChip?.querySelector(".ppl-bot-ic")).toBeNull();

    // Bot chip keeps its icon inside the chip alongside the name.
    expect(botChip?.tagName).toBe("A");
    expect(botChip).toHaveClass("is-bot");
    expect(botChip?.querySelector(".ppl-name")?.textContent).toBe("黄晨鹏的个人助理");
    expect(botChip?.querySelector(".ppl-bot-ic")).not.toBeNull();
  });
});

