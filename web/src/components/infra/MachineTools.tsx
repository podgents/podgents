import { useState } from "react";
import { Laptop, Server } from "lucide-react";

import { useI18n } from "@/lib/i18n";
import { TOOL_META, type Machine, type MachineTool } from "@/lib/catalog";
import { cn } from "@/lib/cn";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { QuotaCompactStrip } from "@/components/quota/QuotaSummary";
import { RuntimeLogo } from "@/components/brand/RuntimeLogo";
import { runtimeTone } from "./RuntimeDetail";

/** Max tool icons per card; the rest collapse into a +N popover so the row stays bounded. */
const VISIBLE_TOOLS = 5;

/**
 * Machine identity plate: the operating-system icon plus one presence dot.
 * The dot repeats the daemon state that also appears as text, so colour is never the only signal.
 */
export function MachinePlate({
  machine,
  revoked = false,
  size = 52,
}: {
  machine: Machine;
  revoked?: boolean;
  size?: number;
}) {
  const mac = machine.os.toLowerCase().includes("mac") || machine.os === "darwin";
  const Icon = mac ? Laptop : Server;
  const tone = revoked
    ? "bg-ink-4"
    : machine.daemon_state === "online"
      ? "bg-ok"
      : machine.daemon_state === "offline"
        ? "bg-ink-4"
        : "bg-warn";

  return (
    <span
      className="relative grid flex-none place-items-center rounded-[15px] border border-line bg-surface-2 text-ink-2"
      style={{ width: size, height: size }}
      aria-hidden="true"
    >
      <Icon style={{ width: Math.round(size * 0.4), height: Math.round(size * 0.4) }} />
      <span className={cn("absolute -bottom-0.5 -right-0.5 size-3 rounded-full border-2 border-surface", tone)} />
    </span>
  );
}

function ToolTile({ tool, onOpen }: { tool: MachineTool; onOpen: (tool: MachineTool) => void }) {
  const { t } = useI18n();
  const tone = runtimeTone(tool);
  const meta = TOOL_META[tool.tool];
  const quotaDot =
    tool.quota?.status === "exhausted"
      ? "bg-err"
      : tool.quota?.status === "warning"
        ? "bg-warn"
        : null;

  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <button
          type="button"
          className={cn("runtime-tile relative", tone !== "ok" && tone)}
          aria-label={t("infra.machine.tool.open", { name: meta.name })}
          aria-haspopup="dialog"
          onClick={(event) => {
            event.stopPropagation();
            onOpen(tool);
          }}
        >
          <RuntimeLogo tool={tool.tool} />
          {quotaDot ? (
            <span
              className={cn("absolute -right-0.5 -top-0.5 h-2 w-2 rounded-full border border-surface", quotaDot)}
              aria-hidden="true"
            />
          ) : null}
        </button>
      </TooltipTrigger>
      <TooltipContent className="flex flex-col gap-1">
        <span>{tool.version ? `${meta.name} ${tool.version}` : meta.name}</span>
        {tool.quota ? <QuotaCompactStrip quota={tool.quota} /> : null}
      </TooltipContent>
    </Tooltip>
  );
}

/**
 * Tool row for a machine: shows the first few tiles, the rest go in a +N popover.
 * Clicking any tile opens its detail dialog.
 */
export function ToolTiles({ tools, onOpen }: { tools: MachineTool[]; onOpen: (tool: MachineTool) => void }) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const visible = tools.slice(0, VISIBLE_TOOLS);
  const hidden = tools.slice(VISIBLE_TOOLS);

  if (tools.length === 0) {
    return <span className="text-tiny text-ink-4">{t("infra.machine.noTools")}</span>;
  }

  return (
    <div className="flex items-center gap-1.5">
      {visible.map((tool) => (
        <ToolTile key={tool.tool} tool={tool} onOpen={onOpen} />
      ))}
      {hidden.length > 0 ? (
        <Popover open={open} onOpenChange={setOpen}>
          <PopoverTrigger asChild>
            <button
              type="button"
              className="runtime-tile runtime-tile-more"
              aria-label={t("infra.machine.tool.more", { count: hidden.length })}
              title={t("infra.machine.tool.more", { count: hidden.length })}
              onClick={(event) => event.stopPropagation()}
            >
              +{hidden.length}
            </button>
          </PopoverTrigger>
          <PopoverContent align="start" sideOffset={6} className="w-auto p-2" onClick={(event) => event.stopPropagation()}>
            <div className="flex max-w-[168px] flex-wrap gap-1.5">
              {hidden.map((tool) => (
                <ToolTile
                  key={tool.tool}
                  tool={tool}
                  onOpen={(next) => {
                    setOpen(false);
                    onOpen(next);
                  }}
                />
              ))}
            </div>
          </PopoverContent>
        </Popover>
      ) : null}
    </div>
  );
}
