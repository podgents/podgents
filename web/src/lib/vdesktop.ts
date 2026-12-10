import { request, type ClientConfig } from "@/lib/api";

export interface VirtualDesktopPoolSettings {
  enabled: boolean;
  max_instances: number;
  cpus_per_desktop: number;
  memory_mib_per_desktop: number;
  shm_size_mib?: number;
  pids_limit?: number;
  resolution?: string;
  image?: string;
  idle_sleep_minutes: number;
}

export interface VirtualDesktopPoolConfig extends VirtualDesktopPoolSettings {
  revision: number;
  active_instance_ids?: string[];
}

export interface VirtualDesktopPoolInstanceReport {
  id: string;
  state: string;
  resolution?: string;
  image?: string;
  image_digest?: string;
  viewers?: number;
  error_reason?: string;
  last_activity_at?: string;
}

export interface VirtualDesktopPoolStatus {
  revision: number;
  docker_available: boolean;
  error_reason?: string;
  error_detail?: string;
  running_count: number;
  instances?: VirtualDesktopPoolInstanceReport[];
}

export interface VirtualDesktopPoolSummary {
  enabled: boolean;
  revision: number;
  max_instances: number;
  active_instances: number;
  running_instances: number;
  docker_available: boolean;
  cpus_per_desktop: number;
  memory_mib_per_desktop: number;
  shm_size_mib?: number;
  pids_limit?: number;
  resolution?: string;
  image?: string;
  idle_sleep_minutes: number;
  error_reason?: string;
}

export type VirtualDesktopInstanceState = "starting" | "running" | "sleeping" | "stopping" | "error" | "removing";

export interface VirtualDesktopInstance {
  id: string;
  workspace_id: string;
  machine_id: string;
  machine_name?: string;
  machine_online?: boolean;
  agent_id?: string;
  agent_name?: string;
  backend: string;
  state: VirtualDesktopInstanceState;
  stage_session?: string;
  cpus: number;
  memory_mib: number;
  shm_size_mib: number;
  pids_limit: number;
  resolution: string;
  image: string;
  idle_sleep_minutes: number;
  error_reason?: string;
  error_detail?: string;
  leased_at?: string;
  last_activity_at: string;
  created_at: string;
  updated_at: string;
}

export interface MachineVirtualDesktopPool {
  machine_id: string;
  connected: boolean;
  config: VirtualDesktopPoolConfig;
  observed?: VirtualDesktopPoolStatus | null;
  instances: VirtualDesktopInstance[];
}

export interface WorkspaceVirtualDesktopPoolOverview {
  ready_machines: number;
  enabled_machines: number;
  total_capacity: number;
  active_instances: number;
  running_instances: number;
  instances: VirtualDesktopInstance[];
}

export interface BotVirtualDesktopSummary {
  available: boolean;
  mode: "none" | "local" | "remote";
  source: "auto" | "local" | "pool";
  pinned_machine_id?: string;
  pinned_machine_name?: string;
  pinned_machine_ready?: boolean;
  pool_ready: boolean;
  pool_machines: number;
  pool_capacity: number;
  pool_in_use: number;
  instance?: VirtualDesktopInstance | null;
}

/** Reports whether a Bot's virtual desktop targets the remote pool (including a pinned remote host). */
export function isBotRemoteVirtualDesktopMode(
  isOfficialRuntime: boolean,
  summary?: BotVirtualDesktopSummary | null,
): boolean {
  if (!summary) return false;
  const hasPinnedHost = summary.source !== "local" && Boolean(summary.pinned_machine_id);
  return Boolean(
    summary.mode === "remote" ||
      hasPinnedHost ||
      (isOfficialRuntime && summary.source !== "local" && (summary.pool_ready || summary.instance)),
  );
}

function wsPath(config: ClientConfig, suffix: string, workspaceId?: string): string {
  const ws = workspaceId ?? config.workspaceId ?? "";
  return `/api/v1/workspaces/${encodeURIComponent(ws)}${suffix}`;
}

export function getMachineVirtualDesktopPool(config: ClientConfig, machineId: string, signal?: AbortSignal) {
  return request<MachineVirtualDesktopPool>(
    config,
    wsPath(config, `/machines/${encodeURIComponent(machineId)}/virtual-desktop-pool`),
    { signal },
  );
}

export function saveMachineVirtualDesktopPool(
  config: ClientConfig,
  machineId: string,
  body: VirtualDesktopPoolSettings & { revision: number },
) {
  return request<MachineVirtualDesktopPool>(
    config,
    wsPath(config, `/machines/${encodeURIComponent(machineId)}/virtual-desktop-pool`),
    { method: "PUT", body },
  );
}

export function listVirtualDesktops(config: ClientConfig, machineId?: string, signal?: AbortSignal) {
  const suffix = machineId ? `/virtual-desktops?machine_id=${encodeURIComponent(machineId)}` : "/virtual-desktops";
  return request<WorkspaceVirtualDesktopPoolOverview>(config, wsPath(config, suffix), { signal });
}

export function stopVirtualDesktop(config: ClientConfig, desktopId: string) {
  return request<VirtualDesktopInstance>(
    config,
    wsPath(config, `/virtual-desktops/${encodeURIComponent(desktopId)}/stop`),
    { method: "POST", body: {} },
  );
}

export function resetVirtualDesktop(config: ClientConfig, desktopId: string) {
  return request<VirtualDesktopInstance>(
    config,
    wsPath(config, `/virtual-desktops/${encodeURIComponent(desktopId)}/reset`),
    { method: "POST", body: {} },
  );
}

export function upgradeVirtualDesktop(
  config: ClientConfig,
  desktopId: string,
  body: { image?: string; force_pull?: boolean } = {},
) {
  return request<VirtualDesktopInstance>(
    config,
    wsPath(config, `/virtual-desktops/${encodeURIComponent(desktopId)}/upgrade`),
    { method: "POST", body },
  );
}

export function releaseVirtualDesktop(config: ClientConfig, desktopId: string) {
  return request<{ released: boolean }>(
    config,
    wsPath(config, `/virtual-desktops/${encodeURIComponent(desktopId)}`),
    { method: "DELETE" },
  );
}

export function acquireBotVirtualDesktop(config: ClientConfig, agentId: string, workspaceId?: string) {
  return request<BotVirtualDesktopSummary>(
    config,
    wsPath(config, `/agents/${encodeURIComponent(agentId)}/bot/virtual-desktop/acquire`, workspaceId),
    { method: "POST", body: {} },
  );
}

export function stopBotVirtualDesktop(config: ClientConfig, agentId: string, workspaceId?: string) {
  return request<BotVirtualDesktopSummary>(
    config,
    wsPath(config, `/agents/${encodeURIComponent(agentId)}/bot/virtual-desktop/stop`, workspaceId),
    { method: "POST", body: {} },
  );
}

export function resetBotVirtualDesktop(config: ClientConfig, agentId: string, workspaceId?: string) {
  return request<BotVirtualDesktopSummary>(
    config,
    wsPath(config, `/agents/${encodeURIComponent(agentId)}/bot/virtual-desktop/reset`, workspaceId),
    { method: "POST", body: {} },
  );
}

export function releaseBotVirtualDesktop(config: ClientConfig, agentId: string, workspaceId?: string) {
  return request<BotVirtualDesktopSummary>(
    config,
    wsPath(config, `/agents/${encodeURIComponent(agentId)}/bot/virtual-desktop/release`, workspaceId),
    { method: "POST", body: {} },
  );
}
