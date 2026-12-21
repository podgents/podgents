import { memo, useEffect, useMemo, useState } from "react";
import { Cloud, FileKey, KeyRound, Plus, RefreshCw, ShieldCheck, Trash2, UploadCloud } from "lucide-react";

import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { FormField } from "@/components/ui/form-field";
import { Input } from "@/components/ui/input";
import { Modal } from "@/components/ui/modal";
import { Pill, Tag } from "@/components/ui/pill";
import { Segmented } from "@/components/ui/segmented";
import { useToast } from "@/components/ui/toast";
import { useDNSCredentials, useDNSProviders } from "@/hooks/useInfra";
import { useVisiblePolling } from "@/hooks/usePolling";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import {
  createDNSCredential, deleteCertificate, deleteDNSCredential, importCertificate,
  issueCertificate, renewCertificate, syncCertificate,
  type Certificate, type DNSCredential, type DNSProviderSpec,
} from "@/lib/infra";
import { useSession } from "@/lib/session";
import { useFormat } from "@/lib/useFormat";
import { ActionIcon, ConfirmActionModal, EmptyBox, FieldFormModal, FieldGrid, InfraSelect, ModalLead, RenderField, useAsyncAction } from "./primitives";
import { InfraError, StatePill } from "./shared";

const FALLBACK_DNS_PROVIDERS: DNSProviderSpec[] = [
  { id: "cloudflare", name: "Cloudflare", fields: [{ key: "api_token", label: "API Token", secret: true, required: true }] },
  { id: "alidns", name: "Alibaba Cloud DNS", fields: [{ key: "access_key_id", label: "AccessKey ID", secret: true, required: true }, { key: "access_key_secret", label: "AccessKey Secret", secret: true, required: true }] },
  { id: "dnspod", name: "Tencent Cloud DNSPod", fields: [{ key: "secret_id", label: "SecretId", secret: true, required: true }, { key: "secret_key", label: "SecretKey", secret: true, required: true }] },
];

const isCertInFlight = (c: Certificate) => c.renewal_status === "issuing" || c.renewal_status === "renewing";
const certTone = (c: Certificate): "ok" | "warn" | "err" =>
  isCertInFlight(c) ? "warn" : c.state === "valid" ? "ok" : c.state === "expiring" || c.state === "pending" ? "warn" : "err";
const certLabel = (t: (k: string) => string, c: Certificate) =>
  isCertInFlight(c) ? t(`infra.env.certRenewal.${c.renewal_status}`) : t(`infra.env.certState.${c.state}`);

export const hasInFlightCertificate = (certs: Certificate[]) =>
  certs.some((c) => isCertInFlight(c) || c.last_sync_status === "pending");

