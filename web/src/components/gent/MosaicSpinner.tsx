import type { CSSProperties } from "react";

import { cn } from "@/lib/cn";

export interface MosaicSpinnerProps {
  size?: number;
  className?: string;
  label?: string;
}

/**
 * Inline mosaic spinner (spinner.mosaic, 1000ms, four tiles staggered by 250ms).
 * Animation stops under reduced motion; static tiles and adjacent text remain.
 */
export function MosaicSpinner({ size = 14, className, label }: MosaicSpinnerProps) {
  return (
    <span
      className={cn("mosaic-spin", className)}
      style={{ "--sz": `${size}px` } as CSSProperties}
      role={label ? "status" : undefined}
      aria-label={label}
      aria-hidden={label ? undefined : true}
    >
      <i />
      <i />
      <i />
      <i />
    </span>
  );
}

