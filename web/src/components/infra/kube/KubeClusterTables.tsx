import { memo, useMemo } from "react";
import { Filter, Lock, LockOpen } from "lucide-react";

import { Button } from "@/components/ui/button";
import { Pill, StatusDot, Tag } from "@/components/ui/pill";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";
import {
  formatKubeCpu,
  formatKubeMemory,
  mapEventKindToResource,
  type KubeEventItem,
  type KubeNamespaceItem,
  type KubeNodeItem,
} from "@/lib/kube";
import { KeyTagList, ResourceActionsCell, ResourceNameCell } from "./KubeTablePrimitives";
import type { InspectorTarget } from "./ResourceInspectorSheet";

const PROTECTED_NS = new Set(["default", "kube-system", "kube-public", "kube-node-lease"]);

/** Renders the live Kubernetes Nodes table. */
export const LiveNodesTable = memo(function LiveNodesTable({
  items,
  canManage,
  onInspect,
  onToggleCordon,
  formatRelative,
}: {
  items: KubeNodeItem[];
  canManage: boolean;
  onInspect: (target: InspectorTarget) => void;
  onToggleCordon: (nodeName: string, unschedulable: boolean) => void;
  formatRelative: (iso: string) => string;
}) {
  const { t } = useI18n();
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>{t("infra.k8s.col.name")}</TableHead>
          <TableHead className="w-[140px]">{t("infra.k8s.col.status")}</TableHead>
          <TableHead className="w-[180px]">{t("infra.k8s.col.resources")}</TableHead>
          <TableHead className="w-[130px]">Kubelet</TableHead>
          <TableHead className="w-[100px]">{t("infra.k8s.col.age")}</TableHead>
          <TableHead className="w-[116px] text-right" />
        </TableRow>
      </TableHeader>
      <TableBody>
        {items.map((node) => (
          <LiveNodeRow
            key={node.name}
            node={node}
            canManage={canManage}
            onInspect={onInspect}
            onToggleCordon={onToggleCordon}
            formatRelative={formatRelative}
          />
        ))}
      </TableBody>
    </Table>
  );
});

const LiveNodeRow = memo(function LiveNodeRow({
  node,
  canManage,
  onInspect,
  onToggleCordon,
  formatRelative,
}: {
  node: KubeNodeItem;
  canManage: boolean;
  onInspect: (target: InspectorTarget) => void;
  onToggleCordon: (nodeName: string, unschedulable: boolean) => void;
  formatRelative: (iso: string) => string;
}) {
  const { t } = useI18n();
  const cordonLabel = node.schedulable ? t("infra.k8s.action.cordon") : t("infra.k8s.action.uncordon");

  return (
    <TableRow
      className="cursor-pointer transition-colors hover:bg-surface-2/70"
      onClick={() => onInspect({ kind: "nodes", name: node.name })}
    >
      <ResourceNameCell
        name={node.name}
        badge={
          <Tag className="h-[18px] text-micro">
            {node.role === "control_plane" ? t("infra.node.roleShort.controlPlane") : t("infra.node.roleShort.worker")}
          </Tag>
        }
        meta={
          <span className="font-mono text-micro text-ink-4">
            {[node.internal_ip, node.os_image].filter(Boolean).join(" · ") || "—"}
          </span>
        }
      />
      <TableCell>
        <div className="flex flex-wrap items-center gap-1.5">
          <StatusDot tone={node.ready ? "ok" : "err"} />
          <span className="text-mini text-ink-2">{node.ready ? t("infra.node.ready") : t("infra.node.notReady")}</span>
          {!node.schedulable ? <Pill tone="warn" size="sm">{t("infra.node.unschedulable")}</Pill> : null}
        </div>
      </TableCell>
      <TableCell className="font-mono text-micro tabular-nums text-ink-2">
        {node.usage_cpu_millicores != null
          ? `${formatKubeCpu(node.usage_cpu_millicores)}/${formatKubeCpu(node.allocatable_cpu_millicores)} · ${formatKubeMemory(node.usage_memory_bytes)}/${formatKubeMemory(node.allocatable_memory_bytes)}`
          : `${formatKubeCpu(node.capacity_cpu_millicores)} · ${formatKubeMemory(node.capacity_memory_bytes)}`}
      </TableCell>
      <TableCell className="font-mono text-micro text-ink-3">{node.kubelet_version || "—"}</TableCell>
      <TableCell className="text-micro text-ink-3">
        {node.created_at ? formatRelative(node.created_at) : "—"}
      </TableCell>
      <ResourceActionsCell
        leading={
          canManage ? (
            <Button
              size="icon-xs"
              variant="ghost"
              title={cordonLabel}
              aria-label={cordonLabel}
              onClick={() => onToggleCordon(node.name, node.schedulable)}
            >
              {node.schedulable ? (
                <Lock className="h-3.5 w-3.5" aria-hidden="true" />
              ) : (
                <LockOpen className="h-3.5 w-3.5 text-warn" aria-hidden="true" />
              )}
            </Button>
          ) : null
        }
        onInspectYaml={() => onInspect({ kind: "nodes", name: node.name, initialTab: "yaml" })}
      />
    </TableRow>
  );
});

