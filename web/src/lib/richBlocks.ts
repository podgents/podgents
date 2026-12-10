import {
  addWidgetToZone,
  addZone,
  loadConsoleDesktop,
  saveConsoleDesktop,
  type WidgetKind,
  type WidgetOptions,
  type WidgetSize,
} from "./console";
import type { QuerySeries } from "./monitoring";
import type { MonitoringPanelConfig } from "./monitoringPanels";

export type EntityCardKind =
  | "app"
  | "agent"
  | "topic"
  | "automation"
  | "machine"
  | "cluster"
  | "environment"
  | "project"
  | "group";

export type FormEntityKind =
  | "app"
  | "environment"
  | "cluster"
  | "machine"
  | "agent"
  | "project"
  | "group"
  | "member";

export type SemanticTone = "neutral" | "ok" | "warn" | "err" | "run";

export interface EntityCardSnapshot {
  title?: string;
  subtitle?: string;
  status?: string;
  meta?: string;
}

export interface EntityCardBlock {
  id: string;
  type: "entity_card";
  kind: EntityCardKind;
  target_id: string;
  size?: "compact" | "standard";
  snapshot?: EntityCardSnapshot;
}

export interface CardGridBlock {
  id: string;
  type: "card_grid";
  title?: string;
  columns?: 2 | 3;
  items: Array<{
    kind: EntityCardKind;
    target_id: string;
    snapshot?: EntityCardSnapshot;
  }>;
}

export interface MonitoringBlock {
  id: string;
  type: "monitoring";
  size?: "compact" | "wide";
  mode?: "live" | "snapshot";
  preset_id?: string;
  panel?: Partial<MonitoringPanelConfig>;
  snapshot_series?: QuerySeries[];
}

export interface StatsBlock {
  id: string;
  type: "stats";
  size?: "compact" | "wide";
  range?: "today" | "7d" | "30d";
}

export interface FormOption {
  value: string;
  label: string;
  description?: string;
  recommended?: boolean;
}

export type FormFieldType =
  | "radio"
  | "option_cards"
  | "checkbox"
  | "select"
  | "text"
  | "textarea"
  | "number"
  | "slider"
  | "toggle"
  | "date"
  | "entity_select";

export interface FormField {
  name: string;
  label: string;
  type: FormFieldType;
  required?: boolean;
  placeholder?: string;
  default?: unknown;
  options?: FormOption[];
  entity_kind?: FormEntityKind;
  multiple?: boolean;
  min?: number;
  max?: number;
  step?: number;
  unit?: string;
}

export interface FormBlock {
  id: string;
  type: "form";
  title: string;
  description?: string;
  submit_label?: string;
  allow_cancel?: boolean;
  cancel_label?: string;
  respondent?: "anyone" | "owner";
  fields: FormField[];
}

export interface ConfirmBlock {
  id: string;
  type: "confirm";
  title: string;
  description?: string;
  severity?: "default" | "warn" | "danger";
  details?: Array<{ label: string; value: string; mono?: boolean }>;
  confirm_label?: string;
  cancel_label?: string;
  confirm_text?: string;
  respondent?: "anyone" | "owner";
}

export interface ActionsBlock {
  id: string;
  type: "actions";
  items: Array<{
    id?: string;
    label: string;
    kind: "reply" | "link";
    style?: "default" | "primary" | "danger";
    reply_text?: string;
    url?: string;
  }>;
}

export interface MetricsBlock {
  id: string;
  type: "metrics";
  title?: string;
  items: Array<{
    label: string;
    value: string;
    delta?: string;
    tone?: SemanticTone;
    sparkline?: number[];
  }>;
}

export interface ChartBlock {
  id: string;
  type: "chart";
  title: string;
  chart_type: "line" | "area" | "bar" | "rank" | "donut";
  unit?: string;
  labels?: string[];
  series?: Array<{ name: string; color?: string; values: number[] }>;
  items?: Array<{ label: string; value: number; display?: string; color?: string }>;
}

export interface CalloutBlock {
  id: string;
  type: "callout";
  tone: "info" | "success" | "warn" | "error";
  title?: string;
  body: string;
  link?: { label: string; url: string };
}

export interface KeyValueBlock {
  id: string;
  type: "key_value";
  title?: string;
  columns?: 1 | 2;
  items: Array<{
    label: string;
    value: string;
    mono?: boolean;
    tone?: SemanticTone;
    copyable?: boolean;
  }>;
}

export interface ChecklistBlock {
  id: string;
  type: "checklist";
  title?: string;
  interactive?: boolean;
  submit_label?: string;
  respondent?: "anyone" | "owner";
  items: Array<{
    id: string;
    label: string;
    detail?: string;
    status?: "done" | "active" | "pending" | "failed" | "skipped";
    checked?: boolean;
  }>;
}

