import { describe, expect, it, vi } from "vitest";
import { render, screen } from "@testing-library/react";

import { TopicRailHarness } from "@/test/support/TopicRailHarness";
import { I18nProvider } from "@/lib/i18n";
import type { Topic, TopicLastMessage } from "@/lib/conversation";
import { PreferencesProvider } from "@/providers/preferences";

/**
 * Row previews read the newest message the server already flattened: author, one line of text,
 * and the attachment count when there is nothing to quote. Running agents show the same ring
 * as everywhere else, so a busy row is recognizable without opening it.
 */

let seq = 0;

function topic(overrides: Partial<Topic> & { title: string }): Topic {
  seq += 1;
  return {
    id: `t${seq}`,
    workspace_id: "w1",
    visibility: "public",
    status: "in_progress",
    mode: "free",
    owner: { kind: "user", id: "u1", name: "Alex" },
    participants: [
      { kind: "user", id: "u1", name: "Alex", role: "owner" },
      { kind: "agent", id: "a1", name: "Pi", role: "member" },
    ],
    subtopics: [],
    watermark: 3,
    pending_work: 0,
    created_by: "u1",
    created_at: "2026-01-01T00:00:00.000Z",
    updated_at: "2026-01-01T00:00:00.000Z",
    version: 1,
    ...overrides,
  };
}

function lastMessage(overrides: Partial<TopicLastMessage> = {}): TopicLastMessage {
  return {
    kind: "agent",
    author_id: "a1",
    author_name: "Pi",
    body_format: "markdown",
    excerpt: "已经把侧边栏的宽度改好了",
    attachments: 0,
    sequence: 3,
    created_at: "2026-01-01T00:00:00.000Z",
    ...overrides,
  };
}

function Rail({ topics }: { topics: Topic[] }) {
  return (
    <PreferencesProvider>
      <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
        <TopicRailHarness
          topics={topics}
          selectedId={null}
          loading={false}
          currentUserId="u1"
          projectName={() => undefined}
          onSelect={vi.fn()}
          onNew={vi.fn()}
          hasMore={false}
          loadingMore={false}
          onLoadMore={vi.fn()}
        />
      </I18nProvider>
    </PreferencesProvider>
  );
}

describe("话题卡片的最新回复", () => {
  it("显示作者与单行内容，并去掉 markdown 记号", () => {
    render(
      <Rail
        topics={[
          topic({
            title: "重做话题页",
            last_message: lastMessage({ excerpt: "**进度**：`TopicRail` 已改完，细节见 [提交](http://x) " }),
          }),
        ]}
      />,
    );
    const preview = screen.getByText(/进度：TopicRail 已改完/);
    expect(preview).toBeInTheDocument();
    expect(preview.textContent).toContain("Pi：");
    expect(preview.textContent).not.toContain("**");
    expect(preview.textContent).not.toContain("`");
    expect(preview.textContent).not.toContain("http://x");
  });

  it("自己的消息用「你」，系统消息不带作者", () => {
    const { unmount } = render(
      <Rail topics={[topic({ title: "自己的", last_message: lastMessage({ kind: "user", author_id: "u1", author_name: "Alex" }) })]} />,
    );
    expect(screen.getByText(/^你：/)).toBeInTheDocument();
    unmount();

    render(
      <Rail
        topics={[
          topic({
            title: "系统的",
            last_message: lastMessage({ kind: "system", author_id: "system", author_name: "", excerpt: "子话题已完成" }),
          }),
        ]}
      />,
    );
    const preview = screen.getByText("子话题已完成");
    expect(preview.textContent).not.toContain("：");
  });

  it("没有正文时用附件数量代替", () => {
    render(
      <Rail
        topics={[
          topic({
            title: "只有附件",
            last_message: lastMessage({ body_format: "attachment_only", excerpt: " ", attachments: 2 }),
          }),
        ]}
      />,
    );
    expect(screen.getByText("2 个附件")).toBeInTheDocument();
  });

  it("运行中的 Agent 头像带运行态，其他人没有", () => {
    const { container } = render(
      <Rail topics={[topic({ title: "跑起来了", last_message: lastMessage(), running_agents: ["a1"] })]} />,
    );
    expect(container.querySelectorAll(".ava-agent.is-running")).toHaveLength(1);
  });

  it("没有运行中的 Agent 时不带运行态", () => {
    const { container } = render(<Rail topics={[topic({ title: "空闲", last_message: lastMessage() })]} />);
    expect(container.querySelector(".ava-agent.is-running")).toBeNull();
  });
});
