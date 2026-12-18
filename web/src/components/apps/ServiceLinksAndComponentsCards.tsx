import { memo, useMemo } from "react";
import { Boxes, KeyRound, Link2, Pencil, Plus, Trash2 } from "lucide-react";

import { buildVarRows } from "@/components/apps/configHelpers";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { EntityLink } from "@/components/ui/entity-link";
import { FormField } from "@/components/ui/form-field";
import { Input } from "@/components/ui/input";
import { Pill, StatusDot, Tag } from "@/components/ui/pill";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import type { ComponentConfig, EnvironmentService, ServiceLink } from "@/lib/delivery";
import { useI18n } from "@/lib/i18n";

/** Displays linked environment services with add/remove controls. */
export const ServiceLinksCard = memo(function ServiceLinksCard({
  serviceLinks,
  envServices,
  canEdit,
  onOpenAdd,
  onRemove,
}: {
  serviceLinks: ServiceLink[];
  envServices: EnvironmentService[];
  canEdit: boolean;
  onOpenAdd: () => void;
  onRemove: (idx: number) => void;
}) {
  const { t } = useI18n();
  const serviceByKey = useMemo(
    () => new Map(envServices.map((s) => [`${s.app_id}:${s.component_name ?? ""}`, s])),
    [envServices],
  );

  return (
    <Card>
      <CardHeader className="flex-row items-center justify-between gap-2">
        <div className="flex items-center gap-2">
          <Link2 className="h-4 w-4 text-ink-3" aria-hidden="true" />
          <CardTitle>{t("apps.config.serviceLinks")}</CardTitle>
        </div>
        {canEdit ? (
          <Button size="sm" variant="outline" onClick={onOpenAdd}>
            <Plus className="ic h-3.5 w-3.5" aria-hidden="true" />
            {t("apps.config.addServiceLink")}
          </Button>
        ) : null}
      </CardHeader>
      <CardContent>
        {serviceLinks.length === 0 ? (
          <span className="text-small text-ink-3">—</span>
        ) : (
          <div className="flex flex-wrap gap-2">
            {serviceLinks.map((link, idx) => {
              const key = `${link.app_id}:${link.component_name ?? ""}`;
              const svc = serviceByKey.get(key);
              const label = svc?.service_name ?? link.component_name ?? link.app_id.slice(0, 8);
              return (
                <Pill key={key} tone="neutral" size="default" className="gap-2 pr-1.5">
                  <StatusDot tone={svc?.state === "ready" ? "ok" : "warn"} />
                  <EntityLink kind="app" id={link.app_id} name={label} className="font-mono" />
                  {link.alias ? <Tag className="font-mono">{link.alias}</Tag> : null}
                  {canEdit ? (
                    <button
                      type="button"
                      className="rounded-xs p-0.5 text-ink-4 hover:text-err"
                      aria-label={t("common.delete")}
                      onClick={() => onRemove(idx)}
                    >
                      <Trash2 className="h-3 w-3" aria-hidden="true" />
                    </button>
                  ) : null}
                </Pill>
              );
            })}
          </div>
        )}
      </CardContent>
    </Card>
  );
});

/** Displays the multi-component topology table with edit/delete actions. */
export const ComponentsTableCard = memo(function ComponentsTableCard({
  components,
  canEdit,
  onAdd,
  onEdit,
  onRemove,
}: {
  components: ComponentConfig[];
  canEdit: boolean;
  onAdd: () => void;
  onEdit: (idx: number, comp: ComponentConfig) => void;
  onRemove: (idx: number) => void;
}) {
  const { t } = useI18n();

  return (
    <Card>
      <CardHeader className="flex-row items-center justify-between gap-2">
        <div className="flex items-center gap-2">
          <Boxes className="h-4 w-4 text-ink-3" aria-hidden="true" />
          <CardTitle>{t("apps.config.components")}</CardTitle>
        </div>
        {canEdit ? (
          <Button size="sm" variant="outline" onClick={onAdd}>
            <Plus className="ic h-3.5 w-3.5" aria-hidden="true" />
            {t("apps.config.addComponent")}
          </Button>
        ) : null}
      </CardHeader>
      <CardContent className={components.length > 0 ? "p-0" : undefined}>
        {components.length === 0 ? (
          <span className="text-small text-ink-3">{t("apps.config.noComponents")}</span>
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead className="pl-5">{t("apps.config.componentName")}</TableHead>
                <TableHead>{t("apps.form.workloadKind")}</TableHead>
                <TableHead className="text-right">{t("apps.registry.ports")}</TableHead>
                <TableHead className="text-right">{t("apps.config.componentReplicas")}</TableHead>
                {canEdit ? <TableHead className="w-[72px] pr-4" /> : null}
              </TableRow>
            </TableHeader>
            <TableBody>
              {components.map((comp, idx) => (
                <ComponentTableRow
                  key={idx}
                  comp={comp}
                  idx={idx}
                  canEdit={canEdit}
                  onEdit={onEdit}
                  onRemove={onRemove}
                />
              ))}
            </TableBody>
          </Table>
        )}
      </CardContent>
    </Card>
  );
});