/** Compact certificate item card shared by EnvironmentDetail and WorkspaceCertificatesDialog. */
export const CertificateRowCard = memo(function CertificateRowCard({ certificate: c, canManage, onChanged, onDelete }: {
  certificate: Certificate; canManage: boolean; onChanged: () => void; onDelete: (c: Certificate) => void;
}) {
  const { t } = useI18n();
  const format = useFormat();
  const session = useSession();
  const { toast } = useToast();
  const [busy, setBusy] = useState<"renew" | "sync" | null>(null);
  const isAcme = c.source === "acme", inFlight = isCertInFlight(c);
  const needsSync = c.last_sync_status === "pending" || c.last_sync_status === "partial" || c.last_sync_status === "failed";

  const runAction = async (kind: "renew" | "sync") => {
    if (busy || (kind === "renew" && inFlight)) return;
    setBusy(kind);
    try {
      const ws = session.config.workspaceId ?? "";
      if (kind === "renew") {
        await renewCertificate(session.config, ws, c.id);
        toast({ message: t("infra.env.certRenewStarted") });
      } else {
        const st = await syncCertificate(session.config, ws, c.id), s = st.last_sync_status;
        if (s === "partial" || s === "failed") toast({ message: st.last_sync_error || t(`infra.env.certSync.${s}`), tone: "error" });
        else toast({ message: t(s === "synced" ? "infra.env.certSynced" : s === "pending" ? "infra.env.certSync.pending" : "infra.env.certSyncNone") });
      }
      onChanged();
    } catch (e) { toast({ message: e instanceof ApiFailure ? e.message : String(e), tone: "error" }); }
    finally { setBusy(null); }
  };

  return (
    <div className="flex flex-col gap-1.5 rounded-lg border border-line bg-surface px-3 py-2.5">
      <div className="flex items-center gap-2">
        <StatePill tone={certTone(c)}>{inFlight ? <MosaicSpinner size={10} /> : null}{certLabel(t, c)}</StatePill>
        <div className="min-w-0 flex-1">
          <div className="flex items-center gap-1.5">
            <span className="truncate text-mini font-medium text-ink">{c.name}</span>
            <Tag className="shrink-0">{t(isAcme ? "infra.env.certSource.acme" : "infra.env.certSource.imported")}</Tag>
            {isAcme && c.dns_provider ? <Tag className="shrink-0">{t(`infra.env.dnsProvider.${c.dns_provider}`)}</Tag> : null}
          </div>
          <div className="truncate font-mono text-micro text-ink-3">{c.domains.join(", ")}</div>
        </div>
        {canManage ? (
          <div className="flex shrink-0 items-center gap-0.5">
            {isAcme ? <ActionIcon size="icon" icon={RefreshCw} iconClass="ic h-4 w-4" spinning={busy === "renew"} label={t("infra.env.certRenewNow")} disabled={busy === "renew" || inFlight} onClick={() => void runAction("renew")} /> : null}
            {needsSync ? <ActionIcon size="icon" icon={UploadCloud} iconClass="ic h-4 w-4" spinning={busy === "sync"} label={t("infra.env.certSyncNow")} disabled={busy === "sync"} onClick={() => void runAction("sync")} /> : null}
            <ActionIcon size="icon" icon={Trash2} iconClass="ic h-4 w-4" label={t("infra.env.deleteCert")} disabled={inFlight} onClick={() => onDelete(c)} />
          </div>
        ) : null}
      </div>
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-micro text-ink-3">
        {c.not_after ? <span>{t("infra.env.certExpires", { time: format.date(c.not_after) })}</span> : null}
        <span>{t("infra.env.certBound", { count: c.bound_route_count ?? 0 })}</span>
        {isAcme && c.auto_renew ? <span className="inline-flex items-center gap-1 text-ink-2"><ShieldCheck className="h-3 w-3 text-brand-500" aria-hidden="true" />{t("infra.env.certAutoRenew")}</span> : null}
        {isAcme && c.last_renewed_at ? <span>{t("infra.env.certLastRenewed", { time: format.date(c.last_renewed_at) })}</span> : null}
        {c.last_sync_status ? <Pill size="sm" tone={c.last_sync_status === "synced" ? "ok" : c.last_sync_status === "failed" ? "err" : "warn"}>{t(`infra.env.certSync.${c.last_sync_status}`)}</Pill> : null}
      </div>
      {c.renewal_status === "failed" && c.renewal_error ? <div className="truncate rounded-md bg-err-bg px-2 py-1 font-mono text-micro text-err" title={c.renewal_error}>{c.renewal_error}</div> : null}
      {needsSync && c.last_sync_error ? <div className="truncate rounded-md bg-warn-bg px-2 py-1 font-mono text-micro text-warn" title={c.last_sync_error}>{c.last_sync_error}</div> : null}
    </div>
  );
});

const INITIAL_CERT = {
  mode: "acme" as "acme" | "import", name: "", domainsInput: "", dnsCredentialId: "",
  directoryPreset: "letsencrypt" as "letsencrypt" | "letsencrypt_staging" | "custom",
  customDirectory: "", acmeEmail: "", autoRenew: true, renewBeforeDays: "30", certificatePem: "", privateKeyPem: "",
};

