import { memo, useCallback, useMemo, useRef, useState } from "react";
import { ArrowUpRight, History, ListChecks, PanelRightClose, Sparkles } from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { AgentMark } from "@/components/agents/AgentMark";
import { EntityAvatar } from "@/components/avatars/EntityAvatar";
import { AttachmentPreviewDialog } from "@/components/topics/AttachmentPreviewDialog";
import { Composer } from "@/components/topics/Composer";
import { Markdown } from "@/components/topics/Markdown";
import { draftQuoteFromMessage } from "@/components/topics/MessageQuoteBar";
import { MessageStream } from "@/components/topics/MessageStream";
import { TopicRunHistory } from "@/components/topics/TopicRunHistory";
import { useFloatingComposerHeight } from "@/components/topics/conversation/useTopicPaneLayoutEffects";
import { buildDirectory } from "@/components/topics/directory";
import { deriveMessageDeliveries, interruptibleActiveRuns } from "@/components/topics/messageDelivery";
import { useTopicReadingProgress } from "@/components/topics/stream/useTopicReadingProgress";
import { useMessageJump } from "@/components/topics/useMessageJump";
import { Button } from "@/components/ui/button";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { StatePanel } from "@/components/ui/state-panel";
import { useToast } from "@/components/ui/toast";
import { useAttachmentDraft } from "@/hooks/useAttachmentDraft";
import type { useEventStream } from "@/hooks/useControlPlane";
import { useConversation } from "@/hooks/useConversation";
import { useTopicRunHistory } from "@/hooks/useTopicRunHistory";
import type { ClientConfig } from "@/lib/api";
import type { Agent, Machine, Project } from "@/lib/catalog";
import { enqueueDraftQuote, scopedDraftKey } from "@/lib/composerDraft";
import {
  cancelRun,
  downloadFile,
  isActiveRun,
  retryRun,
  type Message,
  type MessageAttachment,
  type MessageDeliveryMode,
  type Operation,
  type Run,
  type TopicParticipant,
} from "@/lib/conversation";
import { ApiFailure } from "@/lib/errors";
import type { Member } from "@/lib/identity";
import { useI18n } from "@/lib/i18n";
import { errorReasonKey } from "@/lib/messages";
import { navigate } from "@/lib/router";
import { applyWorkStates, describeWorkItems } from "@/lib/workQueue";

export interface ProjectLeadRoomProps {
  config: ClientConfig;
  project: Project;
  stream: ReturnType<typeof useEventStream>;
  agents: Agent[];
  members: Member[];
  machines: Machine[];
  currentUserId: string | null;
  onOpenTaskTopic: (topicId: string) => void;
  onOpenRun?: (topicId: string, runId: string, participants?: TopicParticipant[]) => void;
  onCreateTask?: () => void;
  onCollapse?: () => void;
}

/**
 * Embedded Lead Agent command room docked inside the Project Workbench.
 * Reuses the standard topic conversation engine (streaming messages, interactive forms,
 * attachments, and run controls) without leaving the project board.
 */
