import type { CSSProperties } from "react";

import { RuntimeLogo } from "@/components/brand/RuntimeLogo";
import { Gent } from "@/components/gent/Gent";
import type { GentExpression } from "@/components/gent/geometry";
import { EntityLink } from "@/components/ui/entity-link";
import { agentTint, agentWho } from "@/lib/agentIdentity";
import { TOOL_META, type AgentTool } from "@/lib/catalog";
import { cn } from "@/lib/cn";

/**
 * Agent avatar: rounded-square Gent whose tint is stably derived from the agent ID
 * (shape distinguishes agents from humans). Represents static identity on the
 * settings page only; live presence comes from the event stream and must not be faked here.
 */
export function AgentMark({
  agentId,
  name,
  size = 32,
  expression = "idle",
  className,
  style,
  showTitle = true,
}: {
  agentId: string;
  name: string;
  size?: number;
  expression?: GentExpression;
  className?: string;
  /** Extra inline styles, e.g. the stack's stacking order. */
  style?: CSSProperties;
  /** Turn off the native title when the parent already renders a tooltip, to avoid duplicates. */
  showTitle?: boolean;
}) {
  return (
    <span
      className={cn("ava ava-agent", className)}
      style={{ "--s": `${size}px`, "--tint": agentTint(agentId), ...style } as CSSProperties}
      title={showTitle ? name : undefined}
    >
      <Gent who={agentWho(agentId)} expression={expression} small={size <= 22} />
    </span>
  );
}

/** Tool badge: the tool's own brand mark plus its name, so a card says which runtime it runs on at a glance. */
export function ToolBadge({ tool, className }: { tool: AgentTool; className?: string }) {
  const meta = TOOL_META[tool];
  return (
    <span
      className={cn(
        "inline-flex h-[22px] flex-none items-center gap-1.5 rounded-xs bg-surface-3 pl-1 pr-2 text-tiny font-semibold text-ink-2",
        className,
      )}
    >
      <RuntimeLogo tool={tool} className="h-4 w-4" />
      {meta.name}
    </span>
  );
}

/**
 * Stacked agent avatars for list rows and rosters.
 *
 * `running` marks an agent that is executing right now: a soft halo, sized to the row, instead of
 * the presence ring that is drawn for full-size chips.
 */
export function AgentAvatarStack({
  agents,
  size = 24,
  interactive = false,
}: {
  agents: { id: string; name: string; running?: boolean }[];
  size?: number;
  /** When true, each avatar navigates to the corresponding agent detail page. */
  interactive?: boolean;
}) {
  return (
    <span className="flex items-center">
      {agents.map((agent, index) => {
        if (!interactive) {
          return (
            <AgentMark
              key={agent.id}
              agentId={agent.id}
              name={agent.name}
              size={size}
              expression={agent.running ? "working" : "idle"}
              className={cn("-ml-1.5 first:ml-0 ring-2 ring-surface", agent.running && "is-running")}
              // Earlier avatars sit above later ones, so executing agents lead the stack and keep their halos.
              style={{ zIndex: agents.length - index }}
            />
          );
        }
        return (
          <EntityLink
            key={agent.id}
            kind="agent"
            id={agent.id}
            name={agent.name}
            variant="avatar"
            className="-ml-1.5 first:ml-0 hover:z-30"
          >
            <AgentMark
              agentId={agent.id}
              name={agent.name}
              size={size}
              expression={agent.running ? "working" : "idle"}
              className={cn("ring-2 ring-surface", agent.running && "is-running")}
            />
          </EntityLink>
        );
      })}
    </span>
  );
}
