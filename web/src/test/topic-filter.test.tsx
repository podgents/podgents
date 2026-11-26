import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";

import { TopicRailHarness } from "@/test/support/TopicRailHarness";
import { I18nProvider } from "@/lib/i18n";
import type { Topic, TopicStatus, TopicVisibility } from "@/lib/conversation";
import { PreferencesProvider } from "@/providers/preferences";

/**
 * Asserts filters combine freely (AND logic), the panel stays open after a selection, and summary/clear controls work.
 */

let seq = 0;
function topic(overrides: Partial<Topic> & { title: string }): Topic {
  seq += 1;
  const status: TopicStatus = overrides.status ?? "in_progress";
  const visibility: TopicVisibility = overrides.visibility ?? "public";
  return {
    id: `t${seq}`,
    workspace_id: "w1",
    visibility,
    status,
    mode: "free",
    owner: { kind: "user", id: "u1", name: "Alex" },
    participants: [{ kind: "user", id: "u1", name: "Alex", role: "owner" }],
    subtopics: [],
    watermark: 0,
    pending_work: overrides.pending_work ?? 0,
    created_by: overrides.created_by ?? "u1",
    created_at: new Date().toISOString(),
    updated_at: overrides.updated_at ?? new Date().toISOString(),
    version: 1,
    ...overrides,
  };
}

const TOPICS: Topic[] = [
  topic({ title: "接入新机器", status: "in_progress", visibility: "public", pending_work: 2, project_id: "p1" }),
  topic({ title: "私有讨论", status: "in_progress", visibility: "private" }),
  topic({ title: "已完成的一项", status: "done", visibility: "public", created_by: "u2" }),
  topic({ title: "别人的话题", status: "todo", visibility: "public", created_by: "u2" }),
];

const PROJECT_NAMES: Record<string, string> = { p1: "基础设施" };

function Rail(overrides: Partial<React.ComponentProps<typeof TopicRailHarness>> = {}) {
  return (
    <PreferencesProvider>
      <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
        <TopicRailHarness
          topics={TOPICS}
          selectedId={null}
          loading={false}
          currentUserId="u1"
          projectName={(id) => PROJECT_NAMES[id]}
          onSelect={vi.fn()}
          onNew={vi.fn()}
          hasMore={false}
          loadingMore={false}
          onLoadMore={vi.fn()}
          canManage={() => true}
          onSetPinned={vi.fn().mockResolvedValue(undefined)}
          onSetArchived={vi.fn().mockResolvedValue(undefined)}
          {...overrides}
        />
      </I18nProvider>
    </PreferencesProvider>
  );
}

/** Clicks a filter chip in the dialog. */
function toggle(label: string) {
  const chip = within(screen.getByRole("dialog")).getByRole("button", { name: label });
  fireEvent.click(chip);
  return chip;
}

async function openFilters() {
  fireEvent.click(screen.getByRole("button", { name: "筛选话题" }));
  return screen.findByRole("dialog");
}

