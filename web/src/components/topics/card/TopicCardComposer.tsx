import { memo, type RefObject } from "react";
import { ArrowUp, AtSign, Paperclip, Square } from "lucide-react";

import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Composer } from "@/components/topics/Composer";
import type { Directory } from "@/components/topics/directory";
import type { DraftAttachment } from "@/hooks/useAttachmentDraft";
import type { ClientConfig } from "@/lib/api";
import { readDraft, readDraftQuote, type DraftScope } from "@/lib/composerDraft";
import type { MessageAttachment, MessageDeliveryMode, Topic } from "@/lib/conversation";
import { useI18n } from "@/lib/i18n";
import { isImeComposing } from "@/lib/ime";
import type { PresenceEntry } from "@/lib/presence";

export interface TopicCardComposerProps {
  topic: Topic;
  config: ClientConfig;
  draftScope?: DraftScope;
  directory: Directory;
  presence: Map<string, PresenceEntry>;
  composerWrapRef: RefObject<HTMLDivElement | null>;
  quickFileRef: RefObject<HTMLInputElement | null>;
  composerActive: boolean;
  autoMention: boolean;
  mentionRequest: { name: string; seq: number } | null;
  quickDraft: string;
  sending: boolean;
  sendError: string | null;
  activeRunCount: number;
  attachments: DraftAttachment[];
  restoreDraftRequest: { text: string; seq: number; draftKey?: string } | null;
  quickReplyAriaLabel?: string;
  sendAriaLabel?: string;
  onQuickDraftChange: (value: string) => void;
  onAcknowledge: () => void;
  onExpandComposer: (opts?: { mention?: boolean; targetName?: string | null }) => void;
  onCollapseComposer: () => void;
  onUpload: (files: FileList | File[]) => Promise<void>;
  onRetryAttachment?: (id: string) => void | Promise<void>;
  onRemoveAttachment: (id: string) => void;
  onRestoreAttachments: (items: DraftAttachment[]) => void;
  onAttachExisting: (item: DraftAttachment) => void;
  onPreviewAttachment: (attachment: MessageAttachment, gallery?: MessageAttachment[]) => void;
  onSend: (text: string, mentions: string[], deliveryMode?: MessageDeliveryMode, replyToMessageId?: string) => Promise<boolean>;
  onSubmitQuickReply: () => Promise<void>;
  onStopActiveRuns: () => void;
  canInterrupt: (mentions: string[]) => boolean;
  onSubmitted: () => void;
  onOpenSubtopicDialog: (topic: Topic) => void;
}

