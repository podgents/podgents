import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";

import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";
import { TopicDrawerProvider, useOptionalTopicDrawer } from "@/providers/topicDrawer";
import type { WorkflowRun } from "@/lib/workflows";

/**
 * Run records report what the agent did. The panel shows the engine's raw reason once and puts
 * a sentence in the reader's language above it, so a long run that finished reads as finished
 * and an interrupted one explains itself.
 */

const NOW = Date.now();
const at = (minutesAgo: number) => new Date(NOW - minutesAgo * 60_000).toISOString();

const FAILED: WorkflowRun = {
  id: "run-failed",
  workspace_id: "w1",
  workflow_id: "wf1",
  topic_id: "topic-failed",
  status: "failed",
  trigger: "manual",
  input: "",
  output: "",
  error: "workflow: run timed out",
  created_at: at(120),
  started_at: at(120),
  finished_at: at(75),
  steps: [
    {
      id: "s1",
      step_id: "release",
      kind: "agent",
      status: "failed",
      input: "执行一次发版",
      error: "workflow: run timed out",
      created_at: at(120),
      started_at: at(120),
      finished_at: at(75),
    },
  ],
};

const SUCCEEDED: WorkflowRun = {
  id: "run-succeeded",
  workspace_id: "w1",
  workflow_id: "wf1",
  topic_id: "topic-succeeded",
  status: "succeeded",
  trigger: "schedule",
  input: "",
  output: "发版完成，0.1.2.7 已上线。",
  error: "",
  created_at: at(600),
  started_at: at(600),
  finished_at: at(597),
  steps: [
    {
      id: "s2",
      step_id: "release",
      kind: "agent",
      status: "succeeded",
      input: "执行一次发版",
      output: "发版完成，0.1.2.7 已上线。",
      created_at: at(600),
      started_at: at(600),
      finished_at: at(597),
    },
  ],
};

vi.mock("@/lib/workflows", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/workflows")>();
  return {
    ...actual,
    listWorkflowRuns: vi.fn(async () => [FAILED, SUCCEEDED]),
    shadowWorkflowRun: vi.fn(async () => ({
      before: [{ step_id: "gate", kind: "condition", source: "recorded", input: "包含「失败」", decision: false }],
      after: [
        { step_id: "gate", kind: "condition", source: "local", input: "包含「上线」", decision: true, excerpt: "发布已上线", match: "上线" },
        { step_id: "new", kind: "agent", source: "unknown", input: "通知值班" },
      ],
      first_divergence: 1, stopped: "missing_sample", definition_version: 1, current_version: 2,
    })),
    getWorkflowRun: vi.fn(async (_config, _workspaceId, _workflowId, runId: string) =>
      runId === SUCCEEDED.id ? SUCCEEDED : FAILED,
    ),
  };
});

const { RunPanel } = await import("@/components/automations/RunPanel");

function wrap(node: React.ReactNode) {
  return render(
    <PreferencesProvider>
      <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
        {node}
      </I18nProvider>
    </PreferencesProvider>,
  );
}