describe("话题自由筛选", () => {
  it("标题旁的漏斗按钮保留完整条件，列表上方同时有一排快速筛选 chip", () => {
    render(<Rail />);
    expect(screen.getByRole("button", { name: "筛选话题" })).toBeInTheDocument();
    const quick = screen.getByRole("group", { name: "快速筛选" });
    for (const label of ["全部", "我参与的", "进行中", "有待处理", "已归档"]) {
      expect(within(quick).getByRole("button", { name: label })).toBeInTheDocument();
    }
    // Low-frequency filters like project stay in the funnel panel, not in the quick row.
    expect(within(quick).queryByRole("button", { name: "项目" })).not.toBeInTheDocument();
    // The running view is a standalone icon toggle beside the group and filter buttons.
    const running = screen.getByRole("button", { name: "只看运行中" });
    expect(running).toHaveAttribute("aria-pressed", "false");
    expect(running.textContent).toBe("");
    expect(within(quick).queryByRole("button", { name: "只看运行中" })).not.toBeInTheDocument();
  });

  it("面板里可以自由组合状态与可见性（并且关系）", async () => {
    render(<Rail />);
    await openFilters();

    toggle("进行中");
    // The panel stays open after a single selection.
    expect(screen.getByRole("dialog")).toBeInTheDocument();
    expect(screen.getByText("接入新机器")).toBeInTheDocument();
    expect(screen.getByText("私有讨论")).toBeInTheDocument();
    expect(screen.queryByText("已完成的一项")).not.toBeInTheDocument();

    toggle("公开");
    expect(screen.getByText("接入新机器")).toBeInTheDocument();
    expect(screen.queryByText("私有讨论")).not.toBeInTheDocument();

    // Adding pending work leaves a single intersection match.
    toggle("有待处理");
    expect(screen.getByText("接入新机器")).toBeInTheDocument();
    expect(screen.queryByText("私有讨论")).not.toBeInTheDocument();
  });

  it("我参与的与项目条件同样可组合，按钮带生效数量、摘要可一键清除", async () => {
    render(<Rail />);
    await openFilters();

    toggle("我参与的");
    toggle("基础设施");
    expect(screen.queryByText("已完成的一项")).not.toBeInTheDocument();
    expect(screen.queryByText("私有讨论")).not.toBeInTheDocument();
    expect(screen.getByText("接入新机器")).toBeInTheDocument();

    // Badge shows active filter dimensions (participation + project).
    expect(screen.getByRole("button", { name: "筛选话题" })).toHaveTextContent("2");
    expect(screen.getByText("已筛选 2 项")).toBeInTheDocument();

    fireEvent.click(within(screen.getByText("已筛选 2 项").parentElement as HTMLElement).getByRole("button", { name: "清除筛选" }));
    expect(screen.getByText("已完成的一项")).toBeInTheDocument();
    expect(screen.getByText("别人的话题")).toBeInTheDocument();
    expect(screen.queryByText("已筛选 2 项")).not.toBeInTheDocument();
  });

  it("没有任何话题带项目时，面板不出现项目分组", async () => {
    render(
      <PreferencesProvider>
        <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
          <TopicRailHarness
            topics={[topic({ title: "无项目话题" })]}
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
      </PreferencesProvider>,
    );
    await openFilters();
    expect(within(screen.getByRole("dialog")).queryByText("项目")).not.toBeInTheDocument();
  });
});

