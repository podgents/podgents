import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";

import { RunDetail } from "@/components/topics/RunDetail";
import { RunDetailDialog } from "@/components/topics/RunDetailDialog";
import { TopicChanges } from "@/components/topics/TopicChanges";
import { DiffBlockCard } from "@/components/topics/blocks/EngineeringBlocks";
import { buildDirectory } from "@/components/topics/directory";
import { ToastProvider } from "@/components/ui/toast";
import type { Agent } from "@/lib/catalog";
import type { Run, Topic } from "@/lib/conversation";
import { I18nProvider } from "@/lib/i18n";
import { subscribeDraftFocus } from "@/lib/composerDraft";
import { reviewCheckpointScope, writeReviewCheckpoint } from "@/lib/reviewDelta";
import { PreferencesProvider } from "@/providers/preferences";

const dialogMocks = vi.hoisted(() => ({
  listTopicRuns: vi.fn(),
  run: null as Run | null,
}));

vi.mock("@/hooks/useRunDetail", () => ({
  useTopicRun: () => ({ run: dialogMocks.run, loading: false, failure: null, missing: false, reload: vi.fn(async () => undefined) }),
}));

vi.mock("@/hooks/useCatalog", () => ({
  useAgents: () => ({ data: [{ id: "agent-1", name: "开发助手" }, { id: "agent-2", name: "前端助手" }] }),
  useMachines: () => ({ data: [] }),
}));

vi.mock("@/lib/conversation", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/conversation")>();
  return {
    ...actual,
    listTopicRuns: dialogMocks.listTopicRuns,
    listRunLogs: vi.fn(async () => ({ items: [], last_id: 0, has_more: false })),
    streamRunLogs: vi.fn(() => new Promise<void>(() => {})),
  };
});

const CONFIG = { baseUrl: "http://control.test", workspaceId: "ws-1", token: "token" };

const AGENT: Agent = {
  id: "agent-1",
  name: "开发助手",
  visibility: "public",
  public: true,
  enabled: true,
  config_version: 1,
  machine_id: "machine-1",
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
  created_by: "u1",
  created_at: "2026-12-14T10:00:00Z",
  avatar: "",
  updated_at: "2026-12-14T10:00:00Z",
  runtime: { machine_state: "online", capabilities: [], blockers: [] },
};

const AGENT_2: Agent = {
  ...AGENT,
  id: "agent-2",
  name: "前端助手",
};

const TOPIC = {
  id: "topic-1",
  title: "增量审阅",
  status: "in_progress",
  mode: "directed",
  visibility: "public",
  watermark: 4,
  version: 1,
  created_at: "2026-12-14T10:00:00Z",
  updated_at: "2026-12-14T10:20:00Z",
  participants: [],
  subtopics: [],
} as unknown as Topic;

const directory = buildDirectory(TOPIC, [], [AGENT, AGENT_2]);
const noop = () => undefined;

function wrap(node: React.ReactNode) {
  return (
    <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
      <PreferencesProvider>
        <ToastProvider>{node}</ToastProvider>
      </PreferencesProvider>
    </I18nProvider>
  );
}

const RUN_1: Run = {
  id: "run-1",
  topic_id: "topic-1",
  agent_id: AGENT.id,
  trigger: "mention",
  input_watermark: 1,
  state: "succeeded",
  created_at: "2026-12-14T10:00:00Z",
  updated_at: "2026-12-14T10:02:00Z",
  attempts: [
    {
      attempt_id: "att-1",
      attempt_no: 1,
      state: "succeeded",
      tool: "claude-code",
      model: "claude-sonnet-5",
      created_at: "2026-12-14T10:00:00Z",
      finished_at: "2026-12-14T10:02:00Z",
      duration_ms: 12000,
      file_changes: {
        base: "git:1111",
        items: [
          { path: "server/handler.go", added: 30, removed: 4 },
          { path: "web/App.tsx", added: 15, removed: 2 },
        ],
        total_added: 45,
        total_removed: 6,
        truncated: false,
        sampled_files: 2,
      },
    },
  ],
};

