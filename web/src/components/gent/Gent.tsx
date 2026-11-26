import { cn } from "@/lib/cn";
import { GentHead, type GentAnimation, type GentExpression, type GentWho } from "./geometry";

export interface GentProps {
  who?: GentWho;
  expression?: GentExpression;
  /** Suffix of the looping animation id: thinking / working / waiting / error. */
  animation?: GentAnimation;
  /** Auto-simplified at ≤ 22px (drops antenna, blush, and highlight). */
  small?: boolean;
  className?: string;
}

/**
 * Gent avatar (square svg).
 * Animations are only attached when the caller passes animation, so it never looks busy without a run.
 */
export function Gent({ who = "gent", expression = "idle", animation = "", small = false, className }: GentProps) {
  return (
    <svg
      className={cn("gent", `ts-${expression}`, animation ? `ts-anim-${animation}` : null, className)}
      viewBox="0 -4 120 124"
      aria-hidden="true"
    >
      <GentHead who={who} expression={expression} small={small} />
    </svg>
  );
}
