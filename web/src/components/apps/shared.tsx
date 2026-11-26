import { Boxes } from "lucide-react";

import type { App, AppDeployState, ReleaseState } from "@/lib/delivery";
import { cn } from "@/lib/cn";

export type AppHealthTone = "ok" | "run" | "warn" | "err" | "off";

/** Fallback visual emblem for apps without a custom avatar. */
export function AppMark({ size = 36, className }: { size?: number; className?: string }) {
  return (
    <span
      style={{ width: size, height: size }}
      className={cn(
        "grid flex-none place-items-center rounded-[12px] border border-line bg-surface-2 text-brand-500",
        className,
      )}
    >
      <Boxes style={{ width: Math.round(size * 0.46), height: Math.round(size * 0.46) }} aria-hidden="true" />
    </span>
  );
}

/** Derives a single health tone from deployment target states. */
export function targetToneOf(states: string[]): AppHealthTone {
  if (states.length === 0) return "off";
  if (states.some((s) => s === "failed" || s === "not_ready")) return "err";
  if (states.some((s) => s === "deploying" || s === "verifying" || s === "pending")) return "run";
  if (states.some((s) => s === "partial" || s === "unknown" || s === "degraded")) return "warn";
  if (states.every((s) => s === "exited")) return "off";
  return "ok";
}

const TONE_PRIORITY: Record<AppHealthTone, number> = { err: 4, warn: 3, run: 2, ok: 1, off: 0 };

/** Returns the highest-severity tone across environments. */
export function worstTone(tones: AppHealthTone[]): AppHealthTone {
  let worst: AppHealthTone = "off";
  for (const tone of tones) {
    if (TONE_PRIORITY[tone] > TONE_PRIORITY[worst]) worst = tone;
  }
  return worst;
}

export function releaseToneOf(state?: ReleaseState | string): AppHealthTone {
  switch (state) {
    case "succeeded":
      return "ok";
    case "created":
    case "deploying":
      return "run";
    case "partial":
      return "warn";
    case "failed":
      return "err";
    default:
      return "off";
  }
}

export function deployToneOf(state?: AppDeployState | string): AppHealthTone {
  switch (state) {
    case "succeeded":
      return "ok";
    case "building":
    case "deploying":
      return "run";
    case "conflict":
    case "partial":
      return "warn";
    case "failed":
      return "err";
    default:
      return "off";
  }
}

/** Strips scheme and .git suffix for concise display. */
export function shortSource(value: string): string {
  return value.replace(/^https?:\/\//, "").replace(/^ssh:\/\//, "").replace(/\.git$/, "");
}

/** Extracts the human-readable tag from a full image reference. */
export function imageTagOf(reference?: string): string {
  if (!reference) return "";
  const at = reference.indexOf("@");
  const clean = at >= 0 ? reference.slice(0, at) : reference;
  const lastSlash = clean.lastIndexOf("/");
  const lastColon = clean.lastIndexOf(":");
  if (lastColon > lastSlash) return clean.slice(lastColon + 1);
  return "latest";
}

/** Returns the configured trunk branch for a Git app. */
export function trunkBranchOf(app: App): string {
  if (app.source !== "git") return "";
  return app.trunk_branch || app.git?.branch || "main";
}