const RUN_2: Run = {
  id: "run-2",
  topic_id: "topic-1",
  agent_id: AGENT.id,
  trigger: "mention",
  input_watermark: 3,
  state: "succeeded",
  created_at: "2026-12-14T10:15:00Z",
  updated_at: "2026-12-14T10:18:00Z",
  attempts: [
    {
      attempt_id: "att-2",
      attempt_no: 1,
      state: "succeeded",
      tool: "claude-code",
      model: "claude-sonnet-5",
      created_at: "2026-12-14T10:15:00Z",
      finished_at: "2026-12-14T10:18:00Z",
      duration_ms: 18500,
      tool_calls: [
        { id: "tc-1", name: "Read", status: "ok", duration_ms: 350, summary: "web/App.tsx" },
        { id: "tc-2", name: "Edit", status: "ok", duration_ms: 1200, summary: "web/Review.tsx" },
        { id: "tc-3", name: "Bash", status: "failed", duration_ms: 4800, summary: "npm run test:run", args_digest: "sha256:abc" },
      ],
      file_changes: {
        base: "git:2222",
        items: [
          { path: "web/App.tsx", added: 9, removed: 3 },
          { path: "web/Review.tsx", added: 88, removed: 0, untracked: true },
        ],
        total_added: 97,
        total_removed: 3,
        truncated: false,
        sampled_files: 2,
      },
    },
  ],
};

