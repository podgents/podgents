import { memo } from "react";
import {
  Check,
  ChevronDown,
  Maximize2,
  Menu as MenuIcon,
  Monitor,
  PanelRight,
  Pause,
  Play,
  SlidersHorizontal,
  X,
  Zap,
} from "lucide-react";

import { AgentMark } from "@/components/agents/AgentMark";
import { EntityAvatar } from "@/components/avatars/EntityAvatar";
import { BotStateBadge } from "@/components/bot/BotStateBadge";
import { Button } from "@/components/ui/button";
import { Menu, MenuItem, MenuLabel } from "@/components/ui/menu";
import { StatusDot } from "@/components/ui/pill";
import { SidebarTrigger } from "@/components/ui/sidebar";
import { botStateTone, type BotView } from "@/lib/bot";
import type { Agent } from "@/lib/catalog";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";

export interface BotWorkbenchHeaderProps {
  agent: Agent;
  bot: BotView;
  isDrawer: boolean;
  compactPanel: boolean;
  canManage: boolean;
  bots?: Agent[];
  onSelectBot?: (agentId: string) => void;
  pauseBusy: boolean;
  waking: boolean;
  desktopActive: boolean;
  pendingTakeoverCount: number;
  youAreController: boolean;
  hasConfigDrafts: boolean;
  inspectorPressed: boolean;
  onTogglePause: () => void;
  onWake: () => void;
  onDesktopButton: () => void;
  onOpenConfig: () => void;
  onToggleInspector: () => void;
  onExpandFullPage?: (agentId: string) => void;
  onClose?: () => void;
}

