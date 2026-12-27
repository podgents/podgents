import { memo } from "react";
import { ArrowLeft, ChevronDown, MessageSquare, Pencil, Search, Square, X } from "lucide-react";

import { UserAvatar } from "@/components/avatars/UserAvatar";
import { AgentPresence } from "@/components/gent/AgentPresence";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { TopicStatusIcon } from "@/components/projects/TopicStatusIcon";
import { TopbarBotDock } from "@/components/shell/BotDock";
import { NotificationBell } from "@/components/shell/NotificationCenter";
import { TopicStatusMenu } from "@/components/topics/TopicStatusMenu";
import type { Directory } from "@/components/topics/directory";
import { badgeVariants } from "@/components/ui/badge";
import { SidebarTrigger } from "@/components/ui/sidebar";
import { agentWho } from "@/lib/agentIdentity";
import { cn } from "@/lib/cn";
import type { Run, Topic, TopicStatus } from "@/lib/conversation";

type TopicParticipant = Topic["participants"][number];
import { entityHref } from "@/lib/entityRoutes";
import { useI18n } from "@/lib/i18n";
import { isImeComposing } from "@/lib/ime";
import type { PresenceEntry, PresenceState } from "@/lib/presence";
import { TopicHeaderActions } from "./TopicHeaderActions";

const HEADER_AGENT_LIMIT = 4;
const LIVE_PRESENCE = new Set<PresenceState>(["thinking", "working", "waiting", "error"]);

export interface TopicConversationHeaderProps {
  showNewStage: boolean;
  embedded: boolean;
  compactRail: boolean;
  compactDetail: boolean;
  railOpen: boolean;
  topic: Topic | null;
  parentTopicId: string | null;
  currentUserId: string | null;
  canManage: boolean;
  statusUpdating: boolean;
  renaming: boolean;
  titleDraft: string;
  userParticipants: TopicParticipant[];
  agentParticipants: TopicParticipant[];
  directory: Directory;
  presence: Map<string, PresenceEntry>;
  latestRunByAgent: Map<string, string>;
  runs: Run[];
  cancellingAll: boolean;
  hasStageAgents: boolean;
  stageButtonPressed: boolean;
  stageHasLiveDot: boolean;
  stageHasPendingTakeover: boolean;
  decisionsOpen: boolean;
  activeDecisionCount: number;
  searching: boolean;
  query: string;
  filteredCount: number;
  totalMessageCount: number;
  detailActive: boolean;
  waitingDetail: (agentId: string) => string | undefined;
  onOpenRail?: () => void;
  onSelectTopic: (topicId: string) => void;
  onTitleDraftChange: (value: string) => void;
  onStartRename: () => void;
  onCancelRename: () => void;
  onCommitTitle: () => void;
  onChangeStatus: (status: TopicStatus) => void;
  onOpenRun: (topicId: string, runId: string) => void;
  onCancelAll: () => void;
  onToggleStage: () => void;
  onOpenDecisions: () => void;
  onToggleSearch: () => void;
  onQueryChange: (value: string) => void;
  onCloseSearch: () => void;
  onToggleDetail: () => void;
  onExpandFullPage?: (topicId: string) => void;
  onClose?: () => void;
}

