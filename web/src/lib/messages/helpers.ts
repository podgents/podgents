import type { MessageKey } from "./catalog/types";

const ERROR_REASON_OVERRIDES: Record<string, MessageKey> = {
  "conflict.stale_failure_version": "triage.error.staleFailureVersion",
};

const ERROR_REASONS = new Set([
  "invitation_invalid.email_mismatch", "invitation_invalid.invitation_expired",
  "invitation_invalid.reset_token_invalid", "invitation_invalid.reset_token_expired",
  "elevation_denied.approver_not_qualified", "forbidden.not_participant",
  "forbidden.parent_topic_not_visible", "conflict.email_exists",
  "forbidden.registration_disabled", "invalid_credentials.email_code_invalid",
  "conflict.already_member", "conflict.invitation_exists",
  "conflict.superadmin_requires_transfer", "conflict.self_role_change",
  "forbidden.self_grant_change", "forbidden.delegated_by_must_be_self",
  "forbidden.bot_memory_manager_only", "conflict.memory_entry_limit_reached",
  "conflict.memory_entry_not_active", "forbidden.not_followup_owner",
  "conflict.app_name_exists", "conflict.project_name_exists",
  "conflict.work_group_name_exists", "conflict.workflow_name_exists",
  "conflict.skill_name_exists", "conflict.builtin_skill_cannot_delete",
  "conflict.builtin_skill_cannot_overwrite", "invalid_argument.builtin_skill_name_immutable",
  "conflict.connection_name_exists", "conflict.role_name_taken", "conflict.role_in_use",
  "role_required.superadmin_required", "role_required.permission_not_in_role",
  "role_required.role_not_within_actor", "invalid_argument.owner_only_permission",
  "invitation_invalid.role_deleted", "invalid_argument.masked_value",
  "invalid_argument.unknown_preset", "invalid_argument.invalid_emoji",
  "invalid_argument.invalid_format", "invalid_argument.invalid_file_id",
  "invalid_argument.upload_not_found", "invalid_argument.upload_not_image",
  "invalid_argument.upload_too_large", "invalid_argument.login_provider_not_enabled",
  "unsupported.email_not_configured", "unsupported.provider_not_configured",
  "conflict.bot_disabled", "conflict.bot_private_only",
  "unsupported_configuration.bot_private_only", "conflict.wakeup_already_queued",
  "conflict.cooldown_active", "conflict.agent_archived", "conflict.agent_disabled",
  "conflict.followup_limit_reached", "conflict.todo_not_open",
  "conflict.followup_not_scheduled", "invalid_argument.memory_limit_exceeded",
  "invalid_argument.private_agent_creator_only", "invalid_argument.empty_window",
  "invalid_argument.time_must_be_future", "conflict.watcher_limit_reached",
  "conflict.webhook_limit_reached", "conflict.webhook_disabled",
  "conflict.webhook_replay_detected", "forbidden.external_provenance_restricted",
  "invalid_argument.blocked_host", "invalid_argument.blocked_ip",
  "invalid_argument.unsupported_scheme", "invalid_argument.userinfo_not_allowed",
  "conflict.takeover_limit_reached", "conflict.takeover_already_controlled",
  "conflict.takeover_controlled_by_other", "conflict.takeover_expired",
  "conflict.takeover_not_active", "conflict.takeover_in_control",
  "conflict.stage_control_occupied", "conflict.machine_stage_limit",
  "precondition_failed.official_runtime_host", "precondition_failed.machine_offline",
  "precondition_failed.machine_revoked", "timeout.stage_screenshot_timeout",
  "forbidden.stage_session_forbidden", "forbidden.desktop_machine_owner_only",
  "conflict.message_already_read", "forbidden.not_message_author",
  "invalid_argument.desktop_source_local_only", "invalid_argument.vdesktop_pool_disabled",
  "invalid_argument.machine_not_found", "invalid_argument.machine_revoked",
  "invalid_argument.official_runtime_host", "precondition_failed.vdesktop_pinned_machine_not_found",
  "precondition_failed.vdesktop_pinned_machine_revoked", "precondition_failed.vdesktop_pinned_pool_disabled",
  "unavailable.vdesktop_pinned_machine_offline", "unavailable.vdesktop_pinned_docker_unavailable",
  "conflict.vdesktop_pinned_machine_full", "conflict.vdesktop_pinned_machine_mismatch",
  "conflict.vdesktop_pool_capacity_exhausted", "unavailable.vdesktop_host_offline",
  "conflict.integration_app_already_exists",
]);

const FAILURE_STAGES = new Set(["lease", "spawn", "tool", "auth", "context", "quota", "report", "reconcile", "unknown"]);
const FAILURE_REASONS = new Set([
  "workdir_too_long", "tool_exited", "tool_timeout", "tool_idle_timeout",
  "reconcile_timeout", "machine_offline", "tool_start_failed",
  "tool_not_available", "model_quota_exceeded",
]);
const CONTINUE_ACTIONS = new Set([
  "retry_run", "lease_lost", "run_process_exited", "agent_disabled",
  "workspace_deleted", "tool_start_failed", "workspace_dir_unusable",
  "start_rejected", "daemon_stopped",
]);

/** Maps registered server error code/reason pairs to message keys. */
export function errorReasonKey(code: string, reason: unknown): MessageKey | null {
  if (typeof reason !== "string") return null;
  const pair = `${code}.${reason}`;
  return ERROR_REASON_OVERRIDES[pair] ?? (ERROR_REASONS.has(pair) ? (`error.reason.${pair}` as MessageKey) : null);
}

/** Resolves a run failure stage id to its message key. */
export function failureStageKey(stage: string | undefined): MessageKey {
  return stage && FAILURE_STAGES.has(stage) ? (`run.failureStage.${stage}` as MessageKey) : "run.failureStage.unknown";
}

/** Resolves a run continuation action id to its message key. */
export function continueActionKey(key: string | undefined): MessageKey {
  if (key === "run.continue.login_tool") return "run.continue.login_tool";
  return key && CONTINUE_ACTIONS.has(key) ? (`run.continue.${key}` as MessageKey) : "run.continue.unknown";
}

/** Resolves a run failure reason id to its message key. */
export function failureReasonKey(reason: string | undefined): MessageKey {
  return reason && FAILURE_REASONS.has(reason) ? (`run.failureReason.${reason}` as MessageKey) : "run.failureReason.unknown";
}
