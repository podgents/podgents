import {
  buildVarRows,
  healthDraftFromConfig,
  healthDraftToConfig,
  joinWords,
  splitWords,
  type HealthDraft,
  type VarRow,
} from "@/components/apps/configHelpers";
import type { TopologyDraft } from "@/components/apps/TopologyConfigSection";
import type {
  App,
  AppEnvConfig,
  AppEnvConfigWrite,
  EnvVarWrite,
  SecretWrite,
} from "@/lib/delivery";
import type { Environment } from "@/lib/infra";

export interface RuntimeDraft {
  replicas: string;
  cpuRequest: string;
  cpuLimit: string;
  memRequestMb: string;
  memLimitMb: string;
  health: HealthDraft;
  command: string;
  args: string;
  preDeployCommand: string;
  clusterIds: string[];
}

/** Builds editable variable rows from persisted environment config. */
export function buildRowsFromConfig(config: AppEnvConfig | null): VarRow[] {
  if (!config) return [];
  return buildVarRows(config.env, config.secrets);
}

/** Builds editable runtime parameters draft from persisted config and environment. */
export function buildRuntimeFromConfig(config: AppEnvConfig | null, env: Environment | null): RuntimeDraft {
  const bytesToMb = (bytes?: number) => (bytes ? String(Math.round(bytes / (1024 * 1024))) : "");
  return {
    replicas: String(config?.replicas ?? 1),
    cpuRequest: config?.resources?.cpu_request_millicores ? String(config.resources.cpu_request_millicores) : "",
    cpuLimit: config?.resources?.cpu_limit_millicores ? String(config.resources.cpu_limit_millicores) : "",
    memRequestMb: bytesToMb(config?.resources?.memory_request_bytes),
    memLimitMb: bytesToMb(config?.resources?.memory_limit_bytes),
    health: healthDraftFromConfig(config?.health_check),
    command: joinWords(config?.command),
    args: joinWords(config?.args),
    preDeployCommand: joinWords(config?.pre_deploy_command),
    clusterIds: config?.cluster_ids?.length ? [...config.cluster_ids] : [...(env?.cluster_ids ?? [])],
  };
}

/** Builds editable topology draft from persisted config and app defaults. */
export function buildTopologyFromConfig(config: AppEnvConfig | null, app: App): TopologyDraft {
  return {
    workloadKind: config?.workload_kind ?? app.workload_kind ?? "deployment",
    ports: [...(config?.ports ?? [])],
    cluster: {
      pod_anti_affinity: config?.cluster?.pod_anti_affinity ?? "none",
      headless_service: Boolean(config?.cluster?.headless_service),
      pod_management_policy: config?.cluster?.pod_management_policy ?? "OrderedReady",
      min_available: config?.cluster?.min_available ?? "",
      autoscaling: config?.cluster?.autoscaling,
    },
    volumes: [...(config?.volumes ?? [])],
    components: [...(config?.components ?? [])],
    serviceLinks: [...(config?.service_links ?? [])],
  };
}

/** Compiles variable rows, runtime draft, and topology draft into an API write payload. */
export function buildAppEnvConfigWrite(
  config: AppEnvConfig | null,
  rows: VarRow[],
  runtime: RuntimeDraft,
  topology: TopologyDraft,
): AppEnvConfigWrite {
  const prevEnvKeys = new Set(Object.keys(config?.env ?? {}));
  const prevSecretKeys = new Set((config?.secrets ?? []).map((s) => s.key));

  const envOps: EnvVarWrite[] = [];
  const secretOps: SecretWrite[] = [];
  const nextEnvKeys = new Set<string>();
  const nextSecretKeys = new Set<string>();

  for (const row of rows) {
    const key = row.key.trim();
    if (!key) continue;
    if (row.sensitive) {
      nextSecretKeys.add(key);
      if (row.existingSecret && !row.rotating) {
        secretOps.push({ key, operation: "keep" });
      } else {
        secretOps.push({ key, operation: "set", value: row.value });
      }
    } else {
      nextEnvKeys.add(key);
      envOps.push({ key, value_operation: "set", value: row.value });
    }
  }

  for (const key of prevEnvKeys) {
    if (!nextEnvKeys.has(key)) envOps.push({ key, value_operation: "clear" });
  }
  for (const key of prevSecretKeys) {
    if (!nextSecretKeys.has(key)) secretOps.push({ key, operation: "clear" });
  }

  const toOptionalInt = (raw: string) => {
    const n = Number(raw.trim());
    return raw.trim() !== "" && Number.isFinite(n) && n >= 0 ? Math.round(n) : undefined;
  };
  const mbToBytes = (raw: string) => {
    const n = toOptionalInt(raw);
    return n !== undefined ? n * 1024 * 1024 : undefined;
  };

  const payload: AppEnvConfigWrite = {
    origin: { config_version: config?.config_version ?? 0 },
    replicas: runtime.replicas.trim() === "0" ? 0 : Math.max(0, Number(runtime.replicas) || 1),
    resources: {
      cpu_request_millicores: toOptionalInt(runtime.cpuRequest),
      cpu_limit_millicores: toOptionalInt(runtime.cpuLimit),
      memory_request_bytes: mbToBytes(runtime.memRequestMb),
      memory_limit_bytes: mbToBytes(runtime.memLimitMb),
    },
    health_check: healthDraftToConfig(runtime.health, config?.health_check),
    command: splitWords(runtime.command),
    args: splitWords(runtime.args),
    pre_deploy_command: splitWords(runtime.preDeployCommand),
    workload_kind: topology.workloadKind,
    ports: topology.ports,
    cluster: topology.cluster,
    volumes: topology.volumes,
    components: topology.components,
    service_links: topology.serviceLinks,
    env: envOps,
    secrets: secretOps,
    deploy_now: false,
  };

  if (runtime.clusterIds.length > 0) {
    payload.cluster_ids = runtime.clusterIds;
    payload.scope_mode = "selected";
  }
  return payload;
}