/** Renders the Kubernetes Namespaces table. */
export const NamespacesTable = memo(function NamespacesTable({
  items,
  canManage,
  onInspect,
  onSelectNamespace,
  onDelete,
  formatRelative,
}: {
  items: KubeNamespaceItem[];
  canManage: boolean;
  onInspect: (target: InspectorTarget) => void;
  onSelectNamespace: (ns: string) => void;
  onDelete: (name: string) => void;
  formatRelative: (iso: string) => string;
}) {
  const { t } = useI18n();
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>{t("infra.k8s.col.name")}</TableHead>
          <TableHead className="w-[110px]">{t("infra.k8s.col.status")}</TableHead>
          <TableHead>{t("infra.k8s.col.labels")}</TableHead>
          <TableHead className="w-[100px]">{t("infra.k8s.col.age")}</TableHead>
          <TableHead className="w-[132px] text-right" />
        </TableRow>
      </TableHeader>
      <TableBody>
        {items.map((item) => (
          <NamespaceRow
            key={item.name}
            item={item}
            canManage={canManage}
            onInspect={onInspect}
            onSelectNamespace={onSelectNamespace}
            onDelete={onDelete}
            formatRelative={formatRelative}
          />
        ))}
      </TableBody>
    </Table>
  );
});

const NamespaceRow = memo(function NamespaceRow({
  item,
  canManage,
  onInspect,
  onSelectNamespace,
  onDelete,
  formatRelative,
}: {
  item: KubeNamespaceItem;
  canManage: boolean;
  onInspect: (target: InspectorTarget) => void;
  onSelectNamespace: (ns: string) => void;
  onDelete: (name: string) => void;
  formatRelative: (iso: string) => string;
}) {
  const { t } = useI18n();
  const isProtected = PROTECTED_NS.has(item.name);
  const labelTags = useMemo(
    () => Object.entries(item.labels ?? {}).map(([k, v]) => `${k}=${v}`),
    [item.labels],
  );

  return (
    <TableRow
      className="cursor-pointer transition-colors hover:bg-surface-2/70"
      onClick={() => onInspect({ kind: "namespaces", name: item.name })}
    >
      <TableCell className="font-mono text-small font-medium text-ink">{item.name}</TableCell>
      <TableCell>
        <Pill tone={item.status === "Active" ? "ok" : "warn"} size="sm">{item.status}</Pill>
      </TableCell>
      <TableCell>
        <KeyTagList items={labelTags} max={3} />
      </TableCell>
      <TableCell className="text-micro text-ink-3">
        {item.created_at ? formatRelative(item.created_at) : "—"}
      </TableCell>
      <ResourceActionsCell
        leading={
          <Button
            size="icon-xs"
            variant="ghost"
            title={t("infra.k8s.action.filterNamespace")}
            aria-label={t("infra.k8s.action.filterNamespace")}
            onClick={() => onSelectNamespace(item.name)}
          >
            <Filter className="h-3.5 w-3.5" aria-hidden="true" />
          </Button>
        }
        onInspectYaml={() => onInspect({ kind: "namespaces", name: item.name, initialTab: "yaml" })}
        canDelete={canManage && !isProtected}
        onDelete={() => onDelete(item.name)}
      />
    </TableRow>
  );
});

/** Renders the Kubernetes Events table. */
export const EventsTable = memo(function EventsTable({
  items,
  showNamespace,
  onInspect,
  formatRelative,
}: {
  items: KubeEventItem[];
  showNamespace: boolean;
  onInspect: (target: InspectorTarget) => void;
  formatRelative: (iso: string) => string;
}) {
  const { t } = useI18n();
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead className="w-[140px]">{t("infra.k8s.col.reason")}</TableHead>
          <TableHead className="w-[220px]">{t("infra.k8s.col.object")}</TableHead>
          <TableHead>{t("infra.k8s.col.message")}</TableHead>
          <TableHead className="w-[64px]">{t("infra.k8s.col.count")}</TableHead>
          <TableHead className="w-[100px]">{t("infra.k8s.col.lastSeen")}</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {items.map((ev, idx) => (
          <EventRow
            key={`${ev.namespace}/${ev.name}-${idx}`}
            ev={ev}
            showNamespace={showNamespace}
            onInspect={onInspect}
            formatRelative={formatRelative}
          />
        ))}
      </TableBody>
    </Table>
  );
});

const EventRow = memo(function EventRow({
  ev,
  showNamespace,
  onInspect,
  formatRelative,
}: {
  ev: KubeEventItem;
  showNamespace: boolean;
  onInspect: (target: InspectorTarget) => void;
  formatRelative: (iso: string) => string;
}) {
  const targetKind = mapEventKindToResource(ev.involved_kind);
  return (
    <TableRow
      className={cn(targetKind && "cursor-pointer transition-colors hover:bg-surface-2/70")}
      onClick={() => {
        if (!targetKind) return;
        onInspect({
          kind: targetKind,
          namespace: ev.involved_namespace || ev.namespace,
          name: ev.involved_name,
        });
      }}
    >
      <TableCell>
        <Pill tone={ev.type === "Warning" ? "warn" : "neutral"} size="sm">
          {ev.reason || ev.type}
        </Pill>
      </TableCell>
      <TableCell>
        <div className="flex flex-col gap-0.5">
          <span className="font-mono text-mini font-medium text-ink">
            {ev.involved_kind}/{ev.involved_name}
          </span>
          {showNamespace ? (
            <span className="font-mono text-micro text-ink-4">{ev.involved_namespace || ev.namespace}</span>
          ) : null}
        </div>
      </TableCell>
      <TableCell className="max-w-[440px] text-mini text-ink-2">{ev.message}</TableCell>
      <TableCell className="font-mono text-mini tabular-nums text-ink-3">{ev.count}</TableCell>
      <TableCell className="text-micro text-ink-3">
        {ev.last_timestamp ? formatRelative(ev.last_timestamp) : "—"}
      </TableCell>
    </TableRow>
  );
});
