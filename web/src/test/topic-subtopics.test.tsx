import { describe, expect, it, vi } from "vitest";
import { render, screen } from "@testing-library/react";

import { MessageStream } from "@/components/topics/MessageStream";
import { TopicDetail } from "@/components/topics/TopicDetail";
import { buildDirectory } from "@/components/topics/directory";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";
import type { Message, Topic } from "@/lib/conversation";

vi.mock("@/lib/conversation", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/conversation")>();
  return {
    ...actual,
    listRunLogs: vi.fn(async () => ({ items: [], last_id: 0, has_more: false })),
    streamRunLogs: vi.fn(async () => undefined),
  };
});

const TOPIC = {
  id: "topic",
  workspace_id: "ws",
  title: "父话题",
  visibility: "public",
  status: "in_progress",
  mode: "free",
  owner: { kind: "user", id: "user" },
  participants: [{ kind: "user", id: "user", name: "陈鹏", role: "owner" }],
  subtopics: [
    {
      id: "child",
      title: "拆分登录",
      visibility: "public",
      status: "in_progress",
      mode: "free",
      owner: { kind: "user", id: "user" },
      created_at: "2026-11-11T06:00:00Z",
    },
  ],
  subtopic_progress: { total: 1, todo: 0, in_progress: 1, awaiting_feedback: 0, done: 0, cancelled: 0 },
  watermark: 1,
  pending_work: 0,
  created_by: "user",
  created_at: "2026-11-11T06:00:00Z",
  updated_at: "2026-11-11T06:00:00Z",
  version: 1,
} as unknown as Topic;

const MESSAGE = {
  id: "m1",
  topic_id: "topic",
  state: "delivered",
  sequence: 1,
  author_kind: "user",
  author_id: "user",
  body_format: "markdown",
  body: "开始讨论",
  created_at: "2026-11-11T06:00:00Z",
} as unknown as Message;

const directory = buildDirectory(TOPIC, [], []);
const noop = () => undefined;

function wrap(node: React.ReactNode) {
  return (
    <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
      <PreferencesProvider>{node}</PreferencesProvider>
    </I18nProvider>
  );
}

describe("子话题", () => {
  it("会话流只承载消息，不把子话题列表排在最后", () => {
    const { container } = render(
      wrap(
        <MessageStream
          topic={TOPIC}
          messages={[MESSAGE]}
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

    expect(screen.getByText("开始讨论")).toBeInTheDocument();
    expect(screen.queryByText("拆分登录")).toBeNull();
    expect(container.querySelector(".subtopic-card")).toBeNull();
  });

  it("详情区展示子话题及进度", () => {
    render(
      wrap(
        <TopicDetail
          topic={TOPIC}
          directory={directory}
          runs={[]}
          runHistory={{ runs: [], hasMore: false, loading: false, failed: false, loadMore: async () => undefined }}
          onOpenRun={noop}
          onStatusChange={noop}
          onOpenSubtopic={noop}
          onInvite={noop}
          onConclusion={noop}
        />,
      ),
    );

    expect(screen.getByText("拆分登录")).toBeInTheDocument();
    expect(screen.getByText("0 / 1 已完成")).toBeInTheDocument();
  });
});
