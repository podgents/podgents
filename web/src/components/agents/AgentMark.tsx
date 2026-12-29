import type { CSSProperties } from "react";

import { EntityAvatar } from "@/components/avatars/EntityAvatar";
import { RuntimeLogo } from "@/components/brand/RuntimeLogo";
import { Gent } from "@/components/gent/Gent";
import { resolveAgentAvatar, type GentExpression } from "@/components/gent/geometry";
import { EntityLink } from "@/components/ui/entity-link";
import { agentTint, agentWho } from "@/lib/agentIdentity";
import { TOOL_META, type AgentTool } from "@/lib/catalog";
import { cn } from "@/lib/cn";

/**
 * Agent avatar: rounded-square Gent (or configured custom avatar) whose fallback tint
 * is stably derived from the agent ID (shape distinguishes agents from humans).
 */
export function AgentMark({
  agentId,
  name,
  avatar,
  directModelTool,
  size = 32,
  expression = "idle",
  className,
  style,
  showTitle = true,
}: {
  agentId: string;
  name: string;
  avatar?: string | null;
  directModelTool?: AgentTool;
  size?: number;
  expression?: GentExpression;
  className?: string;
  /** Extra inline styles, e.g. the stack's stacking order. */
  style?: CSSProperties;
  /** Turn off the native title when the parent already renders a tooltip, to avoid duplicates. */
  showTitle?: boolean;
}) {
  if (directModelTool) {
    const iconClass = size <= 18 ? "size-2.5" : size <= 22 ? "size-3" : "size-3.5";
    return (
      <span
        className={cn(
          "ava ava-agent is-custom border border-line bg-surface-2 text-ink-2",
          className,
        )}
        style={{ "--s": `${size}px`, ...style } as CSSProperties}
        title={showTitle ? name : undefined}
      >
        <RuntimeLogo tool={directModelTool} className={cn("flex-none", iconClass)} />
      </span>
    );
  }
  const who = agentWho(agentId);
  const fallbackTint = agentTint(agentId);
  const resolved = resolveAgentAvatar(avatar);
  const small = size <= 22;
  const tint = resolved.kind === "preset" ? resolved.appearance.tint : fallbackTint;

  const rootStyle: CSSProperties =
    resolved.kind === "custom"
      ? ({ "--s": `${size}px`, ...style } as CSSProperties)
      : ({ "--s": `${size}px`, "--tint": tint, ...style } as CSSProperties);

  return (
    <span
      className={cn("ava ava-agent", resolved.kind === "custom" && "is-custom", className)}
      style={rootStyle}
      title={showTitle ? name : undefined}
      data-avatar-preset={resolved.kind === "preset" ? resolved.preset : undefined}
    >
      {resolved.kind === "custom" ? (
        <EntityAvatar
          value={resolved.value}
          name={name}
          size={size}
          showTitle={false}
          fallback={
            <span className="grid h-full w-full place-items-center" style={{ background: fallbackTint }}>
              <Gent who={who} expression="idle" small={small} className="mt-[2%] h-[92%] w-[92%]" />
            </span>
          }
        />
      ) : resolved.kind === "preset" ? (
        <Gent
          who={who}
          appearance={resolved.appearance}
          expression={expression !== "idle" ? expression : resolved.appearance.defaultExpression}
          small={small}
          hideDecor={size < 18}
        />
      ) : (
        <Gent who={who} expression={expression} small={small} />
      )}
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
  agents: { id: string; name: string; avatar?: string | null; directModelTool?: AgentTool; isDirectModel?: boolean; running?: boolean }[];
  size?: number;
  /** When true, each avatar navigates to the corresponding agent detail page. */
  interactive?: boolean;
}) {
  return (
    <span className="flex items-center">
      {agents.map((agent, index) => {
        if (!interactive || agent.isDirectModel || agent.directModelTool) {
          return (
            <AgentMark
              key={agent.id}
              agentId={agent.id}
              name={agent.name}
              avatar={agent.avatar}
              directModelTool={agent.directModelTool}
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
              avatar={agent.avatar}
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
