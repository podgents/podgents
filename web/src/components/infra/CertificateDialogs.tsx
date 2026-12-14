import { useEffect, useMemo, useState } from "react";
import { Cloud, FileKey, KeyRound, Plus, RefreshCw, ShieldCheck, Trash2, UploadCloud } from "lucide-react";

import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { FormField } from "@/components/ui/form-field";
import { Input } from "@/components/ui/input";
import { Modal } from "@/components/ui/modal";
import { Pill, Tag } from "@/components/ui/pill";
import { RichTextInput } from "@/components/ui/rich-text-input";
import { Segmented } from "@/components/ui/segmented";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { useToast } from "@/components/ui/toast";
import { useDNSCredentials, useDNSProviders } from "@/hooks/useInfra";
import { MIN_ACTION_MS, useMinimumVisible } from "@/hooks/useMinimumVisible";
import { useVisiblePolling } from "@/hooks/usePolling";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import {
  createDNSCredential,
  deleteCertificate,
  deleteDNSCredential,
  importCertificate,
  issueCertificate,
  renewCertificate,
  syncCertificate,
  type Certificate,
  type DNSCredential,
  type DNSProviderSpec,
} from "@/lib/infra";
import { useSession } from "@/lib/session";
import { useFormat } from "@/lib/useFormat";
import { InfraError, StatePill } from "./shared";

const FALLBACK_DNS_PROVIDERS: DNSProviderSpec[] = [
  {
    id: "cloudflare",
    name: "Cloudflare",
    fields: [{ key: "api_token", label: "API Token", secret: true, required: true }],
  },
  {
    id: "alidns",
    name: "Alibaba Cloud DNS",
    fields: [
      { key: "access_key_id", label: "AccessKey ID", secret: true, required: true },
      { key: "access_key_secret", label: "AccessKey Secret", secret: true, required: true },
    ],
  },
  {
    id: "dnspod",
    name: "Tencent Cloud DNSPod",
    fields: [
      { key: "secret_id", label: "SecretId", secret: true, required: true },
      { key: "secret_key", label: "SecretKey", secret: true, required: true },
    ],
  },
];

function certTone(certificate: Certificate): "ok" | "warn" | "err" {
  if (certificate.renewal_status === "issuing" || certificate.renewal_status === "renewing") return "warn";
  switch (certificate.state) {
    case "valid":
      return "ok";
    case "expiring":
    case "pending":
      return "warn";
    default:
      return "err";
  }
}

function certStateLabel(t: (key: string, params?: Record<string, string | number>) => string, certificate: Certificate) {
  if (certificate.renewal_status === "issuing") return t("infra.env.certRenewal.issuing");
  if (certificate.renewal_status === "renewing") return t("infra.env.certRenewal.renewing");
  return t(`infra.env.certState.${certificate.state}`);
}

export function hasInFlightCertificate(certificates: Certificate[]): boolean {
  return certificates.some(
    (c) => c.renewal_status === "issuing" || c.renewal_status === "renewing" || c.last_sync_status === "pending",
  );
}

