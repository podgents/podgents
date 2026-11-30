import { useEffect, useMemo, useState } from "react";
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
  Trash2,
} from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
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
import { Pill, StatusDot, Tag } from "@/components/ui/pill";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Sheet, SheetContent, SheetHeader, SheetTitle } from "@/components/ui/sheet";
import { StatePanel } from "@/components/ui/state-panel";
import { Switch } from "@/components/ui/switch";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useToast } from "@/components/ui/toast";
import { useAppConfig, useConfigVersions } from "@/hooks/useDelivery";
import {
  saveAndRestartAppEnvConfig,
  saveAppEnvConfig,
  syncAppEnvConfig,
  type App,
  type AppEnvConfig,
  type AppEnvConfigWrite,
  type EnvVarWrite,
  type SecretWrite,
} from "@/lib/delivery";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import type { Environment } from "@/lib/infra";
import { useSession } from "@/lib/session";
import { useFormat } from "@/lib/useFormat";
import { cn } from "@/lib/cn";

interface VarRow {
  id: string;
  key: string;
  value: string;
  sensitive: boolean;
  /** True when backed by an existing secret whose plaintext is write-only on the server. */
  existingSecret: boolean;
  /** True when the user chose to rotate an existing secret's value. */
  rotating: boolean;
}

interface RuntimeDraft {
  replicas: string;
  cpuRequest: string;
  cpuLimit: string;
  memRequestMb: string;
  memLimitMb: string;
  healthPath: string;
  command: string;
  args: string;
  clusterIds: string[];
}

function buildRowsFromConfig(config: AppEnvConfig | null): VarRow[] {
  const rows: VarRow[] = [];
  if (!config) return rows;
  for (const [key, value] of Object.entries(config.env ?? {})) {
    rows.push({
      id: `env:${key}`,
      key,
      value,
      sensitive: false,
      existingSecret: false,
      rotating: false,
    });
  }
  for (const secret of config.secrets ?? []) {
    rows.push({
      id: `sec:${secret.key}`,
      key: secret.key,
      value: "",
      sensitive: true,
      existingSecret: true,
      rotating: false,
    });
  }
  rows.sort((a, b) => a.key.localeCompare(b.key));
  return rows;
}

