import { useEffect, useState } from "react";
import { FileKey, KeyRound, Plus, Send, Trash2 } from "lucide-react";

import { AgentDelegationStage, useAgentDelegation } from "@/components/create/delegation";
import { AgentFillBack, AgentFillEntry } from "@/components/agents/AgentPicker";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { Modal } from "@/components/ui/modal";
import { FormField } from "@/components/ui/form-field";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { RichTextInput } from "@/components/ui/rich-text-input";
import { Tag } from "@/components/ui/pill";
import { useToast } from "@/components/ui/toast";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import {
  addEnvironmentCluster,
  createEnvironment,
  deleteCertificate,
  importCertificate,
  updateEnvironment,
  type Certificate,
  type Cluster,
  type Environment,
} from "@/lib/infra";
import { useSession } from "@/lib/session";
import { MIN_ACTION_MS, useMinimumVisible } from "@/hooks/useMinimumVisible";
import { useFormat } from "@/lib/useFormat";
import { InfraError, StatePill } from "./shared";

/** Create / edit an environment: name and description; clusters can be mapped on create. */
export function EnvironmentFormDialog({
  open,
  environment,
  clusters,
  onClose,
  onDone,
}: {
  open: boolean;
  environment: Environment | null;
  clusters: Cluster[];
  onClose: () => void;
  onDone: (environment: Environment) => void;
}) {
  const { t } = useI18n();
  const session = useSession();
  const { toast } = useToast();
  const [name, setName] = useState("");
  const [description, setDescription] = useState("");
  const [selected, setSelected] = useState<string[]>([]);
  const [busy, setBusy] = useState(false);
  // Minimum spinner display duration.
  const busyVisible = useMinimumVisible(busy, MIN_ACTION_MS);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  // Environment creation can also be delegated to the agent.
  const delegation = useAgentDelegation();

  useEffect(() => {
    if (!open) return;
    setName(environment?.name ?? "");
    setDescription(environment?.description ?? "");
    setSelected(environment?.cluster_ids ?? []);
    setFailure(null);
    delegation.reset();
  }, [open, environment]);

  const submit = async () => {
    if (busy || !name.trim()) return;
    setBusy(true);
    setFailure(null);
    try {
      const result = environment
        ? await updateEnvironment(session.config, session.config.workspaceId ?? "", environment.id, {
            name: name.trim(),
            description: description.trim() || undefined,
          })
        : await createEnvironment(session.config, session.config.workspaceId ?? "", {
            name: name.trim(),
            description: description.trim() || undefined,
            clusters: selected.map((clusterId) => ({ cluster_id: clusterId })),
          });
      toast({ message: environment ? t("infra.env.edit") : t("infra.env.create") });
      onDone(result);
      onClose();
    } catch (error) {
      setFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setBusy(false);
    }
  };

  const availableClusters = clusters.filter(
    (cluster) => cluster.state === "ready" || cluster.state === "degraded",
  );

  return (
    <Modal
      open={open}
      onClose={onClose}
      parent={t("infra.title")}
      title={environment ? t("infra.env.edit") : t("infra.env.createTitle")}
      headerAction={
        delegation.stage === "manual" ? (
          <AgentFillEntry
            onClick={delegation.openPicker}
            disabled={busy}
            label={environment ? t("create.agentEditEntry") : undefined}
          />
        ) : (
          <AgentFillBack onClick={delegation.backToManual} disabled={delegation.busy} />
        )
      }
      footer={
        <>
          <Button onClick={onClose}>{t("common.cancel")}</Button>
          {delegation.stage === "brief" ? (
            <Button
              variant="primary"
              disabled={!delegation.ready || delegation.busy}
              onClick={() =>
                void delegation.submit({
                  kind: "environment",
                  editing: Boolean(environment),
                  title: name.trim() ? `${t("infra.env.createTitle")}：${name.trim()}` : t("infra.env.createTitle"),
                  fields: [
                    { label: t("infra.env.name"), value: name },
                    { label: t("infra.env.description"), value: description.slice(0, 200) },
                    { label: t("infra.env.clusters"), value: String(selected.length) },
                  ],
                }).then(onClose)
              }
            >
              <Send className="ic" aria-hidden="true" />
              {t("create.submit")}
            </Button>
          ) : delegation.stage === "pick" ? null : (
            <Button variant="primary" onClick={() => void submit()} disabled={busyVisible || !name.trim()}>
              {busyVisible ? <MosaicSpinner size={14} /> : null}
              {environment ? t("common.save") : t("infra.env.create")}
            </Button>
          )}
        </>
      }
    >
      {delegation.stage !== "manual" ? (
        <AgentDelegationStage state={delegation} />
      ) : (
        <>
      <FormField label={t("infra.env.name")} htmlFor="env-name">
        <Input id="env-name" value={name} onChange={(event) => setName(event.target.value)} autoComplete="off" />
      </FormField>
      <FormField label={t("infra.env.description")} htmlFor="env-description">
        <RichTextInput id="env-description" rows={3} value={description} onChange={setDescription} />
      </FormField>
      {!environment ? (
        <div className="flex flex-col gap-1.5">
          <div className="flex items-center gap-2">
            <span className="text-mini font-medium text-ink-2">{t("infra.env.clusters")}</span>
            <span className="text-tiny tabular-nums text-ink-4">{selected.length}</span>
          </div>
          <div className="flex max-h-48 flex-col gap-1 overflow-auto rounded-xl border border-line p-1.5">
            {availableClusters.length === 0 ? (
              <div className="px-2 py-2 text-tiny text-ink-3">{t("infra.env.noClusters")}</div>
            ) : (
              availableClusters.map((cluster) => (
                <label key={cluster.id} className="flex items-center gap-2 rounded-sm px-2 py-1.5 text-mini hover:bg-surface-2">
                  <Checkbox
                    checked={selected.includes(cluster.id)}
                    onCheckedChange={(next) =>
                      setSelected((current) => (next === true ? [...current, cluster.id] : current.filter((id) => id !== cluster.id)))
                    }
                  />
                  <span className="min-w-0 flex-1 truncate font-medium text-ink">{cluster.name}</span>
                  <Tag className="font-mono">{cluster.kubernetes_version ?? "—"}</Tag>
                </label>
              ))
            )}
          </div>
        </div>
      ) : null}
      {failure ? <InfraError failure={failure} onRetry={() => void submit()} /> : null}
        </>
      )}
    </Modal>
  );
}

