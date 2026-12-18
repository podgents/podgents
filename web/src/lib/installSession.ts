import type { InstallSession, InstallStage } from "./infra";
import type { MessageKey } from "./messages";

export type InstallPhase = "waiting" | "installing" | "reused" | "registered" | "connected" | "expired" | "revoked" | "failed" | "unavailable";
const POLL = new Set<InstallPhase>(["waiting", "installing", "registered", "reused", "failed"]);
const STAGES = new Set(["manifest_ok", "downloaded", "installed", "service_started"]);
const FAIL_STAGES = new Set(["download", "verify", "install", "service", "enroll"]);
const FAIL_REASONS = new Set([
  "checksum_mismatch", "download_failed", "version_mismatch", "target_unsupported", "permission_denied", "service_start_failed",
  "host_lock_conflict", "enroll_failed", "connect_token_invalid", "connect_token_used", "connect_token_expired", "unsupported_platform",
  "identity_unprovable", "user_manager_unavailable", "linger_unavailable", "service_privilege_required", "service_scope_unknown", "data_owner_mixed", "service_busy",
]);
const PLATFORMS: Record<string, MessageKey> = { "darwin/arm64": "infra.connect.platform.darwin-arm64", "linux/amd64": "infra.connect.platform.linux-amd64", "linux/arm64": "infra.connect.platform.linux-arm64" };

export function installPhase(s: InstallSession | null, hasSession: boolean): InstallPhase {
  if (!hasSession) return "unavailable";
  if (!s) return "waiting";
  if (s.machine_id && s.machine_state === "online" && s.state !== "revoked") return "connected";
  if (s.state === "revoked" || s.state === "expired" || s.state === "reused") return s.state;
  if (s.failure) return "failed";
  return s.state === "enrolled" ? "registered" : s.stage && s.stage !== "started" ? "installing" : "waiting";
}
export const keepsPolling = (phase: InstallPhase) => POLL.has(phase);
export const installStageKey = (s: InstallStage | null | undefined): MessageKey => (s && STAGES.has(s) ? `infra.connect.stage.${s}` : "infra.connect.waiting") as MessageKey;
export const installFailureStageKey = (s?: string): MessageKey => (s && FAIL_STAGES.has(s) ? `infra.connect.failStage.${s}` : "infra.connect.failStage.unknown") as MessageKey;
export const installFailureReasonKey = (r?: string): MessageKey => (r && FAIL_REASONS.has(r) ? `infra.connect.failReason.${r}` : "infra.connect.failReason.unknown") as MessageKey;
export const platformLabelKey = (p: string): MessageKey | null => PLATFORMS[p] ?? null;
