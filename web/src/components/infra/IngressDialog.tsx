import { useEffect, useMemo, useState } from "react";
import { Globe } from "lucide-react";

import { useToast } from "@/components/ui/toast";
import { useI18n } from "@/lib/i18n";
import { createIngress, updateIngress, type Certificate, type Environment, type IngressRoute } from "@/lib/infra";
import { useSession } from "@/lib/session";
import { FieldFormModal, FieldGrid, ModalLead, RenderField, useAsyncAction } from "./primitives";

/** Creates or updates a domain ingress route for an app in an environment. */
export function IngressDialog({
  open, environment, appId, appName, apps, defaultPort, route, certificates, onClose, onDone,
}: {
  open: boolean; environment: Environment; appId?: string; appName?: string; apps?: { id: string; name: string }[];
  defaultPort?: number; route: IngressRoute | null; certificates: Certificate[]; onClose: () => void; onDone: () => void;
}) {
  const { t } = useI18n();
  const session = useSession();
  const { toast } = useToast();
  const [form, setForm] = useState({
    selectedAppId: appId ?? "", host: "", path: "/", pathType: "prefix" as "prefix" | "exact",
    port: String(defaultPort ?? 8080), priority: "100", tls: false, certificateId: "",
  });
  const action = useAsyncAction();
  const usableCerts = useMemo(() => certificates.filter((c) => c.state === "valid" || c.state === "expiring"), [certificates]);

  useEffect(() => {
    if (!open) return;
    setForm({
      selectedAppId: route?.app_id ?? appId ?? apps?.[0]?.id ?? "", host: route?.host ?? "", path: route?.path ?? "/",
      pathType: route?.path_type ?? "prefix", port: String(route?.service_port ?? defaultPort ?? 8080),
      priority: String(route?.priority ?? 100), tls: route?.tls ?? false, certificateId: route?.certificate_id ?? "",
    });
    action.setFailure(null);
  }, [open, route, appId, apps, defaultPort]);

  const set = <K extends keyof typeof form>(k: K) => (v: (typeof form)[K]) => setForm((c) => ({ ...c, [k]: v }));
  const effectiveAppId = route?.app_id ?? appId ?? form.selectedAppId;
  const needsAppSelect = !route && !appId && Boolean(apps?.length);
  const resolvedAppName = appName ?? apps?.find((a) => a.id === effectiveAppId)?.name;

  const submit = () => !action.busy && effectiveAppId && form.host.trim() && void action.run(async () => {
    const ws = session.config.workspaceId ?? "";
    const pri = form.priority.trim() === "" ? 100 : Number(form.priority);
    const body = {
      app_id: effectiveAppId, environment_id: environment.id, host: form.host.trim().toLowerCase(),
      path: form.path.trim() || "/", path_type: form.pathType, service_port: Number(form.port) || 8080,
      priority: Number.isFinite(pri) ? pri : 100, tls: form.tls, certificate_id: form.tls ? form.certificateId || undefined : undefined,
    };
    if (route) await updateIngress(session.config, ws, route.id, body); else await createIngress(session.config, ws, body);
    toast({ message: t(route ? "infra.ingress.updated" : "infra.ingress.created") });
    onDone(); onClose();
  });

  return (
    <FieldFormModal
      open={open} onClose={onClose} title={t(route ? "infra.ingress.editTitle" : "infra.ingress.createTitle")}
      description={t("infra.ingress.createDescription")} size="wide" lead={<ModalLead icon={<Globe className="ic" />} />}
      submitLabel={t(route ? "common.save" : "infra.env.addIngress")}
      submitDisabled={!effectiveAppId || !form.host.trim() || (form.tls && !form.certificateId)}
      busy={action.busyVisible} onSubmit={submit} failure={action.failure} onRetry={submit}
    >
      <div className="flex flex-wrap items-center gap-2 rounded-xl border border-line bg-surface-2 px-3 py-2 text-tiny text-ink-3">
        {resolvedAppName && !needsAppSelect ? <><span className="text-ink-2">{t("infra.ingress.app")}</span><span className="font-medium text-ink">{resolvedAppName}</span><span className="text-ink-4">·</span></> : null}
        <span className="text-ink-2">{t("infra.ingress.env")}</span>
        <span className="font-medium text-ink">{environment.name}</span>
      </div>
      {needsAppSelect ? <RenderField field={{ kind: "select", id: "ingress-app", label: t("infra.ingress.app"), value: form.selectedAppId, onChange: set("selectedAppId"), placeholder: t("infra.ingress.selectApp"), options: (apps ?? []).map((a) => ({ value: a.id, label: a.name })) }} /> : null}
      <FieldGrid fields={[
        { kind: "input", id: "ingress-host", label: t("infra.ingress.host"), hint: t("infra.ingress.hostHint"), value: form.host, onChange: set("host"), placeholder: "app.example.com", spellCheck: false },
        { kind: "input", id: "ingress-port", type: "number", min: 1, max: 65535, label: t("infra.ingress.port"), value: form.port, onChange: set("port") },
        { kind: "input", id: "ingress-path", label: t("infra.ingress.path"), value: form.path, onChange: set("path"), spellCheck: false },
        { kind: "select", id: "ingress-path-type", label: t("infra.ingress.pathType"), value: form.pathType, onChange: (v) => set("pathType")(v as typeof form.pathType), options: [{ value: "prefix", label: t("infra.ingress.pathType.prefix") }, { value: "exact", label: t("infra.ingress.pathType.exact") }] },
        { kind: "input", id: "ingress-priority", type: "number", min: 0, max: 1000, label: t("infra.ingress.priority"), value: form.priority, onChange: set("priority") },
        { kind: "switch", id: "ingress-tls", label: t("infra.ingress.tls"), hint: t("infra.ingress.certificateRequired"), checked: form.tls, onCheckedChange: set("tls"), text: t(form.tls ? "infra.ingress.tlsEnabled" : "infra.ingress.tlsDisabled") },
      ]} />
      {form.tls ? <RenderField field={{ kind: "select", id: "ingress-cert", label: t("infra.ingress.certificate"), hint: usableCerts.length === 0 ? t("infra.ingress.noCertificates") : undefined, value: form.certificateId, onChange: set("certificateId"), placeholder: t("infra.ingress.certificate"), options: usableCerts.map((c) => ({ value: c.id, label: `${c.name} · ${c.domains.join(", ")}` })) }} /> : null}
    </FieldFormModal>
  );
}