describe("运行记录", () => {
  it("把引擎给出的原因翻译成一句话，同时保留原始原因", async () => {
    wrap(
      <RunPanel
        open
        onClose={() => undefined}
        config={{ baseUrl: "", workspaceId: "w1", token: "t" }}
        workflowId="wf1"
        workflowName="自动发版"
      />,
    );

    await waitFor(() => expect(screen.getByText("运行超过时间上限，已被中止")).toBeTruthy());
    expect(screen.getAllByText("workflow: run timed out").length).toBeGreaterThan(0);
    // The step trace carries the same reason, and the run's own duration is readable.
    expect(screen.getAllByText("失败").length).toBeGreaterThan(0);
    expect(screen.getAllByText("45m 00s").length).toBeGreaterThan(0);
  });

  it("仅对选中的已完成样本试跑，显示证据和停止点", async () => {
    const { shadowWorkflowRun } = await import("@/lib/workflows");
    wrap(
      <RunPanel
        open canManage onClose={() => undefined}
        config={{ baseUrl: "", workspaceId: "w1", token: "t" }}
        workflowId="wf1" workflowName="自动发版"
      />,
    );
    const completed = await screen.findByRole("button", { name: /已完成/ });
    expect(screen.queryByRole("button", { name: "影子试跑" })).toBeNull();
    fireEvent.click(completed);
    fireEvent.click(await screen.findByRole("button", { name: "影子试跑" }));
    expect(await screen.findByText("第 1 步分叉")).toBeTruthy();
    expect(screen.getByText("上线").tagName).toBe("MARK");
    expect(screen.getByText(/没有这一步的历史输出/)).toBeTruthy();
    expect(shadowWorkflowRun).toHaveBeenCalledWith(expect.anything(), "w1", "wf1", SUCCEEDED.id, undefined, expect.anything());
  });

  it("成功的运行展示 agent 给出的结果", async () => {
    wrap(
      <RunPanel
        open
        onClose={() => undefined}
        config={{ baseUrl: "", workspaceId: "w1", token: "t" }}
        workflowId="wf1"
        workflowName="自动发版"
      />,
    );

    const rows = await screen.findAllByRole("button", { name: /已完成|失败/ });
    rows.at(-1)?.click();
    await waitFor(() => expect(screen.getByText("结果")).toBeTruthy());
    expect(screen.getAllByText("发版完成，0.1.2.7 已上线。").length).toBeGreaterThan(0);
    expect(screen.getByText("定时")).toBeTruthy();
  });

  it("快速切换自动化时，旧请求的迟到响应不会覆盖新自动化的记录", async () => {
    const { listWorkflowRuns, getWorkflowRun } = await import("@/lib/workflows");
    const listMock = vi.mocked(listWorkflowRuns);
    const getMock = vi.mocked(getWorkflowRun);

    let resolveWf1!: (items: WorkflowRun[]) => void;
    const wf1Promise = new Promise<WorkflowRun[]>((resolve) => {
      resolveWf1 = resolve;
    });
    const wf2Run: WorkflowRun = {
      ...SUCCEEDED,
      id: "run-wf2",
      workflow_id: "wf2",
      output: "B 自动化最新结果。",
    };

    listMock.mockImplementation((_config, _workspaceId, workflowId: string) =>
      workflowId === "wf1" ? wf1Promise : Promise.resolve([wf2Run]),
    );
    getMock.mockImplementation(async (_config, _workspaceId, _workflowId, runId: string) =>
      runId === wf2Run.id ? wf2Run : FAILED,
    );

    try {
      const { rerender } = wrap(
        <RunPanel
          open
          onClose={() => undefined}
          config={{ baseUrl: "", workspaceId: "w1", token: "t" }}
          workflowId="wf1"
          workflowName="自动化 A"
        />,
      );

      rerender(
        <PreferencesProvider>
          <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
            <RunPanel
              open
              onClose={() => undefined}
              config={{ baseUrl: "", workspaceId: "w1", token: "t" }}
              workflowId="wf2"
              workflowName="自动化 B"
            />
          </I18nProvider>
        </PreferencesProvider>,
      );

      await waitFor(() => expect(screen.getByText("B 自动化最新结果。")).toBeTruthy());

      // Resolve the stale wf1 response after wf2 has already rendered.
      resolveWf1([FAILED]);
      await new Promise((resolve) => setTimeout(resolve, 20));

      expect(screen.getByText("B 自动化最新结果。")).toBeTruthy();
      expect(screen.getByRole("button", { name: /已完成/ })).toBeTruthy();
      expect(screen.queryByRole("button", { name: /失败/ })).toBeNull();
      expect(screen.queryByText("workflow: run timed out")).toBeNull();
    } finally {
      listMock.mockResolvedValue([FAILED, SUCCEEDED]);
      getMock.mockImplementation(async (_config, _workspaceId, _workflowId, runId: string) =>
        runId === SUCCEEDED.id ? SUCCEEDED : FAILED,
      );
    }
  });

  it("点击查看运行话题时在侧边话题弹窗打开，并保留运行记录弹窗", async () => {
    const onClose = vi.fn();
    function DrawerProbe() {
      const drawer = useOptionalTopicDrawer();
      return (
        <div
          data-testid="drawer-probe"
          data-open={drawer?.open ? "true" : "false"}
          data-topic-id={drawer?.topicId ?? ""}
          data-detail-open={drawer?.defaultDetailOpen ? "true" : "false"}
        />
      );
    }

    wrap(
      <TopicDrawerProvider scope="w1|u1">
        <RunPanel
          open
          onClose={onClose}
          config={{ baseUrl: "", workspaceId: "w1", token: "t" }}
          workflowId="wf1"
          workflowName="自动发版"
        />
        <DrawerProbe />
      </TopicDrawerProvider>,
    );

    const link = await screen.findByRole("link", { name: "查看运行话题" });
    expect(link.getAttribute("href")).toBe("#/topics/topic-failed");

    // Modifier-click keeps native link behavior for opening in a new tab.
    const metaClick = new MouseEvent("click", { bubbles: true, cancelable: true, metaKey: true });
    link.dispatchEvent(metaClick);
    expect(metaClick.defaultPrevented).toBe(false);
    expect(screen.getByTestId("drawer-probe").getAttribute("data-open")).toBe("false");

    // Regular click opens the side topic drawer without closing the run panel.
    const regularClick = new MouseEvent("click", { bubbles: true, cancelable: true, button: 0 });
    link.dispatchEvent(regularClick);
    expect(regularClick.defaultPrevented).toBe(true);
    await waitFor(() => {
      const probe = screen.getByTestId("drawer-probe");
      expect(probe.getAttribute("data-open")).toBe("true");
      expect(probe.getAttribute("data-topic-id")).toBe("topic-failed");
      expect(probe.getAttribute("data-detail-open")).toBe("false");
    });
    expect(onClose).not.toHaveBeenCalled();
  });

  it("等待人工审批的运行点击前往话题处理也在侧边话题弹窗打开", async () => {
    const { listWorkflowRuns, getWorkflowRun } = await import("@/lib/workflows");
    const listMock = vi.mocked(listWorkflowRuns);
    const getMock = vi.mocked(getWorkflowRun);
    const waitingRun: WorkflowRun = {
      ...SUCCEEDED,
      id: "run-waiting",
      topic_id: "topic-waiting",
      status: "waiting",
      finished_at: undefined,
    };
    listMock.mockResolvedValue([waitingRun]);
    getMock.mockResolvedValue(waitingRun);

    function DrawerProbe() {
      const drawer = useOptionalTopicDrawer();
      return (
        <div
          data-testid="drawer-probe-waiting"
          data-open={drawer?.open ? "true" : "false"}
          data-topic-id={drawer?.topicId ?? ""}
        />
      );
    }

    try {
      wrap(
        <TopicDrawerProvider scope="w1|u1">
          <RunPanel
            open
            onClose={() => undefined}
            config={{ baseUrl: "", workspaceId: "w1", token: "t" }}
            workflowId="wf1"
            workflowName="自动发版"
          />
          <DrawerProbe />
        </TopicDrawerProvider>,
      );

      const link = await screen.findByRole("link", { name: "前往话题处理" });
      fireEvent.click(link);
      await waitFor(() => {
        const probe = screen.getByTestId("drawer-probe-waiting");
        expect(probe.getAttribute("data-open")).toBe("true");
        expect(probe.getAttribute("data-topic-id")).toBe("topic-waiting");
      });
    } finally {
      listMock.mockResolvedValue([FAILED, SUCCEEDED]);
      getMock.mockImplementation(async (_config, _workspaceId, _workflowId, runId: string) =>
        runId === SUCCEEDED.id ? SUCCEEDED : FAILED,
      );
    }
  });
});
