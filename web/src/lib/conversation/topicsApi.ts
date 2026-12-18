import {
  deleteJson,
  encodeSegment,
  getJson,
  idempotencyKey,
  patchJson,
  postJson,
  requireWorkspace,
  withQuery,
  workspacePath,
  type ClientConfig,
  type QueryParamValue,
} from "../api";
import type { MessageBlock } from "../richBlocks";
import type {
  CreateTopicDecisionInput,
  Message,
  MessageDeliveryMode,
  ParticipantKind,
  SubmitMessageInteractionResult,
  Topic,
  TopicDecision,
  TopicDecisionStatus,
  TopicMode,
  TopicResource,
  TopicStatus,
  TopicUpdate,
  TopicVisibility,
  UpdateTopicDecisionInput,
  WorkItem,
} from "./topicTypes";

/** Topic, message, subtopic, resource, and decision-ledger API endpoints. */

interface TopicList {
  items: Topic[];
  next_cursor?: string;
  has_more: boolean;
}

interface MessageList {
  items: Message[];
  after_sequence: number;
  has_more: boolean;
}

interface TopicWrite {
  title?: string;
  visibility: TopicVisibility;
  mode: TopicMode;
  owner?: { kind: ParticipantKind; id: string };
  participants?: Array<{ kind: ParticipantKind; id: string }>;
  project_id?: string;
  group_id?: string;
  first_message: {
    body_format: "markdown" | "code" | "attachment_only";
    body?: string;
    mentions?: string[];
    attachment_ids?: string[];
    client_message_id?: string;
  };
  fields?: Record<string, unknown>;
}

interface MessageWrite {
  body_format: "markdown" | "code" | "attachment_only";
  body?: string;
  blocks?: MessageBlock[];
  mentions?: string[];
  attachment_ids?: string[];
  client_message_id?: string;
  delivery_mode?: MessageDeliveryMode;
}

function topicPath(
  config: ClientConfig,
  topicId: string,
  suffix = "",
  query?: Record<string, QueryParamValue>,
): string {
  return workspacePath(requireWorkspace(config), withQuery(`/topics/${encodeSegment(topicId)}${suffix}`, query));
}

export function listTopics(
  config: ClientConfig,
  query: {
    q?: string;
    status?: TopicStatus;
    visibility?: TopicVisibility;
    archived?: boolean;
    project_id?: string;
    participant_id?: string;
    running?: boolean;
    parent_topic_id?: string;
    limit?: number;
    cursor?: string;
  } = {},
  signal?: AbortSignal,
) {
  return getJson<TopicList>(
    config,
    workspacePath(requireWorkspace(config), withQuery("/topics", query)),
    signal,
  );
}

export function getTopic(config: ClientConfig, topicId: string, signal?: AbortSignal) {
  return getJson<Topic>(config, topicPath(config, topicId), signal);
}

export function createTopic(config: ClientConfig, body: TopicWrite, key?: string) {
  return postJson<Topic>(config, workspacePath(requireWorkspace(config), "/topics"), body, { idempotencyKey: key });
}

/** Updates a topic; omits `If-Match` when `ifMatch` is unspecified for independent toggles. */
export function updateTopic(config: ClientConfig, topicId: string, body: TopicUpdate, ifMatch?: number) {
  return patchJson<Topic>(config, topicPath(config, topicId), body, { ifMatch });
}

export function listMessages(
  config: ClientConfig,
  topicId: string,
  options: { afterSequence?: number; toSequence?: number; limit?: number } = {},
  signal?: AbortSignal,
) {
  return getJson<MessageList>(
    config,
    topicPath(config, topicId, "/messages", {
      after_sequence: options.afterSequence,
      to_sequence: options.toSequence,
      limit: options.limit,
    }),
    signal,
  );
}

/** Fetches a single message by ID including its latest interactive block states. */
export function getMessage(config: ClientConfig, topicId: string, messageId: string, signal?: AbortSignal) {
  return getJson<Message>(config, topicPath(config, topicId, `/messages/${encodeSegment(messageId)}`), signal);
}

