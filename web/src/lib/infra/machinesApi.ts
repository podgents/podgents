import {
  createWorkspaceResourceClient,
  deleteJson,
  encodeSegment,
  getJson,
  postJson,
  withQuery,
  workspacePath,
  type ClientConfig,
} from "../api";
import type {
  ConnectToken,
  InstallSession,
  LocalRuntimeTargetOptions,
  LocalRuntimeToken,
  MachineUpdateOperation,
  MachineUpdateTarget,
  ServerLocalRuntimeStatus,
} from "./machineTypes";

/** Machine enrollment, desktop local-runtime, rename/revoke, and daemon update API endpoints. */

const machines = createWorkspaceResourceClient("/machines");

interface MachineUpdateResponse {
  operation: MachineUpdateOperation;
  targets: MachineUpdateTarget[];
}

interface MachineUpdateTargetInfo {
  target_version: string;
  min_daemon_version?: string;
  artifact_available: boolean;
}

export function createConnectToken(config: ClientConfig, workspaceId: string) {
  return postJson<ConnectToken>(config, machines.base(workspaceId, "/connect-tokens"));
}

function localRuntimePath(workspaceId: string, target?: { machineId?: string; deviceId?: string }): string {
  return workspacePath(
    workspaceId,
    withQuery("/machines/local-runtime", {
      machine_id: target?.machineId,
      device_id: target?.deviceId,
    }),
  );
}

export function getLocalRuntimeStatus(
  config: ClientConfig,
  workspaceId: string,
  options?: LocalRuntimeTargetOptions | AbortSignal,
) {
  const opts = options instanceof AbortSignal ? { signal: options } : options;
  return getJson<ServerLocalRuntimeStatus>(config, localRuntimePath(workspaceId, opts), opts?.signal);
}

export function createLocalRuntimeToken(
  config: ClientConfig,
  workspaceId: string,
  target?: { machineId?: string; deviceId?: string },
) {
  const body: Record<string, string> = {};
  if (target?.machineId) body.machine_id = target.machineId;
  if (target?.deviceId) body.device_id = target.deviceId;
  return postJson<LocalRuntimeToken>(
    config,
    machines.base(workspaceId, "/local-runtime/connect-tokens"),
    Object.keys(body).length > 0 ? body : undefined,
  );
}

export function disconnectLocalRuntime(
  config: ClientConfig,
  workspaceId: string,
  target?: string | { machineId?: string; deviceId?: string },
) {
  const normalized = typeof target === "string" ? { machineId: target } : target;
  return deleteJson<ServerLocalRuntimeStatus>(config, localRuntimePath(workspaceId, normalized));
}

export function getInstallSession(config: ClientConfig, sessionId: string, signal?: AbortSignal) {
  return getJson<InstallSession>(config, `/api/v1/install/sessions/${encodeSegment(sessionId)}`, signal);
}

/** Changes the display name only; hostname, machine, and cluster node stay unchanged. */
export function renameMachine(config: ClientConfig, workspaceId: string, machineId: string, name: string) {
  return machines.patch<{ machine_id: string; name: string; version: number }>(config, workspaceId, machineId, { name });
}

export function revokeMachine(config: ClientConfig, workspaceId: string, machineId: string) {
  return machines.remove<{ machine_id: string; state: "revoked"; detail: string }>(config, workspaceId, machineId);
}

export function restoreMachine(config: ClientConfig, workspaceId: string, machineId: string) {
  return postJson<{ machine_id: string; state: "restored"; detail: string }>(
    config,
    machines.item(workspaceId, machineId, "/restore"),
  );
}

/** Writes the desired daemon version for one machine or a batch. */
export function requestMachineUpdate(
  config: ClientConfig,
  workspaceId: string,
  body: { machine_ids?: string[]; all?: boolean; target_version?: string; force?: boolean },
) {
  return postJson<MachineUpdateResponse>(config, machines.base(workspaceId, "/updates"), body);
}

export function getMachineUpdate(config: ClientConfig, workspaceId: string, operationId: string, signal?: AbortSignal) {
  return getJson<MachineUpdateOperation>(
    config,
    machines.base(workspaceId, `/updates/${encodeSegment(operationId)}`),
    signal,
  );
}

/** Reads the target daemon version configured for this workspace. */
export function getMachineUpdateTarget(config: ClientConfig, workspaceId: string, signal?: AbortSignal) {
  return getJson<MachineUpdateTargetInfo>(config, machines.base(workspaceId, "/update-target"), signal);
}