export interface TimelineBlock {
  id: string;
  type: "timeline";
  title?: string;
  items: Array<{
    time?: string;
    title: string;
    detail?: string;
    tone?: SemanticTone;
  }>;
}

export interface DiffBlock {
  id: string;
  type: "diff";
  title?: string;
  files: Array<{
    path: string;
    added?: number;
    removed?: number;
    collapsed?: boolean;
    patch: string;
  }>;
}

export interface CollapsibleBlock {
  id: string;
  type: "collapsible";
  title: string;
  badge?: string;
  default_open?: boolean;
  body: string;
}

export interface TabsBlock {
  id: string;
  type: "tabs";
  items: Array<{
    id: string;
    label: string;
    body: string;
  }>;
}

export type MessageBlock =
  | EntityCardBlock
  | CardGridBlock
  | MonitoringBlock
  | StatsBlock
  | FormBlock
  | ConfirmBlock
  | ActionsBlock
  | MetricsBlock
  | ChartBlock
  | CalloutBlock
  | KeyValueBlock
  | ChecklistBlock
  | TimelineBlock
  | DiffBlock
  | CollapsibleBlock
  | TabsBlock;

export interface MessageInteraction {
  id: string;
  message_id: string;
  block_id: string;
  kind: "form" | "confirm" | "checklist";
  actor_id: string;
  actor_name?: string;
  payload: Record<string, unknown>;
  reply_message_id?: string;
  created_at: string;
  updated_at: string;
}

export type BodySegment =
  | { kind: "markdown"; text: string }
  | { kind: "block"; block: MessageBlock };

const INLINE_BLOCK_RE = /^:::block\s+([a-zA-Z0-9_-]{1,64})\s*$/;

/**
 * Splits a Markdown body around standalone `:::block <id>` directives while ignoring
 * fenced code blocks. Any message blocks not referenced inline are appended in order.
 */
export function splitBodyWithBlocks(body: string, blocks: readonly MessageBlock[] = []): BodySegment[] {
  if (blocks.length === 0) {
    return body.trim() ? [{ kind: "markdown", text: body }] : [];
  }
  const byId = new Map<string, MessageBlock>();
  for (const blk of blocks) {
    if (blk?.id) byId.set(blk.id, blk);
  }
  const referenced = new Set<string>();
  const segments: BodySegment[] = [];

  if (body.trim()) {
    const lines = body.split("\n");
    let buffer: string[] = [];
    let inFence = false;
    let fenceMarker = "";

    const flush = () => {
      const text = buffer.join("\n").trim();
      if (text) segments.push({ kind: "markdown", text });
      buffer = [];
    };

    for (const line of lines) {
      const trimmed = line.trim();
      const fenceMatch = /^(```+|~~~+)/.exec(trimmed);
      if (fenceMatch) {
        const marker = fenceMatch[1]![0]!;
        if (!inFence) {
          inFence = true;
          fenceMarker = marker;
        } else if (marker === fenceMarker) {
          inFence = false;
          fenceMarker = "";
        }
        buffer.push(line);
        continue;
      }
      if (!inFence) {
        const match = INLINE_BLOCK_RE.exec(trimmed);
        if (match) {
          const blk = byId.get(match[1]!);
          if (blk && !referenced.has(blk.id)) {
            flush();
            referenced.add(blk.id);
            segments.push({ kind: "block", block: blk });
            continue;
          }
        }
      }
      buffer.push(line);
    }
    flush();
  }

  for (const blk of blocks) {
    if (!referenced.has(blk.id)) {
      segments.push({ kind: "block", block: blk });
    }
  }
  return segments;
}

/** Validates block link destinations so javascript: or data: URIs cannot execute. */
export function isSafeBlockUrl(url: string | undefined): boolean {
  if (!url) return false;
  const trimmed = url.trim();
  return trimmed.startsWith("https://") || trimmed.startsWith("http://") || trimmed.startsWith("#/");
}

/** Pins a console-compatible message card into the user's custom Console zone. */
export function pinWidgetToConsole(
  workspaceId: string,
  userId: string,
  input: { kind: WidgetKind; targetId?: string; size?: WidgetSize; options?: WidgetOptions },
  customZoneName = "Pinned",
): boolean {
  if (!workspaceId || !userId) return false;
  try {
    let desktop = loadConsoleDesktop(workspaceId, userId, customZoneName);
    let targetZone = desktop.zones.find((z) => !z.presetId && !z.hidden);
    if (!targetZone) {
      const created = addZone(desktop, customZoneName);
      desktop = created.desktop;
      targetZone = desktop.zones.find((z) => z.id === created.zoneId);
    }
    if (!targetZone) return false;
    const added = addWidgetToZone(desktop, targetZone.id, input);
    saveConsoleDesktop(workspaceId, userId, added.desktop);
    return true;
  } catch {
    return false;
  }
}
