import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, within } from "@testing-library/react";

import { ToastProvider } from "@/components/ui/toast";
import { I18nProvider } from "@/lib/i18n";
import { parseRoute } from "@/lib/router";
import { PreferencesProvider } from "@/providers/preferences";
import type { Agent, WorkGroup } from "@/lib/catalog";
import type { Member } from "@/lib/identity";

const GROUP: WorkGroup = {
  id: "group-1",
  name: "结算中心值班群",
  description: "收银链路的分诊与复核。",
  group_prompt: "先定位接口，再复核数据。",
  members: [
    { id: "agent-1", name: "阿岩", enabled: true, available: true },
    { id: "agent-2", name: "Atlas", enabled: true, available: true },
    { id: "agent-3", name: "白露", enabled: true, available: false },
  ],
  first_handler_agent_id: "agent-1",
  routing_rules: [
    {
      id: "r-review",
      when: { kind: "outcome", value: "需复核" },
      then: { action: "handoff", agent_ids: ["agent-2"] },
    },
    {
      id: "r-otherwise",
      when: { kind: "always" },
      then: { action: "choose", agent_ids: [] },
    },
  ],
  avatar: "",
  created_by: "user-1",
  created_at: "2026-11-01T00:00:00Z",
  updated_at: "2026-11-12T08:00:00Z",
  version: 3,
};

const AGENTS = [
  { id: "agent-1", name: "阿岩", enabled: true, public: true, created_by: "user-1", tool: "pi", can_use: true },
  { id: "agent-2", name: "Atlas", enabled: true, public: true, created_by: "user-1", tool: "pi", can_use: true },
  { id: "agent-3", name: "白露", enabled: true, public: false, created_by: "user-2", tool: "pi", can_use: false },
] as unknown as Agent[];

/** Signed-in creator of the fixture group. */
const session = {
  config: { baseUrl: "", workspaceId: "w1", token: "t" },
  user: { id: "user-1", display_name: "林知远" },
  can: () => false,
};

const state = { groups: [GROUP] as WorkGroup[], userId: "user-1" };

vi.mock("@/hooks/useMembers", () => ({
  useMembers: () => ({
    members: [{ user_id: "user-1", display_name: "林知远", email: "lin@example.com", role: "member" }] as unknown as Member[],
    loading: false,
    failure: null,
    reload: () => undefined,
  }),
}));

vi.mock("@/hooks/useCatalog", () => ({
  useWorkGroups: () => ({ data: state.groups, loading: false, failure: null, reload: () => undefined }),
  useAgents: () => ({ data: AGENTS, loading: false, failure: null, reload: () => undefined }),
}));

vi.mock("@/lib/session", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/session")>();
  return { ...actual, useSession: () => ({ ...session, user: { ...session.user, id: state.userId } }) };
});

vi.mock("@/lib/workflows", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/workflows")>();
  return { ...actual, listWorkflows: vi.fn(async () => []) };
});

vi.mock("@/lib/router", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/router")>();
  return { ...actual, navigate: vi.fn() };
});

const { WorkGroupsPage } = await import("@/pages/WorkGroupsPage");
const { WorkGroupDetailPage } = await import("@/pages/WorkGroupDetailPage");

function wrap(node: React.ReactNode) {
  return render(
    <PreferencesProvider>
      <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
        <ToastProvider>{node}</ToastProvider>
      </I18nProvider>
    </PreferencesProvider>,
  );
}

/**
 * Work groups follow the agent module: cards carry the group's core facts, the detail page only
 * shows the rules, and every change happens in the side sheet.
 */
