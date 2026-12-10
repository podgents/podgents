import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  Check,
  Copy,
  Download,
  Eye,
  EyeOff,
  Lock,
  Pencil,
  Radio,
  RefreshCw,
  RotateCw,
  Save,
  ScrollText,
  Search,
  SlidersHorizontal,
  TerminalSquare,
  Trash2,
  X,
} from "lucide-react";

import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { CodeBlock, CodeBlockActions, CodeBlockContent, CodeBlockCopyButton, CodeBlockHeader, CodeBlockTitle } from "@/components/ui/code-block";
import { Input } from "@/components/ui/input";
import { Pill, StatusDot, Tag } from "@/components/ui/pill";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Sheet, SheetClose, SheetContent, SheetTitle } from "@/components/ui/sheet";
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { useToast } from "@/components/ui/toast";
import { ApiFailure, parseApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import {
  getKubePodLogs,
  getKubeResource,
  kubePodLogsStreamUrl,
  restartKubeWorkload,
  updateKubeResource,
  type KubeEventItem,
  type KubeResourceDetail,
  type KubeResourceKind,
} from "@/lib/kube";
import { useSession } from "@/lib/session";
import { useFormat } from "@/lib/useFormat";
import { cn } from "@/lib/cn";
import { InfraError } from "../shared";
import type { ScaleTarget } from "./ScaleWorkloadDialog";

const PROTECTED_NAMESPACES = new Set(["default", "kube-system", "kube-public", "kube-node-lease"]);

/** Decodes base64 Kubernetes secret values into UTF-8 text without corrupting multibyte characters. */
export function decodeBase64Utf8(raw: string): string {
  try {
    const binary = atob(raw);
    const bytes = Uint8Array.from(binary, (ch) => ch.charCodeAt(0));
    return new TextDecoder("utf-8", { fatal: false }).decode(bytes);
  } catch {
    return raw;
  }
}

export interface InspectorTarget {
  kind: KubeResourceKind;
  namespace?: string;
  name: string;
  initialTab?: "summary" | "yaml" | "logs";
  initialContainer?: string;
}

/**
 * Slide-over Kubernetes resource inspector with structured summary, live YAML editor,
 * and integrated pod log viewer with SSE follow.
 */
export function ResourceInspectorSheet({
  clusterId,
  target,
  refreshTick,
  canManage,
  canReadLogs,
  canPodExec,
  onClose,
  onChanged,
  onOpenTerminal,
  onOpenScale,
  onRequestDelete,
  onToggleCordon,
}: {
  clusterId: string;
  target: InspectorTarget | null;
  refreshTick?: number;
  canManage: boolean;
  canReadLogs: boolean;
  canPodExec: boolean;
  onClose: () => void;
  onChanged: () => void;
  onOpenTerminal: (namespace: string, pod: string, container?: string) => void;
  onOpenScale: (target: ScaleTarget) => void;
  onRequestDelete: (target: { kind: KubeResourceKind; namespace?: string; name: string }) => void;
  onToggleCordon: (nodeName: string, unschedulable: boolean) => void;
}) {
  const { t } = useI18n();
  const format = useFormat();
  const session = useSession();
  const { toast } = useToast();

  const [tab, setTab] = useState<"summary" | "yaml" | "logs">("summary");
  const [preferredContainer, setPreferredContainer] = useState<string | undefined>(undefined);
  const [detail, setDetail] = useState<KubeResourceDetail | null>(null);
  const [loading, setLoading] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const lastRefreshTickRef = useRef(refreshTick);

  // YAML editor state
  const [editing, setEditing] = useState(false);
  const [yamlDraft, setYamlDraft] = useState("");
  const [saving, setSaving] = useState(false);
  const [saveFailure, setSaveFailure] = useState<ApiFailure | null>(null);
  const [restarting, setRestarting] = useState(false);

  const load = useCallback(
    async (signal?: AbortSignal) => {
      if (!target) return;
      setLoading(true);
      setFailure(null);
      try {
        const res = await getKubeResource(
          session.config,
          session.config.workspaceId ?? "",
          clusterId,
          { kind: target.kind, namespace: target.namespace, name: target.name },
          signal,
        );
        if (signal?.aborted) return;
        setDetail(res);
        setYamlDraft(res.yaml);
      } catch (error) {
        if (signal?.aborted) return;
        setFailure(error instanceof ApiFailure ? error : null);
      } finally {
        if (!signal?.aborted) setLoading(false);
      }
    },
    [clusterId, session.config, target],
  );

  useEffect(() => {
    if (!target) {
      setDetail(null);
      setPreferredContainer(undefined);
      setEditing(false);
      return;
    }
    setDetail(null);
    setPreferredContainer(target.initialContainer);
    setTab(target.initialTab === "logs" && !canReadLogs ? "summary" : (target.initialTab ?? "summary"));
    setEditing(false);
    setSaveFailure(null);
    lastRefreshTickRef.current = refreshTick;
    const controller = new AbortController();
    void load(controller.signal);
    return () => controller.abort();
  }, [target, load, canReadLogs]);

  // Reload the currently inspected resource whenever external mutations (scale, cordon, apply) bump refreshTick.
  useEffect(() => {
    if (refreshTick === undefined || refreshTick === lastRefreshTickRef.current) return;
    lastRefreshTickRef.current = refreshTick;
    if (!target || editing) return;
    const controller = new AbortController();
    void load(controller.signal);
    return () => controller.abort();
  }, [refreshTick, target, editing, load]);

  const handleSaveYaml = async () => {
    if (!target || saving) return;
    setSaving(true);
    setSaveFailure(null);
    try {
      const updated = await updateKubeResource(session.config, session.config.workspaceId ?? "", clusterId, {
        kind: target.kind,
        namespace: target.namespace,
        name: target.name,
        yaml: yamlDraft,
      });
      setDetail(updated);
      setYamlDraft(updated.yaml);
      setEditing(false);
      toast({ message: t("infra.k8s.yamlSaved") });
      onChanged();
    } catch (error) {
      setSaveFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setSaving(false);
    }
  };

  const handleRestart = async () => {
    if (!target || !target.namespace || restarting) return;
    if (target.kind !== "deployments" && target.kind !== "statefulsets" && target.kind !== "daemonsets") return;
    setRestarting(true);
    try {
      await restartKubeWorkload(session.config, session.config.workspaceId ?? "", clusterId, {
        kind: target.kind,
        namespace: target.namespace,
        name: target.name,
      });
      toast({ message: t("infra.k8s.restartDone") });
      onChanged();
      void load();
    } catch (error) {
      setFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setRestarting(false);
    }
  };

  const containers = useMemo(() => {
    if (!detail || detail.kind !== "pods") return [] as string[];
    const spec = (detail.object.spec as Record<string, unknown> | undefined) ?? {};
    const regular = Array.isArray(spec.containers) ? (spec.containers as Record<string, unknown>[]) : [];
    const init = Array.isArray(spec.initContainers) ? (spec.initContainers as Record<string, unknown>[]) : [];
    const seen = new Set<string>();
    const names: string[] = [];
    for (const item of [...regular, ...init]) {
      const name = String(item.name ?? "");
      if (name && !seen.has(name)) {
        seen.add(name);
        names.push(name);
      }
    }
    return names;
  }, [detail]);

  const isPod = target?.kind === "pods";
  const containersReady = Boolean(
    isPod &&
      detail &&
      detail.kind === "pods" &&
      detail.name === target?.name &&
      (detail.namespace ?? "") === (target?.namespace ?? ""),
  );
  const isScalable = target?.kind === "deployments" || target?.kind === "statefulsets";
  const isRestartable = target?.kind === "deployments" || target?.kind === "statefulsets" || target?.kind === "daemonsets";
  const isNode = target?.kind === "nodes";
  const isProtectedNamespace = target?.kind === "namespaces" && PROTECTED_NAMESPACES.has(target.name);
  const isDeletable = Boolean(target && target.kind !== "nodes" && target.kind !== "events" && !isProtectedNamespace);

  const nodeUnschedulable = Boolean(
    isNode && ((detail?.object.spec as Record<string, unknown> | undefined)?.unschedulable === true),
  );
  const workloadDesiredReplicas = Number(
    ((detail?.object.spec as Record<string, unknown> | undefined)?.replicas as number | undefined) ?? 1,
  );

  return (
    <Sheet open={Boolean(target)} onOpenChange={(next) => (!next ? onClose() : undefined)}>
      <SheetContent side="right" showClose={false} className="flex w-full max-w-none flex-col gap-0 p-0 desk:w-[min(860px,95vw)]">
        {/* Top bar: keep identity and close on row one, wrap resource actions below on narrow screens. */}
        <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-2 border-b border-line px-4 pb-3 pt-[calc(0.75rem+var(--safe-top))] desk:flex-nowrap desk:py-3">
          <div className="order-1 flex min-w-0 flex-1 items-center gap-2">
            {target ? <Tag className="flex-none font-mono text-micro">{t(`infra.k8s.kind.${target.kind}`)}</Tag> : null}
            <SheetTitle className="min-w-0 flex-1 truncate font-mono text-body font-semibold text-ink">
              {target?.namespace ? `${target.namespace}/${target.name}` : target?.name}
            </SheetTitle>
          </div>
          <SheetClose className="order-2 grid size-8 flex-none place-items-center rounded-[9px] text-ink-3 transition-colors duration-150 hover:bg-surface-3 hover:text-ink focus-visible:outline-none focus-visible:shadow-ring desk:order-3">
            <X className="ic" aria-hidden="true" />
            <span className="sr-only">{t("common.close")}</span>
          </SheetClose>
          <div className="order-3 flex w-full flex-none flex-wrap items-center gap-1.5 desk:order-2 desk:w-auto desk:flex-nowrap">
            {isPod && canPodExec && target?.namespace ? (
              <Button
                size="sm"
                variant="outline"
                onClick={() => onOpenTerminal(target.namespace!, target.name, containers[0])}
              >
                <TerminalSquare className="ic h-3.5 w-3.5" aria-hidden="true" />
                {t("infra.k8s.action.exec")}
              </Button>
            ) : null}
            {isScalable && canManage && target?.namespace ? (
              <Button
                size="sm"
                variant="outline"
                onClick={() =>
                  onOpenScale({
                    kind: target.kind as "deployments" | "statefulsets",
                    namespace: target.namespace!,
                    name: target.name,
                    currentReplicas: workloadDesiredReplicas,
                  })
                }
              >
                <SlidersHorizontal className="ic h-3.5 w-3.5" aria-hidden="true" />
                {t("infra.k8s.action.scale")}
              </Button>
            ) : null}
            {isRestartable && canManage ? (
              <Button size="sm" variant="outline" disabled={restarting} onClick={() => void handleRestart()}>
                {restarting ? <MosaicSpinner size={12} /> : <RotateCw className="ic h-3.5 w-3.5" aria-hidden="true" />}
                {t("infra.k8s.action.restart")}
              </Button>
            ) : null}
            {isNode && canManage && target ? (
              <Button
                size="sm"
                variant="outline"
                onClick={() => onToggleCordon(target.name, !nodeUnschedulable)}
              >
                {nodeUnschedulable ? t("infra.k8s.action.uncordon") : t("infra.k8s.action.cordon")}
              </Button>
            ) : null}
            {isDeletable && canManage && target ? (
              <Button
                size="icon-sm"
                variant="ghost"
                className="text-ink-3 hover:text-err"
                aria-label={t("infra.k8s.action.delete")}
                title={t("infra.k8s.action.delete")}
                onClick={() => onRequestDelete({ kind: target.kind, namespace: target.namespace, name: target.name })}
              >
                <Trash2 className="h-4 w-4" aria-hidden="true" />
              </Button>
            ) : null}
            <Button size="icon-sm" variant="ghost" onClick={() => void load()} aria-label={t("common.refresh")}>
              <RefreshCw className={cn("h-3.5 w-3.5", loading && "animate-spin")} aria-hidden="true" />
            </Button>
          </div>
        </div>

        {/* Sub-tabs */}
        <div className="border-b border-line-soft px-4 pt-1">
          <Tabs value={tab} onValueChange={(next) => setTab(next as typeof tab)}>
            <TabsList className="border-b-0">
              <TabsTrigger value="summary">{t("infra.k8s.inspector.summary")}</TabsTrigger>
              <TabsTrigger value="yaml">{t("infra.k8s.inspector.yaml")}</TabsTrigger>
              {isPod && canReadLogs ? (
                <TabsTrigger value="logs">
                  <ScrollText className="h-3.5 w-3.5" aria-hidden="true" />
                  {t("infra.k8s.inspector.logs")}
                </TabsTrigger>
              ) : null}
            </TabsList>
          </Tabs>
        </div>

        {/* Body */}
        <div className="flex min-h-0 flex-1 flex-col overflow-auto">
          {tab === "logs" && isPod && target?.namespace ? (
            <PodLogsPane
              clusterId={clusterId}
              namespace={target.namespace}
              pod={target.name}
              containers={containers}
              containersReady={containersReady}
              initialContainer={preferredContainer}
            />
          ) : loading && !detail ? (
            <div className="grid flex-1 place-items-center py-12">
              <MosaicSpinner size={24} />
            </div>
          ) : failure && !detail ? (
            <div className="p-4">
              <InfraError failure={failure} onRetry={() => void load()} />
            </div>
          ) : tab === "yaml" && detail ? (
            <div className="flex min-h-0 flex-1 flex-col gap-3 p-4">
              {detail.secret_redacted ? (
                <div className="flex items-center gap-2 rounded-lg border border-warn-line bg-warn-bg px-3 py-2 text-tiny text-ink-2">
                  <Lock className="h-3.5 w-3.5 flex-none text-warn" aria-hidden="true" />
                  <span>{t("infra.k8s.inspector.redacted")}</span>
                </div>
              ) : null}
              {saveFailure ? <InfraError failure={saveFailure} /> : null}
              {editing ? (
                <>
                  <div className="flex items-center justify-end gap-2">
                    <Button
                      size="sm"
                      onClick={() => {
                        setYamlDraft(detail.yaml);
                        setEditing(false);
                        setSaveFailure(null);
                      }}
                      disabled={saving}
                    >
                      {t("common.cancel")}
                    </Button>
                    <Button size="sm" variant="primary" onClick={() => void handleSaveYaml()} disabled={saving}>
                      {saving ? <MosaicSpinner size={12} /> : <Save className="ic h-3.5 w-3.5" aria-hidden="true" />}
                      {t("infra.k8s.action.saveYaml")}
                    </Button>
                  </div>
                  <textarea
                    value={yamlDraft}
                    onChange={(event) => setYamlDraft(event.target.value)}
                    spellCheck={false}
                    className="min-h-[480px] flex-1 resize-none rounded-xl border border-code-line bg-code-bg p-3.5 font-mono text-[16px] leading-[1.6] text-code-fg focus-visible:outline-none focus-visible:shadow-ring desk:text-[12.5px]"
                  />
                </>
              ) : (
                <CodeBlock className="my-0 min-h-0 flex-1">
                  <CodeBlockHeader>
                    <CodeBlockTitle>{`${target?.name}.yaml`}</CodeBlockTitle>
                    <CodeBlockActions>
                      {canManage && target?.kind !== "events" && !detail.secret_redacted ? (
                        <Button
                          size="sm"
                          variant="ghost"
                          className="h-6 px-2 text-micro text-code-muted hover:bg-code-head hover:text-code-fg"
                          onClick={() => {
                            setYamlDraft(detail.yaml);
                            setEditing(true);
                          }}
                        >
                          <Pencil className="ic h-3 w-3" aria-hidden="true" />
                          {t("infra.k8s.action.editYaml")}
                        </Button>
                      ) : null}
                      <CodeBlockCopyButton value={detail.yaml} />
                    </CodeBlockActions>
                  </CodeBlockHeader>
                  <CodeBlockContent className="flex-1">{detail.yaml}</CodeBlockContent>
                </CodeBlock>
              )}
            </div>
          ) : detail ? (
            <ResourceSummaryPane
              detail={detail}
              canReadLogs={canReadLogs}
              canPodExec={canPodExec}
              onOpenTerminal={onOpenTerminal}
              onOpenLogs={(containerName) => {
                setPreferredContainer(containerName);
                setTab("logs");
              }}
              formatRelative={(iso) => format.relative(iso)}
            />
          ) : null}
        </div>
      </SheetContent>
    </Sheet>
  );
}

/** Structured, kind-aware summary pane inside the inspector drawer. */
function ResourceSummaryPane({
  detail,
  canReadLogs,
  canPodExec,
  onOpenTerminal,
  onOpenLogs,
  formatRelative,
}: {
  detail: KubeResourceDetail;
  canReadLogs: boolean;
  canPodExec: boolean;
  onOpenTerminal: (namespace: string, pod: string, container?: string) => void;
  onOpenLogs: (container?: string) => void;
  formatRelative: (iso: string) => string;
}) {
  const { t } = useI18n();
  const obj = detail.object;
  const meta = (obj.metadata as Record<string, unknown> | undefined) ?? {};
  const spec = (obj.spec as Record<string, unknown> | undefined) ?? {};
  const status = (obj.status as Record<string, unknown> | undefined) ?? {};
  const labels = (meta.labels as Record<string, string> | undefined) ?? {};
  const createdAt = typeof meta.creationTimestamp === "string" ? meta.creationTimestamp : undefined;

  return (
    <div className="flex flex-col gap-5 p-4">
      {/* Metadata grid */}
      <div className="grid grid-cols-2 gap-3 rounded-xl border border-line bg-surface-2 p-3.5 sm:grid-cols-3">
        <SummaryFact label={t("infra.k8s.col.name")} value={detail.name} mono />
        {detail.namespace ? <SummaryFact label={t("infra.k8s.namespace")} value={detail.namespace} mono /> : null}
        {createdAt ? <SummaryFact label={t("infra.k8s.col.age")} value={formatRelative(createdAt)} /> : null}
        {detail.kind === "pods" ? (
          <>
            <SummaryFact label={t("infra.k8s.col.status")} value={String(status.phase ?? "—")} />
            <SummaryFact label={t("infra.k8s.col.node")} value={String(spec.nodeName ?? "—")} mono />
            <SummaryFact label={t("infra.k8s.col.ip")} value={String(status.podIP ?? "—")} mono />
          </>
        ) : null}
        {detail.kind === "services" ? (
          <>
            <SummaryFact label={t("infra.k8s.col.type")} value={String(spec.type ?? "ClusterIP")} />
            <SummaryFact label={t("infra.k8s.col.ip")} value={String(spec.clusterIP ?? "—")} mono />
          </>
        ) : null}
        {detail.kind === "secrets" ? (
          <SummaryFact label={t("infra.k8s.col.type")} value={String(obj.type ?? "Opaque")} mono />
        ) : null}
        {detail.kind === "pvcs" ? (
          <>
            <SummaryFact label={t("infra.k8s.col.status")} value={String(status.phase ?? "Pending")} />
            <SummaryFact label={t("infra.k8s.col.storageClass")} value={String(spec.storageClassName ?? "—")} mono />
          </>
        ) : null}
      </div>

      {/* Pod containers */}
      {detail.kind === "pods" ? (
        <PodContainersBlock
          namespace={detail.namespace ?? "default"}
          podName={detail.name}
          spec={spec}
          status={status}
          canReadLogs={canReadLogs}
          canPodExec={canPodExec}
          onOpenTerminal={onOpenTerminal}
          onOpenLogs={onOpenLogs}
        />
      ) : null}

      {/* Node system info & taints */}
      {detail.kind === "nodes" ? <NodeSystemBlock spec={spec} status={status} /> : null}

      {/* Ingress rules */}
      {detail.kind === "ingresses" ? <IngressRulesBlock spec={spec} /> : null}

      {/* ConfigMap / Secret data */}
      {detail.kind === "configmaps" || detail.kind === "secrets" ? (
        <DataEntriesBlock
          kind={detail.kind}
          data={(obj.data as Record<string, string> | undefined) ?? {}}
          redacted={Boolean(detail.secret_redacted)}
        />
      ) : null}

      {/* Conditions */}
      {Array.isArray(status.conditions) && status.conditions.length > 0 ? (
        <section className="flex flex-col gap-2">
          <h3 className="m-0 text-tiny font-semibold text-ink-3">{t("infra.k8s.inspector.conditions")}</h3>
          <div className="flex flex-wrap gap-1.5">
            {(status.conditions as Record<string, unknown>[]).map((cond, idx) => {
              const condType = String(cond.type ?? "");
              const condStatus = String(cond.status ?? "");
              const isHealthy =
                condType === "Ready" || condType === "Available" || condType === "ContainersReady" || condType === "PodScheduled" || condType === "Initialized"
                  ? condStatus === "True"
                  : condStatus === "False";
              return (
                <Tag key={`${condType}-${idx}`} className="h-[24px] gap-1.5 font-mono text-micro" title={String(cond.message ?? "")}>
                  <StatusDot tone={isHealthy ? "ok" : "warn"} />
                  <span>{condType}</span>
                  <span className="text-ink-4">{condStatus}</span>
                </Tag>
              );
            })}
          </div>
        </section>
      ) : null}

      {/* Labels */}
      {Object.keys(labels).length > 0 ? (
        <section className="flex flex-col gap-2">
          <h3 className="m-0 text-tiny font-semibold text-ink-3">{t("infra.k8s.col.labels")}</h3>
          <div className="flex flex-wrap gap-1.5">
            {Object.entries(labels).map(([k, v]) => (
              <Tag key={k} className="max-w-full font-mono text-micro">
                <span className="text-ink-3">{k}=</span>
                <span className="truncate text-ink">{v}</span>
              </Tag>
            ))}
          </div>
        </section>
      ) : null}

      {/* Related events */}
      {detail.kind !== "events" ? (
        <section className="flex flex-col gap-2">
          <h3 className="m-0 text-tiny font-semibold text-ink-3">
            {t("infra.k8s.inspector.events")} ({detail.events.length})
          </h3>
          {detail.events.length === 0 ? (
            <div className="rounded-xl border border-dashed border-line px-3.5 py-4 text-center text-tiny text-ink-4">
              {t("infra.k8s.inspector.noEvents")}
            </div>
          ) : (
            <div className="divide-y divide-line-soft rounded-xl border border-line bg-surface">
              {detail.events.map((ev: KubeEventItem, idx) => (
                <div key={`${ev.name}-${idx}`} className="flex items-start gap-2.5 px-3 py-2.5 text-mini">
                  <Pill tone={ev.type === "Warning" ? "warn" : "neutral"} size="sm" className="mt-0.5 flex-none">
                    {ev.reason || ev.type}
                  </Pill>
                  <div className="min-w-0 flex-1">
                    <div className="text-ink-2">{ev.message}</div>
                    <div className="mt-0.5 font-mono text-micro text-ink-4">
                      {ev.count > 1 ? `×${ev.count} · ` : ""}
                      {ev.last_timestamp ? formatRelative(ev.last_timestamp) : ""}
                    </div>
                  </div>
                </div>
              ))}
            </div>
          )}
        </section>
      ) : null}
    </div>
  );
}

function SummaryFact({ label, value, mono = false }: { label: string; value: string; mono?: boolean }) {
  return (
    <div className="min-w-0">
      <div className="text-micro text-ink-4">{label}</div>
      <div className={cn("truncate text-mini font-medium text-ink", mono && "font-mono")} title={value}>
        {value}
      </div>
    </div>
  );
}

function PodContainersBlock({
  namespace,
  podName,
  spec,
  status,
  canReadLogs,
  canPodExec,
  onOpenTerminal,
  onOpenLogs,
}: {
  namespace: string;
  podName: string;
  spec: Record<string, unknown>;
  status: Record<string, unknown>;
  canReadLogs: boolean;
  canPodExec: boolean;
  onOpenTerminal: (namespace: string, pod: string, container?: string) => void;
  onOpenLogs: (container?: string) => void;
}) {
  const { t } = useI18n();
  const specContainers = Array.isArray(spec.containers) ? (spec.containers as Record<string, unknown>[]) : [];
  const statuses = Array.isArray(status.containerStatuses) ? (status.containerStatuses as Record<string, unknown>[]) : [];
  const statusMap = new Map(statuses.map((s) => [String(s.name ?? ""), s]));
  const initSpecContainers = Array.isArray(spec.initContainers) ? (spec.initContainers as Record<string, unknown>[]) : [];
  const initStatuses = Array.isArray(status.initContainerStatuses) ? (status.initContainerStatuses as Record<string, unknown>[]) : [];
  const initStatusMap = new Map(initStatuses.map((s) => [String(s.name ?? ""), s]));

  const renderContainerRow = (c: Record<string, unknown>, cs: Record<string, unknown> | undefined, allowExec: boolean) => {
    const cname = String(c.name ?? "");
    const image = String(c.image ?? "");
    const ready = Boolean(cs?.ready);
    const restarts = Number(cs?.restartCount ?? 0);
    const stateObj = (cs?.state as Record<string, Record<string, unknown>> | undefined) ?? {};
    const stateText = stateObj.running
      ? "Running"
      : stateObj.waiting
        ? String(stateObj.waiting.reason ?? "Waiting")
        : stateObj.terminated
          ? String(stateObj.terminated.reason ?? "Terminated")
          : "Pending";
    const terminatedOk = stateObj.terminated && Number(stateObj.terminated.exitCode ?? 1) === 0;
    return (
      <div key={cname} className="flex flex-wrap items-center gap-2.5 px-3.5 py-2.5">
        <StatusDot tone={ready || terminatedOk ? "ok" : stateObj.waiting || stateObj.terminated ? "err" : "warn"} />
        <div className="min-w-0 flex-1">
          <div className="flex items-center gap-2">
            <span className="font-mono text-mini font-semibold text-ink">{cname}</span>
            <Tag className="font-mono text-micro">{stateText}</Tag>
            {restarts > 0 ? <Pill tone="warn" size="sm">{`↻ ${restarts}`}</Pill> : null}
          </div>
          <div className="truncate font-mono text-micro text-ink-4" title={image}>
            {image}
          </div>
        </div>
        <div className="flex flex-none items-center gap-1">
          {canReadLogs ? (
            <Button size="sm" variant="ghost" onClick={() => onOpenLogs(cname)}>
              <ScrollText className="ic h-3.5 w-3.5" aria-hidden="true" />
              {t("infra.k8s.action.logs")}
            </Button>
          ) : null}
          {allowExec && canPodExec ? (
            <Button size="sm" variant="ghost" onClick={() => onOpenTerminal(namespace, podName, cname)}>
              <TerminalSquare className="ic h-3.5 w-3.5" aria-hidden="true" />
              {t("infra.k8s.action.exec")}
            </Button>
          ) : null}
        </div>
      </div>
    );
  };

  return (
    <div className="flex flex-col gap-4">
      {initSpecContainers.length > 0 ? (
        <section className="flex flex-col gap-2">
          <h3 className="m-0 text-tiny font-semibold text-ink-3">{t("infra.k8s.inspector.initContainers")}</h3>
          <div className="divide-y divide-line-soft rounded-xl border border-line bg-surface">
            {initSpecContainers.map((c) => renderContainerRow(c, initStatusMap.get(String(c.name ?? "")), false))}
          </div>
        </section>
      ) : null}
      <section className="flex flex-col gap-2">
        <h3 className="m-0 text-tiny font-semibold text-ink-3">{t("infra.k8s.inspector.containers")}</h3>
        <div className="divide-y divide-line-soft rounded-xl border border-line bg-surface">
          {specContainers.map((c) => renderContainerRow(c, statusMap.get(String(c.name ?? "")), true))}
        </div>
      </section>
    </div>
  );
}

function NodeSystemBlock({ spec, status }: { spec: Record<string, unknown>; status: Record<string, unknown> }) {
  const { t } = useI18n();
  const nodeInfo = (status.nodeInfo as Record<string, string> | undefined) ?? {};
  const taints = Array.isArray(spec.taints) ? (spec.taints as Record<string, string>[]) : [];

  return (
    <div className="flex flex-col gap-4">
      <section className="flex flex-col gap-2">
        <h3 className="m-0 text-tiny font-semibold text-ink-3">{t("infra.k8s.inspector.system")}</h3>
        <div className="grid grid-cols-2 gap-3 rounded-xl border border-line bg-surface p-3.5">
          <SummaryFact label="Kubelet" value={nodeInfo.kubeletVersion || "—"} mono />
          <SummaryFact label="OS" value={nodeInfo.osImage || "—"} />
          <SummaryFact label="Kernel" value={nodeInfo.kernelVersion || "—"} mono />
          <SummaryFact label="Runtime" value={nodeInfo.containerRuntimeVersion || "—"} mono />
        </div>
      </section>
      {taints.length > 0 ? (
        <section className="flex flex-col gap-2">
          <h3 className="m-0 text-tiny font-semibold text-ink-3">{t("infra.k8s.inspector.taints")}</h3>
          <div className="flex flex-wrap gap-1.5">
            {taints.map((taint, idx) => (
              <Tag key={idx} className="font-mono text-micro">
                {taint.key}
                {taint.value ? `=${taint.value}` : ""}:{taint.effect}
              </Tag>
            ))}
          </div>
        </section>
      ) : null}
    </div>
  );
}

function IngressRulesBlock({ spec }: { spec: Record<string, unknown> }) {
  const { t } = useI18n();
  const rules = Array.isArray(spec.rules) ? (spec.rules as Record<string, unknown>[]) : [];
  if (rules.length === 0) return null;

  return (
    <section className="flex flex-col gap-2">
      <h3 className="m-0 text-tiny font-semibold text-ink-3">{t("infra.k8s.inspector.rules")}</h3>
      <div className="divide-y divide-line-soft rounded-xl border border-line bg-surface">
        {rules.flatMap((rule, rIdx) => {
          const host = String(rule.host ?? "*");
          const httpObj = (rule.http as Record<string, unknown> | undefined) ?? {};
          const paths = Array.isArray(httpObj.paths) ? (httpObj.paths as Record<string, unknown>[]) : [];
          return paths.map((p, pIdx) => {
            const path = String(p.path ?? "/");
            const svc = ((p.backend as Record<string, unknown> | undefined)?.service as Record<string, unknown> | undefined) ?? {};
            const portObj = (svc.port as Record<string, unknown> | undefined) ?? {};
            const port = portObj.number ?? portObj.name ?? "";
            return (
              <div key={`${rIdx}-${pIdx}`} className="flex items-center gap-2 px-3.5 py-2.5 font-mono text-mini">
                <span className="truncate text-ink">{host}{path}</span>
                <span className="text-ink-4">→</span>
                <Tag className="font-mono text-micro">{String(svc.name ?? "—")}:{String(port)}</Tag>
              </div>
            );
          });
        })}
      </div>
    </section>
  );
}

function DataEntriesBlock({
  kind,
  data,
  redacted,
}: {
  kind: "configmaps" | "secrets";
  data: Record<string, string>;
  redacted: boolean;
}) {
  const { t } = useI18n();
  const [revealed, setRevealed] = useState<Record<string, boolean>>({});
  const [copiedKey, setCopiedKey] = useState<string | null>(null);
  const entries = Object.entries(data);

  const decodeSecretValue = (raw: string) => decodeBase64Utf8(raw);

  return (
    <section className="flex flex-col gap-2">
      <div className="flex items-center justify-between">
        <h3 className="m-0 text-tiny font-semibold text-ink-3">
          {t("infra.k8s.inspector.data")} ({entries.length})
        </h3>
        {redacted ? (
          <span className="inline-flex items-center gap-1 text-micro text-warn">
            <Lock className="h-3 w-3" aria-hidden="true" />
            {t("infra.k8s.inspector.redacted")}
          </span>
        ) : null}
      </div>
      {entries.length === 0 ? null : (
        <div className="divide-y divide-line-soft rounded-xl border border-line bg-surface">
          {entries.map(([key, rawVal]) => {
            const isSecret = kind === "secrets";
            const shown = !isSecret || Boolean(revealed[key]);
            const decoded = isSecret && !redacted ? decodeSecretValue(rawVal) : rawVal;
            return (
              <div key={key} className="flex flex-col gap-1 px-3.5 py-2.5">
                <div className="flex items-center justify-between gap-2">
                  <span className="font-mono text-mini font-medium text-ink">{key}</span>
                  <div className="flex items-center gap-1">
                    {isSecret && !redacted ? (
                      <Button
                        size="icon-xs"
                        variant="ghost"
                        aria-label={shown ? t("infra.k8s.inspector.hide") : t("infra.k8s.inspector.reveal")}
                        onClick={() => setRevealed((cur) => ({ ...cur, [key]: !cur[key] }))}
                      >
                        {shown ? <EyeOff className="h-3.5 w-3.5" aria-hidden="true" /> : <Eye className="h-3.5 w-3.5" aria-hidden="true" />}
                      </Button>
                    ) : null}
                    {!redacted ? (
                      <Button
                        size="icon-xs"
                        variant="ghost"
                        aria-label={t("common.copy")}
                        onClick={() => {
                          void navigator.clipboard?.writeText(decoded).then(() => {
                            setCopiedKey(key);
                            window.setTimeout(() => setCopiedKey(null), 1500);
                          });
                        }}
                      >
                        {copiedKey === key ? <Check className="h-3.5 w-3.5 text-ok" aria-hidden="true" /> : <Copy className="h-3.5 w-3.5" aria-hidden="true" />}
                      </Button>
                    ) : null}
                  </div>
                </div>
                <pre className="m-0 max-h-40 overflow-auto whitespace-pre-wrap break-all rounded-lg bg-surface-2 px-2.5 py-1.5 font-mono text-micro text-ink-2">
                  {redacted ? "••••••••" : shown ? decoded : "••••••••••••"}
                </pre>
              </div>
            );
          })}
        </div>
      )}
    </section>
  );
}

/** Interactive live pod log viewer embedded in the inspector sheet. */
function PodLogsPane({
  clusterId,
  namespace,
  pod,
  containers,
  containersReady,
  initialContainer,
}: {
  clusterId: string;
  namespace: string;
  pod: string;
  containers: string[];
  containersReady: boolean;
  initialContainer?: string;
}) {
  const { t } = useI18n();
  const session = useSession();
  const [container, setContainer] = useState(initialContainer || containers[0] || "");
  const prevInitialRef = useRef(initialContainer);
  const [tail, setTail] = useState("200");
  const [previous, setPrevious] = useState(false);
  const [timestamps, setTimestamps] = useState(true);
  const [following, setFollowing] = useState(false);
  const [filter, setFilter] = useState("");
  const [lines, setLines] = useState<string[]>([]);
  const [loading, setLoading] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const scrollerRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    if (initialContainer && initialContainer !== prevInitialRef.current) {
      prevInitialRef.current = initialContainer;
      setContainer(initialContainer);
    }
  }, [initialContainer]);

  useEffect(() => {
    const first = containers[0];
    if (!first) return;
    setContainer((current) => {
      if (current && containers.includes(current)) return current;
      if (initialContainer && containers.includes(initialContainer)) return initialContainer;
      return first;
    });
  }, [containers, initialContainer]);

  // Wait until pod container metadata has loaded so multi-container pods always specify a container name.
  const canQueryLogs = containersReady && (containers.length === 0 || containers.includes(container));

  const loadSnapshot = useCallback(
    async (signal?: AbortSignal) => {
      if (!canQueryLogs) return;
      setLoading(true);
      setFailure(null);
      try {
        const res = await getKubePodLogs(
          session.config,
          session.config.workspaceId ?? "",
          clusterId,
          {
            namespace,
            pod,
            container: container || undefined,
            tail: Number(tail) || 200,
            previous,
            timestamps,
          },
          signal,
        );
        if (signal?.aborted) return;
        setLines(res.lines ?? []);
      } catch (error) {
        if (signal?.aborted) return;
        setFailure(error instanceof ApiFailure ? error : null);
      } finally {
        if (!signal?.aborted) setLoading(false);
      }
    },
    [canQueryLogs, clusterId, container, namespace, pod, previous, session.config, tail, timestamps],
  );

  useEffect(() => {
    if (following || !canQueryLogs) return;
    const controller = new AbortController();
    void loadSnapshot(controller.signal);
    return () => controller.abort();
  }, [canQueryLogs, following, loadSnapshot]);

  // Live SSE follow over fetch stream with Bearer authorization.
  useEffect(() => {
    if (!following || !canQueryLogs || !session.config.workspaceId) return;
    const controller = new AbortController();
    const url = kubePodLogsStreamUrl(session.config, session.config.workspaceId, clusterId, {
      namespace,
      pod,
      container: container || undefined,
      tail: Number(tail) || 200,
      timestamps,
    });
    const headers: Record<string, string> = { Accept: "text/event-stream" };
    if (session.config.token) headers.Authorization = `Bearer ${session.config.token}`;
    setLines([]);
    setFailure(null);

    (async () => {
      try {
        const res = await fetch(url, { headers, signal: controller.signal });
        if (!res.ok || !res.body) {
          let parsed: ApiFailure | null = null;
          try {
            parsed = parseApiFailure(await res.json());
          } catch {
            parsed = null;
          }
          if (!controller.signal.aborted) {
            setFailure(
              parsed ??
                new ApiFailure({
                  code: "unavailable",
                  message_key: "error.unavailable",
                  retryable: true,
                  schema_version: "v1",
                  details: { detail: `${t("infra.k8s.logs.streamError")} (HTTP ${res.status})` },
                }),
            );
            setFollowing(false);
          }
          return;
        }
        const reader = res.body.getReader();
        const decoder = new TextDecoder();
        let buffer = "";
        while (true) {
          const { done, value } = await reader.read();
          if (done) break;
          buffer += decoder.decode(value, { stream: true });
          const frames = buffer.split("\n\n");
          buffer = frames.pop() ?? "";
          const appended: string[] = [];
          for (const frame of frames) {
            const dataLine = frame.split("\n").find((line) => line.startsWith("data:"));
            if (!dataLine) continue;
            try {
              const parsed = JSON.parse(dataLine.slice(5).trim()) as { line?: string };
              if (typeof parsed.line === "string") appended.push(parsed.line);
            } catch {
              // ignore keep-alive frames
            }
          }
          if (appended.length > 0) {
            setLines((cur) => {
              const next = [...cur, ...appended];
              return next.length > 3000 ? next.slice(next.length - 3000) : next;
            });
          }
        }
      } catch (error) {
        if (!controller.signal.aborted) {
          setFailure(
            error instanceof ApiFailure
              ? error
              : new ApiFailure({
                  code: "unavailable",
                  message_key: "error.unavailable",
                  retryable: true,
                  schema_version: "v1",
                  details: { detail: error instanceof Error ? error.message : t("infra.k8s.logs.streamError") },
                }),
          );
          setFollowing(false);
        }
      }
    })();

    return () => controller.abort();
  }, [canQueryLogs, following, clusterId, namespace, pod, container, tail, timestamps, session.config, t]);

  useEffect(() => {
    if (!scrollerRef.current) return;
    scrollerRef.current.scrollTop = scrollerRef.current.scrollHeight;
  }, [lines]);

  const keyword = filter.trim().toLowerCase();
  const visibleLines = useMemo(
    () => (keyword ? lines.filter((line) => line.toLowerCase().includes(keyword)) : lines),
    [lines, keyword],
  );

  const downloadLogs = () => {
    const blob = new Blob([visibleLines.join("\n")], { type: "text/plain;charset=utf-8" });
    const href = URL.createObjectURL(blob);
    const link = document.createElement("a");
    link.href = href;
    link.download = `${pod}${container ? `-${container}` : ""}.log`;
    link.click();
    URL.revokeObjectURL(href);
  };

  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <div className="flex flex-wrap items-center gap-2 border-b border-line-soft bg-surface-2/60 px-4 py-2.5">
        {containers.length > 1 ? (
          <Select value={container} onValueChange={setContainer}>
            <SelectTrigger className="h-8 w-[148px] text-mini">
              <SelectValue placeholder={t("infra.k8s.logs.container")} />
            </SelectTrigger>
            <SelectContent>
              <SelectGroup>
                {containers.map((name) => (
                  <SelectItem key={name} value={name}>
                    <span className="font-mono">{name}</span>
                  </SelectItem>
                ))}
              </SelectGroup>
            </SelectContent>
          </Select>
        ) : null}

        <Select value={tail} onValueChange={setTail}>
          <SelectTrigger className="h-8 w-[88px] font-mono text-mini">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectGroup>
              <SelectItem value="100">100</SelectItem>
              <SelectItem value="200">200</SelectItem>
              <SelectItem value="500">500</SelectItem>
              <SelectItem value="2000">2000</SelectItem>
            </SelectGroup>
          </SelectContent>
        </Select>

        <div className="relative min-w-[140px] flex-1">
          <Search className="pointer-events-none absolute left-2.5 top-2 h-3.5 w-3.5 text-ink-4" aria-hidden="true" />
          <Input
            value={filter}
            onChange={(event) => setFilter(event.target.value)}
            placeholder={t("infra.k8s.logs.search")}
            className="h-8 pl-8 text-mini"
          />
        </div>

        <Button
          size="sm"
          variant={timestamps ? "secondary" : "ghost"}
          className="h-8 px-2.5 text-micro"
          onClick={() => setTimestamps((v) => !v)}
        >
          {t("infra.k8s.logs.timestamps")}
        </Button>

        <Button
          size="sm"
          variant={previous ? "secondary" : "ghost"}
          className="h-8 px-2.5 text-micro"
          disabled={following}
          onClick={() => setPrevious((v) => !v)}
        >
          {t("infra.k8s.logs.previous")}
        </Button>

        <Button
          size="sm"
          variant={following ? "primary" : "outline"}
          className="h-8"
          onClick={() => {
            setPrevious(false);
            setFollowing((v) => !v);
          }}
        >
          <Radio className={cn("ic h-3.5 w-3.5", following && "animate-pulse")} aria-hidden="true" />
          {following ? t("infra.k8s.logs.following") : t("infra.k8s.logs.follow")}
        </Button>

        <Button size="icon-sm" variant="ghost" onClick={downloadLogs} aria-label={t("infra.k8s.logs.download")} title={t("infra.k8s.logs.download")}>
          <Download className="h-3.5 w-3.5" aria-hidden="true" />
        </Button>
      </div>

      {failure ? (
        <div className="p-4">
          <InfraError failure={failure} onRetry={() => void loadSnapshot()} />
        </div>
      ) : null}

      <div
        ref={scrollerRef}
        className="min-h-0 flex-1 overflow-auto bg-code-bg px-3.5 py-3 font-mono text-[12px] leading-[1.65] text-code-fg"
      >
        {(loading || !canQueryLogs) && lines.length === 0 ? (
          <div className="grid h-full place-items-center">
            <MosaicSpinner size={20} />
          </div>
        ) : visibleLines.length === 0 ? (
          <div className="grid h-full place-items-center text-small text-code-muted">{t("infra.k8s.logs.empty")}</div>
        ) : (
          visibleLines.map((line, index) => (
            <div key={index} className="whitespace-pre-wrap break-all hover:bg-code-head/70">
              {line}
            </div>
          ))
        )}
      </div>
    </div>
  );
}
