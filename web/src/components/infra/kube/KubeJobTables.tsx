import { memo } from "react";
import { Play } from "lucide-react";

import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { Pill } from "@/components/ui/pill";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useI18n } from "@/lib/i18n";
import type { KubeCronJobItem, KubeJobItem } from "@/lib/kube";
import { ResourceActionsCell, ResourceNameCell } from "./KubeTablePrimitives";
import type { InspectorTarget } from "./ResourceInspectorSheet";

/** Renders the Kubernetes Jobs table. */
export const JobsTable = memo(function JobsTable({
  items,
  showNamespace,
  canManage,
  onInspect,
  onDelete,
  formatRelative,
}: {
  items: KubeJobItem[];
  showNamespace: boolean;
  canManage: boolean;
  onInspect: (target: InspectorTarget) => void;
  onDelete: (ns: string, name: string) => void;
  formatRelative: (iso: string) => string;
}) {
  const { t } = useI18n();
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>{t("infra.k8s.col.name")}</TableHead>
          <TableHead className="w-[110px]">{t("infra.k8s.col.status")}</TableHead>
          <TableHead className="w-[110px]">{t("infra.k8s.col.completions")}</TableHead>
          <TableHead className="w-[100px]">{t("infra.k8s.col.age")}</TableHead>
          <TableHead className="w-[84px] text-right" />
        </TableRow>
      </TableHeader>
      <TableBody>
        {items.map((item) => (
          <JobRow
            key={`${item.namespace}/${item.name}`}
            item={item}
            showNamespace={showNamespace}
            canManage={canManage}
            onInspect={onInspect}
            onDelete={onDelete}
            formatRelative={formatRelative}
          />
        ))}
      </TableBody>
    </Table>
  );
});

const JobRow = memo(function JobRow({
  item,
  showNamespace,
  canManage,
  onInspect,
  onDelete,
  formatRelative,
}: {
  item: KubeJobItem;
  showNamespace: boolean;
  canManage: boolean;
  onInspect: (target: InspectorTarget) => void;
  onDelete: (ns: string, name: string) => void;
  formatRelative: (iso: string) => string;
}) {
  return (
    <TableRow
      className="cursor-pointer transition-colors hover:bg-surface-2/70"
      onClick={() => onInspect({ kind: "jobs", namespace: item.namespace, name: item.name })}
    >
      <ResourceNameCell name={item.name} namespace={item.namespace} showNamespace={showNamespace} />
      <TableCell>
        <Pill tone={item.status === "Complete" ? "ok" : item.status === "Failed" ? "err" : "warn"} size="sm">
          {item.status}
        </Pill>
      </TableCell>
      <TableCell className="font-mono text-mini tabular-nums text-ink-2">
        {item.succeeded}/{item.completions}
      </TableCell>
      <TableCell className="text-micro text-ink-3">
        {item.created_at ? formatRelative(item.created_at) : "—"}
      </TableCell>
      <ResourceActionsCell
        onInspectYaml={() => onInspect({ kind: "jobs", namespace: item.namespace, name: item.name, initialTab: "yaml" })}
        canDelete={canManage}
        onDelete={() => onDelete(item.namespace, item.name)}
      />
    </TableRow>
  );
});

/** Renders the Kubernetes CronJobs table. */
export const CronJobsTable = memo(function CronJobsTable({
  items,
  showNamespace,
  canManage,
  busyKey,
  onInspect,
  onTrigger,
  onDelete,
  formatRelative,
}: {
  items: KubeCronJobItem[];
  showNamespace: boolean;
  canManage: boolean;
  busyKey: string | null;
  onInspect: (target: InspectorTarget) => void;
  onTrigger: (ns: string, name: string) => void;
  onDelete: (ns: string, name: string) => void;
  formatRelative: (iso: string) => string;
}) {
  const { t } = useI18n();
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>{t("infra.k8s.col.name")}</TableHead>
          <TableHead className="w-[150px]">{t("infra.k8s.col.schedule")}</TableHead>
          <TableHead className="w-[100px]">{t("infra.k8s.col.status")}</TableHead>
          <TableHead className="w-[120px]">{t("infra.k8s.col.lastSchedule")}</TableHead>
          <TableHead className="w-[116px] text-right" />
        </TableRow>
      </TableHeader>
      <TableBody>
        {items.map((item) => (
          <CronJobRow
            key={`${item.namespace}/${item.name}`}
            item={item}
            showNamespace={showNamespace}
            canManage={canManage}
            triggering={busyKey === `trigger:${item.namespace}/${item.name}`}
            onInspect={onInspect}
            onTrigger={onTrigger}
            onDelete={onDelete}
            formatRelative={formatRelative}
          />
        ))}
      </TableBody>
    </Table>
  );
});

const CronJobRow = memo(function CronJobRow({
  item,
  showNamespace,
  canManage,
  triggering,
  onInspect,
  onTrigger,
  onDelete,
  formatRelative,
}: {
  item: KubeCronJobItem;
  showNamespace: boolean;
  canManage: boolean;
  triggering: boolean;
  onInspect: (target: InspectorTarget) => void;
  onTrigger: (ns: string, name: string) => void;
  onDelete: (ns: string, name: string) => void;
  formatRelative: (iso: string) => string;
}) {
  const { t } = useI18n();
  return (
    <TableRow
      className="cursor-pointer transition-colors hover:bg-surface-2/70"
      onClick={() => onInspect({ kind: "cronjobs", namespace: item.namespace, name: item.name })}
    >
      <ResourceNameCell name={item.name} namespace={item.namespace} showNamespace={showNamespace} />
      <TableCell className="font-mono text-mini text-ink-2">{item.schedule}</TableCell>
      <TableCell>
        <Pill tone={item.suspend ? "neutral" : "ok"} size="sm">
          {item.suspend ? t("infra.k8s.status.suspended") : t("infra.k8s.status.active")}
        </Pill>
      </TableCell>
      <TableCell className="text-micro text-ink-3">
        {item.last_schedule_time ? formatRelative(item.last_schedule_time) : "—"}
      </TableCell>
      <ResourceActionsCell
        leading={
          canManage ? (
            <Button
              size="icon-xs"
              variant="ghost"
              disabled={triggering}
              title={t("infra.k8s.action.trigger")}
              aria-label={t("infra.k8s.action.trigger")}
              onClick={() => onTrigger(item.namespace, item.name)}
            >
              {triggering ? <MosaicSpinner size={12} /> : <Play className="h-3.5 w-3.5" aria-hidden="true" />}
            </Button>
          ) : null
        }
        onInspectYaml={() => onInspect({ kind: "cronjobs", namespace: item.namespace, name: item.name, initialTab: "yaml" })}
        canDelete={canManage}
        onDelete={() => onDelete(item.namespace, item.name)}
      />
    </TableRow>
  );
});
