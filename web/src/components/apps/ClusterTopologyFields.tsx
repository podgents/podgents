import { memo, type ReactNode } from "react";

import { FormField } from "@/components/ui/form-field";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import type {
  ClusterTopology,
  PodAntiAffinityMode,
  PodManagementPolicy,
} from "@/lib/delivery";
import { useI18n } from "@/lib/i18n";

/** Shared cluster topology controls (anti-affinity, PDB, headless service, and HPA). */
export const ClusterTopologyFields = memo(function ClusterTopologyFields({
  idPrefix,
  isStateful,
  canEdit,
  cluster,
  onPatch,
  leading,
  gridClassName,
  hpaClassName,
}: {
  idPrefix: string;
  isStateful: boolean;
  canEdit: boolean;
  cluster: ClusterTopology;
  onPatch: (patch: Partial<ClusterTopology>) => void;
  leading?: ReactNode;
  gridClassName: string;
  hpaClassName: string;
}) {
  const { t } = useI18n();
  const hpaEnabled = !isStateful && Boolean(cluster.autoscaling?.enabled);

  return (
    <>
      <div className={gridClassName}>
        {leading}

        <FormField label={t("apps.config.antiAffinity")} htmlFor={`${idPrefix}-anti-affinity`}>
          <Select
            value={cluster.pod_anti_affinity ?? "none"}
            disabled={!canEdit}
            onValueChange={(v) => onPatch({ pod_anti_affinity: v as PodAntiAffinityMode })}
          >
            <SelectTrigger id={`${idPrefix}-anti-affinity`}>
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectGroup>
                <SelectItem value="none">{t("apps.config.antiAffinity.none")}</SelectItem>
                <SelectItem value="preferred">{t("apps.config.antiAffinity.preferred")}</SelectItem>
                <SelectItem value="required">{t("apps.config.antiAffinity.required")}</SelectItem>
              </SelectGroup>
            </SelectContent>
          </Select>
        </FormField>

        <FormField label={t("apps.config.minAvailable")} htmlFor={`${idPrefix}-pdb`}>
          <Input
            id={`${idPrefix}-pdb`}
            disabled={!canEdit}
            placeholder="1"
            value={cluster.min_available ?? ""}
            onChange={(e) => onPatch({ min_available: e.target.value })}
          />
        </FormField>

        {isStateful ? (
          <FormField label={t("apps.config.podManagementPolicy")} htmlFor={`${idPrefix}-pod-mgmt`}>
            <Select
              value={cluster.pod_management_policy ?? "OrderedReady"}
              disabled={!canEdit}
              onValueChange={(v) => onPatch({ pod_management_policy: v as PodManagementPolicy })}
            >
              <SelectTrigger id={`${idPrefix}-pod-mgmt`}>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  <SelectItem value="OrderedReady">{t("apps.config.podManagement.OrderedReady")}</SelectItem>
                  <SelectItem value="Parallel">{t("apps.config.podManagement.Parallel")}</SelectItem>
                </SelectGroup>
              </SelectContent>
            </Select>
          </FormField>
        ) : null}

        <div className="flex items-center justify-between rounded-md border border-line bg-surface-2/40 px-3 py-2">
          <span className="text-mini font-medium text-ink-2">{t("apps.config.headlessService")}</span>
          <Switch
            checked={isStateful || Boolean(cluster.headless_service)}
            disabled={!canEdit || isStateful}
            aria-label={t("apps.config.headlessService")}
            onCheckedChange={(checked) => onPatch({ headless_service: checked })}
          />
        </div>

        {!isStateful ? (
          <div className="flex items-center justify-between rounded-md border border-line bg-surface-2/40 px-3 py-2">
            <span className="text-mini font-medium text-ink-2">{t("apps.config.autoscaling")}</span>
            <Switch
              checked={hpaEnabled}
              disabled={!canEdit}
              aria-label={t("apps.config.autoscaling")}
              onCheckedChange={(enabled) =>
                onPatch({
                  autoscaling: enabled
                    ? { enabled: true, min_replicas: 2, max_replicas: 5, target_cpu_utilization: 75 }
                    : undefined,
                })
              }
            />
          </div>
        ) : null}
      </div>

      {hpaEnabled ? (
        <div className={hpaClassName}>
          <FormField label={t("apps.config.minReplicas")} htmlFor={`${idPrefix}-hpa-min`}>
            <Input
              id={`${idPrefix}-hpa-min`}
              type="number"
              min={1}
              disabled={!canEdit}
              value={String(cluster.autoscaling?.min_replicas ?? 2)}
              onChange={(e) =>
                onPatch({
                  autoscaling: {
                    enabled: true,
                    min_replicas: Math.max(1, Number(e.target.value) || 1),
                    max_replicas: cluster.autoscaling?.max_replicas ?? 5,
                    target_cpu_utilization: cluster.autoscaling?.target_cpu_utilization ?? 75,
                  },
                })
              }
            />
          </FormField>
          <FormField label={t("apps.config.maxReplicas")} htmlFor={`${idPrefix}-hpa-max`}>
            <Input
              id={`${idPrefix}-hpa-max`}
              type="number"
              min={1}
              disabled={!canEdit}
              value={String(cluster.autoscaling?.max_replicas ?? 5)}
              onChange={(e) =>
                onPatch({
                  autoscaling: {
                    enabled: true,
                    min_replicas: cluster.autoscaling?.min_replicas ?? 2,
                    max_replicas: Math.max(1, Number(e.target.value) || 2),
                    target_cpu_utilization: cluster.autoscaling?.target_cpu_utilization ?? 75,
                  },
                })
              }
            />
          </FormField>
          <FormField label={t("apps.config.targetCpu")} htmlFor={`${idPrefix}-hpa-cpu`}>
            <Input
              id={`${idPrefix}-hpa-cpu`}
              type="number"
              min={1}
              max={100}
              disabled={!canEdit}
              value={String(cluster.autoscaling?.target_cpu_utilization ?? 75)}
              onChange={(e) =>
                onPatch({
                  autoscaling: {
                    enabled: true,
                    min_replicas: cluster.autoscaling?.min_replicas ?? 2,
                    max_replicas: cluster.autoscaling?.max_replicas ?? 5,
                    target_cpu_utilization: Math.min(100, Math.max(1, Number(e.target.value) || 75)),
                  },
                })
              }
            />
          </FormField>
        </div>
      ) : null}
    </>
  );
});
