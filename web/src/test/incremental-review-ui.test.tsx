import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";

import { RunDetail } from "@/components/topics/RunDetail";
import { TopicChanges } from "@/components/topics/TopicChanges";
import { DiffBlockCard } from "@/components/topics/blocks/EngineeringBlocks";
import { buildDirectory } from "@/components/topics/directory";
import type { Agent } from "@/lib/catalog";
import type { Run, Topic } from "@/lib/conversation";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";

vi.mock("@/lib/conversation", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/conversation")>();
  return {
    ...actual,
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

const directory = buildDirectory(TOPIC, [], [AGENT]);
const noop = () => undefined;

function wrap(node: React.ReactNode) {
  return (
    <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
      <PreferencesProvider>{node}</PreferencesProvider>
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

    // Open Changes tab: incremental delta defaults to since #1.
    fireEvent.mouseDown(changesTab, { button: 0, ctrlKey: false });
    expect(await screen.findByText("Review.tsx")).toBeInTheDocument();
    expect(screen.getByText("App.tsx")).toBeInTheDocument();
    expect(screen.queryByText("handler.go")).toBeNull();
    expect(screen.getByText("新改")).toBeInTheDocument();
    expect(screen.getByText("复改")).toBeInTheDocument();

    // Multi-select two files and quote them to the topic draft.
    fireEvent.click(screen.getByRole("checkbox", { name: "web/Review.tsx" }));
    fireEvent.click(screen.getByRole("checkbox", { name: "web/App.tsx" }));
    fireEvent.click(screen.getByRole("button", { name: "引用到草稿" }));

    expect(onQuote).toHaveBeenCalledTimes(1);
    expect(onQuote.mock.calls[0]?.[0]).toMatchObject({ mentionName: "开发助手" });
    expect(onQuote.mock.calls[0]?.[0]?.text).toContain("`web/Review.tsx`");
    expect(onQuote.mock.calls[0]?.[0]?.text).toContain("`web/App.tsx`");

    // Mark reviewed updates button state and notifies parent.
    fireEvent.click(screen.getByRole("button", { name: "标记已审" }));
    expect(onReviewed).toHaveBeenCalledTimes(1);
    expect(screen.getByRole("button", { name: "已审" })).toBeDisabled();

    // Switch to Tools waterfall tab.
    fireEvent.mouseDown(toolsTab, { button: 0, ctrlKey: false });
    expect(await screen.findByText("3 次")).toBeInTheDocument();
    expect(screen.getByText("1 失败")).toBeInTheDocument();
    expect(screen.getByText("npm run test:run")).toBeInTheDocument();

    // Filter failed calls only and expand digest.
    fireEvent.click(screen.getByRole("radio", { name: "失败" }));
    expect(screen.queryByText("web/App.tsx")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: /Bash/ }));
    expect(screen.getByText("sha256:abc")).toBeInTheDocument();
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

    // Defaults to incremental view showing only round #2 changes.
    expect(screen.getByText("Review.tsx")).toBeInTheDocument();
    expect(screen.queryByText("handler.go")).toBeNull();

    // Quote single file to draft.
    fireEvent.click(screen.getByRole("button", { name: "引用 web/Review.tsx" }));
    expect(onQuote).toHaveBeenCalledTimes(1);
    expect(onQuote.mock.calls[0]?.[0]?.text).toContain("`web/Review.tsx`");

    // Mark latest round reviewed -> incremental view shows up-to-date.
    fireEvent.click(screen.getByRole("button", { name: "标记已审" }));
    expect(screen.getByText("无新改动")).toBeInTheDocument();

    // Switch to all cumulative changes restores earlier files.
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
});
