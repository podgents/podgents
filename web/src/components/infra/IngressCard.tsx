import { useEffect, useState } from "react";
import { AlertTriangle, Check, Globe, Network, Pencil, RefreshCw, ShieldCheck, Trash2, Upload, Wifi, Waypoints } from "lucide-react";

import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { EntityLink } from "@/components/ui/entity-link";
import { Modal } from "@/components/ui/modal";
import { Pill, StatusDot, Tag } from "@/components/ui/pill";
import { useToast } from "@/components/ui/toast";
import { useOperationTracker } from "@/hooks/useInfra";
import { MIN_ACTION_MS, useMinimumHeld } from "@/hooks/useMinimumVisible";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import {
  applyIngress,
  cancelOperation,
  deleteIngress,
  isOperationTerminal,
  retryOperation,
  verifyIngress,
  type Certificate,
  type ClusterOperation,
  type Environment,
  type IngressRoute,
} from "@/lib/infra";
import { useFormat } from "@/lib/useFormat";
import { useSession } from "@/lib/session";
import { cn } from "@/lib/cn";
import { InfraError, ingressTone, layerTone, OperationProgress, StatePill } from "./shared";

/** Ingress status: DNS, certificate, gateway and connectivity are four independent layers; per-cluster gateway results are not collapsed into an overall success. */
export function IngressCard({
  route,
  environment,
  certificates,
  onChanged,
  onEdit,
}: {
  route: IngressRoute;
  environment: Environment;
  certificates: Certificate[];
  onChanged: () => void;
  onEdit: (route: IngressRoute) => void;
}) {
  const { t } = useI18n();
  const format = useFormat();
  const session = useSession();
  const canManage = session.can("infra.ingress.manage");
  const { toast } = useToast();
  const [busy, setBusy] = useState<"verify" | "apply" | "delete" | null>(null);
  // Minimum time the spinner stays visible.
  const busyVisible = useMinimumHeld(busy, null, MIN_ACTION_MS);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const [failedAction, setFailedAction] = useState<"verify" | "apply" | "op">("apply");
  const [operation, setOperation] = useState<ClusterOperation | null>(null);
  const [cancelling, setCancelling] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const [deleteFailure, setDeleteFailure] = useState<ApiFailure | null>(null);

  const handleSettled = (settled: ClusterOperation) => {
    if (settled.state === "succeeded") {
      toast({ message: t("infra.ingress.applyDone") });
    } else if (settled.state === "cancelled") {
      toast({ message: t("infra.op.cancelled") });
    } else {
      toast({ message: t("infra.ingress.applyFailed"), tone: "error" });
    }
    onChanged();
  };

  const tracker = useOperationTracker(session.config, operation, handleSettled);

  useEffect(() => {
    setFailure(null);
    setOperation(null);
  }, [route.id]);

  const verify = async () => {
    setBusy("verify");
    setFailure(null);
    setFailedAction("verify");
    try {
      await verifyIngress(session.config, session.config.workspaceId ?? "", route.id);
      toast({ message: t("infra.ingress.verifyDone") });
      onChanged();
    } catch (error) {
      setFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setBusy(null);
    }
  };

  const apply = async () => {
    setBusy("apply");
    setFailure(null);
    setFailedAction("apply");
    try {
      const result = await applyIngress(session.config, session.config.workspaceId ?? "", route.id);
      setOperation(result.operation);
      tracker.replace(result.operation);
      if (isOperationTerminal(result.operation.state)) {
        handleSettled(result.operation);
      }
    } catch (error) {
      setFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setBusy(null);
    }
  };

  const retry = async () => {
    const current = tracker.operation ?? operation;
    if (!current) return;
    setFailure(null);
    setFailedAction("op");
    try {
      const next = await retryOperation(session.config, session.config.workspaceId ?? "", current.id);
      setOperation(next);
      tracker.replace(next);
      if (isOperationTerminal(next.state)) {
        handleSettled(next);
      }
    } catch (error) {
      setFailure(error instanceof ApiFailure ? error : null);
    }
  };

  const cancel = async () => {
    const current = tracker.operation ?? operation;
    if (!current || cancelling) return;
    setCancelling(true);
    setFailure(null);
    setFailedAction("op");
    try {
      const next = await cancelOperation(session.config, session.config.workspaceId ?? "", current.id);
      setOperation(next);
      tracker.replace(next);
      handleSettled(next);
    } catch (error) {
      setFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setCancelling(false);
    }
  };

  const remove = async () => {
    setBusy("delete");
    setDeleteFailure(null);
    try {
      await deleteIngress(session.config, session.config.workspaceId ?? "", route.id);
      toast({ message: t("infra.ingress.deleteDone") });
      setDeleting(false);
      onChanged();
    } catch (error) {
      setDeleteFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setBusy(null);
    }
  };

  const status = route.status;
  const certificate = route.certificate ?? certificates.find((item) => item.id === route.certificate_id);

  return (
    <>
      <div className="flex flex-col gap-3 rounded-xl border border-line bg-surface p-3.5">
        <div className="flex flex-wrap items-center gap-2">
          <span className="grid h-8 w-8 flex-none place-items-center rounded-[10px] bg-surface-3 text-ink-2">
            <Globe className="ic" aria-hidden="true" />
          </span>
          <div className="min-w-0 flex-1">
            <div className="flex flex-wrap items-center gap-1.5">
              <b className="truncate text-body font-semibold text-ink">{route.host}</b>
              <Tag className="font-mono">{route.path}</Tag>
              {route.tls ? <Pill tone="brand" size="sm">HTTPS</Pill> : <Pill tone="neutral" size="sm">HTTP</Pill>}
            </div>
            <div className="mt-0.5 text-micro text-ink-3">
              {t("infra.ingress.port")} <span className="font-mono">{route.service_port}</span>
              <span className="mx-1.5">·</span>
              {environment.name}
              {route.address ? (
                <>
                  <span className="mx-1.5">·</span>
                  <span className="font-mono">{route.address}</span>
                </>
              ) : null}
            </div>
          </div>
          <StatePill tone={ingressTone(status.state)}>{t(`infra.ingress.state.${status.state}`)}</StatePill>
        </div>

        <div className="flex flex-wrap items-center gap-1.5">
          {([
            ["dns", t("infra.ingress.dns"), status.dns, <Waypoints key="dns" />],
            ["certificate", t("infra.ingress.certificateStatus"), status.certificate, <ShieldCheck key="cert" />],
            ["gateway", t("infra.ingress.gateway"), status.gateway, <Network key="gateway" />],
            ["connectivity", t("infra.ingress.connectivity"), status.connectivity, <Wifi key="connectivity" />],
          ] as const).map(([key, label, layer, icon]) => {
            const tone = layerTone(layer.state);
            const detail = [layer.detail || null, layer.addresses?.join(", ")]
              .filter(Boolean)
              .join(" · ");
            return (
              <span
                key={key}
                title={detail || undefined}
                aria-label={`${label}: ${t(`infra.ingress.layer.${layer.state}`)}`}
                className={cn(
                  "inline-flex min-w-0 items-center gap-1.5 rounded-pill border py-1 pl-2 pr-2.5 text-tiny",
                  tone === "ok" && "border-line bg-surface text-ink-2",
                  tone === "err" && "border-err-line bg-err-bg text-err",
                  tone !== "ok" && tone !== "err" && "border-warn-line bg-warn-bg text-warn",
                )}
              >
                <span className="[&_svg]:h-3.5 [&_svg]:w-3.5 opacity-70">{icon}</span>
                <span className="font-medium">{label}</span>
                {tone === "ok" ? (
                  <StatusDot tone="ok" />
                ) : (
                  <span className="opacity-80">{t(`infra.ingress.layer.${layer.state}`)}</span>
                )}
              </span>
            );
          })}
        </div>

        {status.gateway_targets && status.gateway_targets.length > 0 ? (
          <div className="flex flex-wrap items-center gap-1.5 text-micro">
            <span className="text-ink-4">{t("infra.ingress.gatewayTargets")}</span>
            {status.gateway_targets.map((target, index) => (
              <EntityLink
                key={`${target.cluster_id ?? target.cluster ?? index}`}
                kind="cluster"
                id={target.cluster_id}
                name={target.cluster ?? target.cluster_id?.slice(0, 8) ?? "—"}
                title={[target.namespace, target.detail || null].filter(Boolean).join(" · ") || undefined}
                variant="plain"
                className="inline-flex items-center gap-1.5 rounded-pill border border-line bg-surface px-2 py-0.5 text-micro hover:border-brand-400/50 hover:bg-surface-2"
              >
                <StatusDot tone={target.state === "synced" ? "ok" : target.state === "failed" ? "err" : "warn"} />
                <span className="font-mono text-ink-2">{target.cluster ?? target.cluster_id?.slice(0, 8) ?? "—"}</span>
                <span className={target.state === "synced" ? "text-ink-3" : target.state === "failed" ? "text-err" : "text-warn"}>
                  {t(`infra.ingress.layer.${target.state}`)}
                </span>
              </EntityLink>
            ))}
          </div>
        ) : (
          <div className="text-micro text-ink-4">{t("infra.ingress.notApplied")}</div>
        )}

        {canManage ? (
        <div className="flex flex-wrap items-center gap-1.5">
          <Button size="sm" variant="ghost" onClick={() => void verify()} disabled={busyVisible !== null}>
            {busyVisible === "verify" ? <MosaicSpinner size={12} /> : <RefreshCw className="ic h-3.5 w-3.5" aria-hidden="true" />}
            {t("infra.ingress.verify")}
          </Button>
          <Button size="sm" variant="ghost" onClick={() => void apply()} disabled={busyVisible !== null}>
            {busyVisible === "apply" ? <MosaicSpinner size={12} /> : <Upload className="ic h-3.5 w-3.5" aria-hidden="true" />}
            {t("infra.ingress.apply")}
          </Button>
          <Button size="sm" variant="ghost" onClick={() => onEdit(route)}>
            <Pencil className="ic h-3.5 w-3.5" aria-hidden="true" />
            {t("infra.ingress.edit")}
          </Button>
          <Button size="sm" variant="ghost" className="ml-auto text-err" onClick={() => { setDeleting(true); setDeleteFailure(null); }}>
            <Trash2 className="ic h-3.5 w-3.5" aria-hidden="true" />
            {t("infra.ingress.delete")}
          </Button>
        </div>
        ) : null}

        {certificate ? (
          <div className="flex flex-wrap items-center gap-1.5 text-micro text-ink-3">
            {certificate.state === "valid" ? (
              <Check className="ic h-3 w-3 text-ok" aria-hidden="true" />
            ) : (
              <AlertTriangle
                className={cn("ic h-3 w-3", certificate.state === "expiring" ? "text-warn" : "text-err")}
                aria-hidden="true"
              />
            )}
            <span>{certificate.name}</span>
            {certificate.state !== "valid" ? (
              <span className={certificate.state === "expiring" ? "text-warn" : "text-err"}>
                {t(`infra.env.certState.${certificate.state}`)}
              </span>
            ) : null}
            <span className="font-mono">{certificate.domains.join(", ")}</span>
            {certificate.not_after ? (
              <span>{t("infra.env.certExpires", { time: format.date(certificate.not_after) })}</span>
            ) : null}
          </div>
        ) : null}

        {failure ? (
          <InfraError
            failure={failure}
            onRetry={failedAction === "verify" ? () => void verify() : failedAction === "apply" ? () => void apply() : undefined}
          />
        ) : null}
        {operation ? (
          <OperationProgress
            operation={tracker.operation ?? operation}
            onRetry={() => void retry()}
            onCancel={() => void cancel()}
            cancelDisabled={cancelling}
          />
        ) : null}
      </div>

      <Modal
        open={deleting}
        onClose={() => setDeleting(false)}
        parent={t("infra.title")}
        title={t("infra.ingress.deleteTitle")}
        description={`${route.host}${route.path}`}
        footer={
          <>
            <Button onClick={() => setDeleting(false)}>{t("common.cancel")}</Button>
            <Button variant="danger" onClick={() => void remove()} disabled={busyVisible !== null}>{t("infra.ingress.delete")}</Button>
          </>
        }
      >
        <div className="rounded-xl border border-line bg-surface-2 px-3.5 py-3 text-mini text-ink-2">{t("infra.ingress.deleteBody")}</div>
        {deleteFailure ? <InfraError failure={deleteFailure} /> : null}
      </Modal>
    </>
  );
}
