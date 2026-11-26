import { describe, expect, it, vi } from "vitest";
import { render } from "@testing-library/react";

import { TopicRailHarness } from "@/test/support/TopicRailHarness";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";
import type { Topic } from "@/lib/conversation";

/**
 * The meta row supplies the gap between the title and member icons;
 * topics without meta content skip it, so the title row has no extra blank space.
 */

let seq = 0;
function topic(overrides: Partial<Topic> & { title: string }): Topic {
  seq += 1;
  const now = new Date().toISOString();
  return {
    id: `t${seq}`,
    workspace_id: "w1",
    visibility: "public",
    status: "in_progress",
    mode: "free",
    owner: { kind: "user", id: "u1", name: "Alex" },
    participants: [{ kind: "user", id: "u1", name: "Alex", role: "owner" }],
    subtopics: [],
    watermark: 0,
    pending_work: 0,
    created_by: "u1",
    created_at: now,
    updated_at: now,
    version: 1,
    ...overrides,
  } as Topic;
}

const TOPICS: Topic[] = [
  topic({
    title: "带成员的话题",
    participants: [
      { kind: "user", id: "u1", name: "Alex", role: "owner" },
      { kind: "agent", id: "a1", name: "Pi", role: "member" },
    ],
  }),
  topic({ title: "只有标题的话题" }),
  topic({ title: "只挂项目的话题", project_id: "p1" }),
  topic({
    title: "私有话题",
    visibility: "private",
    pending_work: 2,
    participants: [
      { kind: "user", id: "u1", name: "Alex", role: "owner" },
      { kind: "agent", id: "a1", name: "Pi", role: "member" },
    ],
  }),
];

function Rail() {
  return (
    <PreferencesProvider>
      <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
        <TopicRailHarness
          topics={TOPICS}
          selectedId={null}
          loading={false}
          currentUserId="u1"
          projectName={(id) => (id === "p1" ? "基础设施" : undefined)}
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

function rowOf(container: HTMLElement, title: string) {
  const rows = [...container.querySelectorAll(".tl-item")];
  const row = rows.find((item) => item.querySelector(".t .ellipsis")?.textContent === title);
  if (!row) throw new Error(`找不到话题行：${title}`);
  return row;
}

describe("话题行的标题与成员图标间距", () => {
  it("有成员时渲染元信息行，标题行与它各自独立成行", () => {
    const { container } = render(<Rail />);
    const row = rowOf(container, "带成员的话题");
    expect(row.querySelector(".t")).not.toBeNull();
    expect(row.querySelector(".m")).not.toBeNull();
    expect(row.querySelector(".m .ava-agent")).not.toBeNull();
  });

  it("没有成员、项目、进度、待处理时不渲染空的元信息行", () => {
    const { container } = render(<Rail />);
    expect(rowOf(container, "只有标题的话题").querySelector(".m")).toBeNull();
  });

  it("只有项目标签时仍然保留元信息行", () => {
    const { container } = render(<Rail />);
    const meta = rowOf(container, "只挂项目的话题").querySelector(".m");
    expect(meta).not.toBeNull();
    expect(meta?.textContent).toContain("基础设施");
  });

  it("头像栈直接摆头像，不套一层行盒（否则会比其他色块高出一截）", () => {
    const { container } = render(<Rail />);
    const stack = rowOf(container, "带成员的话题").querySelector(".m > span.flex");
    expect(stack).not.toBeNull();
    expect(stack?.querySelector(":scope > .ava-agent")).not.toBeNull();
    expect(stack?.querySelector(":scope > span > .ava")).toBeNull();
  });

  it("私有话题的锁带让位钩子，悬停时与时间一起隐去", () => {
    const { container } = render(<Rail />);
    const lock = rowOf(container, "私有话题").querySelector(".t .vis-ic");
    expect(lock).not.toBeNull();
    expect(lock?.getAttribute("title")).toBe("私有");
  });
});
