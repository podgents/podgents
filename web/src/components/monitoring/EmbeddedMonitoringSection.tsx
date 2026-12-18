import { ExternalLink, Plus } from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { MetricChart } from "@/components/monitoring/MetricChart";
import { MonitoringConfigSheet } from "@/components/monitoring/MonitoringConfigSheet";
import { CollectorConfigRow, DeleteConfirmModal, getPluginLabel, SpinnerBox, useAbortableData, useCollectorActions } from "@/components/monitoring/monitoringShared";
import { SectionCard } from "@/components/shell/ModulePage";
import { Button } from "@/components/ui/button";
import { useI18n } from "@/lib/i18n";
import { listMonitoringConfigs, listMonitoringPlugins, queryMonitoringRange, type MonitoringConfig, type PluginSchema, type QuerySeries } from "@/lib/monitoring";
import { navigate } from "@/lib/router";
import { useSession } from "@/lib/session";

const EMPTY = { plugins: [] as PluginSchema[], configs: [] as MonitoringConfig[], cpu: [] as QuerySeries[], mem: [] as QuerySeries[] };

/** Shared embedded monitoring workbench for App and Cluster detail views. */
export function EmbeddedMonitoringSection({ scopeKind, scopeId, scopeName, className }: {
  scopeKind: "app" | "cluster"; scopeId: string; scopeName: string; className?: string;
}) {
  const { t, locale } = useI18n();
  const { config, can } = useSession();
  const ws = config.workspaceId ?? "";
  const canEdit = can("infra.machine.collector.configure");
  const isCluster = scopeKind === "cluster";

  const { data, setData, loading, failure, setFailure, retry } = useAbortableData(EMPTY, async (signal) => {
    const now = new Date();
    const base = { target_kind: scopeKind, target_id: scopeId, from: new Date(now.getTime() - 3_600_000).toISOString(), to: now.toISOString() };
    const [pluginResp, cfgList, cpuRes, memRes] = await Promise.all([
      listMonitoringPlugins(config, ws, signal), listMonitoringConfigs(config, ws, { scope_kind: scopeKind, scope_id: scopeId }, signal),
      queryMonitoringRange(config, ws, { metric: isCluster ? "cluster_cpu_millicores" : "app_cpu_millicores", ...base }, signal),
      queryMonitoringRange(config, ws, { metric: isCluster ? "cluster_memory_bytes" : "app_memory_bytes", ...base }, signal),
    ]);
    return { plugins: pluginResp.plugins ?? [], configs: cfgList ?? [], cpu: cpuRes.series ?? [], mem: memRes.series ?? [] };
  }, Boolean(ws), `${ws}:${scopeKind}:${scopeId}`);

  const actions = useCollectorActions(config, ws, (fn) => setData((p) => ({ ...p, configs: fn(p.configs) })), setFailure);
  const labelOf = (id: string) => getPluginLabel(data.plugins, id, locale);

  return (
    <div className={className ?? "flex flex-col gap-4"}>
      {failure ? <ErrorNotice failure={failure} onRetry={retry} /> : null}
      <div className="grid grid-cols-1 gap-4 desk:grid-cols-2">
        <MetricChart title={t(isCluster ? "monitoring.chart.clusterCpu" : "monitoring.chart.containerCpu")} series={data.cpu} unit="millicores" loading={loading} height={160} />
        <MetricChart title={t(isCluster ? "monitoring.chart.clusterMem" : "monitoring.chart.containerMem")} series={data.mem} unit="bytes" loading={loading} height={160} />
      </div>
      <SectionCard
        title={t("monitoring.configs.title")} count={data.configs.length} bodyClassName="p-0"
        action={<div className="flex flex-wrap items-center gap-2"><Button size="sm" variant="ghost" onClick={() => navigate("monitoring/configs")}><ExternalLink className="ic" aria-hidden="true" />{t("monitoring.openFull")}</Button>{canEdit ? <Button size="sm" variant="primary" onClick={() => actions.openEditor(null)}><Plus className="ic" aria-hidden="true" />{t("monitoring.configs.add")}</Button> : null}</div>}
      >
        {loading ? <SpinnerBox size={18} className="py-8" />
          : data.configs.length === 0 ? <p className="m-0 px-[18px] py-5 text-small text-ink-4">{t("monitoring.configs.empty")}</p>
          : <div className="flex flex-col">{data.configs.map((item) => <CollectorConfigRow key={item.id} item={item} pluginName={labelOf(item.plugin)} canEdit={canEdit} onToggle={(c) => void actions.toggleEnabled(item, c)} onEdit={() => actions.openEditor(item)} onDelete={() => actions.setDeleting(item)} />)}</div>}
      </SectionCard>
      <MonitoringConfigSheet open={actions.sheetOpen} plugins={data.plugins} editing={actions.editing} lockedScope={{ kind: scopeKind, id: scopeId, name: scopeName }} onClose={actions.closeEditor} onSaved={retry} />
      <DeleteConfirmModal open={actions.deleting !== null} parent={scopeName} title={t("monitoring.configs.deleteConfirm", { name: actions.deleting?.name ?? "" })} detail={actions.deleting ? labelOf(actions.deleting.plugin) : ""} onClose={() => actions.setDeleting(null)} onConfirm={() => void actions.confirmDelete()} />
    </div>
  );
}
