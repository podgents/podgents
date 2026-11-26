import type { CSSProperties } from "react";

import { useReducedMotion } from "@/providers/preferences";
import { cn } from "@/lib/cn";
import { GentHead } from "./geometry";

export interface GentLoaderProps {
  size?: number;
  /** Real progress or scene label; do not hardcode a progress percentage. */
  label?: string;
  /** Keep the label for assistive technology only. */
  labelHidden?: boolean;
  /** Force static rendering (e.g. already rendered in a no-motion environment). */
  still?: boolean;
}

/**
 * Assemble loader: four pieces settle in sequence, center face and antenna light up last
 * (loader.assemble, full 2200ms cycle).
 *
 * With reduced motion no animation class is added: the pieces settle statically and the label
 * remains available, so nothing depends on "playing the last frame" and pieces never freeze mid-transform.
 */
export function GentLoader({ size = 72, label, labelHidden = false, still = false }: GentLoaderProps) {
  const reduced = useReducedMotion();
  const isStill = still || reduced;

  return (
    <div
      className="ts-loader"
      role="status"
      aria-live="polite"
      aria-label={labelHidden ? label : undefined}
      style={{ "--sz": `${size}px` } as CSSProperties}
    >
      <svg
        className={cn("gent", !isStill && "ts-assemble")}
        viewBox="0 -4 120 124"
        width={size}
        height={size}
        aria-hidden="true"
      >
        <GentHead who="gent" expression="idle" small={false} />
      </svg>
      {label && !labelHidden ? <span className="ts-loader-label">{label}</span> : null}
    </div>
  );
}
