import { deleteJson, encodeSegment, getJson, postJson, putJson, withQuery, workspacePath, type ClientConfig } from "@/lib/api";

export interface VirtualDesktopPoolSettings { enabled: boolean; max_instances: number; cpus_per_desktop: number; memory_mib_per_desktop: number; shm_size_mib?: number; pids_limit?: number; resolution?: string; image?: string; idle_sleep_minutes: number }
export interface VirtualDesktopPoolConfig extends VirtualDesktopPoolSettings { revision: number; active_instance_ids?: string[] }
export interface VirtualDesktopPoolInstanceReport { id: string; state: string; resolution?: string; image?: string; image_digest?: string; viewers?: number; error_reason?: string; last_activity_at?: string }
export interface VirtualDesktopPoolStatus { revision: number; docker_available: boolean; error_reason?: string; error_detail?: string; running_count: number; instances?: VirtualDesktopPoolInstanceReport[] }
export interface VirtualDesktopPoolSummary { enabled: boolean; revision: number; max_instances: number; active_instances: number; running_instances: number; docker_available: boolean; cpus_per_desktop: number; memory_mib_per_desktop: number; shm_size_mib?: number; pids_limit?: number; resolution?: string; image?: string; idle_sleep_minutes: number; error_reason?: string }
export type VirtualDesktopInstanceState = "starting" | "running" | "sleeping" | "stopping" | "error" | "removing";
export interface VirtualDesktopInstance { id: string; workspace_id: string; machine_id: string; machine_name?: string; machine_online?: boolean; agent_id?: string; agent_name?: string; backend: string; state: VirtualDesktopInstanceState; stage_session?: string; cpus: number; memory_mib: number; shm_size_mib: number; pids_limit: number; resolution: string; image: string; idle_sleep_minutes: number; error_reason?: string; error_detail?: string; leased_at?: string; last_activity_at: string; created_at: string; updated_at: string }
export interface MachineVirtualDesktopPool { machine_id: string; connected: boolean; config: VirtualDesktopPoolConfig; observed?: VirtualDesktopPoolStatus | null; instances: VirtualDesktopInstance[] }
export interface WorkspaceVirtualDesktopPoolOverview { ready_machines: number; enabled_machines: number; total_capacity: number; active_instances: number; running_instances: number; instances: VirtualDesktopInstance[] }
export interface BotVirtualDesktopSummary { available: boolean; mode: "none" | "local" | "remote"; source: "auto" | "local" | "pool"; pinned_machine_id?: string; pinned_machine_name?: string; pinned_machine_ready?: boolean; pool_ready: boolean; pool_machines: number; pool_capacity: number; pool_in_use: number; instance?: VirtualDesktopInstance | null }

export const isBotRemoteVirtualDesktopMode = (isOfficial: boolean, s?: BotVirtualDesktopSummary | null): boolean =>
  Boolean(s && (s.mode === "remote" || (s.source !== "local" && s.pinned_machine_id) || (isOfficial && s.source !== "local" && (s.pool_ready || s.instance))));

const ws = (c: ClientConfig, s: string, wsId?: string) => workspacePath(wsId ?? c.workspaceId ?? "", s);
const botAction = (a: string) => (c: ClientConfig, aid: string, wsId?: string) => postJson<BotVirtualDesktopSummary>(c, ws(c, `/agents/${encodeSegment(aid)}/bot/virtual-desktop/${a}`, wsId), {});
const vdAction = (a: string) => (c: ClientConfig, id: string, body: unknown = {}) => postJson<VirtualDesktopInstance>(c, ws(c, `/virtual-desktops/${encodeSegment(id)}/${a}`), body);

export const getMachineVirtualDesktopPool = (c: ClientConfig, mid: string, s?: AbortSignal) => getJson<MachineVirtualDesktopPool>(c, ws(c, `/machines/${encodeSegment(mid)}/virtual-desktop-pool`), s);
export const saveMachineVirtualDesktopPool = (c: ClientConfig, mid: string, body: VirtualDesktopPoolSettings & { revision: number }) => putJson<MachineVirtualDesktopPool>(c, ws(c, `/machines/${encodeSegment(mid)}/virtual-desktop-pool`), body);
export const listVirtualDesktops = (c: ClientConfig, mid?: string, s?: AbortSignal) => getJson<WorkspaceVirtualDesktopPoolOverview>(c, ws(c, withQuery("/virtual-desktops", { machine_id: mid })), s);
export const stopVirtualDesktop = (c: ClientConfig, id: string) => vdAction("stop")(c, id);
export const resetVirtualDesktop = (c: ClientConfig, id: string) => vdAction("reset")(c, id);
export const upgradeVirtualDesktop = (c: ClientConfig, id: string, body: { image?: string; force_pull?: boolean } = {}) => vdAction("upgrade")(c, id, body);
export const releaseVirtualDesktop = (c: ClientConfig, id: string) => deleteJson<{ released: boolean }>(c, ws(c, `/virtual-desktops/${encodeSegment(id)}`));
export const acquireBotVirtualDesktop = botAction("acquire");
export const stopBotVirtualDesktop = botAction("stop");
export const resetBotVirtualDesktop = botAction("reset");
export const releaseBotVirtualDesktop = botAction("release");
