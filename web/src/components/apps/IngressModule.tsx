import { useMemo, useState } from "react";
import {
  ChevronDown,
  Globe,
  Lock,
  MoreHorizontal,
  Network,
  Pencil,
  Plus,
  RefreshCw,
  ShieldCheck,
  Trash2,
  Upload,
  Waypoints,
  Wifi,
} from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { IngressDialog } from "@/components/infra/IngressDialog";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible";
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { EntityLink } from "@/components/ui/entity-link";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { Pill, StatusDot, Tag } from "@/components/ui/pill";
import { StatePanel } from "@/components/ui/state-panel";
import { useToast } from "@/components/ui/toast";
import { useCertificates, useEnvironmentIngresses } from "@/hooks/useInfra";
import type { App } from "@/lib/delivery";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import {
  applyIngress,
  deleteIngress,
  verifyIngress,
  type Certificate,
  type Environment,
  type IngressRoute,
} from "@/lib/infra";
import { useSession } from "@/lib/session";
import { cn } from "@/lib/cn";

/** Unified ingress module: domain + path -> service port with consolidated status badge expandable to 4 layers. */
export function IngressModule({
  app,
  environment,
}: {
  app: App;
  environment: Environment | null;
}) {
  const { t } = useI18n();
  const session = useSession();
  const environmentId = environment?.id ?? null;

  const ingressesState = useEnvironmentIngresses(session.config, environmentId);
  const certificatesState = useCertificates(session.config);
  const canManage = session.can("infra.ingress.manage");

  const [creating, setCreating] = useState(false);
  const [editing, setEditing] = useState<IngressRoute | null>(null);

  const routes = useMemo(
    () => (ingressesState.data ?? []).filter((route) => route.app_id === app.id),
    [ingressesState.data, app.id],
  );

  if (!environment) {
    return (
      <Card>
        <StatePanel kind="empty" prop="wrench" size="sm" title={t("apps.env.empty.title")} />
      </Card>
    );
  }

  return (
    <div className="flex flex-col gap-4 animate-rise">
      {canManage ? (
        <div className="flex justify-end">
          <Button size="sm" variant="primary" onClick={() => setCreating(true)}>
            <Plus className="ic h-3.5 w-3.5" aria-hidden="true" />
            {t("apps.ingress.add")}
          </Button>
        </div>
      ) : null}

      {ingressesState.failure ? (
        <ErrorNotice failure={ingressesState.failure} onRetry={ingressesState.reload} />
      ) : ingressesState.loading && routes.length === 0 ? (
        <Card>
          <StatePanel kind="loading" title={t("common.loading")} />
        </Card>
      ) : routes.length === 0 ? (
        <Card>
          <StatePanel
            kind="empty"
            prop="cloud"
            size="sm"
            title={t("apps.ingress.empty.title")}
            action={
              canManage ? (
                <Button size="sm" variant="primary" onClick={() => setCreating(true)}>
                  <Globe className="ic h-3.5 w-3.5" aria-hidden="true" />
                  {t("apps.ingress.add")}
                </Button>
              ) : undefined
            }
          />
        </Card>
      ) : (
        <div className="flex flex-col gap-3">
          {routes.map((route) => (
            <CompactIngressCard
              key={route.id}
              route={route}
              certificates={certificatesState.data ?? []}
              canManage={canManage}
              onEdit={setEditing}
              onChanged={ingressesState.reload}
            />
          ))}
        </div>
      )}

      <IngressDialog
        open={creating || editing !== null}
        environment={environment}
        appId={app.id}
        appName={app.name}
        defaultPort={app.service_port}
        route={editing}
        certificates={certificatesState.data ?? []}
        onClose={() => {
          setCreating(false);
          setEditing(null);
        }}
        onDone={ingressesState.reload}
      />
    </div>
  );
}