/** Submits a user's response to an interactive block on a message. */
export function submitMessageInteraction(
  config: ClientConfig,
  topicId: string,
  messageId: string,
  blockId: string,
  payload: Record<string, unknown>,
  options?: { clientMessageId?: string; idempotencyKey?: string },
) {
  return postJson<SubmitMessageInteractionResult>(
    config,
    topicPath(config, topicId, `/messages/${encodeSegment(messageId)}/interactions/${encodeSegment(blockId)}/submit`),
    {
      payload,
      ...(options?.clientMessageId ? { client_message_id: options.clientMessageId } : {}),
    },
    { idempotencyKey: options?.idempotencyKey ?? idempotencyKey() },
  );
}

/** Sends a message (200 stored or 202 queued for continuation). */
export function postMessage(
  config: ClientConfig,
  topicId: string,
  body: MessageWrite,
  key?: string,
  signal?: AbortSignal,
) {
  return postJson<Message>(config, topicPath(config, topicId, "/messages"), body, {
    idempotencyKey: key,
    signal,
  });
}

/** Withdraws an unread user message before any agent claims or consumes it. */
export function withdrawMessage(config: ClientConfig, topicId: string, messageId: string, key?: string) {
  return postJson<Message>(
    config,
    topicPath(config, topicId, `/messages/${encodeSegment(messageId)}/withdraw`),
    undefined,
    { idempotencyKey: key },
  );
}

export function createSubtopic(
  config: ClientConfig,
  topicId: string,
  body: {
    title?: string;
    mode?: TopicMode;
    owner: { kind: ParticipantKind; id: string };
    participants: Array<{ kind: ParticipantKind; id: string }>;
    background?: string;
    first_message: MessageWrite;
    fields?: Record<string, unknown>;
  },
) {
  return postJson<Topic>(config, topicPath(config, topicId, "/subtopics"), body);
}

export function startSubtopic(config: ClientConfig, topicId: string) {
  return postJson<Topic>(config, topicPath(config, topicId, "/start"), {});
}

export function postConclusion(config: ClientConfig, topicId: string, body: string) {
  return postJson<Message>(config, topicPath(config, topicId, "/conclusions"), { body });
}

export function listTopicWorkItems(config: ClientConfig, topicId: string, signal?: AbortSignal) {
  return getJson<WorkItem[]>(config, topicPath(config, topicId, "/work-items"), signal);
}

export function listTopicResources(config: ClientConfig, topicId: string, signal?: AbortSignal) {
  return getJson<TopicResource[]>(config, topicPath(config, topicId, "/resources"), signal);
}

export function listTopicDecisions(
  config: ClientConfig,
  topicId: string,
  options: { status?: TopicDecisionStatus } = {},
  signal?: AbortSignal,
) {
  return getJson<TopicDecision[]>(
    config,
    topicPath(config, topicId, "/decisions", { status: options.status }),
    signal,
  );
}

export function createTopicDecision(
  config: ClientConfig,
  topicId: string,
  body: CreateTopicDecisionInput,
  key?: string,
) {
  return postJson<TopicDecision>(config, topicPath(config, topicId, "/decisions"), body, { idempotencyKey: key });
}

export function updateTopicDecision(
  config: ClientConfig,
  topicId: string,
  decisionId: string,
  body: UpdateTopicDecisionInput,
  key?: string,
) {
  return patchJson<TopicDecision>(
    config,
    topicPath(config, topicId, `/decisions/${encodeSegment(decisionId)}`),
    body,
    { idempotencyKey: key },
  );
}

export function deleteTopicDecision(config: ClientConfig, topicId: string, decisionId: string, key?: string) {
  return deleteJson<void>(config, topicPath(config, topicId, `/decisions/${encodeSegment(decisionId)}`), {
    idempotencyKey: key,
  });
}

/** Cancels all free-discussion activity in a topic. */
export function cancelTopicResponses(config: ClientConfig, topicId: string) {
  return postJson<{ cancel_requested: boolean }>(config, topicPath(config, topicId, "/cancel"));
}
