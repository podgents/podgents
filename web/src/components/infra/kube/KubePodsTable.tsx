import { memo } from "react";
import { ScrollText, TerminalSquare } from "lucide-react";

import { Button } from "@/components/ui/button";
import { StatusDot } from "@/components/ui/pill";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";
import { formatKubeCpu, formatKubeMemory, type KubePodItem } from "@/lib/kube";
import { ResourceActionsCell, ResourceNameCell } from "./KubeTablePrimitives";
import type { InspectorTarget } from "./ResourceInspectorSheet";

/** Renders the Kubernetes Pods table. */
export const PodsTable = memo(function PodsTable({
  items,
  showNamespace,
  canManage,
  canReadLogs,
  canPodExec,
  onInspect,
  onOpenTerminal,
  onDelete,
  formatRelative,
}: {
  items: KubePodItem[];
  showNamespace: boolean;
  canManage: boolean;
  canReadLogs: boolean;
  canPodExec: boolean;
  onInspect: (target: InspectorTarget) => void;
  onOpenTerminal: (namespace: string, pod: string, container?: string) => void;
  onDelete: (namespace: string, name: string) => void;
  formatRelative: (iso: string) => string;
}) {
  const { t } = useI18n();
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>{t("infra.k8s.col.name")}</TableHead>
          <TableHead className="w-[140px]">{t("infra.k8s.col.status")}</TableHead>
          <TableHead className="w-[68px]">{t("infra.k8s.col.ready")}</TableHead>
          <TableHead className="w-[72px]">{t("infra.k8s.col.restarts")}</TableHead>
          <TableHead className="w-[150px]">{t("infra.k8s.col.resources")}</TableHead>
          <TableHead className="w-[140px]">{t("infra.k8s.col.node")}</TableHead>
          <TableHead className="w-[96px]">{t("infra.k8s.col.age")}</TableHead>
          <TableHead className="w-[152px] text-right" />
        </TableRow>
      </TableHeader>
      <TableBody>
        {items.map((pod) => (
          <PodRow
            key={`${pod.namespace}/${pod.name}`}
            pod={pod}
            showNamespace={showNamespace}
            canManage={canManage}
            canReadLogs={canReadLogs}
            canPodExec={canPodExec}
            onInspect={onInspect}
            onOpenTerminal={onOpenTerminal}
            onDelete={onDelete}
            formatRelative={formatRelative}
          />
        ))}
      </TableBody>
    </Table>
  );
});

const PodRow = memo(function PodRow({
  pod,
  showNamespace,
  canManage,
  canReadLogs,
  canPodExec,
  onInspect,
  onOpenTerminal,
  onDelete,
  formatRelative,
}: {
  pod: KubePodItem;
  showNamespace: boolean;
  canManage: boolean;
  canReadLogs: boolean;
  canPodExec: boolean;
  onInspect: (target: InspectorTarget) => void;
  onOpenTerminal: (namespace: string, pod: string, container?: string) => void;
  onDelete: (namespace: string, name: string) => void;
  formatRelative: (iso: string) => string;
}) {
  const { t } = useI18n();
  const statusLabel = pod.deleting ? "Terminating" : pod.waiting_reason || pod.phase;
  const isNormalWaiting =
    pod.waiting_reason === "ContainerCreating" || pod.waiting_reason === "PodInitializing";
  const tone: "ok" | "warn" | "err" | "off" = pod.deleting
    ? "warn"
    : pod.phase === "Running" && pod.ready && !pod.waiting_reason
      ? "ok"
      : pod.phase === "Succeeded"
        ? "off"
        : pod.phase === "Failed" || (Boolean(pod.waiting_reason) && !isNormalWaiting)
          ? "err"
          : "warn";

  return (
    <TableRow
      className="cursor-pointer transition-colors hover:bg-surface-2/70"
      onClick={() => onInspect({ kind: "pods", namespace: pod.namespace, name: pod.name })}
    >
      <ResourceNameCell
        name={pod.name}
        meta={
          <div className="flex items-center gap-1.5 text-micro text-ink-4">
            {showNamespace ? <span className="font-mono">{pod.namespace}</span> : null}
            {pod.pod_ip ? <span className="font-mono">{pod.pod_ip}</span> : null}
          </div>
        }
      />
      <TableCell>
        <span className="inline-flex items-center gap-1.5 text-mini text-ink-2">
          <StatusDot tone={tone} />
          <span className={cn(tone === "err" && "text-err font-medium")}>{statusLabel}</span>
        </span>
      </TableCell>
      <TableCell className="font-mono text-mini tabular-nums text-ink-2">
        {pod.ready_containers}/{pod.total_containers}
      </TableCell>
      <TableCell>
        <span className={cn("font-mono text-mini tabular-nums", pod.restarts > 0 ? "font-semibold text-warn" : "text-ink-3")}>
          {pod.restarts}
        </span>
      </TableCell>
      <TableCell className="font-mono text-micro tabular-nums text-ink-3">
        {pod.cpu_millicores != null || pod.memory_bytes != null
          ? `${formatKubeCpu(pod.cpu_millicores)} · ${formatKubeMemory(pod.memory_bytes)}`
          : "—"}
      </TableCell>
      <TableCell className="max-w-[140px] truncate font-mono text-micro text-ink-3" title={pod.node}>
        {pod.node || "—"}
      </TableCell>
      <TableCell className="text-micro text-ink-3">
        {pod.created_at ? formatRelative(pod.created_at) : "—"}
      </TableCell>
      <ResourceActionsCell
        leading={
          <>
            {canReadLogs ? (
              <Button
                size="icon-xs"
                variant="ghost"
                title={t("infra.k8s.action.logs")}
                aria-label={t("infra.k8s.action.logs")}
                onClick={() => onInspect({ kind: "pods", namespace: pod.namespace, name: pod.name, initialTab: "logs" })}
              >
                <ScrollText className="h-3.5 w-3.5" aria-hidden="true" />
              </Button>
            ) : null}
            {canPodExec ? (
              <Button
                size="icon-xs"
                variant="ghost"
                title={t("infra.k8s.action.exec")}
                aria-label={t("infra.k8s.action.exec")}
                onClick={() => onOpenTerminal(pod.namespace, pod.name, pod.containers?.[0]?.name)}
              >
                <TerminalSquare className="h-3.5 w-3.5" aria-hidden="true" />
              </Button>
            ) : null}
          </>
        }
        onInspectYaml={() => onInspect({ kind: "pods", namespace: pod.namespace, name: pod.name, initialTab: "yaml" })}
        canDelete={canManage}
        onDelete={() => onDelete(pod.namespace, pod.name)}
      />
    </TableRow>
  );
});
