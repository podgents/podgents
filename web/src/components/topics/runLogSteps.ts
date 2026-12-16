import type { RunLogChunk } from "@/lib/conversation";
import { redactSecrets } from "@/lib/redact";

/**
 * Runtime log timeline.
 *
 * Log chunks are the executor's per-event transcript: what the assistant said, which
 * tool it called (`→`), how it turned out (`←`), plan checkpoints (`!plan:`), and errors (`!`).
 * This folds them into steps so the dialog reads like a trace of the run instead of one block of
 * plain text: a tool call and its result form one collapsible step, plan updates carry structured
 * checklists, and errors become their own red step.
 *
 * Parsing relies only on the transcript format and does not change the contract. For the
 * format see daemon/internal/executor/logstream.go.
 */
export type RunLogStepKind = "assistant" | "tool" | "plan" | "note";

export type PlanStepStatus = "pending" | "in_progress" | "completed" | "skipped" | "failed";

export interface PlanStep {
  title: string;
  status: PlanStepStatus;
  activeForm?: string;
}

export interface RunPlan {
  explanation?: string;
  steps: PlanStep[];
}

export interface RunLogStep {
  /** Stable key: the id of the step's first chunk. */
  key: string;
  kind: RunLogStepKind;
  /** Timestamp of the first chunk, used for ordering. */
  at: string;
  /** Timestamp of the latest chunk attached to this step. */
  lastAt?: string;
  /** Closing time (when the tool result arrived); empty when there is no result or it is not a tool step. */
  endAt?: string;
  /** Assistant body; for a tool step "tool: summary"; for a plan step a one-line summary; for a note step the raw text. */
  text: string;
  /** Tool steps only. */
  tool?: string;
  /** Status returned by the tool (`succeeded` / `failed` / …). */
  status?: string;
  /** Tool result body (indentation stripped); may be empty. */
  result?: string;
  /** Structured plan snapshot for `plan` steps. */
  plan?: RunPlan;
  /** Failure: tool failed, status is not success, plan contains a failed item, or the note starts with `!`. */
  failed: boolean;
  /** Tool explicitly declared itself idle waiting on background work (e.g. "24h0m0s"). */
  idleWait?: string;
  /** Number of chunks: hints how long this section is when collapsed. */
  lines: number;
}

const TOOL_IDLE_PREFIX = "!tool_idle";
const PLAN_PREFIX = "!plan:";

/** Parses a structured tool idle log marker and returns the declared max wait (may be empty). */
export function parseToolIdleMarker(text: string): string | undefined {
  const trimmed = text.trim();
  if (trimmed === TOOL_IDLE_PREFIX) return "";
  if (trimmed.startsWith(`${TOOL_IDLE_PREFIX}:`)) {
    return trimmed.slice(TOOL_IDLE_PREFIX.length + 1).trim();
  }
  return undefined;
}

function normalizePlanStepStatus(raw: unknown): PlanStepStatus {
  const value = typeof raw === "string" ? raw.trim().toLowerCase() : "";
  switch (value) {
    case "completed":
    case "complete":
    case "done":
    case "finished":
    case "succeeded":
      return "completed";
    case "in_progress":
    case "inprogress":
    case "in-progress":
    case "running":
    case "active":
    case "working":
    case "doing":
    case "started":
      return "in_progress";
    case "skipped":
    case "skip":
    case "cancelled":
    case "canceled":
      return "skipped";
    case "failed":
    case "error":
    case "errored":
    case "blocked":
      return "failed";
    default:
      return "pending";
  }
}

/** Parses a structured `!plan:` JSON chunk and redacts its user-visible text fields. */
export function parsePlanMarker(text: string): RunPlan | undefined {
  const trimmed = text.trim();
  if (!trimmed.startsWith(PLAN_PREFIX)) return undefined;
  const payload = trimmed.slice(PLAN_PREFIX.length).trim();
  if (!payload) return undefined;
  let parsed: unknown;
  try {
    parsed = JSON.parse(payload);
  } catch {
    return undefined;
  }
  if (!parsed || typeof parsed !== "object") return undefined;
  const record = parsed as Record<string, unknown>;
  const rawSteps = Array.isArray(record.steps) ? record.steps : [];
  const steps: PlanStep[] = [];
  for (const entry of rawSteps) {
    if (!entry || typeof entry !== "object") continue;
    const item = entry as Record<string, unknown>;
    const rawTitle = typeof item.title === "string" ? item.title : typeof item.content === "string" ? item.content : "";
    const title = redactSecrets(rawTitle).trim();
    if (!title) continue;
    const rawActive =
      typeof item.active_form === "string"
        ? item.active_form
        : typeof item.activeForm === "string"
          ? item.activeForm
          : "";
    const activeForm = redactSecrets(rawActive).trim();
    steps.push({
      title,
      status: normalizePlanStepStatus(item.status),
      activeForm: activeForm && activeForm !== title ? activeForm : undefined,
    });
  }
  if (steps.length === 0) return undefined;
  const rawExplanation = typeof record.explanation === "string" ? redactSecrets(record.explanation).trim() : "";
  return {
    explanation: rawExplanation || undefined,
    steps,
  };
}