/** Adds a TLS certificate via ACME DNS-01 auto-issuance or manual PEM import. */
export function CertificateDialog({ open, onClose, onDone }: { open: boolean; onClose: () => void; onDone: () => void }) {
  const { t } = useI18n();
  const session = useSession();
  const { toast } = useToast();
  const [form, setForm] = useState(INITIAL_CERT);
  const [dnsOpen, setDnsOpen] = useState(false);
  const action = useAsyncAction();
  const dnsCredsState = useDNSCredentials(session.config, open);
  const dnsCreds = dnsCredsState.data ?? [];

  useEffect(() => { if (open) { setForm((c) => ({ ...INITIAL_CERT, dnsCredentialId: c.dnsCredentialId })); action.setFailure(null); } }, [open]);
  useEffect(() => { if (open && !form.dnsCredentialId && dnsCreds[0]) setForm((c) => ({ ...c, dnsCredentialId: dnsCreds[0]!.id })); }, [open, dnsCreds, form.dnsCredentialId]);

  const set = <K extends keyof typeof form>(k: K) => (v: (typeof form)[K]) => setForm((c) => ({ ...c, [k]: v }));
  const domains = useMemo(() => form.domainsInput.split(/[\s,;]+/).map((d) => d.trim()).filter(Boolean), [form.domainsInput]);
  const canSubmit = form.mode === "acme"
    ? Boolean(form.name.trim() && domains.length > 0 && form.dnsCredentialId && (form.directoryPreset !== "custom" || form.customDirectory.trim()))
    : Boolean(form.name.trim() && form.certificatePem.trim() && form.privateKeyPem.trim());

  const submit = () => !action.busy && canSubmit && void action.run(async () => {
    const ws = session.config.workspaceId ?? "";
    if (form.mode === "acme") {
      const days = Number(form.renewBeforeDays);
      await issueCertificate(session.config, ws, {
        name: form.name.trim(), domains, dns_credential_id: form.dnsCredentialId,
        acme_directory: form.directoryPreset === "custom" ? form.customDirectory.trim() : form.directoryPreset,
        acme_email: form.acmeEmail.trim() || undefined, auto_renew: form.autoRenew, renew_before_days: Number.isFinite(days) && days > 0 ? days : 30,
      });
      toast({ message: t("infra.env.certIssued") });
    } else {
      await importCertificate(session.config, ws, { name: form.name.trim(), certificate_pem: form.certificatePem.trim(), private_key_pem: form.privateKeyPem.trim() });
      toast({ message: t("infra.env.certImported") });
    }
    onDone(); onClose();
  });

  return (
    <>
      <FieldFormModal
        open={open} onClose={onClose} title={t("infra.env.addCert")} size="wide" lead={<ModalLead icon={<FileKey className="ic" />} />}
        submitLabel={t(form.mode === "acme" ? "infra.env.issueCert" : "infra.env.importCert")} submitDisabled={!canSubmit}
        busy={action.busyVisible} onSubmit={submit} failure={action.failure} onRetry={submit}
      >
        <div className="mb-1">
          <Segmented value={form.mode} onValueChange={(n) => { set("mode")(n); action.setFailure(null); }} options={[{ value: "acme", label: t("infra.env.certMode.acme") }, { value: "import", label: t("infra.env.certMode.import") }]} />
        </div>
        <RenderField field={{ kind: "input", id: "cert-name", label: t("infra.env.certName"), value: form.name, onChange: set("name") }} />
        {form.mode === "acme" ? (
          <>
            <RenderField field={{ kind: "input", id: "cert-domains", label: t("infra.env.certDomainsInput"), value: form.domainsInput, onChange: set("domainsInput"), placeholder: t("infra.env.certDomainsPlaceholder"), spellCheck: false }} />
            <FormField label={t("infra.env.certDnsCredential")} htmlFor="cert-dns-cred">
              <div className="flex items-center gap-2">
                <div className="min-w-0 flex-1">
                  <InfraSelect id="cert-dns-cred" value={form.dnsCredentialId} onValueChange={set("dnsCredentialId")} placeholder={t("infra.env.certDnsCredentialPlaceholder")} options={dnsCreds.map((c) => ({ value: c.id, label: `${c.name} (${t(`infra.env.dnsProvider.${c.provider}`)})` }))} />
                </div>
                <Button size="sm" onClick={() => setDnsOpen(true)}><Plus className="ic" aria-hidden="true" />{t("infra.env.addDnsCredential")}</Button>
              </div>
            </FormField>
            <FieldGrid className="sm:grid-cols-2" fields={[
              { kind: "select", id: "cert-acme-dir", label: t("infra.env.certAcmeDirectory"), value: form.directoryPreset, onChange: (v) => set("directoryPreset")(v as typeof form.directoryPreset), options: (["letsencrypt", "letsencrypt_staging", "custom"] as const).map((d) => ({ value: d, label: t(`infra.env.certAcmeDir.${d}`) })) },
              { kind: "input", id: "cert-acme-email", type: "email", label: t("infra.env.certAcmeEmail"), value: form.acmeEmail, onChange: set("acmeEmail"), placeholder: "ops@example.com" },
            ]} />
            {form.directoryPreset === "custom" ? <RenderField field={{ kind: "input", id: "cert-acme-custom", label: t("infra.env.certAcmeCustomUrl"), value: form.customDirectory, onChange: set("customDirectory"), placeholder: "https://acme.example.com/directory", spellCheck: false }} /> : null}
            <div className="flex flex-wrap items-center gap-4 pt-1">
              <label className="inline-flex cursor-pointer items-center gap-2 text-mini text-ink">
                <Checkbox checked={form.autoRenew} onCheckedChange={(v) => set("autoRenew")(Boolean(v))} /><span>{t("infra.env.certAutoRenew")}</span>
              </label>
              {form.autoRenew ? (
                <div className="flex items-center gap-2">
                  <label htmlFor="cert-renew-days" className="text-micro text-ink-3">{t("infra.env.certRenewBeforeDays")}</label>
                  <Input id="cert-renew-days" type="number" min={1} max={60} className="w-20" value={form.renewBeforeDays} onChange={(e) => set("renewBeforeDays")(e.target.value)} />
                </div>
              ) : null}
            </div>
          </>
        ) : (
          <FieldGrid cols={1} fields={[
            { kind: "textarea", id: "cert-pem", label: t("infra.env.certPem"), rows: 6, plain: true, spellCheck: false, value: form.certificatePem, onChange: set("certificatePem"), placeholder: "-----BEGIN CERTIFICATE-----" },
            { kind: "textarea", id: "cert-key", label: t("infra.env.keyPem"), hint: t("infra.env.keyPemHint"), rows: 5, plain: true, spellCheck: false, value: form.privateKeyPem, onChange: set("privateKeyPem"), placeholder: "-----BEGIN PRIVATE KEY-----" },
          ]} />
        )}
      </FieldFormModal>
      <DnsCredentialsDialog open={dnsOpen} onClose={() => setDnsOpen(false)} onCreated={(c) => { dnsCredsState.reload(); set("dnsCredentialId")(c.id); }} />
    </>
  );
}

