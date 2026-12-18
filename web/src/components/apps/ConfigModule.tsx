import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  Copy,
  History,
  MoreHorizontal,
  Plus,
  RefreshCw,
  RotateCcw,
  Save,
} from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { ConfigHistorySheet } from "@/components/apps/ConfigHistorySheet";
import { CopyConfigDialog } from "@/components/apps/CopyConfigDialog";
import { RuntimeParamsSection } from "@/components/apps/RuntimeParamsSection";
import {
  buildAppEnvConfigWrite,
  buildRowsFromConfig,
  buildRuntimeFromConfig,
  buildTopologyFromConfig,
  type RuntimeDraft,
} from "@/components/apps/configDrafts";
import { findDuplicateVarKeys, VarRowsTable, type VarRow } from "@/components/apps/configHelpers";
import { TopologyConfigSection, type TopologyDraft } from "@/components/apps/TopologyConfigSection";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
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
import { Pill, StatusDot } from "@/components/ui/pill";
import { StatePanel } from "@/components/ui/state-panel";
import { useToast } from "@/components/ui/toast";
import { useAppConfig, useConfigVersions } from "@/hooks/useDelivery";
import {
  saveAndRestartAppEnvConfig,
  saveAppEnvConfig,
  type App,
} from "@/lib/delivery";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import type { Environment } from "@/lib/infra";
import { useSession } from "@/lib/session";

/** Environment configuration module: unified variables table + topology + collapsible runtime parameters. */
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

  const initialSnapshots = useMemo(
    () => ({
      rows: JSON.stringify(initialRows),
      runtime: JSON.stringify(initialRuntime),
      topology: JSON.stringify(initialTopology),
    }),
    [initialRows, initialRuntime, initialTopology],
  );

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

  const dirty = useMemo(
    () =>
      JSON.stringify(rows) !== initialSnapshots.rows ||
      JSON.stringify(runtime) !== initialSnapshots.runtime ||
      JSON.stringify(topology) !== initialSnapshots.topology,
    [rows, runtime, topology, initialSnapshots],
  );

  const duplicateKeys = useMemo(() => findDuplicateVarKeys(rows), [rows]);
  const hasClusters = (environment?.clusters ?? []).length > 0;
  const scopeEmpty = hasClusters && runtime.clusterIds.length === 0;
  const exitingClusters = useMemo(() => {
    const selected = new Set(runtime.clusterIds);
    const effective = config?.effective ?? [];
    const byId = new Map(
      (environment?.clusters ?? []).map((c) => [c.cluster_id, c.cluster_name || c.namespace || c.cluster_id]),
    );
    return effective
      .filter((item) => !selected.has(item.cluster_id))
      .map((item) => byId.get(item.cluster_id) ?? item.cluster_id);
  }, [config?.effective, runtime.clusterIds, environment?.clusters]);
  const formInvalid = duplicateKeys.length > 0 || scopeEmpty;

  const addRow = useCallback(() => {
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
  }, []);

  const handleSave = async (restart: boolean, acknowledgeScopeChange = false) => {
    if (!environmentId || !canEdit || savingMode || formInvalid) return;
    if (restart && exitingClusters.length > 0 && !acknowledgeScopeChange) {
      setScopeShrinkOpen(true);
      return;
    }
    setSavingMode(restart ? "restart" : "save");
    setFailure(null);
    try {
      const body = buildAppEnvConfigWrite(config, rows, runtime, topology);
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
        // Reload config version so retries do not hit a 412 conflict if save succeeded before restart failed.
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

      <RuntimeParamsSection
        open={runtimeOpen}
        onOpenChange={setRuntimeOpen}
        runtime={runtime}
        setRuntime={setRuntime}
        defaultPort={app.service_port}
        clusters={environment.clusters}
        canEdit={canEdit}
        scopeEmpty={scopeEmpty}
      />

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
