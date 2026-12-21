import { useState } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { toast as sonnerToast } from "sonner";

import { AgentBasicFields } from "@/components/agents/AgentBasicFields";
import { AgentCreateSheet } from "@/components/agents/AgentCreateSheet";
import { AgentSaveBar } from "@/components/agents/AgentSaveBar";
import { AgentStage } from "@/components/agents/AgentStage";
import { AgentTaskFeed } from "@/components/agents/AgentTaskFeed";
import { countChanges, draftFrom, emptyDraft, toAgentWrite, variableIssues } from "@/components/agents/draft";
import { modelOptionOf, modelOptionsOf, modelSelectionPatch } from "@/components/agents/modelOptions";
import { PermissionMatrix } from "@/components/agents/PermissionMatrix";
import { SkillsPane } from "@/components/agents/SkillsPane";
import { ErrorNotice } from "@/components/ErrorNotice";
import { AgentOpsSection } from "@/components/ops/AgentOpsSection";
import { ProjectEditorSheet } from "@/components/projects/ProjectEditorSheet";
import { linkHost, linkPath, MAX_PROJECT_LINKS, normalizeProjectLinkRows } from "@/components/projects/projectLinks";
import { SkillsLibrary } from "@/components/settings/SkillsLibrary";
import { SkillDialog } from "@/components/skills/SkillDialog";
import type { AgentRunFeed } from "@/hooks/useAgentActivity";
import type { Agent, Machine, MachineTool, Project, RuntimeSkill, RuntimeSkillToggle, Skill, WorkGroup } from "@/lib/catalog";
import type { App } from "@/lib/delivery";
import { ApiFailure } from "@/lib/errors";
import { translate } from "@/lib/i18n";
import type { Member } from "@/lib/identity";
import type { OpsActionRecord, OpsAssignment } from "@/lib/ops";
import { PERMISSION_CATEGORIES, PERMISSION_ITEMS, PERMISSION_TOTAL, permissionsByCategory, selectionState, toggleCategory } from "@/lib/permissions";
import { projectColor } from "@/lib/projectColor";
import { parseRoute } from "@/lib/router";
import type { StatsOverview, StatsRunRow } from "@/lib/stats";
import type { Workflow } from "@/lib/workflows";
import { AgentsPage } from "@/pages/AgentsPage";
import { AutomationDetailPage } from "@/pages/AutomationDetailPage";
import { AutomationsPage } from "@/pages/AutomationsPage";
import { ProjectDetailPage } from "@/pages/ProjectDetailPage";
import { ProjectsPage } from "@/pages/ProjectsPage";
import { WorkGroupDetailPage } from "@/pages/WorkGroupDetailPage";
import { WorkGroupsPage } from "@/pages/WorkGroupsPage";
import { makeAgent, makeMachine, TEST_NOW } from "@/test/fixtures";
import { renderApp } from "@/test/harness";

const mocks = vi.hoisted(() => ({
  session: { config: { baseUrl: "", workspaceId: "w1", token: "t" }, user: { id: "u1", display_name: "林知远" }, role: "member", can: (_p?: string) => true },
  desktopBridge: null as { status: ReturnType<typeof vi.fn> } | null,
  agents: [] as Agent[],
  archivedAgents: [] as Agent[],
  machines: [] as Machine[],
  skills: [] as Skill[],
  runtimeSkills: [] as RuntimeSkill[],
  groups: [] as WorkGroup[],
  archivedGroups: [] as WorkGroup[],
  projects: [] as Project[],
  archivedProjects: [] as Project[],
  detailProject: null as Project | null,
  workspaceLinks: [] as Array<{ url: string }>,
  modelService: { base_url: "https://api.example.com/v1", api: "openai-completions", models: [{ id: "fast", name: "Fast" }], default_model: "fast", api_key_configured: true },
  members: [{ user_id: "u1", display_name: "林知远", email: "lin@example.com", role: "member" }] as unknown as Member[],
  environments: [{ id: "env-prod", name: "生产", kind: "prod" }, { id: "env-stage", name: "预发", kind: "staging" }],
  runsData: { rows: [] as unknown[] },
  apps: [] as App[],
  workflows: [] as Workflow[],
  archivedWorkflows: [] as Workflow[],
  opsAssignments: [] as OpsAssignment[],
  opsActions: [] as OpsActionRecord[],
  noop: vi.fn(),
  reloadSkills: vi.fn(),
  navigate: vi.fn(),
  catalogApi: {
    createAgent: vi.fn(), updateSkill: vi.fn(), importRuntimeSkills: vi.fn(), checkSkillUpdates: vi.fn(),
    applySkillUpdate: vi.fn(), linkSkillSource: vi.fn(), createProject: vi.fn(), updateProject: vi.fn(),
    getProject: vi.fn(), linkProjectApp: vi.fn(), unlinkProjectApp: vi.fn(), setProjectArchived: vi.fn(), setWorkGroupArchived: vi.fn(),
  },
  workflowApi: { setWorkflowArchived: vi.fn() },
}));

