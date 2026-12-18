/** Machine enrollment, install session, desktop local-runtime, and daemon update types. */

export interface ConnectToken {
  token: string;
  expires_at: string;
  session_id?: string;
  install_command: string;
  installer_url?: string;
  platforms?: string[];
  artifacts?: { version: string; manifest_url: string };
}

export type InstallSessionState = "pending" | "reused" | "enrolled" | "revoked" | "expired";

export type InstallStage =
  | "started"
  | "manifest_ok"
  | "downloaded"
  | "installed"
  | "service_started"
  | "reused_existing"
  | "failed";

export type InstallFailureStage = "download" | "verify" | "install" | "service" | "enroll";

export interface InstallSession {
  session_id: string;
  expires_at: string;
  state: InstallSessionState;
  machine_id: string | null;
  machine_state: "unknown" | "online" | "offline" | null;
  last_seen_at: string | null;
  stage: InstallStage | null;
  failure: { stage: InstallFailureStage | string; reason: string } | null;
  artifacts_version?: string | null;
}

export interface LocalRuntimeDevice {
  id: string;
  name: string;
  hostname?: string;
  os: string;
  arch: string;
  daemon_state: "online" | "offline" | "unknown" | string;
  revocation_reason?: string;
  last_seen_at?: string;
  revoked_at?: string;
}

export interface StandaloneMachine {
  id: string;
  name: string;
  hostname?: string;
  daemon_version?: string;
  daemon_state: "online" | "offline" | "unknown" | string;
  last_seen_at?: string;
}

export interface ServerLocalRuntimeStatus {
  state: "active" | "none" | "disconnected" | "admin_revoked" | "restored";
  machine_id?: string;
  revoked_at?: string;
  devices?: LocalRuntimeDevice[];
  standalone_machine?: StandaloneMachine;
}

export interface LocalRuntimeTargetOptions {
  machineId?: string;
  deviceId?: string;
  signal?: AbortSignal;
}

export interface LocalRuntimeToken {
  token: string;
  expires_at: string;
  session_id?: string;
}

export type MachineUpdateSkipReason =
  | "already_at_target"
  | "policy_off_requires_force"
  | "no_update_capability"
  | "update_in_flight"
  | "host_peer_selected"
  | "machine_revoked"
  | "target_not_newer"
  | "artifact_unavailable";

export interface MachineUpdateTarget {
  machine_id: string;
  name: string;
  accepted: boolean;
  skipped?: MachineUpdateSkipReason;
}

export interface MachineUpdateOperation {
  id: string;
  workspace_id: string;
  target_version: string;
  state: "running" | "succeeded" | "partial" | "failed" | "canceled";
  machine_total: number;
  forced: boolean;
  created_at: string;
  updated_at: string;
  machines?: {
    machine_id: string;
    name: string;
    daemon_version?: string;
    desired_daemon_version?: string;
    update_state: string;
    update_error_code?: string;
    update_attempts: number;
    update_requested_at?: string;
    update_completed_at?: string;
  }[];
}
