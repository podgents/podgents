import type { InstallSession, InstallStage } from "./infra";
import type { MessageKey } from "./messages";

/**
 * Derives install session state for the UI.
 *
 * The rules only restate what the server said:
 * - connected only when `machine_id` is set and `machine_state=online`;
 * - `reused` is terminal and never falls back to `expired` when the token countdown ends;
 * - `failure` comes from the server enum only; its absence means neither success nor failure;
 * - when the session endpoint is unusable, show "cannot confirm" instead of guessing.
 */
export type InstallPhase =
  | "waiting"
  | "installing"
  | "reused"
  | "registered"
  | "connected"
  | "expired"
  | "revoked"
  | "failed"
  | "unavailable";

export function installPhase(session: InstallSession | null, hasSession: boolean): InstallPhase {
  if (!hasSession) return "unavailable";
  if (!session) return "waiting";
  const online = Boolean(session.machine_id) && session.machine_state === "online";
  if (online && session.state !== "revoked") return "connected";
  if (session.state === "revoked") return "revoked";
  if (session.state === "expired") return "expired";
  if (session.state === "reused") return "reused";
  if (session.failure) return "failed";
  if (session.state === "enrolled") return "registered";
  return session.stage && session.stage !== "started" ? "installing" : "waiting";
}

/** Stages still waiting for install or heartbeat; only these keep polling. */
export function keepsPolling(phase: InstallPhase): boolean {
  return phase === "waiting" || phase === "installing" || phase === "registered" || phase === "reused" || phase === "failed";
}

const STAGE_KEYS: Partial<Record<InstallStage, MessageKey>> = {
  manifest_ok: "infra.connect.stage.manifest_ok",
  downloaded: "infra.connect.stage.downloaded",
  installed: "infra.connect.stage.installed",
  service_started: "infra.connect.stage.service_started",
};

/** Script stage to text; unknown stages fall back to waiting for the install command. */
export function installStageKey(stage: InstallStage | null | undefined): MessageKey {
  return (stage && STAGE_KEYS[stage]) || "infra.connect.waiting";
}

const FAILURE_STAGE_KEYS: Record<string, MessageKey> = {
  download: "infra.connect.failStage.download",
  verify: "infra.connect.failStage.verify",
  install: "infra.connect.failStage.install",
  service: "infra.connect.failStage.service",
  enroll: "infra.connect.failStage.enroll",
};

export function installFailureStageKey(stage: string | undefined): MessageKey {
  return (stage && FAILURE_STAGE_KEYS[stage]) || "infra.connect.failStage.unknown";
}

/**
 * Failure reason code to text; unregistered codes fall back to a safe note.
 *
 */
const FAILURE_REASON_KEYS: Record<string, MessageKey> = {
  checksum_mismatch: "infra.connect.failReason.checksum_mismatch",
  download_failed: "infra.connect.failReason.download_failed",
  version_mismatch: "infra.connect.failReason.version_mismatch",
  target_unsupported: "infra.connect.failReason.target_unsupported",
  permission_denied: "infra.connect.failReason.permission_denied",
  service_start_failed: "infra.connect.failReason.service_start_failed",
  host_lock_conflict: "infra.connect.failReason.host_lock_conflict",
  enroll_failed: "infra.connect.failReason.enroll_failed",
  connect_token_invalid: "infra.connect.failReason.connect_token_invalid",
  connect_token_used: "infra.connect.failReason.connect_token_used",
  connect_token_expired: "infra.connect.failReason.connect_token_expired",
  unsupported_platform: "infra.connect.failReason.unsupported_platform",
  identity_unprovable: "infra.connect.failReason.identity_unprovable",
  user_manager_unavailable: "infra.connect.failReason.user_manager_unavailable",
  linger_unavailable: "infra.connect.failReason.linger_unavailable",
  service_privilege_required: "infra.connect.failReason.service_privilege_required",
  service_scope_unknown: "infra.connect.failReason.service_scope_unknown",
  data_owner_mixed: "infra.connect.failReason.data_owner_mixed",
  service_busy: "infra.connect.failReason.service_busy",
};

/** Failure reason code to text; unregistered codes fall back to a safe note. */
export function installFailureReasonKey(reason: string | undefined): MessageKey {
  return (reason && FAILURE_REASON_KEYS[reason]) || "infra.connect.failReason.unknown";
}

const PLATFORM_KEYS: Record<string, MessageKey> = {
  "darwin/arm64": "infra.connect.platform.darwin-arm64",
  "linux/amd64": "infra.connect.platform.linux-amd64",
  "linux/arm64": "infra.connect.platform.linux-arm64",
};

/** Platform label comes from the server `platforms`; unknown pairs are shown as-is. */
export function platformLabelKey(platform: string): MessageKey | null {
  return PLATFORM_KEYS[platform] ?? null;
}
