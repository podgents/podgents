import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";

import { ToastProvider } from "@/components/ui/toast";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";
import type { Agent, WorkGroup } from "@/lib/catalog";
import { createWorkflow, updateWorkflow, type Workflow } from "@/lib/workflows";

const WORKFLOWS: Workflow[] = [
  {
    id: "wf1",
    workspace_id: "w1",
    work_group_id: "g1",
    work_group_name: "结算中心值班群",
    name: "每日对账巡检",
    description: "每天早上核对昨天的结算差异。",
    icon: "chart",
    color: "jade",
    enabled: true,
    trigger: { kind: "schedule", mode: "cron", cron: "0 9 * * 1-5", timezone: "Asia/Shanghai" },
    steps: [
      { id: "s1", kind: "agent", instruction: "拉取昨天的结算流水。" },
      {
        id: "s2",
        kind: "condition",
        condition: "如果差异金额大于 0",
        true_steps: [{ id: "s3", kind: "agent", instruction: "定位差异来源。" }],
        false_steps: [],
      },
    ],
    next_run_at: "2026-11-14T01:00:00Z",
    last_run_at: "2026-11-12T01:00:00Z",
    last_run_status: "succeeded",
    run_count: 42,
    created_by: "u1",
    created_at: "2026-10-01T00:00:00Z",
    updated_at: "2026-11-12T01:02:00Z",
    version: 3,
  },
  {
    id: "wf2",
    workspace_id: "w1",
    name: "周报汇总",
    description: "",
    icon: "mail",
    color: "plum",
    enabled: false,
    trigger: { kind: "schedule", mode: "cron", cron: "0 18 * * 5", timezone: "Asia/Shanghai" },
    steps: [{ id: "s1", kind: "agent", agent_id: "a1", instruction: "整理本周周报。" }],
    run_count: 3,
    created_by: "u1",
    created_at: "2026-10-20T00:00:00Z",
    updated_at: "2026-11-08T03:00:00Z",
    version: 1,
  },
];

const GROUP = {
  id: "g1",
  name: "结算中心值班群",
  members: [{ id: "a1", name: "阿岩", enabled: true, available: true }],
} as unknown as WorkGroup;

const AGENTS = [
  { id: "a1", name: "阿岩", description: "服务端接口", tool: "pi", enabled: true, can_use: true, public: true, created_by: "u1" },
] as unknown as Agent[];

const state = { userId: "u1" };

vi.mock("@/hooks/useCatalog", () => ({
  useAgents: () => ({ data: AGENTS, loading: false, failure: null, reload: () => undefined }),
  useWorkGroups: () => ({ data: [GROUP], loading: false, failure: null, reload: () => undefined }),
}));

vi.mock("@/lib/session", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/session")>();
  return {
    ...actual,
    useSession: () => ({
      config: { baseUrl: "", workspaceId: "w1", token: "t" },
      user: { id: state.userId, display_name: "林知远" },
      can: () => false,
    }),
  };
});

vi.mock("@/lib/workflows", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/workflows")>();
  return {
    ...actual,
    listWorkflows: vi.fn(async () => WORKFLOWS),
    getWorkflow: vi.fn(async (_config, _workspaceId, id: string) => WORKFLOWS.find((item) => item.id === id)!),
    createWorkflow: vi.fn(async (_config, _workspaceId, body: Partial<Workflow>) => ({ ...WORKFLOWS[0], ...body, id: "wf-new" })),
    updateWorkflow: vi.fn(async (_config, _workspaceId, _id, body: Partial<Workflow>) => ({ ...WORKFLOWS[0], ...body })),
    deleteWorkflow: vi.fn(async () => undefined),
    runWorkflow: vi.fn(async () => ({ id: "run-1" })),
    listWorkflowRuns: vi.fn(async () => []),
    getWorkflowRun: vi.fn(async (_config, _workspaceId, workflowId: string, runId: string) => ({
      id: runId,
      workspace_id: "w1",
      workflow_id: workflowId,
      status: "succeeded",
      trigger: "schedule",
      input: "",
      output: "巡检无差异。",
      error: "",
      created_at: "2026-11-12T01:00:00Z",
      started_at: "2026-11-12T01:00:00Z",
      finished_at: "2026-11-12T01:01:00Z",
      steps: [],
    })),
    shadowWorkflowRun: vi.fn(async () => ({ before: [], after: [], definition_version: 1 })),
  };
});