/**
 * Redacts a log chunk before timeline parsing without corrupting `!plan:` JSON markers,
 * whose fields are redacted individually after JSON decoding.
 */
export function redactRunLogChunk(chunk: RunLogChunk): RunLogChunk {
  if (chunk.stream === "system" && (chunk.content ?? "").trimStart().startsWith(PLAN_PREFIX)) {
    return chunk;
  }
  return { ...chunk, content: redactSecrets(chunk.content) };
}

/** Counts completed steps and finds the first in-progress item in a plan snapshot. */
export function planProgress(plan: RunPlan): { completed: number; total: number; activeStep?: PlanStep } {
  let completed = 0;
  let activeStep: PlanStep | undefined;
  for (const step of plan.steps) {
    if (step.status === "completed") completed += 1;
    if (!activeStep && step.status === "in_progress") activeStep = step;
  }
  return { completed, total: plan.steps.length, activeStep };
}

/** Returns the latest plan snapshot from a sequence of parsed run steps, if any. */
export function latestRunPlan(steps: readonly RunLogStep[]): RunPlan | undefined {
  for (let index = steps.length - 1; index >= 0; index -= 1) {
    const step = steps[index];
    if (step?.kind === "plan" && step.plan) return step.plan;
  }
  return undefined;
}

function planSummaryText(plan: RunPlan): string {
  const { completed, total, activeStep } = planProgress(plan);
  const current = activeStep ? activeStep.activeForm || activeStep.title : plan.steps[0]?.title ?? "";
  return current ? `${completed}/${total} · ${current}` : `${completed}/${total}`;
}

const TOOL_CALL = /^→\s*(.*)$/;
const TOOL_RESULT = /^←\s*(.*)$/;
const FAILURE_STATUSES = new Set(["failed", "error", "errored", "timeout", "timed_out", "denied"]);

function statusOf(head: string): { tool: string; status?: string } {
  const match = /^(.*?)（(.*)）\s*$/.exec(head);
  if (!match) return { tool: head.trim() };
  return { tool: (match[1] ?? "").trim(), status: (match[2] ?? "").trim() };
}

function failureOfStatus(status: string | undefined): boolean {
  if (!status) return false;
  return FAILURE_STATUSES.has(status.trim().toLowerCase());
}

function lineCount(text: string): number {
  if (text.length === 0) return 0;
  return text.split("\n").length;
}

/**
 * Process blocks in a conversation: consecutive assistant chunks merge into one
 * "reasoning" block, while tools and notes become their own blocks, then rendered
 * by AI Elements' Reasoning / Tool components.
 */
export type ProcessBlock =
  | { kind: "reasoning"; key: string; at: string; endAt?: string; text: string }
  | { kind: "tool"; key: string; step: RunLogStep }
  | { kind: "plan"; key: string; step: RunLogStep; plan: RunPlan }
  | { kind: "note"; key: string; step: RunLogStep }

export function groupRunSteps(steps: readonly RunLogStep[]): ProcessBlock[] {
  const blocks: ProcessBlock[] = []
  let open: Extract<ProcessBlock, { kind: "reasoning" }> | null = null

  const close = (nextAt?: string) => {
    if (!open) return
    if (nextAt) open.endAt = nextAt
    blocks.push(open)
    open = null
  }

  for (const step of steps) {
    if (step.kind === "assistant") {
      if (open) {
        open.text = `${open.text}\n\n${step.text}`
      } else {
        open = { kind: "reasoning", key: step.key, at: step.at, text: step.text }
      }
      continue
    }
    close(step.at)
    if (step.kind === "tool") {
      blocks.push({ kind: "tool", key: step.key, step })
    } else if (step.kind === "plan" && step.plan) {
      blocks.push({ kind: "plan", key: step.key, step, plan: step.plan })
    } else {
      blocks.push({ kind: "note", key: step.key, step })
    }
  }
  close()
  return blocks
}

/**
 * The transcript's `Bash: go test ./...` already joins the tool name and summary;
 * split them here so a header showing both does not repeat the same name.
 */
