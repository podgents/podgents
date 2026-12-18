import type { MessageKey } from "./catalog/types";

/** Known `details.reason` values map to registered text; unknown ones show only the error code. */
const ERROR_REASON_KEYS: Record<string, MessageKey> = {
  "invitation_invalid.email_mismatch": "error.reason.invitation_invalid.email_mismatch",
  "invitation_invalid.invitation_expired": "error.reason.invitation_invalid.invitation_expired",
  "invitation_invalid.reset_token_invalid": "error.reason.invitation_invalid.reset_token_invalid",
  "invitation_invalid.reset_token_expired": "error.reason.invitation_invalid.reset_token_expired",
  "elevation_denied.approver_not_qualified": "error.reason.elevation_denied.approver_not_qualified",
  "forbidden.not_participant": "error.reason.forbidden.not_participant",
  "forbidden.parent_topic_not_visible": "error.reason.forbidden.parent_topic_not_visible",
  "conflict.email_exists": "error.reason.conflict.email_exists",
  "forbidden.registration_disabled": "error.reason.forbidden.registration_disabled",
  "invalid_credentials.email_code_invalid": "error.reason.invalid_credentials.email_code_invalid",
  "conflict.already_member": "error.reason.conflict.already_member",
  "conflict.invitation_exists": "error.reason.conflict.invitation_exists",
  "conflict.superadmin_requires_transfer": "error.reason.conflict.superadmin_requires_transfer",
  "conflict.self_role_change": "error.reason.conflict.self_role_change",
  "forbidden.self_grant_change": "error.reason.forbidden.self_grant_change",
  "forbidden.delegated_by_must_be_self": "error.reason.forbidden.delegated_by_must_be_self",
  "forbidden.bot_memory_manager_only": "error.reason.forbidden.bot_memory_manager_only",
  "conflict.memory_entry_limit_reached": "error.reason.conflict.memory_entry_limit_reached",
  "conflict.memory_entry_not_active": "error.reason.conflict.memory_entry_not_active",
  "forbidden.not_followup_owner": "error.reason.forbidden.not_followup_owner",
  "conflict.app_name_exists": "error.reason.conflict.app_name_exists",
  "conflict.project_name_exists": "error.reason.conflict.project_name_exists",
  "conflict.work_group_name_exists": "error.reason.conflict.work_group_name_exists",
  "conflict.workflow_name_exists": "error.reason.conflict.workflow_name_exists",
  "conflict.skill_name_exists": "error.reason.conflict.skill_name_exists",
  "conflict.builtin_skill_cannot_delete": "error.reason.conflict.builtin_skill_cannot_delete",
  "conflict.builtin_skill_cannot_overwrite": "error.reason.conflict.builtin_skill_cannot_overwrite",
  "invalid_argument.builtin_skill_name_immutable": "error.reason.invalid_argument.builtin_skill_name_immutable",
  "conflict.connection_name_exists": "error.reason.conflict.connection_name_exists",
  "conflict.role_name_taken": "error.reason.conflict.role_name_taken",
  "conflict.role_in_use": "error.reason.conflict.role_in_use",
  "role_required.superadmin_required": "error.reason.role_required.superadmin_required",
  "role_required.permission_not_in_role": "error.reason.role_required.permission_not_in_role",
  "role_required.role_not_within_actor": "error.reason.role_required.role_not_within_actor",
  "invalid_argument.owner_only_permission": "error.reason.invalid_argument.owner_only_permission",
  "invitation_invalid.role_deleted": "error.reason.invitation_invalid.role_deleted",
  "invalid_argument.masked_value": "error.reason.invalid_argument.masked_value",
  "invalid_argument.unknown_preset": "error.reason.invalid_argument.unknown_preset",
  "invalid_argument.invalid_emoji": "error.reason.invalid_argument.invalid_emoji",
  "invalid_argument.invalid_format": "error.reason.invalid_argument.invalid_format",
  "invalid_argument.invalid_file_id": "error.reason.invalid_argument.invalid_file_id",
  "invalid_argument.upload_not_found": "error.reason.invalid_argument.upload_not_found",
  "invalid_argument.upload_not_image": "error.reason.invalid_argument.upload_not_image",
  "invalid_argument.upload_too_large": "error.reason.invalid_argument.upload_too_large",
  "invalid_argument.login_provider_not_enabled": "error.reason.invalid_argument.login_provider_not_enabled",
  "unsupported.email_not_configured": "error.reason.unsupported.email_not_configured",
  "unsupported.provider_not_configured": "error.reason.unsupported.provider_not_configured",
  "conflict.bot_disabled": "error.reason.conflict.bot_disabled",
  "conflict.bot_private_only": "error.reason.conflict.bot_private_only",
  "unsupported_configuration.bot_private_only": "error.reason.unsupported_configuration.bot_private_only",
  "conflict.wakeup_already_queued": "error.reason.conflict.wakeup_already_queued",
  "conflict.cooldown_active": "error.reason.conflict.cooldown_active",
  "conflict.agent_archived": "error.reason.conflict.agent_archived",
  "conflict.agent_disabled": "error.reason.conflict.agent_disabled",
  "conflict.followup_limit_reached": "error.reason.conflict.followup_limit_reached",
  "conflict.todo_not_open": "error.reason.conflict.todo_not_open",
  "conflict.followup_not_scheduled": "error.reason.conflict.followup_not_scheduled",
  "invalid_argument.memory_limit_exceeded": "error.reason.invalid_argument.memory_limit_exceeded",
  "invalid_argument.private_agent_creator_only": "error.reason.invalid_argument.private_agent_creator_only",
  "invalid_argument.empty_window": "error.reason.invalid_argument.empty_window",
  "invalid_argument.time_must_be_future": "error.reason.invalid_argument.time_must_be_future",
  "conflict.watcher_limit_reached": "error.reason.conflict.watcher_limit_reached",
  "conflict.webhook_limit_reached": "error.reason.conflict.webhook_limit_reached",
  "conflict.webhook_disabled": "error.reason.conflict.webhook_disabled",
  "conflict.webhook_replay_detected": "error.reason.conflict.webhook_replay_detected",
  "forbidden.external_provenance_restricted": "error.reason.forbidden.external_provenance_restricted",
  "invalid_argument.blocked_host": "error.reason.invalid_argument.blocked_host",
  "invalid_argument.blocked_ip": "error.reason.invalid_argument.blocked_ip",
  "invalid_argument.unsupported_scheme": "error.reason.invalid_argument.unsupported_scheme",
  "invalid_argument.userinfo_not_allowed": "error.reason.invalid_argument.userinfo_not_allowed",
  "conflict.takeover_limit_reached": "error.reason.conflict.takeover_limit_reached",
  "conflict.takeover_already_controlled": "error.reason.conflict.takeover_already_controlled",
  "conflict.takeover_controlled_by_other": "error.reason.conflict.takeover_controlled_by_other",
  "conflict.takeover_expired": "error.reason.conflict.takeover_expired",
  "conflict.takeover_not_active": "error.reason.conflict.takeover_not_active",
  "conflict.takeover_in_control": "error.reason.conflict.takeover_in_control",
  "conflict.stage_control_occupied": "error.reason.conflict.stage_control_occupied",
  "conflict.machine_stage_limit": "error.reason.conflict.machine_stage_limit",
  "precondition_failed.official_runtime_host": "error.reason.precondition_failed.official_runtime_host",
  "precondition_failed.machine_offline": "error.reason.precondition_failed.machine_offline",
  "precondition_failed.machine_revoked": "error.reason.precondition_failed.machine_revoked",
  "timeout.stage_screenshot_timeout": "error.reason.timeout.stage_screenshot_timeout",
  "forbidden.stage_session_forbidden": "error.reason.forbidden.stage_session_forbidden",
  "forbidden.desktop_machine_owner_only": "error.reason.forbidden.desktop_machine_owner_only",
  "conflict.message_already_read": "error.reason.conflict.message_already_read",
  "forbidden.not_message_author": "error.reason.forbidden.not_message_author",
  "invalid_argument.desktop_source_local_only": "error.reason.invalid_argument.desktop_source_local_only",
  "invalid_argument.vdesktop_pool_disabled": "error.reason.invalid_argument.vdesktop_pool_disabled",
  "invalid_argument.machine_not_found": "error.reason.invalid_argument.machine_not_found",
  "invalid_argument.machine_revoked": "error.reason.invalid_argument.machine_revoked",
  "invalid_argument.official_runtime_host": "error.reason.invalid_argument.official_runtime_host",
  "precondition_failed.vdesktop_pinned_machine_not_found": "error.reason.precondition_failed.vdesktop_pinned_machine_not_found",
  "precondition_failed.vdesktop_pinned_machine_revoked": "error.reason.precondition_failed.vdesktop_pinned_machine_revoked",
  "precondition_failed.vdesktop_pinned_pool_disabled": "error.reason.precondition_failed.vdesktop_pinned_pool_disabled",
  "unavailable.vdesktop_pinned_machine_offline": "error.reason.unavailable.vdesktop_pinned_machine_offline",
  "unavailable.vdesktop_pinned_docker_unavailable": "error.reason.unavailable.vdesktop_pinned_docker_unavailable",
  "conflict.vdesktop_pinned_machine_full": "error.reason.conflict.vdesktop_pinned_machine_full",
  "conflict.vdesktop_pinned_machine_mismatch": "error.reason.conflict.vdesktop_pinned_machine_mismatch",
  "conflict.vdesktop_pool_capacity_exhausted": "error.reason.conflict.vdesktop_pool_capacity_exhausted",
  "unavailable.vdesktop_host_offline": "error.reason.unavailable.vdesktop_host_offline",
  "conflict.integration_app_already_exists": "error.reason.conflict.integration_app_already_exists",
  "conflict.stale_failure_version": "triage.error.staleFailureVersion",
};

