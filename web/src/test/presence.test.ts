import { describe, expect, it } from "vitest";

import type { EventEnvelope } from "@contracts/event-envelope";
import {
  deriveMessages,
  derivePresence,
  deriveRound,
  PRESENCE_PRIORITY,
  PRESENCE_RULES,
  transitionFor,
} from "@/lib/presence";

const WS = "8f1c0e62-3f4f-4f6b-9f2e-4d0a6b7c8d90";
const TOPIC = "5b0f2f4e-9f3a-4c2b-8d6a-1c2b3d4e5f60";

interface EventInit {
  type: string;
  sequence: number;
  subject?: Record<string, string>;
  payload?: Record<string, unknown>;
}

function event({ type, sequence, subject = {}, payload = {} }: EventInit): EventEnvelope {
  return {
    event_id: `evt-${sequence}`,
    type,
    schema_version: "v1",
    workspace_id: WS,
    sequence,
    occurred_at: "2026-11-03T06:00:00Z",
    source: { kind: "daemon", id: "daemon-1" },
    subject: { topic_id: TOPIC, ...subject },
    causality: { trace_id: "trace-1" },
    versions: {},
    payload,
  } as unknown as EventEnvelope;
}

const AGENT = "a0000000-0000-4000-8000-00000000000a";
const AGENT_B = "a0000000-0000-4000-8000-00000000000b";
const RUN = "f0000000-0000-4000-8000-00000000000a";

describe("在场状态推导", () => {
  it("等待中 → 思考中 → 处理中 → 说完了，按事件顺序推进", () => {
    const events = [
      event({ type: "run.queued", sequence: 1, subject: { run_id: RUN, agent_id: AGENT }, payload: { reason: "capacity" } }),
      event({ type: "run.started", sequence: 2, subject: { run_id: RUN, agent_id: AGENT } }),
      event({ type: "run.progress", sequence: 3, subject: { run_id: RUN }, payload: { phase: "thinking" } }),
      event({ type: "run.progress", sequence: 4, subject: { run_id: RUN }, payload: { phase: "tool_call", tool_name: "Bash" } }),
      event({ type: "run.succeeded", sequence: 5, subject: { run_id: RUN }, payload: { attempt_id: "b1", duration_ms: 10, result_message_id: "m-1" } }),
    ];

    const snapshot = derivePresence(events);
    expect(snapshot.agents.get(AGENT)?.state).toBe("done");
    expect(snapshot.agents.get(AGENT)?.eventType).toBe("run.succeeded");
  });

  it("补读窗口缺 agent_id 时用 run_id 关联，不产出无主状态", () => {
    const events = [
      event({ type: "run.started", sequence: 1, subject: { run_id: RUN, agent_id: AGENT } }),
      // run.progress / run.succeeded have no agent_id in subject
      event({ type: "run.progress", sequence: 2, subject: { run_id: RUN }, payload: { phase: "tool_call" } }),
      event({ type: "run.succeeded", sequence: 3, subject: { run_id: RUN }, payload: { attempt_id: "b1", duration_ms: 1, result_message_id: "m-1" } }),
    ];

    expect(derivePresence(events).agents.get(AGENT)?.state).toBe("done");
  });

  it("关联不在窗口内时不猜：不产出在场状态", () => {
    const events = [event({ type: "run.progress", sequence: 9, subject: { run_id: "unknown-run" }, payload: { phase: "tool_call" } })];
    expect(derivePresence(events).agents.size).toBe(0);
  });

  it("run.succeeded 恒为 outcome=replied → 说完了；不发言用 run.no_reply", () => {
    const succeeded = [
      event({ type: "run.started", sequence: 1, subject: { run_id: RUN, agent_id: AGENT } }),
      event({ type: "run.succeeded", sequence: 2, subject: { run_id: RUN }, payload: { attempt_id: "b1", duration_ms: 1 } }),
    ];
    expect(derivePresence(succeeded).agents.get(AGENT)?.state).toBe("done");

    const noReply = [
      event({ type: "run.started", sequence: 1, subject: { run_id: RUN, agent_id: AGENT } }),
      event({ type: "run.no_reply", sequence: 2, subject: { run_id: RUN }, payload: { watermark: 1 } }),
    ];
    expect(derivePresence(noReply).agents.get(AGENT)?.state).toBe("silent");
  });

  it("结构化 enter_on：只有工具调用阶段才算处理中", () => {
    expect(transitionFor(event({ type: "run.progress", sequence: 1, payload: { phase: "thinking" } }))?.state).toBe("thinking");
    expect(transitionFor(event({ type: "run.progress", sequence: 2, payload: { phase: "tool_result" } }))?.state).toBe("working");
    expect(transitionFor(event({ type: "run.progress", sequence: 3, payload: { phase: "finalizing" } }))).toBeNull();
  });

  it("优先级直接取自契约，不维护第二套规则", async () => {
    const map = (await import("@contracts-json/animation/v1/presence-map.json")).default as {
      priority: string[];
      rules: { state: string; enter_on: unknown[] }[];
    };
    expect(Object.keys(PRESENCE_PRIORITY)).toEqual(map.priority);
    for (const rule of map.rules) {
      const current = PRESENCE_RULES[rule.state as keyof typeof PRESENCE_RULES];
      expect(current.enterOn).toEqual(rule.enter_on);
    }
  });

  it("message.processed 按 reply 区分说完了 / 暂无补充", () => {
    const replied = [event({ type: "message.processed", sequence: 1, subject: { message_id: "m-1", agent_id: AGENT }, payload: { watermark: 1, reply: true } })];
    const silent = [event({ type: "message.processed", sequence: 1, subject: { message_id: "m-2", agent_id: AGENT_B }, payload: { watermark: 1, reply: false } })];

    expect(derivePresence(replied).agents.get(AGENT)?.state).toBe("done");
    expect(derivePresence(silent).agents.get(AGENT_B)?.state).toBe("silent");
  });

  it("失败与结果不明都进入异常，后续新执行可覆盖", () => {
    const events = [
      event({ type: "run.started", sequence: 1, subject: { run_id: RUN, agent_id: AGENT } }),
      event({ type: "run.failed", sequence: 2, subject: { run_id: RUN }, payload: { attempt_id: "b1", code: "timeout", failure_stage: "tool", retryable: true } }),
    ];
    expect(derivePresence(events).agents.get(AGENT)?.state).toBe("error");

    const recovered = [...events, event({ type: "run.started", sequence: 3, subject: { run_id: "f2", agent_id: AGENT } })];
    expect(derivePresence(recovered).agents.get(AGENT)?.state).toBe("thinking");
  });

  it("优先级与契约一致：idle < waiting < thinking < working < silent < done < error", () => {
    expect(PRESENCE_PRIORITY).toEqual({ idle: 0, waiting: 1, thinking: 2, working: 3, silent: 4, done: 5, error: 6 });
  });

  it("七个状态都有文案键、角标与动效 id", () => {
    const states = Object.keys(PRESENCE_RULES);
    expect(states).toHaveLength(7);
    for (const state of states) {
      const rule = PRESENCE_RULES[state as keyof typeof PRESENCE_RULES];
      expect(rule.labelKey).toMatch(/^agent\.presence\./);
      expect(rule.iconKey.length).toBeGreaterThan(0);
      expect(rule.animationId).toMatch(/^gent\./);
    }
  });

  it("非在场事件不产生迁移", () => {
    expect(transitionFor(event({ type: "release.finished", sequence: 1 }))).toBeNull();
  });
});

