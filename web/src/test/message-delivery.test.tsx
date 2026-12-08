import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";

import { Composer } from "@/components/topics/Composer";
import { MessageItem } from "@/components/topics/MessageItem";
import { deriveMessageDeliveries, interruptibleActiveRuns } from "@/components/topics/messageDelivery";
import type { Directory } from "@/components/topics/directory";
import type { Agent, Machine } from "@/lib/catalog";
import type { Message, Run, Topic, WorkItem } from "@/lib/conversation";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";

const AGENT_NON_APPEND = "agent-cursor";
const AGENT_APPEND = "agent-agy";
const MACHINE_ID = "machine-1";
const USER_ID = "user-1";

const machines: Machine[] = [
  {
    id: MACHINE_ID,
    name: "dev-mac",
    daemon_state: "online",
    capacity: 2,
    tools: [
      {
        tool: "cursor",
        installed: true,
        capabilities: [{ name: "append_input", status: "unsupported" }],
      },
      {
        tool: "antigravity",
        installed: true,
        capabilities: [{ name: "append_input", status: "supported" }],
      },
    ],
  } as unknown as Machine,
];

const agents: Agent[] = [
  {
    id: AGENT_NON_APPEND,
    name: "CursorBot",
    machine_id: MACHINE_ID,
    tool: "cursor",
    enabled: true,
  } as Agent,
  {
    id: AGENT_APPEND,
    name: "AgyBot",
    machine_id: MACHINE_ID,
    tool: "antigravity",
    enabled: true,
  } as Agent,
];

function makeMessage(overrides: Partial<Message> = {}): Message {
  return {
    id: "msg-2",
    topic_id: "topic-1",
    sequence: 2,
    state: "pending",
    author_kind: "user",
    author_id: USER_ID,
    body_format: "markdown",
    body: "Follow-up instruction",
    created_at: "2026-12-08T08:00:00Z",
    ...overrides,
  };
}

function makeWork(overrides: Partial<WorkItem> = {}): WorkItem {
  return {
    id: "work-2",
    workspace_id: "ws-1",
    topic_id: "topic-1",
    round_id: "round-1",
    agent_id: AGENT_NON_APPEND,
    source_event_key: "msg:2",
    triggers: ["mention"],
    trigger_message_id: "msg-2",
    input_watermark: 2,
    origin_user_id: USER_ID,
    state: "pending",
    created_at: "2026-12-08T08:00:00Z",
    ...overrides,
  };
}

function makeRun(overrides: Partial<Run> = {}): Run {
  return {
    id: "run-1",
    topic_id: "topic-1",
    agent_id: AGENT_NON_APPEND,
    machine_id: MACHINE_ID,
    state: "running",
    input_watermark: 1,
    created_at: "2026-12-08T07:59:00Z",
    updated_at: "2026-12-08T07:59:00Z",
    attempts: [
      {
        attempt_id: "att-1",
        attempt_no: 1,
        state: "running",
        machine_id: MACHINE_ID,
        tool: "cursor",
        tool_call_count: 0,
        created_at: "2026-12-08T07:59:00Z",
      },
    ],
    inputs: [],
    ...overrides,
  } as Run;
}

const directory: Directory = {
  participants: [
    { kind: "user", id: USER_ID, name: "Owner", role: "owner", who: null },
    { kind: "agent", id: AGENT_NON_APPEND, name: "CursorBot", role: "member", who: null },
  ],
  get: (kind, id) => ({
    kind,
    id,
    name: kind === "agent" ? "CursorBot" : "Owner",
    role: kind === "user" ? "owner" : "member",
    who: null,
  }),
  resolveMention: () => null,
};

