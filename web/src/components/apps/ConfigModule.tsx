import { useEffect, useMemo, useRef, useState } from "react";
import {
  ChevronDown,
  Copy,
  History,
  KeyRound,
  MoreHorizontal,
  Plus,
  RefreshCw,
  RotateCcw,
  Save,
} from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import {
  buildVarRows,
  findDuplicateVarKeys,
  healthDraftFromConfig,
  healthDraftToConfig,
  HealthCheckFields,
  joinWords,
  splitWords,
  VarRowsTable,
  type HealthDraft,
  type VarRow,
} from "@/components/apps/configHelpers";
import { TopologyConfigSection, type TopologyDraft } from "@/components/apps/TopologyConfigSection";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible";
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { FormField } from "@/components/ui/form-field";
import { Input } from "@/components/ui/input";
import {
  Timeline,
  TimelineContent,
  TimelineDate,
  TimelineHeader,
  TimelineIndicator,
  TimelineItem,
  TimelineSeparator,
  TimelineTitle,
} from "@/components/ui/timeline";
import { Pill, StatusDot, Tag } from "@/components/ui/pill";
import { Segmented } from "@/components/ui/segmented";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Sheet, SheetContent, SheetHeader, SheetTitle } from "@/components/ui/sheet";
import { StatePanel } from "@/components/ui/state-panel";
import { useToast } from "@/components/ui/toast";
import {
  useAppConfig,
  useConfigDiff,
  useConfigKeys,
  useConfigVersions,
  useSecretHistory,
  useVariableHistory,
} from "@/hooks/useDelivery";
import {
  saveAndRestartAppEnvConfig,
  saveAppEnvConfig,
  syncAppEnvConfig,
  type App,
  type AppEnvConfig,
  type AppEnvConfigWrite,
  type ConfigDiff,
  type ConfigVersionSummary,
  type EnvVarWrite,
  type SecretWrite,
} from "@/lib/delivery";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import type { Environment } from "@/lib/infra";
import { useSession } from "@/lib/session";
import { useFormat } from "@/lib/useFormat";
import { cn } from "@/lib/cn";

