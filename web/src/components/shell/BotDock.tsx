import { lazy, Suspense, useEffect, useMemo, useRef, useState } from "react";
import { Bot, X } from "lucide-react";

import { AgentMark } from "@/components/agents/AgentMark";
import { EntityAvatar } from "@/components/avatars/EntityAvatar";
import { GentLoader } from "@/components/gent/GentLoader";
import type { GentExpression } from "@/components/gent/geometry";
import { useCommands, type CommandItem } from "@/components/shell/CommandRegistryContext";
import { Button } from "@/components/ui/button";
import { StatusDot } from "@/components/ui/pill";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { botStateTone, type BotState } from "@/lib/bot";
import type { Agent } from "@/lib/catalog";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";
import { navigate } from "@/lib/router";
import { botStatePriority, useOptionalBotDock, type BotDockValue } from "@/providers/botDock";
import { useOptionalTopicDrawer } from "@/providers/topicDrawer";
import { useUnread } from "@/providers/unread";

const MAX_VISIBLE_BOTS = 3;

/**
 * Code-split the drawer workbench so keeping Bots docked in the top bar
 * does not pull MessageStream or CodeMirror into the initial shell bundle.
 */
const BotWorkbench = lazy(() =>
  import("@/components/bot/BotWorkbench").then((module) => ({ default: module.BotWorkbench })),
);

function isApplePlatform(): boolean {
  if (typeof navigator === "undefined") return true;
  return /mac|iphone|ipad|ipod/i.test(navigator.platform || navigator.userAgent || "");
}

function botExpression(state: BotState): GentExpression {
  switch (state) {
    case "working":
    case "queued":
      return "working";
    case "needs_you":
      return "surprised";
    case "budget_reached":
      return "worried";
    case "paused":
    case "offline":
    case "disabled":
      return "sleepy";
    case "sleeping":
    default:
      return "idle";
  }
}

function isLiveWorking(state: BotState): boolean {
  return state === "working" || state === "queued";
}

function needsAttention(state: BotState): boolean {
  return state === "needs_you" || state === "budget_reached";
}

/** Selects up to `limit` Bots for the topbar cluster while preserving stable relative order. */
function selectVisibleBots(bots: readonly Agent[], openBotId: string | null, limit = MAX_VISIBLE_BOTS): Agent[] {
  if (bots.length <= limit) return [...bots];
  const scored = bots.map((agent, index) => ({
    agent,
    index,
    priority:
      (agent.id === openBotId ? 10 : 0) +
      botStatePriority(agent.bot?.state),
  }));
  const chosen = new Set(
    [...scored]
      .sort((a, b) => b.priority - a.priority || a.index - b.index)
      .slice(0, limit)
      .map((item) => item.agent.id),
  );
  return bots.filter((agent) => chosen.has(agent.id));
}

function BotDockAvatar({
  agent,
  size = 24,
  unread = false,
}: {
  agent: Agent;
  size?: number;
  unread?: boolean;
}) {
  const state = agent.bot?.state ?? "sleeping";
  const tone = botStateTone(state);
  const working = isLiveWorking(state);
  const attention = needsAttention(state);
  const dotClass = unread
    ? "is-unread is-ping"
    : attention
      ? "is-warn is-ping"
      : tone === "ok"
        ? "is-ok"
        : tone === "run"
          ? "is-run"
          : tone === "idle"
            ? "is-idle"
            : "is-off";

  return (
    <span className="bot-dock-ava" aria-hidden="true">
      {working ? <span className="bot-dock-orbit" /> : null}
      <EntityAvatar
        value={agent.avatar}
        name={agent.name}
        size={size}
        showTitle={false}
        fallback={
          <AgentMark
            agentId={agent.id}
            name={agent.name}
            size={size}
            expression={botExpression(state)}
            showTitle={false}
          />
        }
      />
      <span className={cn("bot-dock-dot", dotClass)} />
    </span>
  );
}

function WorkingWave() {
  return (
    <span className="bot-dock-wave" aria-hidden="true">
      <i />
      <i />
      <i />
    </span>
  );
}

