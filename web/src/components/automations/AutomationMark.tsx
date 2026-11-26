import {
  Bell,
  Bot,
  ChartNoAxesColumn,
  Cloud,
  Code2,
  Compass,
  Globe2,
  Hammer,
  Leaf,
  Mail,
  Moon,
  Palette,
  Rocket,
  Sparkles,
  Sun,
  Zap,
  type LucideIcon,
} from "lucide-react";

import type { WorkflowColor, WorkflowIcon } from "@/lib/workflows";
import { cn } from "@/lib/cn";

export const WORKFLOW_ICONS: Record<WorkflowIcon, LucideIcon> = {
  sparkles: Sparkles,
  bot: Bot,
  cloud: Cloud,
  leaf: Leaf,
  sun: Sun,
  moon: Moon,
  zap: Zap,
  globe: Globe2,
  palette: Palette,
  code: Code2,
  chart: ChartNoAxesColumn,
  mail: Mail,
  bell: Bell,
  compass: Compass,
  hammer: Hammer,
  rocket: Rocket,
};

export const WORKFLOW_COLOR_VARS: Record<WorkflowColor, string> = {
  terra: "var(--terra)",
  jade: "var(--jade)",
  sky: "var(--sky)",
  amber: "var(--amber)",
  plum: "var(--plum)",
  sage: "var(--sage)",
};

/**
 * The recipe's color identity: a flat tinted tile with a thin colored rim. It is used at three
 * sizes (gallery card, page header, step tile) so one glance ties a run back to its recipe.
 */
export function WorkflowMark({
  icon,
  color,
  size = 40,
  className,
}: {
  icon: WorkflowIcon;
  color: WorkflowColor;
  size?: number;
  className?: string;
}) {
  const Icon = WORKFLOW_ICONS[icon] ?? Sparkles;
  const tone = WORKFLOW_COLOR_VARS[color] ?? WORKFLOW_COLOR_VARS.terra;
  return (
    <span
      className={cn("grid flex-none place-items-center rounded-[13px] border", className)}
      style={{
        width: size,
        height: size,
        color: tone,
        borderColor: `color-mix(in srgb, ${tone} 22%, var(--line))`,
        background: `color-mix(in srgb, ${tone} 10%, var(--surface))`,
      }}
      aria-hidden="true"
    >
      <Icon style={{ width: size * 0.45, height: size * 0.45 }} strokeWidth={1.8} />
    </span>
  );
}
