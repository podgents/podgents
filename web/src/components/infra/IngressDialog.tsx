import { useEffect, useMemo, useState } from "react";
import { Globe } from "lucide-react";

import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { Modal } from "@/components/ui/modal";
import { FormField } from "@/components/ui/form-field";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { useToast } from "@/components/ui/toast";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { createIngress, updateIngress, type Certificate, type Environment, type IngressRoute } from "@/lib/infra";
import { useSession } from "@/lib/session";
import { MIN_ACTION_MS, useMinimumVisible } from "@/hooks/useMinimumVisible";
import { InfraError } from "./shared";

/** Domain ingress: host, path, port, priority, and certificate; HTTPS must bind a certificate covering the host. */
export function IngressDialog({
  open,
  environment,
  appId,
  appName,
  apps,
  defaultPort,
  route,
  certificates,
  onClose,
  onDone,
}: {
  open: boolean;
  environment: Environment;
  appId?: string;
  appName?: string;
  apps?: { id: string; name: string }[];
  defaultPort?: number;
  route: IngressRoute | null;
  certificates: Certificate[];
  onClose: () => void;
  onDone: () => void;
}) {
  const { t } = useI18n();
  const session = useSession();
  const { toast } = useToast();
  const [selectedAppId, setSelectedAppId] = useState(appId ?? "");
  const [host, setHost] = useState("");
  const [path, setPath] = useState("/");
  const [pathType, setPathType] = useState<"prefix" | "exact">("prefix");
  const [port, setPort] = useState(String(defaultPort ?? 8080));
  const [priority, setPriority] = useState("100");
  const [tls, setTls] = useState(false);
  const [certificateId, setCertificateId] = useState("");
  const [busy, setBusy] = useState(false);
  // Minimum visible duration for the spinner.
  const busyVisible = useMinimumVisible(busy, MIN_ACTION_MS);
  const [failure, setFailure] = useState<ApiFailure | null>(null);

  const usableCertificates = useMemo(
    () => certificates.filter((certificate) => certificate.state !== "expired" && certificate.state !== "not_yet_valid"),
    [certificates],
  );

  useEffect(() => {
    if (!open) return;
    setSelectedAppId(route?.app_id ?? appId ?? apps?.[0]?.id ?? "");
    setHost(route?.host ?? "");
    setPath(route?.path ?? "/");
    setPathType(route?.path_type ?? "prefix");
    setPort(String(route?.service_port ?? defaultPort ?? 8080));
    setPriority(String(route?.priority ?? 100));
    setTls(route?.tls ?? false);
    setCertificateId(route?.certificate_id ?? "");
    setFailure(null);
  }, [open, route, appId, apps, defaultPort]);

  const effectiveAppId = route?.app_id ?? appId ?? selectedAppId;
  const needsAppSelect = !route && !appId && Boolean(apps && apps.length > 0);
  const resolvedAppName = appName ?? apps?.find((item) => item.id === effectiveAppId)?.name;

  const submit = async () => {
    if (busy || !effectiveAppId || !host.trim()) return;
    setBusy(true);
    setFailure(null);
    const parsedPriority = priority.trim() === "" ? 100 : Number(priority);
    const body = {
      app_id: effectiveAppId,
      environment_id: environment.id,
      host: host.trim().toLowerCase(),
      path: path.trim() || "/",
      path_type: pathType,
      service_port: Number(port) || 8080,
      priority: Number.isFinite(parsedPriority) ? parsedPriority : 100,
      tls,
      certificate_id: tls ? certificateId || undefined : undefined,
    };
    try {
      if (route) await updateIngress(session.config, session.config.workspaceId ?? "", route.id, body);
      else await createIngress(session.config, session.config.workspaceId ?? "", body);
      toast({ message: route ? t("infra.ingress.updated") : t("infra.ingress.created") });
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
      title={route ? t("infra.ingress.editTitle") : t("infra.ingress.createTitle")}
      description={t("infra.ingress.createDescription")}
      size="wide"
      lead={<span className="grid h-9 w-9 place-items-center rounded-[10px] bg-sage-100 text-brand-500"><Globe className="ic" /></span>}
      footer={
        <>
          <Button onClick={onClose}>{t("common.cancel")}</Button>
          <Button variant="primary" onClick={() => void submit()} disabled={busyVisible || !effectiveAppId || !host.trim() || (tls && !certificateId)}>
            {busyVisible ? <MosaicSpinner size={14} /> : null}
            {route ? t("common.save") : t("infra.env.addIngress")}
          </Button>
        </>
      }
    >
      <div className="flex flex-wrap items-center gap-2 rounded-xl border border-line bg-surface-2 px-3 py-2 text-tiny text-ink-3">
        {resolvedAppName && !needsAppSelect ? (
          <>
            <span className="text-ink-2">{t("infra.ingress.app")}</span>
            <span className="font-medium text-ink">{resolvedAppName}</span>
            <span className="text-ink-4">·</span>
          </>
        ) : null}
        <span className="text-ink-2">{t("infra.ingress.env")}</span>
        <span className="font-medium text-ink">{environment.name}</span>
      </div>
      {needsAppSelect ? (
        <FormField label={t("infra.ingress.app")} htmlFor="ingress-app">
          <Select value={selectedAppId} onValueChange={setSelectedAppId}>
            <SelectTrigger id="ingress-app">
              <SelectValue placeholder={t("infra.ingress.selectApp")} />
            </SelectTrigger>
            <SelectContent>
              <SelectGroup>
                {(apps ?? []).map((app) => (
                  <SelectItem key={app.id} value={app.id}>
                    {app.name}
                  </SelectItem>
                ))}
              </SelectGroup>
            </SelectContent>
          </Select>
        </FormField>
      ) : null}
      <div className="grid gap-3 desk:grid-cols-2">
        <FormField label={t("infra.ingress.host")} htmlFor="ingress-host" hint={t("infra.ingress.hostHint")}>
          <Input id="ingress-host" value={host} onChange={(event) => setHost(event.target.value)} autoComplete="off" spellCheck={false} placeholder="app.example.com" />
        </FormField>
        <FormField label={t("infra.ingress.port")} htmlFor="ingress-port">
          <Input id="ingress-port" type="number" min={1} max={65535} value={port} onChange={(event) => setPort(event.target.value)} />
        </FormField>
        <FormField label={t("infra.ingress.path")} htmlFor="ingress-path">
          <Input id="ingress-path" value={path} onChange={(event) => setPath(event.target.value)} spellCheck={false} />
        </FormField>
        <FormField label={t("infra.ingress.pathType")} htmlFor="ingress-path-type">
          <Select value={pathType} onValueChange={(next) => setPathType(next as typeof pathType)}>
            <SelectTrigger id="ingress-path-type">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectGroup>
                <SelectItem value="prefix">{t("infra.ingress.pathType.prefix")}</SelectItem>
                <SelectItem value="exact">{t("infra.ingress.pathType.exact")}</SelectItem>
              </SelectGroup>
            </SelectContent>
          </Select>
        </FormField>
        <FormField label={t("infra.ingress.priority")} htmlFor="ingress-priority">
          <Input id="ingress-priority" type="number" min={0} max={1000} value={priority} onChange={(event) => setPriority(event.target.value)} />
        </FormField>
        <FormField
          label={t("infra.ingress.tls")}
          htmlFor="ingress-tls"
          hint={t("infra.ingress.certificateRequired")}
        >
          <div className="flex h-9 items-center gap-2 rounded-sm border border-line bg-surface px-3">
            <Switch id="ingress-tls" checked={tls} onCheckedChange={setTls} aria-label={t("infra.ingress.tls")} />
            <span className="text-mini text-ink-2">
              {tls ? t("infra.ingress.tlsEnabled") : t("infra.ingress.tlsDisabled")}
            </span>
          </div>
        </FormField>
      </div>
      {tls ? (
        <FormField label={t("infra.ingress.certificate")} htmlFor="ingress-cert" hint={usableCertificates.length === 0 ? t("infra.ingress.noCertificates") : undefined}>
          <Select value={certificateId} onValueChange={setCertificateId}>
            <SelectTrigger id="ingress-cert">
              <SelectValue placeholder={t("infra.ingress.certificate")} />
            </SelectTrigger>
            <SelectContent>
              <SelectGroup>
                {usableCertificates.map((certificate) => (
                  <SelectItem key={certificate.id} value={certificate.id}>
                    {certificate.name} · {certificate.domains.join(", ")}
                  </SelectItem>
                ))}
              </SelectGroup>
            </SelectContent>
          </Select>
        </FormField>
      ) : null}
      {failure ? <InfraError failure={failure} onRetry={() => void submit()} /> : null}
    </Modal>
  );
}
