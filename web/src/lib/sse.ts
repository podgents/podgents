import type { EventEnvelope } from "@contracts/event-envelope";

interface RawSseEvent { event: string; id?: string; data: string }

export class SseDecoder {
  private buffer = "";
  private pendingCR = false;
  private dataLines: string[] = [];
  private eventName = "";
  private eventId: string | undefined;

  push(chunk: string): RawSseEvent[] {
    let text = this.pendingCR ? `\r${chunk}` : chunk;
    this.pendingCR = text.endsWith("\r");
    if (this.pendingCR) text = text.slice(0, -1);
    this.buffer += text.replace(/\r\n?/g, "\n");
    const events: RawSseEvent[] = [];
    for (let nl = this.buffer.indexOf("\n"); nl !== -1; nl = this.buffer.indexOf("\n")) {
      const evt = this.consumeLine(this.buffer.slice(0, nl));
      this.buffer = this.buffer.slice(nl + 1);
      if (evt) events.push(evt);
    }
    return events;
  }
  flush(): RawSseEvent[] {
    const events: RawSseEvent[] = [];
    if (this.buffer) { const evt = this.consumeLine(this.buffer); this.buffer = ""; if (evt) events.push(evt); }
    const last = this.dispatch();
    return last ? [...events, last] : events;
  }
  private consumeLine(line: string): RawSseEvent | null {
    if (!line) return this.dispatch();
    if (line[0] === ":") return null;
    const colon = line.indexOf(":"), field = colon === -1 ? line : line.slice(0, colon);
    let val = colon === -1 ? "" : line.slice(colon + 1);
    if (val[0] === " ") val = val.slice(1);
    if (field === "event") this.eventName = val;
    else if (field === "data") this.dataLines.push(val);
    else if (field === "id") this.eventId = val;
    return null;
  }
  private dispatch(): RawSseEvent | null {
    if (!this.dataLines.length && !this.eventName) return null;
    const evt: RawSseEvent = { event: this.eventName || "message", data: this.dataLines.join("\n"), ...(this.eventId !== undefined ? { id: this.eventId } : {}) };
    this.dataLines = []; this.eventName = "";
    return evt;
  }
}

export type StreamFrame = { kind: "event"; sequence: number; id: string; envelope: EventEnvelope } | { kind: "reset"; reason: string; latestSequence: number } | { kind: "heartbeat"; latestSequence: number };
const parseObj = (raw: string): Record<string, unknown> | null => { try { const v = JSON.parse(raw); return typeof v === "object" && v !== null ? (v as Record<string, unknown>) : null; } catch { return null; } };
const seqOf = (raw?: string) => { const n = raw ? Number.parseInt(raw, 10) : NaN; return Number.isFinite(n) ? n : null; };

export function toStreamFrame(raw: RawSseEvent): StreamFrame | null {
  const p = parseObj(raw.data);
  if (raw.event === "heartbeat") return { kind: "heartbeat", latestSequence: seqOf(String(p?.latest_sequence ?? "")) ?? 0 };
  if (raw.event === "stream.reset") return { kind: "reset", reason: typeof p?.reason === "string" ? p.reason : "unknown", latestSequence: seqOf(String(p?.latest_sequence ?? "")) ?? 0 };
  if (raw.event !== "event" || !p || typeof p.type !== "string") return null;
  const sequence = seqOf(raw.id) ?? seqOf(String(p.sequence ?? ""));
  return sequence === null ? null : { kind: "event", sequence, id: raw.id ?? String(sequence), envelope: p as unknown as EventEnvelope };
}
export const streamUrl = (baseUrl: string, workspaceId: string, afterSequence: number) =>
  `${baseUrl.replace(/\/+$/, "")}/api/v1/workspaces/${encodeURIComponent(workspaceId)}/events/stream?${new URLSearchParams({ after_sequence: String(afterSequence) })}`;
