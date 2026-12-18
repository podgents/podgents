import type { RoutingRule } from "../catalog";
import type { MessageBlock, MessageInteraction } from "../richBlocks";

/** Topic, message, work-item, resource, and decision-ledger contract types. */

export type TopicVisibility = "public" | "private";
export type TopicMode = "directed" | "free";
export type TopicStatus = "todo" | "in_progress" | "awaiting_feedback" | "done" | "cancelled";
export type ParticipantKind = "user" | "agent";

export interface TopicOwner {
  kind: ParticipantKind;
  id: string;
  name?: string;
  avatar?: string;
}

export interface TopicParticipant {
  kind: ParticipantKind;
  id: string;
  name?: string;
  avatar?: string;
  role: "owner" | "member";
  is_bot?: boolean;
}

export interface SubtopicSummary {
  id: string;
  title: string;
  visibility: TopicVisibility;
  status: TopicStatus;
  mode: TopicMode;
  owner: TopicOwner;
  running_agents?: string[];
  started_at?: string;
  created_at: string;
}

export interface SubtopicProgress {
  total: number;
  todo: number;
  in_progress: number;
  awaiting_feedback: number;
  done: number;
  cancelled: number;
}

export interface TopicFieldValue {
  field_id: string;
  key: string;
  label: string;
  field_type: "text" | "number" | "date" | "select";
  required?: boolean;
  options?: string[];
  value: unknown;
  definition_removed?: boolean;
  updated_at?: string;
}

export interface Round {
  id: string;
  topic_id: string;
  state: "open" | "ended";
  mode: TopicMode;
  opened_at?: string;
  ended_at?: string;
  ended_by?: string;
  silent: boolean;
  in_flight?: number;
  cancelled_free_replies?: number;
  watermark: number;
}

export interface TopicGroupSnapshot {
  group_id: string;
  name: string;
  prompt?: string;
  first_handler_agent_id?: string;
  routing_rules: RoutingRule[];
  roster: string[];
}

export interface TopicLastMessage {
  kind: "user" | "agent" | "system";
  author_id: string;
  author_name?: string;
  body_format: "markdown" | "code" | "attachment_only";
  excerpt: string;
  attachments: number;
  sequence: number;
  created_at: string;
}

export interface Topic {
  id: string;
  workspace_id: string;
  parent_topic_id?: string;
  title: string;
  visibility: TopicVisibility;
  status: TopicStatus;
  mode: TopicMode;
  owner: TopicOwner;
  participants: TopicParticipant[];
  project_id?: string;
  group?: TopicGroupSnapshot;
  background?: string;
  subtopics: SubtopicSummary[];
  subtopic_progress?: SubtopicProgress;
  fields?: TopicFieldValue[];
  round?: Round;
  watermark: number;
  pending_work: number;
  last_message?: TopicLastMessage;
  running_agents?: string[];
  creator?: TopicOwner;
  started_at?: string;
  started_by?: string;
  created_by: string;
  created_at: string;
  updated_at: string;
  pinned_at?: string;
  archived_at?: string;
  version: number;
}

export interface MessageAttachment {
  file_id: string;
  name: string;
  content_type?: string;
  size_bytes?: number;
  checksum?: string;
  status: "attached" | "missing";
  uploaded_by?: string;
  created_at?: string;
}

export interface Message {
  id: string;
  topic_id: string;
  round_id?: string;
  state: "pending" | "delivered" | "processed" | "failed";
  sequence: number;
  author_kind: "user" | "agent" | "system";
  author_id: string;
  caused_by?: string;
  body_format: "markdown" | "code" | "attachment_only";
  body?: string;
  mentions?: string[];
  meta?: Record<string, unknown>;
  blocks?: MessageBlock[];
  interactions?: MessageInteraction[];
  attachments?: MessageAttachment[];
  withdrawn_at?: string;
  withdrawn_by?: string;
  created_at: string;
}

export interface WorkItem {
  id: string;
  workspace_id: string;
  topic_id: string;
  round_id: string;
  agent_id: string;
  source_event_key: string;
  triggers: Array<"mention" | "direct" | "group_first" | "group_handoff" | "free">;
  trigger_message_id?: string;
  input_watermark: number;
  origin_user_id: string;
  state: "pending" | "claimed" | "completed" | "cancelled";
  outcome?: "replied" | "no_reply" | "failed";
  created_at: string;
  claimed_at?: string;
  completed_at?: string;
}

export interface TopicUpdate {
  title?: string;
  status?: TopicStatus;
  mode?: TopicMode;
  visibility?: TopicVisibility;
  owner?: { kind: ParticipantKind; id: string };
  participants?: Array<{ kind: ParticipantKind; id: string }>;
  project_id?: string;
  fields?: Record<string, unknown>;
  pinned?: boolean;
  archived?: boolean;
}

export type MessageDeliveryMode = "queue" | "interrupt";

export interface SubmitMessageInteractionResult {
  interaction: MessageInteraction;
  message: Message;
  reply_message?: Message;
}

export type TopicResourceKind = "file" | "link";

export interface TopicResourceLink {
  url: string;
  title?: string;
  message_id?: string;
}

export interface TopicResource {
  kind: TopicResourceKind;
  created_at: string;
  file?: MessageAttachment;
  link?: TopicResourceLink;
}

export type TopicDecisionStatus = "active" | "superseded" | "reverted";
export type TopicDecisionReferenceKind = "pull_request" | "issue" | "commit" | "link";
export type TopicDecisionSourceKind = "message" | "conclusion";

export interface TopicDecisionActor {
  kind: ParticipantKind;
  id: string;
  name?: string;
  avatar?: string;
}

export interface TopicDecisionReference {
  url: string;
  title?: string;
  kind?: TopicDecisionReferenceKind;
}

export interface TopicDecision {
  id: string;
  workspace_id: string;
  topic_id: string;
  title: string;
  rationale?: string;
  status: TopicDecisionStatus;
  decided_by: TopicDecisionActor;
  decided_at: string;
  source_topic_id?: string;
  source_topic_title?: string;
  source_message_id?: string;
  source_sequence?: number;
  source_kind?: TopicDecisionSourceKind;
  source_excerpt?: string;
  source_restricted?: boolean;
  references: TopicDecisionReference[];
  created_by: TopicDecisionActor;
  created_at: string;
  updated_at: string;
}

export interface CreateTopicDecisionInput {
  title: string;
  rationale?: string;
  status?: TopicDecisionStatus;
  decided_by?: { kind: ParticipantKind; id: string };
  decided_at?: string;
  source_message_id?: string;
  source_excerpt?: string;
  references?: TopicDecisionReference[];
}

export interface UpdateTopicDecisionInput {
  title?: string;
  rationale?: string;
  status?: TopicDecisionStatus;
  decided_by?: { kind: ParticipantKind; id: string };
  decided_at?: string;
  source_message_id?: string;
  source_excerpt?: string;
  references?: TopicDecisionReference[];
}
