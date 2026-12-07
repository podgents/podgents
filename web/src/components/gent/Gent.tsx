import { cn } from "@/lib/cn";
import { GentHead, type GentAnimation, type GentAppearance, type GentExpression, type GentWho } from "./geometry";

export interface GentProps {
  who?: GentWho;
  /** Optional explicit preset appearance overriding `FAMILY[who]`. */
  appearance?: GentAppearance;
  expression?: GentExpression;
  /** Suffix of the looping animation id: thinking / working / waiting / error. */
  animation?: GentAnimation;
  /** Auto-simplified at ≤ 22px (drops antenna, blush, and highlight unless `hideDecor` overrides). */
  small?: boolean;
  /** Keeps or hides antenna and accessory independently from face simplification. */
  hideDecor?: boolean;
  className?: string;
}

/**
 * Gent avatar (square svg).
 * Animations are only attached when the caller passes animation, so it never looks busy without a run.
 */
export function Gent({
  who = "gent",
  appearance,
  expression = "idle",
  animation = "",
  small = false,
  hideDecor,
  className,
}: GentProps) {
  const tallAntenna = appearance?.antenna === "party" || appearance?.antenna === "wifi";
  const viewBox = appearance ? (tallAntenna ? "-8 -14 136 136" : "-4 -8 128 128") : "0 -4 120 124";
  return (
    <svg
      className={cn("gent", `ts-${expression}`, animation ? `ts-anim-${animation}` : null, className)}
      viewBox={viewBox}
      aria-hidden="true"
    >
      <GentHead
        who={who}
        appearance={appearance}
        expression={expression}
        small={small}
        hideDecor={hideDecor}
      />
    </svg>
  );
}