describe("轮次推导", () => {
  it("round.opened → open，round.ended → ended，round.silent 只置静默", () => {
    const opened = deriveRound([event({ type: "round.opened", sequence: 1, subject: { round_id: "r-1" }, payload: { mode: "directed", trigger_message_id: "m-1" } })]);
    expect(opened).toMatchObject({ roundId: "r-1", mode: "directed", status: "open", silent: false });

    const silent = deriveRound([
      event({ type: "round.opened", sequence: 1, subject: { round_id: "r-1" }, payload: { mode: "free", trigger_message_id: "m-1" } }),
      event({ type: "round.silent", sequence: 2, subject: { round_id: "r-1" }, payload: { watermark: 3 } }),
    ]);
    expect(silent).toMatchObject({ status: "open", silent: true });

    const ended = deriveRound([
      event({ type: "round.opened", sequence: 1, subject: { round_id: "r-1" }, payload: { mode: "free", trigger_message_id: "m-1" } }),
      event({ type: "round.ended", sequence: 2, subject: { round_id: "r-1" }, payload: { ended_by: "u-1", in_flight: 1, cancelled_free_replies: 2 } }),
    ]);
    expect(ended?.status).toBe("ended");
  });
});

describe("消息状态推导", () => {
  it("pending → delivered → processed；交付不等于完成", () => {
    const id = "m-1";
    const pending = deriveMessages([event({ type: "message.created", sequence: 1, subject: { message_id: id }, payload: { kind: "user", author_id: "u", body_format: "markdown", visible_to: "participants" } })]);
    expect(pending.get(id)?.status).toBe("pending");

    const delivered = deriveMessages([
      event({ type: "message.created", sequence: 1, subject: { message_id: id }, payload: { kind: "user", author_id: "u", body_format: "markdown", visible_to: "participants" } }),
      event({ type: "message.delivered", sequence: 2, subject: { message_id: id, agent_id: AGENT }, payload: { status: "delivered" } }),
    ]);
    expect(delivered.get(id)).toMatchObject({ status: "delivered", agentId: AGENT });

    const processed = deriveMessages([
      event({ type: "message.delivered", sequence: 2, subject: { message_id: id, agent_id: AGENT }, payload: { status: "delivered" } }),
      event({ type: "message.processed", sequence: 3, subject: { message_id: id, agent_id: AGENT }, payload: { watermark: 7, reply: true } }),
    ]);
    expect(processed.get(id)).toMatchObject({ status: "processed", replied: true });
  });

  it("交付失败回到待处理", () => {
    const id = "m-2";
    const failed = deriveMessages([
      event({ type: "message.created", sequence: 1, subject: { message_id: id }, payload: { kind: "user", author_id: "u", body_format: "markdown", visible_to: "participants" } }),
      event({ type: "message.failed", sequence: 2, subject: { message_id: id }, payload: { code: "machine_offline", retryable: true } }),
    ]);
    expect(failed.get(id)?.status).toBe("pending");
  });
});