describe("messageDelivery", () => {
  it("marks unread queued message on non-appendable runtime as queued with interrupt and withdraw actions", () => {
    const msg = makeMessage();
    const run = makeRun({
      inputs: [
        {
          id: "in-1",
          message_id: msg.id,
          watermark: 2,
          mode: "queued",
          state: "delivered",
          created_at: "2026-12-08T08:00:01Z",
        },
      ],
    });
    const deliveries = deriveMessageDeliveries([msg], [makeWork()], [run], agents, machines, USER_ID);
    expect(deliveries.get(msg.id)).toEqual({
      status: "queued",
      canWithdraw: true,
      blockingRunIds: ["run-1"],
    });
  });

  it("marks consumed mid-run append as appended without withdraw action", () => {
    const msg = makeMessage();
    const run = makeRun({
      agent_id: AGENT_APPEND,
      attempts: [
        {
          attempt_id: "att-2",
          attempt_no: 1,
          state: "running",
          machine_id: MACHINE_ID,
          tool: "antigravity",
          tool_call_count: 0,
          created_at: "2026-12-08T07:59:00Z",
        },
      ],
      inputs: [
        {
          id: "in-2",
          message_id: msg.id,
          watermark: 2,
          mode: "appended",
          state: "consumed",
          created_at: "2026-12-08T08:00:01Z",
          consumed_at: "2026-12-08T08:00:02Z",
        },
      ],
    });
    const work = makeWork({ agent_id: AGENT_APPEND, state: "completed", outcome: "replied" });
    const deliveries = deriveMessageDeliveries([msg], [work], [run], agents, machines, USER_ID);
    expect(deliveries.get(msg.id)).toEqual({
      status: "appended",
      canWithdraw: false,
      blockingRunIds: [],
    });
  });

  it("identifies interruptible active runs only for non-appendable targeted agents", () => {
    const topic = { id: "topic-1", mode: "directed" } as Topic;
    const cursorRun = makeRun();
    const agyRun = makeRun({
      id: "run-agy",
      agent_id: AGENT_APPEND,
      attempts: [
        {
          attempt_id: "att-agy",
          attempt_no: 1,
          state: "running",
          machine_id: MACHINE_ID,
          tool: "antigravity",
          tool_call_count: 0,
          created_at: "2026-12-08T07:59:00Z",
        },
      ],
    });

    expect(interruptibleActiveRuns(topic, [cursorRun, agyRun], agents, machines, [AGENT_NON_APPEND])).toHaveLength(1);
    expect(interruptibleActiveRuns(topic, [cursorRun, agyRun], agents, machines, [AGENT_APPEND])).toHaveLength(0);
    expect(interruptibleActiveRuns({ id: "topic-1", mode: "free" } as Topic, [cursorRun, agyRun], agents, machines, [])).toEqual([cursorRun]);
    const waitingCursorRun = makeRun({ id: "run-waiting", state: "waiting" });
    expect(
      interruptibleActiveRuns(topic, [waitingCursorRun], agents, machines, [AGENT_NON_APPEND]),
    ).toEqual([waitingCursorRun]);
    const waitingDeliveries = deriveMessageDeliveries(
      [makeMessage()],
      [makeWork()],
      [waitingCursorRun],
      agents,
      machines,
      USER_ID,
    );
    expect(waitingDeliveries.get("msg-2")).toEqual({
      status: "queued",
      canWithdraw: true,
      blockingRunIds: ["run-waiting"],
    });
    expect(
      interruptibleActiveRuns(
        { id: "topic-1", mode: "free" } as Topic,
        [{ ...cursorRun, cancel_requested_at: "2026-12-08T08:00:00Z" }],
        agents,
        machines,
        [],
      ),
    ).toHaveLength(0);
  });

  it("renders delivery status and invokes interrupt and withdraw callbacks on MessageItem", () => {
    const onInterrupt = vi.fn();
    const onWithdraw = vi.fn();
    const msg = makeMessage();

    render(
      <I18nProvider preferred="zh-CN">
        <PreferencesProvider>
          <MessageItem
            message={msg}
            directory={directory}
            currentUserId={USER_ID}
            runs={[]}
            onDownload={vi.fn()}
            delivery={{ status: "queued", canWithdraw: true, blockingRunIds: ["run-1"] }}
            onInterruptForMessage={onInterrupt}
            onWithdraw={onWithdraw}
          />
        </PreferencesProvider>
      </I18nProvider>,
    );

    expect(screen.getByText("待下一轮")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "立刻插入" }));
    expect(onInterrupt).toHaveBeenCalledWith(["run-1"]);

    fireEvent.click(screen.getByRole("button", { name: "撤销" }));
    expect(onWithdraw).toHaveBeenCalledWith(msg);
  });

  it("offers Interrupt & send in Composer when targeting an active non-appendable run", async () => {
    const onSend = vi.fn().mockResolvedValue(true);

    render(
      <I18nProvider preferred="zh-CN">
        <PreferencesProvider>
          <Composer
            directory={directory}
            presence={new Map()}
            sending={false}
            failure={null}
            activeRuns={1}
            onStop={vi.fn()}
            attachments={[]}
            onUpload={vi.fn()}
            onRemoveAttachment={vi.fn()}
            onSend={onSend}
            canInterrupt={() => true}
            restoreDraftRequest={{ text: "先停下来改这个", seq: 1 }}
            onOpenSubtopic={vi.fn()}
          />
        </PreferencesProvider>
      </I18nProvider>,
    );

    const interruptBtn = await screen.findByRole("button", { name: "打断并发送" });
    fireEvent.click(interruptBtn);

    await waitFor(() => {
      expect(onSend).toHaveBeenCalledWith("先停下来改这个", [], "interrupt");
    });
  });
});
