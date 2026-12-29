import type { ReactNode } from "react";

import type { ClientConfig } from "@/lib/api";
import type { Agent, DirectModelConfig, Machine, ModelService, Project, WorkGroup } from "@/lib/catalog";
import type { MessageAttachment, Topic } from "@/lib/conversation";
import type { ApiFailure } from "@/lib/errors";
import type { Member } from "@/lib/identity";
import type { TopicDrawerStageRequest } from "@/providers/topicDrawer";
import type { EventEnvelope } from "@contracts/event-envelope";

export interface TopicConversationPaneProps {
  config: ClientConfig;
  topicId: string | null;
  stream: {
    events: EventEnvelope[];
    cursor: number;
    status: string;
    attempts: number;
    resetReason: string | null;
    retry: () => void;
  };
  currentUserId: string | null;
  currentUserName?: string | null;
  agents: Agent[];
  members: Member[];
  machines: Machine[];
  directModels?: DirectModelConfig | null;
  directModelsLoading?: boolean;
  modelService?: ModelService | null;
  groups: WorkGroup[];
  projects: Project[];
  projectName: (id: string) => string | undefined;
  canManageTopic: (topic: Topic) => boolean;
  /** Optional left rail & splitter rendered inside the shared `.chat-layout` grid (split view). */
  rail?: ReactNode;
  railWidth?: number;
  /** Suppress CSS entrance fade when mounted via the View Transition API. */
  skipEntrance?: boolean;
  /** True when creating a new topic in split view. */
  creating?: boolean;
  /** Allow empty state to fall back to NewTopicStage when the workspace has no topics yet. */
  allowEmptyNewStage?: boolean;
  /** True when the pane lives inside a slide-over sheet rather than the split view. */
  embedded?: boolean;
  /** Initial open state for the right-hand TopicDetail column. */
  defaultDetailOpen?: boolean;
  /** Optional imperative request to open the embedded live stage panel on a specific agent or surface. */
  stageRequest?: TopicDrawerStageRequest | null;
  /** Reports when either the embedded stage or detail side column is visible so a drawer host can resize. */
  onSidePanelChange?: (open: boolean) => void;
  /** Optional expand button placed in the header action row when embedded in a global drawer. */
  onExpandFullPage?: (topicId: string) => void;
  /** Parent list loading/failure passed from split view. */
  listLoading?: boolean;
  listFailure?: ApiFailure | null;
  keepUnselected?: boolean;
  railOpen?: boolean;
  onOpenRail?: () => void;
  /** Optional close button placed in the header action row when embedded in a sheet. */
  onClose?: () => void;
  onSelectTopic: (topicId: string) => void;
  onOpenRun: (topicId: string, runId: string) => void;
  onPreviewAttachment: (attachment: MessageAttachment, gallery?: MessageAttachment[]) => void;
  onDownloadAttachment: (attachment: MessageAttachment) => void;
  onReloadMachines?: () => void;
  onTopicCreated?: (created: Topic) => void;
  onTopicMutated?: () => void;
  onConversationLoaded?: (topic: Topic) => void;
  onNotFound?: (topicId: string) => void;
}
