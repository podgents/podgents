import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";

import { Composer } from "@/components/topics/Composer";
import { MessageItem } from "@/components/topics/MessageItem";
import { MessageStream } from "@/components/topics/MessageStream";
import { PendingReplyItem } from "@/components/topics/PendingReplyItem";
import { pendingReplies, placePendingReplies } from "@/components/topics/pendingReplies";
import { RunActivity } from "@/components/topics/RunActivity";
import { buildDirectory } from "@/components/topics/directory";
import { I18nProvider } from "@/lib/i18n";
import { clipboardFiles } from "@/lib/clipboard";
import { PreferencesProvider } from "@/providers/preferences";
import type { Agent } from "@/lib/catalog";
import type { Message, Run, Topic, WorkItem } from "@/lib/conversation";
import type { WorkProgress } from "@/lib/workQueue";

vi.mock("@/lib/conversation", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/conversation")>();
  return { ...actual, listRunLogs: vi.fn(async () => ({ items: [], last_id: 0, has_more: false })), streamRunLogs: vi.fn(async () => undefined) };
});



const AGENT: Agent = {
  id: "agent-1",
  name: "pi",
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
  created_at: "2026-11-05T06:00:00Z",
  avatar: "",
  updated_at: "2026-11-05T06:00:00Z",
  runtime: { machine_state: "online", capabilities: [], blockers: [] },
};

