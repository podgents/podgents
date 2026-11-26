import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";

import { AgentStage } from "@/components/agents/AgentStage";
import { ToastProvider } from "@/components/ui/toast";
import { I18nProvider } from "@/lib/i18n";
import { AgentsPage } from "@/pages/AgentsPage";
import type { Agent } from "@/lib/catalog";
import { PreferencesProvider } from "@/providers/preferences";

/**
 * Agent archival:
 * - archived agents leave the default list and live behind the archive switch;
 * - archiving and restoring are available from the agent console, and nothing else changes.
 */

const AGENT: Agent = {
  id: "a1",
  name: "结算后端",
  description: "负责结算链路",
  visibility: "public",
  public: true,
  enabled: true,
  config_version: 3,
  machine_id: "m1",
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
  avatar: "",
  created_by: "u1",
  created_at: "2026-11-01T10:00:00Z",
  updated_at: "2026-11-07T10:00:00Z",
  runtime: { machine_state: "online", capabilities: [], blockers: [] },
};

const ARCHIVED: Agent = { ...AGENT, id: "a2", name: "旧版脚本", archived_at: "2026-11-10T10:00:00Z" };

/** The restore entry follows the same rule as the server: creator, or the manage-any permission. */
const viewer = vi.hoisted(() => ({ id: "u1", managesAny: true }));

vi.mock("@/lib/session", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/session")>();
  return {
    ...actual,
    useSession: () => ({
      config: { baseUrl: "", workspaceId: "w1", token: "t" },
      user: { id: viewer.id, display_name: "林知远" },
      can: (point: string) => viewer.managesAny && point === "workspace.agent.manage_any",
    }),
  };
});

/** The list reads the set-aside view from the server; both hooks answer per view. */
vi.mock("@/hooks/useCatalog", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/hooks/useCatalog")>();
  const paged = (items: Agent[]) => ({
    items,
    counts: { all: items.length, archived: 1 },
    loading: false,
    loadingMore: false,
    hasMore: false,
    failure: null,
    reload: () => undefined,
    loadMore: () => undefined,
  });
  return {
    ...actual,
    useAgentsPaged: (_config: unknown, archived = false) => paged(archived ? [ARCHIVED] : [AGENT]),
    useAgents: (_config: unknown, _enabled = true, archived = false) => ({
      data: archived ? [ARCHIVED] : [AGENT],
      loading: false,
      failure: null,
      reload: () => undefined,
    }),
    useMachines: () => ({ data: [], loading: false, failure: null, reload: () => undefined }),
  };
});

vi.mock("@/hooks/useAgentActivity", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/hooks/useAgentActivity")>();
  return {
    ...actual,
    useWorkspaceAgentRuns: () => ({ data: { rows: [] }, loading: false, failure: null, reload: () => undefined }),
  };
});

vi.mock("@/hooks/useMembers", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/hooks/useMembers")>();
  return { ...actual, useMembers: () => ({ members: [], loading: false, failure: null, reload: () => undefined }) };
});

function wrap(node: React.ReactNode) {
  return (
    <PreferencesProvider>
      <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
        <ToastProvider>{node}</ToastProvider>
      </I18nProvider>
    </PreferencesProvider>
  );
}

beforeEach(() => {
  viewer.id = "u1";
  viewer.managesAny = true;
});

describe("Agent 归档", () => {
  it("归档的 Agent 默认收起，切到已归档才出现", async () => {
    render(wrap(<AgentsPage />));

    expect(screen.getByText("结算后端")).toBeTruthy();
    expect(screen.queryByText("旧版脚本")).toBeNull();
    // The end-of-list sentinel is a prop, never stray text in the grid.
    expect(screen.queryByText(/more=/)).toBeNull();

    fireEvent.click(screen.getByRole("button", { name: /已归档/ }));

    await waitFor(() => expect(screen.getByText("旧版脚本")).toBeTruthy());
    expect(screen.queryByText("结算后端")).toBeNull();
    // The archived card says so and restores without opening the detail page.
    expect(screen.getAllByText("已归档")).toHaveLength(2);
    expect(screen.getByRole("button", { name: "恢复" })).toBeTruthy();
  });

  it("别人创建的 Agent 没有管理权限时不显示恢复", async () => {
    viewer.id = "u2";
    viewer.managesAny = false;
    render(wrap(<AgentsPage />));

    fireEvent.click(screen.getByRole("button", { name: /已归档/ }));

    await waitFor(() => expect(screen.getByText("旧版脚本")).toBeTruthy());
    expect(screen.queryByRole("button", { name: "恢复" })).toBeNull();
  });

  it("工作台按归档状态提供归档或恢复入口", () => {
    const live = render(
      wrap(
        <AgentStage
          agent={AGENT}
          overview={null}
          buckets={[]}
          canManage
          onConfigure={vi.fn()}
          onToggleEnabled={vi.fn()}
          onToggleArchived={vi.fn()}
          onDuplicate={vi.fn()}
        />,
      ),
    );
    expect(screen.getByRole("button", { name: "归档" })).toBeTruthy();
    live.unmount();

    render(
      wrap(
        <AgentStage
          agent={ARCHIVED}
          overview={null}
          buckets={[]}
          canManage
          onConfigure={vi.fn()}
          onToggleEnabled={vi.fn()}
          onToggleArchived={vi.fn()}
          onDuplicate={vi.fn()}
        />,
      ),
    );
    expect(screen.getByRole("button", { name: "恢复" })).toBeTruthy();
    expect(screen.getByText("已归档")).toBeTruthy();
  });
});
