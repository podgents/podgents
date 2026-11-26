import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";

import { MessageStream } from "@/components/topics/MessageStream";
import { SubtopicStartBanner } from "@/components/topics/SubtopicStartBanner";
import { buildDirectory } from "@/components/topics/directory";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";
import type { Agent } from "@/lib/catalog";
import type { Message, Topic } from "@/lib/conversation";
import { canStartSubtopic, isDormantSubtopic } from "@/lib/subtopic";

vi.mock("@/lib/conversation", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/conversation")>();
  return {
    ...actual,
    listRunLogs: vi.fn(async () => ({ items: [], last_id: 0, has_more: false })),
    streamRunLogs: vi.fn(async () => undefined),
  };
});

const users = [{ user_id: "user", display_name: "陈鹏", email: "chen@example.dev", avatar: null }];
const agents = [{ id: "agent-a", name: "审阅者" } as Agent];

const child = {
  id: "child",
  title: "拆分登录",
  visibility: "public",
  status: "done",
  mode: "free",
  owner: { kind: "agent", id: "agent-a", name: "审阅者" },
  started_at: "2026-11-11T06:05:00Z",
  created_at: "2026-11-11T06:00:00Z",
};

const parent = {
  id: "parent",
  workspace_id: "ws",
  title: "父话题",
  visibility: "public",
  status: "in_progress",
  mode: "directed",
  owner: { kind: "user", id: "user", name: "陈鹏" },
  participants: [
    { kind: "user", id: "user", name: "陈鹏", role: "owner" },
    { kind: "agent", id: "agent-a", name: "审阅者", role: "member" },
  ],
  subtopics: [child],
  watermark: 2,
  pending_work: 0,
  created_by: "user",
  created_at: "2026-11-11T06:00:00Z",
  updated_at: "2026-11-11T06:00:00Z",
  version: 1,
} as unknown as Topic;

const notice = {
  id: "notice",
  topic_id: "parent",
  state: "delivered",
  sequence: 2,
  author_kind: "system",
  author_id: "system",
  body_format: "markdown",
  body: "",
  mentions: ["agent-a"],
  meta: { type: "subtopic_event", reason: "done", child_topic_id: "child", child_status: "done" },
  created_at: "2026-11-11T06:10:00Z",
} as unknown as Message;

function wrap(node: React.ReactNode) {
  return (
    <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
      <PreferencesProvider>{node}</PreferencesProvider>
    </I18nProvider>
  );
}

const directory = buildDirectory(parent, users as never, agents);
const noop = () => undefined;

describe("子话题启动与父话题回传", () => {
  it("终态子话题不再显示启动入口", () => {
    const dormant = {
      ...parent,
      parent_topic_id: "root",
      status: "todo",
      started_at: undefined,
      creator: { kind: "user", id: "user", name: "陈鹏" },
      participants: [{ kind: "user", id: "user", name: "陈鹏", role: "owner" }],
    } as unknown as Topic;
    expect(isDormantSubtopic(dormant)).toBe(true);
    expect(canStartSubtopic(dormant, "user")).toBe(true);
    expect(canStartSubtopic(dormant, "other")).toBe(false);

    const terminal = { ...dormant, status: "done" } as unknown as Topic;
    expect(isDormantSubtopic(terminal)).toBe(false);
    expect(canStartSubtopic(terminal, "user")).toBe(false);
  });

  it("未开始提示提供明确启动入口", () => {
    const onStart = vi.fn();
    render(wrap(<SubtopicStartBanner canStart starting={false} onStart={onStart} />));
    expect(screen.getByText("讨论尚未开始")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "开始讨论" }));
    expect(onStart).toHaveBeenCalledOnce();
  });

  it("父话题通知显示结论、@创建者和打开入口", () => {
    const onOpen = vi.fn();
    render(
      wrap(
        <MessageStream
          topic={parent}
          messages={[notice]}
          workStates={[]}
          runs={[]}
          operations={[]}
          directory={directory}
          currentUserId="user"
          decidingId={null}
          decideFailure={null}
          onDecide={noop}
          onOpenSubtopic={onOpen}
          onDownload={noop}
          onPreviewAttachment={noop}
          hasEarlier={false}
          loadingEarlier={false}
          onLoadEarlier={noop}
        />,
      ),
    );
    expect(screen.getByText("「拆分登录」已完成")).toBeInTheDocument();
    expect(screen.getByText("@审阅者")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "打开子话题" }));
    expect(onOpen).toHaveBeenCalledWith("child");
  });

  it("启动位置在首条启动后消息之前显示分隔", () => {
    const started = {
      ...parent,
      parent_topic_id: "root",
      mode: "free",
      started_at: "2026-11-11T06:05:00Z",
      subtopics: [],
    } as unknown as Topic;
    const before = {
      id: "m1", topic_id: "child", state: "processed", sequence: 1, author_kind: "user", author_id: "user",
      body_format: "markdown", body: "背景", created_at: "2026-11-11T06:00:00Z",
    } as unknown as Message;
    const after = {
      id: "m2", topic_id: "child", state: "processed", sequence: 2, author_kind: "user", author_id: "user",
      body_format: "markdown", body: "开始吧", created_at: "2026-11-11T06:10:00Z",
    } as unknown as Message;
    const { container } = render(
      wrap(
        <MessageStream
          topic={started}
          messages={[before, after]}
          workStates={[]}
          runs={[]}
          operations={[]}
          directory={directory}
          currentUserId="user"
          decidingId={null}
          decideFailure={null}
          onDecide={noop}
          onOpenSubtopic={noop}
          onDownload={noop}
          onPreviewAttachment={noop}
          hasEarlier={false}
          loadingEarlier={false}
          onLoadEarlier={noop}
        />,
      ),
    );
    expect(screen.getByText("讨论已开始")).toBeInTheDocument();
    expect(container.textContent?.indexOf("背景")).toBeLessThan(container.textContent?.indexOf("讨论已开始") ?? 0);
    expect(container.textContent?.indexOf("讨论已开始")).toBeLessThan(container.textContent?.indexOf("开始吧") ?? 0);
  });
});
