import { useEffect, useRef, useState } from "react";
import { Activity, Boxes, HardDrive, Layers } from "lucide-react";

import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { StatusDot } from "@/components/ui/pill";
import { useI18n } from "@/lib/i18n";
import { navigate } from "@/lib/router";
import { cn } from "@/lib/cn";

export interface FleetStatusFacts {
  attention: number;
  machines: { ready: number; total: number };
  nodes: { ready: number; total: number };
  clusters: { ready: number; total: number };
}

const ROWS: { key: "machines" | "nodes" | "clusters"; to: string; Icon: typeof HardDrive }[] = [
  { key: "machines", to: "infra/machines", Icon: HardDrive },
  // Nodes live inside their cluster, so their row opens the cluster list.
  { key: "nodes", to: "infra/clusters", Icon: Boxes },
  { key: "clusters", to: "infra/clusters", Icon: Layers },
];

/**
 * One-line fleet overview for the module toolbar: a single status icon that opens the
 * readiness of machines, nodes and clusters on hover or focus, each row jumping to where
 * those records are managed.
 */
export function FleetStatus({ facts }: { facts: FleetStatusFacts }) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const closeTimer = useRef<number | undefined>(undefined);

  const show = () => {
    window.clearTimeout(closeTimer.current);
    setOpen(true);
  };
  // Leaving the icon for the panel crosses a gap, so closing waits for a short beat.
  const hide = () => {
    closeTimer.current = window.setTimeout(() => setOpen(false), 120);
  };

  useEffect(() => () => window.clearTimeout(closeTimer.current), []);

  const degraded = facts.attention > 0;

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild>
        <button
          type="button"
          aria-label={t("infra.overview.status")}
          title={t("infra.overview.status")}
          onMouseEnter={show}
          onMouseLeave={hide}
          onClick={() => {
            window.clearTimeout(closeTimer.current);
            setOpen((current) => !current);
          }}
          className={cn(
            "grid size-[30px] flex-none place-items-center rounded-sm border border-line bg-surface transition-colors duration-150 hover:border-line-2 hover:bg-surface-2 focus-visible:outline-none focus-visible:shadow-ring",
            degraded ? "text-warn" : "text-ink-3 hover:text-ink",
          )}
        >
          <Activity className="h-4 w-4" aria-hidden="true" />
        </button>
      </PopoverTrigger>
      <PopoverContent
        align="end"
        sideOffset={6}
        className="w-[196px] p-1.5"
        onMouseEnter={show}
        onMouseLeave={hide}
        onOpenAutoFocus={(event) => event.preventDefault()}
      >
        {degraded ? (
          <div className="flex items-center gap-1.5 rounded-lg bg-warn-bg px-2 py-1.5 text-mini font-semibold text-warn">
            <StatusDot tone="warn" />
            <span>{t("infra.overview.attention", { count: facts.attention })}</span>
          </div>
        ) : null}
        <div className={cn("flex flex-col", degraded && "mt-1")}>
          {ROWS.map(({ key, to, Icon }) => {
            const { ready, total } = facts[key];
            const behind = ready < total;
            return (
              <button
                key={key}
                type="button"
                onClick={() => {
                  setOpen(false);
                  navigate(to);
                }}
                className="flex h-8 items-center gap-2 rounded-lg px-2 text-mini text-ink-2 transition-colors duration-150 hover:bg-surface-2 hover:text-ink focus-visible:outline-none focus-visible:shadow-ring"
              >
                <Icon className={cn("h-3.5 w-3.5 flex-none", behind ? "text-warn" : "text-ink-4")} aria-hidden="true" />
                <span className="min-w-0 flex-1 truncate text-left">{t(`infra.tab.${key}`)}</span>
                <span
                  className={cn(
                    "flex-none font-mono text-tiny tabular-nums",
                    behind ? "font-semibold text-warn" : "text-ink-3",
                  )}
                >
                  {ready}/{total}
                </span>
              </button>
            );
          })}
        </div>
      </PopoverContent>
    </Popover>
  );
}
