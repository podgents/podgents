import type { CSSProperties, ReactNode } from "react";

import { EntityAvatar } from "@/components/avatars/EntityAvatar";
import { RuntimeLogo } from "@/components/brand/RuntimeLogo";
import type { AgentTool } from "@/lib/catalog";
import { useI18n } from "@/lib/i18n";
import { useReducedMotion } from "@/providers/preferences";
import { PRESENCE_RULES, type PresenceState } from "@/lib/presence";
import { cn } from "@/lib/cn";
import { AGENT_TINT, FAMILY, resolveAgentAvatar, type GentWho } from "./geometry";
import { Gent } from "./Gent";

const BADGE_PATH: Record<Exclude<PresenceState, "idle">, ReactNode> = {
  thinking: <path d="M6 12h.01M12 12h.01M18 12h.01" />,
  working: <path d="M13 3 5 14h7l-1 7 8-11h-7z" fill="currentColor" stroke="none" />,
  done: <path d="M20 6 9 17l-5-5" />,
  silent: <path d="M6 12h12" />,
  waiting: <path d="M12 6v6l4 2" />,
  error: <path d="M12 6v7M12 18h.01" />,
};

export interface AgentAvatarProps {
  who: GentWho;
  /** Configured agent avatar value; Gent presets animate inline, other sources stay static inside the presence ring. */
  avatar?: string | null;
  /** Execution tool for direct-model participants; replaces the Gent figure with the runtime brand mark. */
  directModelTool?: AgentTool;
  size?: number;
  /** Presence state; omitted when there is no run info (avatar only). */
  state?: PresenceState;
  /** Real agent name; falls back to the family name when absent (display only). */
  name?: string;
  /** Disable looping animation (e.g. static display). */
  still?: boolean;
  showRing?: boolean;
  className?: string;
}

/**
 * Agent avatar: rounded-square Gent (or custom avatar) + status badge + outer ring while thinking/working.
 * Shape alone distinguishes agents from humans (humans use circular avatars).
 */
export function AgentAvatar({
  who,
  avatar,
  directModelTool,
  size = 32,
  state = "idle",
  still = false,
  showRing = true,
  className,
  name,
}: AgentAvatarProps) {
  const { t } = useI18n();
  // Reduced motion comes from system preference or product setting; either disables loops.
  // State is still conveyed by the badge icon and title text.
  const reduced = useReducedMotion();
  const motionOff = still || reduced;
  const family = FAMILY[who];
  const displayName = name ?? family.name;
  const rule = PRESENCE_RULES[state];
  const showBadge = state !== "idle";
  const ring = showRing && (state === "working" || state === "thinking");
  const resolved = resolveAgentAvatar(avatar);
  const small = size <= 22;
  const tint = resolved.kind === "preset" ? resolved.appearance.tint : AGENT_TINT[who];

  const rootStyle: CSSProperties =
    directModelTool || resolved.kind === "custom"
      ? ({ "--s": `${size}px` } as CSSProperties)
      : ({ "--s": `${size}px`, "--tint": tint } as CSSProperties);

  return (
    <span
      className={cn(
        "ava ava-agent",
        (directModelTool || resolved.kind === "custom") && "is-custom",
        directModelTool && "border border-line bg-surface-2 text-ink-2",
        className,
      )}
      style={rootStyle}
      title={`${displayName} · ${t(rule.labelKey)}`}
      data-avatar-preset={!directModelTool && resolved.kind === "preset" ? resolved.preset : undefined}
    >
      {ring && !motionOff ? <span className={cn("ava-ring", state)} /> : null}
      {directModelTool ? (
        <RuntimeLogo
          tool={directModelTool}
          className={cn("flex-none", size <= 18 ? "size-2.5" : size <= 22 ? "size-3" : "size-3.5")}
        />
      ) : resolved.kind === "custom" ? (
        <EntityAvatar
          value={resolved.value}
          name={displayName}
          size={size}
          showTitle={false}
          fallback={
            <span className="grid h-full w-full place-items-center" style={{ background: AGENT_TINT[who] }}>
              <Gent who={who} expression="idle" small={small} className="mt-[2%] h-[92%] w-[92%]" />
            </span>
          }
        />
      ) : resolved.kind === "preset" ? (
        <Gent
          who={who}
          appearance={resolved.appearance}
          expression={state === "idle" ? resolved.appearance.defaultExpression : rule.expression}
          animation={motionOff ? "" : rule.animations}
          small={small}
          hideDecor={size < 18}
        />
      ) : (
        <Gent who={who} expression={rule.expression} animation={motionOff ? "" : rule.animations} small={small} />
      )}
      {showBadge ? (
        <i className={cn("ava-badge", state)} title={t(rule.labelKey)}>
          <svg viewBox="0 0 24 24" aria-hidden="true">
            {BADGE_PATH[state as Exclude<PresenceState, "idle">]}
          </svg>
        </i>
      ) : null}
    </span>
  );
}

export interface AgentPresenceProps {
  who: GentWho;
  /** Configured agent avatar value. */
  avatar?: string | null;
  directModelTool?: AgentTool;
  state: PresenceState;
  /** Override the avatar name (e.g. show a short id when the event has only agent_id). */
  name?: string;
  /** Override the default status text (e.g. "awaiting approval"); badge and semantic color remain. */
  detail?: string;
  /** Turns the chip into a button, e.g. to open the agent's run detail. */
  onActivate?: () => void;
  /** Accessible name for the action; only used with `onActivate`. */
  activateLabel?: string;
  /** Navigates to the agent's detail route when `onActivate` is not supplied. */
  href?: string;
  className?: string;
}

/**
 * Presence chip (`.pres`).
 * Text comes from the presence-map label_key; thinking also shows typing dots.
 */
export function AgentPresence({ who, avatar, directModelTool, state, name, detail, onActivate, activateLabel, href, className }: AgentPresenceProps) {
  const { t } = useI18n();
  const rule = PRESENCE_RULES[state];
  const content = (
    <>
      <AgentAvatar who={who} avatar={avatar} directModelTool={directModelTool} size={28} state={state} name={name} />
      <span>
        <b>{name ?? FAMILY[who].name}</b>
        <small>
          {detail ?? t(rule.labelKey)}
          {state === "thinking" ? (
            <span className="typing" aria-hidden="true">
              <i />
              <i />
              <i />
            </span>
          ) : null}
        </small>
      </span>
    </>
  );

  if (onActivate) {
    // Keep the agent's name in the accessible name: the visible chip may be collapsed to just its avatar.
    const label = [name ?? FAMILY[who].name, activateLabel].filter(Boolean).join(" · ");
    return (
      <button
        type="button"
        className={cn("pres is-link", state, className)}
        data-agent={who}
        data-state={state}
        title={activateLabel}
        aria-label={label}
        onClick={onActivate}
      >
        {content}
      </button>
    );
  }

  if (href) {
    const label = name ?? FAMILY[who].name;
    return (
      <a
        href={href}
        className={cn("pres is-link", state, className)}
        data-agent={who}
        data-state={state}
        title={label}
        aria-label={label}
      >
        {content}
      </a>
    );
  }

  return (
    <span className={cn("pres", state, className)} data-agent={who} data-state={state}>
      {content}
    </span>
  );
}