/** Add a cluster to an environment; an empty namespace is derived from the environment by the server. */
export function AddEnvironmentClusterDialog({
  open,
  environment,
  clusters,
  onClose,
  onDone,
}: {
  open: boolean;
  environment: Environment;
  clusters: Cluster[];
  onClose: () => void;
  onDone: () => void;
}) {
  const { t } = useI18n();
  const session = useSession();
  const { toast } = useToast();
  const [clusterId, setClusterId] = useState("");
  const [namespace, setNamespace] = useState("");
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);

  const available = clusters.filter(
    (cluster) =>
      !environment.cluster_ids.includes(cluster.id) &&
      (cluster.state === "ready" || cluster.state === "degraded"),
  );

  useEffect(() => {
    if (!open) return;
    setClusterId("");
    setNamespace("");
    setFailure(null);
  }, [open]);

  const submit = async () => {
    if (busy || !clusterId) return;
    setBusy(true);
    setFailure(null);
    try {
      await addEnvironmentCluster(session.config, session.config.workspaceId ?? "", environment.id, {
        cluster_id: clusterId,
        namespace: namespace.trim() || undefined,
      });
      toast({ message: t("infra.env.addCluster") });
      onDone();
      onClose();
    } catch (error) {
      setFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setBusy(false);
    }
  };

  return (
    <Modal
      open={open}
      onClose={onClose}
      parent={t("infra.title")}
      title={t("infra.env.addClusterTitle")}
      description={environment.name}
      lead={<span className="grid h-9 w-9 place-items-center rounded-[10px] bg-sage-100 text-brand-500"><Plus className="ic" /></span>}
      footer={
        <>
          <Button onClick={onClose}>{t("common.cancel")}</Button>
          <Button variant="primary" onClick={() => void submit()} disabled={busy || !clusterId}>{t("infra.env.addCluster")}</Button>
        </>
      }
    >
      <div className="rounded-xl border border-line bg-surface-2 px-3.5 py-3 text-mini text-ink-2">{t("infra.env.addClusterBody")}</div>
      <FormField label={t("infra.env.clusters")} htmlFor="env-add-cluster">
        <Select value={clusterId} onValueChange={setClusterId}>
          <SelectTrigger id="env-add-cluster">
            <SelectValue placeholder={available.length === 0 ? t("infra.cluster.noClusters") : t("infra.env.clusters")} />
          </SelectTrigger>
          <SelectContent>
            <SelectGroup>
              {available.map((cluster) => (
                <SelectItem key={cluster.id} value={cluster.id}>{cluster.name}</SelectItem>
              ))}
            </SelectGroup>
          </SelectContent>
        </Select>
      </FormField>
      <FormField label={t("infra.env.namespace")} htmlFor="env-add-namespace">
        <Input id="env-add-namespace" value={namespace} onChange={(event) => setNamespace(event.target.value)} autoComplete="off" spellCheck={false} />
      </FormField>
      {failure ? <InfraError failure={failure} onRetry={() => void submit()} /> : null}
    </Modal>
  );
}

