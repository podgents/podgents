import { describe, expect, it } from "vitest";

import { SseDecoder, streamUrl, toStreamFrame } from "@/lib/sse";

const ENVELOPE = {
  event_id: "e-1",
  type: "run.progress",
  schema_version: "v1",
  workspace_id: "ws-1",
  sequence: 7,
  occurred_at: "2026-11-03T06:00:00Z",
  source: { kind: "daemon", id: "daemon-1" },
  subject: { topic_id: "t-1" },
  causality: { trace_id: "trace-1" },
  versions: {},
  payload: { phase: "tool_call" },
};

describe("SSE 解析", () => {
  it("按空行切分事件，并保留 id 与 data", () => {
    const decoder = new SseDecoder();
    const events = decoder.push(`event: event\nid: 7\ndata: ${JSON.stringify(ENVELOPE)}\n\n`);
    expect(events).toHaveLength(1);
    expect(events[0]).toMatchObject({ event: "event", id: "7" });
  });

  it("跨 chunk 到达的半条事件不会提前触发", () => {
    const decoder = new SseDecoder();
    const payload = `event: heartbeat\ndata: {"latest_sequence":42}\n\n`;
    const split = 20;

    expect(decoder.push(payload.slice(0, split))).toHaveLength(0);
    const events = decoder.push(payload.slice(split));
    expect(events).toHaveLength(1);
    expect(toStreamFrame(events[0]!)).toEqual({ kind: "heartbeat", latestSequence: 42 });
  });

  it("兼容 CRLF 与注释行", () => {
    const decoder = new SseDecoder();
    const events = decoder.push(`: keep-alive\r\nevent: heartbeat\r\ndata: {"latest_sequence":9}\r\n\r\n`);
    expect(events).toHaveLength(1);
    expect(toStreamFrame(events[0]!)).toEqual({ kind: "heartbeat", latestSequence: 9 });
  });

  it("多行 data 按换行拼接", () => {
    const decoder = new SseDecoder();
    const events = decoder.push(`event: heartbeat\ndata: {"latest_sequence":\ndata: 11}\n\n`);
    expect(toStreamFrame(events[0]!)).toEqual({ kind: "heartbeat", latestSequence: 11 });
  });

  it("event 帧转成带 sequence 的信封，sequence 以 id 为准", () => {
    const decoder = new SseDecoder();
    const events = decoder.push(`event: event\nid: 7\ndata: ${JSON.stringify(ENVELOPE)}\n\n`);
    const frame = toStreamFrame(events[0]!);
    expect(frame).toMatchObject({ kind: "event", sequence: 7, id: "7" });
    if (frame?.kind === "event") expect(frame.envelope.type).toBe("run.progress");
  });

  it("stream.reset 带出原因与最新游标", () => {
    const decoder = new SseDecoder();
    const events = decoder.push(`event: stream.reset\ndata: {"reason":"cursor_expired","latest_sequence":88}\n\n`);
    expect(toStreamFrame(events[0]!)).toEqual({ kind: "reset", reason: "cursor_expired", latestSequence: 88 });
  });

  it("无法识别的帧与损坏的 JSON 被忽略，不抛异常", () => {
    const decoder = new SseDecoder();
    const events = decoder.push(`event: event\ndata: not-json\n\nevent: unknown-frame\ndata: {}\n\n`);
    expect(events.map((raw) => toStreamFrame(raw))).toEqual([null, null]);
  });

  it("续传 URL 使用 after_sequence 且不重复斜杠", () => {
    expect(streamUrl("http://localhost:8080/", "ws-1", 12)).toBe(
      "http://localhost:8080/api/v1/workspaces/ws-1/events/stream?after_sequence=12",
    );
    expect(streamUrl("", "ws-1", 0)).toBe("/api/v1/workspaces/ws-1/events/stream?after_sequence=0");
  });
});
