import type { ReactNode, RefObject } from "react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { Composer } from "@/components/topics/Composer";
import { FreeModePlanDock } from "@/components/topics/FreeModePlanDock";
import { MessageStream } from "@/components/topics/MessageStream";
import type {
  UnreadJumpTarget,
  UnreadScrollRequest,
  VisibleReadSnapshot,
} from "@/components/topics/stream/useTopicReadingProgress";
import { NewTopicStage } from "@/components/topics/NewTopicStage";
import { StreamStatusBanner } from "@/components/topics/StreamStatusBanner";
import { SubtopicStartBanner } from "@/components/topics/SubtopicStartBanner";
import type { Directory } from "@/components/topics/directory";
import type { MessageDelivery } from "@/components/topics/messageDelivery";
import { Button } from "@/components/ui/button";
import { StatePanel } from "@/components/ui/state-panel";
import type { DraftAttachment } from "@/hooks/useAttachmentDraft";
import type { SearchView } from "@/hooks/useTopicMessageSearch";
import type { ClientConfig } from "@/lib/api";
import type { BotTakeover } from "@/lib/bot";
import type { Agent, DirectModelConfig, Machine, ModelService, Project, WorkGroup } from "@/lib/catalog";
import type {
  Message,
  MessageAttachment,
  MessageDeliveryMode,
  MessageQuote,
  Operation,
  Run,
  Topic,
  TopicResource,
} from "@/lib/conversation";
import type { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import type { Member } from "@/lib/identity";
import type { PresenceEntry } from "@/lib/presence";
import type { WorkProgress } from "@/lib/workQueue";
import { TopicTakeoverCardItem } from "./TopicTakeoverCards";

export interface TopicConversationBodyProps {
  config: ClientConfig;
  embedded: boolean;
  streamStatus: string;
  onRetryStream: () => void;
  failure: ApiFailure | null;
  topic: Topic | null;
  loading: boolean;
  showNewStage: boolean;
  dormantSubtopic: boolean;
  canStart: boolean;
  startingSubtopic: boolean;
  onStartDiscussion: () => void;
  onSyncFull: () => void;
  currentUserId: string | null;
  currentUserName: string | null;
  canManage: boolean;
  agents: Agent[];
  members: Member[];
  machines?: Machine[];
  directModels?: DirectModelConfig | null;
  directModelsLoading?: boolean;
  modelService?: ModelService | null;
  groups: WorkGroup[];
  projects: Project[];
  onTopicCreated?: (created: Topic) => void;
  composerRef: RefObject<HTMLDivElement | null>;
  composerHeight: number;
  messages: Message[];
  workStates: WorkProgress[];
  runs: Run[];
  runHistoryRuns: Run[];
  activeRunsCount: number;
  operations: Operation[];
  directory: Directory;
  presence: Map<string, PresenceEntry>;
  decidingId: string | null;
  decideFailure: string | null;
  retryingRunId: string | null;
  search?: SearchView;
  hasEarlier: boolean;
  loadingEarlier: boolean;
  hasLater: boolean;
  loadingLater: boolean;
  currentReadWatermark?: number;
  unreadDividerMessageId: string | null;
  unreadJumpTarget: UnreadJumpTarget | null;
  unreadTargetIsLatest: boolean;
  jumpingToUnread: boolean;
  unreadScrollRequest: UnreadScrollRequest | null;
  scrollToEndNonce: number;
  deliveries: Map<string, MessageDelivery>;
  withdrawingMessageId: string | null;
  stopPending: boolean;
  sending: boolean;
  sendError: string | null;
  attachments: DraftAttachment[];
  topicResources: TopicResource[];
  restoreDraftRequest: { text: string; seq: number; draftKey?: string } | null;
  renderSystemNote?: (message: Message) => ReactNode;
  unanchoredActiveTakeovers: BotTakeover[];
  canOpenTakeoverScreen: (takeover: BotTakeover) => boolean;
  takeoverBusyId: string | null;
  onTakeTakeoverScreen: (takeover: BotTakeover) => Promise<void>;
  onOpenTakeoverScreen: (takeover: BotTakeover) => void;
  onReleaseTakeover: (takeover: BotTakeover) => Promise<void>;
  onCompleteTakeover: (takeover: BotTakeover, note: string) => Promise<void>;
  onSkipTakeover: (takeover: BotTakeover, note: string) => Promise<void>;
  decisionCountsByMessage: Map<string, number>;
  jumpTarget: { messageId: string; nonce: number } | null;
  highlightedMessageId: string | null;
  onDecide: (operation: Operation, decision: "approved" | "rejected") => void;
  onStopRun: (run: Run) => void;
  onStopActiveRuns: () => void;
  onRetryRun: (id: string) => void;
  onOpenRun: (id: string) => void;
  onSelectTopic: (topicId: string) => void;
  onDownloadAttachment: (attachment: MessageAttachment) => void;
  onPreviewAttachment: (attachment: MessageAttachment, gallery?: MessageAttachment[]) => void;
  onLoadEarlier: () => void;
  onLoadLater: () => void;
  onJumpToUnread: () => void;
  onJumpToLatest: () => void;
  onVisibleReadProgress: (snapshot: VisibleReadSnapshot) => void;
  onWithdrawMessage: (message: Message) => void;
  onInterruptForMessage: (runIds: string[]) => void;
  onSubmitInteraction: (messageId: string, blockId: string, payload: Record<string, unknown>) => Promise<void>;
  onQuickReply: (text: string, replyTo: Message) => Promise<void>;
  onRecordDecision: (message: Message) => void;
  onOpenDecisions: () => void;
  onQuoteToDraft: (snippet: { text: string; mentionName?: string }) => void;
  onQuoteReply: (message: Message) => void;
  onJumpToQuote: (quote: MessageQuote) => void;
  onUpload: (files: FileList | File[]) => Promise<void>;
  onRetryAttachment?: (id: string) => void | Promise<void>;
  onRemoveAttachment: (id: string) => void;
  onRestoreAttachments: (items: DraftAttachment[]) => void;
  onAttachExisting: (item: DraftAttachment) => void;
  onSend: (text: string, mentions: string[], deliveryMode?: MessageDeliveryMode, replyToMessageId?: string) => Promise<boolean>;
  canInterruptComposer: (mentions: string[]) => boolean;
  onOpenSubtopic: () => void;
}

/** Main body of TopicConversationPane: status banners, MessageStream + Composer, NewTopicStage, or empty states. */
export function TopicConversationBody({
  config,
  embedded,
  streamStatus,
  onRetryStream,
  failure,
  topic,
  loading,
  showNewStage,
  dormantSubtopic,
  canStart,
  startingSubtopic,
  onStartDiscussion,
  onSyncFull,
  currentUserId,
  currentUserName,
  canManage,
  agents,
  members,
  machines,
  directModels,
  directModelsLoading,
  modelService,
  groups,
  projects,
  onTopicCreated,
  composerRef,
  composerHeight,
  messages,
  workStates,
  runs,
  runHistoryRuns,
  activeRunsCount,
  operations,
  directory,
  presence,
  decidingId,
  decideFailure,
  retryingRunId,
  search,
  hasEarlier,
  loadingEarlier,
  hasLater,
  loadingLater,
  currentReadWatermark,
  unreadDividerMessageId,
  unreadJumpTarget,
  unreadTargetIsLatest,
  jumpingToUnread,
  unreadScrollRequest,
  scrollToEndNonce,
  deliveries,
  withdrawingMessageId,
  stopPending,
  sending,
  sendError,
  attachments,
  topicResources,
  restoreDraftRequest,
  renderSystemNote,
  unanchoredActiveTakeovers,
  canOpenTakeoverScreen,
  takeoverBusyId,
  onTakeTakeoverScreen,
  onOpenTakeoverScreen,
  onReleaseTakeover,
  onCompleteTakeover,
  onSkipTakeover,
  decisionCountsByMessage,
  jumpTarget,
  highlightedMessageId,
  onDecide,
  onStopRun,
  onStopActiveRuns,
  onRetryRun,
  onOpenRun,
  onSelectTopic,
  onDownloadAttachment,
  onPreviewAttachment,
  onLoadEarlier,
  onLoadLater,
  onJumpToUnread,
  onJumpToLatest,
  onVisibleReadProgress,
  onWithdrawMessage,
  onInterruptForMessage,
  onSubmitInteraction,
  onQuickReply,
  onRecordDecision,
  onOpenDecisions,
  onQuoteToDraft,
  onQuoteReply,
  onJumpToQuote,
  onUpload,
  onRetryAttachment,
  onRemoveAttachment,
  onRestoreAttachments,
  onAttachExisting,
  onSend,
  canInterruptComposer,
  onOpenSubtopic,
}: TopicConversationBodyProps) {
  const { t } = useI18n();

  return (
    <>
      {!embedded ? <StreamStatusBanner status={streamStatus} onRetry={onRetryStream} /> : null}

      {failure && topic ? (
        <div className="px-5 pt-3">
          <ErrorNotice failure={failure} onRetry={onSyncFull} />
        </div>
      ) : null}

      {topic && dormantSubtopic ? (
        <SubtopicStartBanner canStart={canStart} starting={startingSubtopic} onStart={onStartDiscussion} />
      ) : null}

      {showNewStage ? (
        <NewTopicStage
          config={config}
          currentUserId={currentUserId}
          currentUserName={currentUserName}
          agents={agents}
          members={members}
          machines={machines}
          directModels={directModels}
          directModelsLoading={directModelsLoading}
          modelService={modelService}
          groups={groups}
          projects={projects}
          onCreated={(created) => onTopicCreated?.(created)}
        />
      ) : topic ? (
        <div className="chat-stage" style={{ "--composer-h": `${composerHeight}px` } as React.CSSProperties}>
          <MessageStream
            key={topic.id}
            viewportId={embedded ? `sheet-stream-${topic.id}` : undefined}
            topic={topic}
            config={config}
            messages={messages}
            workStates={workStates}
            runs={runs}
            operations={operations}
            directory={directory}
            currentUserId={currentUserId}
            decidingId={decidingId}
            decideFailure={decideFailure}
            onDecide={onDecide}
            onStopRun={onStopRun}
            onRetryRun={onRetryRun}
            retryingRunId={retryingRunId}
            onOpenRun={onOpenRun}
            onOpenSubtopic={onSelectTopic}
            onDownload={onDownloadAttachment}
            onPreviewAttachment={onPreviewAttachment}
            search={search}
            hasEarlier={hasEarlier}
            loadingEarlier={loadingEarlier}
            onLoadEarlier={onLoadEarlier}
            hasLater={hasLater}
            loadingLater={loadingLater}
            onLoadLater={onLoadLater}
            onJumpToLatest={onJumpToLatest}
            currentReadWatermark={currentReadWatermark}
            unreadDividerMessageId={unreadDividerMessageId}
            unreadJumpTarget={unreadJumpTarget}
            unreadTargetIsLatest={unreadTargetIsLatest}
            jumpingToUnread={jumpingToUnread}
            onJumpToUnread={onJumpToUnread}
            unreadScrollRequest={unreadScrollRequest}
            scrollToEndNonce={scrollToEndNonce}
            bottomInset={composerHeight}
            onVisibleReadProgress={onVisibleReadProgress}
            deliveries={deliveries}
            onWithdrawMessage={onWithdrawMessage}
            withdrawingMessageId={withdrawingMessageId}
            onInterruptForMessage={onInterruptForMessage}
            interruptingRuns={stopPending}
            renderSystemNote={renderSystemNote}
            afterMessages={
              unanchoredActiveTakeovers.length > 0 ? (
                <div className="mx-4 mt-2 flex flex-col gap-2 desk:mx-6" aria-live="polite">
                  {unanchoredActiveTakeovers.map((tk) => (
                    <TopicTakeoverCardItem
                      key={tk.id}
                      topic={topic}
                      takeover={tk}
                      currentUserId={currentUserId}
                      canManage={canManage}
                      canOpenScreen={canOpenTakeoverScreen(tk)}
                      busy={takeoverBusyId === tk.id}
                      onTakeScreen={onTakeTakeoverScreen}
                      onOpenScreen={onOpenTakeoverScreen}
                      onRelease={onReleaseTakeover}
                      onComplete={onCompleteTakeover}
                      onSkip={onSkipTakeover}
                    />
                  ))}
                </div>
              ) : null
            }
            onSubmitInteraction={onSubmitInteraction}
            onQuickReply={onQuickReply}
            onRecordDecision={onRecordDecision}
            decisionCountsByMessage={decisionCountsByMessage}
            onOpenDecisions={onOpenDecisions}
            jumpTarget={jumpTarget}
            highlightedMessageId={highlightedMessageId}
            onQuoteToDraft={onQuoteToDraft}
            onQuoteReply={onQuoteReply}
            onJumpToQuote={onJumpToQuote}
          />
          <div className="chat-composer" ref={composerRef}>
            {topic.mode === "free" ? (
              <FreeModePlanDock runs={runHistoryRuns} directory={directory} config={config} onOpenRun={onOpenRun} />
            ) : null}
            <Composer
              directory={directory}
              presence={presence}
              sending={sending}
              failure={sendError}
              activeRuns={activeRunsCount}
              onStop={onStopActiveRuns}
              attachments={attachments}
              onUpload={onUpload}
              onRetryAttachment={onRetryAttachment}
              onRemoveAttachment={onRemoveAttachment}
              onPreviewAttachment={onPreviewAttachment}
              draftId={topic.id}
              draftScope={{ userId: currentUserId, workspaceId: config.workspaceId }}
              onRestoreAttachments={onRestoreAttachments}
              onAttachExisting={onAttachExisting}
              config={config}
              topicId={topic.id}
              topicResources={topicResources}
              onSend={onSend}
              canInterrupt={canInterruptComposer}
              restoreDraftRequest={restoreDraftRequest}
              onOpenSubtopic={onOpenSubtopic}
            />
          </div>
        </div>
      ) : failure ? (
        <div className="grid flex-1 place-items-center px-6">
          <StatePanel
            kind="error"
            title={t("state.error.title")}
            body={t(failure.messageKey)}
            action={
              <Button size="sm" onClick={onSyncFull}>
                {t("common.refresh")}
              </Button>
            }
          />
        </div>
      ) : loading ? (
        <div className="grid flex-1 place-items-center px-6">
          <StatePanel kind="loading" title={t("common.loading")} className="w-full max-w-[440px]" />
        </div>
      ) : (
        <div className="grid flex-1 place-items-center px-6">
          <StatePanel kind="empty" title={t("chat.selectTopic")} />
        </div>
      )}
    </>
  );
}
