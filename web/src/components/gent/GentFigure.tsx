import { cn } from "@/lib/cn";
import {
  GentHead,
  GentPropArt,
  type GentAnimation,
  type GentExpression,
  type GentProp,
  type GentWho,
} from "./geometry";

export type GentPose = "idle" | "wave" | "sleep";

export interface GentFigureProps {
  who?: GentWho;
  expression?: GentExpression;
  prop?: GentProp | "";
  pose?: GentPose;
  /** Render width in px; height follows the viewBox aspect ratio. */
  width?: number;
  /** Missing puzzle piece (404 illustration). */
  missing?: number | boolean | null;
  animation?: GentAnimation;
  className?: string;
}

/**
 * Full-body illustration for empty states, onboarding, and error pages.
 * Geometry matches the prototype; prop selects the prop, pose selects the pose (wave, sleep).
 */
export function GentFigure({
  who = "gent",
  expression = "idle",
  prop = "",
  pose = "idle",
  width = 200,
  missing,
  animation = "",
  className,
}: GentFigureProps) {
  const hasProp = prop !== "";
  const viewBox = hasProp ? "-14 -30 214 160" : "-14 -14 148 144";
  const dark = "#0F2C25";

  return (
    <svg
      className={cn("gent", "gent-fig", `ts-${expression}`, `ts-pose-${pose}`, animation ? `ts-anim-${animation}` : null, className)}
      viewBox={viewBox}
      width={width}
      aria-hidden="true"
    >
      <ellipse className="ts-shadow" cx={60} cy={122} rx={40} ry={5} fill="#173F35" opacity={0.1} />
      <g className="ts-bob">
        <rect x={34} y={104} width={18} height={12} rx={6} fill={dark} />
        <rect x={68} y={104} width={18} height={12} rx={6} fill={dark} />
        {pose === "wave" ? (
          <g className="ts-arm-wave">
            <rect x={-2} y={40} width={12} height={28} rx={6} fill={dark} transform="rotate(-35 8 66)" />
          </g>
        ) : (
          <rect x={3} y={64} width={11} height={24} rx={5.5} fill={dark} transform="rotate(12 8 66)" />
        )}
        {hasProp ? (
          <rect x={106} y={62} width={11} height={24} rx={5.5} fill={dark} transform="rotate(-48 112 66)" />
        ) : (
          <rect x={106} y={64} width={11} height={24} rx={5.5} fill={dark} transform="rotate(-12 112 66)" />
        )}
        <GentHead who={who} expression={expression} small={false} missing={missing} />
      </g>
      {hasProp ? <GentPropArt prop={prop as GentProp} /> : null}
    </svg>
  );
}

