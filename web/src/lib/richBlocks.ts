import { addWidgetToZone, addZone, loadConsoleDesktop, saveConsoleDesktop, type WidgetKind, type WidgetOptions, type WidgetSize } from "./console";
import type { QuerySeries } from "./monitoring";
import type { MonitoringPanelConfig } from "./monitoringPanels";

export type EntityCardKind = "app" | "agent" | "topic" | "automation" | "machine" | "cluster" | "environment" | "project" | "group";
export type FormEntityKind = "app" | "environment" | "cluster" | "machine" | "agent" | "project" | "group" | "member";
export type SemanticTone = "neutral" | "ok" | "warn" | "err" | "run";
export type FormFieldType = "radio" | "option_cards" | "checkbox" | "select" | "text" | "textarea" | "number" | "slider" | "toggle" | "date" | "entity_select";
export interface EntityCardSnapshot { title?: string; subtitle?: string; status?: string; meta?: string }
export interface EntityCardBlock { id: string; type: "entity_card"; kind: EntityCardKind; target_id: string; size?: "compact" | "standard"; snapshot?: EntityCardSnapshot }
export interface CardGridBlock { id: string; type: "card_grid"; title?: string; columns?: 2 | 3; items: { kind: EntityCardKind; target_id: string; snapshot?: EntityCardSnapshot }[] }
export interface MonitoringBlock { id: string; type: "monitoring"; size?: "compact" | "wide"; mode?: "live" | "snapshot"; preset_id?: string; panel?: Partial<MonitoringPanelConfig>; snapshot_series?: QuerySeries[] }
export interface StatsBlock { id: string; type: "stats"; size?: "compact" | "wide"; range?: "today" | "7d" | "30d" }
export interface FormOption { value: string; label: string; description?: string; recommended?: boolean }
export interface FormField { name: string; label: string; type: FormFieldType; required?: boolean; placeholder?: string; default?: unknown; options?: FormOption[]; entity_kind?: FormEntityKind; multiple?: boolean; min?: number; max?: number; step?: number; unit?: string }
export interface FormBlock { id: string; type: "form"; title: string; description?: string; submit_label?: string; allow_cancel?: boolean; cancel_label?: string; respondent?: "anyone" | "owner"; fields: FormField[] }
export interface ConfirmBlock { id: string; type: "confirm"; title: string; description?: string; severity?: "default" | "warn" | "danger"; details?: { label: string; value: string; mono?: boolean }[]; confirm_label?: string; cancel_label?: string; confirm_text?: string; respondent?: "anyone" | "owner" }
export interface ActionsBlock { id: string; type: "actions"; items: { id?: string; label: string; kind: "reply" | "link"; style?: "default" | "primary" | "danger"; reply_text?: string; url?: string }[] }
export interface MetricsBlock { id: string; type: "metrics"; title?: string; items: { label: string; value: string; delta?: string; tone?: SemanticTone; sparkline?: number[] }[] }
export interface ChartBlock { id: string; type: "chart"; title: string; chart_type: "line" | "area" | "bar" | "rank" | "donut"; unit?: string; labels?: string[]; series?: { name: string; color?: string; values: number[] }[]; items?: { label: string; value: number; display?: string; color?: string }[] }
export interface CalloutBlock { id: string; type: "callout"; tone: "info" | "success" | "warn" | "error"; title?: string; body: string; link?: { label: string; url: string } }
export interface KeyValueBlock { id: string; type: "key_value"; title?: string; columns?: 1 | 2; items: { label: string; value: string; mono?: boolean; tone?: SemanticTone; copyable?: boolean }[] }
export interface ChecklistBlock { id: string; type: "checklist"; title?: string; interactive?: boolean; submit_label?: string; respondent?: "anyone" | "owner"; items: { id: string; label: string; detail?: string; status?: "done" | "active" | "pending" | "failed" | "skipped"; checked?: boolean }[] }
export interface TimelineBlock { id: string; type: "timeline"; title?: string; items: { time?: string; title: string; detail?: string; tone?: SemanticTone }[] }
export interface DiffBlock { id: string; type: "diff"; title?: string; files: { path: string; added?: number; removed?: number; collapsed?: boolean; patch: string }[] }
export interface CollapsibleBlock { id: string; type: "collapsible"; title: string; badge?: string; default_open?: boolean; body: string }
export interface TabsBlock { id: string; type: "tabs"; items: { id: string; label: string; body: string }[] }
export type MessageBlock = EntityCardBlock | CardGridBlock | MonitoringBlock | StatsBlock | FormBlock | ConfirmBlock | ActionsBlock | MetricsBlock | ChartBlock | CalloutBlock | KeyValueBlock | ChecklistBlock | TimelineBlock | DiffBlock | CollapsibleBlock | TabsBlock;
export interface MessageInteraction { id: string; message_id: string; block_id: string; kind: "form" | "confirm" | "checklist"; actor_id: string; actor_name?: string; payload: Record<string, unknown>; reply_message_id?: string; created_at: string; updated_at: string }
export type BodySegment = { kind: "markdown"; text: string } | { kind: "block"; block: MessageBlock };

const INLINE_BLOCK_RE = /^:::block\s+([a-zA-Z0-9_-]{1,64})\s*$/, FENCE_RE = /^(```+|~~~+)/;

export function splitBodyWithBlocks(body: string, blocks: readonly MessageBlock[] = []): BodySegment[] {
  const hasBody = body.trim().length > 0;
  if (!blocks.length) return hasBody ? [{ kind: "markdown", text: body }] : [];
  if (!hasBody || !body.includes(":::block")) return [...(hasBody ? [{ kind: "markdown" as const, text: body }] : []), ...blocks.map((block) => ({ kind: "block" as const, block }))];
  const byId = new Map(blocks.filter((b) => b?.id).map((b) => [b.id, b])), seen = new Set<string>(), out: BodySegment[] = [];
  let buf: string[] = [], fence = "";
  const flush = () => { const text = buf.join("\n").trim(); if (text) out.push({ kind: "markdown", text }); buf = []; };
  for (const line of body.split("\n")) {
    const t = line.trim(), fm = FENCE_RE.exec(t);
    if (fm) { const m = fm[1]![0]!; fence = !fence ? m : fence === m ? "" : fence; buf.push(line); continue; }
    const blk = !fence ? byId.get(INLINE_BLOCK_RE.exec(t)?.[1] ?? "") : undefined;
    if (blk && !seen.has(blk.id)) { flush(); seen.add(blk.id); out.push({ kind: "block", block: blk }); continue; }
    buf.push(line);
  }
  flush();
  for (const blk of blocks) if (!seen.has(blk.id)) out.push({ kind: "block", block: blk });
  return out;
}

export const isSafeBlockUrl = (url: string | undefined) => /^(https?:\/\/|#\/)/.test(url?.trim() ?? "");
export function pinWidgetToConsole(ws: string, uid: string, input: { kind: WidgetKind; targetId?: string; size?: WidgetSize; options?: WidgetOptions }, zoneName = "Pinned"): boolean {
  if (!ws || !uid) return false;
  try {
    let desktop = loadConsoleDesktop(ws, uid, zoneName);
    let zone = desktop.zones.find((z) => !z.presetId && !z.hidden);
    if (!zone) { const c = addZone(desktop, zoneName); desktop = c.desktop; zone = desktop.zones.find((z) => z.id === c.zoneId); }
    if (!zone) return false;
    saveConsoleDesktop(ws, uid, addWidgetToZone(desktop, zone.id, input).desktop);
    return true;
  } catch { return false; }
}
