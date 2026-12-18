import {
  createWorkspaceResourceClient,
  encodeSegment,
  getJson,
  postJson,
  putJson,
  workspacePath,
  type ClientConfig,
} from "../api";
import type { RuntimeMCPServer, RuntimeSkill } from "./agentTypes";
import type { ImportOnConflict, Skill } from "./orgTypes";

/** Skill catalog CRUD, import, upstream update sync, and machine runtime discovery APIs. */

const skills = createWorkspaceResourceClient("/skills");

interface SkillImportRequest {
  source: "repo" | "runtime";
  url?: string;
  allow_custom?: boolean;
  machine_id?: string;
  path?: string;
  paths?: string[];
  on_conflict?: ImportOnConflict;
}

interface SkillImportResult {
  status: "created" | "updated" | "skipped" | "conflict";
  reason?: string;
  skill?: Skill;
  existing_skill_id?: string;
  existing_skill_name?: string;
  existing_skill_version?: number;
}

interface SkillImportBatchItemResult extends Omit<SkillImportResult, "status"> {
  status: SkillImportResult["status"] | "failed";
}

interface SkillImportBatchResult {
  items: { path: string; tool?: string; name?: string; result: SkillImportBatchItemResult }[];
}

export function listSkills(config: ClientConfig, workspaceId: string, signal?: AbortSignal) {
  return skills.list<Skill[]>(config, workspaceId, undefined, signal);
}

export function createSkill(
  config: ClientConfig,
  workspaceId: string,
  body: { name: string; description?: string; content: string },
) {
  return skills.create<Skill>(config, workspaceId, body);
}

export function updateSkill(
  config: ClientConfig,
  workspaceId: string,
  skillId: string,
  body: { name?: string; description?: string; content?: string; auto_update?: boolean },
  ifMatch: number,
) {
  return skills.patch<Skill>(config, workspaceId, skillId, body, { ifMatch });
}

export function importSkill(config: ClientConfig, workspaceId: string, body: SkillImportRequest) {
  return postJson<SkillImportResult>(config, skills.base(workspaceId, "/import"), body);
}

export function importRuntimeSkills(config: ClientConfig, workspaceId: string, body: SkillImportRequest) {
  return postJson<SkillImportBatchResult>(config, skills.base(workspaceId, "/import"), body);
}

export function checkSkillUpdates(config: ClientConfig, workspaceId: string) {
  return postJson<Skill[]>(config, skills.base(workspaceId, "/check-updates"), {});
}

export function checkSkillUpdate(config: ClientConfig, workspaceId: string, skillId: string) {
  return postJson<Skill>(config, skills.item(workspaceId, skillId, "/check-update"), {});
}

export function applySkillUpdate(config: ClientConfig, workspaceId: string, skillId: string, ifMatch: number) {
  return postJson<Skill>(config, skills.item(workspaceId, skillId, "/update"), {}, { ifMatch });
}

export function linkSkillSource(
  config: ClientConfig,
  workspaceId: string,
  skillId: string,
  body: { url: string; allow_custom?: boolean },
  ifMatch: number,
) {
  return putJson<Skill>(config, skills.item(workspaceId, skillId, "/source"), body, { ifMatch });
}

export function deleteSkill(config: ClientConfig, workspaceId: string, skillId: string, ifMatch: number) {
  return skills.remove(config, workspaceId, skillId, { ifMatch });
}

export function listRuntimeMCPServers(
  config: ClientConfig,
  workspaceId: string,
  machineId: string,
  signal?: AbortSignal,
) {
  return getJson<RuntimeMCPServer[]>(
    config,
    workspacePath(workspaceId, `/machines/${encodeSegment(machineId)}/runtime-mcp-servers`),
    signal,
  );
}

export function listRuntimeSkills(
  config: ClientConfig,
  workspaceId: string,
  machineId: string,
  signal?: AbortSignal,
) {
  return getJson<RuntimeSkill[]>(
    config,
    workspacePath(workspaceId, `/machines/${encodeSegment(machineId)}/runtime-skills`),
    signal,
  );
}