/** Compact certificate item card shared by EnvironmentDetail and WorkspaceCertificatesDialog. */
export function CertificateRowCard({
  certificate,
  canManage,
  onChanged,
  onDelete,
}: {
  certificate: Certificate;
  canManage: boolean;
  onChanged: () => void;
  onDelete: (certificate: Certificate) => void;
}) {
  const { t } = useI18n();
  const format = useFormat();
  const session = useSession();
  const { toast } = useToast();
  const [renewBusy, setRenewBusy] = useState(false);
  const [syncBusy, setSyncBusy] = useState(false);

  const isAcme = certificate.source === "acme";
  const inFlight = certificate.renewal_status === "issuing" || certificate.renewal_status === "renewing";
  const needsSync =
    certificate.last_sync_status === "pending" ||
    certificate.last_sync_status === "partial" ||
    certificate.last_sync_status === "failed";

  const triggerRenew = async () => {
    if (renewBusy || inFlight) return;
    setRenewBusy(true);
    try {
      await renewCertificate(session.config, session.config.workspaceId ?? "", certificate.id);
      toast({ message: t("infra.env.certRenewStarted") });
      onChanged();
    } catch (error) {
      toast({ message: error instanceof ApiFailure ? error.message : String(error), tone: "error" });
    } finally {
      setRenewBusy(false);
    }
  };

  const triggerSync = async () => {
    if (syncBusy) return;
    setSyncBusy(true);
    try {
      const updated = await syncCertificate(session.config, session.config.workspaceId ?? "", certificate.id);
      if (updated.last_sync_status === "synced") {
        toast({ message: t("infra.env.certSynced") });
      } else if (updated.last_sync_status === "pending") {
        toast({ message: t("infra.env.certSync.pending") });
      } else if (updated.last_sync_status === "partial" || updated.last_sync_status === "failed") {
        toast({
          message: updated.last_sync_error || t(`infra.env.certSync.${updated.last_sync_status}`),
          tone: "error",
        });
      } else {
        toast({ message: t("infra.env.certSyncNone") });
      }
      onChanged();
    } catch (error) {
      toast({ message: error instanceof ApiFailure ? error.message : String(error), tone: "error" });
    } finally {
      setSyncBusy(false);
    }
  };

  return (
    <div className="flex flex-col gap-1.5 rounded-lg border border-line bg-surface px-3 py-2.5">
      <div className="flex items-center gap-2">
        <StatePill tone={certTone(certificate)}>
          {inFlight ? <MosaicSpinner size={10} /> : null}
          {certStateLabel(t, certificate)}
        </StatePill>
        <div className="min-w-0 flex-1">
          <div className="flex items-center gap-1.5">
            <span className="truncate text-mini font-medium text-ink">{certificate.name}</span>
            <Tag className="shrink-0">
              {isAcme ? t("infra.env.certSource.acme") : t("infra.env.certSource.imported")}
            </Tag>
            {isAcme && certificate.dns_provider ? (
              <Tag className="shrink-0">{t(`infra.env.dnsProvider.${certificate.dns_provider}`)}</Tag>
            ) : null}
          </div>
          <div className="truncate font-mono text-micro text-ink-3">{certificate.domains.join(", ")}</div>
        </div>
        <div className="flex shrink-0 items-center gap-0.5">
          {canManage && isAcme ? (
            <Button
              size="icon"
              variant="ghost"
              aria-label={t("infra.env.certRenewNow")}
              title={t("infra.env.certRenewNow")}
              disabled={renewBusy || inFlight}
              onClick={() => void triggerRenew()}
            >
              {renewBusy ? <MosaicSpinner size={14} /> : <RefreshCw className="ic h-4 w-4" aria-hidden="true" />}
            </Button>
          ) : null}
          {canManage && needsSync ? (
            <Button
              size="icon"
              variant="ghost"
              aria-label={t("infra.env.certSyncNow")}
              title={t("infra.env.certSyncNow")}
              disabled={syncBusy}
              onClick={() => void triggerSync()}
            >
              {syncBusy ? <MosaicSpinner size={14} /> : <UploadCloud className="ic h-4 w-4" aria-hidden="true" />}
            </Button>
          ) : null}
          {canManage ? (
            <Button
              size="icon"
              variant="ghost"
              aria-label={t("infra.env.deleteCert")}
              title={t("infra.env.deleteCert")}
              disabled={inFlight}
              onClick={() => onDelete(certificate)}
            >
              <Trash2 className="ic h-4 w-4" aria-hidden="true" />
            </Button>
          ) : null}
        </div>
      </div>

      <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-micro text-ink-3">
        {certificate.not_after ? (
          <span>{t("infra.env.certExpires", { time: format.date(certificate.not_after) })}</span>
        ) : null}
        <span>{t("infra.env.certBound", { count: certificate.bound_route_count ?? 0 })}</span>
        {isAcme && certificate.auto_renew ? (
          <span className="inline-flex items-center gap-1 text-ink-2">
            <ShieldCheck className="h-3 w-3 text-brand-500" aria-hidden="true" />
            {t("infra.env.certAutoRenew")}
          </span>
        ) : null}
        {isAcme && certificate.last_renewed_at ? (
          <span>{t("infra.env.certLastRenewed", { time: format.date(certificate.last_renewed_at) })}</span>
        ) : null}
        {certificate.last_sync_status ? (
          <Pill
            size="sm"
            tone={
              certificate.last_sync_status === "synced"
                ? "ok"
                : certificate.last_sync_status === "pending" || certificate.last_sync_status === "partial"
                  ? "warn"
                  : "err"
            }
          >
            {t(`infra.env.certSync.${certificate.last_sync_status}`)}
          </Pill>
        ) : null}
      </div>

      {certificate.renewal_status === "failed" && certificate.renewal_error ? (
        <div
          className="truncate rounded-md bg-err-bg px-2 py-1 font-mono text-micro text-err"
          title={certificate.renewal_error}
        >
          {certificate.renewal_error}
        </div>
      ) : null}
      {needsSync && certificate.last_sync_error ? (
        <div
          className="truncate rounded-md bg-warn-bg px-2 py-1 font-mono text-micro text-warn"
          title={certificate.last_sync_error}
        >
          {certificate.last_sync_error}
        </div>
      ) : null}
    </div>
  );
}