describe("incremental review and waterfall UI", () => {
  beforeEach(() => {
    window.localStorage.clear();
  });

  it("renders Changes and Tools tabs in RunDetail with incremental badges and draft quoting", async () => {
    const onQuote = vi.fn();
    const onReviewed = vi.fn();
    render(
      wrap(
        <RunDetail
          run={RUN_2}
          topicRuns={[RUN_2, RUN_1]}
          config={CONFIG}
          agentName={AGENT.name}
          onQuoteToDraft={onQuote}
          onReviewed={onReviewed}
          onBack={noop}
          onReload={noop}
          onStop={noop}
        />,
      ),
    );

    const changesTab = screen.getByRole("tab", { name: /变更/ });
    const toolsTab = screen.getByRole("tab", { name: /工具耗时/ });
    expect(changesTab).toBeInTheDocument();
    expect(toolsTab).toBeInTheDocument();

    fireEvent.mouseDown(changesTab, { button: 0, ctrlKey: false });
    expect(await screen.findByText("Review.tsx")).toBeInTheDocument();
    expect(screen.getByText("App.tsx")).toBeInTheDocument();
    expect(screen.queryByText("handler.go")).toBeNull();
    expect(screen.getByText("新改")).toBeInTheDocument();
    expect(screen.getByText("复改")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("checkbox", { name: "web/Review.tsx" }));
    fireEvent.click(screen.getByRole("checkbox", { name: "web/App.tsx" }));
    fireEvent.click(screen.getByRole("button", { name: "引用到草稿" }));

    expect(onQuote).toHaveBeenCalledTimes(1);
    expect(onQuote.mock.calls[0]?.[0]).toMatchObject({ mentionName: "开发助手" });
    expect(onQuote.mock.calls[0]?.[0]?.text).toContain("`web/Review.tsx`");
    expect(onQuote.mock.calls[0]?.[0]?.text).toContain("`web/App.tsx`");

    fireEvent.click(screen.getByRole("button", { name: "标记已审" }));
    expect(onReviewed).toHaveBeenCalledTimes(1);
    expect(screen.getByRole("button", { name: "已审" })).toBeDisabled();

    fireEvent.mouseDown(toolsTab, { button: 0, ctrlKey: false });
    expect(await screen.findByText("3 次")).toBeInTheDocument();
    expect(screen.getByText("1 失败")).toBeInTheDocument();
    expect(screen.getByText(/累计/)).toBeInTheDocument();
    expect(screen.getByText("npm run test:run")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("radio", { name: "失败" }));
    expect(screen.queryByText("web/App.tsx")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: /Bash/ }));
    expect(screen.getByText("sha256:abc")).toBeInTheDocument();
  });

  it("displays truncated warning when daemon returns partial file_changes items", async () => {
    const truncatedRun: Run = {
      ...RUN_1,
      attempts: [
        {
          ...RUN_1.attempts[0]!,
          file_changes: {
            base: "git:1111",
            reason: "too_many_files",
            items: [{ path: "server/handler.go", added: 30, removed: 4 }],
            total_added: 30,
            total_removed: 4,
            truncated: true,
            sampled_files: 1,
          },
        },
      ],
    };

    render(
      wrap(
        <RunDetail
          run={truncatedRun}
          config={CONFIG}
          agentName={AGENT.name}
          initialTab="changes"
          onBack={noop}
          onReload={noop}
          onStop={noop}
        />,
      ),
    );

    expect(await screen.findByText("handler.go")).toBeInTheDocument();
    expect(screen.getByText("只统计了部分文件")).toBeInTheDocument();
  });

  it("displays daemon unavailable reason cleanly without fabricating zero counts", async () => {
    const unavailableRun: Run = {
      ...RUN_1,
      attempts: [
        {
          ...RUN_1.attempts[0]!,
          file_changes: {
            reason: "not_git_worktree",
            items: [],
            total_added: 0,
            total_removed: 0,
            truncated: false,
            sampled_files: 0,
          },
        },
      ],
    };

    render(
      wrap(
        <RunDetail
          run={unavailableRun}
          config={CONFIG}
          agentName={AGENT.name}
          initialTab="changes"
          onBack={noop}
          onReload={noop}
          onStop={noop}
        />,
      ),
    );

    expect(await screen.findByText("工作目录不是 git 工作树")).toBeInTheDocument();
  });

  it("warns when reviewed baseline is outside loaded window and offers loading earlier runs", () => {
    writeReviewCheckpoint(reviewCheckpointScope("ws-1", "topic-1"), {
      runId: "run-0-old",
      reviewedAt: "2026-12-14T09:00:00Z",
      reviewedRunIds: ["run-0-old"],
    });
    const onLoadMore = vi.fn();

    render(
      wrap(
        <TopicChanges
          topicId="topic-1"
          workspaceId="ws-1"
          runs={[RUN_2, RUN_1]}
          directory={directory}
          hasMoreHistory
          onLoadMoreHistory={onLoadMore}
          onOpenRun={noop}
          onQuoteToDraft={noop}
        />,
      ),
    );

    expect(screen.getByText(/已审基线超出已加载范围/)).toBeInTheDocument();
    expect(screen.getByText("handler.go")).toBeInTheDocument();
    expect(screen.getByText("Review.tsx")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "加载更早" }));
    expect(onLoadMore).toHaveBeenCalledTimes(1);
  });

  it("attributes multi-agent multi-round citations accurately without mis-mentioning one agent", () => {
    const onQuote = vi.fn();
    const runByAgent2: Run = {
      ...RUN_2,
      agent_id: AGENT_2.id,
    };

    render(
      wrap(
        <TopicChanges
          topicId="topic-1"
          workspaceId="ws-1"
          runs={[runByAgent2, RUN_1]}
          directory={directory}
          onOpenRun={noop}
          onQuoteToDraft={onQuote}
        />,
      ),
    );

    fireEvent.click(screen.getByRole("radio", { name: "全部" }));
    fireEvent.click(screen.getByRole("checkbox", { name: "server/handler.go" }));
    fireEvent.click(screen.getByRole("checkbox", { name: "web/Review.tsx" }));
    fireEvent.click(screen.getByRole("button", { name: "引用到草稿" }));

    expect(onQuote).toHaveBeenCalledTimes(1);
    const payload = onQuote.mock.calls[0]?.[0];
    expect(payload?.mentionName).toBeUndefined();
    expect(payload?.text).toContain("`server/handler.go` (+30 -4 · #1 · 开发助手)");
    expect(payload?.text).toContain("`web/Review.tsx` (+88 · #2 · 前端助手)");
  });

  it("supports topic-side incremental review, mark-reviewed state, and single-file quoting", () => {
    const onOpenRun = vi.fn();
    const onQuote = vi.fn();
    render(
      wrap(
        <TopicChanges
          topicId="topic-1"
          workspaceId="ws-1"
          runs={[RUN_2, RUN_1]}
          directory={directory}
          onOpenRun={onOpenRun}
          onQuoteToDraft={onQuote}
        />,
      ),
    );

    expect(screen.getByText("Review.tsx")).toBeInTheDocument();
    expect(screen.queryByText("handler.go")).toBeNull();

    fireEvent.click(screen.getByRole("button", { name: "引用 web/Review.tsx" }));
    expect(onQuote).toHaveBeenCalledTimes(1);
    expect(onQuote.mock.calls[0]?.[0]?.text).toContain("`web/Review.tsx`");

    fireEvent.click(screen.getByRole("button", { name: "标记已审" }));
    expect(screen.getByText("无新改动")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("radio", { name: "全部" }));
    expect(screen.getByText("handler.go")).toBeInTheDocument();
  });

  it("allows selecting diff lines in DiffBlockCard and quoting them with provenance", async () => {
    const onQuote = vi.fn();
    render(
      wrap(
        <DiffBlockCard
          authorName="开发助手"
          onQuoteToDraft={onQuote}
          block={{
            id: "diff-1",
            type: "diff",
            title: "Incremental review patch",
            files: [
              {
                path: "web/src/lib/reviewDelta.ts",
                patch: [
                  "@@ -10,3 +10,5 @@",
                  " const base = getBase();",
                  "+const delta = computeDelta(base);",
                  "+return delta;",
                ].join("\n"),
              },
            ],
          }}
        />,
      ),
    );

    const line1 = screen.getByText("+const delta = computeDelta(base);");
    const line2 = screen.getByText("+return delta;");
    fireEvent.click(line1);
    fireEvent.click(line2, { shiftKey: true });

    const quoteBtn = await screen.findByRole("button", { name: "引用 2 行" });
    fireEvent.click(quoteBtn);

    await waitFor(() => expect(onQuote).toHaveBeenCalledTimes(1));
    const quoted = onQuote.mock.calls[0]?.[0];
    expect(quoted?.mentionName).toBe("开发助手");
    expect(quoted?.text).toContain("`web/src/lib/reviewDelta.ts`");
    expect(quoted?.text).toContain("@@ -10,3 +10,5 @@");
    expect(quoted?.text).toContain("+const delta = computeDelta(base);");
    expect(quoted?.text).toContain("+return delta;");
  });

  it("paginates topic runs in RunDetailDialog to recover a reviewed baseline beyond the first page", async () => {
    const firstPage: Run[] = Array.from({ length: 30 }, (_, index) => ({
      ...RUN_2,
      id: index === 0 ? RUN_2.id : `run-mid-${index}`,
      created_at: `2026-12-14T10:${String(59 - index).padStart(2, "0")}:00Z`,
      updated_at: `2026-12-14T10:${String(59 - index).padStart(2, "0")}:00Z`,
    }));
    dialogMocks.run = RUN_2;
    dialogMocks.listTopicRuns.mockReset();
    dialogMocks.listTopicRuns
      .mockResolvedValueOnce(firstPage)
      .mockResolvedValueOnce([RUN_1]);

    writeReviewCheckpoint(reviewCheckpointScope("ws-1", "topic-1"), {
      runId: RUN_1.id,
      reviewedAt: "2026-12-14T10:02:00Z",
      reviewedRunIds: [RUN_1.id],
    });

    render(
      wrap(
        <RunDetailDialog
          topicId="topic-1"
          runId={RUN_2.id}
          config={CONFIG}
          initialTab="changes"
          onClose={noop}
        />,
      ),
    );

    await waitFor(() => expect(dialogMocks.listTopicRuns).toHaveBeenCalledTimes(2));
    expect(dialogMocks.listTopicRuns).toHaveBeenNthCalledWith(2, CONFIG, "topic-1", 30, expect.anything(), "run-mid-29");
    expect(screen.queryByText(/已审基线超出已加载范围/)).toBeNull();
  });

  it("focuses the draft composer instead of returning focus to the opener when closing via quote", async () => {
    const opener = document.createElement("button");
    opener.textContent = "Open run";
    document.body.appendChild(opener);
    opener.focus();
    const openerFocusSpy = vi.spyOn(opener, "focus");
    const draftFocus = vi.fn();
    const unsub = subscribeDraftFocus("topic-1", draftFocus);

    dialogMocks.run = RUN_2;
    dialogMocks.listTopicRuns.mockReset();
    dialogMocks.listTopicRuns.mockResolvedValue([RUN_2, RUN_1]);

    const onClose = vi.fn();
    render(
      wrap(
        <RunDetailDialog
          topicId="topic-1"
          runId={RUN_2.id}
          config={CONFIG}
          initialTab="changes"
          onClose={onClose}
        />,
      ),
    );

    const quoteBtn = await screen.findByRole("button", { name: "引用 web/Review.tsx" });
    fireEvent.click(quoteBtn);

    expect(onClose).toHaveBeenCalledTimes(1);
    await waitFor(() => expect(draftFocus).toHaveBeenCalled());
    expect(openerFocusSpy).not.toHaveBeenCalled();

    unsub();
    openerFocusSpy.mockRestore();
    opener.remove();
  });
});
