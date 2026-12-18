import type { ReactNode } from "react";
import { Pill, StatusDot } from "@/components/ui/pill";
import { cn } from "@/lib/cn";
import { MonoTag } from "../uiKit";

export { ActionIcon, DetailField as Fact, LabeledIconBtn as IconBtn, ModalLead, MonoTag, SearchInput, SimpleSelect, SpinnerBox, toFailure, useAbortLoad, useAsyncAction } from "../uiKit";
export const PROTECTED_NS = new Set(["default", "kube-system", "kube-public", "kube-node-lease"]);
export const LIST_BOX = "divide-y divide-line-soft rounded-xl border border-line bg-surface";
export const CODE_EDITOR_CLS = "rounded-xl border border-code-line bg-code-bg p-3.5 font-mono text-[16px] leading-[1.6] text-code-fg focus-visible:outline-none focus-visible:shadow-ring desk:text-[12.5px]";

/** Computes status dot tone for a Kubernetes pod across tables and topology chips. */
export function podTone(p: { phase: string; ready: boolean; waiting_reason?: string; deleting?: boolean }): "ok" | "warn" | "err" | "off" {
  if (p.deleting) return "warn";
  if (p.phase === "Running" && p.ready && !p.waiting_reason) return "ok";
  if (p.phase === "Succeeded") return "off";
  return p.phase === "Failed" || (Boolean(p.waiting_reason) && p.waiting_reason !== "ContainerCreating" && p.waiting_reason !== "PodInitializing") ? "err" : "warn";
}

export const DotLabel = ({ tone, text, className, textClass, extra }: {
  tone: "ok" | "warn" | "err" | "off"; text: ReactNode; className?: string; textClass?: string; extra?: ReactNode;
}) => <span className={cn("inline-flex flex-wrap items-center gap-1.5 text-mini text-ink-2", className)}><StatusDot tone={tone} /><span className={textClass}>{text}</span>{extra}</span>;

export const KeyTags = ({ items, max }: { items: string[]; max: number }) => (
  <div className="flex flex-wrap items-center gap-1">
    {items.slice(0, max).map((e) => <MonoTag key={e}>{e}</MonoTag>)}
    {items.length > max ? <span className="font-mono text-micro text-ink-4">+{items.length - max}</span> : null}
  </div>
);

export const StatusPill = ({ tone, children, className }: { tone: "ok" | "warn" | "err" | "neutral"; children: ReactNode; className?: string }) => (
  <Pill tone={tone} size="sm" className={className}>{children}</Pill>
);