/** Manages workspace DNS provider credentials used for ACME DNS-01 challenges. */
export function DnsCredentialsDialog({ open, onClose, onCreated }: { open: boolean; onClose: () => void; onCreated?: (c: DNSCredential) => void }) {
  const { t } = useI18n();
  const session = useSession();
  const { toast } = useToast();
  const canManageCert = session.can("infra.cert.manage");
  const credsState = useDNSCredentials(session.config, open);
  const providersState = useDNSProviders(session.config, open);
  const creds = credsState.data ?? [];
  const providers = providersState.data?.length ? providersState.data : FALLBACK_DNS_PROVIDERS;

  const [adding, setAdding] = useState(false);
  const [name, setName] = useState("");
  const [provider, setProvider] = useState<"cloudflare" | "alidns" | "dnspod">("cloudflare");
  const [vals, setVals] = useState<Record<string, string>>({});
  const [deletingId, setDeletingId] = useState<string | null>(null);
  const action = useAsyncAction();
  const spec = useMemo(() => providers.find((p) => p.id === provider) ?? providers[0] ?? FALLBACK_DNS_PROVIDERS[0]!, [providers, provider]);

  useEffect(() => { if (open) { action.setFailure(null); setAdding(false); setName(""); setProvider("cloudflare"); setVals({}); } }, [open]);

  const canSave = Boolean(name.trim()) && spec.fields.every((f) => !f.required || Boolean((vals[f.key] ?? "").trim()));
  const create = () => !action.busy && canSave && void action.run(async () => {
    const credentials = Object.fromEntries(spec.fields.map((f) => [f.key, (vals[f.key] ?? "").trim()]).filter(([, v]) => Boolean(v)));
    const created = await createDNSCredential(session.config, session.config.workspaceId ?? "", { name: name.trim(), provider: spec.id, credentials });
    toast({ message: t("infra.env.dnsCredCreated") });
    setName(""); setVals({}); setAdding(false); credsState.reload(); onCreated?.(created);
  });

  return (
    <Modal
      open={open} onClose={onClose} parent={t("infra.title")} title={t("infra.env.dnsCredentials")} size="wide"
      lead={<ModalLead icon={<Cloud className="ic" aria-hidden="true" />} />}
      footer={adding ? (
        <><Button onClick={() => setAdding(false)} disabled={action.busy}>{t("common.cancel")}</Button><Button variant="primary" onClick={create} disabled={action.busy || !canSave}>{action.busy ? <MosaicSpinner size={14} /> : null}{t("infra.env.addDnsCredential")}</Button></>
      ) : (
        <><Button onClick={onClose}>{t("common.close")}</Button>{canManageCert ? <Button variant="primary" onClick={() => setAdding(true)}><Plus className="ic" aria-hidden="true" />{t("infra.env.addDnsCredential")}</Button> : null}</>
      )}
    >
      {adding ? (
        <div className="flex flex-col gap-3">
          <RenderField field={{ kind: "input", id: "dns-cred-name", label: t("infra.env.dnsCredName"), value: name, onChange: setName, placeholder: "Cloudflare Production" }} />
          <FormField label={t("infra.env.dnsProvider")} htmlFor="dns-cred-provider">
            <Segmented value={provider} onValueChange={(n) => { setProvider(n); setVals({}); }} options={providers.map((s) => ({ value: s.id, label: t(`infra.env.dnsProvider.${s.id}`) }))} />
          </FormField>
          <FieldGrid cols={1} fields={spec.fields.map((f) => ({ kind: "input" as const, id: `dns-field-${f.key}`, label: f.label, type: f.secret ? "password" : "text", value: vals[f.key] ?? "", onChange: (v: string) => setVals((c) => ({ ...c, [f.key]: v })), spellCheck: false }))} />
        </div>
      ) : creds.length === 0 ? <EmptyBox title={t("infra.env.dnsCredentialsEmpty")} center /> : (
        <div className="flex max-h-[360px] flex-col gap-2 overflow-auto">
          {creds.map((cred) => (
            <div key={cred.id} className="flex items-center gap-3 rounded-lg border border-line bg-surface px-3 py-2.5">
              <Tag>{t(`infra.env.dnsProvider.${cred.provider}`)}</Tag>
              <div className="min-w-0 flex-1 truncate text-mini font-medium text-ink">{cred.name}</div>
              <div className="text-micro text-ink-3">{t("infra.env.dnsCredBound", { count: cred.bound_certificate_count })}</div>
              {canManageCert ? (
                <ActionIcon size="icon" icon={Trash2} iconClass="ic h-4 w-4" spinning={deletingId === cred.id} label={t("infra.env.dnsCredDelete")} disabled={deletingId === cred.id || cred.bound_certificate_count > 0} onClick={async () => {
                  if (deletingId) return;
                  setDeletingId(cred.id);
                  await action.run(async () => { await deleteDNSCredential(session.config, session.config.workspaceId ?? "", cred.id); toast({ message: t("infra.env.dnsCredDeleted") }); credsState.reload(); });
                  setDeletingId(null);
                }} />
              ) : null}
            </div>
          ))}
        </div>
      )}
      {action.failure ? <InfraError failure={action.failure} /> : null}
    </Modal>
  );
}

