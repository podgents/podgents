import { useEffect, useMemo, useState } from "react";
import { Boxes, HardDrive, KeyRound, Link2, Pencil, Plus, Trash2 } from "lucide-react";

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
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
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
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useDeliveryConnections, useEnvironmentServices } from "@/hooks/useDelivery";
import type { Connection } from "@/lib/identity";
import type {
  ClusterTopology,
  ComponentConfig,
  PodAntiAffinityMode,
  PodManagementPolicy,
  SecretWrite,
  ServiceLink,
  ServicePort,
  VolumeClaim,
  WorkloadKind,
} from "@/lib/delivery";
import { useI18n } from "@/lib/i18n";
import { useSession } from "@/lib/session";

export interface TopologyDraft {
  workloadKind: WorkloadKind;
  ports: ServicePort[];
  cluster: ClusterTopology;
  volumes: VolumeClaim[];
  components: ComponentConfig[];
  serviceLinks: ServiceLink[];
}

/** Cluster, StatefulSet PVC storage, service links, and multi-component topology controls. */
export function TopologyConfigSection({
  appId,
  environmentId,
  canEdit,
  draft,
  onChange,
}: {
  appId: string;
  environmentId: string | null;
  canEdit: boolean;
  draft: TopologyDraft;
  onChange: (next: TopologyDraft) => void;
}) {
  const { t } = useI18n();
  const session = useSession();
  const registryState = useEnvironmentServices(session.config, environmentId, Boolean(environmentId));
  const connectionsState = useDeliveryConnections(session.config);
  const registryConnections = useMemo(
    () => (connectionsState.data ?? []).filter((c) => c.kind === "registry"),
    [connectionsState.data],
  );
  const envServices = useMemo(
    () => (registryState.data?.services ?? []).filter((svc) => svc.app_id !== appId),
    [registryState.data?.services, appId],
  );

  const [linkDialogOpen, setLinkDialogOpen] = useState(false);
  const [selectedServiceKey, setSelectedServiceKey] = useState("");
  const [linkAlias, setLinkAlias] = useState("");

  const [componentEditor, setComponentEditor] = useState<{ index: number | null; value: ComponentConfig } | null>(null);

  const isStateful = draft.workloadKind === "statefulset";
  const cluster = draft.cluster ?? {};
  const hpaEnabled = !isStateful && Boolean(cluster.autoscaling?.enabled);

  const patchCluster = (patch: Partial<ClusterTopology>) => {
    onChange({
      ...draft,
      cluster: { ...cluster, ...patch },
    });
  };

  const switchWorkloadKind = (nextKind: WorkloadKind) => {
    const nextCluster: ClusterTopology = {
      ...cluster,
      headless_service: nextKind === "statefulset" ? true : Boolean(cluster.headless_service),
      autoscaling: nextKind === "statefulset" ? undefined : cluster.autoscaling,
    };
    onChange({
      ...draft,
      workloadKind: nextKind,
      cluster: nextCluster,
      volumes: nextKind === "statefulset" ? draft.volumes : [],
    });
  };

  const addVolume = () => {
    onChange({
      ...draft,
      volumes: [
        ...draft.volumes,
        { name: `data-${draft.volumes.length + 1}`, mount_path: "/data", size: "10Gi", access_mode: "ReadWriteOnce" },
      ],
    });
  };

  const addPort = () => {
    onChange({
      ...draft,
      ports: [...draft.ports, { name: `port-${draft.ports.length + 1}`, port: 9090, protocol: "TCP" }],
    });
  };

  const openLinkDialog = () => {
    const first = envServices[0];
    setSelectedServiceKey(first ? `${first.app_id}:${first.component_name ?? ""}` : "");
    setLinkAlias("");
    setLinkDialogOpen(true);
  };

  const confirmLink = () => {
    if (!selectedServiceKey) return;
    const [targetAppId, componentName] = selectedServiceKey.split(":");
    if (!targetAppId) return;
    const duplicate = draft.serviceLinks.some(
      (item) => item.app_id === targetAppId && (item.component_name ?? "") === (componentName ?? ""),
    );
    if (!duplicate) {
      onChange({
        ...draft,
        serviceLinks: [
          ...draft.serviceLinks,
          {
            app_id: targetAppId,
            component_name: componentName || undefined,
            alias: linkAlias.trim() || undefined,
          },
        ],
      });
    }
    setLinkDialogOpen(false);
  };

  const serviceByLink = (link: ServiceLink) =>
    envServices.find((s) => s.app_id === link.app_id && (s.component_name ?? "") === (link.component_name ?? ""));

  return (
    <>
      <Card>
        <CardHeader>
          <CardTitle>{t("apps.config.clusterTopology")}</CardTitle>
        </CardHeader>
        <CardContent className="flex flex-col gap-5">
          <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
            <FormField label={t("apps.form.workloadKind")} htmlFor="cfg-workload-kind">
              <Select
                value={draft.workloadKind}
                disabled={!canEdit}
                onValueChange={(v) => switchWorkloadKind(v as WorkloadKind)}
              >
                <SelectTrigger id="cfg-workload-kind">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    <SelectItem value="deployment">{t("apps.workload.deployment")}</SelectItem>
                    <SelectItem value="statefulset">{t("apps.workload.statefulset")}</SelectItem>
                  </SelectGroup>
                </SelectContent>
              </Select>
            </FormField>

            <FormField label={t("apps.config.antiAffinity")} htmlFor="cfg-anti-affinity">
              <Select
                value={cluster.pod_anti_affinity ?? "none"}
                disabled={!canEdit}
                onValueChange={(v) => patchCluster({ pod_anti_affinity: v as PodAntiAffinityMode })}
              >
                <SelectTrigger id="cfg-anti-affinity">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    <SelectItem value="none">{t("apps.config.antiAffinity.none")}</SelectItem>
                    <SelectItem value="preferred">{t("apps.config.antiAffinity.preferred")}</SelectItem>
                    <SelectItem value="required">{t("apps.config.antiAffinity.required")}</SelectItem>
                  </SelectGroup>
                </SelectContent>
              </Select>
            </FormField>

            <FormField label={t("apps.config.minAvailable")} htmlFor="cfg-pdb">
              <Input
                id="cfg-pdb"
                disabled={!canEdit}
                placeholder="1"
                value={cluster.min_available ?? ""}
                onChange={(e) => patchCluster({ min_available: e.target.value })}
              />
            </FormField>

            {isStateful ? (
              <FormField label={t("apps.config.podManagementPolicy")} htmlFor="cfg-pod-mgmt">
                <Select
                  value={cluster.pod_management_policy ?? "OrderedReady"}
                  disabled={!canEdit}
                  onValueChange={(v) => patchCluster({ pod_management_policy: v as PodManagementPolicy })}
                >
                  <SelectTrigger id="cfg-pod-mgmt">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectGroup>
                      <SelectItem value="OrderedReady">{t("apps.config.podManagement.OrderedReady")}</SelectItem>
                      <SelectItem value="Parallel">{t("apps.config.podManagement.Parallel")}</SelectItem>
                    </SelectGroup>
                  </SelectContent>
                </Select>
              </FormField>
            ) : null}

            <div className="flex items-center justify-between rounded-md border border-line bg-surface-2/40 px-3 py-2">
              <span className="text-mini font-medium text-ink-2">{t("apps.config.headlessService")}</span>
              <Switch
                checked={isStateful || Boolean(cluster.headless_service)}
                disabled={!canEdit || isStateful}
                aria-label={t("apps.config.headlessService")}
                onCheckedChange={(checked) => patchCluster({ headless_service: checked })}
              />
            </div>

            {!isStateful ? (
              <div className="flex items-center justify-between rounded-md border border-line bg-surface-2/40 px-3 py-2">
                <span className="text-mini font-medium text-ink-2">{t("apps.config.autoscaling")}</span>
                <Switch
                  checked={hpaEnabled}
                  disabled={!canEdit}
                  aria-label={t("apps.config.autoscaling")}
                  onCheckedChange={(enabled) =>
                    patchCluster({
                      autoscaling: enabled
                        ? { enabled: true, min_replicas: 2, max_replicas: 5, target_cpu_utilization: 75 }
                        : undefined,
                    })
                  }
                />
              </div>
            ) : null}
          </div>

          {hpaEnabled ? (
            <div className="grid gap-4 rounded-lg border border-line bg-surface-2/30 p-3.5 sm:grid-cols-3">
              <FormField label={t("apps.config.minReplicas")} htmlFor="cfg-hpa-min">
                <Input
                  id="cfg-hpa-min"
                  type="number"
                  min={1}
                  disabled={!canEdit}
                  value={String(cluster.autoscaling?.min_replicas ?? 2)}
                  onChange={(e) =>
                    patchCluster({
                      autoscaling: {
                        enabled: true,
                        min_replicas: Math.max(1, Number(e.target.value) || 1),
                        max_replicas: cluster.autoscaling?.max_replicas ?? 5,
                        target_cpu_utilization: cluster.autoscaling?.target_cpu_utilization ?? 75,
                      },
                    })
                  }
                />
              </FormField>
              <FormField label={t("apps.config.maxReplicas")} htmlFor="cfg-hpa-max">
                <Input
                  id="cfg-hpa-max"
                  type="number"
                  min={1}
                  disabled={!canEdit}
                  value={String(cluster.autoscaling?.max_replicas ?? 5)}
                  onChange={(e) =>
                    patchCluster({
                      autoscaling: {
                        enabled: true,
                        min_replicas: cluster.autoscaling?.min_replicas ?? 2,
                        max_replicas: Math.max(1, Number(e.target.value) || 2),
                        target_cpu_utilization: cluster.autoscaling?.target_cpu_utilization ?? 75,
                      },
                    })
                  }
                />
              </FormField>
              <FormField label={t("apps.config.targetCpu")} htmlFor="cfg-hpa-cpu">
                <Input
                  id="cfg-hpa-cpu"
                  type="number"
                  min={1}
                  max={100}
                  disabled={!canEdit}
                  value={String(cluster.autoscaling?.target_cpu_utilization ?? 75)}
                  onChange={(e) =>
                    patchCluster({
                      autoscaling: {
                        enabled: true,
                        min_replicas: cluster.autoscaling?.min_replicas ?? 2,
                        max_replicas: cluster.autoscaling?.max_replicas ?? 5,
                        target_cpu_utilization: Math.min(100, Math.max(1, Number(e.target.value) || 75)),
                      },
                    })
                  }
                />
              </FormField>
            </div>
          ) : null}

          {isStateful ? (
            <div className="flex flex-col gap-2.5 border-t border-line pt-4">
              <div className="flex items-center justify-between">
                <span className="inline-flex items-center gap-1.5 text-mini font-medium text-ink">
                  <HardDrive className="h-3.5 w-3.5 text-ink-3" aria-hidden="true" />
                  {t("apps.config.volumes")}
                </span>
                {canEdit ? (
                  <Button size="sm" variant="outline" onClick={addVolume}>
                    <Plus className="ic h-3.5 w-3.5" aria-hidden="true" />
                    {t("apps.config.addVolume")}
                  </Button>
                ) : null}
              </div>
              {draft.volumes.length > 0 ? (
                <div className="flex flex-col gap-2">
                  <div className="hidden gap-2 text-micro text-ink-4 sm:grid sm:grid-cols-[1fr_1.3fr_84px_1fr_152px_auto]">
                    <span>{t("apps.config.volumeName")}</span>
                    <span>{t("apps.config.mountPath")}</span>
                    <span>{t("apps.config.volumeSize")}</span>
                    <span>{t("apps.config.storageClass")}</span>
                    <span>{t("apps.config.accessMode")}</span>
                    <span className="w-6" />
                  </div>
                  {draft.volumes.map((vol, idx) => (
                    <div key={idx} className="grid items-center gap-2 sm:grid-cols-[1fr_1.3fr_84px_1fr_152px_auto]">
                      <Input
                        value={vol.name}
                        disabled={!canEdit}
                        placeholder={t("apps.config.volumeName")}
                        className="h-8 font-mono text-mini"
                        onChange={(e) => {
                          const next = [...draft.volumes];
                          next[idx] = { ...vol, name: e.target.value };
                          onChange({ ...draft, volumes: next });
                        }}
                      />
                      <Input
                        value={vol.mount_path}
                        disabled={!canEdit}
                        placeholder="/var/lib/postgresql/data"
                        className="h-8 font-mono text-mini"
                        onChange={(e) => {
                          const next = [...draft.volumes];
                          next[idx] = { ...vol, mount_path: e.target.value };
                          onChange({ ...draft, volumes: next });
                        }}
                      />
                      <Input
                        value={vol.size}
                        disabled={!canEdit}
                        placeholder="10Gi"
                        className="h-8 font-mono text-mini"
                        onChange={(e) => {
                          const next = [...draft.volumes];
                          next[idx] = { ...vol, size: e.target.value };
                          onChange({ ...draft, volumes: next });
                        }}
                      />
                      <Input
                        value={vol.storage_class ?? ""}
                        disabled={!canEdit}
                        placeholder={t("apps.config.storageClassDefault")}
                        className="h-8 font-mono text-mini"
                        onChange={(e) => {
                          const next = [...draft.volumes];
                          next[idx] = { ...vol, storage_class: e.target.value };
                          onChange({ ...draft, volumes: next });
                        }}
                      />
                      <Select
                        value={vol.access_mode ?? "ReadWriteOnce"}
                        disabled={!canEdit}
                        onValueChange={(v) => {
                          const next = [...draft.volumes];
                          next[idx] = { ...vol, access_mode: v as VolumeClaim["access_mode"] };
                          onChange({ ...draft, volumes: next });
                        }}
                      >
                        <SelectTrigger className="h-8 font-mono text-micro">
                          <SelectValue />
                        </SelectTrigger>
                        <SelectContent>
                          <SelectGroup>
                            <SelectItem value="ReadWriteOnce">ReadWriteOnce</SelectItem>
                            <SelectItem value="ReadWriteMany">ReadWriteMany</SelectItem>
                            <SelectItem value="ReadOnlyMany">ReadOnlyMany</SelectItem>
                          </SelectGroup>
                        </SelectContent>
                      </Select>
                      {canEdit ? (
                        <Button
                          size="icon-xs"
                          variant="ghost"
                          className="text-ink-4 hover:text-err"
                          onClick={() => onChange({ ...draft, volumes: draft.volumes.filter((_, i) => i !== idx) })}
                          aria-label={t("common.delete")}
                        >
                          <Trash2 className="h-3.5 w-3.5" aria-hidden="true" />
                        </Button>
                      ) : null}
                    </div>
                  ))}
                </div>
              ) : null}
            </div>
          ) : null}

          <div className="flex flex-col gap-2.5 border-t border-line pt-4">
            <div className="flex items-center justify-between">
              <span className="text-mini font-medium text-ink">{t("apps.config.extraPorts")}</span>
              {canEdit ? (
                <Button size="sm" variant="outline" onClick={addPort}>
                  <Plus className="ic h-3.5 w-3.5" aria-hidden="true" />
                  {t("apps.config.addPort")}
                </Button>
              ) : null}
            </div>
            {draft.ports.length > 0 ? (
              <div className="flex flex-col gap-2">
                {draft.ports.map((p, idx) => (
                  <div key={idx} className="grid items-center gap-2 sm:grid-cols-[1fr_110px_100px_auto]">
                    <Input
                      value={p.name}
                      disabled={!canEdit}
                      placeholder={t("apps.config.portName")}
                      className="h-8 font-mono text-mini"
                      onChange={(e) => {
                        const next = [...draft.ports];
                        next[idx] = { ...p, name: e.target.value };
                        onChange({ ...draft, ports: next });
                      }}
                    />
                    <Input
                      type="number"
                      min={1}
                      max={65535}
                      value={String(p.port)}
                      disabled={!canEdit}
                      className="h-8 font-mono text-mini"
                      onChange={(e) => {
                        const next = [...draft.ports];
                        next[idx] = { ...p, port: Number(e.target.value) || 8080 };
                        onChange({ ...draft, ports: next });
                      }}
                    />
                    <Select
                      value={p.protocol ?? "TCP"}
                      disabled={!canEdit}
                      onValueChange={(v) => {
                        const next = [...draft.ports];
                        next[idx] = { ...p, protocol: v as "TCP" | "UDP" };
                        onChange({ ...draft, ports: next });
                      }}
                    >
                      <SelectTrigger className="h-8">
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectGroup>
                          <SelectItem value="TCP">TCP</SelectItem>
                          <SelectItem value="UDP">UDP</SelectItem>
                        </SelectGroup>
                      </SelectContent>
                    </Select>
                    {canEdit ? (
                      <Button
                        size="icon-xs"
                        variant="ghost"
                        className="text-ink-4 hover:text-err"
                        onClick={() => onChange({ ...draft, ports: draft.ports.filter((_, i) => i !== idx) })}
                        aria-label={t("common.delete")}
                      >
                        <Trash2 className="h-3.5 w-3.5" aria-hidden="true" />
                      </Button>
                    ) : null}
                  </div>
                ))}
              </div>
            ) : null}
          </div>
        </CardContent>
      </Card>

      <div className="grid gap-4 lg:grid-cols-2">
        <Card>
          <CardHeader className="flex-row items-center justify-between gap-2">
            <div className="flex items-center gap-2">
              <Link2 className="h-4 w-4 text-ink-3" aria-hidden="true" />
              <CardTitle>{t("apps.config.serviceLinks")}</CardTitle>
            </div>
            {canEdit ? (
              <Button size="sm" variant="outline" onClick={openLinkDialog}>
                <Plus className="ic h-3.5 w-3.5" aria-hidden="true" />
                {t("apps.config.addServiceLink")}
              </Button>
            ) : null}
          </CardHeader>
          <CardContent>
            {draft.serviceLinks.length === 0 ? (
              <span className="text-small text-ink-3">—</span>
            ) : (
              <div className="flex flex-wrap gap-2">
                {draft.serviceLinks.map((link, idx) => {
                  const svc = serviceByLink(link);
                  const label = svc?.service_name ?? link.component_name ?? link.app_id.slice(0, 8);
                  return (
                    <Pill key={`${link.app_id}:${link.component_name ?? ""}`} tone="neutral" size="default" className="gap-2 pr-1.5">
                      <StatusDot tone={svc?.state === "ready" ? "ok" : "warn"} />
                      <EntityLink kind="app" id={link.app_id} name={label} className="font-mono" />
                      {link.alias ? <Tag className="font-mono">{link.alias}</Tag> : null}
                      {canEdit ? (
                        <button
                          type="button"
                          className="rounded-xs p-0.5 text-ink-4 hover:text-err"
                          aria-label={t("common.delete")}
                          onClick={() =>
                            onChange({
                              ...draft,
                              serviceLinks: draft.serviceLinks.filter((_, i) => i !== idx),
                            })
                          }
                        >
                          <Trash2 className="h-3 w-3" aria-hidden="true" />
                        </button>
                      ) : null}
                    </Pill>
                  );
                })}
              </div>
            )}
          </CardContent>
        </Card>

        <Card>
          <CardHeader className="flex-row items-center justify-between gap-2">
            <div className="flex items-center gap-2">
              <Boxes className="h-4 w-4 text-ink-3" aria-hidden="true" />
              <CardTitle>{t("apps.config.components")}</CardTitle>
            </div>
            {canEdit ? (
              <Button
                size="sm"
                variant="outline"
                onClick={() =>
                  setComponentEditor({
                    index: null,
                    value: {
                      name: "",
                      workload_kind: "deployment",
                      service_port: 8080,
                      replicas: 1,
                      cluster: { pod_anti_affinity: "none" },
                      volumes: [],
                    },
                  })
                }
              >
                <Plus className="ic h-3.5 w-3.5" aria-hidden="true" />
                {t("apps.config.addComponent")}
              </Button>
            ) : null}
          </CardHeader>
          <CardContent className={draft.components.length > 0 ? "p-0" : undefined}>
            {draft.components.length === 0 ? (
              <span className="text-small text-ink-3">{t("apps.config.noComponents")}</span>
            ) : (
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead className="pl-5">{t("apps.config.componentName")}</TableHead>
                    <TableHead>{t("apps.form.workloadKind")}</TableHead>
                    <TableHead className="text-right">{t("apps.registry.ports")}</TableHead>
                    <TableHead className="text-right">{t("apps.config.componentReplicas")}</TableHead>
                    {canEdit ? <TableHead className="w-[72px] pr-4" /> : null}
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {draft.components.map((comp, idx) => {
                    const secretCount = buildVarRows(comp.env, comp.secrets, comp.secret_ops).filter((r) => r.sensitive).length;
                    const probeType =
                      comp.health_check?.type ??
                      (comp.health_check?.path
                        ? "http"
                        : comp.health_check?.command?.length
                          ? "exec"
                          : comp.health_check?.port
                            ? "tcp"
                            : "");
                    return (
                      <TableRow key={idx}>
                        <TableCell className="pl-5">
                          <div className="flex flex-wrap items-center gap-1.5">
                            <span className="font-mono text-mini font-medium text-ink">{comp.name}</span>
                            {probeType ? <Tag className="font-mono">{probeType}</Tag> : null}
                            {secretCount > 0 ? (
                              <Tag className="inline-flex items-center gap-1 font-mono">
                                <KeyRound className="h-2.5 w-2.5" aria-hidden="true" />
                                {secretCount}
                              </Tag>
                            ) : null}
                          </div>
                        </TableCell>
                        <TableCell>
                          <Tag className="font-mono">{comp.workload_kind}</Tag>
                        </TableCell>
                        <TableCell className="text-right font-mono text-mini">{comp.service_port}</TableCell>
                        <TableCell className="text-right font-mono text-mini">{comp.replicas}x</TableCell>
                        {canEdit ? (
                          <TableCell className="pr-4 text-right">
                            <div className="inline-flex items-center gap-1">
                              <Button
                                size="icon-xs"
                                variant="ghost"
                                aria-label={t("common.edit")}
                                onClick={() => setComponentEditor({ index: idx, value: { ...comp } })}
                              >
                                <Pencil className="h-3.5 w-3.5" aria-hidden="true" />
                              </Button>
                              <Button
                                size="icon-xs"
                                variant="ghost"
                                className="text-ink-4 hover:text-err"
                                aria-label={t("common.delete")}
                                onClick={() =>
                                  onChange({
                                    ...draft,
                                    components: draft.components.filter((_, i) => i !== idx),
                                  })
                                }
                              >
                                <Trash2 className="h-3.5 w-3.5" aria-hidden="true" />
                              </Button>
                            </div>
                          </TableCell>
                        ) : null}
                      </TableRow>
                    );
                  })}
                </TableBody>
              </Table>
            )}
          </CardContent>
        </Card>
      </div>

      <Dialog open={linkDialogOpen} onOpenChange={setLinkDialogOpen}>
        <DialogContent className="max-w-[420px]">
          <DialogHeader>
            <DialogTitle>{t("apps.config.addServiceLink")}</DialogTitle>
          </DialogHeader>
          <div className="flex flex-col gap-3 py-1">
            {envServices.length === 0 ? (
              <span className="text-small text-ink-3">{t("apps.config.noOtherServices")}</span>
            ) : (
              <>
                <FormField label={t("apps.registry.service")} htmlFor="link-svc-select">
                  <Select value={selectedServiceKey} onValueChange={setSelectedServiceKey}>
                    <SelectTrigger id="link-svc-select">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectGroup>
                        {envServices.map((svc) => {
                          const key = `${svc.app_id}:${svc.component_name ?? ""}`;
                          return (
                            <SelectItem key={key} value={key}>
                              <span className="font-mono">{svc.service_name}</span>
                            </SelectItem>
                          );
                        })}
                      </SelectGroup>
                    </SelectContent>
                  </Select>
                </FormField>
                <FormField label={t("apps.config.serviceLinkAlias")} htmlFor="link-alias-input">
                  <Input
                    id="link-alias-input"
                    value={linkAlias}
                    placeholder="PRIMARY_DB"
                    spellCheck={false}
                    className="font-mono text-mini"
                    onChange={(e) => setLinkAlias(e.target.value)}
                  />
                </FormField>
              </>
            )}
          </div>
          <DialogFooter className="border-t border-line-soft pt-3">
            <Button variant="ghost" onClick={() => setLinkDialogOpen(false)}>
              {t("common.cancel")}
            </Button>
            {envServices.length > 0 ? (
              <Button variant="primary" onClick={confirmLink}>
                {t("common.confirm")}
              </Button>
            ) : null}
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <ComponentEditorDialog
        editor={componentEditor}
        registryConnections={registryConnections}
        onClose={() => setComponentEditor(null)}
        onSave={(saved) => {
          if (!componentEditor) return;
          const next = [...draft.components];
          if (componentEditor.index === null) {
            next.push(saved);
          } else {
            next[componentEditor.index] = saved;
          }
          onChange({ ...draft, components: next });
          setComponentEditor(null);
        }}
      />
    </>
  );
}

