import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";

import { ToastProvider } from "@/components/ui/toast";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";
import type { Project, WorkGroup } from "@/lib/catalog";
import type { Workflow } from "@/lib/workflows";

/**
 * Archival for automations, projects and work groups:
 * - archived records leave the default list and live behind the archive switch;
 * - restored records return without opening a form.
 */

const WORKFLOW: Workflow = {
  id: "wf1",
  workspace_id: "w1",
  name: "每日对账巡检",
  description: "每天早上核对昨天的结算差异。",
  icon: "chart",
  color: "jade",
  enabled: true,
  trigger: { kind: "schedule", mode: "cron", cron: "0 9 * * *", timezone: "Asia/Shanghai" },
  steps: [{ id: "s1", kind: "agent", instruction: "拉取昨天的结算流水。" }],
  run_count: 2,
  created_by: "u1",
  created_at: "2026-10-01T00:00:00Z",
  updated_at: "2026-11-12T01:02:00Z",
  version: 1,
};

const ARCHIVED_WORKFLOW: Workflow = {
  ...WORKFLOW,
  id: "wf2",
  name: "旧版巡检",
  enabled: false,
  archived_at: "2026-11-10T10:00:00Z",
};

const PROJECT: Project = {
  id: "p1",
  name: "结算中心 2.0",
  description: "统一收银、退款与对账。",
  links: [],
  apps: [],
  avatar: "",
  created_by: "u1",
  created_at: "2026-10-01T00:00:00Z",
  updated_at: "2026-11-12T08:00:00Z",
  version: 1,
  topics: [],
};

const ARCHIVED_PROJECT: Project = {
  ...PROJECT,
  id: "p2",
  name: "旧结算中心",
  archived_at: "2026-11-10T10:00:00Z",
};

const GROUP: WorkGroup = {
  id: "g1",
  name: "结算中心值班群",
  description: "收银链路的分诊与复核。",
  group_prompt: "",
  members: [],
  first_handler_agent_id: "",
  routing_rules: [],
  avatar: "",
  created_by: "u1",
  created_at: "2026-11-01T00:00:00Z",
  updated_at: "2026-11-12T08:00:00Z",
  version: 1,
};

const ARCHIVED_GROUP: WorkGroup = {
  ...GROUP,
  id: "g2",
  name: "旧值班群",
  archived_at: "2026-11-10T10:00:00Z",
};

const session = {
  config: { baseUrl: "", workspaceId: "w1", token: "t" },
  user: { id: "u1", display_name: "林知远" },
  role: "member",
  can: () => true,
};

vi.mock("@/lib/session", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/session")>();
  return { ...actual, useSession: () => session };
});

const archiveCalls = vi.hoisted(() => ({
  workflow: vi.fn(),
  project: vi.fn(),
  group: vi.fn(),
}));

vi.mock("@/lib/catalog", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/catalog")>();
  return {
    ...actual,
    getProject: vi.fn(async (_config, _workspaceId, id: string) =>
      id === ARCHIVED_PROJECT.id ? ARCHIVED_PROJECT : PROJECT,
    ),
    setProjectArchived: archiveCalls.project,
    setWorkGroupArchived: archiveCalls.group,
  };
});

vi.mock("@/lib/workflows", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/workflows")>();
  return {
    ...actual,
    listWorkflows: vi.fn(async (_config, _workspaceId, _groupId, _signal, archived = false) =>
      archived ? [ARCHIVED_WORKFLOW] : [WORKFLOW],
    ),
    getWorkflow: vi.fn(async () => WORKFLOW),
    setWorkflowArchived: archiveCalls.workflow,
  };
});

vi.mock("@/hooks/useCatalog", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/hooks/useCatalog")>();
  return {
    ...actual,
    useWorkGroups: (_config: unknown, archived = false) => ({
      data: archived ? [ARCHIVED_GROUP] : [GROUP],
      loading: false,
      failure: null,
      reload: () => undefined,
    }),
    useProjects: (_config: unknown, archived = false) => ({
      data: archived ? [ARCHIVED_PROJECT] : [PROJECT],
      loading: false,
      failure: null,
      reload: () => undefined,
    }),
    useAgents: () => ({ data: [], loading: false, failure: null, reload: () => undefined }),
  };
});

vi.mock("@/hooks/useDelivery", () => ({
  useApps: () => ({ data: [], loading: false, failure: null, reload: () => undefined }),
}));

