import type { MutableRefObject } from "react";

import { DecisionEditorDialog } from "@/components/topics/DecisionEditorDialog";
import { DecisionLedgerDialog } from "@/components/topics/DecisionLedgerDialog";
import type { DecisionDraftFromMessage } from "@/components/topics/decisionDisplay";
import { ParticipantDialog } from "@/components/topics/ParticipantDialog";
import { ResourceDialog } from "@/components/topics/ResourceDialog";
import { ConclusionDialog, SubtopicDialog } from "@/components/topics/SubtopicDialog";
import { TopicDetail, type TopicDetailProps } from "@/components/topics/TopicDetail";
import { TopicDetailSkeleton } from "@/components/topics/TopicDetailSkeleton";
import { TopicStagePanel, type TopicStageAgentOption, type TopicStageSurface } from "@/components/topics/TopicStagePanel";
import { TopicStageWindow } from "@/components/topics/TopicStageWindow";
import type { Directory } from "@/components/topics/directory";
import { Drawer } from "@/components/ui/drawer";
import { useToast } from "@/components/ui/toast";
import type { useTopicDecisions } from "@/hooks/useTopicDecisions";
import type { useTopicResources } from "@/hooks/useTopicResources";
import type { useTopicRemoteStage } from "@/hooks/useTopicStage";
import type { ClientConfig } from "@/lib/api";
import type { Agent } from "@/lib/catalog";
import type { MessageAttachment, ParticipantKind, Topic, TopicDecision } from "@/lib/conversation";
import type { StageDisplayMode } from "@/lib/desktop";
import { useI18n } from "@/lib/i18n";
import type { Member } from "@/lib/identity";

export interface TopicConversationOverlaysProps {
  config: ClientConfig;
  topic: Topic | null;
  showNewStage: boolean;
  resourcesPending: boolean;
  currentUserId: string | null;
  agents: Agent[];
  members: Member[];
  people: Array<{ kind: ParticipantKind; id: string; name: string; avatar?: string }>;
  directory: Directory;
  topicDecisions: ReturnType<typeof useTopicDecisions>;
  topicResources: ReturnType<typeof useTopicResources>;
  detailBaseProps: Omit<
    TopicDetailProps,
    | "className"
    | "onCreateDecision"
    | "onEditDecision"
    | "onOpenDecisions"
    | "onOpenResources"
    | "onOpenSubtopic"
    | "onInvite"
    | "onConclusion"
    | "onQuoteToDraft"
  > | null;
  stageAgents: TopicStageAgentOption[];
  effectiveStageAgent: TopicStageAgentOption | null;
  stageDisplayMode: StageDisplayMode;
  resolvedStageSurface: TopicStageSurface;
  availableSurfaces: TopicStageSurface[];
  remoteStage: ReturnType<typeof useTopicRemoteStage>;
  showFloatingStageWindow: boolean;
  showExpandedStageDialog: boolean;
  showEmbeddedStageDrawer: boolean;
  compactDetailRef: MutableRefObject<boolean>;
  subtopicOpen: boolean;
  participantOpen: boolean;
  conclusionOpen: boolean;
  resourcesOpen: boolean;
  decisionsOpen: boolean;
  decisionEditor: { open: boolean; decision: TopicDecision | null; draft: DecisionDraftFromMessage | null };
  drawerOpen: boolean;
  onSelectStageAgent: (agentId: string) => void;
  onSelectStageSurface: (surface: TopicStageSurface) => void;
  onStageModeChange: (mode: StageDisplayMode) => void;
  onSetStageOpen: (open: boolean) => void;
  onSetStageExpanded: (expanded: boolean) => void;
  onSetStageDrawerOpen: (open: boolean) => void;
  onSaveStageScreenshot: () => void;
  onCloseStage: () => void;
  onCloseSubtopic: () => void;
  onCloseParticipant: () => void;
  onCloseConclusion: () => void;
  onCloseResources: () => void;
  onCloseDecisions: () => void;
  onOpenCreateDecision: () => void;
  onOpenEditDecision: (decision: TopicDecision) => void;
  onJumpToDecisionSource: (decision: TopicDecision) => void;
  onCloseDecisionEditor: () => void;
  onDecisionSaved: (saved: TopicDecision, created: boolean, scope: string) => void;
  onDecisionDeleted: (deletedId: string, scope: string) => void;
  onCloseDrawer: () => void;
  onOpenDecisions: () => void;
  onOpenResources: () => void;
  onOpenParticipant: () => void;
  onOpenConclusion: () => void;
  onSelectTopic: (topicId: string) => void;
  onSyncDelta: () => void;
  onTopicMutated?: () => void;
  onPreviewAttachment: (attachment: MessageAttachment, gallery?: MessageAttachment[]) => void;
  onDownloadAttachment: (attachment: MessageAttachment) => void;
  onQuoteToDraft: (snippet: { text: string; mentionName?: string }, closeDrawer?: boolean) => void;
}