const REGISTRY_NONE = "__none__";

function ComponentEditorDialog({
  editor,
  registryConnections,
  onClose,
  onSave,
}: {
  editor: { index: number | null; value: ComponentConfig } | null;
  registryConnections: Connection[];
  onClose: () => void;
  onSave: (value: ComponentConfig) => void;
}) {
  const { t } = useI18n();
  const [draft, setDraft] = useState<ComponentConfig | null>(editor?.value ?? null);
  const [varRows, setVarRows] = useState<VarRow[]>([]);
  const [health, setHealth] = useState<HealthDraft>(() => healthDraftFromConfig(editor?.value.health_check));
  const [commandText, setCommandText] = useState("");
  const [argsText, setArgsText] = useState("");
  const [cpuRequest, setCpuRequest] = useState("");
  const [cpuLimit, setCpuLimit] = useState("");
  const [memRequestMb, setMemRequestMb] = useState("");
  const [memLimitMb, setMemLimitMb] = useState("");

  useEffect(() => {
    if (!editor) {
      setDraft(null);
      setVarRows([]);
      setHealth({ type: "", path: "", port: "", command: "" });
      setCommandText("");
      setArgsText("");
      setCpuRequest("");
      setCpuLimit("");
      setMemRequestMb("");
      setMemLimitMb("");
      return;
    }
    const bytesToMb = (bytes?: number) => (bytes ? String(Math.round(bytes / (1024 * 1024))) : "");
    setDraft({
      ...editor.value,
      ports: [...(editor.value.ports ?? [])],
      volumes: [...(editor.value.volumes ?? [])],
      cluster: {
        pod_anti_affinity: editor.value.cluster?.pod_anti_affinity ?? "none",
        headless_service: Boolean(editor.value.cluster?.headless_service),
        pod_management_policy: editor.value.cluster?.pod_management_policy ?? "OrderedReady",
        min_available: editor.value.cluster?.min_available ?? "",
        autoscaling: editor.value.cluster?.autoscaling,
      },
    });
    setVarRows(buildVarRows(editor.value.env, editor.value.secrets, editor.value.secret_ops));
    setHealth(healthDraftFromConfig(editor.value.health_check));
    setCommandText(joinWords(editor.value.command));
    setArgsText(joinWords(editor.value.args));
    setCpuRequest(editor.value.resources?.cpu_request_millicores ? String(editor.value.resources.cpu_request_millicores) : "");
    setCpuLimit(editor.value.resources?.cpu_limit_millicores ? String(editor.value.resources.cpu_limit_millicores) : "");
    setMemRequestMb(bytesToMb(editor.value.resources?.memory_request_bytes));
    setMemLimitMb(bytesToMb(editor.value.resources?.memory_limit_bytes));
  }, [editor]);

  const current = editor ? (draft ?? editor.value) : null;
  const duplicateKeys = useMemo(() => findDuplicateVarKeys(varRows), [varRows]);
  if (!editor || !current) return null;

  const isSts = current.workload_kind === "statefulset";
  const vols = current.volumes ?? [];
  const ports = current.ports ?? [];
  const compCluster = current.cluster ?? {};
  const hpaEnabled = !isSts && Boolean(compCluster.autoscaling?.enabled);
  const valid =
    Boolean(current.name.trim()) &&
    current.service_port >= 1 &&
    current.service_port <= 65535 &&
    duplicateKeys.length === 0;

  const setComp = (patch: Partial<ComponentConfig>) => setDraft({ ...current, ...patch });
  const patchCompCluster = (patch: Partial<ClusterTopology>) =>
    setComp({ cluster: { ...compCluster, ...patch } });

  const addVarRow = () => {
    setVarRows((cur) => [
      ...cur,
      {
        id: `comp-var:${Date.now()}:${Math.random()}`,
        key: "",
        value: "",
        sensitive: false,
        existingSecret: false,
        rotating: false,
      },
    ]);
  };

  const handleConfirm = () => {
    if (!valid) return;
    const prevSecrets = current.secrets ?? [];
    const envOut: Record<string, string> = {};
    const secretOps: SecretWrite[] = [];
    const seenSecrets = new Set<string>();

    for (const row of varRows) {
      const key = row.key.trim();
      if (!key) continue;
      if (!row.sensitive) {
        envOut[key] = row.value;
        continue;
      }
      seenSecrets.add(key);
      if (!row.existingSecret || row.rotating) {
        secretOps.push({ key, operation: "set", value: row.value });
      }
    }
    for (const prev of prevSecrets) {
      if (!seenSecrets.has(prev.key)) {
        secretOps.push({ key: prev.key, operation: "clear" });
      }
    }

    const toOptionalInt = (raw: string) => {
      const n = Number(raw.trim());
      return raw.trim() !== "" && Number.isFinite(n) && n >= 0 ? Math.round(n) : undefined;
    };
    const mbToBytes = (raw: string) => {
      const n = toOptionalInt(raw);
      return n !== undefined ? n * 1024 * 1024 : undefined;
    };

    onSave({
      ...current,
      name: current.name.trim().toLowerCase(),
      image_ref: current.image_ref?.trim() || undefined,
      registry_connection_id: current.registry_connection_id?.trim() || undefined,
      command: splitWords(commandText),
      args: splitWords(argsText),
      resources: {
        cpu_request_millicores: toOptionalInt(cpuRequest),
        cpu_limit_millicores: toOptionalInt(cpuLimit),
        memory_request_bytes: mbToBytes(memRequestMb),
        memory_limit_bytes: mbToBytes(memLimitMb),
      },
      health_check: healthDraftToConfig(health, current.health_check),
      ports,
      cluster: compCluster,
      env: envOut,
      // Keep persisted secret refs intact so backend rotation increments versions and clear revokes DB rows.
      secrets: prevSecrets,
      secret_ops: secretOps.length > 0 ? secretOps : undefined,
    });
    setDraft(null);
  };

  return (
    <Dialog
      open={Boolean(editor)}
      onOpenChange={(next) => {
        if (!next) {
          setDraft(null);
          onClose();
        }
      }}
    >
      <DialogContent className="flex max-h-[88vh] max-w-[680px] flex-col overflow-hidden">
        <DialogHeader>
          <DialogTitle>
            {editor.index === null ? t("apps.config.addComponent") : t("apps.config.editComponent")}
          </DialogTitle>
        </DialogHeader>
        <div className="-mx-1 grid flex-1 gap-3 overflow-y-auto px-1 py-1 pb-3 sm:grid-cols-2">
          <FormField label={t("apps.config.componentName")} htmlFor="comp-name">
            <Input
              id="comp-name"
              value={current.name}
              placeholder="postgres"
              spellCheck={false}
              className="font-mono text-mini"
              onChange={(e) => setComp({ name: e.target.value })}
            />
          </FormField>

          <FormField label={t("apps.form.workloadKind")} htmlFor="comp-kind">
            <Select
              value={current.workload_kind}
              onValueChange={(v) => {
                const nextKind = v as WorkloadKind;
                setComp({
                  workload_kind: nextKind,
                  volumes: nextKind === "statefulset" ? vols : [],
                  cluster: {
                    ...compCluster,
                    headless_service: nextKind === "statefulset" ? true : Boolean(compCluster.headless_service),
                    autoscaling: nextKind === "statefulset" ? undefined : compCluster.autoscaling,
                  },
                });
              }}
            >
              <SelectTrigger id="comp-kind">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  <SelectItem value="deployment">Deployment</SelectItem>
                  <SelectItem value="statefulset">StatefulSet</SelectItem>
                </SelectGroup>
              </SelectContent>
            </Select>
          </FormField>

          <FormField label={t("apps.config.componentImage")} htmlFor="comp-img">
            <Input
              id="comp-img"
              value={current.image_ref ?? ""}
              placeholder="postgres:16-alpine"
              spellCheck={false}
              className="font-mono text-mini"
              onChange={(e) => setComp({ image_ref: e.target.value })}
            />
          </FormField>

          <FormField label={t("apps.config.componentRegistry")} htmlFor="comp-registry">
            <Select
              value={current.registry_connection_id || REGISTRY_NONE}
              onValueChange={(v) => setComp({ registry_connection_id: v === REGISTRY_NONE ? undefined : v })}
            >
              <SelectTrigger id="comp-registry">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  <SelectItem value={REGISTRY_NONE}>{t("apps.form.connectionNone")}</SelectItem>
                  {registryConnections.map((conn) => (
                    <SelectItem key={conn.id} value={conn.id}>
                      {conn.name}
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>
          </FormField>

          <FormField label={t("apps.form.port")} htmlFor="comp-port">
            <Input
              id="comp-port"
              type="number"
              min={1}
              max={65535}
              value={String(current.service_port)}
              onChange={(e) => setComp({ service_port: Number(e.target.value) || 8080 })}
            />
          </FormField>

          <FormField label={t("apps.config.componentReplicas")} htmlFor="comp-replicas">
            <Input
              id="comp-replicas"
              type="number"
              min={0}
              value={String(current.replicas)}
              onChange={(e) => setComp({ replicas: Math.max(0, Number(e.target.value) || 0) })}
            />
          </FormField>

          <FormField label="CPU Request (m)" htmlFor="comp-cpu-req">
            <Input
              id="comp-cpu-req"
              type="number"
              min={0}
              placeholder="100"
              value={cpuRequest}
              onChange={(e) => setCpuRequest(e.target.value)}
            />
          </FormField>

          <FormField label="CPU Limit (m)" htmlFor="comp-cpu-lim">
            <Input
              id="comp-cpu-lim"
              type="number"
              min={0}
              placeholder="500"
              value={cpuLimit}
              onChange={(e) => setCpuLimit(e.target.value)}
            />
          </FormField>

          <FormField label="Memory Request (MiB)" htmlFor="comp-mem-req">
            <Input
              id="comp-mem-req"
              type="number"
              min={0}
              placeholder="128"
              value={memRequestMb}
              onChange={(e) => setMemRequestMb(e.target.value)}
            />
          </FormField>

          <FormField label="Memory Limit (MiB)" htmlFor="comp-mem-lim">
            <Input
              id="comp-mem-lim"
              type="number"
              min={0}
              placeholder="512"
              value={memLimitMb}
              onChange={(e) => setMemLimitMb(e.target.value)}
            />
          </FormField>

          <FormField label={t("apps.config.command")} htmlFor="comp-cmd">
            <Input
              id="comp-cmd"
              value={commandText}
              spellCheck={false}
              className="font-mono text-mini"
              onChange={(e) => setCommandText(e.target.value)}
            />
          </FormField>

          <FormField label={t("apps.config.args")} htmlFor="comp-args">
            <Input
              id="comp-args"
              value={argsText}
              spellCheck={false}
              className="font-mono text-mini"
              onChange={(e) => setArgsText(e.target.value)}
            />
          </FormField>

          <div className="border-t border-line pt-3 sm:col-span-2">
            <HealthCheckFields
              idPrefix="comp-health"
              value={health}
              defaultPort={current.service_port}
              canEdit={true}
              onChange={setHealth}
            />
          </div>

          <div className="flex flex-col gap-3 border-t border-line pt-3 sm:col-span-2">
            <span className="text-mini font-medium text-ink">{t("apps.config.clusterTopology")}</span>
            <div className="grid gap-3 sm:grid-cols-2">
              <FormField label={t("apps.config.antiAffinity")} htmlFor="comp-anti-affinity">
                <Select
                  value={compCluster.pod_anti_affinity ?? "none"}
                  onValueChange={(v) => patchCompCluster({ pod_anti_affinity: v as PodAntiAffinityMode })}
                >
                  <SelectTrigger id="comp-anti-affinity">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectGroup>
                      <SelectItem value="none">{t("apps.config.antiAffinity.none")}</SelectItem>
                      <SelectItem value="preferred">{t("apps.config.antiAffinity.preferred")}</SelectItem>
                      <SelectItem value="required">{t("apps.config.antiAffinity.required")}</SelectItem>
                    </SelectGroup>
                  </SelectContent>
                </Select>
              </FormField>

              <FormField label={t("apps.config.minAvailable")} htmlFor="comp-pdb">
                <Input
                  id="comp-pdb"
                  placeholder="1"
                  value={compCluster.min_available ?? ""}
                  onChange={(e) => patchCompCluster({ min_available: e.target.value })}
                />
              </FormField>

              {isSts ? (
                <FormField label={t("apps.config.podManagementPolicy")} htmlFor="comp-pod-mgmt">
                  <Select
                    value={compCluster.pod_management_policy ?? "OrderedReady"}
                    onValueChange={(v) => patchCompCluster({ pod_management_policy: v as PodManagementPolicy })}
                  >
                    <SelectTrigger id="comp-pod-mgmt">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectGroup>
                        <SelectItem value="OrderedReady">{t("apps.config.podManagement.OrderedReady")}</SelectItem>
                        <SelectItem value="Parallel">{t("apps.config.podManagement.Parallel")}</SelectItem>
                      </SelectGroup>
                    </SelectContent>
                  </Select>
                </FormField>
              ) : null}

              <div className="flex items-center justify-between rounded-md border border-line bg-surface-2/40 px-3 py-2">
                <span className="text-mini font-medium text-ink-2">{t("apps.config.headlessService")}</span>
                <Switch
                  checked={isSts || Boolean(compCluster.headless_service)}
                  disabled={isSts}
                  aria-label={t("apps.config.headlessService")}
                  onCheckedChange={(checked) => patchCompCluster({ headless_service: checked })}
                />
              </div>

              {!isSts ? (
                <div className="flex items-center justify-between rounded-md border border-line bg-surface-2/40 px-3 py-2">
                  <span className="text-mini font-medium text-ink-2">{t("apps.config.autoscaling")}</span>
                  <Switch
                    checked={hpaEnabled}
                    aria-label={t("apps.config.autoscaling")}
                    onCheckedChange={(enabled) =>
                      patchCompCluster({
                        autoscaling: enabled
                          ? { enabled: true, min_replicas: 2, max_replicas: 5, target_cpu_utilization: 75 }
                          : undefined,
                      })
                    }
                  />
                </div>
              ) : null}
            </div>

            {hpaEnabled ? (
              <div className="grid gap-3 rounded-lg border border-line bg-surface-2/30 p-3 sm:grid-cols-3">
                <FormField label={t("apps.config.minReplicas")} htmlFor="comp-hpa-min">
                  <Input
                    id="comp-hpa-min"
                    type="number"
                    min={1}
                    value={String(compCluster.autoscaling?.min_replicas ?? 2)}
                    onChange={(e) =>
                      patchCompCluster({
                        autoscaling: {
                          enabled: true,
                          min_replicas: Math.max(1, Number(e.target.value) || 1),
                          max_replicas: compCluster.autoscaling?.max_replicas ?? 5,
                          target_cpu_utilization: compCluster.autoscaling?.target_cpu_utilization ?? 75,
                        },
                      })
                    }
                  />
                </FormField>
                <FormField label={t("apps.config.maxReplicas")} htmlFor="comp-hpa-max">
                  <Input
                    id="comp-hpa-max"
                    type="number"
                    min={1}
                    value={String(compCluster.autoscaling?.max_replicas ?? 5)}
                    onChange={(e) =>
                      patchCompCluster({
                        autoscaling: {
                          enabled: true,
                          min_replicas: compCluster.autoscaling?.min_replicas ?? 2,
                          max_replicas: Math.max(1, Number(e.target.value) || 2),
                          target_cpu_utilization: compCluster.autoscaling?.target_cpu_utilization ?? 75,
                        },
                      })
                    }
                  />
                </FormField>
                <FormField label={t("apps.config.targetCpu")} htmlFor="comp-hpa-cpu">
                  <Input
                    id="comp-hpa-cpu"
                    type="number"
                    min={1}
                    max={100}
                    value={String(compCluster.autoscaling?.target_cpu_utilization ?? 75)}
                    onChange={(e) =>
                      patchCompCluster({
                        autoscaling: {
                          enabled: true,
                          min_replicas: compCluster.autoscaling?.min_replicas ?? 2,
                          max_replicas: compCluster.autoscaling?.max_replicas ?? 5,
                          target_cpu_utilization: Math.min(100, Math.max(1, Number(e.target.value) || 75)),
                        },
                      })
                    }
                  />
                </FormField>
              </div>
            ) : null}
          </div>

          <div className="flex flex-col gap-2 border-t border-line pt-3 sm:col-span-2">
            <div className="flex items-center justify-between">
              <span className="text-mini font-medium text-ink">{t("apps.config.extraPorts")}</span>
              <Button
                size="sm"
                variant="outline"
                onClick={() =>
                  setComp({
                    ports: [...ports, { name: `port-${ports.length + 1}`, port: 9090, protocol: "TCP" }],
                  })
                }
              >
                <Plus className="ic h-3.5 w-3.5" aria-hidden="true" />
                {t("apps.config.addPort")}
              </Button>
            </div>
            {ports.map((p, idx) => (
              <div key={idx} className="grid items-center gap-2 sm:grid-cols-[1fr_100px_96px_auto]">
                <Input
                  value={p.name}
                  placeholder={t("apps.config.portName")}
                  className="h-8 font-mono text-mini"
                  onChange={(e) => {
                    const next = [...ports];
                    next[idx] = { ...p, name: e.target.value };
                    setComp({ ports: next });
                  }}
                />
                <Input
                  type="number"
                  min={1}
                  max={65535}
                  value={String(p.port)}
                  className="h-8 font-mono text-mini"
                  onChange={(e) => {
                    const next = [...ports];
                    next[idx] = { ...p, port: Number(e.target.value) || 8080 };
                    setComp({ ports: next });
                  }}
                />
                <Select
                  value={p.protocol ?? "TCP"}
                  onValueChange={(v) => {
                    const next = [...ports];
                    next[idx] = { ...p, protocol: v as "TCP" | "UDP" };
                    setComp({ ports: next });
                  }}
                >
                  <SelectTrigger className="h-8">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectGroup>
                      <SelectItem value="TCP">TCP</SelectItem>
                      <SelectItem value="UDP">UDP</SelectItem>
                    </SelectGroup>
                  </SelectContent>
                </Select>
                <Button
                  size="icon-xs"
                  variant="ghost"
                  className="text-ink-4 hover:text-err"
                  onClick={() => setComp({ ports: ports.filter((_, i) => i !== idx) })}
                  aria-label={t("common.delete")}
                >
                  <Trash2 className="h-3.5 w-3.5" aria-hidden="true" />
                </Button>
              </div>
            ))}
          </div>

          <div className="flex flex-col gap-2 border-t border-line pt-3 sm:col-span-2">
            <div className="flex items-center justify-between">
              <span className="text-mini font-medium text-ink">{t("apps.config.componentVars")}</span>
              <Button size="sm" variant="outline" onClick={addVarRow}>
                <Plus className="ic h-3.5 w-3.5" aria-hidden="true" />
                {t("apps.config.addVar")}
              </Button>
            </div>
            {varRows.length > 0 ? (
              <VarRowsTable rows={varRows} canEdit={true} compact={true} onChange={setVarRows} />
            ) : null}
            {duplicateKeys.length > 0 ? (
              <p className="m-0 text-micro text-err">
                {t("apps.config.duplicateKeys", { keys: duplicateKeys.join(", ") })}
              </p>
            ) : null}
          </div>

          {isSts ? (
            <div className="flex flex-col gap-2 border-t border-line pt-3 sm:col-span-2">
              <div className="flex items-center justify-between">
                <span className="text-mini font-medium text-ink">{t("apps.config.volumes")}</span>
                <Button
                  size="sm"
                  variant="outline"
                  onClick={() =>
                    setComp({
                      volumes: [
                        ...vols,
                        { name: `data-${vols.length + 1}`, mount_path: "/data", size: "10Gi", access_mode: "ReadWriteOnce" },
                      ],
                    })
                  }
                >
                  <Plus className="ic h-3.5 w-3.5" aria-hidden="true" />
                  {t("apps.config.addVolume")}
                </Button>
              </div>
              {vols.map((vol, idx) => (
                <div key={idx} className="grid items-center gap-2 sm:grid-cols-[1fr_1.1fr_72px_0.9fr_148px_auto]">
                  <Input
                    value={vol.name}
                    placeholder="data"
                    className="h-8 font-mono text-mini"
                    onChange={(e) => {
                      const next = [...vols];
                      next[idx] = { ...vol, name: e.target.value };
                      setComp({ volumes: next });
                    }}
                  />
                  <Input
                    value={vol.mount_path}
                    placeholder="/var/lib/postgresql/data"
                    className="h-8 font-mono text-mini"
                    onChange={(e) => {
                      const next = [...vols];
                      next[idx] = { ...vol, mount_path: e.target.value };
                      setComp({ volumes: next });
                    }}
                  />
                  <Input
                    value={vol.size}
                    placeholder="10Gi"
                    className="h-8 font-mono text-mini"
                    onChange={(e) => {
                      const next = [...vols];
                      next[idx] = { ...vol, size: e.target.value };
                      setComp({ volumes: next });
                    }}
                  />
                  <Input
                    value={vol.storage_class ?? ""}
                    placeholder={t("apps.config.storageClassDefault")}
                    className="h-8 font-mono text-mini"
                    onChange={(e) => {
                      const next = [...vols];
                      next[idx] = { ...vol, storage_class: e.target.value };
                      setComp({ volumes: next });
                    }}
                  />
                  <Select
                    value={vol.access_mode ?? "ReadWriteOnce"}
                    onValueChange={(v) => {
                      const next = [...vols];
                      next[idx] = { ...vol, access_mode: v as VolumeClaim["access_mode"] };
                      setComp({ volumes: next });
                    }}
                  >
                    <SelectTrigger className="h-8 font-mono text-micro">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectGroup>
                        <SelectItem value="ReadWriteOnce">ReadWriteOnce</SelectItem>
                        <SelectItem value="ReadWriteMany">ReadWriteMany</SelectItem>
                        <SelectItem value="ReadOnlyMany">ReadOnlyMany</SelectItem>
                      </SelectGroup>
                    </SelectContent>
                  </Select>
                  <Button
                    size="icon-xs"
                    variant="ghost"
                    className="text-ink-4 hover:text-err"
                    onClick={() => setComp({ volumes: vols.filter((_, i) => i !== idx) })}
                    aria-label={t("common.delete")}
                  >
                    <Trash2 className="h-3.5 w-3.5" aria-hidden="true" />
                  </Button>
                </div>
              ))}
            </div>
          ) : null}
        </div>
        <DialogFooter className="border-t border-line-soft pt-3">
          <Button
            variant="ghost"
            onClick={() => {
              setDraft(null);
              onClose();
            }}
          >
            {t("common.cancel")}
          </Button>
          <Button variant="primary" disabled={!valid} onClick={handleConfirm}>
            {t("common.confirm")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
