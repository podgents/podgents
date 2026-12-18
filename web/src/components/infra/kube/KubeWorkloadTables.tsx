import { memo } from "react";
import { RotateCw, SlidersHorizontal } from "lucide-react";

import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { StatusDot } from "@/components/ui/pill";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useI18n } from "@/lib/i18n";
import type {
  KubeDaemonSetItem,
  KubeDeploymentItem,
  KubeStatefulSetItem,
} from "@/lib/kube";
import { ResourceActionsCell, ResourceNameCell } from "./KubeTablePrimitives";
import type { InspectorTarget } from "./ResourceInspectorSheet";

type ReplicaWorkloadItem = KubeDeploymentItem | KubeStatefulSetItem;

/** Renders the shared table for Deployments and StatefulSets. */
export const ReplicaWorkloadTable = memo(function ReplicaWorkloadTable({
  kind,
  items,
  showNamespace,
  canManage,
  busyKey,
  onInspect,
  onScale,
  onRestart,
  onDelete,
  formatRelative,
}: {
  kind: "deployments" | "statefulsets";
  items: ReplicaWorkloadItem[];
  showNamespace: boolean;
  canManage: boolean;
  busyKey: string | null;
  onInspect: (target: InspectorTarget) => void;
  onScale: (item: ReplicaWorkloadItem) => void;
  onRestart: (ns: string, name: string) => void;
  onDelete: (ns: string, name: string) => void;
  formatRelative: (iso: string) => string;
}) {
  const { t } = useI18n();
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>{t("infra.k8s.col.name")}</TableHead>
          <TableHead className="w-[110px]">{t("infra.k8s.col.ready")}</TableHead>
          <TableHead>{t("infra.k8s.col.images")}</TableHead>
          <TableHead className="w-[100px]">{t("infra.k8s.col.age")}</TableHead>
          <TableHead className="w-[148px] text-right" />
        </TableRow>
      </TableHeader>
      <TableBody>
        {items.map((item) => (
          <ReplicaWorkloadRow
            key={`${item.namespace}/${item.name}`}
            kind={kind}
            item={item}
            showNamespace={showNamespace}
            canManage={canManage}
            restarting={busyKey === `restart:${item.namespace}/${item.name}`}
            onInspect={onInspect}
            onScale={onScale}
            onRestart={onRestart}
            onDelete={onDelete}
            formatRelative={formatRelative}
          />
        ))}
      </TableBody>
    </Table>
  );
});

const ReplicaWorkloadRow = memo(function ReplicaWorkloadRow({
  kind,
  item,
  showNamespace,
  canManage,
  restarting,
  onInspect,
  onScale,
  onRestart,
  onDelete,
  formatRelative,
}: {
  kind: "deployments" | "statefulsets";
  item: ReplicaWorkloadItem;
  showNamespace: boolean;
  canManage: boolean;
  restarting: boolean;
  onInspect: (target: InspectorTarget) => void;
  onScale: (item: ReplicaWorkloadItem) => void;
  onRestart: (ns: string, name: string) => void;
  onDelete: (ns: string, name: string) => void;
  formatRelative: (iso: string) => string;
}) {
  const { t } = useI18n();
  const healthy = item.desired_replicas === 0 || item.ready_replicas >= item.desired_replicas;
  const imagesText = item.images.join(", ");

  return (
    <TableRow
      className="cursor-pointer transition-colors hover:bg-surface-2/70"
      onClick={() => onInspect({ kind, namespace: item.namespace, name: item.name })}
    >
      <ResourceNameCell name={item.name} namespace={item.namespace} showNamespace={showNamespace} />
      <TableCell>
        <span className="inline-flex items-center gap-1.5 font-mono text-mini tabular-nums">
          <StatusDot tone={item.desired_replicas === 0 ? "off" : healthy ? "ok" : "warn"} />
          {item.ready_replicas}/{item.desired_replicas}
        </span>
      </TableCell>
      <TableCell className="max-w-[320px] truncate font-mono text-micro text-ink-3" title={imagesText}>
        {imagesText || "—"}
      </TableCell>
      <TableCell className="text-micro text-ink-3">
        {item.created_at ? formatRelative(item.created_at) : "—"}
      </TableCell>
      <ResourceActionsCell
        leading={
          canManage ? (
            <>
              <Button
                size="icon-xs"
                variant="ghost"
                title={t("infra.k8s.action.scale")}
                aria-label={t("infra.k8s.action.scale")}
                onClick={() => onScale(item)}
              >
                <SlidersHorizontal className="h-3.5 w-3.5" aria-hidden="true" />
              </Button>
              <Button
                size="icon-xs"
                variant="ghost"
                disabled={restarting}
                title={t("infra.k8s.action.restart")}
                aria-label={t("infra.k8s.action.restart")}
                onClick={() => onRestart(item.namespace, item.name)}
              >
                {restarting ? <MosaicSpinner size={12} /> : <RotateCw className="h-3.5 w-3.5" aria-hidden="true" />}
              </Button>
            </>
          ) : null
        }
        onInspectYaml={() => onInspect({ kind, namespace: item.namespace, name: item.name, initialTab: "yaml" })}
        canDelete={canManage}
        onDelete={() => onDelete(item.namespace, item.name)}
      />
    </TableRow>
  );
});

