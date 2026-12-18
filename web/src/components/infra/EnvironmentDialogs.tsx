import { useEffect, useState } from "react";
import { Plus } from "lucide-react";

import { useAgentDelegation } from "@/components/create/delegation";
import { Tag } from "@/components/ui/pill";
import { useToast } from "@/components/ui/toast";
import { useI18n } from "@/lib/i18n";
import { addEnvironmentCluster, createEnvironment, updateEnvironment, type Cluster, type Environment } from "@/lib/infra";
import { useSession } from "@/lib/session";
import { ChecklistBox, FieldFormModal, FieldGrid, ModalLead, useAsyncAction } from "./primitives";

/** Creates or edits an environment with optional initial cluster mapping and agent delegation. */
export function EnvironmentFormDialog({ open, environment, clusters, onClose, onDone }: {
  open: boolean; environment: Environment | null; clusters: Cluster[]; onClose: () => void; onDone: (e: Environment) => void;
}) {
  const { t } = useI18n(), session = useSession(), { toast } = useToast(), action = useAsyncAction(), delegation = useAgentDelegation();
  const [name, setName] = useState(""), [description, setDescription] = useState(""), [selected, setSelected] = useState<string[]>([]);

  useEffect(() => {
    if (!open) return;
    setName(environment?.name ?? ""); setDescription(environment?.description ?? "");
    setSelected(environment?.cluster_ids ?? []); action.setFailure(null); delegation.reset();
  }, [open, environment]);

  const submit = () => !action.busy && name.trim() && void action.run(async () => {
    const ws = session.config.workspaceId ?? "";
    const result = environment
      ? await updateEnvironment(session.config, ws, environment.id, { name: name.trim(), description: description.trim() || undefined })
      : await createEnvironment(session.config, ws, { name: name.trim(), description: description.trim() || undefined, clusters: selected.map((cluster_id) => ({ cluster_id })) });
    toast({ message: t(environment ? "infra.env.edit" : "infra.env.create") });
    onDone(result); onClose();
  });

  const available = clusters.filter((c) => c.state === "ready" || c.state === "degraded");
  return (
    <FieldFormModal
      open={open} onClose={onClose} title={t(environment ? "infra.env.edit" : "infra.env.createTitle")}
      submitLabel={t(environment ? "common.save" : "infra.env.create")} submitDisabled={!name.trim()}
      busy={action.busyVisible} onSubmit={submit} failure={action.failure} onRetry={submit}
      delegation={delegation} delegationLabel={environment ? t("create.agentEditEntry") : undefined}
      onDelegateSubmit={() => void delegation.submit({
        kind: "environment", editing: Boolean(environment),
        title: name.trim() ? `${t("infra.env.createTitle")}：${name.trim()}` : t("infra.env.createTitle"),
        fields: [{ label: t("infra.env.name"), value: name }, { label: t("infra.env.description"), value: description.slice(0, 200) }, { label: t("infra.env.clusters"), value: String(selected.length) }],
      }).then(onClose)}
    >
      <FieldGrid cols={1} fields={[
        { kind: "input", id: "env-name", label: t("infra.env.name"), value: name, onChange: setName },
        { kind: "textarea", id: "env-description", label: t("infra.env.description"), value: description, onChange: setDescription },
      ]} />
      {!environment ? (
        <div className="flex flex-col gap-1.5">
          <div className="flex items-center gap-2"><span className="text-mini font-medium text-ink-2">{t("infra.env.clusters")}</span><span className="text-tiny tabular-nums text-ink-4">{selected.length}</span></div>
          <ChecklistBox items={available} selected={selected} onChange={setSelected} emptyText={t("infra.env.noClusters")}
            renderRow={(c) => <><span className="min-w-0 flex-1 truncate font-medium text-ink">{c.name}</span><Tag className="font-mono">{c.kubernetes_version ?? "—"}</Tag></>} />
        </div>
      ) : null}
    </FieldFormModal>
  );
}

/** Maps an additional cluster into an existing environment. */
export function AddEnvironmentClusterDialog({ open, environment, clusters, onClose, onDone }: {
  open: boolean; environment: Environment; clusters: Cluster[]; onClose: () => void; onDone: () => void;
}) {
  const { t } = useI18n(), session = useSession(), { toast } = useToast(), action = useAsyncAction();
  const [clusterId, setClusterId] = useState(""), [namespace, setNamespace] = useState("");
  const available = clusters.filter((c) => !environment.cluster_ids.includes(c.id) && (c.state === "ready" || c.state === "degraded"));

  useEffect(() => { if (open) { setClusterId(""); setNamespace(""); action.setFailure(null); } }, [open]);

  const submit = () => !action.busy && clusterId && void action.run(async () => {
    await addEnvironmentCluster(session.config, session.config.workspaceId ?? "", environment.id, { cluster_id: clusterId, namespace: namespace.trim() || undefined });
    toast({ message: t("infra.env.addCluster") }); onDone(); onClose();
  });

  return (
    <FieldFormModal
      open={open} onClose={onClose} title={t("infra.env.addClusterTitle")} description={environment.name}
      lead={<ModalLead icon={<Plus className="ic" />} />} submitLabel={t("infra.env.addCluster")}
      submitDisabled={!clusterId} busy={action.busy} onSubmit={submit} failure={action.failure} onRetry={submit}
    >
      <div className="rounded-xl border border-line bg-surface-2 px-3.5 py-3 text-mini text-ink-2">{t("infra.env.addClusterBody")}</div>
      <FieldGrid cols={1} fields={[
        { kind: "select", id: "env-add-cluster", label: t("infra.env.clusters"), value: clusterId, onChange: setClusterId, placeholder: t(available.length === 0 ? "infra.cluster.noClusters" : "infra.env.clusters"), options: available.map((c) => ({ value: c.id, label: c.name })) },
        { kind: "input", id: "env-add-namespace", label: t("infra.env.namespace"), value: namespace, onChange: setNamespace, spellCheck: false },
      ]} />
    </FieldFormModal>
  );
}

export { CertificateDialog, CertificateRowCard, DeleteCertificateDialog, DnsCredentialsDialog, WorkspaceCertificatesDialog, hasInFlightCertificate } from "./CertificateDialogs";
