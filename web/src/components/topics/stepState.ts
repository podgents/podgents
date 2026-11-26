import type { ToolState } from "@/components/ai-elements/tool";

/**
 * Display state for a tool step.
 *
 * The transcript only reports a result status (succeeded / failed / denied …); no status means it hasn't returned yet.
 * The session timeline and run details share this check so the same step is colored consistently in both.
 */
export function toolState(failed: boolean, status: string | undefined, active: boolean): ToolState {
  if (failed) return "error";
  if (!status) return active ? "running" : "pending";
  const normalized = status.toLowerCase();
  if (normalized === "denied" || normalized === "rejected" || normalized === "forbidden") return "denied";
  return "completed";
}

