import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, screen, waitFor } from "@testing-library/react";

import { ProjectEditorSheet } from "@/components/projects/ProjectEditorSheet";
import { ProjectTaskSheet } from "@/components/projects/ProjectTaskSheet";
import { DEFAULT_NAV } from "@/components/shell/nav";
import { buildDirectory } from "@/components/topics/directory";
import { filterTopicLocalSessions, resolveStageSessionName } from "@/components/topics/conversation/stageResolvers";
import type { Agent, Machine, Project, ProjectTask } from "@/lib/catalog";
import type { Run, Topic } from "@/lib/conversation";
import type { App } from "@/lib/delivery";
import type { DesktopLiveStageSessionSummary } from "@/lib/desktop";
import type { Member } from "@/lib/identity";
import {
  botBrowserSessionName,
  defaultTopicBrowserSessionName,
  topicBrowserSessionName,
} from "@/lib/topicStage";
import { ProjectDetailPage } from "@/pages/ProjectDetailPage";
import { ProjectsPage } from "@/pages/ProjectsPage";
import { makeAgent, makeMachine, makeTopic, TEST_NOW } from "@/test/fixtures";
import type { EventEnvelope } from "@contracts/event-envelope";

function sampleRun(overrides: Partial<Run>): Run {
  return {
    id: "run-1",
    topic_id: "lead-topic-1",
    agent_id: "a-lead",
    trigger: "direct",
    input_watermark: 1,
    config_version: 1,
    state: "succeeded",
    attempt_count: 1,
    attempts: [],
    created_at: TEST_NOW,
    updated_at: TEST_NOW,
    ...overrides,
  };
}
import { setEditorText } from "@/test/editor";
import { renderApp } from "@/test/harness";

const mocks = vi.hoisted(() => ({
  narrow: false,
  session: {
    config: { baseUrl: "", workspaceId: "w1", token: "t" },
    user: { id: "u1", display_name: "林知远" },
    role: "admin",
    can: () => true,
  },
  agents: [] as Agent[],
  machines: [] as Machine[],
  members: [{ user_id: "u1", display_name: "林知远", email: "lin@example.com", role: "admin" }] as unknown as Member[],
  projects: [] as Project[],
  detailProject: null as Project | null,
  conversationTopic: null as Topic | null,
  conversationRuns: [] as Run[],
  listTopicRuns: vi.fn(),
  tasks: [] as ProjectTask[],
  apps: [] as App[],
  repos: [{ id: "r1", name: "payments", url: "https://github.com/acme/payments", default_branch: "main", visibility: "public" }],
  openTopic: vi.fn(),
  navigate: vi.fn(),
  reloadProject: vi.fn(),
  reloadTasks: vi.fn(),
  setTasks: vi.fn(),
  api: {
    createProject: vi.fn(),
    updateProject: vi.fn(),
    setProjectArchived: vi.fn(),
    createProjectTask: vi.fn(),
    updateProjectTask: vi.fn(),
    deleteProjectTask: vi.fn(),
    dispatchProjectTask: vi.fn(),
    dispatchReadyProjectTasks: vi.fn(),
  },
}));

const ok = <T,>(data: T) => ({ data, loading: false, failure: null, reload: vi.fn() });