/**
 * Persistent topbar entry point for enabled workspace Bots.
 *
 * Renders as a kinetic single-Bot capsule or an expandable multi-Bot dock on desktop,
 * and as a compact live avatar trigger on mobile headers and the Console bottom dock.
 */
export function TopbarBotDock({
  compact = false,
  className,
}: {
  compact?: boolean;
  className?: string;
}) {
  const dock = useOptionalBotDock();
  const unread = useUnread();
  const { t } = useI18n();
  const [moreOpen, setMoreOpen] = useState(false);

  const shortcut = useMemo(() => (isApplePlatform() ? "⌘." : "Ctrl+."), []);

  if (!dock || dock.bots.length === 0) return null;

  const { bots, open, activeBotId, toggleBot, openBot } = dock;

  const isUnread = (agent: Agent) =>
    Boolean(agent.bot?.home_topic_id && unread.isUnread(agent.bot.home_topic_id) && !(open && activeBotId === agent.id));

  if (compact) {
    const primary =
      (open && activeBotId ? bots.find((item) => item.id === activeBotId) : null) ??
      bots.find((item) => needsAttention(item.bot?.state ?? "sleeping")) ??
      bots.find((item) => isLiveWorking(item.bot?.state ?? "sleeping")) ??
      bots.find((item) => isUnread(item)) ??
      bots.find((item) => item.id === activeBotId) ??
      bots[0]!;
    const primaryState = primary.bot?.state ?? "sleeping";
    const anyUnread = bots.some((item) => isUnread(item));
    const label = t("bot.dock.openShortcut", {
      name: primary.name,
      state: t(`bot.state.${primaryState}`),
      shortcut,
    });

    return (
      <button
        type="button"
        data-bot-dock="compact"
        data-open={open ? "true" : "false"}
        data-state={primaryState}
        aria-label={label}
        aria-expanded={open}
        title={label}
        onClick={() => toggleBot(primary.id)}
        className={cn(
          "bot-dock-compact size-8 text-ink-2 hover:bg-surface-3/80 hover:text-ink focus-visible:outline-none focus-visible:shadow-ring",
          open && "bg-sage-100/80 text-ink",
          className,
        )}
      >
        <BotDockAvatar agent={primary} size={22} unread={anyUnread} />
      </button>
    );
  }

  if (bots.length === 1) {
    const bot = bots[0]!;
    const state = bot.bot?.state ?? "sleeping";
    const isOpen = open && activeBotId === bot.id;
    const unreadFlag = isUnread(bot);
    const working = isLiveWorking(state);
    const label = t("bot.dock.openShortcut", {
      name: bot.name,
      state: t(`bot.state.${state}`),
      shortcut,
    });

    return (
      <Tooltip>
        <TooltipTrigger asChild>
          <button
            type="button"
            data-bot-dock="single"
            data-bot-id={bot.id}
            data-open={isOpen ? "true" : "false"}
            data-state={state}
            aria-label={label}
            aria-expanded={isOpen}
            onClick={() => toggleBot(bot.id)}
            className={cn("bot-dock-pill focus-visible:outline-none focus-visible:shadow-ring", className)}
          >
            <BotDockAvatar agent={bot} size={24} unread={unreadFlag} />
            <span className="max-w-[116px] truncate text-mini font-medium text-ink">{bot.name}</span>
            {working ? <WorkingWave /> : null}
          </button>
        </TooltipTrigger>
        <TooltipContent side="bottom" className="flex items-center gap-2">
          <span>
            {bot.name} · {t(`bot.state.${state}`)}
          </span>
          <kbd>{shortcut}</kbd>
        </TooltipContent>
      </Tooltip>
    );
  }

  const visibleBots = selectVisibleBots(bots, open ? activeBotId : null, MAX_VISIBLE_BOTS);
  const overflowCount = Math.max(0, bots.length - visibleBots.length);
  const featuredId = open
    ? null
    : (visibleBots.find((item) => needsAttention(item.bot?.state ?? "sleeping"))?.id ??
      visibleBots.find((item) => isLiveWorking(item.bot?.state ?? "sleeping"))?.id ??
      null);

  return (
    <div
      role="group"
      aria-label={t("bot.dock.label")}
      data-bot-dock="cluster"
      className={cn("bot-dock-cluster", className)}
    >
      {visibleBots.map((bot) => {
        const state = bot.bot?.state ?? "sleeping";
        const isOpen = open && activeBotId === bot.id;
        const featured = featuredId === bot.id;
        const unreadFlag = isUnread(bot);
        const working = isLiveWorking(state);
        const label = t("bot.dock.openShortcut", {
          name: bot.name,
          state: t(`bot.state.${state}`),
          shortcut,
        });

        return (
          <Tooltip key={bot.id}>
            <TooltipTrigger asChild>
              <button
                type="button"
                data-bot-id={bot.id}
                data-open={isOpen ? "true" : "false"}
                data-featured={featured ? "true" : "false"}
                data-state={state}
                aria-label={label}
                aria-expanded={isOpen}
                onClick={() => toggleBot(bot.id)}
                className="bot-dock-chip focus-visible:outline-none focus-visible:shadow-ring"
              >
                <BotDockAvatar agent={bot} size={22} unread={unreadFlag} />
                <span className="bot-dock-chip-label">
                  <span className="max-w-[92px] truncate text-mini font-medium text-ink">{bot.name}</span>
                  {working ? <WorkingWave /> : null}
                </span>
              </button>
            </TooltipTrigger>
            <TooltipContent side="bottom" className="flex items-center gap-2">
              <span>
                {bot.name} · {t(`bot.state.${state}`)}
              </span>
              <kbd>{shortcut}</kbd>
            </TooltipContent>
          </Tooltip>
        );
      })}

      {overflowCount > 0 ? (
        <Popover open={moreOpen} onOpenChange={setMoreOpen}>
          <PopoverTrigger asChild>
            <button
              type="button"
              aria-label={t("bot.dock.more", { count: overflowCount })}
              title={t("bot.dock.more", { count: overflowCount })}
              className="inline-grid h-7 min-w-7 place-items-center rounded-full px-1.5 font-mono text-[11px] font-semibold text-ink-3 tabular-nums transition-colors duration-150 hover:bg-surface hover:text-ink focus-visible:outline-none focus-visible:shadow-ring"
            >
              +{overflowCount}
            </button>
          </PopoverTrigger>
          <PopoverContent align="end" side="bottom" className="w-[236px] p-1.5">
            <div className="flex flex-col gap-0.5">
              {bots.map((bot) => {
                const state = bot.bot?.state ?? "sleeping";
                const tone = botStateTone(state);
                const unreadFlag = isUnread(bot);
                const selected = open && activeBotId === bot.id;
                return (
                  <button
                    key={bot.id}
                    type="button"
                    onClick={() => {
                      setMoreOpen(false);
                      openBot(bot.id);
                    }}
                    className={cn(
                      "flex w-full items-center gap-2.5 rounded-[10px] px-2.5 py-2 text-left transition-colors duration-150 focus-visible:outline-none focus-visible:shadow-ring",
                      selected ? "bg-sage-50 text-ink" : "hover:bg-surface-3/80",
                    )}
                  >
                    <BotDockAvatar agent={bot} size={24} unread={unreadFlag} />
                    <span className="min-w-0 flex-1 truncate text-small font-medium text-ink">{bot.name}</span>
                    <StatusDot tone={tone} aria-hidden="true" />
                  </button>
                );
              })}
            </div>
          </PopoverContent>
        </Popover>
      ) : null}
    </div>
  );
}