export function splitToolText(text: string, tool: string | undefined): { name: string; summary?: string } {
  if (!tool) return { name: text }
  const prefix = `${tool}: `;
  if (text.startsWith(prefix)) {
    const summary = text.slice(prefix.length).trim();
    return summary ? { name: tool, summary } : { name: tool };
  }
  return text === tool ? { name: tool } : { name: tool, summary: text };
}

/** Duration of a tool step; without a result time it is unknown, not 0. */
export function stepDurationMs(step: RunLogStep): number | undefined {
  if (!step.endAt) return undefined
  const start = new Date(step.at).getTime()
  const end = new Date(step.endAt).getTime()
  if (Number.isNaN(start) || Number.isNaN(end)) return undefined
  return Math.max(0, end - start)
}

/** Elapsed silence on an open tool step since its latest recorded activity. */
export function toolStepSilentMs(step: RunLogStep, nowMs: number): number | undefined {
  if (step.kind !== "tool" || step.endAt) return undefined
  const last = new Date(step.lastAt ?? step.at).getTime()
  if (Number.isNaN(last)) return undefined
  return Math.max(0, nowMs - last)
}

/** Offset from run start, shown as `+00:03` in the dialog. */
export function stepOffset(at: string, startedAt: string | undefined): string {
  const start = startedAt ? new Date(startedAt).getTime() : Number.NaN
  const time = new Date(at).getTime()
  if (Number.isNaN(start) || Number.isNaN(time)) return ""
  const seconds = Math.max(0, Math.round((time - start) / 1000))
  const minutes = Math.floor(seconds / 60)
  return `+${String(minutes).padStart(2, "0")}:${String(seconds % 60).padStart(2, "0")}`
}

/**
 * Fold chunks into steps.
 *
 * Chunk stream types come from the executor (assistant / tool / system); the body shape
 * narrows them further: `→` starts a tool call, `←` is its result; the two are paired by
 * tool name when possible, otherwise each becomes its own step.
 */
export function buildRunSteps(chunks: readonly RunLogChunk[]): RunLogStep[] {
  const steps: RunLogStep[] = [];
  // Tool steps awaiting a result (concurrent same-named calls take the last unfinished one).
  const pending: RunLogStep[] = [];

  for (const chunk of chunks) {
    const content = chunk.content ?? "";
    const trimmed = content.trim();
    if (trimmed === "") continue;

    if (chunk.stream === "tool") {
      // The transcript marker is only on the first line; the result body follows, so do not match the whole chunk with ^…$.
      const headLine = trimmed.split("\n")[0] ?? "";
      const call = TOOL_CALL.exec(headLine);
      if (call) {
        const head = (call[1] ?? "").trim();
        const [tool, summary] = splitToolHead(head);
        // Some transcripts put the result in the same chunk as the call: the body still counts as this step's output.
        const inline = restOfResult(content);
        const step: RunLogStep = {
          key: `c${chunk.id}`,
          kind: "tool",
          at: chunk.created_at,
          lastAt: chunk.created_at,
          text: summary ? `${tool}: ${summary}` : tool,
          tool,
          result: inline.hadBody ? inline.text : undefined,
          failed: false,
          lines: lineCount(content),
        };
        steps.push(step);
        pending.push(step);
        continue;
      }
      const result = TOOL_RESULT.exec(headLine);
      if (result) {
        const parsed = statusOf(result[1] ?? "");
        const body = restOfResult(content);
        // Results normally return in call order; for concurrent same-named tools pair with the oldest unfinished call,
        // otherwise an earlier result would attach to a later call.
        const target = pending.find((step) => step.tool === parsed.tool && step.status === undefined);
        if (target) {
          target.status = parsed.status;
          target.endAt = chunk.created_at;
          target.idleWait = undefined;
          target.result = body.hadBody ? body.text : undefined;
          target.failed = failureOfStatus(parsed.status);
          target.lines += lineCount(body.text);
          pending.splice(pending.indexOf(target), 1);
        } else {
          steps.push({
            key: `r${chunk.id}`,
            kind: "tool",
            at: chunk.created_at,
            endAt: chunk.created_at,
            text: parsed.tool,
            tool: parsed.tool,
            status: parsed.status,
            result: body.hadBody ? body.text : undefined,
            failed: failureOfStatus(parsed.status),
            lines: lineCount(content),
          });
        }
        continue;
      }
      // Neither a call nor a result: when long output is split into segments, continuation lines have no prefix.
      // Attach to a call that has not returned yet; if none is pending, append to the previous tool step's result—
      // do not start a new note, which would spread the result tail into an always-expanded note.
      const target = pending[pending.length - 1] ?? lastToolStep(steps);
      if (target) {
        const tail = stripResultIndent(content).trimEnd();
        target.result = target.result ? `${target.result}\n${tail}` : tail;
        target.lastAt = chunk.created_at;
        target.lines += lineCount(content);
        target.idleWait = undefined;
        continue;
      }
      steps.push({ key: `t${chunk.id}`, kind: "note", at: chunk.created_at, text: content, failed: false, lines: lineCount(content) });
      continue;
    }

    if (chunk.stream === "system") {
      const idleWait = parseToolIdleMarker(trimmed);
      if (idleWait !== undefined) {
        const openTool = pending[pending.length - 1];
        if (openTool) {
          openTool.idleWait = idleWait;
        } else {
          steps.push({
            key: `s${chunk.id}`,
            kind: "note",
            at: chunk.created_at,
            text: trimmed,
            failed: false,
            idleWait,
            lines: lineCount(content),
          });
        }
        continue;
      }
      if (trimmed.startsWith(PLAN_PREFIX)) {
        const plan = parsePlanMarker(trimmed);
        if (plan) {
          steps.push({
            key: `p${chunk.id}`,
            kind: "plan",
            at: chunk.created_at,
            text: planSummaryText(plan),
            plan,
            failed: plan.steps.some((item) => item.status === "failed"),
            lines: plan.steps.length,
          });
        }
        continue;
      }
      steps.push({
        key: `s${chunk.id}`,
        kind: "note",
        at: chunk.created_at,
        text: trimmed,
        failed: trimmed.startsWith("!"),
        lines: lineCount(content),
      });
      continue;
    }

    steps.push({
      key: `a${chunk.id}`,
      kind: "assistant",
      at: chunk.created_at,
      text: content,
      failed: false,
      lines: lineCount(content),
    });
  }

  return steps;
}