vi.mock("@/hooks/useMembers", () => ({
  useMembers: () => ({ members: [], loading: false, failure: null, reload: () => undefined }),
}));

vi.mock("@/lib/router", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/router")>();
  return { ...actual, navigate: vi.fn(), replaceHash: vi.fn() };
});

const { AutomationsPage } = await import("@/pages/AutomationsPage");
const { AutomationDetailPage } = await import("@/pages/AutomationDetailPage");
const { ProjectsPage } = await import("@/pages/ProjectsPage");
const { WorkGroupsPage } = await import("@/pages/WorkGroupsPage");

function wrap(node: React.ReactNode) {
  return render(
    <PreferencesProvider>
      <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
        <ToastProvider>{node}</ToastProvider>
      </I18nProvider>
    </PreferencesProvider>,
  );
}

beforeEach(() => {
  archiveCalls.workflow.mockReset();
  archiveCalls.project.mockReset();
  archiveCalls.group.mockReset();
});

describe("自动化归档", () => {
  it("归档的自动化默认收起，切到已归档可以恢复", async () => {
    archiveCalls.workflow.mockResolvedValue({ ...ARCHIVED_WORKFLOW, archived_at: undefined });
    wrap(<AutomationsPage id={null} />);

    await waitFor(() => expect(screen.getByText("每日对账巡检")).toBeTruthy());
    expect(screen.queryByText("旧版巡检")).toBeNull();

    fireEvent.click(screen.getByRole("button", { name: /已归档/ }));
    await waitFor(() => expect(screen.getByText("旧版巡检")).toBeTruthy());
    expect(screen.queryByText("每日对账巡检")).toBeNull();

    fireEvent.click(screen.getByRole("button", { name: "恢复" }));
    await waitFor(() => expect(archiveCalls.workflow).toHaveBeenCalledWith(expect.anything(), "w1", "wf2", false));
  });

  it("详情页为在用的自动化提供归档入口", async () => {
    archiveCalls.workflow.mockResolvedValue({ ...WORKFLOW, archived_at: "2026-11-19T10:00:00Z", enabled: false });
    wrap(<AutomationDetailPage workflowId="wf1" />);

    await waitFor(() => expect(screen.getByRole("heading", { name: "每日对账巡检" })).toBeTruthy());
    fireEvent.click(screen.getByRole("button", { name: "归档" }));
    await waitFor(() => expect(archiveCalls.workflow).toHaveBeenCalledWith(expect.anything(), "w1", "wf1", true));
  });
});

describe("项目归档", () => {
  it("归档的项目默认收起，切到已归档可以恢复", async () => {
    archiveCalls.project.mockResolvedValue({ ...ARCHIVED_PROJECT, archived_at: undefined });
    wrap(<ProjectsPage />);

    await waitFor(() => expect(screen.getByText("结算中心 2.0")).toBeTruthy());
    expect(screen.queryByText("旧结算中心")).toBeNull();

    fireEvent.click(screen.getByRole("button", { name: /已归档/ }));
    await waitFor(() => expect(screen.getByText("旧结算中心")).toBeTruthy());
    expect(screen.queryByText("结算中心 2.0")).toBeNull();

    fireEvent.click(screen.getByRole("button", { name: "恢复" }));
    await waitFor(() => expect(archiveCalls.project).toHaveBeenCalledWith(expect.anything(), "w1", "p2", false));
  });
});

describe("工作群归档", () => {
  it("归档的工作群默认收起，切到已归档可以恢复", async () => {
    archiveCalls.group.mockResolvedValue({ ...ARCHIVED_GROUP, archived_at: undefined });
    wrap(<WorkGroupsPage />);

    await waitFor(() => expect(screen.getByText("结算中心值班群")).toBeTruthy());
    expect(screen.queryByText("旧值班群")).toBeNull();

    fireEvent.click(screen.getByRole("button", { name: /已归档/ }));
    await waitFor(() => expect(screen.getByText("旧值班群")).toBeTruthy());
    expect(screen.queryByText("结算中心值班群")).toBeNull();

    fireEvent.click(screen.getByRole("button", { name: "恢复" }));
    await waitFor(() => expect(archiveCalls.group).toHaveBeenCalledWith(expect.anything(), "w1", "g2", false));
  });
});