/**
 * Single floating side-drawer host mounted once inside `AppFrame`.
 * Opens over the active page without disturbing route or page state, and widens smoothly
 * when the Bot inspector panel is toggled on.
 */
export function BotDrawer() {
  const dock = useOptionalBotDock();
  const topicDrawer = useOptionalTopicDrawer();
  const prevOpenRef = useRef(false);

  // Close the Topic drawer whenever the Bot drawer opens so right-side drawers never stack.
  useEffect(() => {
    const isOpen = Boolean(dock?.open);
    if (isOpen && !prevOpenRef.current && topicDrawer?.open) {
      topicDrawer.closeTopic();
    }
    prevOpenRef.current = isOpen;
  }, [dock?.open, topicDrawer]);

  if (!dock || !dock.activeBotId) return null;
  return <BotDrawerHost dock={dock} activeBotId={dock.activeBotId} />;
}

function BotDrawerHost({ dock, activeBotId }: { dock: BotDockValue; activeBotId: string }) {
  const { t } = useI18n();
  const { open, activeBot, bots, openIntent, openBot, closeBot, selectBot } = dock;
  const [inspectorExpanded, setInspectorExpanded] = useState(Boolean(openIntent?.openInspector));

  useEffect(() => {
    if (!open) {
      setInspectorExpanded(false);
      return;
    }
    if (openIntent?.openInspector) {
      setInspectorExpanded(true);
    }
  }, [open, openIntent]);

  const commands = useMemo<CommandItem[]>(() => {
    if (bots.length === 0) return [];
    return bots.map((bot) => ({
      id: `bot-dock:${bot.id}`,
      group: "actions",
      label: t("bot.dock.open", { name: bot.name }),
      keywords: ["bot", bot.name, "assistant", "drawer", "弹窗", "常驻"],
      icon: <Bot className="ic" aria-hidden="true" />,
      hint: t(`bot.state.${bot.bot?.state ?? "sleeping"}`),
      run: () => openBot(bot.id),
    }));
  }, [bots, openBot, t]);

  useCommands(commands);

  return (
    <Sheet open={open} onOpenChange={(next) => (next ? openBot() : closeBot())}>
      <SheetContent
        side="right"
        showClose={false}
        overlayClassName="bg-[rgba(11,32,27,0.16)] backdrop-blur-[1px]"
        data-bot-drawer=""
        data-expanded={inspectorExpanded ? "true" : "false"}
        className={cn(
          "bot-drawer-surface gap-0 overflow-hidden bg-surface p-0 transition-[width] duration-250 ease-ease",
          "w-full max-w-none border-l border-line",
          "desk:inset-y-2.5 desk:right-2.5 desk:h-[calc(100%-20px)] desk:rounded-[20px] desk:border desk:border-line desk:shadow-lg",
          inspectorExpanded ? "desk:w-[min(94vw,880px)]" : "desk:w-[min(92vw,520px)]",
        )}
      >
        <SheetHeader className="sr-only">
          <SheetTitle>{activeBot?.name ?? t("bot.badge")}</SheetTitle>
          <SheetDescription>{t("bot.openWorkbenchFull")}</SheetDescription>
        </SheetHeader>

        {open ? (
          <Suspense fallback={<BotDrawerFallback name={activeBot?.name ?? t("bot.badge")} onClose={closeBot} />}>
            <BotWorkbench
              agentId={activeBotId}
              mode="drawer"
              stream={dock.stream}
              bots={bots}
              inspectorRequest={openIntent}
              onSelectBot={selectBot}
              onClose={closeBot}
              onExpandFullPage={(id) => {
                closeBot();
                navigate(`agents/${id}/bot`);
              }}
              onInspectorChange={setInspectorExpanded}
            />
          </Suspense>
        ) : null}
      </SheetContent>
    </Sheet>
  );
}

function BotDrawerFallback({ name, onClose }: { name: string; onClose?: () => void }) {
  const { t } = useI18n();
  return (
    <div className="flex h-full min-h-0 flex-col bg-surface">
      <header className="flex min-h-[calc(52px+var(--safe-top))] flex-none items-center justify-between gap-2 border-b border-line-soft px-3.5 pt-[var(--safe-top)] desk:h-[52px]">
        <span className="truncate text-body font-semibold text-ink">{name}</span>
        {onClose ? (
          <Button size="icon-sm" variant="ghost" aria-label={t("common.close")} onClick={onClose}>
            <X className="ic" aria-hidden="true" />
          </Button>
        ) : null}
      </header>
      <div className="grid flex-1 place-items-center p-6">
        <GentLoader size={64} />
      </div>
    </div>
  );
}
