import { memo, type Dispatch, type SetStateAction } from "react";
import { ChevronDown } from "lucide-react";

import type { RuntimeDraft } from "@/components/apps/configDrafts";
import { HealthCheckFields } from "@/components/apps/configHelpers";
import { Card, CardContent } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible";
import { FormField } from "@/components/ui/form-field";
import { Input } from "@/components/ui/input";
import { Tag } from "@/components/ui/pill";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";
import type { Environment } from "@/lib/infra";

/** Renders the collapsible runtime parameters and cluster scope configuration card. */
export const RuntimeParamsSection = memo(function RuntimeParamsSection({
  open,
  onOpenChange,
  runtime,
  setRuntime,
  defaultPort,
  clusters,
  canEdit,
  scopeEmpty,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  runtime: RuntimeDraft;
  setRuntime: Dispatch<SetStateAction<RuntimeDraft>>;
  defaultPort: number;
  clusters: Environment["clusters"];
  canEdit: boolean;
  scopeEmpty: boolean;
}) {
  const { t } = useI18n();
  const clusterList = clusters ?? [];

  return (
    <Collapsible open={open} onOpenChange={onOpenChange}>
      <Card>
        <CollapsibleTrigger asChild>
          <button
            type="button"
            className="flex w-full items-center justify-between gap-2 px-4 py-3.5 text-left transition-colors hover:bg-surface-2/40 desk:px-[18px]"
          >
            <div className="flex min-w-0 flex-wrap items-center gap-2">
              <span className="text-body-lg font-semibold text-ink">{t("apps.config.runtimeParams")}</span>
              <Tag>{`${runtime.replicas || 1}x`}</Tag>
              {runtime.health.type ? (
                <Tag className="max-w-full truncate font-mono">
                  {runtime.health.type === "http"
                    ? runtime.health.path || "/healthz"
                    : runtime.health.type === "tcp"
                      ? `tcp:${runtime.health.port || defaultPort}`
                      : "exec"}
                </Tag>
              ) : null}
            </div>
            <ChevronDown
              className={cn("h-4 w-4 text-ink-3 transition-transform duration-200", open && "rotate-180")}
              aria-hidden="true"
            />
          </button>
        </CollapsibleTrigger>
        <CollapsibleContent className="border-t border-line">
          <CardContent className="grid gap-4 pt-4 sm:grid-cols-2 lg:grid-cols-3">
            <FormField label={t("apps.config.replicas")} htmlFor="cfg-replicas">
              <Input
                id="cfg-replicas"
                type="number"
                min={0}
                max={10000}
                disabled={!canEdit}
                value={runtime.replicas}
                onChange={(e) => setRuntime((r) => ({ ...r, replicas: e.target.value }))}
              />
            </FormField>

            <FormField label="CPU Request (m)" htmlFor="cfg-cpu-req">
              <Input
                id="cfg-cpu-req"
                type="number"
                min={0}
                disabled={!canEdit}
                placeholder="100"
                value={runtime.cpuRequest}
                onChange={(e) => setRuntime((r) => ({ ...r, cpuRequest: e.target.value }))}
              />
            </FormField>

            <FormField label="CPU Limit (m)" htmlFor="cfg-cpu-lim">
              <Input
                id="cfg-cpu-lim"
                type="number"
                min={0}
                disabled={!canEdit}
                placeholder="500"
                value={runtime.cpuLimit}
                onChange={(e) => setRuntime((r) => ({ ...r, cpuLimit: e.target.value }))}
              />
            </FormField>

            <FormField label="Memory Request (MiB)" htmlFor="cfg-mem-req">
              <Input
                id="cfg-mem-req"
                type="number"
                min={0}
                disabled={!canEdit}
                placeholder="128"
                value={runtime.memRequestMb}
                onChange={(e) => setRuntime((r) => ({ ...r, memRequestMb: e.target.value }))}
              />
            </FormField>

            <FormField label="Memory Limit (MiB)" htmlFor="cfg-mem-lim">
              <Input
                id="cfg-mem-lim"
                type="number"
                min={0}
                disabled={!canEdit}
                placeholder="512"
                value={runtime.memLimitMb}
                onChange={(e) => setRuntime((r) => ({ ...r, memLimitMb: e.target.value }))}
              />
            </FormField>

            <div className="sm:col-span-2 lg:col-span-3">
              <HealthCheckFields
                idPrefix="cfg-health"
                value={runtime.health}
                defaultPort={defaultPort}
                canEdit={canEdit}
                onChange={(health) => setRuntime((r) => ({ ...r, health }))}
              />
            </div>

            <FormField label={t("apps.config.command")} htmlFor="cfg-cmd">
              <Input
                id="cfg-cmd"
                disabled={!canEdit}
                spellCheck={false}
                className="font-mono text-mini"
                value={runtime.command}
                onChange={(e) => setRuntime((r) => ({ ...r, command: e.target.value }))}
              />
            </FormField>

            <FormField label={t("apps.config.args")} htmlFor="cfg-args">
              <Input
                id="cfg-args"
                disabled={!canEdit}
                spellCheck={false}
                className="font-mono text-mini"
                value={runtime.args}
                onChange={(e) => setRuntime((r) => ({ ...r, args: e.target.value }))}
              />
            </FormField>

            <FormField
              label={t("apps.config.preDeployCommand")}
              hint={t("apps.config.preDeployHint")}
              htmlFor="cfg-pre-deploy"
            >
              <Input
                id="cfg-pre-deploy"
                disabled={!canEdit}
                placeholder="/app/server migrate up"
                spellCheck={false}
                className="font-mono text-mini"
                value={runtime.preDeployCommand}
                onChange={(e) => setRuntime((r) => ({ ...r, preDeployCommand: e.target.value }))}
              />
            </FormField>

            {clusterList.length > 0 ? (
              <div className="flex flex-col gap-1.5 sm:col-span-2 lg:col-span-3">
                <span className="text-mini font-medium text-ink-2">{t("apps.config.scope")}</span>
                <div className="flex flex-wrap gap-2">
                  {clusterList.map((cluster) => {
                    const checked = runtime.clusterIds.includes(cluster.cluster_id);
                    return (
                      <label
                        key={cluster.cluster_id}
                        className="inline-flex cursor-pointer items-center gap-1.5 rounded-sm border border-line bg-surface px-2.5 py-1 text-mini text-ink-2"
                      >
                        <Checkbox
                          checked={checked}
                          disabled={!canEdit}
                          onCheckedChange={() =>
                            setRuntime((r) => ({
                              ...r,
                              clusterIds: checked
                                ? r.clusterIds.filter((id) => id !== cluster.cluster_id)
                                : [...r.clusterIds, cluster.cluster_id],
                            }))
                          }
                        />
                        <span>{cluster.cluster_name || cluster.namespace}</span>
                      </label>
                    );
                  })}
                </div>
                {scopeEmpty ? (
                  <p className="m-0 text-micro text-err">{t("apps.config.scopeRequired")}</p>
                ) : null}
              </div>
            ) : null}
          </CardContent>
        </CollapsibleContent>
      </Card>
    </Collapsible>
  );
});
