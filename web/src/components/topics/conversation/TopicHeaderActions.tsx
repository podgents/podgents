import { memo } from "react";
import {
  BookmarkCheck,
  Maximize2,
  MessageSquare,
  Monitor,
  MoreHorizontal,
  PanelRight,
  Pencil,
  Search,
  X,
} from "lucide-react";

import { TopbarBotDock } from "@/components/shell/BotDock";
import { NotificationBell } from "@/components/shell/NotificationCenter";
import { Menu, MenuItem } from "@/components/ui/menu";
import { cn } from "@/lib/cn";
import type { Topic } from "@/lib/conversation";
import { useI18n } from "@/lib/i18n";

export interface TopicHeaderActionsProps {
  embedded: boolean;
  topic: Topic | null;
  parentTopicId: string | null;
  canManage: boolean;
  hasStageAgents: boolean;
  stageButtonPressed: boolean;
  stageHasLiveDot: boolean;
  stageHasPendingTakeover: boolean;
  decisionsOpen: boolean;
  activeDecisionCount: number;
  searching: boolean;
  detailActive: boolean;
  onOpenRail?: () => void;
  onToggleStage: () => void;
  onOpenDecisions: () => void;
  onToggleSearch: () => void;
  onStartRename: () => void;
  onToggleDetail: () => void;
  onExpandFullPage?: (topicId: string) => void;
  onClose?: () => void;
}

/** Secondary and right-aligned action buttons inside TopicConversationHeader. */
export const TopicHeaderActions = memo(function TopicHeaderActions({
  embedded,
  topic,
  parentTopicId,
  canManage,
  hasStageAgents,
  stageButtonPressed,
  stageHasLiveDot,
  stageHasPendingTakeover,
  decisionsOpen,
  activeDecisionCount,
  searching,
  detailActive,
  onOpenRail,
  onToggleStage,
  onOpenDecisions,
  onToggleSearch,
  onStartRename,
  onToggleDetail,
  onExpandFullPage,
  onClose,
}: TopicHeaderActionsProps) {
  const { t } = useI18n();

  return (
    <>
      {!embedded || (topic && hasStageAgents) ? (
        <div
          data-has-stage={topic && hasStageAgents ? "true" : undefined}
          className={cn(
            "chat-secondary-actions flex items-center",
            !(topic && hasStageAgents) && "desk:hidden",
          )}
        >
          {!embedded ? (
            <span className="inline-flex items-center gap-0.5 desk:hidden">
              <TopbarBotDock compact />
              <NotificationBell />
            </span>
          ) : null}
          {topic && hasStageAgents ? (
            <button
              type="button"
              className={cn("icon-btn relative", stageButtonPressed && "is-on")}
              title={t("chat.stage.title")}
              aria-label={t("chat.stage.title")}
              aria-pressed={stageButtonPressed}
              onClick={onToggleStage}
            >
              <Monitor className="ic" aria-hidden="true" />
              {stageHasLiveDot ? (
                <span
                  className={cn(
                    "absolute right-1.5 top-1.5 size-1.5 rounded-full",
                    stageHasPendingTakeover ? "bg-warn" : "bg-brand-500",
                  )}
                  aria-hidden="true"
                />
              ) : null}
            </button>
          ) : null}
        </div>
      ) : null}

      <div className="right">
        {topic ? (
          <button
            type="button"
            data-slot="header-decisions-button"
            className={cn("icon-btn relative", decisionsOpen && "is-on")}
            title={t("detail.decisions")}
            aria-label={t("detail.decisions")}
            aria-pressed={decisionsOpen}
            onClick={onOpenDecisions}
          >
            <BookmarkCheck className="ic" aria-hidden="true" />
            {activeDecisionCount > 0 ? (
              <span
                className="absolute right-1 top-1 min-w-[14px] rounded-full bg-brand-500 px-1 text-center text-[9px] font-semibold leading-[14px] tabular-nums text-white"
                aria-hidden="true"
              >
                {activeDecisionCount > 9 ? "9+" : activeDecisionCount}
              </span>
            ) : null}
          </button>
        ) : null}
        {topic ? (
          <button
            type="button"
            className={cn("icon-btn chat-search-desktop", searching && "is-on")}
            title={t("chat.search")}
            aria-label={t("chat.search")}
            aria-pressed={searching}
            onClick={onToggleSearch}
          >
            <Search className="ic" aria-hidden="true" />
          </button>
        ) : null}
        <button
          type="button"
          className={cn("icon-btn", detailActive && "is-on")}
          title={t("chat.detail")}
          aria-label={t("chat.detail")}
          aria-pressed={detailActive}
          onClick={onToggleDetail}
        >
          <PanelRight className="ic" aria-hidden="true" />
        </button>
        {topic || (onOpenRail && parentTopicId) ? (
          <span className="inline-flex desk:hidden">
            <Menu
              align="end"
              panelClassName="min-w-[180px]"
              trigger={({ open }) => (
                <button
                  type="button"
                  className={cn("icon-btn", (open || searching) && "is-on")}
                  title={t("common.more")}
                  aria-label={t("common.more")}
                  aria-expanded={open}
                >
                  <MoreHorizontal className="ic" aria-hidden="true" />
                </button>
              )}
            >
              {({ close }) => (
                <>
                  {topic ? (
                    <MenuItem
                      icon={<Search className="ic" aria-hidden="true" />}
                      active={searching}
                      onSelect={() => {
                        close();
                        onToggleSearch();
                      }}
                    >
                      {t("chat.search")}
                    </MenuItem>
                  ) : null}
                  {topic && canManage ? (
                    <MenuItem
                      icon={<Pencil className="ic" aria-hidden="true" />}
                      onSelect={() => {
                        close();
                        onStartRename();
                      }}
                    >
                      {t("topic.rename")}
                    </MenuItem>
                  ) : null}
                  {onOpenRail && parentTopicId ? (
                    <MenuItem
                      icon={<MessageSquare className="ic" aria-hidden="true" />}
                      onSelect={() => {
                        close();
                        onOpenRail();
                      }}
                    >
                      {t("nav.topics")}
                    </MenuItem>
                  ) : null}
                </>
              )}
            </Menu>
          </span>
        ) : null}
        {embedded && onExpandFullPage && topic ? (
          <button
            type="button"
            className="icon-btn hidden desk:inline-flex"
            title={t("topics.drawer.expandPage")}
            aria-label={t("topics.drawer.expandPage")}
            onClick={() => onExpandFullPage(topic.id)}
          >
            <Maximize2 className="ic" aria-hidden="true" />
          </button>
        ) : null}
        {onClose ? (
          <button
            type="button"
            className="icon-btn"
            title={t("common.close")}
            aria-label={t("common.close")}
            onClick={onClose}
          >
            <X className="ic" aria-hidden="true" />
          </button>
        ) : null}
      </div>
    </>
  );
});