vi.mock("@/lib/session", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/lib/session")>()),
  useSession: () => mocks.session,
  useOptionalSession: () => mocks.session,
}));
vi.mock("@/lib/router", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/lib/router")>()),
  navigate: mocks.navigate,
  replaceHash: vi.fn(),
}));
vi.mock("@/providers/topicDrawer", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/providers/topicDrawer")>()),
  useOptionalTopicDrawer: () => ({ openTopic: mocks.openTopic }),
}));
vi.mock("@/lib/catalog", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/lib/catalog")>()),
  ...mocks.api,
}));
vi.mock("@/lib/conversation", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/lib/conversation")>()),
  listTopicRuns: (...args: unknown[]) => mocks.listTopicRuns(...args),
}));
vi.mock("@/components/topics/RunDetailDialog", () => ({
  RunDetailDialog: ({ topicId, runId, onClose }: { topicId: string; runId: string; onClose: () => void }) => (
    <div role="dialog" data-testid="run-detail-dialog" data-topic={topicId} data-run={runId}>
      <button type="button" onClick={onClose}>关闭运行详情</button>
    </div>
  ),
}));
vi.mock("@/hooks/useCatalog", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/hooks/useCatalog")>()),
  useAgents: () => ok(mocks.agents),
  useMachines: () => ok(mocks.machines),
  useProjects: (_c: unknown, archived = false) => ok(archived ? [] : mocks.projects),
  useWorkspaceLinks: () => ok([]),
}));
vi.mock("@/hooks/use-mobile", () => ({
  useBelow: () => mocks.narrow,
  useIsMobile: () => mocks.narrow,
}));
vi.mock("@/hooks/useRepositories", () => ({ useRepositories: () => ok(mocks.repos) }));
vi.mock("@/hooks/useMembers", () => ({ useMembers: () => ({ members: mocks.members, loading: false, failure: null, reload: vi.fn() }) }));
vi.mock("@/hooks/useInfra", async (importOriginal) => ({ ...(await importOriginal<typeof import("@/hooks/useInfra")>()), useEnvironments: () => ok([]) }));
vi.mock("@/hooks/useDelivery", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/hooks/useDelivery")>()),
  useApps: () => ok(mocks.apps),
  useAppEnvironmentIndex: () => ok({ byApp: new Map() }),
}));
vi.mock("@/hooks/useControlPlane", () => ({
  useMeta: () => ({ meta: null, loading: false, failure: null }),
  useEventStream: () => ({ connected: true, status: "live", events: [], cursor: 0, lastEvent: null, retry: vi.fn(), subscribe: () => () => undefined }),
}));
vi.mock("@/hooks/useProjectDetails", () => ({
  useProjectDetails: () => ({
    project: mocks.detailProject,
    allProjects: mocks.projects,
    loading: false,
    failure: null,
    reload: mocks.reloadProject,
  }),
}));
vi.mock("@/hooks/useProjectTasks", () => ({
  useProjectTasks: () => ({
    tasks: mocks.tasks,
    loading: false,
    failure: null,
    reload: mocks.reloadTasks,
    setTasks: mocks.setTasks,
  }),
}));
vi.mock("@/hooks/useConversation", () => ({
  useConversation: () => ({
    topic: mocks.conversationTopic,
    messages: [],
    workItems: [],
    runs: mocks.conversationRuns,
    operations: [],
    presence: new Map(),
    loading: false,
    failure: null,
    hasEarlier: false,
    loadingEarlier: false,
    hasLater: false,
    loadingLater: false,
    loadingRange: false,
    actions: {
      send: vi.fn().mockResolvedValue(undefined),
      sync: vi.fn().mockResolvedValue(undefined),
      decide: vi.fn().mockResolvedValue(undefined),
      withdraw: vi.fn().mockResolvedValue(undefined),
      loadEarlier: vi.fn().mockResolvedValue(undefined),
      loadLater: vi.fn().mockResolvedValue(undefined),
      loadUntilSequence: vi.fn().mockResolvedValue(undefined),
      loadRangeAfterSequence: vi.fn().mockResolvedValue(undefined),
      jumpToLatest: vi.fn().mockResolvedValue(undefined),
      submitInteraction: vi.fn().mockResolvedValue(undefined),
    },
  }),
}));

const LEAD_PROJECT: Project = {
  id: "p-lead",
  name: "Payment Platform",
  description: "Checkout and ledger revamp",
  key: "PAY",
  status: "active",
  lead_agent_id: "a-lead",
  lead_agent_name: "LeadBot",
  lead_topic_id: "lead-topic-1",
  dispatch_mode: "review_before_dispatch",
  brief: "Keep all migrations reversible and test with PostgreSQL.",
  max_parallel_tasks: 3,
  repositories: [{ name: "payments", url: "https://github.com/acme/payments", default_branch: "main" }],
  members: [
    { agent_id: "a-worker", name: "WorkerBot", role: "worker", enabled: true },
    { agent_id: "a-rev", name: "ReviewBot", role: "reviewer", enabled: true },
  ],
  task_counts: {
    total: 3,
    backlog: 0,
    todo: 2,
    in_progress: 1,
    in_review: 0,
    blocked: 0,
    done: 0,
    cancelled: 0,
    running: 1,
  },
  links: [],
  apps: [],
  topics: [],
  avatar: "",
  created_by: "u1",
  created_at: TEST_NOW,
  updated_at: TEST_NOW,
  version: 2,
};

