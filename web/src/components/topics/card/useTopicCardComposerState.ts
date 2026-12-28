import { useCallback, useEffect, useRef, useState, type DragEvent as ReactDragEvent, type RefObject } from "react";

import { readDraft, readDraftQuote, type DraftScope } from "@/lib/composerDraft";

function hasDraggedFiles(event: ReactDragEvent<HTMLElement>): boolean {
  return Array.from(event.dataTransfer?.types ?? []).includes("Files");
}

export interface UseTopicCardComposerStateParams {
  topicId: string;
  listTopicId: string;
  draftScope?: DraftScope;
  sendingRef: RefObject<boolean>;
  attachmentCount: number;
  onAcknowledge: () => void;
  onUploadFiles: (files: FileList) => Promise<void>;
}

/** Manages inline composer expand/collapse, mention requests, and file drop overlay for a TopicCard. */
export function useTopicCardComposerState({
  topicId,
  listTopicId,
  draftScope,
  sendingRef,
  attachmentCount,
  onAcknowledge,
  onUploadFiles,
}: UseTopicCardComposerStateParams) {
  const [composerActive, setComposerActive] = useState(() => Boolean(readDraft(listTopicId, draftScope) || readDraftQuote(listTopicId, draftScope)));
  const [autoMention, setAutoMention] = useState(false);
  const [mentionRequest, setMentionRequest] = useState<{ name: string; seq: number } | null>(null);
  const [quickDraft, setQuickDraft] = useState("");
  const [fileDragOver, setFileDragOver] = useState(false);

  const mentionSeqRef = useRef(0);
  const dragDepthRef = useRef(0);
  const composerWrapRef = useRef<HTMLDivElement | null>(null);
  const quickFileRef = useRef<HTMLInputElement | null>(null);

  const collapseComposer = useCallback(() => {
    setAutoMention(false);
    setMentionRequest(null);
    setComposerActive(false);
  }, []);

  const expandComposer = useCallback(
    (opts: { mention?: boolean; targetName?: string | null } = {}) => {
      const viewport = document.getElementById(`topic-stream-${topicId}`);
      const nearBottom = viewport
        ? viewport.scrollHeight - viewport.scrollTop - viewport.clientHeight <= 56
        : false;
      setAutoMention(Boolean(opts.mention));
      if (opts.targetName) {
        mentionSeqRef.current += 1;
        setMentionRequest({ name: opts.targetName, seq: mentionSeqRef.current });
      } else {
        setMentionRequest(null);
      }
      setComposerActive(true);
      if (nearBottom && viewport) {
        window.requestAnimationFrame(() => {
          viewport.scrollTop = viewport.scrollHeight;
        });
      }
    },
    [topicId],
  );

  // Collapse the expanded inline composer automatically when focus leaves it empty.
  useEffect(() => {
    if (!composerActive) return;
    const maybeCollapse = (target: EventTarget | null) => {
      if (sendingRef.current) return;
      const wrap = composerWrapRef.current;
      if (!wrap) return;
      if (target instanceof Node) {
        if (wrap.contains(target)) return;
        if (
          target instanceof Element &&
          target.closest("[data-radix-popper-content-wrapper], [role='listbox'], [role='dialog']")
        ) {
          return;
        }
      }
      if (readDraft(topicId, draftScope).trim().length > 0 || readDraftQuote(topicId, draftScope) || attachmentCount > 0) return;
      collapseComposer();
    };
    const onPointerDown = (event: PointerEvent) => maybeCollapse(event.target);
    const onFocusIn = (event: FocusEvent) => maybeCollapse(event.target);
    document.addEventListener("pointerdown", onPointerDown, true);
    document.addEventListener("focusin", onFocusIn, true);
    return () => {
      document.removeEventListener("pointerdown", onPointerDown, true);
      document.removeEventListener("focusin", onFocusIn, true);
    };
  }, [composerActive, sendingRef, topicId, draftScope?.userId, draftScope?.workspaceId, attachmentCount, collapseComposer]);

  // Reset the file drop overlay if a drag is cancelled or ends outside the card.
  useEffect(() => {
    if (!fileDragOver) return;
    const clearDrag = () => {
      dragDepthRef.current = 0;
      setFileDragOver(false);
    };
    window.addEventListener("dragend", clearDrag);
    window.addEventListener("drop", clearDrag);
    window.addEventListener("blur", clearDrag);
    return () => {
      window.removeEventListener("dragend", clearDrag);
      window.removeEventListener("drop", clearDrag);
      window.removeEventListener("blur", clearDrag);
    };
  }, [fileDragOver]);

  const handleCardDragEnter = useCallback((event: ReactDragEvent<HTMLElement>) => {
    if (!hasDraggedFiles(event)) return;
    event.preventDefault();
    dragDepthRef.current += 1;
    setFileDragOver(true);
  }, []);

  const handleCardDragOver = useCallback((event: ReactDragEvent<HTMLElement>) => {
    if (!hasDraggedFiles(event)) return;
    event.preventDefault();
    event.dataTransfer.dropEffect = "copy";
  }, []);

  const handleCardDragLeave = useCallback(
    (event: ReactDragEvent<HTMLElement>) => {
      if (!fileDragOver) return;
      event.preventDefault();
      dragDepthRef.current = Math.max(0, dragDepthRef.current - 1);
      if (dragDepthRef.current === 0) setFileDragOver(false);
    },
    [fileDragOver],
  );

  const handleCardDrop = useCallback(
    (event: ReactDragEvent<HTMLElement>) => {
      if (!hasDraggedFiles(event)) return;
      event.preventDefault();
      dragDepthRef.current = 0;
      setFileDragOver(false);
      const files = event.dataTransfer?.files;
      if (files && files.length > 0) {
        onAcknowledge();
        expandComposer();
        void onUploadFiles(files);
      }
    },
    [onAcknowledge, expandComposer, onUploadFiles],
  );

  const handleSubmitted = useCallback(() => {
    setAutoMention(false);
    setMentionRequest(null);
    setQuickDraft("");
    setComposerActive(false);
  }, []);

  const handleMentionAgent = useCallback(
    (agentName: string) => {
      onAcknowledge();
      expandComposer({ targetName: agentName });
    },
    [onAcknowledge, expandComposer],
  );

  return {
    composerWrapRef,
    quickFileRef,
    composerActive,
    setComposerActive,
    autoMention,
    mentionRequest,
    quickDraft,
    setQuickDraft,
    fileDragOver,
    expandComposer,
    collapseComposer,
    handleCardDragEnter,
    handleCardDragOver,
    handleCardDragLeave,
    handleCardDrop,
    handleSubmitted,
    handleMentionAgent,
  };
}
