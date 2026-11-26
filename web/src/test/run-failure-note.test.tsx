import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";

import { MessageStream } from "@/components/topics/MessageStream";
import { buildDirectory } from "@/components/topics/directory";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";
import type { Agent } from "@/lib/catalog";
import type { Message, Run, Topic } from "@/lib/conversation";

vi.mock("@/lib/conversation", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/conversation")>();
  return {
    ...actual,
    listRunLogs: vi.fn(async () => ({ items: [], last_id: 0, has_more: false })),
    streamRunLogs: vi.fn(async () => undefined),
  };
});

const noop = () => undefined;

function topic(): Topic {
  return {
    id: "topic",
    workspace_id: "ws",
    title: "运行出错",
    visibility: "public",
    status: "in_progress",
    mode: "free",
    owner: { kind: "user", id: "user" },
    participants: [
      { kind: "user", id: "user", name: "陈鹏", role: "owner" },
      { kind: "agent", id: "agent", name: "pi", role: "member" },
    ],
    subtopics: [],
    watermark: 2,
    pending_work: 0,
    created_by: "user",
    created_at: "2026-11-11T06:00:00Z",
    updated_at: "2026-11-11T06:00:00Z",
    version: 1,
  } as unknown as Topic;
}

function note(patch: Record<string, unknown>, id = "m1"): Message {
  return {
    id,
    topic_id: "topic",
    state: "processed",
    sequence: 1,
    author_kind: "agent",
    author_id: "agent",
    body_format: "markdown",
    body: "pi 执行出错。",
    created_at: "2026-11-11T06:00:00Z",
    meta: {
      type: "run_failed",
      run_id: "run-1",
      agent_id: "agent",
      outcome: "failed",
      failure_stage: "tool",
      failure_reason: "tool_timeout",
      can_retry: true,
      ...patch,
    },
  } as unknown as Message;
}

function run(state: Run["state"]): Run {
  return {
    id: "run-1",
    topic_id: "topic",
    agent_id: "agent",
    trigger: "free",
    input_watermark: 1,
    state,
    attempts: [],
    created_at: "2026-11-11T06:00:00Z",
    updated_at: "2026-11-11T06:01:00Z",
  } as Run;
}

function agent(enabled: boolean): Agent {
  return { id: "agent", name: "pi", enabled } as unknown as Agent;
}

function renderNote(
  message: Message,
  runs: Run[] = [],
  onRetryRun = vi.fn(),
  earlier: Message[] = [],
  agents: Agent[] = [],
) {
  const model = topic();
  return render(
    <I18nProvider available={["zh-CN", "en"]} preferred="en">
      <PreferencesProvider>
        <MessageStream
          topic={model}
          messages={[...earlier, message]}
          workStates={[]}
          runs={runs}
          operations={[]}
          directory={buildDirectory(model, [], agents)}
          currentUserId="user"
          decidingId={null}
          decideFailure={null}
          onDecide={noop}
          onRetryRun={onRetryRun}
          retryingRunId={null}
          onOpenSubtopic={noop}
          onDownload={noop}
          onPreviewAttachment={noop}
          hasEarlier={false}
          loadingEarlier={false}
          onLoadEarlier={noop}
        />
      </PreferencesProvider>
    </I18nProvider>,
  );
}

describe("run failure note", () => {
  it("names the agent, states the reason and retries the run", () => {
    const onRetryRun = vi.fn();
    renderNote(note({}), [], onRetryRun);

    expect(screen.getByText("Run failed · The tool timed out")).toBeTruthy();

    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    expect(onRetryRun).toHaveBeenCalledWith("run-1");
  });

  it("shows an interrupted run without a retry entry when the agent cannot run", () => {
    renderNote(note({ outcome: "unknown", failure_reason: "machine_offline", can_retry: false }));

    expect(screen.getByText("Run interrupted; result unverified · The machine running it went offline")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Retry" })).toBeNull();
  });

  it("warns that an unverified result may repeat side effects", () => {
    renderNote(note({ outcome: "unknown", failure_reason: "machine_offline" }), [run("unknown")]);

    expect(screen.getByText(/may repeat actions that already happened/)).toBeTruthy();
  });

  it("drops the retry entry once the run is queued again", () => {
    renderNote(note({}), [run("queued")]);

    expect(screen.queryByRole("button", { name: "Retry" })).toBeNull();
  });

  it("offers the retry entry only on the newest failure note of a run", () => {
    renderNote(note({}, "m2"), [run("failed")], vi.fn(), [note({}, "m1")]);

    expect(screen.getAllByRole("button", { name: "Retry" })).toHaveLength(1);
  });

  it("offers retry again when the run currently failed, even if the note was written without it", () => {
    const onRetryRun = vi.fn();
    renderNote(note({ can_retry: false }), [run("failed")], onRetryRun, [], [agent(true)]);

    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    expect(onRetryRun).toHaveBeenCalledWith("run-1");
  });

  it("hides the retry entry while the Agent is disabled", () => {
    renderNote(note({}), [run("failed")], vi.fn(), [], [agent(false)]);

    expect(screen.queryByRole("button", { name: "Retry" })).toBeNull();
  });

  it("shows the last activity detail for idle hang failures while keeping retry", () => {
    const onRetryRun = vi.fn();
    renderNote(
      note({
        failure_reason: "tool_idle_timeout",
        failure_detail: "疑似命令挂死，最后输出于 2026-11-20 14:35:10",
        can_retry: true,
      }),
      [run("failed")],
      onRetryRun,
    );

    expect(screen.getByText("Run failed · Command may have hung, last output at 2026-11-20 14:35:10")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    expect(onRetryRun).toHaveBeenCalledWith("run-1");
  });
});