const TOPIC = {
  id: "topic-1",
  workspace_id: "ws-1",
  title: "测试",
  visibility: "public",
  mode: "directed",
  status: "in_progress",
  owner: { kind: "user", id: "u1" },
  participants: [
    { kind: "user", id: "u1", name: "陈鹏", role: "owner" },
    { kind: "agent", id: "agent-1", name: "pi", role: "member" },
  ],
  subtopics: [],
  watermark: 7,
  pending_work: 0,
  created_by: "u1",
  created_at: "2026-11-05T06:00:00Z",
  updated_at: "2026-11-05T06:00:00Z",
  version: 3,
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

const USER_MESSAGE = {
  id: "msg-1",
  topic_id: "topic-1",
  round_id: "round-1",
  state: "delivered",
  sequence: 4,
  author_kind: "user",
  author_id: "u1",
  body_format: "markdown",
  body: "@pi 看下这张图",
  created_at: "2026-11-05T06:10:00Z",
} as unknown as Message;

function workItem(overrides: Partial<WorkItem> = {}): WorkItem {
  return {
    id: "work-1",
    workspace_id: "ws-1",
    topic_id: "topic-1",
    round_id: "round-1",
    agent_id: AGENT.id,
    source_event_key: "event-1",
    triggers: ["mention"],
    trigger_message_id: "msg-1",
    input_watermark: 4,
    origin_user_id: "u1",
    state: "pending",
    created_at: "2026-11-05T06:10:00Z",
    ...overrides,
  } as WorkItem;
}

function run(overrides: Partial<Run> = {}): Run {
  return {
    id: "run-1",
    topic_id: "topic-1",
    round_id: "round-1",
    agent_id: AGENT.id,
    work_item_id: "work-1",
    trigger: "mention",
    input_watermark: 4,
    state: "running",
    created_at: new Date(Date.now() - 8000).toISOString(),
    updated_at: new Date().toISOString(),
    attempts: [
      {
        attempt_id: "attempt-1",
        attempt_no: 1,
        state: "running",
        tool: "claude-code",
        model: "claude-sonnet-5",
        started_at: new Date(Date.now() - 6000).toISOString(),
        created_at: new Date(Date.now() - 6000).toISOString(),
        tool_calls: [{ id: "call-1", name: "Bash", status: "ok", summary: "go test", duration_ms: 900 }],
      },
    ],
    ...overrides,
  } as Run;
}

function progress(phase: WorkProgress["phase"], reasonKey: WorkProgress["reasonKey"] = "chat.wait.unknown"): WorkProgress {
  return { item: workItem(), phase, reasonKey };
}

describe("思考中的消息", () => {
  it("要回复的 Agent 发一条思考中的消息，状态与执行过程合并成一行", () => {
    const { container } = render(
      wrap(
        <PendingReplyItem
          pending={{ key: "work-1", agentId: AGENT.id, phase: "working", reasonKey: "chat.wait.unknown", runs: [run()] }}
          directory={directory}
        />,
      ),
    );

    // Header shows the agent, not an echo of the user.
    expect(screen.getByText("pi")).toBeInTheDocument();
    expect(screen.getByRole("status")).toHaveTextContent("思考中");
    // No typing-dot loader; the status word titles the run row.
    expect(container.querySelectorAll(".typing i")).toHaveLength(0);
    const pending = container.querySelector('[data-pending="work-1"]');
    const row = pending?.querySelector("[data-run]");
    expect(row).not.toBeNull();
    expect(row?.textContent).toContain("思考中");
    expect(pending?.textContent).not.toContain("执行过程");
    expect(screen.queryByRole("button", { name: "中止" })).toBeNull();
    expect(pending).not.toHaveTextContent("执行中");
  });

  it("排队与等待时把真实原因写在同一行", () => {
    render(
      wrap(
        <PendingReplyItem
          pending={{ key: "work-1", agentId: AGENT.id, phase: "waiting", reasonKey: "chat.wait.machine_offline", runs: [] }}
          directory={directory}
        />,
      ),
    );

    expect(screen.getByText("等待中 · 机器离线")).toBeInTheDocument();
    expect(screen.getByRole("status")).toHaveTextContent("等待中");
    expect(screen.getByRole("status")).not.toHaveTextContent("处理中");
  });

  it("在途运行不再挂在用户那条消息上", () => {
    const { container } = render(
      wrap(
        <MessageItem
          message={USER_MESSAGE}
          directory={directory}
          currentUserId="u1"
          runs={[run()]}
          onDownload={noop}
        />,
      ),
    );

    expect(container.querySelector("[data-run]")).toBeNull();
    expect(screen.queryByText(/处理中/)).toBeNull();
    expect(screen.queryByText(/已处理/)).toBeNull();
  });

  it("在途的归思考中，收口的失败自成一个 Agent 条目", () => {
    const failed = run({ id: "run-failed", work_item_id: "work-2", state: "failed" });
    const running = run();
    const states = [progress("working")];

    const pending = pendingReplies([running, failed], states);
    expect(pending).toHaveLength(2);
    expect(pending[0]).toMatchObject({ key: "work-1", agentId: AGENT.id, phase: "working" });
    expect(pending[0]?.runs.map((item) => item.id)).toEqual([running.id]);
    // Failure is the agent's own entry after the trigger message, not part of the trigger card.
    expect(pending[1]).toMatchObject({ key: "run:run-failed", agentId: AGENT.id, phase: "settled" });
    expect(pending[1]?.runs.map((item) => item.id)).toEqual([failed.id]);
    expect(pending[1]?.afterMessageId).toBeUndefined();
  });

  it("已中止与判断后不发言也留在 Agent 自己的卡片上，有回复的不再重复", () => {
    const cancelled = run({ id: "run-cancelled", state: "cancelled" });
    const quiet = run({ id: "run-quiet", state: "succeeded", result_outcome: "no_reply" });
    const replied = run({ id: "run-replied", state: "succeeded", result_message_id: "msg-2", result_outcome: "replied" });

    const pending = pendingReplies([cancelled, quiet, replied], []);
    expect(pending.map((item) => [item.key, item.phase])).toEqual([
      ["run:run-cancelled", "settled"],
      ["run:run-quiet", "settled"],
    ]);
  });

  it("失败已经作为 Agent 自己的消息出现时，不再另起失败卡片", () => {
    const failed = run({ id: "run-failed", state: "failed" });

    expect(pendingReplies([failed], [], new Set(["run-failed"]))).toEqual([]);
    expect(pendingReplies([failed], [], new Set())).toHaveLength(1);
  });

  it("收口的运行排在触发它的那条消息之后", () => {
    const failed = run({ id: "run-failed", state: "failed" });
    const [entry] = pendingReplies([failed], [{ ...progress("failed"), item: workItem() }]);
    expect(entry).toMatchObject({ key: "run:run-failed", phase: "settled", afterMessageId: "msg-1" });
  });

  it("运行已收口但工作项还没跟上时，不额外留一条等待", () => {
    const failed = run({ id: "run-failed", state: "failed" });
    expect(pendingReplies([failed], [progress("waiting", "chat.wait.capacity")])).toEqual([
      expect.objectContaining({ key: "run:run-failed", phase: "settled" }),
    ]);
  });

  it("没有工作项的在途运行（排期）也有位置，已结束的不算待回复", () => {
    const scheduled = run({ id: "run-scheduled", work_item_id: undefined, state: "queued" });
    const done = run({ id: "run-done", state: "succeeded" });

    const pending = pendingReplies([scheduled, done], []);
    expect(pending).toHaveLength(1);
    expect(pending[0]).toMatchObject({ agentId: AGENT.id, phase: "waiting" });
    expect(pending[0]?.key).toBe("run:run-scheduled");
  });

  it("处理完的工作项不再占位", () => {
    expect(pendingReplies([], [progress("processed"), progress("failed"), progress("cancelled")])).toEqual([]);
  });

  it("无触发消息的已停止运行按 watermark 锚定在历史位置，不再滞留最底部", () => {
    const messages: Message[] = [
      { ...USER_MESSAGE, id: "msg-7", sequence: 7, body: "历史消息", created_at: "2026-12-08T03:16:14Z" } as Message,
      { ...USER_MESSAGE, id: "msg-10", sequence: 10, body: "新的对话", created_at: "2026-12-08T06:18:38Z" } as Message,
      { ...USER_MESSAGE, id: "msg-12", sequence: 12, body: "当前提问", created_at: "2026-12-08T06:21:15Z" } as Message,
    ];
    const silentCancelledWork = workItem({
      id: "work-silent",
      trigger_message_id: undefined,
      input_watermark: 7,
      state: "cancelled",
      created_at: "2026-12-08T04:39:32Z",
    });
    const activeWork = workItem({
      id: "work-active",
      trigger_message_id: "msg-12",
      input_watermark: 12,
      state: "claimed",
      created_at: "2026-12-08T06:21:15Z",
    });
    const cancelledRun = run({
      id: "run-cancelled-silent",
      work_item_id: "work-silent",
      trigger: "direct",
      input_watermark: 7,
      state: "cancelled",
      created_at: "2026-12-08T04:39:36Z",
    });
    const activeRun = run({
      id: "run-active",
      work_item_id: "work-active",
      trigger: "direct",
      input_watermark: 12,
      state: "running",
      created_at: "2026-12-08T06:21:16Z",
    });
    const states: WorkProgress[] = [
      { item: silentCancelledWork, phase: "cancelled", reasonKey: "chat.wait.unknown" },
      { item: activeWork, phase: "working", reasonKey: "chat.wait.unknown" },
    ];

    const { container } = render(
      wrap(
        <MessageStream
          topic={TOPIC}
          messages={messages}
          workStates={states}
          runs={[activeRun, cancelledRun]}
          operations={[]}
          directory={directory}
          currentUserId="u1"
          decidingId={null}
          decideFailure={null}
          onDecide={noop}
          onOpenSubtopic={noop}
          onDownload={noop}
          onPreviewAttachment={noop}
          hasEarlier={false}
          loadingEarlier={false}
          onLoadEarlier={noop}
        />,
      ),
    );

    const orderedKeys = [...container.querySelectorAll("[data-message], [data-pending]")]
      .map((el) => el.getAttribute("data-message") ?? el.getAttribute("data-pending"));
    expect(orderedKeys).toEqual(["msg-7", "run:run-cancelled-silent", "msg-10", "msg-12", "work-active"]);
  });

  it("首条消息之前的已停止运行排在消息列表顶部，且早于活跃运行", () => {
    const firstMessage = {
      ...USER_MESSAGE,
      id: "msg-1",
      sequence: 1,
      created_at: "2026-12-08T06:00:00Z",
    } as Message;
    const cancelledEarly = run({
      id: "run-early",
      work_item_id: undefined,
      input_watermark: 0,
      state: "cancelled",
      created_at: "2026-12-08T05:00:00Z",
    });
    const activeRun = run({
      id: "run-now",
      work_item_id: undefined,
      input_watermark: 1,
      state: "running",
      created_at: "2026-12-08T06:00:01Z",
    });

    const entries = pendingReplies([activeRun, cancelledEarly], []);
    const placedWithMsg = placePendingReplies(entries, [firstMessage], { hasEarlier: false });
    expect(placedWithMsg.before.map((item) => item.key)).toEqual(["run:run-early"]);
    expect(placedWithMsg.tail.map((item) => item.key)).toEqual(["run:run-now"]);

    const placedEmpty = placePendingReplies(entries, [], { hasEarlier: false });
    expect(placedEmpty.before.map((item) => item.key)).toEqual(["run:run-early"]);
    expect(placedEmpty.tail.map((item) => item.key)).toEqual(["run:run-now"]);
  });

  it("早于当前加载窗口的已停止运行不浮到顶部或底部，搜索时不插入无关运行", () => {
    const windowMessages = [
      { ...USER_MESSAGE, id: "msg-10", sequence: 10, created_at: "2026-12-08T06:18:38Z" } as Message,
      { ...USER_MESSAGE, id: "msg-12", sequence: 12, created_at: "2026-12-08T06:21:15Z" } as Message,
    ];
    const olderCancelled = run({
      id: "run-old",
      work_item_id: undefined,
      input_watermark: 7,
      state: "cancelled",
      created_at: "2026-12-08T04:39:36Z",
    });
    const inWindowCancelled = run({
      id: "run-in-window",
      work_item_id: undefined,
      input_watermark: 10,
      state: "cancelled",
      created_at: "2026-12-08T06:19:00Z",
    });

    const entries = pendingReplies([inWindowCancelled, olderCancelled], []);
    const placedWindow = placePendingReplies(entries, windowMessages, { hasEarlier: true });
    expect(placedWindow.before).toEqual([]);
    expect(placedWindow.tail).toEqual([]);
    expect(placedWindow.after.get("msg-10")?.map((item) => item.key)).toEqual(["run:run-in-window"]);

    const placedSearch = placePendingReplies(entries, windowMessages, { hasEarlier: false, searching: true });
    expect(placedSearch.before).toEqual([]);
    expect(placedSearch.after.size).toBe(0);
    expect(placedSearch.tail).toEqual([]);
  });

  it("同一锚点下多个收口运行按创建时间正序排列", () => {
    const newer = run({
      id: "run-newer",
      work_item_id: undefined,
      input_watermark: 7,
      state: "cancelled",
      created_at: "2026-12-08T05:00:00Z",
    });
    const older = run({
      id: "run-older",
      work_item_id: undefined,
      input_watermark: 7,
      state: "cancelled",
      created_at: "2026-12-08T04:00:00Z",
    });
    const anchor = { ...USER_MESSAGE, id: "msg-7", sequence: 7, created_at: "2026-12-08T03:00:00Z" } as Message;

    const entries = pendingReplies([newer, older], []);
    const placed = placePendingReplies(entries, [anchor]);
    expect(placed.after.get("msg-7")?.map((item) => item.key)).toEqual(["run:run-older", "run:run-newer"]);
  });
});

describe("统计信息只剩图标与数值", () => {
  const succeeded = run({
    id: "run-ok",
    state: "succeeded",
    result_message_id: "msg-2",
    updated_at: new Date().toISOString(),
    attempts: [
      {
        attempt_id: "attempt-1",
        attempt_no: 1,
        state: "succeeded",
        tool: "claude-code",
        model: "claude-sonnet-5",
        started_at: new Date(Date.now() - 4000).toISOString(),
        created_at: new Date(Date.now() - 4000).toISOString(),
        duration_ms: 2800,
        tool_calls: [{ id: "call-1", name: "Bash", status: "ok", summary: "go test", duration_ms: 900 }],
      },
    ],
    usage: { input_tokens: 1200, output_tokens: 130, cache_read_tokens: 900, cache_creation_tokens: 0, completeness: "complete" },
  });

  it("成功摘要只留过程与耗时，完整说法进可访问名称", () => {
    render(
      wrap(<RunActivity run={succeeded} directory={directory} />),
    );

    const row = screen.getByRole("button", { name: /成功/ });
    expect(row).toHaveAccessibleName(/1 次工具调用/);
    expect(row).toHaveAccessibleName(/1.3k Token/);
    expect(row).not.toHaveTextContent("1.3k");
    expect(row).toHaveTextContent("2.8s");
    // No longer shows the words "success", "pi", "tool calls", or "tokens".
    expect(screen.queryByText("成功")).toBeNull();
    expect(screen.queryByText(/次工具调用/)).toBeNull();
    expect(screen.queryByText(/tokens/)).toBeNull();
    expect(screen.queryByText("pi")).toBeNull();
  });

  it("失败仍写清事实，不只靠颜色", () => {
    render(
      wrap(
        <RunActivity
          run={run({ id: "run-fail", state: "failed", failure_reason: "tool_error" })}
          directory={directory}
        />,
      ),
    );

    expect(screen.getByText("失败")).toBeInTheDocument();
  });

  it("判断后不发言的运行把结论写出来", () => {
    render(
      wrap(
        <RunActivity
          run={run({ id: "run-quiet", state: "succeeded", result_outcome: "no_reply" })}
          directory={directory}
        />,
      ),
    );

    expect(screen.getByText("判断后不发言")).toBeInTheDocument();
  });
});

describe("输入区直接粘贴附件", () => {
  it("从剪贴板取文件：文件列表与文件项两种来源都认", () => {
    const shot = new File(["png"], "shot.png", { type: "image/png" });
    expect(clipboardFiles({ files: [shot], items: [] } as unknown as DataTransfer)).toEqual([shot]);
    expect(
      clipboardFiles({
        files: [],
        items: [{ kind: "file", getAsFile: () => shot }],
      } as unknown as DataTransfer),
    ).toEqual([shot]);
    // Plain text has no file item, so keep native paste.
    expect(clipboardFiles({ files: [], items: [{ kind: "string", getAsFile: () => null }] } as unknown as DataTransfer)).toEqual([]);
    expect(clipboardFiles(null)).toEqual([]);
  });

  it("粘贴截图后交给上传，正文不插占位文字", () => {
    const onUpload = vi.fn();
    render(
      wrap(
        <Composer
          directory={directory}
          presence={new Map()}
          sending={false}
          failure={null}
          attachments={[]}
          onUpload={onUpload}
          onRemoveAttachment={noop}
          onSend={noop}
          onOpenSubtopic={noop}
        />,
      ),
    );

    const shot = new File(["png"], "shot.png", { type: "image/png" });
    const textarea = screen.getByRole("textbox");
    const event = new Event("paste", { bubbles: true, cancelable: true });
    Object.defineProperty(event, "clipboardData", {
      value: { files: [shot], items: [{ kind: "file", getAsFile: () => shot }] },
    });
    textarea.dispatchEvent(event);

    expect(onUpload).toHaveBeenCalledTimes(1);
    expect(onUpload.mock.calls[0]?.[0]).toEqual([shot]);
    expect(event.defaultPrevented).toBe(true);
  });

  it("粘贴纯文本写进正文，不按文件处理", () => {
    const onUpload = vi.fn();
    render(
      wrap(
        <Composer
          directory={directory}
          presence={new Map()}
          sending={false}
          failure={null}
          attachments={[]}
          onUpload={onUpload}
          onRemoveAttachment={noop}
          onSend={noop}
          onOpenSubtopic={noop}
        />,
      ),
    );

    const editor = screen.getByRole("textbox");
    const event = new Event("paste", { bubbles: true, cancelable: true });
    Object.defineProperty(event, "clipboardData", {
      value: { files: [], items: [{ kind: "string", getAsFile: () => null }], getData: () => "你好" },
    });
    fireEvent(editor, event);
    // Plain text is inserted as text (no external HTML) and does not trigger upload.
    expect(onUpload).not.toHaveBeenCalled();
    expect(editor.textContent).toBe("你好");
  });
});