/** One-line preview for a collapsed row: collapse newlines and runs of whitespace, let CSS truncate the rest. */
export function linePreview(text: string): string {
  return text.replace(/\s+/g, " ").trim()
}

/** Last tool step: continuations attach back to it instead of becoming a separate note. */
function lastToolStep(steps: readonly RunLogStep[]): RunLogStep | undefined {
  for (let index = steps.length - 1; index >= 0; index -= 1) {
    if (steps[index]?.kind === "tool") return steps[index];
  }
  return undefined;
}

/** The two-space indent in a result body is a transcript marker, not output; strip it from continuations too. */
function stripResultIndent(text: string): string {
  return text
    .split("\n")
    .map((line) => line.replace(/^ {2}/, ""))
    .join("\n");
}

/** `Bash: go test ./...` → ["Bash", "go test ./..."]; name only when there is no summary. */
function splitToolHead(head: string): [string, string] {
  const index = head.indexOf(": ");
  if (index <= 0) return [head, ""];
  return [head.slice(0, index).trim(), head.slice(index + 2).trim()];
}

/** Result body: drop the first-line status and two-space indent, keep internal newlines. */
function restOfResult(content: string): { text: string; hadBody: boolean } {
  const newline = content.indexOf("\n");
  if (newline < 0) return { text: "", hadBody: false };
  const body = stripResultIndent(content.slice(newline + 1)).trimEnd();
  return { text: body, hadBody: body.trim() !== "" };
}

/** Searchable text of a step: tool steps include the result and plan steps include every item. */
export function stepHaystack(step: RunLogStep): string {
  if (step.kind === "plan" && step.plan) {
    const items = step.plan.steps.map((item) => `${item.title}\n${item.activeForm ?? ""}`).join("\n");
    return `${step.text}\n${step.plan.explanation ?? ""}\n${items}`.toLowerCase();
  }
  return `${step.text}\n${step.result ?? ""}`.toLowerCase();
}

/** Export a step as text (matching what the UI shows, with no extra processing). */
export function stepToText(step: RunLogStep): string {
  if (step.kind === "tool") {
    const status = step.status ? `（${step.status}）` : "";
    const head = `${step.failed ? "!" : "✓"} ${step.text}${status}`;
    return step.result ? `${head}\n${indent(step.result)}` : head;
  }
  if (step.kind === "plan" && step.plan) {
    const { completed, total } = planProgress(step.plan);
    const lines = step.plan.steps.map((item) => `  [${planStatusMark(item.status)}] ${item.title}`);
    return [`Plan (${completed}/${total})`, ...lines].join("\n");
  }
  return step.text;
}

function planStatusMark(status: PlanStepStatus): string {
  switch (status) {
    case "completed":
      return "x";
    case "in_progress":
      return "~";
    case "skipped":
      return "-";
    case "failed":
      return "!";
    default:
      return " ";
  }
}

function indent(text: string): string {
  return text
    .split("\n")
    .map((line) => `  ${line}`)
    .join("\n");
}