const ok = <T,>(data: T, reload = mocks.noop) => ({ data, loading: false, failure: null, reload });

vi.mock("@/lib/session", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/lib/session")>()),
  useSession: () => mocks.session,
  useOptionalSession: () => mocks.session,
}));
vi.mock("@/lib/desktop", async (importOriginal) => ({ ...(await importOriginal<typeof import("@/lib/desktop")>()), localRuntimeBridge: () => mocks.desktopBridge }));
vi.mock("@/lib/router", async (importOriginal) => ({ ...(await importOriginal<typeof import("@/lib/router")>()), navigate: mocks.navigate, replaceHash: vi.fn() }));
vi.mock("@/lib/catalog", async (importOriginal) => ({ ...(await importOriginal<typeof import("@/lib/catalog")>()), ...mocks.catalogApi }));
vi.mock("@/lib/ops", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/lib/ops")>()),
  listOpsAssignments: async () => mocks.opsAssignments,
  listOpsIncidents: async () => [],
  listOpsActions: async () => mocks.opsActions,
  subscribeOpsChanges: () => () => undefined,
}));
vi.mock("@/lib/workflows", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/lib/workflows")>()),
  listWorkflows: vi.fn(async (_c, _w, _g, _s, archived = false) => (archived ? mocks.archivedWorkflows : mocks.workflows)),
  getWorkflow: vi.fn(async () => mocks.workflows[0]),
  setWorkflowArchived: (...a: unknown[]) => mocks.workflowApi.setWorkflowArchived(...a),
}));
vi.mock("@/hooks/useCatalog", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/hooks/useCatalog")>()),
  useAgents: (_c: unknown, _e = true, archived = false) => ok(archived ? mocks.archivedAgents : mocks.agents),
  useAgentsPaged: (_c: unknown, archived = false) => ({
    items: archived ? mocks.archivedAgents : mocks.agents, loading: false, loadingMore: false, hasMore: false, failure: null, reload: mocks.noop, loadMore: mocks.noop,
    counts: { all: mocks.agents.length, mine: 1, public: 1, private: 1, archived: mocks.archivedAgents.length },
  }),
  useMachines: () => ok(mocks.machines),
  useSkills: () => ok(mocks.skills, mocks.reloadSkills),
  useRuntimeSkills: () => ok(mocks.runtimeSkills),
  useModelService: () => ok(mocks.modelService),
  useWorkGroups: (_c: unknown, archived = false) => ok(archived ? mocks.archivedGroups : mocks.groups),
  useProjects: (_c: unknown, archived = false) => ok(archived ? mocks.archivedProjects : mocks.projects),
  useWorkspaceLinks: () => ok(mocks.workspaceLinks),
}));
vi.mock("@/hooks/useAgentActivity", () => ({ useWorkspaceAgentRuns: () => ok(mocks.runsData) }));
vi.mock("@/hooks/useMembers", () => ({ useMembers: () => ({ members: mocks.members, loading: false, failure: null, reload: mocks.noop }) }));
vi.mock("@/hooks/useInfra", async (importOriginal) => ({ ...(await importOriginal<typeof import("@/hooks/useInfra")>()), useEnvironments: () => ok(mocks.environments) }));
vi.mock("@/hooks/useDelivery", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/hooks/useDelivery")>();
  const envIndex = { byApp: new Map([["app-1", new Map([["env-prod", { states: ["running"] }], ["env-stage", { states: ["failed"] }]])]]) };
  return { ...actual, useApps: () => ok(mocks.apps), useAppEnvironmentIndex: () => ok(envIndex) };
});
vi.mock("@/hooks/useProjectDetails", () => ({ useProjectDetails: () => ({ project: mocks.detailProject, allProjects: mocks.projects, loading: false, failure: null, reload: mocks.noop }) }));

const renderZh = (ui: React.ReactElement) => renderApp(ui, { locale: "zh-CN", withSession: false });