/** Confirms deletion of a workspace TLS certificate. */
export function DeleteCertificateDialog({ certificate, open, onClose, onDone }: { certificate: Certificate | null; open: boolean; onClose: () => void; onDone: () => void }) {
  const { t } = useI18n();
  const format = useFormat();
  const session = useSession();
  const { toast } = useToast();
  const action = useAsyncAction();
  useEffect(() => { if (open) action.setFailure(null); }, [open]);

  return (
    <ConfirmActionModal
      open={open} onClose={onClose} title={t("infra.env.deleteCert")} description={certificate?.name}
      lead={<ModalLead icon={<KeyRound className="ic" />} tone="err" />} body={t("infra.env.deleteCertBody")}
      confirmLabel={t("infra.env.deleteCert")} busy={action.busy} failure={action.failure}
      onConfirm={() => certificate && !action.busy && void action.run(async () => {
        await deleteCertificate(session.config, session.config.workspaceId ?? "", certificate.id);
        toast({ message: t("infra.env.certDeleted") }); onDone(); onClose();
      })}
    >
      {certificate ? (
        <div className="flex flex-wrap items-center gap-2 text-tiny text-ink-3">
          <StatePill tone={certTone(certificate)}>{certLabel(t, certificate)}</StatePill>
          <Tag className="font-mono">{certificate.domains.join(", ")}</Tag>
          {certificate.not_after ? <span>{t("infra.env.certExpires", { time: format.date(certificate.not_after) })}</span> : null}
          <span>{t("infra.env.certBound", { count: certificate.bound_route_count ?? 0 })}</span>
        </div>
      ) : null}
    </ConfirmActionModal>
  );
}

