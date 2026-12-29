import { Cpu } from "lucide-react";

import { RuntimeLogo } from "@/components/brand/RuntimeLogo";
import type { AgentTool } from "@/lib/catalog";
import { cn } from "@/lib/cn";

export interface DirectModelAvatarProps {
  tool?: AgentTool;
  name?: string;
  size?: number;
  className?: string;
}

/** Compact runtime-branded avatar badge for topic-scoped direct-model participants. */
export function DirectModelAvatar({ tool, name, size = 24, className }: DirectModelAvatarProps) {
  const iconClass = size <= 20 ? "size-3" : "size-3.5";
  return (
    <span
      title={name}
      aria-hidden="true"
      style={{ width: size, height: size }}
      className={cn(
        "inline-grid flex-none place-items-center rounded-full border border-line bg-surface-2 text-ink-2",
        className,
      )}
    >
      {tool ? (
        <RuntimeLogo tool={tool} className={cn("flex-none", iconClass)} />
      ) : (
        <Cpu className={cn("flex-none", iconClass)} aria-hidden="true" />
      )}
    </span>
  );
}