describe("工作群模块", () => {
  it("地址里的工作群 id 进入详情，而不是列表", () => {
    expect(parseRoute("http://localhost/#/groups")).toEqual({ name: "groups" });
    expect(parseRoute("http://localhost/#/groups/group-1")).toEqual({ name: "group", id: "group-1" });
  });

  it("列表卡片给出名册、首条处理者与交接范围，整块进入详情", () => {
    wrap(<WorkGroupsPage />);

    const link = screen.getByRole("link", { name: /结算中心值班群/ });
    expect(link).toHaveAttribute("href", "#/groups/group-1");
    const card = link.closest("article")!;
    expect(within(card).getByText("3 个智能体")).toBeTruthy();
    expect(within(card).getByText("首条 阿岩")).toBeTruthy();
    expect(within(card).getByText("2 条规则")).toBeTruthy();
    expect(within(card).getByText("1 位成员当前不可用")).toBeTruthy();
  });

  it("详情页只展示分工与提示词，编辑在侧边弹出层里", () => {
    wrap(<WorkGroupDetailPage groupId="group-1" />);

    expect(screen.getByRole("heading", { level: 1, name: "结算中心值班群" })).toBeTruthy();
    expect(screen.getByText("交接流程")).toBeTruthy();
    expect(screen.getByText("结论「需复核」")).toBeTruthy();
    // The open-roster default does not repeat the first handler as a target node.
    expect(screen.getAllByText("阿岩")).toHaveLength(2);
    expect(screen.getByText("先定位接口，再复核数据。")).toBeTruthy();
    // Roles are read from the roster, not edited inline.
    expect(screen.getByText("首条")).toBeTruthy();
    expect(screen.queryByRole("textbox", { name: /名称/ })).toBeNull();
    // The flow and the roster are separate columns; a long roster scrolls inside its own column.
    expect(document.querySelectorAll("[data-detail-column]")).toHaveLength(2);
    expect(document.querySelector("[data-page-scroll]")).toHaveClass("desk:overflow-hidden");

    fireEvent.click(screen.getByRole("button", { name: /编辑/ }));

    const sheet = screen.getByRole("dialog");
    expect(within(sheet).getByLabelText(/名称/)).toHaveValue("结算中心值班群");
    const roster = within(sheet).getByRole("group", { name: "名册" });
    expect(within(roster).getByRole("button", { name: /阿岩/ })).toHaveAttribute("aria-pressed", "true");
    // A current member that became unusable stays visible so it can be removed.
    expect(within(roster).getByRole("button", { name: /白露/ })).toBeTruthy();
  });

  it("新建名册只列出能用的 Agent", () => {
    wrap(<WorkGroupsPage />);
    fireEvent.click(screen.getAllByRole("button", { name: /新建工作群/ })[0]!);

    const roster = within(screen.getByRole("dialog")).getByRole("group", { name: "名册" });
    expect(within(roster).getByRole("button", { name: /阿岩/ })).toBeTruthy();
    expect(within(roster).queryByRole("button", { name: /白露/ })).toBeNull();
  });

  it("成员不可用的工作群不提供发起话题入口", () => {
    state.groups = [GROUP];
    wrap(<WorkGroupsPage />);

    expect(screen.queryByRole("button", { name: /在「结算中心值班群」发起话题/ })).toBeNull();
  });

  it("移除成员后，指向它的规则目标一并清理并阻止保存", () => {
    state.groups = [GROUP];
    wrap(<WorkGroupDetailPage groupId="group-1" />);
    fireEvent.click(screen.getByRole("button", { name: /编辑/ }));
    const sheet = screen.getByRole("dialog");

    const roster = within(sheet).getByRole("group", { name: "名册" });
    const member = within(roster).getByRole("button", { name: /Atlas/ });
    expect(member).toHaveAttribute("aria-pressed", "true");

    fireEvent.click(member);

    expect(member).toHaveAttribute("aria-pressed", "false");
    // The review rule lost its only target, so the sheet explains the blocking issue.
    expect(within(sheet).getByText("选择一位成员")).toBeTruthy();
    expect(within(sheet).getByRole("button", { name: "保存" })).toBeDisabled();
  });

  it("新建时先填名称并选名册，缺一项就不能保存", () => {
    wrap(<WorkGroupsPage />);
    fireEvent.click(screen.getAllByRole("button", { name: /新建工作群/ })[0]!);

    const sheet = screen.getByRole("dialog");
    expect(within(sheet).getByRole("heading", { name: /新建工作群/ })).toBeTruthy();
    const save = within(sheet).getByRole("button", { name: "保存" });
    expect(save).toBeDisabled();

    fireEvent.change(within(sheet).getByLabelText(/名称/), { target: { value: "结算二线" } });
    expect(save).toBeDisabled();

    const roster = within(sheet).getByRole("group", { name: "名册" });
    fireEvent.click(within(roster).getByRole("button", { name: /阿岩/ }));
    expect(save).not.toBeDisabled();
  });

  it("非创建者没有编辑入口", () => {
    state.userId = "user-9";
    const { container } = wrap(<WorkGroupDetailPage groupId="group-1" />);

    expect(screen.queryByRole("button", { name: /编辑/ })).toBeNull();
    expect(container.querySelector(".lucide-lock")).toBeNull();
    state.userId = "user-1";
  });
});