function CompactIngressCard({
  route,
  certificates,
  canManage,
  onEdit,
  onChanged,
}: {
  route: IngressRoute;
  certificates: Certificate[];
  canManage: boolean;
  onEdit: (route: IngressRoute) => void;
  onChanged: () => void;
}) {
  const { t } = useI18n();
  const session = useSession();
  const { toast } = useToast();
  const [open, setOpen] = useState(false);
  const [confirmDeleteOpen, setConfirmDeleteOpen] = useState(false);
  const [busy, setBusy] = useState<"verify" | "apply" | "delete" | null>(null);
  const [failure, setFailure] = useState<ApiFailure | null>(null);

  const tone =
    route.status.state === "ready"
      ? "ok"
      : route.status.state === "not_ready"
        ? "err"
        : "warn";

  const statusLabel =
    tone === "ok"
      ? t("apps.ingress.statusReady")
      : tone === "err"
        ? t("apps.ingress.statusError")
        : t("apps.ingress.statusPending");

  const certificate = route.certificate ?? certificates.find((c) => c.id === route.certificate_id);

  const runAction = async (kind: "verify" | "apply" | "delete") => {
    if (busy) return;
    setBusy(kind);
    setFailure(null);
    try {
      const ws = session.config.workspaceId ?? "";
      if (kind === "verify") {
        await verifyIngress(session.config, ws, route.id);
        toast({ message: t("infra.ingress.verifyDone") });
      } else if (kind === "apply") {
        await applyIngress(session.config, ws, route.id);
        toast({ message: t("infra.ingress.applyDone") });
      } else {
        await deleteIngress(session.config, ws, route.id);
        setConfirmDeleteOpen(false);
        toast({ message: t("infra.ingress.deleteDone") });
      }
      onChanged();
    } catch (error) {
      setFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setBusy(null);
    }
  };

  const layers = [
    { key: "dns", label: t("infra.ingress.dns"), state: route.status.dns.state, detail: route.status.dns.detail, icon: Waypoints },
    { key: "cert", label: t("infra.ingress.certificateStatus"), state: route.status.certificate.state, detail: route.status.certificate.detail, icon: ShieldCheck },
    { key: "gw", label: t("infra.ingress.gateway"), state: route.status.gateway.state, detail: route.status.gateway.detail, icon: Network },
    { key: "conn", label: t("infra.ingress.connectivity"), state: route.status.connectivity.state, detail: route.status.connectivity.detail, icon: Wifi },
  ];

  return (
    <Collapsible open={open} onOpenChange={setOpen}>
      <Card className="overflow-hidden transition-colors">
        <CardContent className="flex flex-wrap items-center justify-between gap-3 py-3.5">
          <CollapsibleTrigger asChild>
            <button type="button" className="flex min-w-0 flex-1 items-center gap-3 text-left">
              <span className="grid size-9 flex-none place-items-center rounded-lg bg-surface-2 text-ink-2">
                {route.tls ? <Lock className="h-4 w-4 text-brand-500" aria-hidden="true" /> : <Globe className="h-4 w-4" aria-hidden="true" />}
              </span>
              <div className="min-w-0 flex-1">
                <div className="flex flex-wrap items-center gap-1.5">
                  <span className="max-w-full truncate font-mono text-body font-semibold text-ink">
                    {route.tls ? "https://" : "http://"}
                    {route.host}
                    {route.path === "/" ? "" : route.path}
                  </span>
                  <span className="text-micro text-ink-4">→</span>
                  <Tag className="font-mono">:{route.service_port}</Tag>
                </div>
                {certificate ? (
                  <div className="mt-0.5 text-micro text-ink-3">{certificate.name}</div>
                ) : null}
              </div>
            </button>
          </CollapsibleTrigger>

          <div className="flex flex-none items-center gap-2">
            <CollapsibleTrigger asChild>
              <button type="button" className="inline-flex items-center gap-1.5">
                <Pill tone={tone} size="sm">
                  <StatusDot tone={tone} />
                  {statusLabel}
                </Pill>
                <ChevronDown
                  className={cn("h-4 w-4 text-ink-4 transition-transform duration-200", open && "rotate-180")}
                  aria-hidden="true"
                />
              </button>
            </CollapsibleTrigger>

            {canManage ? (
              <DropdownMenu>
                <DropdownMenuTrigger asChild>
                  <Button size="icon-sm" variant="ghost" disabled={busy !== null} aria-label={t("common.more")}>
                    {busy ? <MosaicSpinner size={12} /> : <MoreHorizontal className="h-4 w-4" aria-hidden="true" />}
                  </Button>
                </DropdownMenuTrigger>
                <DropdownMenuContent align="end">
                  <DropdownMenuGroup>
                    <DropdownMenuItem onSelect={() => void runAction("verify")}>
                      <RefreshCw className="mr-2 h-3.5 w-3.5" aria-hidden="true" />
                      {t("infra.ingress.verify")}
                    </DropdownMenuItem>
                    <DropdownMenuItem onSelect={() => void runAction("apply")}>
                      <Upload className="mr-2 h-3.5 w-3.5" aria-hidden="true" />
                      {t("infra.ingress.apply")}
                    </DropdownMenuItem>
                    <DropdownMenuItem onSelect={() => onEdit(route)}>
                      <Pencil className="mr-2 h-3.5 w-3.5" aria-hidden="true" />
                      {t("infra.ingress.edit")}
                    </DropdownMenuItem>
                  </DropdownMenuGroup>
                  <DropdownMenuSeparator />
                  <DropdownMenuGroup>
                    <DropdownMenuItem className="text-err" onSelect={() => setConfirmDeleteOpen(true)}>
                      <Trash2 className="mr-2 h-3.5 w-3.5" aria-hidden="true" />
                      {t("infra.ingress.delete")}
                    </DropdownMenuItem>
                  </DropdownMenuGroup>
                </DropdownMenuContent>
              </DropdownMenu>
            ) : null}
          </div>
        </CardContent>

        {failure ? (
          <div className="border-t border-line-soft px-[18px] py-2.5">
            <ErrorNotice failure={failure} />
          </div>
        ) : null}

        <CollapsibleContent className="border-t border-line-soft bg-surface-2/30 px-[18px] py-3">
          <div className="flex flex-wrap items-center gap-2">
            {layers.map((layer) => {
              const Icon = layer.icon;
              const ok = layer.state === "ok" || layer.state === "valid" || layer.state === "synced" || layer.state === "ready" || layer.state === "not_required";
              const err = layer.state === "failed" || layer.state === "expired" || layer.state === "unresolved" || layer.state === "not_ready" || layer.state === "missing";
              return (
                <span
                  key={layer.key}
                  title={layer.detail || undefined}
                  className={cn(
                    "inline-flex items-center gap-1.5 rounded-pill border px-2.5 py-1 text-micro",
                    ok && "border-line bg-surface text-ink-2",
                    err && "border-err-line bg-err-bg text-err",
                    !ok && !err && "border-warn-line bg-warn-bg text-warn",
                  )}
                >
                  <Icon className="h-3.5 w-3.5 opacity-70" aria-hidden="true" />
                  <span className="font-medium">{layer.label}</span>
                  <StatusDot tone={ok ? "ok" : err ? "err" : "warn"} />
                </span>
              );
            })}
          </div>
          {layers.some((layer) => layer.detail && layer.state !== "ok" && layer.state !== "valid" && layer.state !== "synced" && layer.state !== "ready" && layer.state !== "not_required") ? (
            <div className="mt-2.5 flex flex-col gap-1">
              {layers
                .filter((layer) => layer.detail && layer.state !== "ok" && layer.state !== "valid" && layer.state !== "synced" && layer.state !== "ready" && layer.state !== "not_required")
                .map((layer) => (
                  <p key={`${layer.key}-detail`} className="m-0 break-words text-micro text-ink-3">
                    <span className="font-medium text-ink-2">{layer.label}:</span> {layer.detail}
                  </p>
                ))}
            </div>
          ) : null}
          {route.status.gateway_targets && route.status.gateway_targets.length > 0 ? (
            <div className="mt-2.5 flex flex-wrap items-center gap-1.5">
              {route.status.gateway_targets.map((target, idx) => (
                <EntityLink
                  key={`${target.cluster_id ?? idx}`}
                  kind="cluster"
                  id={target.cluster_id}
                  name={target.cluster ?? target.namespace ?? "—"}
                  variant="plain"
                  className="inline-flex items-center gap-1.5 rounded-pill border border-line bg-surface px-2 py-0.5 font-mono text-micro text-ink-2 hover:border-brand-400/50 hover:text-ink"
                >
                  <StatusDot tone={target.state === "synced" ? "ok" : target.state === "failed" ? "err" : "warn"} />
                  <span>{target.cluster ?? target.namespace ?? "—"}</span>
                </EntityLink>
              ))}
            </div>
          ) : null}
        </CollapsibleContent>
      </Card>

      <Dialog open={confirmDeleteOpen} onOpenChange={setConfirmDeleteOpen}>
        <DialogContent className="max-w-[420px]">
          <DialogHeader>
            <DialogTitle>{t("infra.ingress.deleteTitle")}</DialogTitle>
          </DialogHeader>
          <div className="flex flex-col gap-2 py-1">
            <span className="truncate font-mono text-mini font-medium text-ink">
              {route.tls ? "https://" : "http://"}
              {route.host}
              {route.path === "/" ? "" : route.path}
            </span>
            {failure ? <ErrorNotice failure={failure} /> : null}
          </div>
          <DialogFooter>
            <Button variant="ghost" disabled={busy === "delete"} onClick={() => setConfirmDeleteOpen(false)}>
              {t("common.cancel")}
            </Button>
            <Button variant="danger" disabled={busy !== null} onClick={() => void runAction("delete")}>
              {busy === "delete" ? <MosaicSpinner size={14} /> : null}
              {t("infra.ingress.delete")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </Collapsible>
  );
}