interface RuntimeDraft {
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

function buildRowsFromConfig(config: AppEnvConfig | null): VarRow[] {
  if (!config) return [];
  return buildVarRows(config.env, config.secrets);
}

function buildRuntimeFromConfig(config: AppEnvConfig | null, env: Environment | null): RuntimeDraft {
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

function buildTopologyFromConfig(config: AppEnvConfig | null, app: App): TopologyDraft {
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

/** Environment configuration module: unified variables table + collapsible runtime parameters. */
export function ConfigModule({
  app,
  environments,
  environment,
  canEdit,
  actorNames,
  hasRunningRelease,
  onSaved,
}: {
  app: App;
  environments: Environment[];
  environment: Environment | null;
  canEdit: boolean;
  actorNames: Map<string, string>;
  hasRunningRelease: boolean;
  onSaved: () => void;
}) {
  const { t } = useI18n();
  const session = useSession();
  const { toast } = useToast();
  const environmentId = environment?.id ?? null;

  const configState = useAppConfig(session.config, app.id, environmentId);
  const versionsState = useConfigVersions(session.config, app.id, environmentId);
  const config = configState.data ?? null;

  const initialRows = useMemo(() => buildRowsFromConfig(config), [config]);
  const initialRuntime = useMemo(() => buildRuntimeFromConfig(config, environment), [config, environment]);
  const initialTopology = useMemo(() => buildTopologyFromConfig(config, app), [config, app]);

  const [rows, setRows] = useState<VarRow[]>(initialRows);
  const [runtime, setRuntime] = useState<RuntimeDraft>(initialRuntime);
  const [topology, setTopology] = useState<TopologyDraft>(initialTopology);
  const [runtimeOpen, setRuntimeOpen] = useState(false);
  const [historyOpen, setHistoryOpen] = useState(false);
  const [syncOpen, setSyncOpen] = useState(false);
  const [savingMode, setSavingMode] = useState<"save" | "restart" | null>(null);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const [scopeShrinkOpen, setScopeShrinkOpen] = useState(false);
  const preserveFailureRef = useRef(false);

  useEffect(() => {
    setRows(initialRows);
    setRuntime(initialRuntime);
    setTopology(initialTopology);
    if (preserveFailureRef.current) {
      preserveFailureRef.current = false;
    } else {
      setFailure(null);
    }
  }, [initialRows, initialRuntime, initialTopology]);

  const dirty =
    JSON.stringify(rows) !== JSON.stringify(initialRows) ||
    JSON.stringify(runtime) !== JSON.stringify(initialRuntime) ||
    JSON.stringify(topology) !== JSON.stringify(initialTopology);

  const duplicateKeys = useMemo(() => findDuplicateVarKeys(rows), [rows]);
  const hasClusters = (environment?.clusters ?? []).length > 0;
  const scopeEmpty = hasClusters && runtime.clusterIds.length === 0;
  const exitingClusters = useMemo(() => {
    const selected = new Set(runtime.clusterIds);
    const effective = config?.effective ?? [];
    const byId = new Map((environment?.clusters ?? []).map((c) => [c.cluster_id, c.cluster_name || c.namespace || c.cluster_id]));
    return effective
      .filter((item) => !selected.has(item.cluster_id))
      .map((item) => byId.get(item.cluster_id) ?? item.cluster_id);
  }, [config?.effective, runtime.clusterIds, environment?.clusters]);
  const formInvalid = duplicateKeys.length > 0 || scopeEmpty;

  const addRow = () => {
    setRows((cur) => [
      ...cur,
      {
        id: `new:${Date.now()}:${Math.random()}`,
        key: "",
        value: "",
        sensitive: false,
        existingSecret: false,
        rotating: false,
      },
    ]);
  };

  const buildWritePayload = (): AppEnvConfigWrite => {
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
  };

  const handleSave = async (restart: boolean, acknowledgeScopeChange = false) => {
    if (!environmentId || !canEdit || savingMode || formInvalid) return;
    if (restart && exitingClusters.length > 0 && !acknowledgeScopeChange) {
      setScopeShrinkOpen(true);
      return;
    }
    setSavingMode(restart ? "restart" : "save");
    setFailure(null);
    try {
      const body = buildWritePayload();
      if (restart) {
        await saveAndRestartAppEnvConfig(session.config, session.config.workspaceId ?? "", app.id, environmentId, {
          ...body,
          ...(acknowledgeScopeChange ? { acknowledge_scope_change: true } : {}),
        });
        toast({ message: t("apps.config.savedRestarting") });
      } else {
        await saveAppEnvConfig(session.config, session.config.workspaceId ?? "", app.id, environmentId, body);
        toast({ message: t("apps.config.savedNextDeploy") });
      }
      setScopeShrinkOpen(false);
      configState.reload();
      versionsState.reload();
      onSaved();
    } catch (error) {
      const apiErr = error instanceof ApiFailure ? error : null;
      if (restart) {
        // Save-and-restart may have persisted a new config version before release creation failed;
        // reload the latest config version so a subsequent retry does not hit a 412 conflict.
        preserveFailureRef.current = true;
        configState.reload();
        versionsState.reload();
      }
      setFailure(apiErr);
      setScopeShrinkOpen(false);
    } finally {
      setSavingMode(null);
    }
  };

  const otherEnvironments = useMemo(
    () => environments.filter((item) => item.id !== environment?.id),
    [environments, environment?.id],
  );
  const canDeploy = session.can("app.release.deploy");

  if (!environment) {
    return (
      <Card>
        <StatePanel kind="empty" prop="wrench" size="sm" title={t("apps.env.empty.title")} />
      </Card>
    );
  }

  if (configState.loading && !configState.data && !configState.failure) {
    return (
      <Card>
        <StatePanel kind="loading" title={t("common.loading")} />
      </Card>
    );
  }

  if (configState.failure) {
    return <ErrorNotice failure={configState.failure} onRetry={configState.reload} />;
  }

  return (
    <div className="flex flex-col gap-4 animate-rise">
      <Card>
        <CardHeader className="flex-row flex-wrap items-center justify-between gap-2">
          <div className="flex min-w-0 flex-wrap items-center gap-2">
            <CardTitle>{t("apps.config.vars")}</CardTitle>
            {config?.pending ? (
              <Pill tone="warn" size="sm">
                <StatusDot tone="warn" />
                {t("apps.config.pendingDeploy")}
              </Pill>
            ) : null}
          </div>
          <div className="flex items-center gap-2">
            {canEdit ? (
              <Button size="sm" variant="outline" onClick={addRow}>
                <Plus className="ic h-3.5 w-3.5" aria-hidden="true" />
                {t("apps.config.addVar")}
              </Button>
            ) : null}
            <DropdownMenu>
              <DropdownMenuTrigger asChild>
                <Button size="icon-sm" variant="ghost" aria-label={t("common.more")}>
                  <MoreHorizontal className="h-4 w-4" aria-hidden="true" />
                </Button>
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end">
                <DropdownMenuGroup>
                  <DropdownMenuItem onSelect={() => setHistoryOpen(true)}>
                    <History className="mr-2 h-3.5 w-3.5" aria-hidden="true" />
                    {t("apps.config.history")}
                  </DropdownMenuItem>
                  {canEdit && otherEnvironments.length > 0 ? (
                    <DropdownMenuItem onSelect={() => setSyncOpen(true)}>
                      <Copy className="mr-2 h-3.5 w-3.5" aria-hidden="true" />
                      {t("apps.config.copyFromEnv")}
                    </DropdownMenuItem>
                  ) : null}
                </DropdownMenuGroup>
              </DropdownMenuContent>
            </DropdownMenu>
          </div>
        </CardHeader>

        <CardContent className="p-0">
          {rows.length === 0 ? (
            <div className="flex flex-col items-center justify-center gap-3 py-10 text-center">
              <span className="text-small text-ink-3">{t("apps.config.noVars")}</span>
              {canEdit ? (
                <Button size="sm" variant="outline" onClick={addRow}>
                  <Plus className="ic h-3.5 w-3.5" aria-hidden="true" />
                  {t("apps.config.addVar")}
                </Button>
              ) : null}
            </div>
          ) : (
            <VarRowsTable rows={rows} canEdit={canEdit} onChange={setRows} />
          )}
          {duplicateKeys.length > 0 ? (
            <div className="border-t border-err-line bg-err-bg/40 px-4 py-2 text-micro text-err desk:px-5">
              {t("apps.config.duplicateKeys", { keys: duplicateKeys.join(", ") })}
            </div>
          ) : null}
        </CardContent>
      </Card>

      <TopologyConfigSection
        appId={app.id}
        environmentId={environmentId}
        canEdit={canEdit}
        draft={topology}
        onChange={setTopology}
      />

      <Collapsible open={runtimeOpen} onOpenChange={setRuntimeOpen}>
        <Card>
          <CollapsibleTrigger asChild>
            <button
              type="button"
              className="flex w-full items-center justify-between gap-2 px-4 py-3.5 text-left transition-colors hover:bg-surface-2/40 desk:px-[18px]"
            >
              <div className="flex min-w-0 flex-wrap items-center gap-2">
                <span className="text-body-lg font-semibold text-ink">{t("apps.config.runtimeParams")}</span>
                <Tag>{`${runtime.replicas || 1}x`}</Tag>
                {runtime.health.type ? (
                  <Tag className="max-w-full truncate font-mono">
                    {runtime.health.type === "http"
                      ? runtime.health.path || "/healthz"
                      : runtime.health.type === "tcp"
                        ? `tcp:${runtime.health.port || app.service_port}`
                        : "exec"}
                  </Tag>
                ) : null}
              </div>
              <ChevronDown
                className={cn("h-4 w-4 text-ink-3 transition-transform duration-200", runtimeOpen && "rotate-180")}
                aria-hidden="true"
              />
            </button>
          </CollapsibleTrigger>
          <CollapsibleContent className="border-t border-line">
            <CardContent className="grid gap-4 pt-4 sm:grid-cols-2 lg:grid-cols-3">
              <FormField label={t("apps.config.replicas")} htmlFor="cfg-replicas">
                <Input
                  id="cfg-replicas"
                  type="number"
                  min={0}
                  max={10000}
                  disabled={!canEdit}
                  value={runtime.replicas}
                  onChange={(e) => setRuntime((r) => ({ ...r, replicas: e.target.value }))}
                />
              </FormField>

              <FormField label="CPU Request (m)" htmlFor="cfg-cpu-req">
                <Input
                  id="cfg-cpu-req"
                  type="number"
                  min={0}
                  disabled={!canEdit}
                  placeholder="100"
                  value={runtime.cpuRequest}
                  onChange={(e) => setRuntime((r) => ({ ...r, cpuRequest: e.target.value }))}
                />
              </FormField>

              <FormField label="CPU Limit (m)" htmlFor="cfg-cpu-lim">
                <Input
                  id="cfg-cpu-lim"
                  type="number"
                  min={0}
                  disabled={!canEdit}
                  placeholder="500"
                  value={runtime.cpuLimit}
                  onChange={(e) => setRuntime((r) => ({ ...r, cpuLimit: e.target.value }))}
                />
              </FormField>

              <FormField label="Memory Request (MiB)" htmlFor="cfg-mem-req">
                <Input
                  id="cfg-mem-req"
                  type="number"
                  min={0}
                  disabled={!canEdit}
                  placeholder="128"
                  value={runtime.memRequestMb}
                  onChange={(e) => setRuntime((r) => ({ ...r, memRequestMb: e.target.value }))}
                />
              </FormField>

              <FormField label="Memory Limit (MiB)" htmlFor="cfg-mem-lim">
                <Input
                  id="cfg-mem-lim"
                  type="number"
                  min={0}
                  disabled={!canEdit}
                  placeholder="512"
                  value={runtime.memLimitMb}
                  onChange={(e) => setRuntime((r) => ({ ...r, memLimitMb: e.target.value }))}
                />
              </FormField>

              <div className="sm:col-span-2 lg:col-span-3">
                <HealthCheckFields
                  idPrefix="cfg-health"
                  value={runtime.health}
                  defaultPort={app.service_port}
                  canEdit={canEdit}
                  onChange={(health) => setRuntime((r) => ({ ...r, health }))}
                />
              </div>

              <FormField label={t("apps.config.command")} htmlFor="cfg-cmd">
                <Input
                  id="cfg-cmd"
                  disabled={!canEdit}
                  spellCheck={false}
                  className="font-mono text-mini"
                  value={runtime.command}
                  onChange={(e) => setRuntime((r) => ({ ...r, command: e.target.value }))}
                />
              </FormField>

              <FormField label={t("apps.config.args")} htmlFor="cfg-args">
                <Input
                  id="cfg-args"
                  disabled={!canEdit}
                  spellCheck={false}
                  className="font-mono text-mini"
                  value={runtime.args}
                  onChange={(e) => setRuntime((r) => ({ ...r, args: e.target.value }))}
                />
              </FormField>

              <FormField
                label={t("apps.config.preDeployCommand")}
                hint={t("apps.config.preDeployHint")}
                htmlFor="cfg-pre-deploy"
              >
                <Input
                  id="cfg-pre-deploy"
                  disabled={!canEdit}
                  placeholder="/app/server migrate up"
                  spellCheck={false}
                  className="font-mono text-mini"
                  value={runtime.preDeployCommand}
                  onChange={(e) => setRuntime((r) => ({ ...r, preDeployCommand: e.target.value }))}
                />
              </FormField>

              {(environment.clusters ?? []).length > 0 ? (
                <div className="flex flex-col gap-1.5 sm:col-span-2 lg:col-span-3">
                  <span className="text-mini font-medium text-ink-2">{t("apps.config.scope")}</span>
                  <div className="flex flex-wrap gap-2">
                    {(environment.clusters ?? []).map((cluster) => {
                      const checked = runtime.clusterIds.includes(cluster.cluster_id);
                      return (
                        <label
                          key={cluster.cluster_id}
                          className="inline-flex cursor-pointer items-center gap-1.5 rounded-sm border border-line bg-surface px-2.5 py-1 text-mini text-ink-2"
                        >
                          <Checkbox
                            checked={checked}
                            disabled={!canEdit}
                            onCheckedChange={() =>
                              setRuntime((r) => ({
                                ...r,
                                clusterIds: checked
                                  ? r.clusterIds.filter((id) => id !== cluster.cluster_id)
                                  : [...r.clusterIds, cluster.cluster_id],
                              }))
                            }
                          />
                          <span>{cluster.cluster_name || cluster.namespace}</span>
                        </label>
                      );
                    })}
                  </div>
                  {scopeEmpty ? (
                    <p className="m-0 text-micro text-err">{t("apps.config.scopeRequired")}</p>
                  ) : null}
                </div>
              ) : null}
            </CardContent>
          </CollapsibleContent>
        </Card>
      </Collapsible>

      {failure ? <ErrorNotice failure={failure} /> : null}

      {canEdit && dirty ? (
        <div className="sticky bottom-4 z-10 flex flex-wrap items-center justify-end gap-2 rounded-xl border border-line bg-surface/95 px-4 py-3 shadow-sm backdrop-blur animate-rise">
          <Button
            size="sm"
            variant="ghost"
            disabled={savingMode !== null}
            onClick={() => {
              setRows(initialRows);
              setRuntime(initialRuntime);
              setTopology(initialTopology);
              setFailure(null);
            }}
          >
            <RotateCcw className="ic h-3.5 w-3.5" aria-hidden="true" />
            {t("common.cancel")}
          </Button>
          <Button size="sm" variant="outline" disabled={savingMode !== null || formInvalid} onClick={() => void handleSave(false)}>
            {savingMode === "save" ? <MosaicSpinner size={14} /> : <Save className="ic h-3.5 w-3.5" aria-hidden="true" />}
            {t("apps.config.saveOnly")}
          </Button>
          {hasRunningRelease && canDeploy ? (
            <Button size="sm" variant="primary" disabled={savingMode !== null || formInvalid} onClick={() => void handleSave(true)}>
              {savingMode === "restart" ? <MosaicSpinner size={14} /> : <RefreshCw className="ic h-3.5 w-3.5" aria-hidden="true" />}
              {t("apps.config.saveAndRestart")}
            </Button>
          ) : null}
        </div>
      ) : null}

      <ConfigHistorySheet
        open={historyOpen}
        onOpenChange={setHistoryOpen}
        appId={app.id}
        environmentId={environmentId}
        versions={versionsState.data ?? []}
        actorNames={actorNames}
      />

      <Dialog open={scopeShrinkOpen} onOpenChange={setScopeShrinkOpen}>
        <DialogContent className="max-w-[400px]">
          <DialogHeader>
            <DialogTitle>{t("apps.config.scopeShrinkTitle")}</DialogTitle>
          </DialogHeader>
          <p className="m-0 py-1 text-body text-ink-2">
            {t("apps.config.scopeShrinkBody", { clusters: exitingClusters.join(", ") })}
          </p>
          <DialogFooter>
            <Button variant="ghost" onClick={() => setScopeShrinkOpen(false)}>
              {t("common.cancel")}
            </Button>
            <Button variant="primary" disabled={savingMode !== null} onClick={() => void handleSave(true, true)}>
              {savingMode === "restart" ? <MosaicSpinner size={14} /> : null}
              {t("apps.config.scopeShrinkConfirm")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <CopyConfigDialog
        open={syncOpen}
        appId={app.id}
        targetEnvironment={environment}
        targetConfigVersion={config?.config_version ?? 0}
        sourceEnvironments={otherEnvironments}
        onClose={() => setSyncOpen(false)}
        onSynced={() => {
          configState.reload();
          versionsState.reload();
          onSaved();
        }}
      />
    </div>
  );
}

function CopyConfigDialog({
  open,
  appId,
  targetEnvironment,
  targetConfigVersion,
  sourceEnvironments,
  onClose,
  onSynced,
}: {
  open: boolean;
  appId: string;
  targetEnvironment: Environment;
  targetConfigVersion: number;
  sourceEnvironments: Environment[];
  onClose: () => void;
  onSynced: () => void;
}) {
  const { t } = useI18n();
  const session = useSession();
  const { toast } = useToast();
  const [sourceId, setSourceId] = useState(sourceEnvironments[0]?.id ?? "");
  const [includeEnv, setIncludeEnv] = useState(true);
  const [includeSecrets, setIncludeSecrets] = useState(false);
  const [includeRuntime, setIncludeRuntime] = useState(false);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);

  useEffect(() => {
    if (!open) return;
    setSourceId((cur) =>
      cur && sourceEnvironments.some((item) => item.id === cur) ? cur : (sourceEnvironments[0]?.id ?? ""),
    );
    setFailure(null);
  }, [open, sourceEnvironments]);

  const sections = [
    ...(includeEnv ? (["env"] as const) : []),
    ...(includeSecrets ? (["secrets"] as const) : []),
    ...(includeRuntime ? (["runtime"] as const) : []),
  ];

  const apply = async () => {
    if (!sourceId || sections.length === 0 || busy) return;
    setBusy(true);
    setFailure(null);
    try {
      await syncAppEnvConfig(session.config, session.config.workspaceId ?? "", appId, targetEnvironment.id, {
        source_environment_id: sourceId,
        expected_target_config_version: targetConfigVersion,
        sections: [...sections],
        dry_run: false,
      });
      toast({ message: t("apps.config.savedNextDeploy") });
      onSynced();
      onClose();
    } catch (error) {
      setFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog open={open} onOpenChange={(next) => (!next ? onClose() : undefined)}>
      <DialogContent className="max-w-[420px]">
        <DialogHeader>
          <DialogTitle>{t("apps.config.copyFromEnv")}</DialogTitle>
        </DialogHeader>
        <div className="flex flex-col gap-4 py-2">
          <FormField label={t("apps.config.sync.source")} htmlFor="sync-src-env">
            <Select value={sourceId} onValueChange={setSourceId}>
              <SelectTrigger id="sync-src-env">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  {sourceEnvironments.map((env) => (
                    <SelectItem key={env.id} value={env.id}>
                      {env.name}
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>
          </FormField>

          <div className="flex flex-col gap-2">
            <label className="flex cursor-pointer items-center gap-2 text-body text-ink">
              <Checkbox checked={includeEnv} onCheckedChange={(v) => setIncludeEnv(Boolean(v))} />
              {t("apps.config.vars")}
            </label>
            <label className="flex cursor-pointer items-center gap-2 text-body text-ink">
              <Checkbox checked={includeSecrets} onCheckedChange={(v) => setIncludeSecrets(Boolean(v))} />
              {t("apps.config.sensitive")}
            </label>
            <label className="flex cursor-pointer items-center gap-2 text-body text-ink">
              <Checkbox checked={includeRuntime} onCheckedChange={(v) => setIncludeRuntime(Boolean(v))} />
              {t("apps.config.runtimeParams")}
            </label>
          </div>

          {failure ? <ErrorNotice failure={failure} /> : null}
        </div>
        <DialogFooter>
          <Button variant="ghost" onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button variant="primary" disabled={busy || !sourceId || sections.length === 0} onClick={() => void apply()}>
            {busy ? <MosaicSpinner size={14} /> : null}
            {t("common.confirm")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function ConfigHistorySheet({
  open,
  onOpenChange,
  appId,
  environmentId,
  versions,
  actorNames,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  appId: string;
  environmentId: string | null;
  versions: ConfigVersionSummary[];
  actorNames: Map<string, string>;
}) {
  const { t } = useI18n();
  const format = useFormat();
  const session = useSession();

  const [tab, setTab] = useState<"versions" | "keys">("versions");
  const [fromVersion, setFromVersion] = useState<number | null>(null);
  const [toVersion, setToVersion] = useState<number | null>(null);
  const [selectedKey, setSelectedKey] = useState<{ kind: "env" | "secret"; key: string } | null>(null);

  const versionNumbers = useMemo(() => versions.map((v) => v.config_version), [versions]);

  useEffect(() => {
    if (!open) return;
    if (versionNumbers.length === 0) {
      setFromVersion(null);
      setToVersion(null);
      return;
    }
    const latest = versionNumbers[0]!;
    const prev = versionNumbers[1] ?? 0;
    setToVersion((cur) => (cur !== null && versionNumbers.includes(cur) ? cur : latest));
    setFromVersion((cur) => (cur !== null && (cur === 0 || versionNumbers.includes(cur)) ? cur : prev));
  }, [open, versionNumbers]);

  const diffState = useConfigDiff(
    session.config,
    appId,
    open && tab === "versions" ? environmentId : null,
    fromVersion,
    toVersion,
  );
  const keysState = useConfigKeys(session.config, appId, open && tab === "keys" ? environmentId : null);

  useEffect(() => {
    if (!open || tab !== "keys" || !keysState.data) return;
    const vars = keysState.data.variables ?? [];
    const secrets = keysState.data.secrets ?? [];
    setSelectedKey((cur) => {
      if (cur) {
        if (cur.kind === "env" && vars.includes(cur.key)) return cur;
        if (cur.kind === "secret" && secrets.includes(cur.key)) return cur;
      }
      if (vars.length > 0) return { kind: "env", key: vars[0]! };
      if (secrets.length > 0) return { kind: "secret", key: secrets[0]! };
      return null;
    });
  }, [open, tab, keysState.data]);

  const varHistoryState = useVariableHistory(
    session.config,
    appId,
    open && tab === "keys" && selectedKey?.kind === "env" ? environmentId : null,
    selectedKey?.kind === "env" ? selectedKey.key : null,
  );
  const secretHistoryState = useSecretHistory(
    session.config,
    appId,
    open && tab === "keys" && selectedKey?.kind === "secret" ? environmentId : null,
    selectedKey?.kind === "secret" ? selectedKey.key : null,
  );

  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent className="flex w-full flex-col gap-0 p-0 desk:w-[min(94vw,540px)]">
        <SheetHeader className="flex-col items-start gap-2.5 border-b border-line px-4 pb-3.5 pr-12 pt-[calc(1rem+var(--safe-top))] desk:px-5 desk:py-4 desk:pr-12">
          <SheetTitle>{t("apps.config.history")}</SheetTitle>
          <Segmented<"versions" | "keys">
            value={tab}
            onValueChange={setTab}
            size="sm"
            label={t("apps.config.history")}
            options={[
              { value: "versions", label: t("apps.config.historyVersions") },
              { value: "keys", label: t("apps.config.historyKeys") },
            ]}
          />
        </SheetHeader>

        <div className="flex flex-1 flex-col gap-4 overflow-y-auto px-4 py-4 pb-[calc(1rem+var(--safe-bottom))] desk:px-5">
          {tab === "versions" ? (
            versions.length === 0 ? (
              <div className="py-10 text-center text-small text-ink-3">{t("apps.config.noHistory")}</div>
            ) : (
              <>
                <div className="flex flex-col gap-3 rounded-xl border border-line bg-surface p-3.5">
                  <div className="grid grid-cols-2 gap-2.5">
                    <FormField label={t("apps.config.compareFrom")} htmlFor="cfg-diff-from">
                      <Select
                        value={String(fromVersion ?? 0)}
                        onValueChange={(v) => setFromVersion(Number(v))}
                      >
                        <SelectTrigger id="cfg-diff-from" className="h-8 text-mini">
                          <SelectValue />
                        </SelectTrigger>
                        <SelectContent>
                          <SelectGroup>
                            <SelectItem value="0">{t("apps.config.diffEmptyVersion")}</SelectItem>
                            {versionNumbers.map((ver) => (
                              <SelectItem key={ver} value={String(ver)}>
                                {t("apps.config.version", { version: ver })}
                              </SelectItem>
                            ))}
                          </SelectGroup>
                        </SelectContent>
                      </Select>
                    </FormField>
                    <FormField label={t("apps.config.compareTo")} htmlFor="cfg-diff-to">
                      <Select
                        value={String(toVersion ?? versionNumbers[0] ?? 1)}
                        onValueChange={(v) => setToVersion(Number(v))}
                      >
                        <SelectTrigger id="cfg-diff-to" className="h-8 text-mini">
                          <SelectValue />
                        </SelectTrigger>
                        <SelectContent>
                          <SelectGroup>
                            {versionNumbers.map((ver) => (
                              <SelectItem key={ver} value={String(ver)}>
                                {t("apps.config.version", { version: ver })}
                              </SelectItem>
                            ))}
                          </SelectGroup>
                        </SelectContent>
                      </Select>
                    </FormField>
                  </div>

                  {diffState.loading && !diffState.data ? (
                    <div className="py-3 text-center text-micro text-ink-4">{t("common.loading")}</div>
                  ) : diffState.failure ? (
                    <ErrorNotice failure={diffState.failure} onRetry={diffState.reload} />
                  ) : diffState.data ? (
                    <ConfigDiffPanel diff={diffState.data.changes} />
                  ) : null}
                </div>

                <div className="flex-none rounded-xl border border-line bg-surface px-4 py-1.5">
                  <Timeline defaultValue={0}>
                    {versions.map((entry, index) => {
                      const who = entry.saved_by ? actorNames.get(entry.saved_by) ?? entry.saved_by.slice(0, 8) : "—";
                      const added = [
                        ...(entry.change_summary?.env?.added ?? []),
                        ...(entry.change_summary?.secrets?.added ?? []),
                      ];
                      const changed = [
                        ...(entry.change_summary?.env?.changed ?? []),
                        ...(entry.change_summary?.secrets?.changed ?? []),
                        ...(entry.change_summary?.runtime ?? []),
                      ];
                      const removed = [
                        ...(entry.change_summary?.env?.removed ?? []),
                        ...(entry.change_summary?.secrets?.removed ?? []),
                      ];
                      const hasChanges = added.length > 0 || changed.length > 0 || removed.length > 0;
                      const active = toVersion === entry.config_version;
                      return (
                        <TimelineItem
                          key={entry.config_version}
                          step={index + 1}
                          className="border-b border-line-soft py-2.5 last:border-b-0 group-data-[orientation=vertical]/timeline:ms-7 group-data-[orientation=vertical]/timeline:pb-2.5 group-data-[orientation=vertical]/timeline:last:pb-2.5"
                        >
                          <TimelineHeader>
                            <TimelineSeparator className="group-data-[orientation=vertical]/timeline:-left-5 group-data-[orientation=vertical]/timeline:top-4 group-data-[orientation=vertical]/timeline:h-[calc(100%-1.125rem)] group-data-[orientation=vertical]/timeline:translate-y-[13px]" />
                            <TimelineIndicator
                              className={
                                active
                                  ? "size-2 border-0 bg-brand-500 ring-[3px] ring-sage-100 group-data-[orientation=vertical]/timeline:-left-5 group-data-[orientation=vertical]/timeline:top-4"
                                  : "size-2 border-0 bg-line-2 group-data-[orientation=vertical]/timeline:-left-5 group-data-[orientation=vertical]/timeline:top-4"
                              }
                            />
                            <button
                              type="button"
                              onClick={() => {
                                const prev = versions[index + 1]?.config_version ?? 0;
                                setFromVersion(prev);
                                setToVersion(entry.config_version);
                              }}
                              className="flex w-full items-baseline justify-between gap-2 text-left text-mini hover:text-brand-600"
                            >
                              <span className="flex min-w-0 items-center gap-2">
                                <Tag className="font-mono">v{entry.config_version}</Tag>
                                <TimelineTitle className="truncate text-mini">{who}</TimelineTitle>
                              </span>
                              <TimelineDate
                                dateTime={entry.saved_at}
                                title={format.dateTime(entry.saved_at)}
                                className="mb-0 flex-none font-normal text-ink-4 group-data-[orientation=vertical]/timeline:max-sm:h-auto"
                              >
                                {format.relative(entry.saved_at)}
                              </TimelineDate>
                            </button>
                          </TimelineHeader>
                          {hasChanges ? (
                            <TimelineContent className="mt-1.5 flex flex-wrap gap-1.5">
                              {added.map((k) => (
                                <span
                                  key={`+${k}`}
                                  className="rounded-xs bg-ok-bg px-1.5 py-0.5 font-mono text-micro text-ok"
                                >
                                  +{k}
                                </span>
                              ))}
                              {changed.map((k) => (
                                <span
                                  key={`~${k}`}
                                  className="rounded-xs bg-surface-3 px-1.5 py-0.5 font-mono text-micro text-ink-2"
                                >
                                  ~{k}
                                </span>
                              ))}
                              {removed.map((k) => (
                                <span
                                  key={`-${k}`}
                                  className="rounded-xs bg-err-bg px-1.5 py-0.5 font-mono text-micro text-err"
                                >
                                  -{k}
                                </span>
                              ))}
                            </TimelineContent>
                          ) : null}
                        </TimelineItem>
                      );
                    })}
                  </Timeline>
                </div>
              </>
            )
          ) : keysState.loading && !keysState.data ? (
            <div className="py-10 text-center text-small text-ink-3">{t("common.loading")}</div>
          ) : keysState.failure ? (
            <ErrorNotice failure={keysState.failure} onRetry={keysState.reload} />
          ) : (keysState.data?.variables?.length ?? 0) === 0 && (keysState.data?.secrets?.length ?? 0) === 0 ? (
            <div className="py-10 text-center text-small text-ink-3">{t("apps.config.variableHistoryEmpty")}</div>
          ) : (
            <div className="flex flex-col gap-4">
              <div className="flex flex-wrap gap-1.5">
                {(keysState.data?.variables ?? []).map((key) => {
                  const active = selectedKey?.kind === "env" && selectedKey.key === key;
                  return (
                    <button
                      key={`env:${key}`}
                      type="button"
                      onClick={() => setSelectedKey({ kind: "env", key })}
                      className={cn(
                        "rounded-pill border px-2.5 py-1 font-mono text-micro transition-colors",
                        active
                          ? "border-brand-400 bg-brand-50 text-brand-700"
                          : "border-line bg-surface text-ink-2 hover:border-line-2",
                      )}
                    >
                      {key}
                    </button>
                  );
                })}
                {(keysState.data?.secrets ?? []).map((key) => {
                  const active = selectedKey?.kind === "secret" && selectedKey.key === key;
                  return (
                    <button
                      key={`sec:${key}`}
                      type="button"
                      onClick={() => setSelectedKey({ kind: "secret", key })}
                      className={cn(
                        "inline-flex items-center gap-1 rounded-pill border px-2.5 py-1 font-mono text-micro transition-colors",
                        active
                          ? "border-brand-400 bg-brand-50 text-brand-700"
                          : "border-line bg-surface text-ink-2 hover:border-line-2",
                      )}
                    >
                      <KeyRound className="h-3 w-3 opacity-70" aria-hidden="true" />
                      {key}
                    </button>
                  );
                })}
              </div>

              {selectedKey ? (
                <div className="rounded-xl border border-line bg-surface p-3.5">
                  {selectedKey.kind === "env" ? (
                    varHistoryState.loading && !varHistoryState.data ? (
                      <div className="py-4 text-center text-micro text-ink-4">{t("common.loading")}</div>
                    ) : varHistoryState.failure ? (
                      <ErrorNotice failure={varHistoryState.failure} onRetry={varHistoryState.reload} />
                    ) : (varHistoryState.data ?? []).length === 0 ? (
                      <div className="py-4 text-center text-micro text-ink-3">{t("apps.config.historyEmptyKey")}</div>
                    ) : (
                      <div className="flex flex-col divide-y divide-line-soft">
                        {(varHistoryState.data ?? []).map((rev) => {
                          const who = rev.saved_by ? actorNames.get(rev.saved_by) ?? rev.saved_by.slice(0, 8) : "—";
                          return (
                            <div key={`${rev.config_version}-${rev.operation}`} className="flex flex-col gap-1 py-2.5 first:pt-0 last:pb-0">
                              <div className="flex items-center justify-between gap-2 text-micro">
                                <div className="flex items-center gap-1.5">
                                  <Tag className="font-mono">v{rev.config_version}</Tag>
                                  <Pill tone={rev.operation === "clear" ? "err" : "ok"} size="sm">
                                    {t(`apps.config.operation.${rev.operation}`)}
                                  </Pill>
                                  <span className="text-ink-3">{who}</span>
                                </div>
                                <span className="text-ink-4">{format.relative(rev.saved_at)}</span>
                              </div>
                              {rev.operation === "set" ? (
                                <span className="break-all rounded-xs bg-surface-2 px-2 py-1 font-mono text-micro text-ink">
                                  {rev.value ?? ""}
                                </span>
                              ) : null}
                            </div>
                          );
                        })}
                      </div>
                    )
                  ) : secretHistoryState.loading && !secretHistoryState.data ? (
                    <div className="py-4 text-center text-micro text-ink-4">{t("common.loading")}</div>
                  ) : secretHistoryState.failure ? (
                    <ErrorNotice failure={secretHistoryState.failure} onRetry={secretHistoryState.reload} />
                  ) : (secretHistoryState.data ?? []).length === 0 ? (
                    <div className="py-4 text-center text-micro text-ink-3">{t("apps.config.historyEmptyKey")}</div>
                  ) : (
                    <div className="flex flex-col divide-y divide-line-soft">
                      {(secretHistoryState.data ?? []).map((rev) => {
                        const who = rev.saved_by ? actorNames.get(rev.saved_by) ?? rev.saved_by.slice(0, 8) : "—";
                        return (
                          <div key={`${rev.config_version}-${rev.operation}`} className="flex items-center justify-between gap-2 py-2.5 text-micro first:pt-0 last:pb-0">
                            <div className="flex flex-wrap items-center gap-1.5">
                              <Tag className="font-mono">v{rev.config_version}</Tag>
                              <Pill tone={rev.operation === "clear" ? "err" : rev.operation === "rotate" ? "warn" : "ok"} size="sm">
                                {t(`apps.config.operation.${rev.operation}`)}
                              </Pill>
                              {rev.secret_version ? (
                                <span className="font-mono text-ink-2">
                                  {t("apps.config.diffSecretVersion", { version: rev.secret_version })}
                                </span>
                              ) : null}
                              <span className="text-ink-3">{who}</span>
                            </div>
                            <span className="flex-none text-ink-4">{format.relative(rev.saved_at)}</span>
                          </div>
                        );
                      })}
                    </div>
                  )}
                </div>
              ) : null}
            </div>
          )}
        </div>
      </SheetContent>
    </Sheet>
  );
}

function ConfigDiffPanel({ diff }: { diff: ConfigDiff }) {
  const { t } = useI18n();
  const runtime = diff.runtime ?? [];
  const envAdded = diff.env?.added ?? [];
  const envChanged = diff.env?.changed ?? [];
  const envRemoved = diff.env?.removed ?? [];
  const secAdded = diff.secrets?.added ?? [];
  const secChanged = diff.secrets?.changed ?? [];
  const secRemoved = diff.secrets?.removed ?? [];
  const secUnavailable = diff.secrets?.unavailable ?? [];
  const scopeAdded = diff.scope?.added ?? [];
  const scopeRemoved = diff.scope?.removed ?? [];

  const empty =
    runtime.length === 0 &&
    !diff.image &&
    envAdded.length === 0 &&
    envChanged.length === 0 &&
    envRemoved.length === 0 &&
    secAdded.length === 0 &&
    secChanged.length === 0 &&
    secRemoved.length === 0 &&
    secUnavailable.length === 0 &&
    scopeAdded.length === 0 &&
    scopeRemoved.length === 0;

  if (empty) {
    return <div className="py-2 text-center text-micro text-ink-3">{t("apps.config.diffEmpty")}</div>;
  }

  const fmt = (value: unknown) => {
    if (value === undefined || value === null) return "—";
    if (typeof value === "string") return value;
    if (typeof value === "number" || typeof value === "boolean") return String(value);
    return JSON.stringify(value, null, 2);
  };
  const isMultiline = (value: unknown) => value !== null && typeof value === "object";

  return (
    <div className="flex flex-col gap-2.5 border-t border-line-soft pt-2.5 font-mono text-micro">
      {diff.image ? (
        <div className="flex flex-col gap-1">
          <span className="font-sans font-medium text-ink-3">{t("apps.config.diffImage")}</span>
          <div className="break-words rounded-xs bg-surface-2 px-2 py-1 text-ink-2">
            {fmt(diff.image.from)} → {fmt(diff.image.to)}
          </div>
        </div>
      ) : null}

      {runtime.length > 0 ? (
        <div className="flex flex-col gap-1">
          <span className="font-sans font-medium text-ink-3">{t("apps.config.diffRuntime")}</span>
          {runtime.map((item) => {
            const structured = isMultiline(item.from) || isMultiline(item.to);
            return structured ? (
              <div key={item.field} className="flex flex-col gap-1 rounded-xs bg-surface-2 px-2.5 py-2 text-ink-2">
                <span className="font-semibold text-ink">{item.field}</span>
                <div className="grid grid-cols-1 gap-1.5 sm:grid-cols-2">
                  <pre className="m-0 overflow-x-auto whitespace-pre-wrap break-words rounded-xs bg-surface px-2 py-1 text-[11px] leading-relaxed text-ink-3">
                    {fmt(item.from)}
                  </pre>
                  <pre className="m-0 overflow-x-auto whitespace-pre-wrap break-words rounded-xs bg-surface px-2 py-1 text-[11px] leading-relaxed text-ink">
                    {fmt(item.to)}
                  </pre>
                </div>
              </div>
            ) : (
              <div key={item.field} className="break-words rounded-xs bg-surface-2 px-2 py-1 text-ink-2">
                <span className="font-semibold text-ink">{item.field}:</span> {fmt(item.from)} → {fmt(item.to)}
              </div>
            );
          })}
        </div>
      ) : null}

      {envAdded.length + envChanged.length + envRemoved.length > 0 ? (
        <div className="flex flex-col gap-1">
          <span className="font-sans font-medium text-ink-3">{t("apps.config.diffEnv")}</span>
          {envAdded.map((item) => (
            <div key={`+${item.key}`} className="break-all rounded-xs bg-ok-bg px-2 py-1 text-ok">
              +{item.key}={item.value}
            </div>
          ))}
          {envChanged.map((item) => (
            <div key={`~${item.key}`} className="break-all rounded-xs bg-surface-2 px-2 py-1 text-ink-2">
              ~{item.key}: {item.from} → {item.to}
            </div>
          ))}
          {envRemoved.map((item) => (
            <div key={`-${item.key}`} className="break-all rounded-xs bg-err-bg px-2 py-1 text-err">
              -{item.key}={item.value}
            </div>
          ))}
        </div>
      ) : null}

      {secAdded.length + secChanged.length + secRemoved.length + secUnavailable.length > 0 ? (
        <div className="flex flex-col gap-1">
          <span className="font-sans font-medium text-ink-3">{t("apps.config.diffSecrets")}</span>
          {secAdded.map((item) => (
            <div key={`+s:${item.key}`} className="rounded-xs bg-ok-bg px-2 py-1 text-ok">
              +{item.key} ({t("apps.config.diffSecretVersion", { version: item.secret_version })})
            </div>
          ))}
          {secChanged.map((item) => (
            <div key={`~s:${item.key}`} className="rounded-xs bg-surface-2 px-2 py-1 text-ink-2">
              ~{item.key} ({t("apps.config.diffSecretRotate", { from: item.from_version, to: item.to_version })})
            </div>
          ))}
          {secRemoved.map((item) => (
            <div key={`-s:${item.key}`} className="rounded-xs bg-err-bg px-2 py-1 text-err">
              -{item.key}
            </div>
          ))}
          {secUnavailable.length > 0 ? (
            <div className="rounded-xs bg-warn-bg px-2 py-1 text-warn">
              {t("apps.config.diffUnavailable", { keys: secUnavailable.join(", ") })}
            </div>
          ) : null}
        </div>
      ) : null}

      {scopeAdded.length + scopeRemoved.length > 0 ? (
        <div className="flex flex-col gap-1">
          <span className="font-sans font-medium text-ink-3">{t("apps.config.diffScope")}</span>
          {scopeAdded.map((id) => (
            <div key={`+sc:${id}`} className="rounded-xs bg-ok-bg px-2 py-1 text-ok">+{id}</div>
          ))}
          {scopeRemoved.map((id) => (
            <div key={`-sc:${id}`} className="rounded-xs bg-err-bg px-2 py-1 text-err">-{id}</div>
          ))}
        </div>
      ) : null}
    </div>
  );
}