vi.mock("@/lib/router", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/router")>();
  return { ...actual, navigate: vi.fn(), replaceHash: vi.fn() };
});

const { AutomationsPage } = await import("@/pages/AutomationsPage");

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
 * Automations follow the agent module: cards carry the recipe, the detail page only shows the
 * steps and facts, and the sheet holds every edit.
 */
describe("自动化模块", () => {
  it("详情页只展示步骤与运行事实，没有编辑入口", async () => {
    wrap(<AutomationsPage id="wf1" />);

    expect(await screen.findByRole("heading", { level: 1, name: "每日对账巡检" })).toBeTruthy();
    expect(screen.getByText("工作日 09:00")).toBeTruthy();
    expect(screen.getByText(/下次/)).toBeTruthy();
    expect(screen.getByText("运行次数")).toBeTruthy();
    expect(screen.getByText("42")).toBeTruthy();
    // The step stream is display-only: no add, move or tune affordances.
    expect(screen.queryByRole("button", { name: "添加步骤" })).toBeNull();
    // Editing and running are the only actions, and they live on the header / sheet.
    expect(screen.getByRole("button", { name: "编辑" })).toBeTruthy();
    expect(screen.getByRole("button", { name: "运行" })).toBeTruthy();
  });

  it("非创建者没有编辑入口", async () => {
    state.userId = "u9";
    const { container } = wrap(<AutomationsPage id="wf1" />);

    expect(await screen.findByRole("heading", { level: 1, name: "每日对账巡检" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "编辑" })).toBeNull();
    expect(container.querySelector(".lucide-lock")).toBeNull();
    state.userId = "u1";
  });

  it("列表按状态筛选，卡片带触发、步骤与最近结果", async () => {
    wrap(<AutomationsPage id={null} />);
    await waitFor(() => expect(screen.getByRole("heading", { level: 3, name: "每日对账巡检" })).toBeTruthy());
    expect(screen.getByText("3 个步骤")).toBeTruthy();
    expect(screen.getByRole("heading", { level: 3, name: "周报汇总" })).toBeTruthy();

    fireEvent.click(screen.getByRole("radio", { name: "已停用 1" }));

    expect(screen.queryByRole("heading", { level: 3, name: "每日对账巡检" })).toBeNull();
    expect(screen.getByRole("heading", { level: 3, name: "周报汇总" })).toBeTruthy();
  });

  it("列表卡片直接集成运行、启停切换与侧边编辑，无需进入详情页", async () => {
    const { runWorkflow } = await import("@/lib/workflows");
    const runMock = vi.mocked(runWorkflow);
    const updateMock = vi.mocked(updateWorkflow);
    runMock.mockClear();
    updateMock.mockClear();

    wrap(<AutomationsPage id={null} />);
    await waitFor(() => expect(screen.getByRole("heading", { level: 3, name: "每日对账巡检" })).toBeTruthy());

    // Inline Run directly from the gallery card.
    fireEvent.click(screen.getAllByRole("button", { name: "立即运行" })[0]!);
    await waitFor(() => expect(runMock).toHaveBeenCalledWith(expect.anything(), "w1", "wf1"));

    // Inline enable/disable toggle directly from the gallery card.
    fireEvent.click(screen.getByRole("switch", { name: "停用「每日对账巡检」" }));
    await waitFor(() =>
      expect(updateMock).toHaveBeenCalledWith(
        expect.anything(),
        "w1",
        "wf1",
        expect.objectContaining({ enabled: false, name: "每日对账巡检" }),
        3,
      ),
    );

    // Inline edit opens the editor sheet directly over the list page.
    fireEvent.click(screen.getAllByRole("button", { name: "编辑" })[0]!);
    const sheet = await screen.findByRole("dialog");
    expect(within(sheet).getByDisplayValue("每日对账巡检")).toBeTruthy();
  });

  it("外层卡片与列表视图均可直接打开运行记录弹窗", async () => {
    const { listWorkflowRuns } = await import("@/lib/workflows");
    const runsMock = vi.mocked(listWorkflowRuns);
    runsMock.mockResolvedValue([
      {
        id: "run-99",
        workspace_id: "w1",
        workflow_id: "wf1",
        status: "succeeded",
        trigger: "schedule",
        input: "",
        output: "巡检无差异。",
        error: "",
        created_at: "2026-11-12T01:00:00Z",
        started_at: "2026-11-12T01:00:00Z",
        finished_at: "2026-11-12T01:01:00Z",
      },
    ]);

    try {
      window.localStorage.removeItem("podgents.module.view.automations");
      wrap(<AutomationsPage id={null} />);
      await waitFor(() => expect(screen.getByRole("heading", { level: 3, name: "每日对账巡检" })).toBeTruthy());

      // Card mode: clicking the run summary opens the run history sheet directly.
      fireEvent.click(screen.getAllByRole("button", { name: "运行记录" })[0]!);
      const cardDialog = await screen.findByRole("dialog");
      expect(within(cardDialog).getByText("每日对账巡检 · 运行记录")).toBeTruthy();
      expect(await within(cardDialog).findByText("巡检无差异。")).toBeTruthy();
      expect(runsMock).toHaveBeenCalledWith(expect.anything(), "w1", "wf1", expect.any(AbortSignal));

      // Close sheet and switch to List view.
      fireEvent.click(within(cardDialog).getByRole("button", { name: "关闭" }));
      await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
      fireEvent.click(screen.getByRole("radio", { name: "列表" }));

      // List mode: desktop footer pill and narrow-screen row icon both open the run history sheet.
      const listHistoryButtons = screen.getAllByRole("button", { name: "运行记录" });
      expect(listHistoryButtons.some((btn) => btn.className.includes("desk:hidden"))).toBe(true);
      fireEvent.click(listHistoryButtons[0]!);
      const listDialog = await screen.findByRole("dialog");
      expect(within(listDialog).getByText("每日对账巡检 · 运行记录")).toBeTruthy();
      expect(runsMock).toHaveBeenCalledWith(expect.anything(), "w1", "wf1", expect.any(AbortSignal));
    } finally {
      window.localStorage.removeItem("podgents.module.view.automations");
      runsMock.mockResolvedValue([]);
    }
  });

  it("运行中轮询刷新详情页不会清空编辑弹窗里未保存的草稿", async () => {
    const { getWorkflow } = await import("@/lib/workflows");
    const getMock = vi.mocked(getWorkflow);
    let calls = 0;
    getMock.mockImplementation(async () => {
      calls += 1;
      return {
        ...WORKFLOWS[0]!,
        last_run_status: "running",
        run_count: 42 + calls,
      };
    });

    vi.useFakeTimers();
    try {
      wrap(<AutomationsPage id="wf1" />);
      await vi.waitFor(() => expect(screen.getByRole("heading", { level: 1, name: "每日对账巡检" })).toBeTruthy());

      fireEvent.click(screen.getByRole("button", { name: "编辑" }));
      const sheet = await vi.waitFor(() => screen.getByRole("dialog"));
      const nameInput = within(sheet).getByDisplayValue("每日对账巡检") as HTMLInputElement;
      fireEvent.change(nameInput, { target: { value: "每日对账巡检（草稿）" } });
      expect(nameInput.value).toBe("每日对账巡检（草稿）");

      const callsBeforePoll = calls;
      await vi.advanceTimersByTimeAsync(3500);
      await vi.waitFor(() => expect(calls).toBeGreaterThan(callsBeforePoll));

      // Polling refreshed the background workflow, while the open editor kept the unsaved draft.
      expect((within(sheet).getByDisplayValue("每日对账巡检（草稿）") as HTMLInputElement).value).toBe("每日对账巡检（草稿）");
    } finally {
      vi.useRealTimers();
      getMock.mockImplementation(async (_config, _workspaceId, id: string) => WORKFLOWS.find((item) => item.id === id)!);
    }
  });

  it("搜索同时匹配工作群名称", async () => {
    wrap(<AutomationsPage id={null} />);
    await waitFor(() => expect(screen.getByRole("heading", { level: 3, name: "每日对账巡检" })).toBeTruthy());

    fireEvent.change(screen.getByPlaceholderText("搜索自动化"), { target: { value: "结算中心值班群" } });

    expect(screen.getByRole("heading", { level: 3, name: "每日对账巡检" })).toBeTruthy();
    expect(screen.queryByRole("heading", { level: 3, name: "周报汇总" })).toBeNull();
  });

  it("新建在侧边弹出层里：缺名称先报错，名册随工作群预选", async () => {
    wrap(<AutomationsPage id="new" groupId="g1" />);

    const sheet = await screen.findByRole("dialog");
    expect(within(sheet).getByRole("combobox").textContent).toContain("结算中心值班群");

    fireEvent.click(within(sheet).getByRole("button", { name: "保存" }));
    expect(await within(sheet).findByText("请填写名称")).toBeTruthy();
  });

  it("未保存的步骤可直接试跑，不触发保存或派工", async () => {
    const { listWorkflowRuns, shadowWorkflowRun, runWorkflow } = await import("@/lib/workflows");
    vi.mocked(runWorkflow).mockClear();
    vi.mocked(updateWorkflow).mockClear();
    vi.mocked(listWorkflowRuns).mockResolvedValue([{
      id: "r1", workspace_id: "w1", workflow_id: "wf1", status: "succeeded", trigger: "manual",
      input: "", output: "", error: "", created_at: "2026-11-12T01:00:00Z", definition_version: 1,
    }]);
    wrap(<AutomationsPage id="wf1" />);
    fireEvent.click(await screen.findByRole("button", { name: "编辑" }));
    const instruction = await screen.findByDisplayValue("拉取昨天的结算流水。");
    fireEvent.change(instruction, { target: { value: "检查本周流水。" } });
    fireEvent.click(screen.getByRole("button", { name: "影子试跑" }));
    expect(await screen.findByText("路径一致")).toBeTruthy();
    expect(vi.mocked(shadowWorkflowRun).mock.calls[0]?.[4]?.steps[0]?.instruction).toBe("检查本周流水。");
    expect(updateWorkflow).not.toHaveBeenCalled();
    expect(runWorkflow).not.toHaveBeenCalled();
    vi.mocked(listWorkflowRuns).mockResolvedValue([]);
  });

  it("关闭创建话题后保存 hide_topic", async () => {
    state.userId = "u1";
    const update = vi.mocked(updateWorkflow);
    update.mockClear();
    wrap(<AutomationsPage id="wf1" />);

    fireEvent.click(await screen.findByRole("button", { name: "编辑" }));
    const sheet = await screen.findByRole("dialog");
    const createTopic = within(sheet).getByRole("switch", { name: "创建" });
    expect(createTopic.getAttribute("data-state")).toBe("checked");
    fireEvent.click(createTopic);
    expect(await within(sheet).findByText("不创建")).toBeTruthy();

    fireEvent.click(within(sheet).getByRole("button", { name: "保存" }));
    await waitFor(() => expect(update).toHaveBeenCalledTimes(1));
    expect(update.mock.calls[0]?.[3]).toMatchObject({ hide_topic: true });
  });

  it("详情页隐藏空的不满足分支，编辑时新增步骤自动选中并定位校验错误", async () => {
    state.userId = "u1";
    wrap(<AutomationsPage id="wf1" />);

    expect(await screen.findByRole("heading", { level: 1, name: "每日对账巡检" })).toBeTruthy();
    expect(screen.queryByText("不满足")).toBeNull();

    fireEvent.click(screen.getByRole("button", { name: "编辑" }));
    const sheet = await screen.findByRole("dialog");

    // Opens with the first step already loaded in the inspector.
    expect(within(sheet).getByDisplayValue("拉取昨天的结算流水。")).toBeTruthy();

    // Duplicating a step clones it directly below and selects the copy.
    const dupBtn = within(sheet).getByRole("button", { name: "复制" });
    fireEvent.click(dupBtn);
    const instruction = within(sheet).getByLabelText("任务描述") as HTMLTextAreaElement;
    fireEvent.change(instruction, { target: { value: "" } });

    // Switch selection away, then click Save: validation selects the invalid step and reports the error.
    fireEvent.click(within(sheet).getByRole("button", { name: /如果差异金额大于 0/ }));
    expect(within(sheet).getByLabelText("条件")).toBeTruthy();
    fireEvent.click(within(sheet).getByRole("button", { name: "保存" }));
    expect(await within(sheet).findByRole("alert")).toHaveTextContent("每一步智能体任务都要写清楚要做什么");
    expect(within(sheet).getByLabelText("任务描述")).toBeTruthy();
  });

  it("人工审批校验问题并保存审批卡片", async () => {
    const create = vi.mocked(createWorkflow);
    create.mockClear();
    wrap(<AutomationsPage id="new" />);
    const sheet = within(await screen.findByRole("dialog"));
    fireEvent.change(sheet.getByRole("textbox", { name: "名称" }), { target: { value: "上线确认" } });
    fireEvent.click(sheet.getByRole("button", { name: /人工审批/ }));
    fireEvent.click(sheet.getByRole("button", { name: "保存" }));
    expect(create).not.toHaveBeenCalled();
    fireEvent.change(sheet.getByLabelText("需要确认什么？"), { target: { value: "是否发布？" } });
    fireEvent.click(sheet.getByRole("button", { name: "保存" }));
    await waitFor(() => expect(create).toHaveBeenCalledTimes(1));
    expect(create.mock.calls[0]?.[2].steps).toEqual([
      expect.objectContaining({ kind: "human_gate", gate: expect.objectContaining({
        type: "confirm", title: "是否发布？", respondent: "owner",
      }) }),
    ]);
  });

  it("新建空流程时可通过快捷入口一步添加并进入编辑", async () => {
    wrap(<AutomationsPage id="new" groupId="g1" />);
    const sheet = await screen.findByRole("dialog");

    fireEvent.click(within(sheet).getByRole("button", { name: /智能体任务/ }));
    expect(within(sheet).getByLabelText("任务描述")).toBeTruthy();
  });

  it("编辑时点击触发节点切换到触发器配置，并可在条件不满足分支直接插入步骤", async () => {
    state.userId = "u1";
    const update = vi.mocked(updateWorkflow);
    update.mockClear();

    wrap(<AutomationsPage id="wf1" />);
    fireEvent.click(await screen.findByRole("button", { name: "编辑" }));
    const sheet = await screen.findByRole("dialog");

    // Clicking the trigger head node switches the docked inspector to trigger configuration.
    fireEvent.click(within(sheet).getByRole("button", { name: /触发.*工作日 09:00/ }));
    expect(within(sheet).getAllByText(/下次/).length).toBeGreaterThan(0);
    expect(within(sheet).getByRole("button", { name: "手动" })).toBeTruthy();
    fireEvent.click(within(sheet).getByRole("button", { name: "手动" }));
    // Switching away from the saved schedule clears the stale next-run readout.
    expect(within(sheet).queryByText(/下次/)).toBeNull();

    // Adding a step to the empty else lane opens the picker and selects the new step.
    fireEvent.click(within(sheet).getByRole("button", { name: "添加不满足分支" }));
    fireEvent.click(await screen.findByRole("button", { name: /让一个智能体做一件事/ }));
    const instruction = within(sheet).getByLabelText("任务描述") as HTMLTextAreaElement;
    fireEvent.change(instruction, { target: { value: "记录 {{previous}} 无差异结论。" } });

    fireEvent.click(within(sheet).getByRole("button", { name: "保存" }));
    await waitFor(() => expect(update).toHaveBeenCalledTimes(1));
    expect(update.mock.calls[0]?.[3]).toMatchObject({
      trigger: { kind: "manual" },
      steps: expect.arrayContaining([
        expect.objectContaining({
          id: "s2",
          false_steps: [expect.objectContaining({ kind: "agent", instruction: "记录 {{previous}} 无差异结论。" })],
        }),
      ]),
    });
  });
});
