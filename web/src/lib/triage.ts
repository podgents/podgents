import { request, type ClientConfig } from "./api";
import { ApiFailure } from "./errors";
import type { AlertEvent } from "./alerting";
import type { BotTakeover } from "./bot";
import type { Operation } from "./conversation";
import type { MessageBlock } from "./richBlocks";

export type TriageKind = "elevation" | "takeover" | "interaction" | "alert" | "failure";
export type TriageFilter = "all" | TriageKind;
export type TriageSeverity = "critical" | "high" | "medium" | "low";

export interface TriageCounts {
  elevation: number;
  takeover: number;
  interaction: number;
  alert: number;
  failure: number;
}

export interface TriageElevation extends Operation {
  agent_name?: string;
  agent_avatar?: string;
  topic_title?: string;
  requested_by_name?: string;
}

export interface TriageTakeover extends BotTakeover {
  agent_name?: string;
  agent_avatar?: string;
  topic_title?: string;
  can_act: boolean;
  can_manage: boolean;
}

export interface TriageInteraction {
  topic_id: string;
  topic_title: string;
  topic_owner_kind?: string;
  topic_owner_id?: string;
  message_id: string;
  block_id: string;
  block_type: "form" | "confirm" | "checklist";
  block: MessageBlock;
  author_kind: string;
  author_id?: string;
  author_name?: string;
  author_avatar?: string;
  can_respond: boolean;
  created_at: string;
}

export interface TriageFailure {
  source: "run" | "automation";
  run_id?: string;
  workflow_id?: string;
  workflow_name?: string;
  state?: string;
  failure_stage?: string;
  failure_reason?: string;
  failure_detail?: string;
  failure_version?: string;
  retryable?: boolean;
  attempt_count?: number;
  trigger?: string;
}

export interface TriageItem {
  id: string;
  kind: TriageKind;
  severity: TriageSeverity;
  title: string;
  subtitle?: string;
  topic_id?: string;
  topic_title?: string;
  agent_id?: string;
  agent_name?: string;
  agent_avatar?: string;
  link: string;
  can_act: boolean;
  created_at: string;
  expires_at?: string;
  elevation?: TriageElevation;
  takeover?: TriageTakeover;
  interaction?: TriageInteraction;
  alert?: AlertEvent;
  failure?: TriageFailure;
}

export interface TriageResponse {
  total: number;
  counts: TriageCounts;
  items: TriageItem[];
  has_more?: boolean;
  unavailable_kinds?: TriageKind[];
}

export const EMPTY_TRIAGE_COUNTS: TriageCounts = {
  elevation: 0,
  takeover: 0,
  interaction: 0,
  alert: 0,
  failure: 0,
};

function requireWorkspaceId(config: ClientConfig): string {
  if (!config.workspaceId) {
    throw new ApiFailure({
      code: "workspace_scope_mismatch",
      message_key: "error.workspace_scope_mismatch",
      retryable: false,
      schema_version: "v1",
      details: {},
    });
  }
  return config.workspaceId;
}

export function listTriage(
  config: ClientConfig,
  options?: { kind?: TriageFilter; limit?: number; offset?: number; signal?: AbortSignal },
): Promise<TriageResponse> {
  const params = new URLSearchParams();
  if (options?.kind && options.kind !== "all") params.set("kind", options.kind);
  if (options?.limit && options.limit > 0) params.set("limit", String(options.limit));
  if (options?.offset && options.offset > 0) params.set("offset", String(options.offset));
  const query = params.toString();
  const wsId = encodeURIComponent(requireWorkspaceId(config));
  const path = `/api/v1/workspaces/${wsId}/triage${query ? `?${query}` : ""}`;
  return request<TriageResponse>(config, path, {
    signal: options?.signal,
  });
}

export interface DismissTriageFailureInput {
  source: "run" | "automation";
  run_id: string;
  workflow_id?: string;
  failure_version?: string;
}

/** Dismisses a pending failed agent run or automation run from the triage inbox. */
export function dismissTriageFailure(
  config: ClientConfig,
  input: DismissTriageFailureInput,
): Promise<{ dismissed: boolean }> {
  const wsId = encodeURIComponent(requireWorkspaceId(config));
  return request<{ dismissed: boolean }>(config, `/api/v1/workspaces/${wsId}/triage/failures/dismiss`, {
    method: "POST",
    body: input,
  });
}