describe("快速筛选与行内置顶/归档", () => {
  const ARCHIVED_AT = new Date().toISOString();
  const railTopics: Topic[] = [
    topic({ title: "普通话题", status: "in_progress" }),
    topic({ title: "置顶的一项", status: "done", pinned_at: ARCHIVED_AT }),
    topic({ title: "归档的一项", status: "done", archived_at: ARCHIVED_AT }),
  ];

  it("快速筛选一点即生效：进行中只留进行中的话题，全部恢复", () => {
    render(<Rail topics={railTopics} />);
    const quick = screen.getByRole("group", { name: "快速筛选" });
    fireEvent.click(within(quick).getByRole("button", { name: "进行中" }));
    expect(screen.getByText("普通话题")).toBeInTheDocument();
    expect(screen.queryByText("置顶的一项")).not.toBeInTheDocument();
    fireEvent.click(within(quick).getByRole("button", { name: "全部" }));
    expect(screen.getByText("置顶的一项")).toBeInTheDocument();
  });

  it("归档话题默认收起，点“已归档”才出现", () => {
    render(<Rail topics={railTopics} />);
    expect(screen.queryByText("归档的一项")).not.toBeInTheDocument();
    const quick = screen.getByRole("group", { name: "快速筛选" });
    fireEvent.click(within(quick).getByRole("button", { name: "已归档" }));
    expect(screen.getByText("归档的一项")).toBeInTheDocument();
    expect(screen.queryByText("普通话题")).not.toBeInTheDocument();
    // Archived rows offer restore instead of archive.
    expect(screen.getByRole("button", { name: "恢复" })).toBeInTheDocument();
  });

  it("置顶话题归入“置顶”分组并排在最前", () => {
    render(<Rail topics={railTopics} />);
    expect(screen.getByText("置顶")).toBeInTheDocument();
    const pinnedRow = screen.getByText("置顶的一项").closest(".tl-item");
    expect(pinnedRow?.getAttribute("data-pinned")).toBe("true");
    // Pinned rows offer unpin.
    expect(within(pinnedRow as HTMLElement).getByRole("button", { name: "取消置顶" })).toBeInTheDocument();
  });

  it("行内操作直连回调：置顶与归档都带上目标话题", async () => {
    const onSetPinned = vi.fn().mockResolvedValue(undefined);
    const onSetArchived = vi.fn().mockResolvedValue(undefined);
    render(<Rail topics={railTopics} onSetPinned={onSetPinned} onSetArchived={onSetArchived} />);

    const row = screen.getByText("普通话题").closest(".tl-item") as HTMLElement;
    fireEvent.click(within(row).getByRole("button", { name: "置顶" }));
    expect(onSetPinned).toHaveBeenCalledWith(expect.objectContaining({ title: "普通话题" }), true);

    // Row buttons are disabled while the pin request is pending; wait before archiving.
    await waitFor(() => expect(onSetPinned).toHaveBeenCalled());
    fireEvent.click(within(row).getByRole("button", { name: "归档" }));
    expect(onSetArchived).toHaveBeenCalledWith(expect.objectContaining({ title: "普通话题" }), true);
  });

  it("两侧各一颗横移按钮，只在那一侧还能滚时出现", async () => {
    render(<Rail topics={railTopics} />);
    const quick = screen.getByRole("group", { name: "快速筛选" });
    const right = screen.getByRole("button", { name: "向右滚动", hidden: true });
    const left = screen.getByRole("button", { name: "向左滚动", hidden: true });
    // Left button at row start, right at row end; hidden buttons take zero width, aligning All and the search box.
    const row = quick.parentElement as HTMLElement;
    expect(row.firstElementChild).toBe(left);
    expect(row.lastElementChild).toBe(right);
    expect(quick.previousElementSibling).toBe(left);
    expect(left.getAttribute("data-visible")).toBeNull();
    expect(right.getAttribute("data-visible")).toBeNull();
    expect(right).toBeDisabled();
    expect(left).toBeDisabled();

    // jsdom does not lay out; set content and viewport widths explicitly, then scroll to trigger measurement.
    Object.defineProperty(quick, "scrollWidth", { value: 330, configurable: true });
    Object.defineProperty(quick, "clientWidth", { value: 263, configurable: true });
    fireEvent.scroll(quick);
    await waitFor(() => expect(right).not.toBeDisabled());
    expect(left).toBeDisabled();
    expect(right.getAttribute("data-visible")).toBe("true");
    expect(quick.getAttribute("data-fade")).toBe("end");

    const scrollTo = vi.fn();
    (quick as HTMLElement & { scrollTo: typeof scrollTo }).scrollTo = scrollTo;
    fireEvent.click(right);
    expect(scrollTo).toHaveBeenCalledWith(expect.objectContaining({ left: expect.any(Number) }));

    // Scrolled to the middle: both sides are visible, enabled, and faded.
    Object.defineProperty(quick, "scrollLeft", { value: 40, configurable: true, writable: true });
    fireEvent.scroll(quick);
    expect(left).not.toBeDisabled();
    expect(right).not.toBeDisabled();
    expect(left.getAttribute("data-visible")).toBe("true");
    expect(quick.getAttribute("data-fade")).toBe("both");

    // Scrolled to the end: right button hides and disables, leaving only the left.
    Object.defineProperty(quick, "scrollLeft", { value: 67, configurable: true, writable: true });
    fireEvent.scroll(quick);
    await waitFor(() => expect(right).toBeDisabled());
    expect(left).not.toBeDisabled();
    expect(right.getAttribute("data-visible")).toBeNull();
    expect(quick.getAttribute("data-fade")).toBe("start");
  });

  it("没有管理权限时行内不出现置顶/归档入口", () => {
    render(<Rail topics={railTopics} canManage={() => false} onSetPinned={vi.fn()} onSetArchived={vi.fn()} />);
    expect(screen.queryByRole("button", { name: "置顶" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "归档" })).not.toBeInTheDocument();
  });
});