const CLASSIC_PROJECT: Project = {
  id: "p-classic",
  name: "Legacy Portal",
  description: "Maintenance",
  links: [],
  apps: [],
  topics: [],
  avatar: "",
  created_by: "u1",
  created_at: TEST_NOW,
  updated_at: TEST_NOW,
  version: 1,
};

const SAMPLE_TASKS: ProjectTask[] = [
  {
    id: "t-1",
    project_id: "p-lead",
    seq: 1,
    key: "PAY-1",
    title: "Add invoice schema",
    spec: "Create invoices table",
    status: "in_progress",
    priority: "high",
    position: 0,
    assignee: { kind: "agent", id: "a-worker", name: "WorkerBot" },
    reviewer: { kind: "agent", id: "a-rev", name: "ReviewBot" },
    topic_id: "task-topic-1",
    depends_on: [],
    blocked_by_count: 0,
    ready: true,
    running_agents: ["a-worker"],
    branch: "feat/invoice-schema",
    pr_url: "https://github.com/acme/payments/pull/12",
    created_at: TEST_NOW,
    updated_at: TEST_NOW,
    version: 1,
  },
  {
    id: "t-2",
    project_id: "p-lead",
    seq: 2,
    key: "PAY-2",
    title: "Implement export endpoint",
    spec: "GET /invoices/export",
    status: "todo",
    priority: "medium",
    position: 1,
    assignee: { kind: "agent", id: "a-worker", name: "WorkerBot" },
    depends_on: [],
    blocked_by_count: 0,
    ready: true,
    created_at: TEST_NOW,
    updated_at: TEST_NOW,
    version: 1,
  },
  {
    id: "t-3",
    project_id: "p-lead",
    seq: 3,
    key: "PAY-3",
    title: "Build CSV UI download",
    spec: "Download button on invoice history table",
    status: "todo",
    priority: "low",
    position: 2,
    assignee: { kind: "agent", id: "a-worker", name: "WorkerBot" },
    depends_on: ["t-1"],
    blocked_by_count: 1,
    ready: false,
    created_at: TEST_NOW,
    updated_at: TEST_NOW,
    version: 1,
  },
];

