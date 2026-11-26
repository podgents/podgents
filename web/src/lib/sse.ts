import type { EventEnvelope } from "@contracts/event-envelope";

/**
 * SSE parsing (`text/event-stream`).
 *
 * Implements only what the contract uses: `event`, `id`, `data` and comment lines; `retry` is ignored
 * because reconnect timing is owned by the client.
 * Kept as pure functions so fixed payloads can be tested.
 */

interface RawSseEvent {
  event: string;
  id?: string;
  data: string;
}

export class SseDecoder {
  private buffer = "";
  private pendingCR = false;
  private dataLines: string[] = [];
  private eventName = "";
  private eventId: string | undefined;

  push(chunk: string): RawSseEvent[] {
    let text = chunk;
    if (this.pendingCR) {
      text = `\r${text}`;
      this.pendingCR = false;
    }
    if (text.endsWith("\r")) {
      this.pendingCR = true;
      text = text.slice(0, -1);
    }
    text = text.replace(/\r\n/g, "\n").replace(/\r/g, "\n");
    this.buffer += text;

    const events: RawSseEvent[] = [];
    let newline = this.buffer.indexOf("\n");
    while (newline !== -1) {
      const line = this.buffer.slice(0, newline);
      this.buffer = this.buffer.slice(newline + 1);
      const dispatched = this.consumeLine(line);
      if (dispatched) events.push(dispatched);
      newline = this.buffer.indexOf("\n");
    }
    return events;
  }

  /** Emits the last event even when the stream ends without a blank line. */
  flush(): RawSseEvent[] {
    const events: RawSseEvent[] = [];
    if (this.buffer.length > 0) {
      const dispatched = this.consumeLine(this.buffer);
      this.buffer = "";
      if (dispatched) events.push(dispatched);
    }
    const last = this.dispatch();
    if (last) events.push(last);
    return events;
  }

  private consumeLine(line: string): RawSseEvent | null {
    if (line === "") return this.dispatch();
    if (line.startsWith(":")) return null;

    const colon = line.indexOf(":");
    const field = colon === -1 ? line : line.slice(0, colon);
    let value = colon === -1 ? "" : line.slice(colon + 1);
    if (value.startsWith(" ")) value = value.slice(1);

    switch (field) {
      case "event":
        this.eventName = value;
        break;
      case "data":
        this.dataLines.push(value);
        break;
      case "id":
        this.eventId = value;
        break;
      default:
        // retry and unknown fields are ignored per the specification
        break;
    }
    return null;
  }

  private dispatch(): RawSseEvent | null {
    if (this.dataLines.length === 0 && this.eventName === "") return null;
    const event: RawSseEvent = {
      event: this.eventName || "message",
      data: this.dataLines.join("\n"),
    };
    if (this.eventId !== undefined) event.id = this.eventId;
    this.dataLines = [];
    this.eventName = "";
    return event;
  }
}

export type StreamFrame =
  | { kind: "event"; sequence: number; id: string; envelope: EventEnvelope }
  | { kind: "reset"; reason: string; latestSequence: number }
  | { kind: "heartbeat"; latestSequence: number };

function asRecord(value: unknown): Record<string, unknown> | null {
  return typeof value === "object" && value !== null ? (value as Record<string, unknown>) : null;
}

function sequenceOf(raw: string | undefined): number | null {
  if (!raw) return null;
  const value = Number.parseInt(raw, 10);
  return Number.isFinite(value) ? value : null;
}

/**
 * Turns a raw SSE event into a contract frame:
 * - `event`: an EventEnvelope whose `id` is the monotonic workspace cursor;
 * - `stream.reset`: the cursor is void and the page must rebuild;
 * - `heartbeat`: no business meaning and no cursor advance.
 */
export function toStreamFrame(raw: RawSseEvent): StreamFrame | null {
  if (raw.event === "heartbeat") {
    const payload = asRecord(safeJson(raw.data));
    const latest = sequenceOf(String(payload?.latest_sequence ?? ""));
    return { kind: "heartbeat", latestSequence: latest ?? 0 };
  }

  if (raw.event === "stream.reset") {
    const payload = asRecord(safeJson(raw.data));
    return {
      kind: "reset",
      reason: typeof payload?.reason === "string" ? payload.reason : "unknown",
      latestSequence: sequenceOf(String(payload?.latest_sequence ?? "")) ?? 0,
    };
  }

  if (raw.event === "event") {
    const envelope = asRecord(safeJson(raw.data));
    if (!envelope || typeof envelope.type !== "string") return null;
    const sequence = sequenceOf(raw.id) ?? sequenceOf(String(envelope.sequence ?? ""));
    if (sequence === null) return null;
    return { kind: "event", sequence, id: raw.id ?? String(sequence), envelope: envelope as unknown as EventEnvelope };
  }

  return null;
}

function safeJson(raw: string): unknown {
  try {
    return JSON.parse(raw);
  } catch {
    return null;
  }
}

/** `after_sequence` for reconnects, carrying the last received sequence. */
export function streamUrl(baseUrl: string, workspaceId: string, afterSequence: number): string {
  const trimmed = baseUrl.replace(/\/+$/, "");
  const params = new URLSearchParams({ after_sequence: String(afterSequence) });
  return `${trimmed}/api/v1/workspaces/${encodeURIComponent(workspaceId)}/events/stream?${params.toString()}`;
}