const CODEX_TOOL: MachineTool = {
  tool: "codex", installed: true, version: "0.164.0", version_supported: true,
  capabilities: [{ name: "model_select", status: "supported", note: "-m/--model" }],
  models: [{ id: "gpt-5.6-sol", label: "GPT-5.6 Sol", thinking_levels: ["low", "medium", "xhigh"], default_thinking_level: "xhigh", fast_tier: "priority" }, { id: "plain-model" }],
};
const PI_TOOL: MachineTool = {
  tool: "pi", installed: true, version: "1.4.0", version_supported: true,
  capabilities: [{ name: "model_select", status: "supported", note: "--model" }],
  models: [{ id: "glm-5.2", label: "GLM 5.2", thinking_levels: ["low", "high"] }, { id: "kimi-k3", label: "Kimi K3" }, { id: "gpt-6-sol", label: "GPT-6 Sol" }],
};
const BUILTIN_BROWSER: Skill = {
  id: "s-browser", name: "agent-browser", description: "Browser CLI", content: "# browser",
  version: 1, source: "builtin", is_builtin: true, builtin_key: "agent-browser", upstream_version: "0.43.0",
  auto_update: false, created_at: TEST_NOW, updated_at: TEST_NOW,
};
const BUILTIN_DESKTOP: Skill = { ...BUILTIN_BROWSER, id: "s-desktop", name: "agent-desktop", builtin_key: "agent-desktop", upstream_version: "1.3.1" };
const REPO_SKILL: Skill = {
  id: "s1", name: "release", description: "发布流程", content: "步骤", version: 3, source: "repo",
  origin: { kind: "repo", url: "https://github.com/acme/skills/tree/main/release" }, upstream_version: "3.2.0",
  auto_update: false, update_available: true, created_at: TEST_NOW, updated_at: TEST_NOW,
};
const MANUAL_SKILL: Skill = { ...REPO_SKILL, id: "s2", name: "local", source: "manual", origin: undefined, version: 1, update_available: false };

const GROUP_FIXTURE: WorkGroup = {
  id: "group-1", name: "结算中心值班群", description: "收银链路的分诊与复核。", group_prompt: "先定位接口，再复核数据。",
  members: [{ id: "a1", name: "阿岩", enabled: true, available: true }, { id: "a2", name: "Atlas", enabled: true, available: true }, { id: "a3", name: "白露", enabled: true, available: false }],
  first_handler_agent_id: "a1",
  routing_rules: [
    { id: "r-review", when: { kind: "outcome", value: "需复核" }, then: { action: "handoff", agent_ids: ["a2"] } },
    { id: "r-otherwise", when: { kind: "always" }, then: { action: "choose", agent_ids: [] } },
  ],
  avatar: "", created_by: "u1", created_at: TEST_NOW, updated_at: TEST_NOW, version: 3,
};

const PROJECT_FIXTURE: Project = {
  id: "p1", name: "结算中心 2.0", description: "统一收银、退款与对账。", links: ["https://github.com/podgents-lab/settlement"],
  apps: ["app-1", "app-2", "secret-unauth-uuid-9999"], avatar: "", created_by: "u1", created_at: TEST_NOW, updated_at: TEST_NOW, version: 1,
  topics: [
    { id: "t1", title: "沙箱对账差异定位", visibility: "public", status: "in_progress", created_at: TEST_NOW },
    { id: "t4", title: "支付网关压测结论", visibility: "public", status: "done", created_at: TEST_NOW },
  ],
};

beforeEach(() => {
  mocks.session.user = { id: "u1", display_name: "林知远" };
  mocks.session.role = "member";
  mocks.session.can = () => true;
  mocks.desktopBridge = null;
  mocks.agents = [
    makeAgent({ id: "a1", name: "阿岩", machine_id: "m1", tool: "claude-code", can_use: true, created_by: "u1" }),
    makeAgent({ id: "a2", name: "Atlas", machine_id: "m2", tool: "pi", visibility: "private", public: false, can_use: false, created_by: "u2" }),
  ];
  mocks.archivedAgents = [makeAgent({ id: "a-arch", name: "旧版脚本", archived_at: TEST_NOW, created_by: "u1" })];
  mocks.machines = [
    makeMachine({ id: "m1", name: "hz-prod-01", daemon_state: "online", tools: [PI_TOOL] }),
    makeMachine({ id: "m2", name: "hz-build-02", daemon_state: "offline", tools: [] }),
  ];
  mocks.skills = [BUILTIN_BROWSER, REPO_SKILL, MANUAL_SKILL];
  mocks.runtimeSkills = [
    { tool: "pi", name: "review", path: "/home/u/.pi/agent/skills/review", hash: "h1" },
    { tool: "pi", name: "deploy", path: "/home/u/.pi/agent/skills/deploy", hash: "h2" },
    { tool: "codex", name: "review", path: "/home/u/.pi/agent/skills/review", hash: "h1" },
  ];
  mocks.groups = [GROUP_FIXTURE];
  mocks.archivedGroups = [{ ...GROUP_FIXTURE, id: "g-arch", name: "旧值班群", archived_at: TEST_NOW }];
  mocks.projects = [PROJECT_FIXTURE];
  mocks.archivedProjects = [{ ...PROJECT_FIXTURE, id: "p-arch", name: "旧结算中心", archived_at: TEST_NOW }];
  mocks.detailProject = PROJECT_FIXTURE;
  mocks.workspaceLinks = [{ url: "https://github.com/podgents/podgents" }, { url: "https://gitlab.example.com/ops/deploy" }];
  mocks.apps = [
    { id: "app-1", name: "结算服务", description: "", owner_id: "u1", source: "git", service_port: 8080, project_ids: ["p1"], avatar: "", created_by: "u1", created_at: TEST_NOW, updated_at: TEST_NOW, version: 1 } as App,
    { id: "app-2", name: "对账台", description: "", owner_id: "u1", source: "git", service_port: 8080, project_ids: ["p1"], avatar: "", created_by: "u1", created_at: TEST_NOW, updated_at: TEST_NOW, version: 1 } as App,
    { id: "app-3", name: "通知网关", description: "", owner_id: "u1", source: "git", service_port: 8080, project_ids: [], avatar: "", created_by: "u1", created_at: TEST_NOW, updated_at: TEST_NOW, version: 1 } as App,
  ];
  mocks.workflows = [{
    id: "wf1", workspace_id: "w1", name: "每日对账巡检", description: "", icon: "chart", color: "jade", enabled: true,
    trigger: { kind: "schedule", mode: "cron", cron: "0 9 * * *", timezone: "Asia/Shanghai" },
    steps: [{ id: "s1", kind: "agent", instruction: "拉取流水" }], run_count: 2, created_by: "u1", created_at: TEST_NOW, updated_at: TEST_NOW, version: 1,
  }];
  mocks.archivedWorkflows = [{ ...mocks.workflows[0]!, id: "wf2", name: "旧版巡检", enabled: false, archived_at: TEST_NOW }];
  mocks.opsAssignments = [];
  mocks.opsActions = [];
});

