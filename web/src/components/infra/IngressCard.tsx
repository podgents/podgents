import { memo, useEffect, useState } from "react";
import { AlertTriangle, Check, Globe, Network, Pencil, RefreshCw, ShieldCheck, Trash2, Upload, Waypoints, Wifi } from "lucide-react";

import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { EntityLink } from "@/components/ui/entity-link";
import { Pill, StatusDot, Tag } from "@/components/ui/pill";
import { useToast } from "@/components/ui/toast";
import { useI18n } from "@/lib/i18n";
import {
  applyIngress, deleteIngress, isOperationTerminal, verifyIngress,
  type Certificate, type ClusterOperation, type Environment, type IngressRoute,
} from "@/lib/infra";
import { useFormat } from "@/lib/useFormat";
import { useSession } from "@/lib/session";
import { cn } from "@/lib/cn";
import { ConfirmActionModal, useAsyncAction, useOperationRunner } from "./primitives";
import { InfraError, ingressTone, layerTone, OperationProgress, StatePill } from "./shared";

/** Displays an ingress route with 4 independent health layers, per-cluster targets, and apply/verify actions. */
export const IngressCard = memo(function IngressCard({ route, environment, certificates, onChanged, onEdit }: {
  route: IngressRoute; environment: Environment; certificates: Certificate[]; onChanged: () => void; onEdit: (r: IngressRoute) => void;
}) {
  const { t } = useI18n();
  const format = useFormat();
  const session = useSession();
  const { toast } = useToast();
  const canManage = session.can("infra.ingress.manage"), ws = session.config.workspaceId ?? "";

  const [kindBusy, setKindBusy] = useState<"verify" | "apply" | "op">("apply");
  const [operation, setOperation] = useState<ClusterOperation | null>(null);
  const [deleting, setDeleting] = useState(false);
  const act = useAsyncAction(), delAct = useAsyncAction();

  const handleSettled = (s: ClusterOperation) => {
    toast(s.state === "succeeded" ? { message: t("infra.ingress.applyDone") } : s.state === "cancelled" ? { message: t("infra.op.cancelled") } : { message: t("infra.ingress.applyFailed"), tone: "error" });
    onChanged();
  };

  const opRunner = useOperationRunner(operation, handleSettled);
  useEffect(() => { act.setFailure(null); setOperation(null); }, [route.id]);

  const runAction = (kind: "verify" | "apply") => {
    setKindBusy(kind);
    void act.run(async () => {
      if (kind === "verify") {
        await verifyIngress(session.config, ws, route.id);
        toast({ message: t("infra.ingress.verifyDone") }); onChanged();
      } else {
        const res = await applyIngress(session.config, ws, route.id);
        setOperation(res.operation); opRunner.replace(res.operation);
        if (isOperationTerminal(res.operation.state)) handleSettled(res.operation);
      }
    });
  };

  const { status } = route;
  const cert = route.certificate ?? certificates.find((c) => c.id === route.certificate_id);
  const layers = [
    ["dns", t("infra.ingress.dns"), status.dns, Waypoints],
    ["certificate", t("infra.ingress.certificateStatus"), status.certificate, ShieldCheck],
    ["gateway", t("infra.ingress.gateway"), status.gateway, Network],
    ["connectivity", t("infra.ingress.connectivity"), status.connectivity, Wifi],
  ] as const;

  return (
    <>
      <div className="flex flex-col gap-3 rounded-xl border border-line bg-surface p-3.5">
        <div className="flex flex-wrap items-center gap-2">
          <span className="grid h-8 w-8 flex-none place-items-center rounded-[10px] bg-surface-3 text-ink-2"><Globe className="ic" aria-hidden="true" /></span>
          <div className="min-w-0 flex-1">
            <div className="flex flex-wrap items-center gap-1.5">
              <b className="truncate text-body font-semibold text-ink">{route.host}</b>
              <Tag className="font-mono">{route.path}</Tag>
              <Pill tone={route.tls ? "brand" : "neutral"} size="sm">{route.tls ? "HTTPS" : "HTTP"}</Pill>
            </div>
            <div className="mt-0.5 text-micro text-ink-3">
              {t("infra.ingress.port")} <span className="font-mono">{route.service_port}</span> · {environment.name}
              {route.address ? <> · <span className="font-mono">{route.address}</span></> : null}
            </div>
          </div>
          <StatePill tone={ingressTone(status.state)}>{t(`infra.ingress.state.${status.state}`)}</StatePill>
        </div>

        <div className="flex flex-wrap items-center gap-1.5">
          {layers.map(([key, label, layer, Icon]) => {
            const tone = layerTone(layer.state);
            const detail = [layer.detail || null, layer.addresses?.join(", ")].filter(Boolean).join(" · ");
            return (
              <span key={key} title={detail || undefined} aria-label={`${label}: ${t(`infra.ingress.layer.${layer.state}`)}`} className={cn("inline-flex min-w-0 items-center gap-1.5 rounded-pill border py-1 pl-2 pr-2.5 text-tiny", tone === "ok" ? "border-line bg-surface text-ink-2" : tone === "err" ? "border-err-line bg-err-bg text-err" : "border-warn-line bg-warn-bg text-warn")}>
                <Icon className="h-3.5 w-3.5 opacity-70" aria-hidden="true" /><span className="font-medium">{label}</span>
                {tone === "ok" ? <StatusDot tone="ok" /> : <span className="opacity-80">{t(`infra.ingress.layer.${layer.state}`)}</span>}
              </span>
            );
          })}
        </div>

        {status.gateway_targets?.length ? (
          <div className="flex flex-wrap items-center gap-1.5 text-micro">
            <span className="text-ink-4">{t("infra.ingress.gatewayTargets")}</span>
            {status.gateway_targets.map((tgt, idx) => (
              <EntityLink key={tgt.cluster_id ?? tgt.cluster ?? idx} kind="cluster" id={tgt.cluster_id} name={tgt.cluster ?? tgt.cluster_id?.slice(0, 8) ?? "—"} title={[tgt.namespace, tgt.detail || null].filter(Boolean).join(" · ") || undefined} variant="plain" className="inline-flex items-center gap-1.5 rounded-pill border border-line bg-surface px-2 py-0.5 text-micro hover:border-brand-400/50 hover:bg-surface-2">
                <StatusDot tone={tgt.state === "synced" ? "ok" : tgt.state === "failed" ? "err" : "warn"} />
                <span className="font-mono text-ink-2">{tgt.cluster ?? tgt.cluster_id?.slice(0, 8) ?? "—"}</span>
                <span className={tgt.state === "synced" ? "text-ink-3" : tgt.state === "failed" ? "text-err" : "text-warn"}>{t(`infra.ingress.layer.${tgt.state}`)}</span>
              </EntityLink>
            ))}
          </div>
        ) : <div className="text-micro text-ink-4">{t("infra.ingress.notApplied")}</div>}

        {canManage ? (
          <div className="flex flex-wrap items-center gap-1.5">
            <Button size="sm" variant="ghost" onClick={() => runAction("verify")} disabled={act.busyVisible || delAct.busyVisible}>{act.busyVisible && kindBusy === "verify" ? <MosaicSpinner size={12} /> : <RefreshCw className="ic h-3.5 w-3.5" aria-hidden="true" />}{t("infra.ingress.verify")}</Button>
            <Button size="sm" variant="ghost" onClick={() => runAction("apply")} disabled={act.busyVisible || delAct.busyVisible}>{act.busyVisible && kindBusy === "apply" ? <MosaicSpinner size={12} /> : <Upload className="ic h-3.5 w-3.5" aria-hidden="true" />}{t("infra.ingress.apply")}</Button>
            <Button size="sm" variant="ghost" onClick={() => onEdit(route)}><Pencil className="ic h-3.5 w-3.5" aria-hidden="true" />{t("infra.ingress.edit")}</Button>
            <Button size="sm" variant="ghost" className="ml-auto text-err" onClick={() => { setDeleting(true); delAct.setFailure(null); }}><Trash2 className="ic h-3.5 w-3.5" aria-hidden="true" />{t("infra.ingress.delete")}</Button>
          </div>
        ) : null}

        {cert ? (
          <div className="flex flex-wrap items-center gap-1.5 text-micro text-ink-3">
            {cert.state === "valid" ? <Check className="ic h-3 w-3 text-ok" aria-hidden="true" /> : <AlertTriangle className={cn("ic h-3 w-3", cert.state === "expiring" ? "text-warn" : "text-err")} aria-hidden="true" />}
            <span>{cert.name}</span>
            {cert.state !== "valid" ? <span className={cert.state === "expiring" ? "text-warn" : "text-err"}>{t(`infra.env.certState.${cert.state}`)}</span> : null}
            <span className="font-mono">{cert.domains.join(", ")}</span>
            {cert.not_after ? <span>{t("infra.env.certExpires", { time: format.date(cert.not_after) })}</span> : null}
          </div>
        ) : null}

        {act.failure ? <InfraError failure={act.failure} onRetry={kindBusy !== "op" ? () => runAction(kindBusy) : undefined} /> : null}
        {opRunner.current ? (
          <OperationProgress
            operation={opRunner.current}
            onRetry={() => { act.setFailure(null); setKindBusy("op"); void opRunner.exec("retry", (n) => { setOperation(n); if (isOperationTerminal(n.state)) handleSettled(n); }, act.setFailure); }}
            onCancel={() => { act.setFailure(null); setKindBusy("op"); void opRunner.exec("cancel", (n) => { setOperation(n); handleSettled(n); }, act.setFailure); }}
            cancelDisabled={opRunner.cancelling}
          />
        ) : null}
      </div>

      <ConfirmActionModal
        open={deleting} onClose={() => setDeleting(false)} title={t("infra.ingress.deleteTitle")}
        description={`${route.host}${route.path}`} body={t("infra.ingress.deleteBody")}
        confirmLabel={t("infra.ingress.delete")} busy={delAct.busyVisible} failure={delAct.failure}
        onConfirm={() => void delAct.run(async () => { await deleteIngress(session.config, ws, route.id); toast({ message: t("infra.ingress.deleteDone") }); setDeleting(false); onChanged(); })}
      />
    </>
  );
});
