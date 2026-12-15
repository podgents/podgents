import { ArrowRightLeft, CircleStop, UserCheck, GitBranch, Repeat2, Sparkles, type LucideIcon } from "lucide-react";

import type { WorkflowStep } from "@/lib/workflows";
import { cn } from "@/lib/cn";

const BEAD_TONES: Record<string, { icon: LucideIcon; color: string }> = {
  agent: { icon: Sparkles, color: "var(--terra)" },
  condition: { icon: GitBranch, color: "var(--sky)" },
  loop: { icon: Repeat2, color: "var(--plum)" },
  break: { icon: CircleStop, color: "var(--amber)" },
  human_gate: { icon: UserCheck, color: "var(--amber)" },
  handoff: { icon: ArrowRightLeft, color: "var(--jade)" },
};

/** A compact visual flow strip previewing the top-level node sequence on gallery cards. */
export function RecipeBeads({
  steps,
  limit = 6,
  className,
}: {
  steps: WorkflowStep[];
  limit?: number;
  className?: string;
}) {
  const visible = steps.slice(0, limit);
  const hidden = Math.max(0, steps.length - visible.length);
  return (
    <div className={cn("flex items-center gap-0.5", className)} aria-hidden="true">
      {visible.map((step, index) => {
        const tone = BEAD_TONES[step.kind] ?? { icon: Sparkles, color: "var(--terra)" };
        const Icon = tone.icon;
        return (
          <span key={step.id} className="flex items-center gap-0.5">
            {index > 0 ? (
              <svg width="10" height="8" viewBox="0 0 10 8" className="flex-none text-line-2">
                <path
                  d="M0.5 4H8M5.8 1.8L8.2 4L5.8 6.2"
                  fill="none"
                  stroke="currentColor"
                  strokeWidth="1.3"
                  strokeLinecap="round"
                  strokeLinejoin="round"
                />
              </svg>
            ) : null}
            <span
              className={cn(
                "grid size-[22px] place-items-center border shadow-[0_1px_1px_rgba(20,32,27,0.04)]",
                step.kind === "condition" ? "rounded-[6px]" : step.kind === "break" ? "rounded-full" : "rounded-[7px]",
              )}
              style={{
                color: tone.color,
                borderColor: `color-mix(in srgb, ${tone.color} 24%, var(--line))`,
                background: `color-mix(in srgb, ${tone.color} 10%, var(--surface))`,
              }}
            >
              <Icon className="h-2.5 w-2.5" strokeWidth={2} />
            </span>
          </span>
        );
      })}
      {hidden > 0 ? <span className="ml-1 font-mono text-[10px] text-ink-4">+{hidden}</span> : null}
    </div>
  );
}