afterEach(() => {
  sonnerToast.dismiss();
  cleanup();
  vi.clearAllMocks();
});

describe("Agents list, archive, studio, and creation sheet", () => {
  it("renders agent cards, toggles row view, searches by machine, and switches archive view", async () => {
    renderZh(<AgentsPage />);
    await waitFor(() => expect(screen.getByRole("heading", { level: 3, name: "阿岩" })).toBeTruthy());
    expect(screen.getByRole("button", { name: "与「阿岩」新建话题" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "与「Atlas」新建话题" })).toBeNull();
    expect(screen.getAllByRole("button", { name: "复制" })).toHaveLength(2);
    expect(document.querySelector('img[src="/runtimes/claude-code.png"]')).toBeTruthy();
    expect(document.querySelector('img[src="/runtimes/pi.svg"]')).toBeTruthy();
    expect(screen.queryByText(/more=/)).toBeNull();

    fireEvent.change(screen.getByPlaceholderText("搜索智能体"), { target: { value: "hz-build-02" } });
    expect(screen.getByRole("heading", { level: 3, name: "Atlas" })).toBeTruthy();
    expect(screen.queryByRole("heading", { level: 3, name: "阿岩" })).toBeNull();
    fireEvent.change(screen.getByPlaceholderText("搜索智能体"), { target: { value: "" } });

    fireEvent.click(screen.getByText("列表").closest("button")!);
    expect(document.querySelectorAll("[data-module-row]")).toHaveLength(2);

    fireEvent.click(screen.getByRole("button", { name: /已归档/ }));
    await waitFor(() => expect(screen.getByText("旧版脚本")).toBeTruthy());
    expect(screen.getByRole("button", { name: "恢复" })).toBeTruthy();
  });

  it("creates an agent via sheet, handles name conflict inline, and auto-enables desktop built-in skills", async () => {
    mocks.catalogApi.createAgent
      .mockRejectedValueOnce(new ApiFailure({ code: "conflict", message_key: "error.conflict", retryable: false, schema_version: "v1", details: { reason: "agent_name_exists" } }))
      .mockResolvedValueOnce(makeAgent({ id: "agent-9", name: "结算助手" }));

    const onClose = vi.fn();
    const { unmount } = renderZh(<AgentCreateSheet open onClose={onClose} />);
    const sheet = await screen.findByRole("dialog");
    expect(sheet.querySelector(".sheet-form")).toBeTruthy();
    expect(within(sheet).getByRole("button", { name: "创建" })).toBeDisabled();

    fireEvent.change(within(sheet).getByLabelText(/名称/), { target: { value: "Codex" } });
    await waitFor(() => expect(within(sheet).getByRole("button", { name: "创建" })).not.toBeDisabled());
    fireEvent.click(within(sheet).getByRole("button", { name: "创建" }));
    expect(await within(sheet).findByText("已有同名智能体，换个名称再保存")).toBeTruthy();
    expect(onClose).not.toHaveBeenCalled();

    fireEvent.change(within(sheet).getByLabelText(/名称/), { target: { value: "结算助手" } });
    expect(within(sheet).queryByText("这个名称已被占用")).toBeNull();
    fireEvent.click(within(sheet).getByRole("button", { name: "创建" }));
    await waitFor(() => expect(mocks.navigate).toHaveBeenCalledWith("agents/agent-9"));
    unmount();

    mocks.desktopBridge = { status: vi.fn().mockResolvedValue({ state: "enrolled", machineIds: { w1: "desk-1" } }) };
    mocks.skills = [BUILTIN_BROWSER, BUILTIN_DESKTOP];
    mocks.machines = [makeMachine({ id: "desk-1", kind: "desktop", owner_user_id: "u1", name: "MacBook" })];
    mocks.catalogApi.createAgent.mockResolvedValueOnce(makeAgent({ id: "a-desk", name: "DesktopPi" }));
    renderZh(<AgentCreateSheet open onClose={vi.fn()} />);
    const deskSheet = await screen.findByRole("dialog");
    const desktopSwitch = await within(deskSheet).findByRole("switch", { name: "agent-desktop" });
    expect(desktopSwitch).toHaveAttribute("data-state", "checked");
    fireEvent.click(desktopSwitch);
    fireEvent.change(within(deskSheet).getByLabelText(/名称/), { target: { value: "DesktopPi" } });
    fireEvent.keyDown(within(deskSheet).getByRole("combobox", { name: /模型/ }), { key: "ArrowDown" });
    fireEvent.click(await screen.findByRole("option", { name: "Fast" }));
    fireEvent.click(within(deskSheet).getByRole("button", { name: "创建" }));
    await waitFor(() => expect(mocks.catalogApi.createAgent.mock.calls.at(-1)?.[2]).toMatchObject({ name: "DesktopPi", runtime_kind: "local", tool: "pi", skills: ["s-browser"] }));
  });

  it("renders AgentStage states, runtime labels, AgentTaskFeed stop-all, and AgentOpsSection cards", async () => {
    const overview = { runs: { total: 47, succeeded: 41, failed: 4, unknown: 1, in_flight: 1, waiting: 0, terminal: 46, success_rate: 89.1, wait_ms: { ms: 1200, sample: 46 }, run_ms: { ms: 72000, sample: 46 }, no_reply: 0, tokens: { total: 1376000, attempts: 48, usage_samples: 46, completeness: "complete" }, completeness: "complete" } } as unknown as StatsOverview;
    const run: StatsRunRow = { id: "r1", topic_id: "t1", topic_title: "重构智能体页", agent_id: "a1", agent_name: "结算后端", tool: "claude-code", state: "running", attempt_count: 1, created_at: TEST_NOW, updated_at: TEST_NOW, wait_ms: 800, duration_ms: null };
    const done: StatsRunRow = { ...run, id: "r2", topic_title: "结算对账任务失败", state: "succeeded", duration_ms: 320_000 };
    const onStopAll = vi.fn();

    const { unmount } = renderZh(
      <>
        <AgentStage agent={makeAgent({ runtime_kind: "local", machine_id: "", tool: "pi" })} active={{ id: "r1", topicTitle: "重构智能体页", state: "running", since: TEST_NOW }} overview={overview} buckets={[]} canManage onConfigure={vi.fn()} onToggleEnabled={vi.fn()} onToggleArchived={vi.fn()} onDuplicate={vi.fn()} />
        <AgentTaskFeed feed={{ items: [done, run], active: [run], loading: false, loadingMore: false, failure: null, hasMore: false, loadMore: vi.fn(), reload: vi.fn() } as AgentRunFeed} onOpenRun={vi.fn()} onStopAll={onStopAll} />
      </>,
    );
    expect(screen.getByText("本地运行时")).toBeTruthy();
    expect(screen.queryByText("未绑定机器")).toBeNull();
    expect([screen.getByText("47"), screen.getByText("89%"), screen.getByText("1 个在跑")]).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "停止全部" }));
    expect(onStopAll).toHaveBeenCalledTimes(1);
    unmount();

    mocks.opsActions = [{ id: "ac1", workspace_id: "w1", agent_id: "a1", agent_name: "值守", permission_point: "app.instance.restart", action_label: "Restart", object_kind: "app", object_id: "app-1", object_name: "checkout-api", auth_mode: "pregranted", outcome: "succeeded", created_at: TEST_NOW } as OpsActionRecord];
    renderZh(<AgentOpsSection agentId="a1" />);
    await waitFor(() => expect(screen.getByRole("heading", { name: "近期运维记录" })).toBeTruthy());
    expect(screen.queryByRole("heading", { name: "负责的运维对象" })).toBeNull();
    expect(screen.getByText(/checkout-api/)).toBeTruthy();
  });
});

