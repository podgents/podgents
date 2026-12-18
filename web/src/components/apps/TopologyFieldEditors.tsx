import { memo } from "react";
import { HardDrive, Plus, Trash2 } from "lucide-react";

import { ClusterTopologyFields } from "@/components/apps/ClusterTopologyFields";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { cn } from "@/lib/cn";
import type { ServicePort, VolumeClaim } from "@/lib/delivery";
import { useI18n } from "@/lib/i18n";

export { ClusterTopologyFields };

/** Shared editable list of StatefulSet persistent volume claims. */
export const VolumesEditor = memo(function VolumesEditor({
  volumes,
  canEdit,
  onChange,
  showIcon,
  showColumnHeader,
  namePlaceholder,
  rowGridClassName,
  containerClassName,
}: {
  volumes: VolumeClaim[];
  canEdit: boolean;
  onChange: (next: VolumeClaim[]) => void;
  showIcon?: boolean;
  showColumnHeader?: boolean;
  namePlaceholder: string;
  rowGridClassName: string;
  containerClassName?: string;
}) {
  const { t } = useI18n();

  const updateAt = (idx: number, patch: Partial<VolumeClaim>) => {
    const next = [...volumes];
    next[idx] = { ...volumes[idx]!, ...patch };
    onChange(next);
  };

  return (
    <div className={cn("flex flex-col border-t border-line", containerClassName)}>
      <div className="flex items-center justify-between">
        <span className={cn("text-mini font-medium text-ink", showIcon && "inline-flex items-center gap-1.5")}>
          {showIcon ? <HardDrive className="h-3.5 w-3.5 text-ink-3" aria-hidden="true" /> : null}
          {t("apps.config.volumes")}
        </span>
        {canEdit ? (
          <Button
            size="sm"
            variant="outline"
            onClick={() =>
              onChange([
                ...volumes,
                { name: `data-${volumes.length + 1}`, mount_path: "/data", size: "10Gi", access_mode: "ReadWriteOnce" },
              ])
            }
          >
            <Plus className="ic h-3.5 w-3.5" aria-hidden="true" />
            {t("apps.config.addVolume")}
          </Button>
        ) : null}
      </div>
      {volumes.length > 0 ? (
        <div className="flex flex-col gap-2">
          {showColumnHeader ? (
            <div className={cn("hidden gap-2 text-micro text-ink-4 sm:grid", rowGridClassName)}>
              <span>{t("apps.config.volumeName")}</span>
              <span>{t("apps.config.mountPath")}</span>
              <span>{t("apps.config.volumeSize")}</span>
              <span>{t("apps.config.storageClass")}</span>
              <span>{t("apps.config.accessMode")}</span>
              <span className="w-6" />
            </div>
          ) : null}
          {volumes.map((vol, idx) => (
            <div key={idx} className={cn("grid items-center gap-2", rowGridClassName)}>
              <Input
                value={vol.name}
                disabled={!canEdit}
                placeholder={namePlaceholder}
                className="h-8 font-mono text-mini"
                onChange={(e) => updateAt(idx, { name: e.target.value })}
              />
              <Input
                value={vol.mount_path}
                disabled={!canEdit}
                placeholder="/var/lib/postgresql/data"
                className="h-8 font-mono text-mini"
                onChange={(e) => updateAt(idx, { mount_path: e.target.value })}
              />
              <Input
                value={vol.size}
                disabled={!canEdit}
                placeholder="10Gi"
                className="h-8 font-mono text-mini"
                onChange={(e) => updateAt(idx, { size: e.target.value })}
              />
              <Input
                value={vol.storage_class ?? ""}
                disabled={!canEdit}
                placeholder={t("apps.config.storageClassDefault")}
                className="h-8 font-mono text-mini"
                onChange={(e) => updateAt(idx, { storage_class: e.target.value })}
              />
              <Select
                value={vol.access_mode ?? "ReadWriteOnce"}
                disabled={!canEdit}
                onValueChange={(v) => updateAt(idx, { access_mode: v as VolumeClaim["access_mode"] })}
              >
                <SelectTrigger className="h-8 font-mono text-micro">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    <SelectItem value="ReadWriteOnce">ReadWriteOnce</SelectItem>
                    <SelectItem value="ReadWriteMany">ReadWriteMany</SelectItem>
                    <SelectItem value="ReadOnlyMany">ReadOnlyMany</SelectItem>
                  </SelectGroup>
                </SelectContent>
              </Select>
              {canEdit ? (
                <Button
                  size="icon-xs"
                  variant="ghost"
                  className="text-ink-4 hover:text-err"
                  onClick={() => onChange(volumes.filter((_, i) => i !== idx))}
                  aria-label={t("common.delete")}
                >
                  <Trash2 className="h-3.5 w-3.5" aria-hidden="true" />
                </Button>
              ) : null}
            </div>
          ))}
        </div>
      ) : null}
    </div>
  );
});

/** Shared editable list of extra container service ports. */
export const ExtraPortsEditor = memo(function ExtraPortsEditor({
  ports,
  canEdit,
  onChange,
  rowGridClassName,
  containerClassName,
}: {
  ports: ServicePort[];
  canEdit: boolean;
  onChange: (next: ServicePort[]) => void;
  rowGridClassName: string;
  containerClassName?: string;
}) {
  const { t } = useI18n();

  const updateAt = (idx: number, patch: Partial<ServicePort>) => {
    const next = [...ports];
    next[idx] = { ...ports[idx]!, ...patch };
    onChange(next);
  };

  return (
    <div className={cn("flex flex-col border-t border-line", containerClassName)}>
      <div className="flex items-center justify-between">
        <span className="text-mini font-medium text-ink">{t("apps.config.extraPorts")}</span>
        {canEdit ? (
          <Button
            size="sm"
            variant="outline"
            onClick={() => onChange([...ports, { name: `port-${ports.length + 1}`, port: 9090, protocol: "TCP" }])}
          >
            <Plus className="ic h-3.5 w-3.5" aria-hidden="true" />
            {t("apps.config.addPort")}
          </Button>
        ) : null}
      </div>
      {ports.length > 0 ? (
        <div className="flex flex-col gap-2">
          {ports.map((p, idx) => (
            <div key={idx} className={cn("grid items-center gap-2", rowGridClassName)}>
              <Input
                value={p.name}
                disabled={!canEdit}
                placeholder={t("apps.config.portName")}
                className="h-8 font-mono text-mini"
                onChange={(e) => updateAt(idx, { name: e.target.value })}
              />
              <Input
                type="number"
                min={1}
                max={65535}
                value={String(p.port)}
                disabled={!canEdit}
                className="h-8 font-mono text-mini"
                onChange={(e) => updateAt(idx, { port: Number(e.target.value) || 8080 })}
              />
              <Select
                value={p.protocol ?? "TCP"}
                disabled={!canEdit}
                onValueChange={(v) => updateAt(idx, { protocol: v as "TCP" | "UDP" })}
              >
                <SelectTrigger className="h-8">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    <SelectItem value="TCP">TCP</SelectItem>
                    <SelectItem value="UDP">UDP</SelectItem>
                  </SelectGroup>
                </SelectContent>
              </Select>
              {canEdit ? (
                <Button
                  size="icon-xs"
                  variant="ghost"
                  className="text-ink-4 hover:text-err"
                  onClick={() => onChange(ports.filter((_, i) => i !== idx))}
                  aria-label={t("common.delete")}
                >
                  <Trash2 className="h-3.5 w-3.5" aria-hidden="true" />
                </Button>
              ) : null}
            </div>
          ))}
        </div>
      ) : null}
    </div>
  );
});