/** Renders the Kubernetes DaemonSets table. */
export const DaemonSetsTable = memo(function DaemonSetsTable({
  items,
  showNamespace,
  canManage,
  busyKey,
  onInspect,
  onRestart,
  onDelete,
  formatRelative,
}: {
  items: KubeDaemonSetItem[];
  showNamespace: boolean;
  canManage: boolean;
  busyKey: string | null;
  onInspect: (target: InspectorTarget) => void;
  onRestart: (ns: string, name: string) => void;
  onDelete: (ns: string, name: string) => void;
  formatRelative: (iso: string) => string;
}) {
  const { t } = useI18n();
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>{t("infra.k8s.col.name")}</TableHead>
          <TableHead className="w-[110px]">{t("infra.k8s.col.ready")}</TableHead>
          <TableHead>{t("infra.k8s.col.images")}</TableHead>
          <TableHead className="w-[100px]">{t("infra.k8s.col.age")}</TableHead>
          <TableHead className="w-[116px] text-right" />
        </TableRow>
      </TableHeader>
      <TableBody>
        {items.map((item) => (
          <DaemonSetRow
            key={`${item.namespace}/${item.name}`}
            item={item}
            showNamespace={showNamespace}
            canManage={canManage}
            restarting={busyKey === `restart:${item.namespace}/${item.name}`}
            onInspect={onInspect}
            onRestart={onRestart}
            onDelete={onDelete}
            formatRelative={formatRelative}
          />
        ))}
      </TableBody>
    </Table>
  );
});

const DaemonSetRow = memo(function DaemonSetRow({
  item,
  showNamespace,
  canManage,
  restarting,
  onInspect,
  onRestart,
  onDelete,
  formatRelative,
}: {
  item: KubeDaemonSetItem;
  showNamespace: boolean;
  canManage: boolean;
  restarting: boolean;
  onInspect: (target: InspectorTarget) => void;
  onRestart: (ns: string, name: string) => void;
  onDelete: (ns: string, name: string) => void;
  formatRelative: (iso: string) => string;
}) {
  const { t } = useI18n();
  return (
    <TableRow
      className="cursor-pointer transition-colors hover:bg-surface-2/70"
      onClick={() => onInspect({ kind: "daemonsets", namespace: item.namespace, name: item.name })}
    >
      <ResourceNameCell name={item.name} namespace={item.namespace} showNamespace={showNamespace} />
      <TableCell>
        <span className="inline-flex items-center gap-1.5 font-mono text-mini tabular-nums">
          <StatusDot tone={item.ready >= item.desired ? "ok" : "warn"} />
          {item.ready}/{item.desired}
        </span>
      </TableCell>
      <TableCell className="max-w-[320px] truncate font-mono text-micro text-ink-3">
        {item.images.join(", ") || "—"}
      </TableCell>
      <TableCell className="text-micro text-ink-3">
        {item.created_at ? formatRelative(item.created_at) : "—"}
      </TableCell>
      <ResourceActionsCell
        leading={
          canManage ? (
            <Button
              size="icon-xs"
              variant="ghost"
              disabled={restarting}
              title={t("infra.k8s.action.restart")}
              aria-label={t("infra.k8s.action.restart")}
              onClick={() => onRestart(item.namespace, item.name)}
            >
              {restarting ? <MosaicSpinner size={12} /> : <RotateCw className="h-3.5 w-3.5" aria-hidden="true" />}
            </Button>
          ) : null
        }
        onInspectYaml={() => onInspect({ kind: "daemonsets", namespace: item.namespace, name: item.name, initialTab: "yaml" })}
        canDelete={canManage}
        onDelete={() => onDelete(item.namespace, item.name)}
      />
    </TableRow>
  );
});
