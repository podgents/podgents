import type { MouseEvent, ReactNode } from "react";
import {
  Bot,
  Boxes,
  Folder,
  HardDrive,
  Layers,
  MessageSquare,
  Network,
  Package,
  Sparkles,
} from "lucide-react";

import { cn } from "@/lib/cn";
import { entityHref, type EntityKind, type EntityRouteOptions } from "@/lib/entityRoutes";

export type EntityLinkVariant = "inline" | "chip" | "pill" | "avatar" | "plain";

export interface EntityLinkProps {
  kind: EntityKind;
  id?: string | null;
  /** Visible text when `children` is not provided; also used for default accessible labeling. */
  name?: string;
  /** Optional accessible label override. */
  label?: string;
  /** Optional tooltip title. */
  title?: string;
  /** Visual treatment: inline text link, bordered chip, inset pill, avatar wrapper, or unstyled anchor. */
  variant?: EntityLinkVariant;
  /** Show the canonical small monochrome icon for `kind` ahead of `name`/`children` (chip/pill/inline). */
  showIcon?: boolean;
  /** Optional custom leading icon or avatar rendered before the text. */
  icon?: ReactNode;
  /** Optional trailing element (e.g. status dot or count). */
  trailing?: ReactNode;
  /** Route sub-options such as app tab or environment scope. */
  routeOptions?: EntityRouteOptions;
  /** Stop click propagation so nested links inside clickable cards do not trigger parent handlers. */
  stopPropagation?: boolean;
  /** Elevate above card overlay links (`pointer-events-auto relative z-20`). */
  interactive?: boolean;
  /** Additional click handler invoked before navigation. */
  onClick?: (event: MouseEvent<HTMLAnchorElement>) => void;
  className?: string;
  children?: ReactNode;
}

const ENTITY_ICONS: Record<EntityKind, typeof Bot> = {
  topic: MessageSquare,
  agent: Bot,
  app: Package,
  project: Folder,
  group: Boxes,
  automation: Sparkles,
  machine: HardDrive,
  cluster: Network,
  environment: Layers,
};

const VARIANT_CLASSES: Record<EntityLinkVariant, string> = {
  inline:
    "inline-flex min-w-0 max-w-full items-center gap-1 rounded-[4px] text-inherit transition-colors duration-150 hover:text-brand-soft-ink hover:underline decoration-brand-400/50 underline-offset-2 focus-visible:outline-none focus-visible:shadow-ring",
  chip:
    "inline-flex min-w-0 max-w-full items-center gap-1.5 rounded-lg border border-line bg-surface px-2 py-0.5 text-micro font-medium text-ink-2 transition-colors duration-150 hover:border-brand-400/45 hover:bg-surface-2 hover:text-ink focus-visible:outline-none focus-visible:shadow-ring",
  pill:
    "console-inset-tile console-inset-tile-interactive inline-flex min-w-0 max-w-full items-center gap-1.5 rounded-pill px-2 py-0.5 text-micro font-medium text-ink-2 hover:text-ink focus-visible:outline-none focus-visible:shadow-ring",
  avatar:
    "inline-flex flex-none items-center rounded-full transition-transform duration-150 hover:-translate-y-0.5 focus-visible:outline-none focus-visible:shadow-ring",
  plain:
    "transition-colors duration-150 focus-visible:outline-none focus-visible:shadow-ring",
};

/**
 * Canonical clickable link for any navigable workspace entity (Agent, App, Topic, Project,
 * WorkGroup, Automation, Machine, Cluster, Environment).
 *
 * Uses a semantic `<a>` element for native keyboard navigation, right-click copy, and
 * Cmd/Ctrl-click new-tab opening. Falls back cleanly to a non-interactive `<span>` when no
 * target `id` is available.
 */
export function EntityLink({
  kind,
  id,
  name,
  label,
  title,
  variant = "inline",
  showIcon = false,
  icon,
  trailing,
  routeOptions,
  stopPropagation = true,
  interactive = true,
  onClick,
  className,
  children,
}: EntityLinkProps) {
  const href = entityHref(kind, id, routeOptions);
  const Icon = showIcon ? ENTITY_ICONS[kind] : undefined;
  const leading = icon ?? (Icon ? <Icon className="h-3 w-3 flex-none text-ink-4" aria-hidden="true" /> : null);
  const content = (
    <>
      {leading}
      {children ?? (name ? <span className="truncate">{name}</span> : null)}
      {trailing}
    </>
  );

  if (!href) {
    return (
      <span
        title={title ?? name}
        className={cn(
          "inline-flex min-w-0 max-w-full items-center gap-1.5",
          variant === "chip" && "rounded-lg border border-line bg-surface px-2 py-0.5 text-micro text-ink-3",
          variant === "pill" && "console-inset-tile rounded-pill px-2 py-0.5 text-micro text-ink-3",
          className,
        )}
      >
        {content}
      </span>
    );
  }

  return (
    <a
      href={href}
      aria-label={label ?? (variant === "avatar" ? name : undefined)}
      title={title ?? name}
      data-entity-kind={kind}
      data-entity-id={id ?? undefined}
      onClick={(event) => {
        if (stopPropagation) event.stopPropagation();
        onClick?.(event);
      }}
      className={cn(
        VARIANT_CLASSES[variant],
        interactive && "pointer-events-auto relative z-20",
        className,
      )}
    >
      {content}
    </a>
  );
}
