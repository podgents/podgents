import { memo } from "react";

import { Pill, Tag } from "@/components/ui/pill";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useI18n } from "@/lib/i18n";
import type {
  KubeConfigMapItem,
  KubeIngressItem,
  KubePVCItem,
  KubeSecretItem,
  KubeServiceItem,
} from "@/lib/kube";
import { KeyTagList, ResourceActionsCell, ResourceNameCell } from "./KubeTablePrimitives";
import type { InspectorTarget } from "./ResourceInspectorSheet";

interface CommonTableProps<T> {
  items: T[];
  showNamespace: boolean;
  canManage: boolean;
  onInspect: (target: InspectorTarget) => void;
  onDelete: (ns: string, name: string) => void;
  formatRelative: (iso: string) => string;
}

/** Renders the Kubernetes Services table. */
export const ServicesTable = memo(function ServicesTable({
  items,
  showNamespace,
  canManage,
  onInspect,
  onDelete,
  formatRelative,
}: CommonTableProps<KubeServiceItem>) {
  const { t } = useI18n();
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>{t("infra.k8s.col.name")}</TableHead>
          <TableHead className="w-[120px]">{t("infra.k8s.col.type")}</TableHead>
          <TableHead className="w-[140px]">{t("infra.k8s.col.ip")}</TableHead>
          <TableHead>{t("infra.k8s.col.ports")}</TableHead>
          <TableHead className="w-[100px]">{t("infra.k8s.col.age")}</TableHead>
          <TableHead className="w-[84px] text-right" />
        </TableRow>
      </TableHeader>
      <TableBody>
        {items.map((item) => (
          <ServiceRow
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

const ServiceRow = memo(function ServiceRow({
  item,
  showNamespace,
  canManage,
  onInspect,
  onDelete,
  formatRelative,
}: Omit<CommonTableProps<KubeServiceItem>, "items"> & { item: KubeServiceItem }) {
  return (
    <TableRow
      className="cursor-pointer transition-colors hover:bg-surface-2/70"
      onClick={() => onInspect({ kind: "services", namespace: item.namespace, name: item.name })}
    >
      <ResourceNameCell name={item.name} namespace={item.namespace} showNamespace={showNamespace} />
      <TableCell>
        <Tag className="font-mono text-micro">{item.type}</Tag>
      </TableCell>
      <TableCell className="font-mono text-micro text-ink-2">{item.cluster_ip || "—"}</TableCell>
      <TableCell>
        <div className="flex flex-wrap gap-1">
          {item.ports.length > 0
            ? item.ports.map((p) => (
                <Tag key={p} className="font-mono text-micro">
                  {p}
                </Tag>
              ))
            : "—"}
        </div>
      </TableCell>
      <TableCell className="text-micro text-ink-3">
        {item.created_at ? formatRelative(item.created_at) : "—"}
      </TableCell>
      <ResourceActionsCell
        onInspectYaml={() => onInspect({ kind: "services", namespace: item.namespace, name: item.name, initialTab: "yaml" })}
        canDelete={canManage}
        onDelete={() => onDelete(item.namespace, item.name)}
      />
    </TableRow>
  );
});

/** Renders the Kubernetes Ingresses table. */
export const IngressesTable = memo(function IngressesTable({
  items,
  showNamespace,
  canManage,
  onInspect,
  onDelete,
  formatRelative,
}: CommonTableProps<KubeIngressItem>) {
  const { t } = useI18n();
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>{t("infra.k8s.col.name")}</TableHead>
          <TableHead>{t("infra.k8s.col.hosts")}</TableHead>
          <TableHead className="w-[120px]">Class</TableHead>
          <TableHead className="w-[100px]">{t("infra.k8s.col.age")}</TableHead>
          <TableHead className="w-[84px] text-right" />
        </TableRow>
      </TableHeader>
      <TableBody>
        {items.map((item) => (
          <IngressRow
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

const IngressRow = memo(function IngressRow({
  item,
  showNamespace,
  canManage,
  onInspect,
  onDelete,
  formatRelative,
}: Omit<CommonTableProps<KubeIngressItem>, "items"> & { item: KubeIngressItem }) {
  return (
    <TableRow
      className="cursor-pointer transition-colors hover:bg-surface-2/70"
      onClick={() => onInspect({ kind: "ingresses", namespace: item.namespace, name: item.name })}
    >
      <ResourceNameCell
        name={item.name}
        namespace={item.namespace}
        showNamespace={showNamespace}
        badge={item.tls ? <Pill tone="ok" size="sm">TLS</Pill> : undefined}
      />
      <TableCell className="max-w-[360px] truncate font-mono text-micro text-ink-2" title={item.backends.join("\n")}>
        {item.backends.length > 0 ? item.backends[0] : item.hosts.join(", ") || "—"}
        {item.backends.length > 1 ? <span className="ml-1 text-ink-4">+{item.backends.length - 1}</span> : null}
      </TableCell>
      <TableCell className="font-mono text-micro text-ink-3">{item.ingress_class || "—"}</TableCell>
      <TableCell className="text-micro text-ink-3">
        {item.created_at ? formatRelative(item.created_at) : "—"}
      </TableCell>
      <ResourceActionsCell
        onInspectYaml={() => onInspect({ kind: "ingresses", namespace: item.namespace, name: item.name, initialTab: "yaml" })}
        canDelete={canManage}
        onDelete={() => onDelete(item.namespace, item.name)}
      />
    </TableRow>
  );
});

/** Renders the Kubernetes ConfigMaps table. */
export const ConfigMapsTable = memo(function ConfigMapsTable({
  items,
  showNamespace,
  canManage,
  onInspect,
  onDelete,
  formatRelative,
}: CommonTableProps<KubeConfigMapItem>) {
  const { t } = useI18n();
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>{t("infra.k8s.col.name")}</TableHead>
          <TableHead>{t("infra.k8s.col.keys")}</TableHead>
          <TableHead className="w-[100px]">{t("infra.k8s.col.age")}</TableHead>
          <TableHead className="w-[84px] text-right" />
        </TableRow>
      </TableHeader>
      <TableBody>
        {items.map((item) => (
          <ConfigMapRow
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

const ConfigMapRow = memo(function ConfigMapRow({
  item,
  showNamespace,
  canManage,
  onInspect,
  onDelete,
  formatRelative,
}: Omit<CommonTableProps<KubeConfigMapItem>, "items"> & { item: KubeConfigMapItem }) {
  return (
    <TableRow
      className="cursor-pointer transition-colors hover:bg-surface-2/70"
      onClick={() => onInspect({ kind: "configmaps", namespace: item.namespace, name: item.name })}
    >
      <ResourceNameCell name={item.name} namespace={item.namespace} showNamespace={showNamespace} />
      <TableCell>
        <KeyTagList items={item.keys} max={4} />
      </TableCell>
      <TableCell className="text-micro text-ink-3">
        {item.created_at ? formatRelative(item.created_at) : "—"}
      </TableCell>
      <ResourceActionsCell
        onInspectYaml={() => onInspect({ kind: "configmaps", namespace: item.namespace, name: item.name, initialTab: "yaml" })}
        canDelete={canManage}
        onDelete={() => onDelete(item.namespace, item.name)}
      />
    </TableRow>
  );
});

/** Renders the Kubernetes Secrets table. */
export const SecretsTable = memo(function SecretsTable({
  items,
  showNamespace,
  canManage,
  onInspect,
  onDelete,
  formatRelative,
}: CommonTableProps<KubeSecretItem>) {
  const { t } = useI18n();
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>{t("infra.k8s.col.name")}</TableHead>
          <TableHead className="w-[180px]">{t("infra.k8s.col.type")}</TableHead>
          <TableHead>{t("infra.k8s.col.keys")}</TableHead>
          <TableHead className="w-[100px]">{t("infra.k8s.col.age")}</TableHead>
          <TableHead className="w-[84px] text-right" />
        </TableRow>
      </TableHeader>
      <TableBody>
        {items.map((item) => (
          <SecretRow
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

const SecretRow = memo(function SecretRow({
  item,
  showNamespace,
  canManage,
  onInspect,
  onDelete,
  formatRelative,
}: Omit<CommonTableProps<KubeSecretItem>, "items"> & { item: KubeSecretItem }) {
  return (
    <TableRow
      className="cursor-pointer transition-colors hover:bg-surface-2/70"
      onClick={() => onInspect({ kind: "secrets", namespace: item.namespace, name: item.name })}
    >
      <ResourceNameCell name={item.name} namespace={item.namespace} showNamespace={showNamespace} />
      <TableCell className="font-mono text-micro text-ink-3">{item.secret_type}</TableCell>
      <TableCell>
        <KeyTagList items={item.keys} max={4} />
      </TableCell>
      <TableCell className="text-micro text-ink-3">
        {item.created_at ? formatRelative(item.created_at) : "—"}
      </TableCell>
      <ResourceActionsCell
        onInspectYaml={() => onInspect({ kind: "secrets", namespace: item.namespace, name: item.name, initialTab: "yaml" })}
        canDelete={canManage}
        onDelete={() => onDelete(item.namespace, item.name)}
      />
    </TableRow>
  );
});

/** Renders the Kubernetes PersistentVolumeClaims table. */
export const PVCsTable = memo(function PVCsTable({
  items,
  showNamespace,
  canManage,
  onInspect,
  onDelete,
  formatRelative,
}: CommonTableProps<KubePVCItem>) {
  const { t } = useI18n();
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>{t("infra.k8s.col.name")}</TableHead>
          <TableHead className="w-[100px]">{t("infra.k8s.col.status")}</TableHead>
          <TableHead className="w-[100px]">{t("infra.k8s.col.capacity")}</TableHead>
          <TableHead className="w-[160px]">{t("infra.k8s.col.storageClass")}</TableHead>
          <TableHead className="w-[100px]">{t("infra.k8s.col.age")}</TableHead>
          <TableHead className="w-[84px] text-right" />
        </TableRow>
      </TableHeader>
      <TableBody>
        {items.map((item) => (
          <PVCRow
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

const PVCRow = memo(function PVCRow({
  item,
  showNamespace,
  canManage,
  onInspect,
  onDelete,
  formatRelative,
}: Omit<CommonTableProps<KubePVCItem>, "items"> & { item: KubePVCItem }) {
  return (
    <TableRow
      className="cursor-pointer transition-colors hover:bg-surface-2/70"
      onClick={() => onInspect({ kind: "pvcs", namespace: item.namespace, name: item.name })}
    >
      <ResourceNameCell name={item.name} namespace={item.namespace} showNamespace={showNamespace} />
      <TableCell>
        <Pill tone={item.status === "Bound" ? "ok" : "warn"} size="sm">{item.status}</Pill>
      </TableCell>
      <TableCell className="font-mono text-mini text-ink-2">{item.capacity || "—"}</TableCell>
      <TableCell className="font-mono text-micro text-ink-3">{item.storage_class || "—"}</TableCell>
      <TableCell className="text-micro text-ink-3">
        {item.created_at ? formatRelative(item.created_at) : "—"}
      </TableCell>
      <ResourceActionsCell
        onInspectYaml={() => onInspect({ kind: "pvcs", namespace: item.namespace, name: item.name, initialTab: "yaml" })}
        canDelete={canManage}
        onDelete={() => onDelete(item.namespace, item.name)}
      />
    </TableRow>
  );
});