/** Import a certificate: the private key is write-only and never displayed after saving. */
export function CertificateDialog({
  open,
  onClose,
  onDone,
}: {
  open: boolean;
  onClose: () => void;
  onDone: () => void;
}) {
  const { t } = useI18n();
  const session = useSession();
  const { toast } = useToast();
  const [name, setName] = useState("");
  const [certificatePem, setCertificatePem] = useState("");
  const [privateKeyPem, setPrivateKeyPem] = useState("");
  const [busy, setBusy] = useState(false);
  // Minimum spinner display duration.
  const busyVisible = useMinimumVisible(busy, MIN_ACTION_MS);
  const [failure, setFailure] = useState<ApiFailure | null>(null);

  useEffect(() => {
    if (!open) return;
    setName("");
    setCertificatePem("");
    setPrivateKeyPem("");
    setFailure(null);
  }, [open]);

  const submit = async () => {
    if (busy || !name.trim() || !certificatePem.trim() || !privateKeyPem.trim()) return;
    setBusy(true);
    setFailure(null);
    try {
      await importCertificate(session.config, session.config.workspaceId ?? "", {
        name: name.trim(),
        certificate_pem: certificatePem.trim(),
        private_key_pem: privateKeyPem.trim(),
      });
      toast({ message: t("infra.env.certImported") });
      onDone();
      onClose();
    } catch (error) {
      setFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setBusy(false);
    }
  };

  return (
    <Modal
      open={open}
      onClose={onClose}
      parent={t("infra.title")}
      title={t("infra.env.importCert")}
      size="wide"
      lead={<span className="grid h-9 w-9 place-items-center rounded-[10px] bg-sage-100 text-brand-500"><FileKey className="ic" /></span>}
      footer={
        <>
          <Button onClick={onClose}>{t("common.cancel")}</Button>
          <Button
            variant="primary"
            onClick={() => void submit()}
            disabled={busyVisible || !name.trim() || !certificatePem.trim() || !privateKeyPem.trim()}
          >
            {busyVisible ? <MosaicSpinner size={14} /> : null}
            {t("infra.env.importCert")}
          </Button>
        </>
      }
    >
      <FormField label={t("infra.env.certName")} htmlFor="cert-name">
        <Input id="cert-name" value={name} onChange={(event) => setName(event.target.value)} autoComplete="off" />
      </FormField>
      <FormField label={t("infra.env.certPem")} htmlFor="cert-pem">
        <RichTextInput id="cert-pem" rows={6} plain spellCheck={false} value={certificatePem} onChange={setCertificatePem} placeholder="-----BEGIN CERTIFICATE-----" />
      </FormField>
      <FormField label={t("infra.env.keyPem")} htmlFor="cert-key" hint={t("infra.env.keyPemHint")}>
        <RichTextInput id="cert-key" rows={5} plain spellCheck={false} value={privateKeyPem} onChange={setPrivateKeyPem} placeholder="-----BEGIN PRIVATE KEY-----" />
      </FormField>
      {failure ? <InfraError failure={failure} onRetry={() => void submit()} /> : null}
    </Modal>
  );
}

