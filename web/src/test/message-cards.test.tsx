import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";

import { MessageItem } from "@/components/topics/MessageItem";
import { PendingReplyItem } from "@/components/topics/PendingReplyItem";
import { RunActivity } from "@/components/topics/RunActivity";
import { buildDirectory } from "@/components/topics/directory";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";
import type { Agent } from "@/lib/catalog";
import type { Message, Run, Topic } from "@/lib/conversation";

vi.mock("@/lib/conversation", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/conversation")>();
  return { ...actual, listRunLogs: vi.fn(async () => ({ items: [], last_id: 0, has_more: false })), streamRunLogs: vi.fn(async () => undefined) };
});

/**
 * Messages and runs render as cards: body, attachments, and run share one card;
 * own messages align right without an avatar, while others keep avatar and name;
 * pending replies use the same card radius and padding.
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
const noop = () => undefined;

function wrap(node: React.ReactNode) {
  return (
    <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
      <PreferencesProvider>{node}</PreferencesProvider>
    </I18nProvider>
  );
}

function message(id: string, kind: "user" | "agent", body = "消息内容"): Message {
  return {
    id,
    topic_id: "topic-1",
    sequence: 1,
    author_kind: kind,
    author_id: kind === "user" ? "u1" : AGENT.id,
    body_format: "markdown",
    body,
    state: "delivered",
    created_at: "2026-11-09T04:00:00Z",
  } as unknown as Message;
}

function run(overrides: Partial<Run> = {}): Run {
  return {
    id: "run-1",
    topic_id: "topic-1",
    agent_id: AGENT.id,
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
      },
    ],
    ...overrides,
  } as Run;
}

describe("消息卡片", () => {
  it("自己的消息靠右、不带头像，别人保留头像与名字", () => {
    const { container } = render(
      wrap(
        <>
          <MessageItem message={message("m1", "user")} directory={directory} currentUserId="u1" runs={[]} onDownload={noop} />
          <MessageItem message={message("m2", "agent")} directory={directory} currentUserId="u1" runs={[]} onDownload={noop} />
        </>,
      ),
    );

    const rows = [...container.querySelectorAll('[data-slot="message"]')];
    expect(rows.map((row) => row.getAttribute("data-align"))).toEqual(["end", "start"]);
    expect(rows[0]?.querySelector('[data-slot="message-avatar"]')).toBeNull();
    expect(rows[0]?.textContent).not.toContain("陈鹏");
    expect(rows[1]?.querySelector('[data-slot="message-avatar"]')).not.toBeNull();
    expect(rows[1]?.textContent).toContain("pi");

    const cards = [...container.querySelectorAll('[data-slot="message-card"]')];
    expect(cards.map((card) => card.getAttribute("data-variant"))).toEqual(["mine", "agent"]);
    // Body text stays in the same card; no separate bubble.
    expect(container.querySelector('[data-slot="bubble"]')).toBeNull();
    expect(cards[0]?.textContent).toContain("消息内容");
    expect(cards[1]?.textContent).toContain("消息内容");
  });

  it("执行过程是消息卡里的一张内嵌卡片，收起时只留标题行", () => {
    const { container } = render(
      wrap(
        <MessageItem
          message={message("m2", "agent")}
          directory={directory}
          currentUserId="u1"
          runs={[run()]}
          onDownload={noop}
        />,
      ),
    );

    const card = container.querySelector('[data-slot="message-card"]');
    const process = card?.querySelector("[data-run]");
    expect(process).not.toBeNull();
    expect(process?.closest('[data-slot="message-card"]')).toBe(card);
    expect(process?.querySelector('[data-slot="trace-collapsible-trigger"]')).not.toBeNull();
    // On success, only a check and duration remain, with no fixed label.
    expect(process?.textContent).not.toContain("执行过程");
  });

  it("排队中的待回复也是一张卡，写真实原因", () => {
    const { container } = render(
      wrap(
        <PendingReplyItem
          pending={{ key: "work-1", agentId: AGENT.id, phase: "waiting", reasonKey: "chat.wait.machine_offline", runs: [] }}
          directory={directory}
        />,
      ),
    );

    const card = container.querySelector('[data-slot="pending-card"]');
    expect(card).not.toBeNull();
    expect(card?.textContent).toContain("等待中 · 机器离线");
    expect(card?.className).toContain("rounded-lg");
    expect(card?.className).toContain("border-warn-line");
  });

  it("运行中的待回复只有一张过程卡，不再叠一层气泡", () => {
    const { container } = render(
      wrap(
        <PendingReplyItem
          pending={{ key: "work-1", agentId: AGENT.id, phase: "working", reasonKey: "chat.wait.unknown", runs: [run({ state: "running" })] }}
          directory={directory}
        />,
      ),
    );

    const pending = container.querySelector('[data-pending="work-1"]');
    expect(pending?.querySelectorAll("[data-run]")).toHaveLength(1);
    expect(pending?.querySelector('[data-slot="bubble"]')).toBeNull();
    expect(pending?.querySelector('[data-slot="pending-card"]')).toBeNull();
    expect(screen.getByRole("status")).toHaveTextContent("思考中");
  });
});

describe("过程卡片", () => {
  it("卡片头就是触发器，默认折叠，点开才铺步骤", () => {
    const { container } = render(wrap(<RunActivity run={run({ state: "running" })} directory={directory} />));

    const card = container.querySelector("[data-run]");
    expect(card?.className).toContain("rounded-lg");
    expect(card?.className).toContain("border-line");
    const trigger = card?.querySelector('[data-slot="trace-collapsible-trigger"]');
    expect(trigger).toHaveAttribute("aria-expanded", "false");
    expect(trigger?.className).toContain("px-2.5");

    fireEvent.click(trigger as HTMLElement);
    expect(trigger).toHaveAttribute("aria-expanded", "true");
  });
});