/** Top action bar for the Bot workbench supporting both full-page and compact side-drawer layouts. */
export const BotWorkbenchHeader = memo(function BotWorkbenchHeader({
  agent,
  bot,
  isDrawer,
  compactPanel,
  canManage,
  bots,
  onSelectBot,
  pauseBusy,
  waking,
  desktopActive,
  pendingTakeoverCount,
  youAreController,
  hasConfigDrafts,
  inspectorPressed,
  onTogglePause,
  onWake,
  onDesktopButton,
  onOpenConfig,
  onToggleInspector,
  onExpandFullPage,
  onClose,
}: BotWorkbenchHeaderProps) {
  const { t } = useI18n();
  const canSwitchBots = isDrawer && Boolean(bots && bots.length > 1 && onSelectBot);
  const avatarExpression =
    bot.status.state === "working"
      ? "working"
      : bot.status.state === "needs_you"
        ? "surprised"
        : bot.status.state === "budget_reached"
          ? "worried"
          : "idle";

  return (
    <header
      className={cn(
        "flex flex-none items-center gap-1.5 border-b border-line-soft bg-surface pt-[var(--safe-top)] sm:gap-2",
        isDrawer
          ? "min-h-[calc(54px+var(--safe-top))] px-3 desk:h-[54px] desk:px-3.5"
          : "min-h-[calc(54px+var(--safe-top))] px-2.5 sm:px-3 desk:h-[54px] desk:px-4",
      )}
    >
      {!isDrawer ? (
        <span className="desk:hidden">
          <SidebarTrigger aria-label={t("nav.workspace")}>
            <MenuIcon className="ic" aria-hidden="true" />
          </SidebarTrigger>
        </span>
      ) : null}

      {canSwitchBots && bots && onSelectBot ? (
        <Menu
          align="start"
          panelClassName="min-w-[210px]"
          trigger={({ open }) => (
            <button
              type="button"
              aria-label={t("bot.dock.switch")}
              aria-expanded={open}
              className="group flex min-w-0 items-center gap-2 rounded-[10px] py-1 pl-0.5 pr-1.5 text-left transition-colors hover:bg-surface-3/80 focus-visible:outline-none focus-visible:shadow-ring"
            >
              <EntityAvatar
                value={agent.avatar}
                name={agent.name}
                size={28}
                showTitle={false}
                fallback={
                  <AgentMark
                    agentId={agent.id}
                    name={agent.name}
                    size={28}
                    expression={avatarExpression}
                    showTitle={false}
                  />
                }
              />
              <span className="max-w-[136px] truncate text-body font-semibold text-ink">{agent.name}</span>
              <ChevronDown
                className={cn("h-3.5 w-3.5 flex-none text-ink-3 transition-transform duration-200", open && "rotate-180")}
                aria-hidden="true"
              />
            </button>
          )}
        >
          {({ close }) => (
            <>
              <MenuLabel>{t("bot.dock.switch")}</MenuLabel>
              {bots.map((candidate) => {
                const state = candidate.bot?.state ?? "sleeping";
                const tone = botStateTone(state);
                const active = candidate.id === agent.id;
                return (
                  <MenuItem
                    key={candidate.id}
                    active={active}
                    icon={
                      <EntityAvatar
                        value={candidate.avatar}
                        name={candidate.name}
                        size={20}
                        showTitle={false}
                        fallback={
                          <AgentMark
                            agentId={candidate.id}
                            name={candidate.name}
                            size={20}
                            expression={state === "working" ? "working" : "idle"}
                            showTitle={false}
                          />
                        }
                      />
                    }
                    trailing={
                      <span className="inline-flex items-center gap-1.5">
                        <StatusDot tone={tone} aria-hidden="true" />
                        {active ? <Check className="h-3.5 w-3.5 text-brand-500" aria-hidden="true" /> : null}
                      </span>
                    }
                    onSelect={() => {
                      onSelectBot(candidate.id);
                      close();
                    }}
                  >
                    {candidate.name}
                  </MenuItem>
                );
              })}
            </>
          )}
        </Menu>
      ) : (
        <div className="flex min-w-0 items-center gap-2 py-1 pr-0.5 sm:gap-2.5 sm:pr-1">
          <EntityAvatar
            value={agent.avatar}
            name={agent.name}
            size={isDrawer ? 28 : 30}
            fallback={
              <AgentMark
                agentId={agent.id}
                name={agent.name}
                size={isDrawer ? 28 : 30}
                expression={avatarExpression}
              />
            }
          />
          <span className="min-w-0 truncate text-small font-semibold text-ink sm:text-body">{agent.name}</span>
        </div>
      )}

      <BotStateBadge
        state={bot.status.state}
        activeRunStartedAt={bot.status.active_run_started_at}
        nextWakeAt={bot.status.next_wake_at}
        showNextWake={!isDrawer && !compactPanel}
        compact={isDrawer || compactPanel}
        className="min-w-0 flex-none"
      />

      <div className="ml-auto flex flex-none items-center gap-0.5 sm:gap-1">
        {canManage ? (
          <Button
            size={isDrawer ? "icon" : "sm"}
            variant="ghost"
            disabled={pauseBusy}
            aria-label={t(bot.autonomy_paused ? "bot.action.resume" : "bot.action.pause")}
            title={t(bot.autonomy_paused ? "bot.action.resume" : "bot.action.pause")}
            onClick={onTogglePause}
            className={cn(
              "size-7 gap-1.5 p-0 text-small text-ink-2 hover:text-ink sm:size-8",
              !isDrawer && "xl:w-auto xl:px-2",
            )}
          >
            {bot.autonomy_paused ? (
              <Play className="h-3.5 w-3.5 text-brand-500" aria-hidden="true" />
            ) : (
              <Pause className="h-3.5 w-3.5" aria-hidden="true" />
            )}
            {!isDrawer ? (
              <span className="hidden xl:inline">
                {t(bot.autonomy_paused ? "bot.action.resume" : "bot.action.pause")}
              </span>
            ) : null}
          </Button>
        ) : null}

        <Button
          size={isDrawer ? "icon" : "sm"}
          variant="ghost"
          disabled={waking || bot.status.state === "offline" || !agent.enabled}
          aria-label={t("bot.action.wake")}
          title={t("bot.action.wake")}
          onClick={onWake}
          className={cn(
            "size-7 gap-1.5 p-0 text-small text-ink-2 hover:text-ink sm:size-8",
            !isDrawer && "sm:w-auto sm:px-2",
          )}
        >
          <Zap className="h-3.5 w-3.5 text-terra" aria-hidden="true" />
          {!isDrawer ? <span className="hidden sm:inline">{t("bot.action.wake")}</span> : null}
        </Button>

        <Button
          size="icon"
          variant="ghost"
          aria-label={t("bot.action.desktop")}
          title={t("bot.action.desktop")}
          aria-pressed={desktopActive}
          onClick={onDesktopButton}
          className={cn("relative size-7 text-ink-2 hover:text-ink sm:size-8", desktopActive && "bg-surface-3 text-ink")}
        >
          <Monitor className="h-4 w-4" aria-hidden="true" />
          {pendingTakeoverCount > 0 || youAreController ? (
            <span
              className={cn(
                "absolute right-1.5 top-1.5 size-1.5 rounded-full",
                youAreController ? "bg-brand-500" : "bg-warn",
              )}
              aria-hidden="true"
            />
          ) : null}
        </Button>

        {canManage ? (
          <Button
            size="icon"
            variant="ghost"
            aria-label={t("bot.action.config")}
            title={t("bot.action.config")}
            onClick={onOpenConfig}
            className="relative size-7 text-ink-2 hover:text-ink sm:size-8"
          >
            <SlidersHorizontal className="h-4 w-4" aria-hidden="true" />
            {hasConfigDrafts ? (
              <span className="absolute right-1.5 top-1.5 size-1.5 rounded-full bg-terra" aria-hidden="true" />
            ) : null}
          </Button>
        ) : null}

        <Button
          size="icon"
          variant="ghost"
          aria-label={t("bot.action.panel")}
          title={t("bot.action.panel")}
          aria-pressed={inspectorPressed}
          onClick={onToggleInspector}
          className={cn("size-7 text-ink-2 hover:text-ink sm:size-8", inspectorPressed && "bg-surface-3 text-ink")}
        >
          <PanelRight className="h-4 w-4" aria-hidden="true" />
        </Button>

        {isDrawer && onExpandFullPage ? (
          <Button
            size="icon"
            variant="ghost"
            aria-label={t("bot.dock.expandPage")}
            title={t("bot.dock.expandPage")}
            onClick={() => onExpandFullPage(agent.id)}
            className="hidden size-7 text-ink-2 hover:text-ink desk:inline-flex sm:size-8"
          >
            <Maximize2 className="h-3.5 w-3.5" aria-hidden="true" />
          </Button>
        ) : null}

        {isDrawer && onClose ? (
          <Button
            size="icon"
            variant="ghost"
            aria-label={t("common.close")}
            title={t("common.close")}
            onClick={onClose}
            className="size-7 text-ink-2 hover:text-ink sm:size-8"
          >
            <X className="h-4 w-4" aria-hidden="true" />
          </Button>
        ) : null}
      </div>
    </header>
  );
});