const ComponentTableRow = memo(function ComponentTableRow({
  comp,
  idx,
  canEdit,
  onEdit,
  onRemove,
}: {
  comp: ComponentConfig;
  idx: number;
  canEdit: boolean;
  onEdit: (idx: number, comp: ComponentConfig) => void;
  onRemove: (idx: number) => void;
}) {
  const { t } = useI18n();
  const secretCount = useMemo(
    () => buildVarRows(comp.env, comp.secrets, comp.secret_ops).filter((r) => r.sensitive).length,
    [comp.env, comp.secrets, comp.secret_ops],
  );
  const probeType =
    comp.health_check?.type ??
    (comp.health_check?.path
      ? "http"
      : comp.health_check?.command?.length
        ? "exec"
        : comp.health_check?.port
          ? "tcp"
          : "");

  return (
    <TableRow>
      <TableCell className="pl-5">
        <div className="flex flex-wrap items-center gap-1.5">
          <span className="font-mono text-mini font-medium text-ink">{comp.name}</span>
          {probeType ? <Tag className="font-mono">{probeType}</Tag> : null}
          {secretCount > 0 ? (
            <Tag className="inline-flex items-center gap-1 font-mono">
              <KeyRound className="h-2.5 w-2.5" aria-hidden="true" />
              {secretCount}
            </Tag>
          ) : null}
        </div>
      </TableCell>
      <TableCell>
        <Tag className="font-mono">{comp.workload_kind}</Tag>
      </TableCell>
      <TableCell className="text-right font-mono text-mini">{comp.service_port}</TableCell>
      <TableCell className="text-right font-mono text-mini">{comp.replicas}x</TableCell>
      {canEdit ? (
        <TableCell className="pr-4 text-right">
          <div className="inline-flex items-center gap-1">
            <Button
              size="icon-xs"
              variant="ghost"
              aria-label={t("common.edit")}
              onClick={() => onEdit(idx, comp)}
            >
              <Pencil className="h-3.5 w-3.5" aria-hidden="true" />
            </Button>
            <Button
              size="icon-xs"
              variant="ghost"
              className="text-ink-4 hover:text-err"
              aria-label={t("common.delete")}
              onClick={() => onRemove(idx)}
            >
              <Trash2 className="h-3.5 w-3.5" aria-hidden="true" />
            </Button>
          </div>
        </TableCell>
      ) : null}
    </TableRow>
  );
});

/** Dialog for selecting an environment service and optional alias to link. */
export function AddServiceLinkDialog({
  open,
  onOpenChange,
  envServices,
  selectedServiceKey,
  onSelectedServiceKeyChange,
  linkAlias,
  onLinkAliasChange,
  onConfirm,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  envServices: EnvironmentService[];
  selectedServiceKey: string;
  onSelectedServiceKeyChange: (key: string) => void;
  linkAlias: string;
  onLinkAliasChange: (alias: string) => void;
  onConfirm: () => void;
}) {
  const { t } = useI18n();

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-[420px]">
        <DialogHeader>
          <DialogTitle>{t("apps.config.addServiceLink")}</DialogTitle>
        </DialogHeader>
        <div className="flex flex-col gap-3 py-1">
          {envServices.length === 0 ? (
            <span className="text-small text-ink-3">{t("apps.config.noOtherServices")}</span>
          ) : (
            <>
              <FormField label={t("apps.registry.service")} htmlFor="link-svc-select">
                <Select value={selectedServiceKey} onValueChange={onSelectedServiceKeyChange}>
                  <SelectTrigger id="link-svc-select">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectGroup>
                      {envServices.map((svc) => {
                        const key = `${svc.app_id}:${svc.component_name ?? ""}`;
                        return (
                          <SelectItem key={key} value={key}>
                            <span className="font-mono">{svc.service_name}</span>
                          </SelectItem>
                        );
                      })}
                    </SelectGroup>
                  </SelectContent>
                </Select>
              </FormField>
              <FormField label={t("apps.config.serviceLinkAlias")} htmlFor="link-alias-input">
                <Input
                  id="link-alias-input"
                  value={linkAlias}
                  placeholder="PRIMARY_DB"
                  spellCheck={false}
                  className="font-mono text-mini"
                  onChange={(e) => onLinkAliasChange(e.target.value)}
                />
              </FormField>
            </>
          )}
        </div>
        <DialogFooter className="border-t border-line-soft pt-3">
          <Button variant="ghost" onClick={() => onOpenChange(false)}>
            {t("common.cancel")}
          </Button>
          {envServices.length > 0 ? (
            <Button variant="primary" onClick={onConfirm}>
              {t("common.confirm")}
            </Button>
          ) : null}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