describe("Lead Agent project workbench UI", () => {
  beforeEach(() => {
    mocks.narrow = false;
    mocks.agents = [
      makeAgent({ id: "a-lead", name: "LeadBot", enabled: true, can_use: true }),
      makeAgent({ id: "a-worker", name: "WorkerBot", enabled: true, can_use: true }),
      makeAgent({ id: "a-rev", name: "ReviewBot", enabled: true, can_use: true }),
    ];
    mocks.machines = [makeMachine({ id: "m1", name: "dev-box" })];
    mocks.projects = [LEAD_PROJECT, CLASSIC_PROJECT];
    mocks.detailProject = LEAD_PROJECT;
    mocks.conversationTopic = makeTopic({
      id: "lead-topic-1",
      title: "Payment Platform · Lead",
      participants: [
        { kind: "user", id: "u1", name: "林知远", role: "owner" },
        { kind: "agent", id: "a-lead", name: "LeadBot", role: "member" },
      ],
    });
    mocks.conversationRuns = [];
    mocks.listTopicRuns.mockReset().mockResolvedValue([]);
    mocks.tasks = SAMPLE_TASKS;
    mocks.openTopic.mockReset();
    mocks.navigate.mockReset();
    mocks.reloadProject.mockReset();
    mocks.reloadTasks.mockReset();
    mocks.setTasks.mockReset();
    Object.values(mocks.api).forEach((fn) => fn.mockReset());
  });

  afterEach(() => {
    cleanup();
  });

  it("filters Lead-led projects on ProjectsPage and shows Lead progress badges", () => {
    renderApp(<ProjectsPage />, { locale: "zh-CN", withSession: false });

    expect(screen.getByText("Payment Platform")).toBeTruthy();
    expect(screen.getByText("Legacy Portal")).toBeTruthy();
    expect(screen.getByText("LeadBot")).toBeTruthy();
    expect(screen.getByText("0/3")).toBeTruthy();

    fireEvent.click(screen.getByRole("radio", { name: "Lead 主导 1" }));
    expect(screen.getByText("Payment Platform")).toBeTruthy();
    expect(screen.queryByText("Legacy Portal")).toBeNull();
  });

  it("renders Lead Workbench board, list quick-add, overview tab, dispatch actions, and task topic drawer", async () => {
    mocks.api.dispatchReadyProjectTasks.mockResolvedValue({ dispatched: [SAMPLE_TASKS[1]], skipped: [] });
    mocks.api.createProjectTask.mockResolvedValue({ ...SAMPLE_TASKS[1], id: "t-4", key: "PAY-4", title: "Audit logs" });

    renderApp(<ProjectDetailPage projectId="p-lead" />, { locale: "zh-CN", withSession: false });

    // Board shows tasks, Lead header badges, and docked Lead Room starter actions.
    expect(screen.getByText("PAY-1")).toBeTruthy();
    expect(screen.getByText("Add invoice schema")).toBeTruthy();
    expect(screen.getByText("PAY-2")).toBeTruthy();
    expect(screen.getByText("拆解项目任务")).toBeTruthy();

    // Dispatch ready button dispatches ready todo tasks.
    const dispatchReadyBtn = screen.getByRole("button", { name: /派发就绪 \(1\)/ });
    fireEvent.click(dispatchReadyBtn);
    await waitFor(() => expect(mocks.api.dispatchReadyProjectTasks).toHaveBeenCalledWith(mocks.session.config, "w1", "p-lead"));

    // Clicking execution topic icon opens TopicDrawer for PAY-1's task topic.
    const topicButtons = screen.getAllByTitle("执行话题");
    fireEvent.click(topicButtons[0]!);
    expect(mocks.openTopic).toHaveBeenCalledWith("task-topic-1");

    // Switch to List view and quick-add a task.
    fireEvent.click(screen.getByRole("radio", { name: "列表" }));
    const quickInput = screen.getByPlaceholderText("输入任务标题后回车…");
    fireEvent.change(quickInput, { target: { value: "Audit logs" } });
    fireEvent.keyDown(quickInput, { key: "Enter" });
    await waitFor(() =>
      expect(mocks.api.createProjectTask).toHaveBeenCalledWith(mocks.session.config, "w1", "p-lead", {
        title: "Audit logs",
        status: "todo",
      }),
    );

    // Switch to Overview tab and verify Brief, Team Roster, and Repositories.
    fireEvent.click(screen.getByRole("radio", { name: "概览" }));
    expect(screen.getByText(/Keep all migrations reversible/)).toBeTruthy();
    expect(screen.getByText("WorkerBot")).toBeTruthy();
    expect(screen.getByText("ReviewBot")).toBeTruthy();
    expect(screen.getByText("payments")).toBeTruthy();
  });

  it("keeps classic project layout clean with Assign Lead action when no Lead Agent is configured", () => {
    mocks.detailProject = CLASSIC_PROJECT;
    mocks.tasks = [];

    renderApp(<ProjectDetailPage projectId="p-classic" />, { locale: "zh-CN", withSession: false });

    expect(screen.getByText("Legacy Portal")).toBeTruthy();
    expect(screen.getByRole("button", { name: /指定 Lead/ })).toBeTruthy();
    expect(screen.queryByRole("radio", { name: "看板" })).toBeNull();
  });

  it("creates a Lead-configured project from ProjectEditorSheet", async () => {
    mocks.api.createProject.mockResolvedValue(LEAD_PROJECT);
    const onSaved = vi.fn();

    renderApp(
      <ProjectEditorSheet open project={null} onClose={vi.fn()} onSaved={onSaved} />,
      { locale: "zh-CN", withSession: false },
    );

    fireEvent.change(screen.getByPlaceholderText("例如：结算中心 2.0"), { target: { value: "Payment Platform" } });
    fireEvent.change(screen.getByPlaceholderText("PG"), { target: { value: "pay" } });
    setEditorText(screen.getByRole("textbox", { name: "项目上下文" }), "Use Go 1.26 and PostgreSQL.");

    // Select LeadBot in the Radix Lead Agent Select.
    const leadTrigger = screen.getByRole("combobox", { name: "Lead Agent" });
    fireEvent.click(leadTrigger);
    fireEvent.click(await screen.findByRole("option", { name: "LeadBot" }));

    // Add WorkerBot to team roster and toggle payments repository.
    fireEvent.click(screen.getByRole("button", { name: "WorkerBot" }));
    fireEvent.click(screen.getByRole("button", { name: "payments" }));

    fireEvent.click(screen.getByRole("button", { name: "保存" }));

    await waitFor(() => expect(mocks.api.createProject).toHaveBeenCalledTimes(1));
    expect(mocks.api.createProject).toHaveBeenCalledWith(
      mocks.session.config,
      "w1",
      expect.objectContaining({
        name: "Payment Platform",
        key: "PAY",
        lead_agent_id: "a-lead",
        dispatch_mode: "review_before_dispatch",
        brief: "Use Go 1.26 and PostgreSQL.",
        members: [{ agent_id: "a-worker", role: "worker" }],
        repositories: [{ name: "payments", url: "https://github.com/acme/payments", default_branch: "main" }],
      }),
    );
    expect(onSaved).toHaveBeenCalledTimes(1);
  });

  it("places Projects immediately below Topics in sidebar navigation", () => {
    const keys = DEFAULT_NAV.map((item) => item.key);
    expect(keys.indexOf("projects")).toBe(keys.indexOf("topics") + 1);
  });

  it("disables task dispatch in ProjectTaskSheet when unsaved edits exist", () => {
    renderApp(
      <ProjectTaskSheet
        open
        projectId="p-lead"
        projectName="Payment Platform"
        task={SAMPLE_TASKS[1]!}
        allTasks={SAMPLE_TASKS}
        agents={mocks.agents}
        members={mocks.members}
        canManage
        onClose={vi.fn()}
        onSaved={vi.fn()}
        onDeleted={vi.fn()}
        onOpenTopic={vi.fn()}
      />,
      { locale: "zh-CN", withSession: false },
    );

    const dispatchBtn = screen.getByRole("button", { name: "派发" }) as HTMLButtonElement;
    expect(dispatchBtn.disabled).toBe(false);

    fireEvent.change(screen.getByDisplayValue("Implement export endpoint"), { target: { value: "Implement CSV export" } });
    expect(dispatchBtn.disabled).toBe(true);
    expect(dispatchBtn.title).toBe("请先保存改动后再派发");
  });

  it("uses compact single-row header and resizes the docked Lead Room via splitter", () => {
    localStorage.removeItem("podgents.projectLeadDockWidth");
    renderApp(<ProjectDetailPage projectId="p-lead" />, { locale: "zh-CN", withSession: false });

    // No redundant back-link or heavy description banner in compact workbench mode.
    expect(screen.queryByRole("button", { name: "返回项目列表" })).toBeNull();
    expect(screen.queryByText("Checkout and ledger revamp")).toBeNull();

    const splitter = screen.getByRole("separator", { name: "拖动调整对话区宽度" });
    expect(splitter.getAttribute("aria-valuenow")).toBe("440");

    // ArrowLeft widens the right-docked Lead Room by 20px and persists to localStorage.
    fireEvent.keyDown(splitter, { key: "ArrowLeft" });
    expect(splitter.getAttribute("aria-valuenow")).toBe("460");
    expect(localStorage.getItem("podgents.projectLeadDockWidth")).toBe("460");

    // Double-click restores default width.
    fireEvent.doubleClick(splitter);
    expect(splitter.getAttribute("aria-valuenow")).toBe("440");
    expect(localStorage.getItem("podgents.projectLeadDockWidth")).toBe("440");
  });

  it("clamps oversized stored dock width to container limit before narrowing", () => {
    localStorage.setItem("podgents.projectLeadDockWidth", "760");
    renderApp(<ProjectDetailPage projectId="p-lead" />, { locale: "zh-CN", withSession: false });

    const splitter = screen.getByRole("separator", { name: "拖动调整对话区宽度" });
    const container = splitter.closest("[data-lead-split]") as HTMLElement;
    vi.spyOn(container, "getBoundingClientRect").mockReturnValue({
      width: 1000,
      height: 800,
      top: 0,
      left: 0,
      right: 1000,
      bottom: 800,
      x: 0,
      y: 0,
      toJSON: () => ({}),
    });

    // Displayed width in a 1000px container is 650px (65%). Pressing ArrowRight narrows immediately to 630px.
    fireEvent.keyDown(splitter, { key: "ArrowRight" });
    expect(splitter.getAttribute("aria-valuenow")).toBe("630");
    expect(localStorage.getItem("podgents.projectLeadDockWidth")).toBe("630");

    // In an 800px container, the left workspace retains at least 320px so Lead Room clamps to 480px.
    vi.spyOn(container, "getBoundingClientRect").mockReturnValue({
      width: 800,
      height: 800,
      top: 0,
      left: 0,
      right: 800,
      bottom: 800,
      x: 0,
      y: 0,
      toJSON: () => ({}),
    });
    fireEvent.keyDown(splitter, { key: "ArrowLeft" });
    expect(splitter.getAttribute("aria-valuenow")).toBe("480");
    expect(localStorage.getItem("podgents.projectLeadDockWidth")).toBe("480");
  });

  it("renders a container-linked responsive board grid synchronized with the split pane", () => {
    const view = renderApp(<ProjectDetailPage projectId="p-lead" />, { locale: "zh-CN", withSession: false });
    const pane = view.container.querySelector(".project-pane");
    const grid = view.container.querySelector('[data-slot="project-board-grid"]');
    expect(pane).not.toBeNull();
    expect(grid).not.toBeNull();
    expect(grid?.getAttribute("data-cols")).toBe("4");

    const sections = grid?.querySelectorAll("section") ?? [];
    expect(sections.length).toBe(4);
    for (const section of sections) {
      expect(section.className).not.toContain("flex-none");
      expect(section.className).not.toContain("w-[196px]");
    }
  });

  it("measures floating composer height once the lead topic finishes loading", () => {
    mocks.conversationTopic = null;
    const view = renderApp(<ProjectDetailPage projectId="p-lead" />, { locale: "zh-CN", withSession: false });

    expect(view.container.querySelector(".chat-stage")).toBeNull();

    const originalRect = HTMLElement.prototype.getBoundingClientRect;
    const rectSpy = vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(function (this: HTMLElement) {
      if (this.classList.contains("chat-composer")) {
        return { width: 440, height: 124, top: 676, left: 0, right: 440, bottom: 800, x: 0, y: 676, toJSON: () => ({}) } as DOMRect;
      }
      return originalRect.call(this);
    });

    try {
      mocks.conversationTopic = makeTopic({
        id: "lead-topic-1",
        title: "Payment Platform · Lead",
        participants: [
          { kind: "user", id: "u1", name: "林知远", role: "owner" },
          { kind: "agent", id: "a-lead", name: "LeadBot", role: "member" },
        ],
      });
      view.rerender(<ProjectDetailPage projectId="p-lead" />);

      const stage = view.container.querySelector(".chat-stage") as HTMLElement | null;
      expect(stage).not.toBeNull();
      expect(stage!.style.getPropertyValue("--composer-h")).toBe("124px");
    } finally {
      rectSpy.mockRestore();
    }
  });

  it("exposes archive in overflow menu and keeps all 4 view tabs accessible on narrow viewports", async () => {
    mocks.narrow = true;
    mocks.api.setProjectArchived.mockResolvedValue({ ...LEAD_PROJECT, archived_at: TEST_NOW });
    renderApp(<ProjectDetailPage projectId="p-lead" />, { locale: "zh-CN", withSession: false });

    // On narrow viewports, Lead 对话 tab is unobstructed and opens the Lead Room.
    const leadTab = screen.getByRole("radio", { name: "Lead 对话" });
    fireEvent.click(leadTab);
    expect(screen.getByText("拆解项目任务")).toBeTruthy();

    // Overflow menu exposes Archive for active projects.
    const moreBtn = screen.getByRole("button", { name: "更多" });
    moreBtn.focus();
    fireEvent.keyDown(moreBtn, { key: "Enter" });
    const archiveItem = await screen.findByRole("menuitem", { name: "归档" });
    fireEvent.click(archiveItem);
    await waitFor(() => expect(mocks.api.setProjectArchived).toHaveBeenCalledWith(mocks.session.config, "w1", "p-lead", true));
  });

  it("opens Lead Room run details in-place from header run history popover", async () => {
    mocks.conversationRuns = [
      sampleRun({
        id: "run-lead-1",
        topic_id: "lead-topic-1",
        agent_id: "a-lead",
        state: "running",
      }),
    ];
    renderApp(<ProjectDetailPage projectId="p-lead" />, { locale: "zh-CN", withSession: false });

    // Open Lead Room run history popover from header.
    fireEvent.click(screen.getByRole("button", { name: "运行详情" }));
    const runRow = await screen.findByRole("button", { name: /LeadBot 的运行/ });
    fireEvent.click(runRow);

    const dialog = await screen.findByTestId("run-detail-dialog");
    expect(dialog.getAttribute("data-topic")).toBe("lead-topic-1");
    expect(dialog.getAttribute("data-run")).toBe("run-lead-1");
    expect(mocks.navigate).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole("button", { name: "关闭运行详情" }));
    expect(screen.queryByTestId("run-detail-dialog")).toBeNull();
  });

  it("displays execution run history inside ProjectTaskSheet and opens selected run", async () => {
    mocks.listTopicRuns.mockResolvedValue([
      sampleRun({
        id: "run-task-1",
        topic_id: "task-topic-1",
        agent_id: "a-worker",
        state: "succeeded",
        result_preview: "Schema migration complete",
      }),
    ]);
    const onOpenRun = vi.fn();

    renderApp(
      <ProjectTaskSheet
        open
        projectId="p-lead"
        projectName="Payment Platform"
        task={SAMPLE_TASKS[0]!}
        allTasks={SAMPLE_TASKS}
        agents={mocks.agents}
        members={mocks.members}
        canManage
        onClose={vi.fn()}
        onSaved={vi.fn()}
        onDeleted={vi.fn()}
        onOpenTopic={vi.fn()}
        onOpenRun={onOpenRun}
      />,
      { locale: "zh-CN", withSession: false },
    );

    const row = await screen.findByRole("button", { name: /WorkerBot 的运行/ });
    fireEvent.click(row);
    expect(onOpenRun).toHaveBeenCalledWith("task-topic-1", "run-task-1");
  });

  it("refreshes ProjectTaskSheet runs on matching topic run events and manual refresh", async () => {
    mocks.listTopicRuns
      .mockResolvedValueOnce([])
      .mockResolvedValueOnce([
        sampleRun({
          id: "run-task-live",
          topic_id: "task-topic-1",
          agent_id: "a-worker",
          state: "running",
        }),
      ])
      .mockResolvedValueOnce([
        sampleRun({
          id: "run-task-live",
          topic_id: "task-topic-1",
          agent_id: "a-worker",
          state: "succeeded",
          result_preview: "Migration verified",
        }),
      ]);

    const onOpenRun = vi.fn();
    const view = renderApp(
      <ProjectTaskSheet
        open
        projectId="p-lead"
        projectName="Payment Platform"
        task={SAMPLE_TASKS[0]!}
        allTasks={SAMPLE_TASKS}
        agents={mocks.agents}
        members={mocks.members}
        stream={{ events: [], cursor: 0 }}
        canManage
        onClose={vi.fn()}
        onSaved={vi.fn()}
        onDeleted={vi.fn()}
        onOpenTopic={vi.fn()}
        onOpenRun={onOpenRun}
      />,
      { locale: "zh-CN", withSession: false },
    );

    expect(await screen.findByText("还没有执行记录")).toBeTruthy();

    // Machine claims and starts the task run; SSE delivers run.started followed immediately
    // by an unrelated event within the debounce window, which must not cancel the pending refresh.
    const startedEvent = {
      sequence: 10,
      type: "run.started",
      subject: { topic_id: "task-topic-1", run_id: "run-task-live" },
    } as unknown as EventEnvelope;
    const unrelatedEvent = {
      sequence: 11,
      type: "message.created",
      subject: { topic_id: "other-topic-9" },
    } as unknown as EventEnvelope;
    view.rerender(
      <ProjectTaskSheet
        open
        projectId="p-lead"
        projectName="Payment Platform"
        task={SAMPLE_TASKS[0]!}
        allTasks={SAMPLE_TASKS}
        agents={mocks.agents}
        members={mocks.members}
        stream={{ events: [startedEvent], cursor: 10 }}
        canManage
        onClose={vi.fn()}
        onSaved={vi.fn()}
        onDeleted={vi.fn()}
        onOpenTopic={vi.fn()}
        onOpenRun={onOpenRun}
      />,
    );
    view.rerender(
      <ProjectTaskSheet
        open
        projectId="p-lead"
        projectName="Payment Platform"
        task={SAMPLE_TASKS[0]!}
        allTasks={SAMPLE_TASKS}
        agents={mocks.agents}
        members={mocks.members}
        stream={{ events: [startedEvent, unrelatedEvent], cursor: 11 }}
        canManage
        onClose={vi.fn()}
        onSaved={vi.fn()}
        onDeleted={vi.fn()}
        onOpenTopic={vi.fn()}
        onOpenRun={onOpenRun}
      />,
    );

    expect(await screen.findByRole("button", { name: /WorkerBot 的运行/ })).toBeTruthy();

    // Manual refresh updates the list immediately to the finished run preview.
    fireEvent.click(screen.getByRole("button", { name: "刷新" }));
    expect(await screen.findByText("Migration verified")).toBeTruthy();
  });

  it("isolates browser sessions per project topic even when the Lead and Assignee share a Bot-enabled agent", () => {
    const botId = "849c4ce4-959c-4dd1-a814-2514e6e82485";
    const leadTopicId = "394662f9-ca22-4691-a1b1-084c61d5634e";
    const taskTopicId = "11223344-ca22-4691-a1b1-084c61d5634e";
    const homeTopicId = "99887766-ca22-4691-a1b1-084c61d5634e";

    const sharedBotSession = botBrowserSessionName(botId);
    const leadSession = topicBrowserSessionName(leadTopicId, botId);
    const taskSession = topicBrowserSessionName(taskTopicId, botId);

    const botAgent = makeAgent({
      id: botId,
      name: "BotLead",
      enabled: true,
      can_use: true,
      bot: { enabled: true, autonomy_paused: false, state: "working" },
    });
    const leadTopic = makeTopic({
      id: leadTopicId,
      kind: "project_lead",
      participants: [{ kind: "agent", id: botId, name: "BotLead", role: "member", is_bot: true }],
    });
    const taskTopic = makeTopic({
      id: taskTopicId,
      kind: "project_task",
      participants: [{ kind: "agent", id: botId, name: "BotLead", role: "member", is_bot: true }],
    });
    const homeTopic = makeTopic({
      id: homeTopicId,
      kind: "bot_home",
      participants: [{ kind: "agent", id: botId, name: "BotLead", role: "member", is_bot: true }],
    });

    expect(defaultTopicBrowserSessionName(leadTopic, botId, true)).toBe(leadSession);
    expect(defaultTopicBrowserSessionName(taskTopic, botId, true)).toBe(taskSession);
    expect(defaultTopicBrowserSessionName(homeTopic, botId, true)).toBe(sharedBotSession);
    expect(leadSession).not.toBe(taskSession);
    expect(leadSession).not.toBe(sharedBotSession);

    const allLocalSessions: DesktopLiveStageSessionSummary[] = [
      { id: `browser:${sharedBotSession}`, kind: "browser", title: "Home", sessionName: sharedBotSession, topicId: taskTopicId, agentId: botId, active: true, updatedAt: 3 },
      { id: `browser:${leadSession}`, kind: "browser", title: "Lead", sessionName: leadSession, agentId: botId, active: true, updatedAt: 2 },
      { id: `browser:${taskSession}`, kind: "browser", title: "Task", sessionName: taskSession, agentId: botId, active: true, updatedAt: 1 },
    ];
    const agentById = new Map([[botId, botAgent]]);

    expect(filterTopicLocalSessions(allLocalSessions, leadTopic, leadTopic.participants, agentById).map((s) => s.sessionName)).toEqual([leadSession]);
    expect(filterTopicLocalSessions(allLocalSessions, taskTopic, taskTopic.participants, agentById).map((s) => s.sessionName)).toEqual([taskSession]);
    expect(filterTopicLocalSessions(allLocalSessions, homeTopic, homeTopic.participants, agentById).map((s) => s.sessionName)).toEqual([sharedBotSession]);

    const directory = buildDirectory(leadTopic, mocks.members, [botAgent]);
    const stageAgent = { id: botId, name: "BotLead", active: true, virtualDesktopEnabled: false };
    expect(resolveStageSessionName({
      topic: leadTopic,
      effectiveStageAgent: stageAgent,
      resolvedStageSurface: "browser",
      takeoverTarget: null,
      primaryActiveTakeover: null,
      selectedAgentRecord: botAgent,
      directory,
    })).toBe(leadSession);
    expect(resolveStageSessionName({
      topic: taskTopic,
      effectiveStageAgent: stageAgent,
      resolvedStageSurface: "browser",
      takeoverTarget: null,
      primaryActiveTakeover: null,
      selectedAgentRecord: botAgent,
      directory,
    })).toBe(taskSession);
    expect(resolveStageSessionName({
      topic: homeTopic,
      effectiveStageAgent: stageAgent,
      resolvedStageSurface: "browser",
      takeoverTarget: null,
      primaryActiveTakeover: null,
      selectedAgentRecord: botAgent,
      directory,
    })).toBe(sharedBotSession);
  });
});