/** Direct inline card composer that expands seamlessly from a quick-reply pill to the rich Composer. */
export const TopicCardComposer = memo(function TopicCardComposer({
  topic,
  config,
  draftScope,
  directory,
  presence,
  composerWrapRef,
  quickFileRef,
  composerActive,
  autoMention,
  mentionRequest,
  quickDraft,
  sending,
  sendError,
  activeRunCount,
  attachments,
  restoreDraftRequest,
  quickReplyAriaLabel,
  sendAriaLabel,
  onQuickDraftChange,
  onAcknowledge,
  onExpandComposer,
  onCollapseComposer,
  onUpload,
  onRetryAttachment,
  onRemoveAttachment,
  onRestoreAttachments,
  onAttachExisting,
  onPreviewAttachment,
  onSend,
  onSubmitQuickReply,
  onStopActiveRuns,
  canInterrupt,
  onSubmitted,
  onOpenSubtopicDialog,
}: TopicCardComposerProps) {
  const { t } = useI18n();

  return (
    <div
      ref={composerWrapRef}
      className="tc-composer-wrap"
      data-expanded={composerActive ? "true" : undefined}
      onKeyDown={(event) => {
        if (isImeComposing(event)) return;
        if (!composerActive || event.key !== "Escape" || event.defaultPrevented || sending) return;
        if (readDraft(topic.id, draftScope).trim().length > 0 || readDraftQuote(topic.id, draftScope) || attachments.length > 0) return;
        onCollapseComposer();
      }}
    >
      <input
        ref={quickFileRef}
        type="file"
        multiple
        className="sr-only"
        onChange={(event) => {
          if (event.target.files && event.target.files.length > 0) {
            onAcknowledge();
            onExpandComposer();
            void onUpload(event.target.files);
          }
          event.target.value = "";
        }}
      />
      {composerActive ? (
        <div className="tc-composer-reveal">
          <Composer
            compact
            autoFocus
            autoMention={autoMention}
            mentionRequest={mentionRequest}
            directory={directory}
            presence={presence}
            sending={sending}
            failure={sendError}
            activeRuns={activeRunCount}
            onStop={onStopActiveRuns}
            attachments={attachments}
            onUpload={onUpload}
            onRetryAttachment={onRetryAttachment}
            onRemoveAttachment={onRemoveAttachment}
            onPreviewAttachment={(att) => onPreviewAttachment(att)}
            draftId={topic.id}
            draftScope={draftScope}
            onRestoreAttachments={onRestoreAttachments}
            onAttachExisting={onAttachExisting}
            config={config}
            topicId={topic.id}
            onSend={onSend}
            canInterrupt={canInterrupt}
            restoreDraftRequest={restoreDraftRequest}
            onSubmitted={onSubmitted}
            onOpenSubtopic={() => onOpenSubtopicDialog(topic)}
          />
        </div>
      ) : (
        <div className="tc-quick-bar">
          <div className="tc-quick-pill">
            <button
              type="button"
              className="tc-quick-icon"
              title={t("chat.attach")}
              aria-label={t("chat.attach")}
              onClick={() => quickFileRef.current?.click()}
            >
              <Paperclip className="h-3.5 w-3.5" aria-hidden="true" />
            </button>
            <button
              type="button"
              className="tc-quick-icon"
              title={t("chat.mention")}
              aria-label={t("chat.mention")}
              onClick={() => {
                onAcknowledge();
                onExpandComposer({ mention: true });
              }}
            >
              <AtSign className="h-3.5 w-3.5" aria-hidden="true" />
            </button>
            <input
              type="text"
              className="tc-quick-input"
              value={quickDraft}
              placeholder={t("topics.cards.replyPlaceholder")}
              aria-label={quickReplyAriaLabel ?? t("chat.composerPlaceholder")}
              onFocus={() => {
                onAcknowledge();
                onExpandComposer();
              }}
              onChange={(event) => onQuickDraftChange(event.target.value)}
              onKeyDown={(event) => {
                if (isImeComposing(event)) return;
                if (event.key === "Enter" && !event.shiftKey) {
                  event.preventDefault();
                  void onSubmitQuickReply();
                }
              }}
            />
            {activeRunCount > 0 && !quickDraft.trim() ? (
              <button
                type="button"
                className="tc-quick-send is-stop"
                title={t("chat.stop")}
                aria-label={t("chat.stop")}
                onClick={onStopActiveRuns}
              >
                <Square className="h-2.5 w-2.5 fill-current" strokeWidth={0} aria-hidden="true" />
              </button>
            ) : (
              <button
                type="button"
                className="tc-quick-send"
                disabled={!quickDraft.trim() || sending}
                title={sendAriaLabel ?? t("chat.send")}
                aria-label={sendAriaLabel ?? t("chat.send")}
                onClick={() => void onSubmitQuickReply()}
              >
                {sending ? (
                  <MosaicSpinner size={11} />
                ) : (
                  <ArrowUp className="h-3.5 w-3.5 stroke-[2.2]" aria-hidden="true" />
                )}
              </button>
            )}
          </div>
          {sendError ? (
            <p className="m-0 mt-1 px-1 text-[11px] text-err" role="alert">
              {sendError}
            </p>
          ) : null}
        </div>
      )}
    </div>
  );
});