/** Workspace-level TLS certificate catalog dialog. */
export function WorkspaceCertificatesDialog({ open, certificates, onClose, onChanged }: { open: boolean; certificates: Certificate[]; onClose: () => void; onChanged: () => void }) {
  const { t } = useI18n();
  const session = useSession();
  const canManageCert = session.can("infra.cert.manage");
  const [sub, setSub] = useState<null | "cert" | "dns">(null);
  const [certToDelete, setCertToDelete] = useState<Certificate | null>(null);
  useVisiblePolling(onChanged, open && hasInFlightCertificate(certificates), 3_000);

  return (
    <>
      <Modal
        open={open} onClose={onClose} parent={t("infra.title")} title={t("infra.env.workspaceCertsTitle")} size="wide"
        lead={<ModalLead icon={<FileKey className="ic" aria-hidden="true" />} />}
        footer={<>
          <Button onClick={onClose}>{t("common.close")}</Button>
          {canManageCert ? <><Button onClick={() => setSub("dns")}><Cloud className="ic" aria-hidden="true" />{t("infra.env.dnsCredentials")}</Button><Button variant="primary" onClick={() => setSub("cert")}><Plus className="ic" aria-hidden="true" />{t("infra.env.addCert")}</Button></> : null}
        </>}
      >
        {certificates.length === 0 ? <EmptyBox title={t("infra.env.certificatesEmpty")} center /> : (
          <div className="flex max-h-[420px] flex-col gap-2 overflow-auto">
            {certificates.map((c) => <CertificateRowCard key={c.id} certificate={c} canManage={canManageCert} onChanged={onChanged} onDelete={setCertToDelete} />)}
          </div>
        )}
      </Modal>
      <CertificateDialog open={sub === "cert"} onClose={() => setSub(null)} onDone={onChanged} />
      <DnsCredentialsDialog open={sub === "dns"} onClose={() => setSub(null)} />
      <DeleteCertificateDialog certificate={certToDelete} open={Boolean(certToDelete)} onClose={() => setCertToDelete(null)} onDone={onChanged} />
    </>
  );
}
