import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, within } from "@testing-library/react";

import { TopicRailHarness } from "@/test/support/TopicRailHarness";
import { I18nProvider } from "@/lib/i18n";
import type { Topic } from "@/lib/conversation";
import type { TopicAppOption } from "@/lib/topicRail";
import { PreferencesProvider } from "@/providers/preferences";

/**
 * Grouping rearranges the same filtered rows by a catalogue dimension; the running quick
 * filter narrows to topics with an executing agent. Both read fields the list already has.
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
    participants: [{ kind: "user", id: "u1", name: "Alex", role: "owner" }],
    subtopics: [],
    watermark: 0,
    pending_work: 0,
    created_by: "u1",
    created_at: new Date().toISOString(),
    updated_at: new Date().toISOString(),
    version: 1,
    ...overrides,
  };
}

const TOPICS: Topic[] = [
  topic({
    title: "基础设施接入",
    project_id: "p1",
    group: { group_id: "g1", name: "平台组", routing_rules: [], roster: [] },
    running_agents: ["a1"],
  }),
  topic({ title: "体验走查", project_id: "p2", updated_at: "2026-01-01T00:00:00.000Z" }),
  topic({ title: "未归类讨论" }),
];

const PROJECT_NAMES: Record<string, string> = { p1: "基础设施", p2: "体验" };

/** Two apps link the same project, so its topics belong to both; the other project has none. */
const APPS: TopicAppOption[] = [
  { id: "app1", name: "控制台", projectIds: ["p1"] },
  { id: "app2", name: "网关", projectIds: ["p1"] },
];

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
          apps={APPS}
          onSelect={vi.fn()}
          onNew={vi.fn()}
          hasMore={false}
          loadingMore={false}
          onLoadMore={vi.fn()}
          canManage={() => true}
          {...overrides}
        />
      </I18nProvider>
    </PreferencesProvider>
  );
}

function groupLabels(): string[] {
  return [...document.querySelectorAll(".tl-group")].map((node) => node.textContent ?? "");
}

async function chooseGrouping(label: string) {
  fireEvent.click(screen.getByRole("button", { name: "分组话题" }));
  const dialog = await screen.findByRole("dialog");
  fireEvent.click(within(dialog).getByRole("button", { name: label }));
}

describe("话题运行中开关", () => {
  it("小图标按钮只保留有 Agent 正在运行的话题，点全部恢复", () => {
    render(<Rail />);
    const quick = screen.getByRole("group", { name: "快速筛选" });
    const toggle = screen.getByRole("button", { name: "只看运行中" });
    fireEvent.click(toggle);
    expect(toggle).toHaveAttribute("aria-pressed", "true");
    expect(toggle).toHaveClass("bg-surface-3");

    expect(screen.getByText("基础设施接入")).toBeInTheDocument();
    expect(screen.queryByText("体验走查")).not.toBeInTheDocument();
    expect(screen.queryByText("未归类讨论")).not.toBeInTheDocument();

    fireEvent.click(within(quick).getByRole("button", { name: "全部" }));
    expect(screen.getByText("体验走查")).toBeInTheDocument();
    expect(toggle).toHaveAttribute("aria-pressed", "false");
    expect(toggle).not.toHaveClass("bg-surface-3");
  });

  it("开关独立于筛选面板，不计入漏斗按钮的生效数量", async () => {
    render(<Rail />);
    fireEvent.click(screen.getByRole("button", { name: "只看运行中" }));

    expect(screen.getByRole("button", { name: "筛选话题" })).not.toHaveTextContent("1");
    fireEvent.click(screen.getByRole("button", { name: "筛选话题" }));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).queryByRole("button", { name: "只看运行中" })).not.toBeInTheDocument();
  });
});

describe("话题分组", () => {
  it("默认仍是置顶、活跃、更早的时间分组", () => {
    render(<Rail />);
    expect(groupLabels()).toEqual(["活跃", "更早"]);
  });

  it("按项目分组，未关联项目的话题单独成组排在最后", async () => {
    render(<Rail />);
    await chooseGrouping("项目");

    expect(groupLabels()).toEqual(["基础设施", "体验", "无项目"]);
    const group = [...document.querySelectorAll(".tl-group")].find((node) => node.textContent === "基础设施");
    expect(group?.nextElementSibling).toHaveTextContent("基础设施接入");
  });

  it("按工作群分组，使用创建时带入的群名", async () => {
    render(<Rail />);
    await chooseGrouping("工作群");

    expect(groupLabels()).toEqual(["平台组", "无工作群"]);
  });

  it("按应用分组时，同一话题出现在项目关联的每个应用下", async () => {
    render(<Rail />);
    await chooseGrouping("应用");

    expect(groupLabels()).toEqual(["控制台", "网关", "无关联应用"]);
    // The project's topic is relevant to both apps; the app grouping does not pick one arbitrarily.
    expect(screen.getAllByText("基础设施接入")).toHaveLength(2);
  });

  it("工作空间没有应用时不提供应用分组", async () => {
    render(<Rail apps={[]} />);
    fireEvent.click(screen.getByRole("button", { name: "分组话题" }));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByRole("button", { name: "项目" })).toBeInTheDocument();
    expect(within(dialog).queryByRole("button", { name: "应用" })).not.toBeInTheDocument();
  });

  it("切到目录分组后不再提供手动排序手柄，切回时间恢复", async () => {
    render(<Rail />);
    expect(document.querySelectorAll(".tl-grip")).toHaveLength(TOPICS.length);

    await chooseGrouping("项目");
    expect(document.querySelectorAll(".tl-grip")).toHaveLength(0);

    const dialog = screen.getByRole("dialog");
    fireEvent.click(within(dialog).getByRole("button", { name: "时间" }));
    expect(document.querySelectorAll(".tl-grip")).toHaveLength(TOPICS.length);
  });
});