describe("Permissions, model picker, skills library, and runtime skill toggles", () => {
  it("validates permission matrix tri-state, draft secret serialization, model options, and conflict copy", () => {
    expect(PERMISSION_CATEGORIES).toHaveLength(5);
    expect(PERMISSION_ITEMS.length).toBeGreaterThanOrEqual(30);
    const collabPoints = permissionsByCategory("collab").map((i) => i.point);
    const full = toggleCategory(new Set(), collabPoints, true);
    expect(selectionState(full, collabPoints)).toBe(true);
    full.delete(collabPoints[0]!);
    expect(selectionState(full, collabPoints)).toBe("mixed");

    const draft = draftFrom(makeAgent({ variables: [{ key: "DB_DSN", secret: true, configured: true, version: 1 }] }));
    expect("permission_points" in toAgentWrite(draft)).toBe(false);
    expect(toAgentWrite(draft).variables).toEqual([{ key: "DB_DSN", secret: true, operation: "keep" }]);
    expect(countChanges(draft, { ...draft, name: "Next" })).toBe(1);
    expect(variableIssues([
      { key: "OK", secret: false, configured: false, mode: "set", value: "v" },
      { key: "bad-key", secret: false, configured: false, mode: "set", value: "v" },
      { key: "OK", secret: false, configured: false, mode: "set", value: "v" },
      { key: "EMPTY", secret: false, configured: false, mode: "set", value: "" },
    ]).map((i) => i.reason)).toEqual(["invalid_key", "duplicate_key", "value_required"]);
    expect(projectColor("p1")).toMatch(/^#[0-9A-F]{6}$/i);
    expect(modelSelectionPatch(modelOptionOf(modelOptionsOf(CODEX_TOOL), "gpt-5.6-sol"))).toEqual({ model: "gpt-5.6-sol", thinking_level: "xhigh", fast_mode: false });

    function Harness() {
      const [selected, setSelected] = useState(["collab.topic.message", "app.read"]);
      return <PermissionMatrix selected={selected} onChange={setSelected} defaultOpen={["collab"]} />;
    }
    const onProbe = vi.fn();
    renderZh(
      <>
        <Harness />
        <AgentSaveBar changes={2} saving={false} failure={null} blockedReason="invalid" onSave={vi.fn()} onDiscard={vi.fn()} />
        <AgentBasicFields draft={{ ...emptyDraft(), machine_id: "m1", name: "Forge", tool: "pi" }} machines={[makeMachine({ id: "m1", tools: [PI_TOOL] })]} errors={{}} onChange={vi.fn()} onProbeTools={onProbe} />
      </>,
    );
    const catToggle = screen.getByRole("checkbox", { name: `${translate("zh-CN", PERMISSION_CATEGORIES[0]!.labelKey)}：整类勾选` });
    expect(catToggle).toHaveAttribute("aria-checked", "mixed");
    fireEvent.click(catToggle);
    expect(catToggle).toHaveAttribute("aria-checked", "true");
    fireEvent.click(screen.getByRole("button", { name: /批量清除/ }));
    expect(screen.getByText(new RegExp(`已选 0 / ${PERMISSION_TOTAL} 项`))).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /保存/ })).toBeDisabled();

    fireEvent.click(screen.getByRole("combobox", { name: "模型" }));
    fireEvent.change(screen.getByPlaceholderText("搜索模型"), { target: { value: "glm" } });
    expect(screen.getByText("GLM 5.2")).toBeTruthy();
    expect(screen.queryByText("GPT-6 Sol")).toBeNull();
    fireEvent.click(screen.getByLabelText("重新探测模型"));
    expect(onProbe).toHaveBeenCalledTimes(1);
  });

  it.each([
    ["app_name_exists", "已有同名应用，换个名称再保存。"],
    ["project_name_exists", "已有同名项目，换个名称再保存。"],
    ["work_group_name_exists", "已有同名工作群，换个名称再保存。"],
    ["workflow_name_exists", "已有同名自动化，换个名称再保存。"],
    ["skill_name_exists", "已有同名 Skill，换个名称再保存。"],
    ["connection_name_exists", "已有同名 MCP 连接，换个名称再保存。"],
  ])("maps conflict reason %s to localized copy", (reason, copy) => {
    renderZh(<ErrorNotice failure={new ApiFailure({ code: "conflict", message_key: "error.conflict", retryable: false, schema_version: "v1", details: { reason } })} />);
    expect(screen.getByText(copy)).toBeInTheDocument();
  });

  it("manages built-in skills, auto-update, deduplicated runtime import, and package toggles", async () => {
    mocks.machines = [mocks.machines[0]!];
    mocks.catalogApi.updateSkill.mockResolvedValue({ ...REPO_SKILL, auto_update: true });
    mocks.catalogApi.importRuntimeSkills.mockResolvedValue({ items: [] });
    mocks.catalogApi.checkSkillUpdates.mockResolvedValue(mocks.skills);
    mocks.catalogApi.applySkillUpdate.mockResolvedValue({ ...REPO_SKILL, version: 4, update_available: false });

    const { unmount } = renderZh(<SkillsLibrary />);
    const builtinRow = screen.getByText("agent-browser").closest("li")!;
    expect(within(builtinRow).getByText("系统内置")).toBeTruthy();
    expect(within(builtinRow).queryByRole("button", { name: "删除" })).toBeNull();
    expect(within(builtinRow).getByText("0.43.0")).toBeTruthy();

    fireEvent.click(screen.getByRole("switch", { name: "自动更新" }));
    expect(mocks.catalogApi.updateSkill.mock.calls[0]?.slice(1)).toEqual(["w1", "s1", { auto_update: true }, 3]);
    fireEvent.click(screen.getByRole("button", { name: "检查更新" }));
    await waitFor(() => expect(mocks.catalogApi.checkSkillUpdates).toHaveBeenCalledTimes(1));
    fireEvent.click(screen.getByRole("button", { name: "更新" }));
    await waitFor(() => expect(mocks.catalogApi.applySkillUpdate).toHaveBeenCalledWith(mocks.session.config, "w1", "s1", 3));

    fireEvent.click(screen.getByRole("button", { name: /从运行时导入/ }));
    fireEvent.click(await screen.findByRole("button", { name: "全选" }));
    fireEvent.click(screen.getByRole("button", { name: /导入选中（2）/ }));
    await waitFor(() => expect(mocks.catalogApi.importRuntimeSkills).toHaveBeenCalledTimes(1));
    unmount();

    const { unmount: unmountDlg } = renderZh(<SkillDialog config={mocks.session.config} skill={BUILTIN_DESKTOP} onClose={vi.fn()} onSaved={vi.fn()} onDelete={vi.fn()} />);
    expect(screen.getByLabelText("名称")).toBeDisabled();
    expect(screen.queryByRole("button", { name: "删除" })).toBeNull();
    unmountDlg();

    function RuntimeHarness() {
      const [selected, setSelected] = useState<RuntimeSkillToggle[]>([]);
      return (
        <SkillsPane
          config={mocks.session.config} catalog={[REPO_SKILL]} loading={false} failure={null} onReload={vi.fn()}
          selected={["s1"]} onChange={vi.fn()} followLatest={[]} onFollowLatestChange={vi.fn()} canManage
          boundRefs={[{ id: "s1", name: "release", version: 2, latest_version: 3, follow_latest: false, available: true }]}
          tool="pi"
          runtimeSkills={[
            { tool: "pi", name: "documents", path: "/home/u/.agents/skills/feishu-cli/documents", hash: "h1" },
            { tool: "pi", name: "messages", path: "/home/u/.agents/skills/feishu-cli/messages", hash: "h2" },
            { tool: "pi", name: "review", path: "/home/u/.pi/agent/skills/review", hash: "h3" },
          ]}
          runtimeLoading={false} runtimeFailure={null} onRuntimeReload={vi.fn()} runtimeSelected={selected} onRuntimeChange={setSelected}
        />
      );
    }
    renderZh(<RuntimeHarness />);
    expect(screen.getByText("3.2.0")).toBeTruthy();
    expect(screen.getByText("有更新")).toBeTruthy();
    fireEvent.click(screen.getByRole("checkbox", { name: "feishu-cli 组：批量开关" }));
    expect(screen.getByRole("switch", { name: "documents" }).getAttribute("data-state")).toBe("unchecked");
    expect(screen.getByRole("switch", { name: "review" }).getAttribute("data-state")).toBe("checked");
    expect(screen.getByText("0/2")).toBeTruthy();
  });
});