/** Modal dialogs, floating/expanded stage windows, and compact drawers for TopicConversationPane. */
export function TopicConversationOverlays({
  config,
  topic,
  showNewStage,
  resourcesPending,
  currentUserId,
  agents,
  members,
  people,
  directory,
  topicDecisions,
  topicResources,
  detailBaseProps,
  stageAgents,
  effectiveStageAgent,
  stageDisplayMode,
  resolvedStageSurface,
  availableSurfaces,
  remoteStage,
  showFloatingStageWindow,
  showExpandedStageDialog,
  showEmbeddedStageDrawer,
  compactDetailRef,
  subtopicOpen,
  participantOpen,
  conclusionOpen,
  resourcesOpen,
  decisionsOpen,
  decisionEditor,
  drawerOpen,
  onSelectStageAgent,
  onSelectStageSurface,
  onStageModeChange,
  onSetStageOpen,
  onSetStageExpanded,
  onSetStageDrawerOpen,
  onSaveStageScreenshot,
  onCloseStage,
  onCloseSubtopic,
  onCloseParticipant,
  onCloseConclusion,
  onCloseResources,
  onCloseDecisions,
  onOpenCreateDecision,
  onOpenEditDecision,
  onJumpToDecisionSource,
  onCloseDecisionEditor,
  onDecisionSaved,
  onDecisionDeleted,
  onCloseDrawer,
  onOpenDecisions,
  onOpenResources,
  onOpenParticipant,
  onOpenConclusion,
  onSelectTopic,
  onSyncDelta,
  onTopicMutated,
  onPreviewAttachment,
  onDownloadAttachment,
  onQuoteToDraft,
}: TopicConversationOverlaysProps) {
  const { t } = useI18n();
  const { toast } = useToast();

  return (
    <>
      {topic && (showFloatingStageWindow || showExpandedStageDialog) ? (
        <TopicStageWindow
          presentation={showExpandedStageDialog ? "expanded" : "floating"}
          topicTitle={topic.title}
          agent={effectiveStageAgent}
          agents={stageAgents}
          onSelectAgent={onSelectStageAgent}
          surface={resolvedStageSurface}
          surfaces={availableSurfaces}
          onSurfaceChange={onSelectStageSurface}
          remoteStage={remoteStage}
          onDockEmbedded={() => onStageModeChange("embedded")}
          onToggleExpanded={(next) => {
            onSetStageExpanded(next);
            if (!next && stageDisplayMode === "embedded") {
              if (compactDetailRef.current) onSetStageDrawerOpen(true);
              else onSetStageOpen(true);
            }
          }}
          onSaveScreenshot={onSaveStageScreenshot}
          onClose={onCloseStage}
        />
      ) : null}

      <Drawer open={showEmbeddedStageDrawer} onClose={onCloseStage} title={t("chat.stage.title")}>
        {topic && stageAgents.length > 0 ? (
          <TopicStagePanel
            className="border-l-0"
            agents={stageAgents}
            selectedAgentId={effectiveStageAgent?.id ?? null}
            onSelectAgent={onSelectStageAgent}
            displayMode={stageDisplayMode}
            onDisplayModeChange={onStageModeChange}
            surface={resolvedStageSurface}
            surfaces={availableSurfaces}
            onSurfaceChange={onSelectStageSurface}
            remoteStage={remoteStage}
            onExpand={() => {
              onSetStageDrawerOpen(false);
              onSetStageExpanded(true);
            }}
            onSaveScreenshot={onSaveStageScreenshot}
            onClose={onCloseStage}
          />
        ) : null}
      </Drawer>

      {topic ? (
        <SubtopicDialog
          open={subtopicOpen}
          config={config}
          topic={topic}
          agents={agents}
          members={members}
          onClose={onCloseSubtopic}
          onCreated={(subtopic) => {
            onCloseSubtopic();
            toast({ message: t("chat.subtopicCreated") });
            onSyncDelta();
            onTopicMutated?.();
            onSelectTopic(subtopic.id);
          }}
        />
      ) : null}

      {topic ? (
        <ParticipantDialog
          open={participantOpen}
          config={config}
          topic={topic}
          agents={agents}
          members={members}
          currentUserId={currentUserId}
          onClose={onCloseParticipant}
          onUpdated={() => {
            onSyncDelta();
            onTopicMutated?.();
          }}
          onFailure={() => undefined}
        />
      ) : null}

      {topic ? (
        <ConclusionDialog
          open={conclusionOpen}
          config={config}
          subtopicId={topic.id}
          onClose={onCloseConclusion}
          onPosted={() => {
            onCloseConclusion();
            toast({ message: t("subtopic.conclusionPosted") });
            onSyncDelta();
            onTopicMutated?.();
          }}
        />
      ) : null}

      <ResourceDialog
        open={resourcesOpen}
        onClose={onCloseResources}
        state={topicResources}
        config={config}
        onPreview={onPreviewAttachment}
        onDownload={onDownloadAttachment}
      />

      {topic ? (
        <DecisionLedgerDialog
          open={decisionsOpen}
          onClose={onCloseDecisions}
          state={topicDecisions}
          directory={directory}
          onCreate={onOpenCreateDecision}
          onEdit={onOpenEditDecision}
          onJumpToSource={onJumpToDecisionSource}
        />
      ) : null}

      {topic ? (
        <DecisionEditorDialog
          open={decisionEditor.open}
          config={config}
          topicId={topic.id}
          topicTitle={topic.title}
          currentUserId={currentUserId}
          people={people}
          decision={decisionEditor.decision}
          draft={decisionEditor.draft}
          onClose={onCloseDecisionEditor}
          onSaved={onDecisionSaved}
          onDeleted={onDecisionDeleted}
        />
      ) : null}

      <Drawer open={drawerOpen} onClose={onCloseDrawer} title={t("chat.detail")}>
        {!showNewStage && topic && !resourcesPending && detailBaseProps ? (
          <TopicDetail
            {...detailBaseProps}
            className="is-inline"
            onCreateDecision={() => {
              onCloseDrawer();
              onOpenCreateDecision();
            }}
            onEditDecision={(decision) => {
              onCloseDrawer();
              onOpenEditDecision(decision);
            }}
            onOpenDecisions={() => {
              onCloseDrawer();
              onOpenDecisions();
            }}
            onOpenResources={() => {
              onCloseDrawer();
              onOpenResources();
            }}
            onOpenSubtopic={(id) => {
              onCloseDrawer();
              onSelectTopic(id);
            }}
            onInvite={() => {
              onCloseDrawer();
              onOpenParticipant();
            }}
            onConclusion={() => {
              onCloseDrawer();
              onOpenConclusion();
            }}
            onQuoteToDraft={(snippet) => onQuoteToDraft(snippet, true)}
          />
        ) : topic ? (
          <TopicDetailSkeleton className="is-inline" />
        ) : null}
      </Drawer>
    </>
  );
}
