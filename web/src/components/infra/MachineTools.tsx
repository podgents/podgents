import { memo, useState } from "react";
import { Laptop, Server } from "lucide-react";

import { useI18n } from "@/lib/i18n";
import { TOOL_META, type Machine, type MachineTool } from "@/lib/catalog";
import { cn } from "@/lib/cn";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { QuotaCompactStrip } from "@/components/quota/QuotaSummary";
import { RuntimeLogo } from "@/components/brand/RuntimeLogo";
import { runtimeTone } from "./RuntimeDetail";

const VISIBLE_TOOLS = 5;

/** Machine identity icon plate with OS glyph and daemon presence indicator dot. */
export const MachinePlate = memo(function MachinePlate({
  machine, revoked = false, size = 52,
}: {
  machine: Machine; revoked?: boolean; size?: number;
}) {
  const Icon = machine.os.toLowerCase().includes("mac") || machine.os === "darwin" ? Laptop : Server;
  const tone = revoked || machine.daemon_state === "offline" ? "bg-ink-4" : machine.daemon_state === "online" ? "bg-ok" : "bg-warn";
  const glyph = Math.round(size * 0.4);
  return (
    <span className="relative grid flex-none place-items-center rounded-[15px] border border-line bg-surface-2 text-ink-2" style={{ width: size, height: size }} aria-hidden="true">
      <Icon style={{ width: glyph, height: glyph }} />
      <span className={cn("absolute -bottom-0.5 -right-0.5 size-3 rounded-full border-2 border-surface", tone)} />
    </span>
  );
});

function ToolTile({ tool, onOpen }: { tool: MachineTool; onOpen: (tool: MachineTool) => void }) {
  const { t } = useI18n();
  const tone = runtimeTone(tool);
  const meta = TOOL_META[tool.tool];
  const quotaDot = tool.quota?.status === "exhausted" ? "bg-err" : tool.quota?.status === "warning" ? "bg-warn" : null;
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <button
          type="button"
          className={cn("runtime-tile relative", tone !== "ok" && tone)}
          aria-label={t("infra.machine.tool.open", { name: meta.name })}
          aria-haspopup="dialog"
          onClick={(e) => { e.stopPropagation(); onOpen(tool); }}
        >
          <RuntimeLogo tool={tool.tool} />
          {quotaDot ? <span className={cn("absolute -right-0.5 -top-0.5 h-2 w-2 rounded-full border border-surface", quotaDot)} aria-hidden="true" /> : null}
        </button>
      </TooltipTrigger>
      <TooltipContent className="flex flex-col gap-1">
        <span>{tool.version ? `${meta.name} ${tool.version}` : meta.name}</span>
        {tool.quota ? <QuotaCompactStrip quota={tool.quota} /> : null}
      </TooltipContent>
    </Tooltip>
  );
}

/** Compact row of installed runtime tool tiles with overflow popover. */
export const ToolTiles = memo(function ToolTiles({ tools, onOpen }: { tools: MachineTool[]; onOpen: (tool: MachineTool) => void }) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  if (tools.length === 0) return <span className="text-tiny text-ink-4">{t("infra.machine.noTools")}</span>;
  const visible = tools.slice(0, VISIBLE_TOOLS);
  const hidden = tools.slice(VISIBLE_TOOLS);
  return (
    <div className="flex items-center gap-1.5">
      {visible.map((tool) => <ToolTile key={tool.tool} tool={tool} onOpen={onOpen} />)}
      {hidden.length > 0 ? (
        <Popover open={open} onOpenChange={setOpen}>
          <PopoverTrigger asChild>
            <button type="button" className="runtime-tile runtime-tile-more" aria-label={t("infra.machine.tool.more", { count: hidden.length })} title={t("infra.machine.tool.more", { count: hidden.length })} onClick={(e) => e.stopPropagation()}>
              +{hidden.length}
            </button>
          </PopoverTrigger>
          <PopoverContent align="start" sideOffset={6} className="w-auto p-2" onClick={(e) => e.stopPropagation()}>
            <div className="flex max-w-[168px] flex-wrap gap-1.5">
              {hidden.map((tool) => <ToolTile key={tool.tool} tool={tool} onOpen={(next) => { setOpen(false); onOpen(next); }} />)}
            </div>
          </PopoverContent>
        </Popover>
      ) : null}
    </div>
  );
});
