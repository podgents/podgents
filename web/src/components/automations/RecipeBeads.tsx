import { CircleStop, GitBranch, Repeat2, Sparkles, type LucideIcon } from "lucide-react";

import type { WorkflowStep } from "@/lib/workflows";
import { cn } from "@/lib/cn";

const BEAD_TONES: Record<string, { icon: LucideIcon; color: string }> = {
  agent: { icon: Sparkles, color: "var(--terra)" },
  condition: { icon: GitBranch, color: "var(--sky)" },
  loop: { icon: Repeat2, color: "var(--plum)" },
  break: { icon: CircleStop, color: "var(--amber)" },
};

/** A tiny recipe strip: the top-level rhythm of the flow, readable before opening it. */
export function RecipeBeads({ steps, limit = 6, className }: { steps: WorkflowStep[]; limit?: number; className?: string }) {
  const visible = steps.slice(0, limit);
  const hidden = Math.max(0, steps.length - visible.length);
  return (
    <div className={cn("flex items-center gap-1", className)} aria-hidden="true">
      {visible.map((step, index) => {
        const tone = BEAD_TONES[step.kind] ?? { icon: Sparkles, color: "var(--terra)" };
        const Icon = tone.icon;
        return (
          <span key={step.id} className="flex items-center gap-1">
            {index > 0 ? <span className="h-px w-2 bg-line-2" /> : null}
            <span
              className="grid size-5 place-items-center rounded-[6px] border"
              style={{
                color: tone.color,
                borderColor: `color-mix(in srgb, ${tone.color} 20%, var(--line))`,
                background: `color-mix(in srgb, ${tone.color} 8%, var(--surface))`,
              }}
            >
              <Icon className="h-2.5 w-2.5" strokeWidth={2} />
            </span>
          </span>
        );
      })}
      {hidden > 0 ? <span className="ml-0.5 text-[10px] text-ink-4">+{hidden}</span> : null}
    </div>
  );
}