export function errorReasonKey(code: string, reason: unknown): MessageKey | null {
  if (typeof reason !== "string") return null;
  return ERROR_REASON_KEYS[`${code}.${reason}`] ?? null;
}

/**
 * Failure stages and continue actions accept only values registered in the contract; anything else falls back,
 * so raw enum text never reaches the user.
 */
const FAILURE_STAGE_KEYS: Record<string, MessageKey> = {
  lease: "run.failureStage.lease",
  spawn: "run.failureStage.spawn",
  tool: "run.failureStage.tool",
  auth: "run.failureStage.auth",
  context: "run.failureStage.context",
  quota: "run.failureStage.quota",
  report: "run.failureStage.report",
  reconcile: "run.failureStage.reconcile",
  unknown: "run.failureStage.unknown",
};

const FAILURE_REASON_KEYS: Record<string, MessageKey> = {
  workdir_too_long: "run.failureReason.workdir_too_long",
  tool_exited: "run.failureReason.tool_exited",
  tool_timeout: "run.failureReason.tool_timeout",
  tool_idle_timeout: "run.failureReason.tool_idle_timeout",
  reconcile_timeout: "run.failureReason.reconcile_timeout",
  machine_offline: "run.failureReason.machine_offline",
  tool_start_failed: "run.failureReason.tool_start_failed",
  tool_not_available: "run.failureReason.tool_not_available",
  model_quota_exceeded: "run.failureReason.model_quota_exceeded",
};

const CONTINUE_ACTION_KEYS: Record<string, MessageKey> = {
  retry_run: "run.continue.retry_run",
  lease_lost: "run.continue.lease_lost",
  run_process_exited: "run.continue.run_process_exited",
  agent_disabled: "run.continue.agent_disabled",
  workspace_deleted: "run.continue.workspace_deleted",
  tool_start_failed: "run.continue.tool_start_failed",
  workspace_dir_unusable: "run.continue.workspace_dir_unusable",
  start_rejected: "run.continue.start_rejected",
  daemon_stopped: "run.continue.daemon_stopped",
  "run.continue.login_tool": "run.continue.login_tool",



};

export function failureStageKey(stage: string | undefined): MessageKey {
  return (stage && FAILURE_STAGE_KEYS[stage]) || "run.failureStage.unknown";
}

export function continueActionKey(key: string | undefined): MessageKey {
  return (key && CONTINUE_ACTION_KEYS[key]) || "run.continue.unknown";
}
/** Failure reasons come from stable server ids; unregistered ones fall back to a generic note. */
export function failureReasonKey(reason: string | undefined): MessageKey {
  return (reason && FAILURE_REASON_KEYS[reason]) || "run.failureReason.unknown";
}
