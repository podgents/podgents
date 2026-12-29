import { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { X } from "lucide-react";

import { GentLoader } from "@/components/gent/GentLoader";
import { AttachmentPreviewDialog } from "@/components/topics/AttachmentPreviewDialog";
import { RunDetailDialog } from "@/components/topics/RunDetailDialog";
import { Button } from "@/components/ui/button";
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet";
import { useToast } from "@/components/ui/toast";
import { useAgents, useDirectModels, useMachines, useModelService, useProjects, useWorkGroups } from "@/hooks/useCatalog";
import { useEventStream, useMeta } from "@/hooks/useControlPlane";
import { useMembers } from "@/hooks/useMembers";
import { cn } from "@/lib/cn";
import { downloadFile, type MessageAttachment, type Topic } from "@/lib/conversation";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { errorReasonKey } from "@/lib/messages";
import { navigate } from "@/lib/router";
import { useOptionalSession } from "@/lib/session";
import { eventStreamStallTimeoutMs } from "@/lib/streamHealth";
import { useOptionalBotDock } from "@/providers/botDock";
import {
  useOptionalTopicDrawer,
  type TopicDrawerStageRequest,
  type TopicDrawerValue,
} from "@/providers/topicDrawer";

/**
 * Code-split the topic conversation workspace so mounting the global side drawer
 * adds no extra weight to the initial shell bundle.
 */
const TopicConversationPane = lazy(() =>
  import("@/components/topics/TopicConversationPane").then((module) => ({
    default: module.TopicConversationPane,
  })),
);

/**
 * Global floating right-hand topic drawer mounted once inside `AppFrame`.
 * Opens over the active page without changing routes and widens smoothly when
 * the embedded live stage or detail panel is visible.
 */
export function TopicDrawer() {
  const drawer = useOptionalTopicDrawer();
  const botDock = useOptionalBotDock();
  const prevOpenRef = useRef(false);

  // Close the Bot drawer whenever the Topic drawer opens so right-side drawers never stack.
  useEffect(() => {
    const isOpen = Boolean(drawer?.open);
    if (isOpen && !prevOpenRef.current && botDock?.open) {
      botDock.closeBot();
    }
    prevOpenRef.current = isOpen;
  }, [drawer?.open, botDock]);

  if (!drawer || !drawer.topicId) return null;
  return <TopicDrawerHost drawer={drawer} topicId={drawer.topicId} />;
}

function TopicDrawerHost({ drawer, topicId }: { drawer: TopicDrawerValue; topicId: string }) {
  const { t } = useI18n();
  const { open, defaultDetailOpen, stageRequest, closeTopic, selectTopic, notifyTopicMutated } = drawer;
  const [sidePanelExpanded, setSidePanelExpanded] = useState(Boolean(stageRequest || defaultDetailOpen));
  const [topicTitle, setTopicTitle] = useState<string>("");

  useEffect(() => {
    if (!open) {
      setSidePanelExpanded(false);
      setTopicTitle("");
      return;
    }
    if (stageRequest || defaultDetailOpen) {
      setSidePanelExpanded(true);
    }
  }, [open, stageRequest, defaultDetailOpen]);

  return (
    <Sheet open={open} onOpenChange={(next) => { if (!next) closeTopic(); }}>
      <SheetContent
        side="right"
        showClose={false}
        overlayClassName="bg-[rgba(11,32,27,0.16)] backdrop-blur-[1px]"
        data-topic-drawer=""
        data-expanded={sidePanelExpanded ? "true" : "false"}
        className={cn(
          "bot-drawer-surface tc-sheet-content flex flex-col gap-0 overflow-hidden bg-surface p-0 transition-[width] duration-250 ease-ease",
          "w-full max-w-none border-l border-line",
          "desk:inset-y-2.5 desk:right-2.5 desk:h-[calc(100%-20px)] desk:rounded-[20px] desk:border desk:border-line desk:shadow-lg",
          sidePanelExpanded ? "desk:w-[min(95vw,940px)]" : "desk:w-[min(92vw,560px)]",
        )}
      >
        <SheetHeader className="sr-only">
          <SheetTitle>{topicTitle || t("nav.topics")}</SheetTitle>
          <SheetDescription>{t("topics.rail.description")}</SheetDescription>
        </SheetHeader>

        {open ? (
          <Suspense fallback={<TopicDrawerFallback title={topicTitle || t("nav.topics")} onClose={closeTopic} />}>
            <TopicDrawerContent
              topicId={topicId}
              defaultDetailOpen={defaultDetailOpen}
              stageRequest={stageRequest}
              onClose={closeTopic}
              onSelectTopic={selectTopic}
              onSidePanelChange={setSidePanelExpanded}
              onTopicMutated={notifyTopicMutated}
              onTopicTitleChange={setTopicTitle}
            />
          </Suspense>
        ) : null}
      </SheetContent>
    </Sheet>
  );
}

function TopicDrawerContent({
  topicId,
  defaultDetailOpen,
  stageRequest,
  onClose,
  onSelectTopic,
  onSidePanelChange,
  onTopicMutated,
  onTopicTitleChange,
}: {
  topicId: string;
  defaultDetailOpen: boolean;
  stageRequest: TopicDrawerStageRequest | null;
  onClose: () => void;
  onSelectTopic: (topicId: string) => void;
  onSidePanelChange: (open: boolean) => void;
  onTopicMutated: (topicId: string) => void;
  onTopicTitleChange: (title: string) => void;
}) {
  const { t } = useI18n();
  const { toast } = useToast();
  const session = useOptionalSession();
  const config = session?.config ?? { baseUrl: "" };
  const currentUserId = session?.user?.id ?? null;
  const currentUserName = session?.user?.display_name ?? null;
  const authenticated = Boolean(config.workspaceId && config.token);

  const metaState = useMeta(config);
  const stream = useEventStream(config, authenticated, {
    stallTimeoutMs: eventStreamStallTimeoutMs(metaState.meta),
  });
  const agentsState = useAgents(config, authenticated);
  const machinesState = useMachines(config);
  const directModelsState = useDirectModels(config, authenticated);
  const canReadModelService = Boolean(session && (session.can("agent.manage.own") || session.can("agent.manage.all")));
  const modelServiceState = useModelService(config, authenticated && canReadModelService);
  const groupsState = useWorkGroups(config, authenticated);
  const projectsState = useProjects(config);
  const archivedProjectsState = useProjects(config, true);
  const { members } = useMembers(config, authenticated);

  const [openRun, setOpenRun] = useState<{ topicId: string; runId: string } | null>(null);
  const [previewAttachment, setPreviewAttachment] = useState<MessageAttachment | null>(null);
  const [previewGallery, setPreviewGallery] = useState<MessageAttachment[] | undefined>(undefined);

  const agents = agentsState.data ?? [];
  const machines = machinesState.data ?? [];
  const groups = groupsState.data ?? [];
  const projects = projectsState.data ?? [];

  const projectNames = useMemo(() => {
    const map = new Map<string, string>();
    for (const project of archivedProjectsState.data ?? []) map.set(project.id, project.name);
    for (const project of projects) map.set(project.id, project.name);
    return map;
  }, [archivedProjectsState.data, projects]);

  const canManageTopic = useCallback(
    (item: Topic) => {
      if (!currentUserId) return false;
      if (item.participants.some((participant) => participant.kind === "user" && participant.id === currentUserId)) {
        return true;
      }
      if (item.owner.kind !== "agent") return false;
      return agents.some((agent) => agent.id === item.owner.id && agent.created_by === currentUserId);
    },
    [currentUserId, agents],
  );

  const handleDownloadAttachment = useCallback(
    async (attachment: MessageAttachment) => {
      try {
        await downloadFile(config, attachment.file_id, attachment.name);
      } catch (error) {
        const failure = error instanceof ApiFailure ? error : null;
        const reason = failure ? errorReasonKey(failure.code, failure.details?.reason) : null;
        toast({ message: t(reason ?? failure?.messageKey ?? "error.unknown"), tone: "error" });
      }
    },
    [config, t, toast],
  );

  const handlePreviewAttachment = useCallback(
    (attachment: MessageAttachment, gallery?: MessageAttachment[]) => {
      setPreviewAttachment(attachment);
      setPreviewGallery(gallery);
    },
    [],
  );

  const handleExpandFullPage = useCallback(
    (id: string) => {
      onClose();
      navigate(`topics/${id}?view=split`);
    },
    [onClose],
  );

  const handleConversationLoaded = useCallback(
    (loaded: Topic) => {
      onTopicTitleChange(loaded.title);
    },
    [onTopicTitleChange],
  );

  const handleTopicMutated = useCallback(() => {
    onTopicMutated(topicId);
  }, [onTopicMutated, topicId]);

  return (
    <>
      <TopicConversationPane
        embedded
        config={config}
        topicId={topicId}
        stream={stream}
        currentUserId={currentUserId}
        currentUserName={currentUserName}
        agents={agents}
        members={members}
        machines={machines}
        directModels={directModelsState.data ?? null}
        directModelsLoading={directModelsState.loading}
        modelService={modelServiceState.data ?? null}
        groups={groups}
        projects={projects}
        projectName={(id) => projectNames.get(id)}
        canManageTopic={canManageTopic}
        defaultDetailOpen={defaultDetailOpen}
        stageRequest={stageRequest}
        onSidePanelChange={onSidePanelChange}
        onExpandFullPage={handleExpandFullPage}
        onClose={onClose}
        onSelectTopic={onSelectTopic}
        onOpenRun={(tId, rId) => setOpenRun({ topicId: tId, runId: rId })}
        onPreviewAttachment={handlePreviewAttachment}
        onDownloadAttachment={(attachment) => void handleDownloadAttachment(attachment)}
        onReloadMachines={machinesState.reload}
        onTopicMutated={handleTopicMutated}
        onConversationLoaded={handleConversationLoaded}
      />

      {openRun ? (
        <RunDetailDialog
          key={openRun.runId}
          config={config}
          topicId={openRun.topicId}
          runId={openRun.runId}
          onClose={() => setOpenRun(null)}
        />
      ) : null}

      <AttachmentPreviewDialog
        config={config}
        attachment={previewAttachment}
        gallery={previewGallery}
        onDownload={(attachment) => void handleDownloadAttachment(attachment)}
        onClose={() => {
          setPreviewAttachment(null);
          setPreviewGallery(undefined);
        }}
      />
    </>
  );
}

function TopicDrawerFallback({ title, onClose }: { title: string; onClose?: () => void }) {
  const { t } = useI18n();
  return (
    <div className="flex h-full min-h-0 flex-col bg-surface">
      <header className="flex min-h-[calc(52px+var(--safe-top))] flex-none items-center justify-between gap-2 border-b border-line-soft px-3.5 pt-[var(--safe-top)] desk:h-[52px]">
        <span className="truncate text-body font-semibold text-ink">{title}</span>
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