function buildRuntimeFromConfig(config: AppEnvConfig | null, env: Environment | null): RuntimeDraft {
  const bytesToMb = (bytes?: number) => (bytes ? String(Math.round(bytes / (1024 * 1024))) : "");
  return {
    replicas: String(config?.replicas ?? 1),
    cpuRequest: config?.resources?.cpu_request_millicores ? String(config.resources.cpu_request_millicores) : "",
    cpuLimit: config?.resources?.cpu_limit_millicores ? String(config.resources.cpu_limit_millicores) : "",
    memRequestMb: bytesToMb(config?.resources?.memory_request_bytes),
    memLimitMb: bytesToMb(config?.resources?.memory_limit_bytes),
    healthPath: config?.health_check?.path ?? "",
    command: (config?.command ?? []).join(" "),
    args: (config?.args ?? []).join(" "),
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
  const format = useFormat();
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

  useEffect(() => {
    setRows(initialRows);
    setRuntime(initialRuntime);
    setTopology(initialTopology);
    setFailure(null);
  }, [initialRows, initialRuntime, initialTopology]);

  const dirty =
    JSON.stringify(rows) !== JSON.stringify(initialRows) ||
    JSON.stringify(runtime) !== JSON.stringify(initialRuntime) ||
    JSON.stringify(topology) !== JSON.stringify(initialTopology);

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

  const updateRow = (id: string, patch: Partial<VarRow>) => {
    setRows((cur) => cur.map((row) => (row.id === id ? { ...row, ...patch } : row)));
  };

  const removeRow = (id: string) => {
    setRows((cur) => cur.filter((row) => row.id !== id));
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
    const splitWords = (raw: string) =>
      raw
        .trim()
        .split(/\s+/)
        .filter(Boolean);

    const payload: AppEnvConfigWrite = {
      origin: { config_version: config?.config_version ?? 0 },
      replicas: runtime.replicas.trim() === "0" ? 0 : Math.max(0, Number(runtime.replicas) || 1),
      resources: {
        cpu_request_millicores: toOptionalInt(runtime.cpuRequest),
        cpu_limit_millicores: toOptionalInt(runtime.cpuLimit),
        memory_request_bytes: mbToBytes(runtime.memRequestMb),
        memory_limit_bytes: mbToBytes(runtime.memLimitMb),
      },
      health_check: runtime.healthPath.trim() ? { path: runtime.healthPath.trim() } : {},
      command: splitWords(runtime.command),
      args: splitWords(runtime.args),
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

  const handleSave = async (restart: boolean) => {
    if (!environmentId || !canEdit || savingMode) return;
    setSavingMode(restart ? "restart" : "save");
    setFailure(null);
    try {
      const body = buildWritePayload();
      if (restart) {
        await saveAndRestartAppEnvConfig(session.config, session.config.workspaceId ?? "", app.id, environmentId, body);
        toast({ message: t("apps.config.savedRestarting") });
      } else {
        await saveAppEnvConfig(session.config, session.config.workspaceId ?? "", app.id, environmentId, body);
        toast({ message: t("apps.config.savedNextDeploy") });
      }
      configState.reload();
      versionsState.reload();
      onSaved();
    } catch (error) {
      setFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setSavingMode(null);
    }
  };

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

  const otherEnvironments = environments.filter((item) => item.id !== environment.id);

  return (
    <div className="flex flex-col gap-4 animate-rise">
      <Card>
        <CardHeader className="flex-row items-center justify-between gap-2">
          <div className="flex items-center gap-2.5">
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
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead className="w-[34%] pl-5">Key</TableHead>
                  <TableHead>Value</TableHead>
                  <TableHead className="w-[96px] text-center">{t("apps.config.sensitive")}</TableHead>
                  {canEdit ? <TableHead className="w-[56px] pr-5" /> : null}
                </TableRow>
              </TableHeader>
              <TableBody>
                {rows.map((row) => (
                  <TableRow key={row.id} className="group transition-colors">
                    <TableCell className="pl-5 align-middle">
                      <Input
                        value={row.key}
                        disabled={!canEdit || row.existingSecret}
                        placeholder={t("apps.config.keyPlaceholder")}
                        spellCheck={false}
                        className="h-8 font-mono text-mini"
                        onChange={(e) => updateRow(row.id, { key: e.target.value })}
                      />
                    </TableCell>
                    <TableCell className="align-middle">
                      {row.sensitive && row.existingSecret && !row.rotating ? (
                        <div className="flex h-8 items-center justify-between gap-2 rounded-sm border border-line bg-surface-2 px-2.5">
                          <span className="inline-flex items-center gap-1.5 font-mono text-mini text-ink-3">
                            <KeyRound className="h-3 w-3 text-ink-4" aria-hidden="true" />
                            ••••••••
                          </span>
                          {canEdit ? (
                            <Button
                              size="sm"
                              variant="ghost"
                              className="h-6 px-2 text-micro"
                              onClick={() => updateRow(row.id, { rotating: true, value: "" })}
                            >
                              {t("common.edit")}
                            </Button>
                          ) : null}
                        </div>
                      ) : (
                        <Input
                          type={row.sensitive ? "password" : "text"}
                          value={row.value}
                          disabled={!canEdit}
                          placeholder={row.sensitive ? t("apps.config.secretPlaceholder") : t("apps.config.valuePlaceholder")}
                          spellCheck={false}
                          autoComplete="off"
                          className="h-8 font-mono text-mini"
                          onChange={(e) => updateRow(row.id, { value: e.target.value })}
                        />
                      )}
                    </TableCell>
                    <TableCell className="text-center align-middle">
                      <div className="flex justify-center">
                        <Switch
                          checked={row.sensitive}
                          disabled={!canEdit || row.existingSecret}
                          aria-label={t("apps.config.sensitive")}
                          onCheckedChange={(checked) => updateRow(row.id, { sensitive: checked })}
                        />
                      </div>
                    </TableCell>
                    {canEdit ? (
                      <TableCell className="pr-5 text-right align-middle">
                        <Button
                          size="icon-xs"
                          variant="ghost"
                          className="text-ink-4 opacity-70 transition-opacity hover:text-err group-hover:opacity-100"
                          onClick={() => removeRow(row.id)}
                          aria-label={t("common.delete")}
                        >
                          <Trash2 className="h-3.5 w-3.5" aria-hidden="true" />
                        </Button>
                      </TableCell>
                    ) : null}
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )}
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
              className="flex w-full items-center justify-between px-[18px] py-3.5 text-left transition-colors hover:bg-surface-2/40"
            >
              <div className="flex items-center gap-2.5">
                <span className="text-body-lg font-semibold text-ink">{t("apps.config.runtimeParams")}</span>
                <Tag>{`${runtime.replicas || 1}x`}</Tag>
                {runtime.healthPath ? <Tag className="font-mono">{runtime.healthPath}</Tag> : null}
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

              <FormField label={t("apps.config.healthPath")} htmlFor="cfg-health-path">
                <Input
                  id="cfg-health-path"
                  disabled={!canEdit}
                  placeholder="/healthz"
                  spellCheck={false}
                  value={runtime.healthPath}
                  onChange={(e) => setRuntime((r) => ({ ...r, healthPath: e.target.value }))}
                />
              </FormField>

              <FormField label={t("apps.config.command")} htmlFor="cfg-cmd" className="sm:col-span-2 lg:col-span-3">
                <Input
                  id="cfg-cmd"
                  disabled={!canEdit}
                  spellCheck={false}
                  value={runtime.command}
                  onChange={(e) => setRuntime((r) => ({ ...r, command: e.target.value }))}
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
          <Button size="sm" variant="outline" disabled={savingMode !== null} onClick={() => void handleSave(false)}>
            {savingMode === "save" ? <MosaicSpinner size={14} /> : <Save className="ic h-3.5 w-3.5" aria-hidden="true" />}
            {t("apps.config.saveOnly")}
          </Button>
          {hasRunningRelease ? (
            <Button size="sm" variant="primary" disabled={savingMode !== null} onClick={() => void handleSave(true)}>
              {savingMode === "restart" ? <MosaicSpinner size={14} /> : <RefreshCw className="ic h-3.5 w-3.5" aria-hidden="true" />}
              {t("apps.config.saveAndRestart")}
            </Button>
          ) : null}
        </div>
      ) : null}

      <Sheet open={historyOpen} onOpenChange={setHistoryOpen}>
        <SheetContent className="flex w-[min(94vw,480px)] flex-col gap-0 p-0">
          <SheetHeader className="border-b border-line px-5 py-4">
            <SheetTitle>{t("apps.config.history")}</SheetTitle>
          </SheetHeader>
          <div className="flex flex-1 flex-col gap-2.5 overflow-y-auto px-5 py-4">
            {(versionsState.data ?? []).length === 0 ? (
              <div className="py-10 text-center text-small text-ink-3">{t("apps.config.noHistory")}</div>
            ) : (
              (versionsState.data ?? []).map((entry) => {
                const who = entry.saved_by ? actorNames.get(entry.saved_by) ?? entry.saved_by.slice(0, 8) : "—";
                const added = [...(entry.change_summary?.env?.added ?? []), ...(entry.change_summary?.secrets?.added ?? [])];
                const changed = [
                  ...(entry.change_summary?.env?.changed ?? []),
                  ...(entry.change_summary?.secrets?.changed ?? []),
                  ...(entry.change_summary?.runtime ?? []),
                ];
                const removed = [
                  ...(entry.change_summary?.env?.removed ?? []),
                  ...(entry.change_summary?.secrets?.removed ?? []),
                ];
                return (
                  <div key={entry.config_version} className="flex flex-col gap-2 rounded-lg border border-line bg-surface p-3">
                    <div className="flex items-center justify-between gap-2 text-mini">
                      <span className="font-medium text-ink">{who}</span>
                      <span className="text-micro text-ink-4">{format.relative(entry.saved_at)}</span>
                    </div>
                    <div className="flex flex-wrap gap-1.5">
                      {added.map((k) => (
                        <span key={`+${k}`} className="rounded-xs bg-ok-bg px-1.5 py-0.5 font-mono text-micro text-ok">
                          +{k}
                        </span>
                      ))}
                      {changed.map((k) => (
                        <span key={`~${k}`} className="rounded-xs bg-surface-3 px-1.5 py-0.5 font-mono text-micro text-ink-2">
                          ~{k}
                        </span>
                      ))}
                      {removed.map((k) => (
                        <span key={`-${k}`} className="rounded-xs bg-err-bg px-1.5 py-0.5 font-mono text-micro text-err">
                          -{k}
                        </span>
                      ))}
                    </div>
                  </div>
                );
              })
            )}
          </div>
        </SheetContent>
      </Sheet>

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
    setSourceId(sourceEnvironments[0]?.id ?? "");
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
