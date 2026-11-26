import { AlertTriangle, Lock, RefreshCw, WifiOff } from "lucide-react";
import type { ReactNode } from "react";

import { EmptyState, type EmptyStateSize } from "@/components/EmptyState";
import type { GentExpression, GentProp } from "@/components/gent/geometry";
import { GentLoader } from "@/components/gent/GentLoader";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { useI18n } from "@/lib/i18n";
import { cn } from "@/lib/cn";

/**
 * Unified waiting view: a centered Gent assemble loader (loader.assemble), no skeleton screens.
 * The label stays available to assistive technology only; the page area shows just the animation.
 */
export function LoadingPanel({ label, size = 64, className }: { label: string; size?: number; className?: string }) {
  return (
    <div className={cn("flex w-full items-center justify-center px-5 py-12", className)}>
      <GentLoader size={size} label={label} labelHidden />
    </div>
  );
}

export type StateKind = "loading" | "empty" | "error" | "offline" | "permission" | "notFound" | "unavailable";

const PRESET: Record<Exclude<StateKind, "loading">, { prop: GentProp | ""; expression: GentExpression; missing?: boolean }> = {
  empty: { prop: "bubble", expression: "idle" },
  error: { prop: "wrench", expression: "error" },
  offline: { prop: "cloud", expression: "worried" },
  permission: { prop: "lock", expression: "worried" },
  notFound: { prop: "tile", expression: "surprised", missing: true },
  unavailable: { prop: "plug", expression: "calm" },
};

export interface StatePanelProps {
  kind: StateKind;
  title: string;
  body?: string;
  action?: ReactNode;
  className?: string;
  /** Overrides the illustration, e.g. for a list empty state that fits the context better. */
  prop?: GentProp | "";
  expression?: GentExpression;
  /** `md` fills a page area; `sm` fits inside cards, dialogs and side panels. */
  size?: EmptyStateSize;
}

/**
 * Unified state view: loading, empty, error, offline, forbidden, 404 and "contract not provided".
 * Forbidden and empty data must be presented separately: a 403 is never shown as "no data".
 * Every kind shares one frame, one type scale and at most one action.
 */
export function StatePanel({ kind, title, body, action, className, prop, expression, size }: StatePanelProps) {
  if (kind === "loading") {
    return <LoadingPanel label={title} className={className} />;
  }
  const preset = PRESET[kind];
  return (
    <EmptyState
      title={title}
      body={body}
      prop={prop ?? preset.prop}
      expression={expression ?? preset.expression}
      missing={preset.missing}
      size={size}
      action={action}
      className={className}
    />
  );
}

export interface InlineStateProps {
  kind: Exclude<StateKind, "loading">;
  title: string;
  body?: string;
  onRetry?: () => void;
  action?: ReactNode;
  className?: string;
}

/** Inline offline/permission notice on a page, shown next to the content instead of taking over the screen. */
export function InlineState({ kind, title, body, onRetry, action, className }: InlineStateProps) {
  const { t } = useI18n();
  const Icon = kind === "permission" ? Lock : kind === "offline" ? WifiOff : AlertTriangle;

  return (
    <Alert variant={kind === "permission" ? "warning" : "destructive"} className={cn("items-start", className)}>
      <Icon className={cn("ic mt-0.5 flex-none", kind === "permission" ? "text-warn" : "text-err")} aria-hidden="true" />
      <div className="min-w-0 flex-1">
        <AlertTitle>{title}</AlertTitle>
        {body ? <AlertDescription className="mt-0.5">{body}</AlertDescription> : null}
      </div>
      {action}
      {onRetry ? (
        <Button size="sm" onClick={onRetry} className="flex-none">
          <RefreshCw className="ic" aria-hidden="true" />
          {t("error.retry")}
        </Button>
      ) : null}
    </Alert>
  );
}