describe("Work groups, projects, public links, and archive modules", () => {
  it("renders work group list/detail, validates roster rule removal, and supports archive restore", async () => {
    expect(parseRoute("http://localhost/#/groups/group-1")).toEqual({ name: "group", id: "group-1" });
    mocks.catalogApi.setWorkGroupArchived.mockResolvedValue({ ...mocks.archivedGroups[0]!, archived_at: undefined });

    const { unmount } = renderZh(<WorkGroupsPage />);
    expect(screen.getByRole("link", { name: /结算中心值班群/ })).toHaveAttribute("href", "#/groups/group-1");
    expect(screen.getByText("1 位成员当前不可用")).toBeTruthy();
    expect(screen.queryByRole("button", { name: /发起话题/ })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: /已归档/ }));
    await waitFor(() => expect(screen.getByText("旧值班群")).toBeTruthy());
    fireEvent.click(screen.getByRole("button", { name: "恢复" }));
    await waitFor(() => expect(mocks.catalogApi.setWorkGroupArchived).toHaveBeenCalledWith(expect.anything(), "w1", "g-arch", false));
    unmount();

    renderZh(<WorkGroupDetailPage groupId="group-1" />);
    expect(document.querySelectorAll("[data-detail-column]")).toHaveLength(2);
    expect(document.querySelector("[data-page-scroll]")).toHaveClass("desk:overflow-hidden");
    fireEvent.click(screen.getByRole("button", { name: /编辑/ }));
    const sheet = screen.getByRole("dialog");
    fireEvent.click(within(within(sheet).getByRole("group", { name: "名册" })).getByRole("button", { name: /Atlas/ }));
    expect(within(sheet).getByText("选择一位成员")).toBeTruthy();
    expect(within(sheet).getByRole("button", { name: "保存" })).toBeDisabled();
  });

  it("validates project links, workspace suggestions, atomic app updates, and archive flows", async () => {
    expect(normalizeProjectLinkRows([" https://github.com/org/repo ", "", "https://github.com/org/repo"])).toEqual({ ok: true, links: ["https://github.com/org/repo"] });
    expect(normalizeProjectLinkRows(["git@github.com:org/repo.git"])).toEqual({ ok: false, reason: "invalid", index: 0 });
    expect(normalizeProjectLinkRows(Array.from({ length: MAX_PROJECT_LINKS + 1 }, (_, i) => `https://ex.com/${i}`))).toEqual({ ok: false, reason: "too_many", index: MAX_PROJECT_LINKS });
    expect([linkHost("https://github.com/org/repo"), linkPath("https://github.com/org/repo/")]).toEqual(["github.com", "/org/repo"]);

    mocks.catalogApi.createProject.mockResolvedValue(PROJECT_FIXTURE);
    mocks.catalogApi.updateProject.mockResolvedValue({ ...PROJECT_FIXTURE, version: 2 });
    mocks.catalogApi.setProjectArchived.mockResolvedValue({ ...mocks.archivedProjects[0]!, archived_at: undefined });
    mocks.workflowApi.setWorkflowArchived.mockResolvedValue({ ...mocks.archivedWorkflows[0]!, archived_at: undefined });

    const { unmount: u1 } = renderZh(<ProjectEditorSheet open project={null} onClose={vi.fn()} onSaved={vi.fn()} />);
    expect(screen.queryByText(/可添加多个/)).not.toBeInTheDocument();
    fireEvent.change(screen.getByLabelText("名称"), { target: { value: "结算中心" } });
    fireEvent.click(screen.getByRole("button", { name: /添加链接/ }));
    fireEvent.click(screen.getByLabelText("公共链接 1"));
    fireEvent.click(await screen.findByRole("option", { name: /podgents\/podgents/ }));
    fireEvent.click(screen.getByRole("button", { name: "保存" }));
    await waitFor(() => expect(mocks.catalogApi.createProject.mock.calls[0]?.[2]).toMatchObject({ links: ["https://github.com/podgents/podgents"] }));
    u1();

    const { unmount: u2 } = renderZh(<ProjectDetailPage projectId="p1" />);
    expect(screen.getByRole("link", { name: "生产" })).toHaveAttribute("href", "#/apps/app-1/env-prod/deploy");
    expect(screen.queryByText(/secret-u/)).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "编辑" }));
    const sheet = await screen.findByRole("dialog");
    const appsGroup = within(sheet).getByRole("group", { name: "应用" });
    fireEvent.click(within(appsGroup).getByRole("button", { name: "对账台" }));
    fireEvent.click(within(appsGroup).getByRole("button", { name: "通知网关" }));
    fireEvent.click(within(sheet).getByRole("button", { name: "保存" }));
    await waitFor(() => expect(mocks.catalogApi.updateProject.mock.calls[0]?.[3]).toMatchObject({ apps: ["app-1", "secret-unauth-uuid-9999", "app-3"] }));
    expect(mocks.catalogApi.linkProjectApp).not.toHaveBeenCalled();
    u2();

    const { unmount: u3 } = renderZh(<ProjectsPage />);
    expect(mocks.catalogApi.getProject).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("button", { name: /已归档/ }));
    await waitFor(() => expect(screen.getByText("旧结算中心")).toBeTruthy());
    fireEvent.click(screen.getByRole("button", { name: "恢复" }));
    await waitFor(() => expect(mocks.catalogApi.setProjectArchived).toHaveBeenCalledWith(expect.anything(), "w1", "p-arch", false));
    u3();

    const { unmount: u4 } = renderZh(<AutomationsPage id={null} />);
    await waitFor(() => expect(screen.getByText("每日对账巡检")).toBeTruthy());
    fireEvent.click(screen.getByRole("button", { name: /已归档/ }));
    await waitFor(() => expect(screen.getByText("旧版巡检")).toBeTruthy());
    fireEvent.click(screen.getByRole("button", { name: "恢复" }));
    await waitFor(() => expect(mocks.workflowApi.setWorkflowArchived).toHaveBeenCalledWith(expect.anything(), "w1", "wf2", false));
    u4();

    renderZh(<AutomationDetailPage workflowId="wf1" />);
    await waitFor(() => expect(screen.getByRole("heading", { name: "每日对账巡检" })).toBeTruthy());
    fireEvent.click(screen.getByRole("button", { name: "归档" }));
    await waitFor(() => expect(mocks.workflowApi.setWorkflowArchived).toHaveBeenCalledWith(expect.anything(), "w1", "wf1", true));
  });
});
