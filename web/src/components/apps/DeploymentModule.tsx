import { useMemo, useState } from "react";
import {
  AlertTriangle,
  Copy,
  Cpu,
  HardDrive,
  RefreshCw,
  ScrollText,
  Server,
  ShieldCheck,
  SlidersHorizontal,
  TerminalSquare,
} from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { copyTextToClipboard } from "@/lib/clipboard";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { TerminalSheet } from "@/components/terminal/TerminalSheet";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import { EntityLink } from "@/components/ui/entity-link";
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { FormField } from "@/components/ui/form-field";
import { Input } from "@/components/ui/input";
import { Pill, StatusDot, Tag } from "@/components/ui/pill";
import { StatePanel } from "@/components/ui/state-panel";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useToast } from "@/components/ui/toast";
import { useAppConfig, useAppInstances } from "@/hooks/useDelivery";
import {
  restartAppInstances,
  scaleAppReplicas,
  type App,
  type Instance,
  type InstanceCluster,
} from "@/lib/delivery";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import type { Environment } from "@/lib/infra";
import { useSession } from "@/lib/session";
import { useFormat } from "@/lib/useFormat";
import { cn } from "@/lib/cn";

/** Runtime deployment module: clusters, pods, resource usage, restart, and scaling. */
export function DeploymentModule({
  app,
  environment,
  clusterNames,
  onOpenPodLogs,
}: {
  app: App;
  environment: Environment | null;
  clusterNames: Map<string, string>;
  onOpenPodLogs: (podName: string, clusterId: string) => void;
}) {
  const { t } = useI18n();
  const format = useFormat();
  const session = useSession();
  const { toast } = useToast();
  const environmentId = environment?.id ?? null;

  const instancesState = useAppInstances(session.config, app.id, environmentId, {});
  const configState = useAppConfig(session.config, app.id, environmentId);

  const [scaleOpen, setScaleOpen] = useState(false);
  const [scaleReplicas, setScaleReplicas] = useState("1");
  const [scaleClusterIds, setScaleClusterIds] = useState<string[]>([]);
  const [scaleFailure, setScaleFailure] = useState<ApiFailure | null>(null);
  const [terminalTarget, setTerminalTarget] = useState<{ target: string; label: string } | null>(null);
  const [busyAction, setBusyAction] = useState<string | null>(null);
  const [actionFailure, setActionFailure] = useState<ApiFailure | null>(null);

  const canRestart = session.can("app.instance.restart");
  const canScale = session.can("app.instance.scale");
  const canReadLogs = session.can("app.logs.read");
  const canPodExec = session.can("infra.cluster.pod_exec");

  const clusters = instancesState.data?.clusters ?? [];

  const summary = useMemo(() => {
    let totalPods = 0;
    let readyPods = 0;
    let totalCpuMilli = 0;
    let totalMemBytes = 0;
    let hasCpu = false;
    let hasMem = false;
    for (const c of clusters) {
      for (const pod of c.pods) {
        totalPods += 1;
        if (pod.ready) readyPods += 1;
        if (pod.metrics && !pod.metrics.stale) {
          if (typeof pod.metrics.cpu_millicores === "number") {
            totalCpuMilli += pod.metrics.cpu_millicores;
            hasCpu = true;
          }
          if (typeof pod.metrics.memory_bytes === "number") {
            totalMemBytes += pod.metrics.memory_bytes;
            hasMem = true;
          }
        }
      }
    }
    return {
      clusterCount: clusters.length,
      totalPods,
      readyPods,
      totalCpuMilli: hasCpu ? totalCpuMilli : null,
      totalMemBytes: hasMem ? totalMemBytes : null,
    };
  }, [clusters]);

  const desiredReplicas = configState.data?.replicas;

  const openScaleDialog = () => {
    setScaleReplicas(String(desiredReplicas ?? Math.max(1, clusters[0]?.pods.length ?? 1)));
    setScaleClusterIds(clusters.map((c) => c.cluster_id));
    setScaleFailure(null);
    setScaleOpen(true);
  };

  const handleRestart = async (clusterId?: string) => {
    if (!environmentId || busyAction) return;
    const key = clusterId ? `restart:${clusterId}` : "restart:all";
    setBusyAction(key);
    setActionFailure(null);
    try {
      await restartAppInstances(
        session.config,
        session.config.workspaceId ?? "",
        app.id,
        environmentId,
        clusterId ? { cluster_ids: [clusterId] } : {},
      );
      toast({ message: t("apps.ops.restartDone") });
      instancesState.reload();
    } catch (error) {
      setActionFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setBusyAction(null);
    }
  };

  const handleScale = async () => {
    if (!environmentId || busyAction) return;
    setBusyAction("scale");
    setScaleFailure(null);
    try {
      const targetClusters =
        clusters.length > 1 && scaleClusterIds.length > 0 && scaleClusterIds.length < clusters.length
          ? scaleClusterIds
          : undefined;
      await scaleAppReplicas(session.config, session.config.workspaceId ?? "", app.id, environmentId, {
        replicas: Math.max(0, Number(scaleReplicas) || 0),
        cluster_ids: targetClusters,
      });
      toast({ message: t("apps.ops.scaleDone") });
      setScaleOpen(false);
      instancesState.reload();
      configState.reload();
    } catch (error) {
      setScaleFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setBusyAction(null);
    }
  };

  if (!environment) {
    return (
      <Card>
        <StatePanel kind="empty" prop="wrench" size="sm" title={t("apps.env.empty.title")} />
      </Card>
    );
  }

  const overallTone: "ok" | "warn" | "err" | "off" =
    clusters.some((c) => Boolean(c.error))
      ? "err"
      : summary.totalPods === 0
        ? "off"
        : summary.readyPods === summary.totalPods
          ? "ok"
          : "warn";

  return (
    <div className="flex flex-col gap-4 animate-rise">
      {/* Runtime summary bar with direct scale and restart actions */}
      <Card>
        <CardContent className="flex flex-wrap items-center justify-between gap-4 py-3.5">
          <div className="flex flex-wrap items-center gap-2.5">
            <StatusDot tone={overallTone} />
            <span className="text-body-lg font-semibold text-ink">
              {t("apps.deployment.podsReady", { ready: summary.readyPods, total: summary.totalPods })}
            </span>
            {summary.clusterCount > 0 ? (
              <Tag>{t("apps.deployment.clustersCount", { count: summary.clusterCount })}</Tag>
            ) : null}
            {typeof desiredReplicas === "number" ? (
              <Tag>{t("apps.deployment.replicasPerCluster", { count: desiredReplicas })}</Tag>
            ) : null}
            {summary.totalCpuMilli !== null ? (
              <span className="inline-flex items-center gap-1 rounded-pill bg-surface-2 px-2 py-0.5 font-mono text-micro text-ink-2">
                <Cpu className="h-3 w-3 text-ink-4" aria-hidden="true" />
                {formatCpu(summary.totalCpuMilli)}
              </span>
            ) : null}
            {summary.totalMemBytes !== null ? (
              <span className="inline-flex items-center gap-1 rounded-pill bg-surface-2 px-2 py-0.5 font-mono text-micro text-ink-2">
                <HardDrive className="h-3 w-3 text-ink-4" aria-hidden="true" />
                {formatBytes(summary.totalMemBytes)}
              </span>
            ) : null}
          </div>

          <div className="flex flex-none items-center gap-2">
            <Button
              size="icon-sm"
              variant="ghost"
              onClick={instancesState.reload}
              disabled={instancesState.loading}
              aria-label={t("common.refresh")}
              title={t("common.refresh")}
            >
              <RefreshCw
                className={cn("h-3.5 w-3.5", instancesState.loading && "animate-spin")}
                aria-hidden="true"
              />
            </Button>
            {canScale ? (
              <Button size="sm" variant="outline" disabled={busyAction !== null} onClick={openScaleDialog}>
                <SlidersHorizontal className="ic h-3.5 w-3.5" aria-hidden="true" />
                {t("apps.ops.scale")}
              </Button>
            ) : null}
            {canRestart ? (
              <Button
                size="sm"
                variant="outline"
                disabled={busyAction !== null || summary.clusterCount === 0}
                onClick={() => void handleRestart()}
              >
                {busyAction === "restart:all" ? (
                  <MosaicSpinner size={14} />
                ) : (
                  <RefreshCw className="ic h-3.5 w-3.5" aria-hidden="true" />
                )}
                {t("apps.ops.restart")}
              </Button>
            ) : null}
          </div>
        </CardContent>
      </Card>

      {app.service_name ? (
        <Card>
          <CardContent className="flex flex-wrap items-center gap-2.5 py-2.5">
            <Pill tone="ok" size="sm">
              <ShieldCheck className="h-3 w-3" aria-hidden="true" />
              {t("apps.registry.isolated")}
            </Pill>
            <Tag className="font-mono">{configState.data?.workload_kind ?? app.workload_kind ?? "deployment"}</Tag>
            <button
              type="button"
              className="inline-flex max-w-full items-center gap-1.5 rounded-sm border border-line bg-surface-2 px-2 py-0.5 font-mono text-micro text-ink hover:border-line-2"
              onClick={() => {
                const port = configState.data?.service_port ?? app.service_port;
                const address = `${app.service_name}:${port}`;
                void copyTextToClipboard(address).then((ok) => {
                  toast(ok ? { message: address } : { message: t("common.copyFailed"), tone: "error" });
                });
              }}
            >
              <span className="truncate">{`${app.service_name}:${configState.data?.service_port ?? app.service_port}`}</span>
              <Copy className="h-3 w-3 flex-none text-ink-4" aria-hidden="true" />
            </button>
            {environment.namespace ? (
              <span className="break-all font-mono text-micro text-ink-3">
                {`${app.service_name}.${environment.namespace}.svc.cluster.local`}
              </span>
            ) : null}
            {(configState.data?.components ?? []).map((comp) => (
              <Tag key={comp.name} className="font-mono">
                {`${app.service_name}-${comp.name}:${comp.service_port}`}
              </Tag>
            ))}
          </CardContent>
        </Card>
      ) : null}

      {instancesState.failure ? <ErrorNotice failure={instancesState.failure} onRetry={instancesState.reload} /> : null}
      {actionFailure ? <ErrorNotice failure={actionFailure} /> : null}

      {instancesState.loading && clusters.length === 0 ? (
        <Card>
          <StatePanel kind="loading" title={t("common.loading")} />
        </Card>
      ) : clusters.length === 0 ? (
        <Card>
          <StatePanel kind="empty" prop="box" size="sm" title={t("apps.deployment.empty")} />
        </Card>
      ) : (
        <div className="flex flex-col gap-3">
          {clusters.map((cluster) => (
            <ClusterCard
              key={cluster.cluster_id}
              cluster={cluster}
              clusterName={cluster.cluster || clusterNames.get(cluster.cluster_id) || cluster.cluster_id}
              canRestart={canRestart}
              canReadLogs={canReadLogs}
              canPodExec={canPodExec}
              restarting={busyAction === `restart:${cluster.cluster_id}`}
              busy={busyAction !== null}
              onRestart={() => void handleRestart(cluster.cluster_id)}
              onOpenPodLogs={(podName) => onOpenPodLogs(podName, cluster.cluster_id)}
              onOpenPodTerminal={(pod) => {
                const container = pod.containers[0]?.name;
                const suffix = container ? `:${container}` : "";
                setTerminalTarget({
                  target: `pod/${cluster.cluster_id}/${cluster.namespace}/${pod.name}${suffix}`,
                  label: `${cluster.namespace}/${pod.name}${suffix}`,
                });
              }}
              formatRelative={(iso) => format.relative(iso)}
            />
          ))}
        </div>
      )}

      {/* Scale replicas dialog */}
      <Dialog
        open={scaleOpen}
        onOpenChange={(next) => {
          setScaleOpen(next);
          if (!next) setScaleFailure(null);
        }}
      >
        <DialogContent className="max-w-[400px]">
          <DialogHeader>
            <DialogTitle>{t("apps.ops.scale")}</DialogTitle>
          </DialogHeader>
          <div className="flex flex-col gap-4 py-1">
            <FormField label={t("apps.config.replicas")} htmlFor="deployment-scale-replicas">
              <Input
                id="deployment-scale-replicas"
                type="number"
                min={0}
                max={100}
                value={scaleReplicas}
                onChange={(e) => setScaleReplicas(e.target.value)}
              />
            </FormField>

            {clusters.length > 1 ? (
              <div className="flex flex-col gap-2">
                <span className="text-mini font-medium text-ink-2">{t("apps.deployment.targetClusters")}</span>
                <div className="flex flex-col gap-1.5 rounded-lg border border-line p-2">
                  {clusters.map((c) => {
                    const checked = scaleClusterIds.includes(c.cluster_id);
                    const name = c.cluster || clusterNames.get(c.cluster_id) || c.cluster_id;
                    return (
                      <label
                        key={c.cluster_id}
                        className="flex cursor-pointer items-center gap-2 rounded-md px-2 py-1.5 text-body hover:bg-surface-2"
                      >
                        <Checkbox
                          checked={checked}
                          onCheckedChange={() =>
                            setScaleClusterIds((cur) =>
                              cur.includes(c.cluster_id)
                                ? cur.filter((id) => id !== c.cluster_id)
                                : [...cur, c.cluster_id],
                            )
                          }
                        />
                        <span className="font-medium text-ink">{name}</span>
                        <span className="ml-auto font-mono text-micro text-ink-4">
                          {c.pods.length} → {Math.max(0, Number(scaleReplicas) || 0)}
                        </span>
                      </label>
                    );
                  })}
                </div>
              </div>
            ) : null}

            {scaleFailure ? <ErrorNotice failure={scaleFailure} /> : null}
          </div>
          <DialogFooter>
            <Button variant="ghost" onClick={() => setScaleOpen(false)}>
              {t("common.cancel")}
            </Button>
            <Button
              variant="primary"
              disabled={busyAction === "scale" || (clusters.length > 1 && scaleClusterIds.length === 0)}
              onClick={() => void handleScale()}
            >
              {busyAction === "scale" ? <MosaicSpinner size={14} /> : null}
              {t("common.confirm")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      {terminalTarget ? (
        <TerminalSheet
          open
          onOpenChange={(next) => (!next ? setTerminalTarget(null) : undefined)}
          target={terminalTarget.target}
          label={terminalTarget.label}
        />
      ) : null}
    </div>
  );
}

function ClusterCard({
  cluster,
  clusterName,
  canRestart,
  canReadLogs,
  canPodExec,
  restarting,
  busy,
  onRestart,
  onOpenPodLogs,
  onOpenPodTerminal,
  formatRelative,
}: {
  cluster: InstanceCluster;
  clusterName: string;
  canRestart: boolean;
  canReadLogs: boolean;
  canPodExec: boolean;
  restarting: boolean;
  busy: boolean;
  onRestart: () => void;
  onOpenPodLogs: (podName: string) => void;
  onOpenPodTerminal: (pod: Instance) => void;
  formatRelative: (iso: string) => string;
}) {
  const { t } = useI18n();
  const total = cluster.pods.length;
  const ready = cluster.pods.filter((p) => p.ready).length;
  const tone: "ok" | "warn" | "err" | "off" = cluster.error
    ? "err"
    : total === 0
      ? "off"
      : ready === total
        ? "ok"
        : "warn";

  return (
    <Card>
      <CardHeader className="flex-row flex-wrap items-center justify-between gap-2 py-3">
        <div className="flex min-w-0 flex-wrap items-center gap-2">
          <StatusDot tone={tone} />
          <Server className="h-4 w-4 flex-none text-ink-4" aria-hidden="true" />
          <CardTitle className="truncate">
            <EntityLink kind="cluster" id={cluster.cluster_id} name={clusterName} />
          </CardTitle>
          {cluster.namespace ? (
            <Tag className="font-mono text-micro">{cluster.namespace}</Tag>
          ) : null}
          <Pill tone={tone === "ok" ? "ok" : tone === "err" ? "err" : tone === "off" ? "neutral" : "warn"} size="sm">
            {ready}/{total}
          </Pill>
        </div>

        {canRestart ? (
          <Button size="sm" variant="ghost" disabled={busy} onClick={onRestart}>
            {restarting ? <MosaicSpinner size={13} /> : <RefreshCw className="ic h-3.5 w-3.5" aria-hidden="true" />}
            {t("apps.ops.restart")}
          </Button>
        ) : null}
      </CardHeader>

      <CardContent className="p-0">
        {cluster.error ? (
          <div className="flex items-center gap-2 border-t border-line-soft bg-err-bg/40 px-4 py-3 text-small text-err">
            <AlertTriangle className="h-4 w-4 flex-none" aria-hidden="true" />
            <span>{cluster.error}</span>
          </div>
        ) : null}

        {cluster.pods.length === 0 ? (
          <div className="border-t border-line-soft px-4 py-6 text-center text-small text-ink-4">
            {t("apps.deployment.noPods")}
          </div>
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t("apps.deployment.col.pod")}</TableHead>
                <TableHead className="w-[140px]">{t("apps.deployment.col.status")}</TableHead>
                <TableHead className="w-[80px]">{t("apps.deployment.col.ready")}</TableHead>
                <TableHead className="w-[80px]">{t("apps.deployment.col.restarts")}</TableHead>
                <TableHead className="w-[170px]">{t("apps.deployment.col.resources")}</TableHead>
                <TableHead className="w-[120px]">{t("apps.deployment.col.age")}</TableHead>
                <TableHead className="w-[150px] text-right" />
              </TableRow>
            </TableHeader>
            <TableBody>
              {cluster.pods.map((pod) => (
                <PodRow
                  key={pod.name}
                  pod={pod}
                  canReadLogs={canReadLogs}
                  canPodExec={canPodExec}
                  onOpenLogs={() => onOpenPodLogs(pod.name)}
                  onOpenTerminal={() => onOpenPodTerminal(pod)}
                  formatRelative={formatRelative}
                />
              ))}
            </TableBody>
          </Table>
        )}
      </CardContent>
    </Card>
  );
}