/** Add a TLS certificate via ACME DNS-01 auto-issuance or manual PEM import. */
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
  const [mode, setMode] = useState<"acme" | "import">("acme");
  const [name, setName] = useState("");
  // ACME fields
  const [domainsInput, setDomainsInput] = useState("");
  const [dnsCredentialId, setDnsCredentialId] = useState("");
  const [directoryPreset, setDirectoryPreset] = useState<"letsencrypt" | "letsencrypt_staging" | "custom">("letsencrypt");
  const [customDirectory, setCustomDirectory] = useState("");
  const [acmeEmail, setAcmeEmail] = useState("");
  const [autoRenew, setAutoRenew] = useState(true);
  const [renewBeforeDays, setRenewBeforeDays] = useState("30");
  const [dnsDialogOpen, setDnsDialogOpen] = useState(false);
  // Manual import fields
  const [certificatePem, setCertificatePem] = useState("");
  const [privateKeyPem, setPrivateKeyPem] = useState("");

  const [busy, setBusy] = useState(false);
  const busyVisible = useMinimumVisible(busy, MIN_ACTION_MS);
  const [failure, setFailure] = useState<ApiFailure | null>(null);

  const dnsCredsState = useDNSCredentials(session.config, open);
  const dnsCredentials = dnsCredsState.data ?? [];

  useEffect(() => {
    if (!open) return;
    setMode("acme");
    setName("");
    setDomainsInput("");
    setDirectoryPreset("letsencrypt");
    setCustomDirectory("");
    setAcmeEmail("");
    setAutoRenew(true);
    setRenewBeforeDays("30");
    setCertificatePem("");
    setPrivateKeyPem("");
    setFailure(null);
  }, [open]);

  useEffect(() => {
    if (!open) return;
    const first = dnsCredentials[0];
    if (!dnsCredentialId && first) {
      setDnsCredentialId(first.id);
    }
  }, [open, dnsCredentials, dnsCredentialId]);

  const parsedDomains = useMemo(
    () =>
      domainsInput
        .split(/[\s,;]+/)
        .map((d) => d.trim())
        .filter(Boolean),
    [domainsInput],
  );

  const canSubmitAcme =
    Boolean(name.trim()) &&
    parsedDomains.length > 0 &&
    Boolean(dnsCredentialId) &&
    (directoryPreset !== "custom" || Boolean(customDirectory.trim()));

  const canSubmitImport = Boolean(name.trim() && certificatePem.trim() && privateKeyPem.trim());

  const submit = async () => {
    if (busy) return;
    if (mode === "acme" && !canSubmitAcme) return;
    if (mode === "import" && !canSubmitImport) return;
    setBusy(true);
    setFailure(null);
    try {
      const workspaceId = session.config.workspaceId ?? "";
      if (mode === "acme") {
        const parsedDays = Number(renewBeforeDays);
        await issueCertificate(session.config, workspaceId, {
          name: name.trim(),
          domains: parsedDomains,
          dns_credential_id: dnsCredentialId,
          acme_directory: directoryPreset === "custom" ? customDirectory.trim() : directoryPreset,
          acme_email: acmeEmail.trim() || undefined,
          auto_renew: autoRenew,
          renew_before_days: Number.isFinite(parsedDays) && parsedDays > 0 ? parsedDays : 30,
        });
        toast({ message: t("infra.env.certIssued") });
      } else {
        await importCertificate(session.config, workspaceId, {
          name: name.trim(),
          certificate_pem: certificatePem.trim(),
          private_key_pem: privateKeyPem.trim(),
        });
        toast({ message: t("infra.env.certImported") });
      }
      onDone();
      onClose();
    } catch (error) {
      setFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      <Modal
        open={open}
        onClose={onClose}
        parent={t("infra.title")}
        title={t("infra.env.addCert")}
        size="wide"
        lead={
          <span className="grid h-9 w-9 place-items-center rounded-[10px] bg-sage-100 text-brand-500">
            <FileKey className="ic" />
          </span>
        }
        footer={
          <>
            <Button onClick={onClose}>{t("common.cancel")}</Button>
            <Button
              variant="primary"
              onClick={() => void submit()}
              disabled={busyVisible || (mode === "acme" ? !canSubmitAcme : !canSubmitImport)}
            >
              {busyVisible ? <MosaicSpinner size={14} /> : null}
              {mode === "acme" ? t("infra.env.issueCert") : t("infra.env.importCert")}
            </Button>
          </>
        }
      >
        <div className="mb-1">
          <Segmented
            value={mode}
            onValueChange={(next) => {
              setMode(next);
              setFailure(null);
            }}
            options={[
              { value: "acme", label: t("infra.env.certMode.acme") },
              { value: "import", label: t("infra.env.certMode.import") },
            ]}
          />
        </div>

        <FormField label={t("infra.env.certName")} htmlFor="cert-name">
          <Input id="cert-name" value={name} onChange={(event) => setName(event.target.value)} autoComplete="off" />
        </FormField>

        {mode === "acme" ? (
          <>
            <FormField label={t("infra.env.certDomainsInput")} htmlFor="cert-domains">
              <Input
                id="cert-domains"
                value={domainsInput}
                onChange={(event) => setDomainsInput(event.target.value)}
                placeholder={t("infra.env.certDomainsPlaceholder")}
                autoComplete="off"
                spellCheck={false}
              />
            </FormField>

            <FormField label={t("infra.env.certDnsCredential")} htmlFor="cert-dns-cred">
              <div className="flex items-center gap-2">
                <div className="min-w-0 flex-1">
                  <Select value={dnsCredentialId} onValueChange={setDnsCredentialId}>
                    <SelectTrigger id="cert-dns-cred">
                      <SelectValue placeholder={t("infra.env.certDnsCredentialPlaceholder")} />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectGroup>
                        {dnsCredentials.map((cred) => (
                          <SelectItem key={cred.id} value={cred.id}>
                            {cred.name} ({t(`infra.env.dnsProvider.${cred.provider}`)})
                          </SelectItem>
                        ))}
                      </SelectGroup>
                    </SelectContent>
                  </Select>
                </div>
                <Button size="sm" onClick={() => setDnsDialogOpen(true)}>
                  <Plus className="ic" aria-hidden="true" />
                  {t("infra.env.addDnsCredential")}
                </Button>
              </div>
            </FormField>

            <div className="grid gap-3 sm:grid-cols-2">
              <FormField label={t("infra.env.certAcmeDirectory")} htmlFor="cert-acme-dir">
                <Select
                  value={directoryPreset}
                  onValueChange={(value) => setDirectoryPreset(value as "letsencrypt" | "letsencrypt_staging" | "custom")}
                >
                  <SelectTrigger id="cert-acme-dir">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectGroup>
                      <SelectItem value="letsencrypt">{t("infra.env.certAcmeDir.letsencrypt")}</SelectItem>
                      <SelectItem value="letsencrypt_staging">{t("infra.env.certAcmeDir.letsencrypt_staging")}</SelectItem>
                      <SelectItem value="custom">{t("infra.env.certAcmeDir.custom")}</SelectItem>
                    </SelectGroup>
                  </SelectContent>
                </Select>
              </FormField>
              <FormField label={t("infra.env.certAcmeEmail")} htmlFor="cert-acme-email">
                <Input
                  id="cert-acme-email"
                  type="email"
                  value={acmeEmail}
                  onChange={(event) => setAcmeEmail(event.target.value)}
                  placeholder="ops@example.com"
                  autoComplete="off"
                />
              </FormField>
            </div>

            {directoryPreset === "custom" ? (
              <FormField label={t("infra.env.certAcmeCustomUrl")} htmlFor="cert-acme-custom">
                <Input
                  id="cert-acme-custom"
                  value={customDirectory}
                  onChange={(event) => setCustomDirectory(event.target.value)}
                  placeholder="https://acme.example.com/directory"
                  autoComplete="off"
                  spellCheck={false}
                />
              </FormField>
            ) : null}

            <div className="flex flex-wrap items-center gap-4 pt-1">
              <label className="inline-flex cursor-pointer items-center gap-2 text-mini text-ink">
                <Checkbox checked={autoRenew} onCheckedChange={(checked) => setAutoRenew(Boolean(checked))} />
                <span>{t("infra.env.certAutoRenew")}</span>
              </label>
              {autoRenew ? (
                <div className="flex items-center gap-2">
                  <label htmlFor="cert-renew-days" className="text-micro text-ink-3">
                    {t("infra.env.certRenewBeforeDays")}
                  </label>
                  <Input
                    id="cert-renew-days"
                    type="number"
                    min={1}
                    max={60}
                    className="w-20"
                    value={renewBeforeDays}
                    onChange={(event) => setRenewBeforeDays(event.target.value)}
                  />
                </div>
              ) : null}
            </div>
          </>
        ) : (
          <>
            <FormField label={t("infra.env.certPem")} htmlFor="cert-pem">
              <RichTextInput
                id="cert-pem"
                rows={6}
                plain
                spellCheck={false}
                value={certificatePem}
                onChange={setCertificatePem}
                placeholder="-----BEGIN CERTIFICATE-----"
              />
            </FormField>
            <FormField label={t("infra.env.keyPem")} htmlFor="cert-key" hint={t("infra.env.keyPemHint")}>
              <RichTextInput
                id="cert-key"
                rows={5}
                plain
                spellCheck={false}
                value={privateKeyPem}
                onChange={setPrivateKeyPem}
                placeholder="-----BEGIN PRIVATE KEY-----"
              />
            </FormField>
          </>
        )}
        {failure ? <InfraError failure={failure} onRetry={() => void submit()} /> : null}
      </Modal>

      <DnsCredentialsDialog
        open={dnsDialogOpen}
        onClose={() => setDnsDialogOpen(false)}
        onCreated={(created) => {
          dnsCredsState.reload();
          setDnsCredentialId(created.id);
        }}
      />
    </>
  );
}