/** Header bar for TopicConversationPane covering both the new-topic stage and active conversations. */
export const TopicConversationHeader = memo(function TopicConversationHeader({
  showNewStage,
  embedded,
  compactRail,
  railOpen,
  topic,
  parentTopicId,
  currentUserId,
  canManage,
  statusUpdating,
  renaming,
  titleDraft,
  userParticipants,
  agentParticipants,
  directory,
  presence,
  latestRunByAgent,
  runs,
  cancellingAll,
  hasStageAgents,
  stageButtonPressed,
  stageHasLiveDot,
  stageHasPendingTakeover,
  decisionsOpen,
  activeDecisionCount,
  searching,
  query,
  filteredCount,
  totalMessageCount,
  detailActive,
  waitingDetail,
  onOpenRail,
  onSelectTopic,
  onTitleDraftChange,
  onStartRename,
  onCancelRename,
  onCommitTitle,
  onChangeStatus,
  onOpenRun,
  onCancelAll,
  onToggleStage,
  onOpenDecisions,
  onToggleSearch,
  onQueryChange,
  onCloseSearch,
  onToggleDetail,
  onExpandFullPage,
  onClose,
}: TopicConversationHeaderProps) {
  const { t } = useI18n();

  if (showNewStage) {
    return (
      <div
        data-compact-rail={compactRail ? "true" : undefined}
        className={cn("chat-head chat-head-minimal", !compactRail && "desk:hidden")}
      >
        <div className="chat-title">
          <SidebarTrigger className="desk:hidden" aria-label={t("nav.workspace")} />
          {onOpenRail ? (
            <span className={cn(!compactRail && "desk:hidden")}>
              <button
                type="button"
                className="icon-btn"
                aria-label={t("nav.topics")}
                aria-expanded={railOpen}
                onClick={onOpenRail}
              >
                <MessageSquare className="ic" aria-hidden="true" />
              </button>
            </span>
          ) : null}
          <div className="right desk:hidden">
            <TopbarBotDock compact />
            <NotificationBell />
          </div>
        </div>
      </div>
    );
  }

  const headerAgents = agentParticipants.slice(0, HEADER_AGENT_LIMIT);
  const foldedAgents = agentParticipants.slice(HEADER_AGENT_LIMIT);
  const liveAgentId = headerAgents.find((participant) =>
    LIVE_PRESENCE.has(presence.get(participant.id)?.state ?? "idle"),
  )?.id;

  const showCancelAll =
    Boolean(topic) &&
    topic!.mode === "free" &&
    topic!.participants.some((item) => item.kind === "user" && item.id === currentUserId) &&
    (topic!.pending_work > 0 || runs.some((run) => ["queued", "leased", "running", "waiting"].includes(run.state)));

  return (
    <div className="chat-head">
      <div className="chat-title">
        {!embedded ? <SidebarTrigger className="chat-nav-btn desk:hidden" aria-label={t("nav.workspace")} /> : null}
        {parentTopicId ? (
          <button
            type="button"
            className="icon-btn chat-nav-btn"
            aria-label={t("chat.back")}
            title={t("chat.back")}
            onClick={() => onSelectTopic(parentTopicId)}
          >
            <ArrowLeft className="ic" aria-hidden="true" />
          </button>
        ) : null}
        {onOpenRail ? (
          <span className={cn("chat-nav-btn", !compactRail && "desk:hidden", parentTopicId && !compactRail && "hidden")}>
            <button
              type="button"
              className="icon-btn"
              aria-label={t("nav.topics")}
              aria-expanded={railOpen}
              onClick={onOpenRail}
            >
              <MessageSquare className="ic" aria-hidden="true" />
            </button>
          </span>
        ) : null}
        {renaming && topic ? (
          <input
            className="chat-title-input"
            value={titleDraft}
            autoFocus
            aria-label={t("topic.rename")}
            onChange={(event) => onTitleDraftChange(event.target.value)}
            onKeyDown={(event) => {
              if (isImeComposing(event)) return;
              if (event.key === "Enter") {
                event.preventDefault();
                onCommitTitle();
              }
              if (event.key === "Escape") {
                event.preventDefault();
                event.stopPropagation();
                onCancelRename();
              }
            }}
            onBlur={onCommitTitle}
          />
        ) : (
          <div className="chat-title-name">
            <h1>{topic?.title ?? t("nav.topics")}</h1>
            {topic && canManage ? (
              <button
                type="button"
                className="chat-title-edit"
                aria-label={t("topic.rename")}
                title={t("topic.rename")}
                onClick={onStartRename}
              >
                <Pencil className="h-3.5 w-3.5" aria-hidden="true" />
              </button>
            ) : null}
          </div>
        )}
        {topic || !embedded ? <span aria-hidden="true" className="chat-row-break" /> : null}
        {topic ? (
          canManage ? (
            <TopicStatusMenu
              status={topic.status}
              onSelect={onChangeStatus}
              trigger={({ open }) => (
                <button
                  type="button"
                  aria-label={`${t("detail.status")} ${t(`topic.status.${topic.status}`)}`}
                  aria-expanded={open}
                  disabled={statusUpdating}
                  className={cn(
                    badgeVariants({ variant: "outline" }),
                    "chat-status group/status inline-flex h-7 cursor-pointer gap-1 rounded-full border-transparent bg-transparent px-1.5 text-mini font-medium text-ink-2 transition-colors duration-150 focus-visible:outline-none focus-visible:shadow-ring hover:border-line hover:bg-surface-2 hover:text-ink disabled:pointer-events-none disabled:opacity-60 desk:gap-1.5 desk:px-2.5",
                    open && "border-line bg-surface-2 text-ink",
                  )}
                >
                  <TopicStatusIcon status={topic.status} />
                  <span className="hidden desk:inline">{t(`topic.status.${topic.status}`)}</span>
                  <ChevronDown
                    className="hidden h-3 w-3 flex-none text-ink-4 transition-transform duration-150 group-data-[state=open]/status:rotate-180 desk:inline"
                    aria-hidden="true"
                  />
                </button>
              )}
            />
          ) : (
            <span
              className={cn(
                badgeVariants({ variant: "outline" }),
                "chat-status inline-flex h-7 gap-1 rounded-full border-transparent bg-transparent px-1.5 text-mini font-medium text-ink-2 desk:gap-1.5 desk:px-2.5",
              )}
            >
              <TopicStatusIcon status={topic.status} />
              <span className="hidden desk:inline">{t(`topic.status.${topic.status}`)}</span>
            </span>
          )
        ) : null}
        {topic ? (
          <div className="presence">
            {userParticipants.slice(0, 2).map((participant) => (
              <UserAvatar
                key={participant.id}
                name={directory.get("user", participant.id).name}
                avatar={directory.get("user", participant.id).avatar}
                size={26}
                className="pres-user"
              />
            ))}
            {userParticipants.length > 0 && agentParticipants.length > 0 ? <span className="pres-sep" /> : null}
            {headerAgents.map((participant) => {
              const entry = presence.get(participant.id);
              const agentEntry = directory.get("agent", participant.id);
              const openRun =
                topic.mode === "free" && latestRunByAgent.has(participant.id)
                  ? () => onOpenRun(topic.id, latestRunByAgent.get(participant.id)!)
                  : undefined;
              return (
                <AgentPresence
                  key={participant.id}
                  who={agentWho(participant.id)}
                  avatar={agentEntry.avatar}
                  name={agentEntry.name}
                  state={entry?.state ?? "idle"}
                  detail={entry?.state === "waiting" ? waitingDetail(participant.id) : undefined}
                  className={participant.id === liveAgentId ? undefined : "is-tight"}
                  onActivate={openRun}
                  href={openRun ? undefined : (entityHref("agent", participant.id) ?? undefined)}
                  activateLabel={t("chat.run.open")}
                />
              );
            })}
            {foldedAgents.length > 0 ? (
              <span
                className="pres-more"
                title={foldedAgents.map((participant) => directory.get("agent", participant.id).name).join("、")}
              >
                <span aria-hidden="true">+{foldedAgents.length}</span>
                <span className="sr-only">{t("chat.presence.folded", { count: foldedAgents.length })}</span>
              </span>
            ) : null}
          </div>
        ) : null}
        {showCancelAll ? (
          <button
            type="button"
            className="pres-stop"
            disabled={cancellingAll}
            title={t("chat.cancelAll")}
            aria-label={t("chat.cancelAll")}
            aria-busy={cancellingAll || undefined}
            onClick={onCancelAll}
          >
            {cancellingAll ? (
              <MosaicSpinner size={12} />
            ) : (
              <Square className="size-2.5 fill-current" strokeWidth={0} aria-hidden="true" />
            )}
          </button>
        ) : null}
        <TopicHeaderActions
          embedded={embedded}
          topic={topic}
          parentTopicId={parentTopicId}
          canManage={canManage}
          hasStageAgents={hasStageAgents}
          stageButtonPressed={stageButtonPressed}
          stageHasLiveDot={stageHasLiveDot}
          stageHasPendingTakeover={stageHasPendingTakeover}
          decisionsOpen={decisionsOpen}
          activeDecisionCount={activeDecisionCount}
          searching={searching}
          detailActive={detailActive}
          onOpenRail={onOpenRail}
          onToggleStage={onToggleStage}
          onOpenDecisions={onOpenDecisions}
          onToggleSearch={onToggleSearch}
          onStartRename={onStartRename}
          onToggleDetail={onToggleDetail}
          onExpandFullPage={onExpandFullPage}
          onClose={onClose}
        />
      </div>

      {searching ? (
        <div className="search-box animate-rise" style={{ minWidth: 0 }}>
          <Search className="ic" aria-hidden="true" />
          <input
            autoFocus
            value={query}
            onChange={(event) => onQueryChange(event.target.value)}
            onKeyDown={(event) => {
              if (isImeComposing(event)) return;
              if (event.key === "Escape") {
                event.preventDefault();
                event.stopPropagation();
                onCloseSearch();
              }
            }}
            placeholder={t("chat.search")}
            aria-label={t("chat.search")}
            title={t("chat.searchScope", { count: totalMessageCount })}
          />
          {query ? (
            <span className="small muted mono">
              {filteredCount}/{totalMessageCount}
            </span>
          ) : null}
          <button
            type="button"
            className="text-ink-4 transition-colors hover:text-ink"
            aria-label={t("common.close")}
            onClick={onCloseSearch}
          >
            <X className="h-3.5 w-3.5" aria-hidden="true" />
          </button>
        </div>
      ) : null}
    </div>
  );
});