function PodRow({
  pod,
  canReadLogs,
  canPodExec,
  onOpenLogs,
  onOpenTerminal,
  formatRelative,
}: {
  pod: Instance;
  canReadLogs: boolean;
  canPodExec: boolean;
  onOpenLogs: () => void;
  onOpenTerminal: () => void;
  formatRelative: (iso: string) => string;
}) {
  const { t } = useI18n();
  const readyContainers = pod.containers.length > 0 ? pod.containers.filter((c) => c.ready).length : pod.ready ? 1 : 0;
  const totalContainers = pod.containers.length > 0 ? pod.containers.length : 1;
  const waitingReason = pod.containers.find((c) => c.waiting_reason)?.waiting_reason;
  const tone: "ok" | "warn" | "err" | "run" | "off" = pod.deleting
    ? "warn"
    : pod.ready && pod.phase === "Running"
      ? "ok"
      : pod.phase === "Pending"
        ? "run"
        : pod.phase === "Failed" || Boolean(waitingReason)
          ? "err"
          : "warn";

  const cpu =
    pod.metrics && !pod.metrics.stale && typeof pod.metrics.cpu_millicores === "number"
      ? formatCpu(pod.metrics.cpu_millicores)
      : null;
  const mem =
    pod.metrics && !pod.metrics.stale && typeof pod.metrics.memory_bytes === "number"
      ? formatBytes(pod.metrics.memory_bytes)
      : null;

  return (
    <TableRow className="transition-colors duration-150">
      <TableCell>
        <div className="flex flex-col gap-0.5">
          <span className="font-mono text-small font-medium text-ink">{pod.name}</span>
          {pod.node ? <span className="font-mono text-micro text-ink-4">{pod.node}</span> : null}
        </div>
      </TableCell>
      <TableCell>
        <span className="inline-flex items-center gap-1.5 text-small text-ink-2">
          <StatusDot tone={tone} />
          <span>{waitingReason || pod.phase}</span>
        </span>
      </TableCell>
      <TableCell className="font-mono text-small text-ink-2">
        {readyContainers}/{totalContainers}
      </TableCell>
      <TableCell>
        <span className={cn("font-mono text-small", pod.restarts > 0 ? "font-semibold text-warn" : "text-ink-3")}>
          {pod.restarts}
        </span>
      </TableCell>
      <TableCell className="font-mono text-micro text-ink-3">
        {cpu || mem ? [cpu, mem].filter(Boolean).join(" · ") : "—"}
      </TableCell>
      <TableCell className="text-small text-ink-3">
        {pod.started_at ? formatRelative(pod.started_at) : "—"}
      </TableCell>
      <TableCell className="text-right">
        <div className="inline-flex items-center justify-end gap-1">
          {canReadLogs ? (
            <Button size="sm" variant="ghost" onClick={onOpenLogs}>
              <ScrollText className="ic h-3.5 w-3.5" aria-hidden="true" />
              {t("apps.module.logs")}
            </Button>
          ) : null}
          {canPodExec && !pod.deleting && pod.phase === "Running" ? (
            <Button size="sm" variant="ghost" onClick={onOpenTerminal}>
              <TerminalSquare className="ic h-3.5 w-3.5" aria-hidden="true" />
              {t("terminal.open")}
            </Button>
          ) : null}
        </div>
      </TableCell>
    </TableRow>
  );
}

function formatCpu(millicores: number): string {
  if (millicores >= 1000) return `${(millicores / 1000).toFixed(millicores % 1000 === 0 ? 0 : 2)}C`;
  return `${millicores}m`;
}

function formatBytes(bytes: number): string {
  const mib = bytes / (1024 * 1024);
  if (mib >= 1024) return `${(mib / 1024).toFixed(1)} GiB`;
  return `${Math.round(mib)} MiB`;
}
