import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";

import { Composer } from "@/components/topics/Composer";
import { PendingReplyItem } from "@/components/topics/PendingReplyItem";
import { RunActivity } from "@/components/topics/RunActivity";
import { buildDirectory } from "@/components/topics/directory";
import type { PendingReply } from "@/components/topics/pendingReplies";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";
import type { Agent } from "@/lib/catalog";
import { cancelRun, type Run, type Topic } from "@/lib/conversation";
import { setEditorText, typeInto } from "./editor";

vi.mock("@/lib/conversation", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/conversation")>();
  return {
    ...actual,
    listRunLogs: vi.fn(async () => ({ items: [], last_id: 0, has_more: false })),
    streamRunLogs: vi.fn(async () => undefined),
  };
});

/**
 * Interrupt entry points:
 *
 * - Runs on the conversation page can be stopped in place from the run card footer or the composer; both abort the same run.
 * - The primary action is stop when input is empty and send when input has content (messages still queue).
 * - Runs with a requested cancel show "stopping…" and are not resubmitted.
 */

const TOPIC = {
  id: "topic-1",
  workspace_id: "ws-1",
  title: "打断",
  visibility: "public",
  mode: "directed",
  status: "in_progress",
  owner: { kind: "user", id: "u1" },
  participants: [
    { kind: "user", id: "u1", name: "陈鹏", role: "owner" },
    { kind: "agent", id: "agent-1", name: "pi", role: "member" },
  ],
  subtopics: [],
  watermark: 2,
  pending_work: 1,
  version: 3,
} as unknown as Topic;

const AGENT = { id: "agent-1", name: "pi" } as unknown as Agent;
const directory = buildDirectory(TOPIC, [], [AGENT]);

function wrap(node: React.ReactNode) {
  window.localStorage.setItem("podgents.locale", "zh-CN");
  return (
    <PreferencesProvider>
      <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
        {node}
      </I18nProvider>
    </PreferencesProvider>
  );
}

function composer(overrides: Partial<Parameters<typeof Composer>[0]> = {}) {
  return (
    <Composer
      directory={directory}
      presence={new Map()}
      sending={false}
      failure={null}
      attachments={[]}
          onUpload={async () => undefined}
          onRemoveAttachment={() => undefined}
      onSend={() => undefined}
      onOpenSubtopic={() => undefined}
      {...overrides}
    />
  );
}

function run(overrides: Partial<Run> = {}): Run {
  return {
    id: "run-1",
    topic_id: "topic-1",
    agent_id: AGENT.id,
    work_item_id: "work-1",
    trigger: "mention",
    input_watermark: 2,
    state: "running",
    created_at: new Date(Date.now() - 5_000).toISOString(),
    updated_at: new Date().toISOString(),
    attempts: [],
    ...overrides,
  } as Run;
}

describe("输入区的停止键", () => {
  it("Agent 在跑且输入为空时，发送键就地变成停止键", () => {
    const onStop = vi.fn();
    render(wrap(composer({ activeRuns: 1, onStop })));

    const stop = screen.getByRole("button", { name: "停止执行" });
    expect(screen.queryByRole("button", { name: "发送" })).toBeNull();

    fireEvent.click(stop);
    expect(onStop).toHaveBeenCalledTimes(1);
  });

  it("有内容时仍是发送，清空后回到停止", () => {
    render(wrap(composer({ activeRuns: 1, onStop: () => undefined })));

    const editor = screen.getByRole("textbox");
    typeInto(editor, "补充一句");
    expect(screen.getByRole("button", { name: "发送" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "停止执行" })).toBeNull();

    setEditorText(editor, "");
    expect(screen.getByRole("button", { name: "停止执行" })).toBeInTheDocument();
  });

  it("没有在跑的运行时不出现停止键", () => {
    render(wrap(composer({ activeRuns: 0, onStop: () => undefined })));
    expect(screen.queryByRole("button", { name: "停止执行" })).toBeNull();
  });

  it("多个 Agent 同时在跑时写明停止全部", () => {
    render(wrap(composer({ activeRuns: 2, onStop: () => undefined })));
    expect(screen.getByRole("button", { name: "停止全部执行" })).toBeInTheDocument();
  });

  it("中止请求发出后停止键仍可再点：执行端超时未回报时由页面按收口再提交", () => {
    const onStop = vi.fn();
    render(wrap(composer({ activeRuns: 1, onStop })));
    const stop = screen.getByRole("button", { name: "停止执行" });
    fireEvent.click(stop);
    fireEvent.click(screen.getByRole("button", { name: "停止执行" }));
    expect(onStop).toHaveBeenCalledTimes(2);
  });
});

describe("执行卡行尾的停止键", () => {
  it("执行中的运行可以就地停下", () => {
    const onStop = vi.fn();
    render(wrap(<RunActivity run={run()} directory={directory} onStop={onStop} />));

    fireEvent.click(screen.getByRole("button", { name: "停止这次执行" }));
    expect(onStop).toHaveBeenCalledTimes(1);
  });

  it("已请求停止：状态行写正在停止，停止键仍留着再提交", () => {
    const onStop = vi.fn();
    render(
      wrap(
        <RunActivity
          run={run({ cancel_requested_at: new Date().toISOString() })}
          directory={directory}
          onStop={onStop}
        />,
      ),
    );

    expect(screen.getByText("正在停止…")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "停止这次执行" }));
    expect(onStop).toHaveBeenCalledTimes(1);
  });

  it("结束的运行不再有停止键", () => {
    render(
      wrap(
        <RunActivity
          run={run({ state: "cancelled", cancel_requested_at: new Date().toISOString() })}
          directory={directory}
          onStop={() => undefined}
        />,
      ),
    );
    expect(screen.queryByRole("button", { name: "停止这次执行" })).toBeNull();
  });

  it("待回复消息把停止动作原样交给执行卡", () => {
    const onStopRun = vi.fn();
    const pending: PendingReply = {
      key: "work-1",
      agentId: AGENT.id,
      phase: "working",
      reasonKey: "chat.wait.unknown",
      runs: [run()],
    };
    render(wrap(<PendingReplyItem pending={pending} directory={directory} config={undefined} onStopRun={onStopRun} />));

    fireEvent.click(screen.getByRole("button", { name: "停止这次执行" }));
    expect(onStopRun).toHaveBeenCalledWith(expect.objectContaining({ id: "run-1" }));
  });
});

describe("中止请求", () => {
  it("按运行发起中止，带幂等键，不猜空间与话题", async () => {
    const calls: { url: string; init: RequestInit }[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        calls.push({ url: String(input), init: init ?? {} });
        return new Response(JSON.stringify({ run: { id: "run-1" }, settled: false }), {
          status: 200,
          headers: { "Content-Type": "application/json" },
        });
      }),
    );

    const result = await cancelRun({ baseUrl: "https://t.example", workspaceId: "ws-1", token: "t" }, "run-1");

    expect(calls[0]?.url).toBe("https://t.example/api/v1/workspaces/ws-1/runs/run-1/cancel");
    expect(calls[0]?.init.method).toBe("POST");
    expect((calls[0]?.init.headers as Record<string, string>)["Idempotency-Key"]).toBeTruthy();
    expect(result.settled).toBe(false);
    vi.unstubAllGlobals();
  });
});