export const ProjectLeadRoom = memo(function ProjectLeadRoom({
  config,
  project,
  stream,
  agents,
  members,
  machines,
  currentUserId,
  onOpenTaskTopic,
  onOpenRun,
  onCreateTask,
  onCollapse,
}: ProjectLeadRoomProps) {
  const { t } = useI18n();
  const { toast } = useToast();
  const leadTopicId = project.lead_topic_id ?? null;
  const workspaceId = config.workspaceId ?? "";

  const draftScope = useMemo(() => ({ userId: currentUserId, workspaceId }), [currentUserId, workspaceId]);
  const draftKey = leadTopicId ? scopedDraftKey(leadTopicId, draftScope) : "__none__";
  const conversation = useConversation(config, leadTopicId, stream);
  const attachmentDraft = useAttachmentDraft(config, draftKey);
  const composerRef = useRef<HTMLDivElement | null>(null);

  const [sending, setSending] = useState(false);
  const [sendError, setSendError] = useState<string | null>(null);
  const [decidingId, setDecidingId] = useState<string | null>(null);
  const [decideError, setDecideError] = useState<string | null>(null);
  const [retryingRunId, setRetryingRunId] = useState<string | null>(null);
  const [withdrawingId, setWithdrawingId] = useState<string | null>(null);
  const [stopPending, setStopPending] = useState(false);
  const [runsOpen, setRunsOpen] = useState(false);
  const [preview, setPreview] = useState<{ attachment: MessageAttachment; gallery?: MessageAttachment[] } | null>(null);

  const topic = conversation.topic;
  // Pass topic?.id (not leadTopicId) so measurement runs once the topic loads and composer mounts.
  const composerHeight = useFloatingComposerHeight(composerRef, topic?.id);
  const runHistory = useTopicRunHistory(config, topic?.id ?? null, conversation.runs);
  const directory = useMemo(() => buildDirectory(topic, members, agents), [topic, members, agents]);
  const workStates = useMemo(
    () => describeWorkItems(conversation.workItems, conversation.runs, agents, machines),
    [conversation.workItems, conversation.runs, agents, machines],
  );
  const presence = useMemo(
    () => applyWorkStates(conversation.presence, workStates),
    [conversation.presence, workStates],
  );
  const activeRuns = useMemo(() => conversation.runs.filter((r) => isActiveRun(r.state)), [conversation.runs]);
  const deliveries = useMemo(
    () =>
      deriveMessageDeliveries(
        conversation.messages,
        conversation.workItems,
        conversation.runs,
        agents,
        machines,
        currentUserId,
      ),
    [conversation.messages, conversation.workItems, conversation.runs, agents, machines, currentUserId],
  );

  const messageJump = useMessageJump({
    messages: conversation.messages,
    loadUntilSequence: conversation.actions.loadUntilSequence,
  });
  const reading = useTopicReadingProgress({
    topic,
    messages: conversation.messages,
    loading: conversation.loading,
    searching: false,
    hasEarlier: conversation.hasEarlier,
    hasLater: conversation.hasLater,
    loadRangeAfterSequence: conversation.actions.loadRangeAfterSequence,
    jumpToLatest: conversation.actions.jumpToLatest,
  });

  const leadAgent = useMemo(
    () => agents.find((a) => a.id === project.lead_agent_id) ?? null,
    [agents, project.lead_agent_id],
  );
  const leadName = project.lead_agent_name || leadAgent?.name || "Lead";
  const leadWorking = activeRuns.length > 0;

  const canInterruptComposer = useCallback(
    (mentions: string[]) =>
      interruptibleActiveRuns(topic, conversation.runs, agents, machines, mentions, { botHome: true }).length > 0,
    [agents, conversation.runs, machines, topic],
  );

  const handleSend = useCallback(
    async (
      text: string,
      mentions: string[],
      deliveryMode?: MessageDeliveryMode,
      replyToMessageId?: string,
    ): Promise<boolean> => {
      if (!leadTopicId || sending) return false;
      setSending(true);
      setSendError(null);
      try {
        const attachmentIds = attachmentDraft.items
          .filter((item) => item.status === "ready" && item.id)
          .map((item) => item.id);
        await conversation.actions.send(text, {
          mentions,
          attachmentIds,
          deliveryMode,
          replyToMessageId,
        });
        attachmentDraft.reset();
        return true;
      } catch (err) {
        const fail = err instanceof ApiFailure ? err : null;
        setSendError(fail ? t(errorReasonKey(fail.code, fail.details?.reason) ?? fail.messageKey) : t("error.internal_error"));
        return false;
      } finally {
        setSending(false);
      }
    },
    [attachmentDraft, conversation.actions, leadTopicId, sending, t],
  );

  const stopRuns = useCallback(
    async (runIds: string[]) => {
      if (runIds.length === 0) return;
      setStopPending(true);
      try {
        await Promise.all(runIds.map((id) => cancelRun(config, id)));
        void conversation.actions.sync("delta");
      } catch (err) {
        const fail = err instanceof ApiFailure ? err : null;
        toast({ message: fail ? t(errorReasonKey(fail.code, fail.details?.reason) ?? fail.messageKey) : t("error.internal_error"), tone: "error" });
      } finally {
        setStopPending(false);
      }
    },
    [config, conversation.actions, t, toast],
  );

  const handleDecide = useCallback(
    async (op: Operation, decision: "approved" | "rejected") => {
      setDecidingId(op.id);
      setDecideError(null);
      try {
        await conversation.actions.decide(op, decision);
      } catch (err) {
        const fail = err instanceof ApiFailure ? err : null;
        setDecideError(fail ? t(errorReasonKey(fail.code, fail.details?.reason) ?? fail.messageKey) : t("error.internal_error"));
      } finally {
        setDecidingId(null);
      }
    },
    [conversation.actions, t],
  );

  const handleRetryRun = useCallback(
    async (runId: string) => {
      setRetryingRunId(runId);
      try {
        await retryRun(config, runId);
        void conversation.actions.sync("delta");
      } finally {
        setRetryingRunId(null);
      }
    },
    [config, conversation.actions],
  );

  const handleWithdraw = useCallback(
    async (msg: Message) => {
      setWithdrawingId(msg.id);
      try {
        await conversation.actions.withdraw(msg.id);
      } finally {
        setWithdrawingId(null);
      }
    },
    [conversation.actions],
  );

  const handleDownload = useCallback(
    async (att: MessageAttachment) => {
      try {
        await downloadFile(config, att.file_id, att.name);
      } catch {
        toast({ message: t("error.unavailable"), tone: "error" });
      }
    },
    [config, t, toast],
  );

  const handleQuoteReply = useCallback(
    (msg: Message) => {
      if (!topic) return;
      const authorName = directory.get(msg.author_kind, msg.author_id).name;
      enqueueDraftQuote(topic.id, draftQuoteFromMessage(msg, authorName), draftScope);
    },
    [directory, draftScope, topic],
  );

  const openRunDetail = useCallback(
    (runId: string) => {
      if (!topic) return;
      if (onOpenRun) onOpenRun(topic.id, runId, topic.participants);
      else navigate(`topics/${topic.id}/runs/${runId}`);
    },
    [onOpenRun, topic],
  );

  const renderTaskNotice = useCallback(
    (message: { id: string; body?: string; created_at: string; meta?: Record<string, unknown> }) => {
      const meta = (message.meta ?? {}) as Record<string, unknown>;
      if (meta["type"] !== "project_task_event") return null;
      const taskTopicId = typeof meta["task_topic_id"] === "string" ? meta["task_topic_id"] : "";
      return (
        <div className="mx-4 my-2 desk:mx-6">
          <div className="rounded-xl border border-line-soft bg-surface-2/70 px-3.5 py-2.5 text-mini text-ink-2">
            {message.body ? (
              <div className="min-w-0 text-small text-ink">
                <Markdown source={message.body} />
              </div>
            ) : null}
            {taskTopicId ? (
              <div className="mt-1.5 flex justify-end">
                <button
                  type="button"
                  onClick={() => onOpenTaskTopic(taskTopicId)}
                  className="inline-flex items-center gap-1 rounded-pill border border-line-soft bg-surface px-2.5 py-0.5 text-micro text-ink-3 transition-colors hover:border-sage-300 hover:text-ink"
                >
                  {t("projects.leadRoom.openTaskTopic")}
                  <ArrowUpRight className="h-3 w-3" aria-hidden="true" />
                </button>
              </div>
            ) : null}
          </div>
        </div>
      );
    },
    [onOpenTaskTopic, t],
  );

  const emptyStarter = useMemo(
    () => (
      <div className="mx-auto flex max-w-[320px] flex-col items-center gap-4 px-4 py-10 text-center">
        <EntityAvatar
          value={project.lead_agent_avatar || leadAgent?.avatar}
          name={leadName}
          size={48}
          fallback={<AgentMark agentId={project.lead_agent_id ?? ""} name={leadName} size={48} />}
        />
        <div className="flex flex-wrap justify-center gap-2">
          <button
            type="button"
            disabled={sending}
            onClick={() => void handleSend(t("projects.leadRoom.starterPlanPrompt"), [])}
            className="inline-flex items-center gap-1.5 rounded-pill border border-line bg-surface-2 px-3 py-1.5 text-tiny font-medium text-ink-2 transition-colors hover:border-sage-300 hover:text-ink disabled:opacity-50"
          >
            <Sparkles className="h-3.5 w-3.5 text-brand-500" aria-hidden="true" />
            {t("projects.leadRoom.starterPlan")}
          </button>
          <button
            type="button"
            disabled={sending}
            onClick={() => void handleSend(t("projects.leadRoom.starterReviewPrompt"), [])}
            className="inline-flex items-center gap-1.5 rounded-pill border border-line bg-surface-2 px-3 py-1.5 text-tiny font-medium text-ink-2 transition-colors hover:border-sage-300 hover:text-ink disabled:opacity-50"
          >
            <ListChecks className="h-3.5 w-3.5 text-brand-500" aria-hidden="true" />
            {t("projects.leadRoom.starterReview")}
          </button>
        </div>
      </div>
    ),
    [handleSend, leadAgent?.avatar, leadName, project.lead_agent_avatar, project.lead_agent_id, sending, t],
  );

  return (
    <div className="flex h-full min-h-0 flex-col overflow-hidden bg-surface">
      <header className="flex h-10 flex-none items-center gap-2 border-b border-line-soft px-4 desk:px-6">
        <EntityAvatar
          value={project.lead_agent_avatar || leadAgent?.avatar}
          name={leadName}
          size={22}
          fallback={<AgentMark agentId={project.lead_agent_id ?? ""} name={leadName} size={22} />}
        />
        <span className="min-w-0 flex-1 truncate text-mini font-semibold text-ink">{leadName}</span>
        {leadWorking && activeRuns[0] ? (
          <button
            type="button"
            onClick={() => openRunDetail(activeRuns[0]!.id)}
            title={t("chat.run.open")}
            aria-label={t("chat.run.open")}
            className="inline-flex size-6 flex-none items-center justify-center rounded-md transition-colors hover:bg-surface-2"
          >
            <span className="size-2 animate-pulse rounded-full bg-terra" aria-hidden="true" />
          </button>
        ) : null}
        {topic ? (
          <Popover open={runsOpen} onOpenChange={setRunsOpen}>
            <PopoverTrigger asChild>
              <Button
                type="button"
                size="icon-xs"
                variant="ghost"
                title={t("chat.run.debug")}
                aria-label={t("chat.run.debug")}
              >
                <History className="h-3.5 w-3.5" aria-hidden="true" />
              </Button>
            </PopoverTrigger>
            <PopoverContent
              align="end"
              sideOffset={6}
              className="w-[min(360px,calc(100vw-24px))] max-h-[min(420px,65dvh)] overflow-y-auto p-0"
            >
              <TopicRunHistory
                history={runHistory}
                directory={directory}
                onOpenRun={(runId) => {
                  setRunsOpen(false);
                  openRunDetail(runId);
                }}
              />
            </PopoverContent>
          </Popover>
        ) : null}
        {leadTopicId ? (
          <Button
            type="button"
            size="icon-xs"
            variant="ghost"
            title={t("projects.leadRoom.openFull")}
            aria-label={t("projects.leadRoom.openFull")}
            onClick={() => navigate(`topics/${leadTopicId}`)}
          >
            <ArrowUpRight className="h-3.5 w-3.5" aria-hidden="true" />
          </Button>
        ) : null}
        {onCollapse ? (
          <Button
            type="button"
            size="icon-xs"
            variant="ghost"
            title={t("common.close")}
            aria-label={t("common.close")}
            onClick={onCollapse}
          >
            <PanelRightClose className="h-3.5 w-3.5" aria-hidden="true" />
          </Button>
        ) : null}
      </header>

      {conversation.failure && topic ? (
        <div className="px-3 pt-2">
          <ErrorNotice failure={conversation.failure} onRetry={() => void conversation.actions.sync("full")} />
        </div>
      ) : null}

      {topic ? (
        <div
          className="chat-stage min-h-0 flex-1 [&_[data-slot=message-scroller-viewport]]:pb-0 [&_[data-slot=message][data-align=end]]:pe-4 [&_[data-slot=message][data-align=start]]:px-4 desk:[&_[data-slot=message][data-align=end]]:pe-6 desk:[&_[data-slot=message][data-align=start]]:px-6"
          style={{ "--composer-h": `${composerHeight}px`, "--composer-fade": "24px" } as React.CSSProperties}
        >
          <MessageStream
            key={topic.id}
            viewportId={`project-lead-stream-${topic.id}`}
            topic={topic}
            config={config}
            messages={conversation.messages}
            workStates={workStates}
            runs={conversation.runs}
            operations={conversation.operations}
            directory={directory}
            currentUserId={currentUserId}
            decidingId={decidingId}
            decideFailure={decideError}
            onDecide={(op, d) => void handleDecide(op, d)}
            onStopRun={(r: Run) => void stopRuns([r.id])}
            onRetryRun={(id) => void handleRetryRun(id)}
            retryingRunId={retryingRunId}
            onOpenRun={openRunDetail}
            onOpenSubtopic={(subId) => onOpenTaskTopic(subId)}
            onPreviewAttachment={(attachment, gallery) => setPreview({ attachment, gallery })}
            onDownload={(att) => void handleDownload(att)}
            hasEarlier={conversation.hasEarlier}
            loadingEarlier={conversation.loadingEarlier}
            onLoadEarlier={() => void conversation.actions.loadEarlier()}
            hasLater={conversation.hasLater}
            loadingLater={conversation.loadingLater}
            onLoadLater={() => void conversation.actions.loadLater?.()}
            onJumpToLatest={reading.handleJumpToLatest}
            currentReadWatermark={reading.currentReadWatermark}
            unreadDividerMessageId={reading.unreadDividerMessageId}
            unreadJumpTarget={reading.unreadJumpTarget}
            unreadTargetIsLatest={reading.unreadTargetIsLatest}
            jumpingToUnread={reading.jumpingToUnread || conversation.loadingRange}
            onJumpToUnread={() => void reading.handleJumpToUnread()}
            unreadScrollRequest={reading.unreadScrollRequest}
            scrollToEndNonce={reading.scrollToEndNonce}
            bottomInset={composerHeight}
            onVisibleReadProgress={reading.handleVisibleReadProgress}
            deliveries={deliveries}
            onWithdrawMessage={(m) => void handleWithdraw(m)}
            withdrawingMessageId={withdrawingId}
            onInterruptForMessage={(ids) => void stopRuns(ids)}
            interruptingRuns={stopPending}
            onSubmitInteraction={async (msgId, blkId, payload) => {
              await conversation.actions.submitInteraction(msgId, blkId, payload);
            }}
            onQuickReply={async (text) => {
              await conversation.actions.send(text);
            }}
            onQuoteReply={handleQuoteReply}
            onJumpToQuote={messageJump.jumpToQuote}
            jumpTarget={messageJump.jumpTarget}
            highlightedMessageId={messageJump.highlightedMessageId}
            emptyContent={emptyStarter}
            renderSystemNote={renderTaskNotice}
          />
          <div className="chat-composer" ref={composerRef}>
            <Composer
              directory={directory}
              presence={presence}
              sending={sending}
              failure={sendError}
              activeRuns={activeRuns.length}
              onStop={() => void stopRuns(activeRuns.map((r) => r.id))}
              attachments={attachmentDraft.items}
              onUpload={attachmentDraft.upload}
              onRetryAttachment={attachmentDraft.retry}
              onRemoveAttachment={attachmentDraft.remove}
              onPreviewAttachment={(attachment) => setPreview({ attachment })}
              draftId={topic.id}
              draftScope={draftScope}
              onRestoreAttachments={attachmentDraft.restore}
              onAttachExisting={attachmentDraft.attach}
              config={config}
              topicId={topic.id}
              onSend={handleSend}
              canInterrupt={canInterruptComposer}
              onOpenSubtopic={() => {
                if (onCreateTask) onCreateTask();
                else if (leadTopicId) navigate(`topics/${leadTopicId}`);
              }}
              placeholder={t("projects.leadRoom.placeholder", { name: leadName })}
              hideShortcutHint
            />
          </div>
        </div>
      ) : conversation.failure ? (
        <div className="grid flex-1 place-items-center p-4">
          <ErrorNotice failure={conversation.failure} onRetry={() => void conversation.actions.sync("full")} />
        </div>
      ) : (
        <div className="grid flex-1 place-items-center p-4">
          <StatePanel kind="loading" title={t("common.loading")} />
        </div>
      )}

      <AttachmentPreviewDialog
        attachment={preview?.attachment ?? null}
        gallery={preview?.gallery}
        config={config}
        onClose={() => setPreview(null)}
        onDownload={(att) => void handleDownload(att)}
      />
    </div>
  );
});