/** Manage workspace DNS provider credentials used for ACME DNS-01 challenges. */
export function DnsCredentialsDialog({
  open,
  onClose,
  onCreated,
}: {
  open: boolean;
  onClose: () => void;
  onCreated?: (credential: DNSCredential) => void;
}) {
  const { t } = useI18n();
  const session = useSession();
  const { toast } = useToast();
  const canManageCert = session.can("infra.cert.manage");
  const credentialsState = useDNSCredentials(session.config, open);
  const providersState = useDNSProviders(session.config, open);
  const credentials = credentialsState.data ?? [];
  const providers = providersState.data && providersState.data.length > 0 ? providersState.data : FALLBACK_DNS_PROVIDERS;

  const [adding, setAdding] = useState(false);
  const [name, setName] = useState("");
  const [provider, setProvider] = useState<"cloudflare" | "alidns" | "dnspod">("cloudflare");
  const [fieldValues, setFieldValues] = useState<Record<string, string>>({});
  const [busy, setBusy] = useState(false);
  const [deletingId, setDeletingId] = useState<string | null>(null);
  const [failure, setFailure] = useState<ApiFailure | null>(null);

  const selectedSpec = useMemo<DNSProviderSpec>(
    () => providers.find((item) => item.id === provider) ?? providers[0] ?? FALLBACK_DNS_PROVIDERS[0]!,
    [providers, provider],
  );

  useEffect(() => {
    if (!open) return;
    setFailure(null);
    setAdding(false);
    setName("");
    setProvider("cloudflare");
    setFieldValues({});
  }, [open]);

  const canSave =
    Boolean(name.trim()) &&
    selectedSpec.fields.every((field) => !field.required || Boolean((fieldValues[field.key] ?? "").trim()));

  const create = async () => {
    if (busy || !canSave) return;
    setBusy(true);
    setFailure(null);
    try {
      const creds: Record<string, string> = {};
      for (const field of selectedSpec.fields) {
        const val = (fieldValues[field.key] ?? "").trim();
        if (val) creds[field.key] = val;
      }
      const created = await createDNSCredential(session.config, session.config.workspaceId ?? "", {
        name: name.trim(),
        provider: selectedSpec.id,
        credentials: creds,
      });
      toast({ message: t("infra.env.dnsCredCreated") });
      setName("");
      setFieldValues({});
      setAdding(false);
      credentialsState.reload();
      onCreated?.(created);
    } catch (error) {
      setFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setBusy(false);
    }
  };

  const remove = async (cred: DNSCredential) => {
    if (deletingId) return;
    setDeletingId(cred.id);
    setFailure(null);
    try {
      await deleteDNSCredential(session.config, session.config.workspaceId ?? "", cred.id);
      toast({ message: t("infra.env.dnsCredDeleted") });
      credentialsState.reload();
    } catch (error) {
      setFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setDeletingId(null);
    }
  };

  return (
    <Modal
      open={open}
      onClose={onClose}
      parent={t("infra.title")}
      title={t("infra.env.dnsCredentials")}
      size="wide"
      lead={
        <span className="grid h-9 w-9 place-items-center rounded-[10px] bg-sage-100 text-brand-500">
          <Cloud className="ic" aria-hidden="true" />
        </span>
      }
      footer={
        adding ? (
          <>
            <Button onClick={() => setAdding(false)} disabled={busy}>
              {t("common.cancel")}
            </Button>
            <Button variant="primary" onClick={() => void create()} disabled={busy || !canSave}>
              {busy ? <MosaicSpinner size={14} /> : null}
              {t("infra.env.addDnsCredential")}
            </Button>
          </>
        ) : (
          <>
            <Button onClick={onClose}>{t("common.close")}</Button>
            {canManageCert ? (
              <Button variant="primary" onClick={() => setAdding(true)}>
                <Plus className="ic" aria-hidden="true" />
                {t("infra.env.addDnsCredential")}
              </Button>
            ) : null}
          </>
        )
      }
    >
      {adding ? (
        <div className="flex flex-col gap-3">
          <FormField label={t("infra.env.dnsCredName")} htmlFor="dns-cred-name">
            <Input
              id="dns-cred-name"
              value={name}
              onChange={(event) => setName(event.target.value)}
              placeholder="Cloudflare Production"
              autoComplete="off"
            />
          </FormField>
          <FormField label={t("infra.env.dnsProvider")} htmlFor="dns-cred-provider">
            <Segmented
              value={provider}
              onValueChange={(next) => {
                setProvider(next);
                setFieldValues({});
              }}
              options={providers.map((spec) => ({
                value: spec.id,
                label: t(`infra.env.dnsProvider.${spec.id}`),
              }))}
            />
          </FormField>
          {selectedSpec.fields.map((field) => (
            <FormField key={field.key} label={field.label} htmlFor={`dns-field-${field.key}`}>
              <Input
                id={`dns-field-${field.key}`}
                type={field.secret ? "password" : "text"}
                value={fieldValues[field.key] ?? ""}
                onChange={(event) =>
                  setFieldValues((current) => ({ ...current, [field.key]: event.target.value }))
                }
                autoComplete="new-password"
                spellCheck={false}
              />
            </FormField>
          ))}
        </div>
      ) : credentials.length === 0 ? (
        <div className="rounded-xl border border-dashed border-line-2 bg-surface-2 px-4 py-6 text-center">
          <div className="text-mini font-medium text-ink">{t("infra.env.dnsCredentialsEmpty")}</div>
        </div>
      ) : (
        <div className="flex max-h-[360px] flex-col gap-2 overflow-auto">
          {credentials.map((cred) => (
            <div
              key={cred.id}
              className="flex items-center gap-3 rounded-lg border border-line bg-surface px-3 py-2.5"
            >
              <Tag>{t(`infra.env.dnsProvider.${cred.provider}`)}</Tag>
              <div className="min-w-0 flex-1">
                <div className="truncate text-mini font-medium text-ink">{cred.name}</div>
              </div>
              <div className="text-micro text-ink-3">
                {t("infra.env.dnsCredBound", { count: cred.bound_certificate_count })}
              </div>
              {canManageCert ? (
                <Button
                  size="icon"
                  variant="ghost"
                  aria-label={t("infra.env.dnsCredDelete")}
                  disabled={deletingId === cred.id || cred.bound_certificate_count > 0}
                  onClick={() => void remove(cred)}
                >
                  {deletingId === cred.id ? (
                    <MosaicSpinner size={14} />
                  ) : (
                    <Trash2 className="ic h-4 w-4" aria-hidden="true" />
                  )}
                </Button>
              ) : null}
            </div>
          ))}
        </div>
      )}
      {failure ? <InfraError failure={failure} /> : null}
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
      lead={
        <span className="grid h-9 w-9 place-items-center rounded-[10px] bg-err-bg text-err">
          <KeyRound className="ic" />
        </span>
      }
      footer={
        <>
          <Button onClick={onClose}>{t("common.cancel")}</Button>
          <Button variant="danger" onClick={() => void submit()} disabled={busy}>
            {t("infra.env.deleteCert")}
          </Button>
        </>
      }
    >
      <div className="rounded-xl border border-line bg-surface-2 px-3.5 py-3 text-mini text-ink-2">
        {t("infra.env.deleteCertBody")}
      </div>
      {certificate ? (
        <div className="flex flex-wrap items-center gap-2 text-tiny text-ink-3">
          <StatePill tone={certTone(certificate)}>{certStateLabel(t, certificate)}</StatePill>
          <Tag className="font-mono">{certificate.domains.join(", ")}</Tag>
          {certificate.not_after ? (
            <span>{t("infra.env.certExpires", { time: format.date(certificate.not_after) })}</span>
          ) : null}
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
  const session = useSession();
  const canManageCert = session.can("infra.cert.manage");
  const [certDialogOpen, setCertDialogOpen] = useState(false);
  const [dnsDialogOpen, setDnsDialogOpen] = useState(false);
  const [certToDelete, setCertToDelete] = useState<Certificate | null>(null);

  useVisiblePolling(onChanged, open && hasInFlightCertificate(certificates), 3_000);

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
              <>
                <Button onClick={() => setDnsDialogOpen(true)}>
                  <Cloud className="ic" aria-hidden="true" />
                  {t("infra.env.dnsCredentials")}
                </Button>
                <Button variant="primary" onClick={() => setCertDialogOpen(true)}>
                  <Plus className="ic" aria-hidden="true" />
                  {t("infra.env.addCert")}
                </Button>
              </>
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
              <CertificateRowCard
                key={certificate.id}
                certificate={certificate}
                canManage={canManageCert}
                onChanged={onChanged}
                onDelete={setCertToDelete}
              />
            ))}
          </div>
        )}
      </Modal>
      <CertificateDialog open={certDialogOpen} onClose={() => setCertDialogOpen(false)} onDone={onChanged} />
      <DnsCredentialsDialog open={dnsDialogOpen} onClose={() => setDnsDialogOpen(false)} />
      <DeleteCertificateDialog
        certificate={certToDelete}
        open={Boolean(certToDelete)}
        onClose={() => setCertToDelete(null)}
        onDone={onChanged}
      />
    </>
  );
}