export function DeleteCertificateDialog({
  certificate,
  open,
  onClose,
  onDone,
}: {
  certificate: Certificate | null;
  open: boolean;
  onClose: () => void;
  onDone: () => void;
}) {
  const { t } = useI18n();
  const format = useFormat();
  const session = useSession();
  const { toast } = useToast();
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);

  useEffect(() => {
    if (open) setFailure(null);
  }, [open]);

  const submit = async () => {
    if (!certificate || busy) return;
    setBusy(true);
    setFailure(null);
    try {
      await deleteCertificate(session.config, session.config.workspaceId ?? "", certificate.id);
      toast({ message: t("infra.env.certDeleted") });
      onDone();
      onClose();
    } catch (error) {
      setFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setBusy(false);
    }
  };

  return (
    <Modal
      open={open}
      onClose={onClose}
      parent={t("infra.title")}
      title={t("infra.env.deleteCert")}
      description={certificate?.name}
      lead={<span className="grid h-9 w-9 place-items-center rounded-[10px] bg-err-bg text-err"><KeyRound className="ic" /></span>}
      footer={
        <>
          <Button onClick={onClose}>{t("common.cancel")}</Button>
          <Button variant="danger" onClick={() => void submit()} disabled={busy}>{t("infra.env.deleteCert")}</Button>
        </>
      }
    >
      <div className="rounded-xl border border-line bg-surface-2 px-3.5 py-3 text-mini text-ink-2">{t("infra.env.deleteCertBody")}</div>
      {certificate ? (
        <div className="flex flex-wrap items-center gap-2 text-tiny text-ink-3">
          <StatePill tone={certificate.state === "valid" ? "ok" : certificate.state === "expiring" ? "warn" : "err"}>
            {t(`infra.env.certState.${certificate.state}`)}
          </StatePill>
          <Tag className="font-mono">{certificate.domains.join(", ")}</Tag>
          <span>{t("infra.env.certExpires", { time: format.date(certificate.not_after) })}</span>
          <span>{t("infra.env.certBound", { count: certificate.bound_route_count ?? 0 })}</span>
        </div>
      ) : null}
      {failure ? <InfraError failure={failure} /> : null}
    </Modal>
  );
}

/** Workspace-level TLS certificate catalog accessible without opening an individual environment. */
export function WorkspaceCertificatesDialog({
  open,
  certificates,
  onClose,
  onChanged,
}: {
  open: boolean;
  certificates: Certificate[];
  onClose: () => void;
  onChanged: () => void;
}) {
  const { t } = useI18n();
  const format = useFormat();
  const session = useSession();
  const canManageCert = session.can("infra.cert.manage");
  const [importing, setImporting] = useState(false);
  const [certToDelete, setCertToDelete] = useState<Certificate | null>(null);

  return (
    <>
      <Modal
        open={open}
        onClose={onClose}
        parent={t("infra.title")}
        title={t("infra.env.workspaceCertsTitle")}
        size="wide"
        lead={
          <span className="grid h-9 w-9 place-items-center rounded-[10px] bg-sage-100 text-brand-500">
            <FileKey className="ic" aria-hidden="true" />
          </span>
        }
        footer={
          <>
            <Button onClick={onClose}>{t("common.close")}</Button>
            {canManageCert ? (
              <Button variant="primary" onClick={() => setImporting(true)}>
                <Plus className="ic" aria-hidden="true" />
                {t("infra.env.importCert")}
              </Button>
            ) : null}
          </>
        }
      >
        {certificates.length === 0 ? (
          <div className="rounded-xl border border-dashed border-line-2 bg-surface-2 px-4 py-6 text-center">
            <div className="text-mini font-medium text-ink">{t("infra.env.certificatesEmpty")}</div>
          </div>
        ) : (
          <div className="flex max-h-[420px] flex-col gap-2 overflow-auto">
            {certificates.map((certificate) => (
              <div
                key={certificate.id}
                className="flex flex-wrap items-center gap-2 rounded-lg border border-line bg-surface px-3 py-2.5"
              >
                <StatePill tone={certificate.state === "valid" ? "ok" : certificate.state === "expiring" ? "warn" : "err"}>
                  {t(`infra.env.certState.${certificate.state}`)}
                </StatePill>
                <div className="min-w-0 flex-1">
                  <div className="truncate text-mini font-medium text-ink">{certificate.name}</div>
                  <div className="truncate font-mono text-micro text-ink-3">{certificate.domains.join(", ")}</div>
                </div>
                <div className="text-right text-micro text-ink-3">
                  <div>{t("infra.env.certExpires", { time: format.date(certificate.not_after) })}</div>
                  <div>{t("infra.env.certBound", { count: certificate.bound_route_count ?? 0 })}</div>
                </div>
                {canManageCert ? (
                  <Button
                    size="icon"
                    variant="ghost"
                    aria-label={t("infra.env.deleteCert")}
                    onClick={() => setCertToDelete(certificate)}
                  >
                    <Trash2 className="ic h-4 w-4" aria-hidden="true" />
                  </Button>
                ) : null}
              </div>
            ))}
          </div>
        )}
      </Modal>
      <CertificateDialog open={importing} onClose={() => setImporting(false)} onDone={onChanged} />
      <DeleteCertificateDialog
        certificate={certToDelete}
        open={Boolean(certToDelete)}
        onClose={() => setCertToDelete(null)}
        onDone={onChanged}
      />
    </>
  );
}

