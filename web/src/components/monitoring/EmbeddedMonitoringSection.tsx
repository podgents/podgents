import { useCallback, useEffect, useState } from "react";
import { ExternalLink, Pencil, Plus, Trash2 } from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { MetricChart } from "@/components/monitoring/MetricChart";
import { MonitoringConfigSheet } from "@/components/monitoring/MonitoringConfigSheet";
import { SectionCard } from "@/components/shell/ModulePage";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { Modal } from "@/components/ui/modal";
import { StatusDot, Tag } from "@/components/ui/pill";
import { Switch } from "@/components/ui/switch";
import { useToast } from "@/components/ui/toast";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import {
  deleteMonitoringConfig,
  listMonitoringConfigs,
  listMonitoringPlugins,
  queryMonitoringRange,
  updateMonitoringConfig,
  type MonitoringConfig,
  type PluginSchema,
  type QuerySeries,
} from "@/lib/monitoring";
import { navigate } from "@/lib/router";
import { useSession } from "@/lib/session";

/**
 * Shared embedded monitoring workbench for App and Cluster detail views.
 */
export function EmbeddedMonitoringSection({
  scopeKind,
  scopeId,
  scopeName,
  className,
}: {
  scopeKind: "app" | "cluster";
  scopeId: string;
  scopeName: string;
  className?: string;
}) {
  const { t, locale } = useI18n();
  const { config, can } = useSession();
  const { toast } = useToast();
  const ws = config.workspaceId ?? "";
  const canEdit = can("infra.machine.collector.configure");

  const [plugins, setPlugins] = useState<PluginSchema[]>([]);
  const [configs, setConfigs] = useState<MonitoringConfig[]>([]);
  const [cpuSeries, setCpuSeries] = useState<QuerySeries[]>([]);
  const [memSeries, setMemSeries] = useState<QuerySeries[]>([]);
  const [loading, setLoading] = useState(true);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const [sheetOpen, setSheetOpen] = useState(false);
  const [editing, setEditing] = useState<MonitoringConfig | null>(null);
  const [deleting, setDeleting] = useState<MonitoringConfig | null>(null);

  const cpuMetric = scopeKind === "cluster" ? "cluster_cpu_millicores" : "app_cpu_millicores";
  const memMetric = scopeKind === "cluster" ? "cluster_memory_bytes" : "app_memory_bytes";

  const load = useCallback(
    async (signal?: AbortSignal) => {
      if (!ws) return;
      setLoading(true);
      setFailure(null);
      try {
        const now = new Date();
        const from = new Date(now.getTime() - 60 * 60 * 1000).toISOString();
        const to = now.toISOString();
        const [pluginResp, cfgList, cpuRes, memRes] = await Promise.all([
          listMonitoringPlugins(config, ws, signal),
          listMonitoringConfigs(config, ws, { scope_kind: scopeKind, scope_id: scopeId }, signal),
          queryMonitoringRange(config, ws, { metric: cpuMetric, target_kind: scopeKind, target_id: scopeId, from, to }, signal),
          queryMonitoringRange(config, ws, { metric: memMetric, target_kind: scopeKind, target_id: scopeId, from, to }, signal),
        ]);
        if (signal?.aborted) return;
        setPlugins(pluginResp.plugins ?? []);
        setConfigs(cfgList ?? []);
        setCpuSeries(cpuRes.series ?? []);
        setMemSeries(memRes.series ?? []);
      } catch (err) {
        if (!signal?.aborted && err instanceof ApiFailure) setFailure(err);
      } finally {
        if (!signal?.aborted) setLoading(false);
      }
    },
    [config, ws, scopeKind, scopeId, cpuMetric, memMetric],
  );

  useEffect(() => {
    const controller = new AbortController();
    void load(controller.signal);
    return () => controller.abort();
  }, [load]);

  const pluginLabel = (id: string) => {
    const found = plugins.find((p) => p.id === id);
    return found ? found.name[locale] ?? found.name.en ?? id : id;
  };

  const toggleEnabled = async (item: MonitoringConfig, nextEnabled: boolean) => {
    try {
      const updated = await updateMonitoringConfig(config, ws, item.id, {
        name: item.name,
        scope_kind: item.scope_kind,
        scope_id: item.scope_id,
        plugin: item.plugin,
        mode: item.mode,
        enabled: nextEnabled,
        interval_seconds: item.interval_seconds,
        labels: item.labels,
        form_values: item.form_values,
        raw_toml: item.raw_toml,
      });
      setConfigs((prev) => prev.map((c) => (c.id === updated.id ? updated : c)));
      toast({ message: t("monitoring.configs.saved") });
    } catch (err) {
      if (err instanceof ApiFailure) setFailure(err);
    }
  };

  const confirmDelete = async () => {
    if (!deleting) return;
    try {
      await deleteMonitoringConfig(config, ws, deleting.id);
      setConfigs((prev) => prev.filter((c) => c.id !== deleting.id));
      setDeleting(null);
      toast({ message: t("monitoring.configs.deleted") });
    } catch (err) {
      if (err instanceof ApiFailure) setFailure(err);
    }
  };

  return (
    <div className={className ?? "flex flex-col gap-4"}>
      {failure ? <ErrorNotice failure={failure} onRetry={() => void load()} /> : null}

      <div className="grid grid-cols-1 gap-4 desk:grid-cols-2">
        <MetricChart
          title={scopeKind === "cluster" ? t("monitoring.chart.clusterCpu") : t("monitoring.chart.containerCpu")}
          series={cpuSeries}
          unit="millicores"
          loading={loading}
          height={160}
        />
        <MetricChart
          title={scopeKind === "cluster" ? t("monitoring.chart.clusterMem") : t("monitoring.chart.containerMem")}
          series={memSeries}
          unit="bytes"
          loading={loading}
          height={160}
        />
      </div>

      <SectionCard
        title={t("monitoring.configs.title")}
        count={configs.length}
        bodyClassName="p-0"
        action={
          <div className="flex flex-wrap items-center gap-2">
            <Button size="sm" variant="ghost" onClick={() => navigate("monitoring/configs")}>
              <ExternalLink className="ic" aria-hidden="true" />
              {t("monitoring.openFull")}
            </Button>
            {canEdit ? (
              <Button
                size="sm"
                variant="primary"
                onClick={() => {
                  setEditing(null);
                  setSheetOpen(true);
                }}
              >
                <Plus className="ic" aria-hidden="true" />
                {t("monitoring.configs.add")}
              </Button>
            ) : null}
          </div>
        }
      >
        {loading ? (
          <div className="flex justify-center py-8">
            <MosaicSpinner size={18} />
          </div>
        ) : configs.length === 0 ? (
          <p className="m-0 px-[18px] py-5 text-small text-ink-4">{t("monitoring.configs.empty")}</p>
        ) : (
          <div className="flex flex-col">
            {configs.map((item) => (
              <div
                key={item.id}
                className="flex flex-wrap items-center justify-between gap-3 border-b border-line-soft px-[18px] py-3 last:border-b-0 transition-colors hover:bg-surface-2/60"
              >
                <div className="flex min-w-0 items-center gap-2.5">
                  <StatusDot tone={item.enabled ? "ok" : "off"} />
                  <span className="truncate text-body font-medium text-ink">{item.name}</span>
                  <Tag>{pluginLabel(item.plugin)}</Tag>
                  <Tag className="font-mono">{item.interval_seconds}s</Tag>
                </div>

                {canEdit ? (
                  <div className="flex items-center gap-2">
                    <Switch
                      checked={item.enabled}
                      onCheckedChange={(checked) => void toggleEnabled(item, checked)}
                      aria-label={item.name}
                    />
                    <Button
                      size="icon"
                      variant="ghost"
                      aria-label={t("monitoring.configs.edit")}
                      onClick={() => {
                        setEditing(item);
                        setSheetOpen(true);
                      }}
                    >
                      <Pencil className="ic" aria-hidden="true" />
                    </Button>
                    <Button
                      size="icon"
                      variant="ghost"
                      aria-label={t("common.delete")}
                      onClick={() => setDeleting(item)}
                    >
                      <Trash2 className="ic" aria-hidden="true" />
                    </Button>
                  </div>
                ) : null}
              </div>
            ))}
          </div>
        )}
      </SectionCard>

      <MonitoringConfigSheet
        open={sheetOpen}
        plugins={plugins}
        editing={editing}
        lockedScope={{ kind: scopeKind, id: scopeId, name: scopeName }}
        onClose={() => {
          setSheetOpen(false);
          setEditing(null);
        }}
        onSaved={() => void load()}
      />

      <Modal
        open={deleting !== null}
        onClose={() => setDeleting(null)}
        parent={scopeName}
        title={t("monitoring.configs.deleteConfirm", { name: deleting?.name ?? "" })}
        footer={
          <>
            <Button onClick={() => setDeleting(null)}>{t("common.cancel")}</Button>
            <Button variant="danger" onClick={() => void confirmDelete()}>
              {t("common.delete")}
            </Button>
          </>
        }
      >
        <div className="text-small text-ink-3">{deleting ? pluginLabel(deleting.plugin) : ""}</div>
      </Modal>
    </div>
  );
}
