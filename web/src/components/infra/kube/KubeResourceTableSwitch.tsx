import { memo } from "react";

import type {
  KubeConfigMapItem,
  KubeCronJobItem,
  KubeDaemonSetItem,
  KubeDeploymentItem,
  KubeEventItem,
  KubeIngressItem,
  KubeJobItem,
  KubeNamespaceItem,
  KubeNodeItem,
  KubePVCItem,
  KubePodItem,
  KubeResourceKind,
  KubeSecretItem,
  KubeServiceItem,
  KubeStatefulSetItem,
} from "@/lib/kube";
import { EventsTable, LiveNodesTable, NamespacesTable } from "./KubeClusterTables";
import { CronJobsTable, JobsTable } from "./KubeJobTables";
import { ConfigMapsTable, IngressesTable, PVCsTable, SecretsTable, ServicesTable } from "./KubeNetworkConfigTables";
import { PodsTable } from "./KubePodsTable";
import { DaemonSetsTable, ReplicaWorkloadTable } from "./KubeWorkloadTables";
import type { InspectorTarget } from "./ResourceInspectorSheet";

/** Dispatches the active Kubernetes resource kind to its corresponding memoized table. */
export const KubeResourceTableSwitch = memo(function KubeResourceTableSwitch({
  kind,
  items,
  showNamespace,
  canManage,
  canReadLogs,
  canPodExec,
  busyKey,
  onInspect,
  onOpenTerminal,
  onScaleDeployment,
  onScaleStatefulSet,
  onRestartDeployment,
  onRestartStatefulSet,
  onRestartDaemonSet,
  onTriggerCronJob,
  onDeleteNamespaced,
  onDeleteNamespace,
  onToggleCordon,
  onSelectNamespace,
  formatRelative,
}: {
  kind: KubeResourceKind;
  items: Record<string, unknown>[];
  showNamespace: boolean;
  canManage: boolean;
  canReadLogs: boolean;
  canPodExec: boolean;
  busyKey: string | null;
  onInspect: (target: InspectorTarget) => void;
  onOpenTerminal: (namespace: string, pod: string, container?: string) => void;
  onScaleDeployment: (item: KubeDeploymentItem | KubeStatefulSetItem) => void;
  onScaleStatefulSet: (item: KubeDeploymentItem | KubeStatefulSetItem) => void;
  onRestartDeployment: (ns: string, name: string) => void;
  onRestartStatefulSet: (ns: string, name: string) => void;
  onRestartDaemonSet: (ns: string, name: string) => void;
  onTriggerCronJob: (ns: string, name: string) => void;
  onDeleteNamespaced: (ns: string, name: string) => void;
  onDeleteNamespace: (name: string) => void;
  onToggleCordon: (nodeName: string, unschedulable: boolean) => void;
  onSelectNamespace: (ns: string) => void;
  formatRelative: (iso: string) => string;
}) {
  switch (kind) {
    case "pods":
      return (
        <PodsTable
          items={items as unknown as KubePodItem[]}
          showNamespace={showNamespace}
          canManage={canManage}
          canReadLogs={canReadLogs}
          canPodExec={canPodExec}
          onInspect={onInspect}
          onOpenTerminal={onOpenTerminal}
          onDelete={onDeleteNamespaced}
          formatRelative={formatRelative}
        />
      );
    case "deployments":
      return (
        <ReplicaWorkloadTable
          kind="deployments"
          items={items as unknown as KubeDeploymentItem[]}
          showNamespace={showNamespace}
          canManage={canManage}
          busyKey={busyKey}
          onInspect={onInspect}
          onScale={onScaleDeployment}
          onRestart={onRestartDeployment}
          onDelete={onDeleteNamespaced}
          formatRelative={formatRelative}
        />
      );
    case "statefulsets":
      return (
        <ReplicaWorkloadTable
          kind="statefulsets"
          items={items as unknown as KubeStatefulSetItem[]}
          showNamespace={showNamespace}
          canManage={canManage}
          busyKey={busyKey}
          onInspect={onInspect}
          onScale={onScaleStatefulSet}
          onRestart={onRestartStatefulSet}
          onDelete={onDeleteNamespaced}
          formatRelative={formatRelative}
        />
      );
    case "daemonsets":
      return (
        <DaemonSetsTable
          items={items as unknown as KubeDaemonSetItem[]}
          showNamespace={showNamespace}
          canManage={canManage}
          busyKey={busyKey}
          onInspect={onInspect}
          onRestart={onRestartDaemonSet}
          onDelete={onDeleteNamespaced}
          formatRelative={formatRelative}
        />
      );
    case "jobs":
      return (
        <JobsTable
          items={items as unknown as KubeJobItem[]}
          showNamespace={showNamespace}
          canManage={canManage}
          onInspect={onInspect}
          onDelete={onDeleteNamespaced}
          formatRelative={formatRelative}
        />
      );
    case "cronjobs":
      return (
        <CronJobsTable
          items={items as unknown as KubeCronJobItem[]}
          showNamespace={showNamespace}
          canManage={canManage}
          busyKey={busyKey}
          onInspect={onInspect}
          onTrigger={onTriggerCronJob}
          onDelete={onDeleteNamespaced}
          formatRelative={formatRelative}
        />
      );
    case "services":
      return (
        <ServicesTable
          items={items as unknown as KubeServiceItem[]}
          showNamespace={showNamespace}
          canManage={canManage}
          onInspect={onInspect}
          onDelete={onDeleteNamespaced}
          formatRelative={formatRelative}
        />
      );
    case "ingresses":
      return (
        <IngressesTable
          items={items as unknown as KubeIngressItem[]}
          showNamespace={showNamespace}
          canManage={canManage}
          onInspect={onInspect}
          onDelete={onDeleteNamespaced}
          formatRelative={formatRelative}
        />
      );
    case "configmaps":
      return (
        <ConfigMapsTable
          items={items as unknown as KubeConfigMapItem[]}
          showNamespace={showNamespace}
          canManage={canManage}
          onInspect={onInspect}
          onDelete={onDeleteNamespaced}
          formatRelative={formatRelative}
        />
      );
    case "secrets":
      return (
        <SecretsTable
          items={items as unknown as KubeSecretItem[]}
          showNamespace={showNamespace}
          canManage={canManage}
          onInspect={onInspect}
          onDelete={onDeleteNamespaced}
          formatRelative={formatRelative}
        />
      );
    case "pvcs":
      return (
        <PVCsTable
          items={items as unknown as KubePVCItem[]}
          showNamespace={showNamespace}
          canManage={canManage}
          onInspect={onInspect}
          onDelete={onDeleteNamespaced}
          formatRelative={formatRelative}
        />
      );
    case "nodes":
      return (
        <LiveNodesTable
          items={items as unknown as KubeNodeItem[]}
          canManage={canManage}
          onInspect={onInspect}
          onToggleCordon={onToggleCordon}
          formatRelative={formatRelative}
        />
      );
    case "namespaces":
      return (
        <NamespacesTable
          items={items as unknown as KubeNamespaceItem[]}
          canManage={canManage}
          onInspect={onInspect}
          onSelectNamespace={onSelectNamespace}
          onDelete={onDeleteNamespace}
          formatRelative={formatRelative}
        />
      );
    default:
      return (
        <EventsTable
          items={items as unknown as KubeEventItem[]}
          showNamespace={showNamespace}
          onInspect={onInspect}
          formatRelative={formatRelative}
        />
      );
  }
});
