import { useCallback, useMemo, useState } from "react";

import { ComponentEditorDialog } from "@/components/apps/ComponentEditorDialog";
import {
  AddServiceLinkDialog,
  ComponentsTableCard,
  ServiceLinksCard,
} from "@/components/apps/ServiceLinksAndComponentsCards";
import {
  ClusterTopologyFields,
  ExtraPortsEditor,
  VolumesEditor,
} from "@/components/apps/TopologyFieldEditors";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { FormField } from "@/components/ui/form-field";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { useDeliveryConnections, useEnvironmentServices } from "@/hooks/useDelivery";
import type {
  ClusterTopology,
  ComponentConfig,
  ServiceLink,
  ServicePort,
  VolumeClaim,
  WorkloadKind,
} from "@/lib/delivery";
import { useI18n } from "@/lib/i18n";
import { useSession } from "@/lib/session";

export interface TopologyDraft {
  workloadKind: WorkloadKind;
  ports: ServicePort[];
  cluster: ClusterTopology;
  volumes: VolumeClaim[];
  components: ComponentConfig[];
  serviceLinks: ServiceLink[];
}

/** Cluster, StatefulSet PVC storage, service links, and multi-component topology controls. */
export function TopologyConfigSection({
  appId,
  environmentId,
  canEdit,
  draft,
  onChange,
}: {
  appId: string;
  environmentId: string | null;
  canEdit: boolean;
  draft: TopologyDraft;
  onChange: (next: TopologyDraft) => void;
}) {
  const { t } = useI18n();
  const session = useSession();
  const registryState = useEnvironmentServices(session.config, environmentId, Boolean(environmentId));
  const connectionsState = useDeliveryConnections(session.config);
  const registryConnections = useMemo(
    () => (connectionsState.data ?? []).filter((c) => c.kind === "registry"),
    [connectionsState.data],
  );
  const envServices = useMemo(
    () => (registryState.data?.services ?? []).filter((svc) => svc.app_id !== appId),
    [registryState.data?.services, appId],
  );

  const [linkDialogOpen, setLinkDialogOpen] = useState(false);
  const [selectedServiceKey, setSelectedServiceKey] = useState("");
  const [linkAlias, setLinkAlias] = useState("");
  const [componentEditor, setComponentEditor] = useState<{ index: number | null; value: ComponentConfig } | null>(null);

  const isStateful = draft.workloadKind === "statefulset";
  const cluster = draft.cluster ?? {};

  const patchCluster = useCallback(
    (patch: Partial<ClusterTopology>) => {
      onChange({
        ...draft,
        cluster: { ...cluster, ...patch },
      });
    },
    [cluster, draft, onChange],
  );

  const switchWorkloadKind = (nextKind: WorkloadKind) => {
    const nextCluster: ClusterTopology = {
      ...cluster,
      headless_service: nextKind === "statefulset" ? true : Boolean(cluster.headless_service),
      autoscaling: nextKind === "statefulset" ? undefined : cluster.autoscaling,
    };
    onChange({
      ...draft,
      workloadKind: nextKind,
      cluster: nextCluster,
      volumes: nextKind === "statefulset" ? draft.volumes : [],
    });
  };

  const openLinkDialog = useCallback(() => {
    const first = envServices[0];
    setSelectedServiceKey(first ? `${first.app_id}:${first.component_name ?? ""}` : "");
    setLinkAlias("");
    setLinkDialogOpen(true);
  }, [envServices]);

  const confirmLink = useCallback(() => {
    if (!selectedServiceKey) return;
    const [targetAppId, componentName] = selectedServiceKey.split(":");
    if (!targetAppId) return;
    const duplicate = draft.serviceLinks.some(
      (item) => item.app_id === targetAppId && (item.component_name ?? "") === (componentName ?? ""),
    );
    if (!duplicate) {
      onChange({
        ...draft,
        serviceLinks: [
          ...draft.serviceLinks,
          {
            app_id: targetAppId,
            component_name: componentName || undefined,
            alias: linkAlias.trim() || undefined,
          },
        ],
      });
    }
    setLinkDialogOpen(false);
  }, [draft, linkAlias, onChange, selectedServiceKey]);

  const handleRemoveServiceLink = useCallback(
    (idx: number) => onChange({ ...draft, serviceLinks: draft.serviceLinks.filter((_, i) => i !== idx) }),
    [draft, onChange],
  );

  const handleAddComponent = useCallback(() => {
    setComponentEditor({
      index: null,
      value: {
        name: "",
        workload_kind: "deployment",
        service_port: 8080,
        replicas: 1,
        cluster: { pod_anti_affinity: "none" },
        volumes: [],
      },
    });
  }, []);

  const handleEditComponent = useCallback((idx: number, comp: ComponentConfig) => {
    setComponentEditor({ index: idx, value: { ...comp } });
  }, []);

  const handleRemoveComponent = useCallback(
    (idx: number) => onChange({ ...draft, components: draft.components.filter((_, i) => i !== idx) }),
    [draft, onChange],
  );

  const handleVolumesChange = useCallback(
    (volumes: VolumeClaim[]) => onChange({ ...draft, volumes }),
    [draft, onChange],
  );

  const handlePortsChange = useCallback(
    (ports: ServicePort[]) => onChange({ ...draft, ports }),
    [draft, onChange],
  );

  return (
    <>
      <Card>
        <CardHeader>
          <CardTitle>{t("apps.config.clusterTopology")}</CardTitle>
        </CardHeader>
        <CardContent className="flex flex-col gap-5">
          <ClusterTopologyFields
            idPrefix="cfg"
            isStateful={isStateful}
            canEdit={canEdit}
            cluster={cluster}
            onPatch={patchCluster}
            gridClassName="grid gap-4 sm:grid-cols-2 lg:grid-cols-3"
            hpaClassName="grid gap-4 rounded-lg border border-line bg-surface-2/30 p-3.5 sm:grid-cols-3"
            leading={
              <FormField label={t("apps.form.workloadKind")} htmlFor="cfg-workload-kind">
                <Select
                  value={draft.workloadKind}
                  disabled={!canEdit}
                  onValueChange={(v) => switchWorkloadKind(v as WorkloadKind)}
                >
                  <SelectTrigger id="cfg-workload-kind">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectGroup>
                      <SelectItem value="deployment">{t("apps.workload.deployment")}</SelectItem>
                      <SelectItem value="statefulset">{t("apps.workload.statefulset")}</SelectItem>
                    </SelectGroup>
                  </SelectContent>
                </Select>
              </FormField>
            }
          />

          {isStateful ? (
            <VolumesEditor
              volumes={draft.volumes}
              canEdit={canEdit}
              onChange={handleVolumesChange}
              showIcon={true}
              showColumnHeader={true}
              namePlaceholder={t("apps.config.volumeName")}
              rowGridClassName="sm:grid-cols-[1fr_1.3fr_84px_1fr_152px_auto]"
              containerClassName="gap-2.5 pt-4"
            />
          ) : null}

          <ExtraPortsEditor
            ports={draft.ports}
            canEdit={canEdit}
            onChange={handlePortsChange}
            rowGridClassName="sm:grid-cols-[1fr_110px_100px_auto]"
            containerClassName="gap-2.5 pt-4"
          />
        </CardContent>
      </Card>

      <div className="grid gap-4 lg:grid-cols-2">
        <ServiceLinksCard
          serviceLinks={draft.serviceLinks}
          envServices={envServices}
          canEdit={canEdit}
          onOpenAdd={openLinkDialog}
          onRemove={handleRemoveServiceLink}
        />

        <ComponentsTableCard
          components={draft.components}
          canEdit={canEdit}
          onAdd={handleAddComponent}
          onEdit={handleEditComponent}
          onRemove={handleRemoveComponent}
        />
      </div>

      <AddServiceLinkDialog
        open={linkDialogOpen}
        onOpenChange={setLinkDialogOpen}
        envServices={envServices}
        selectedServiceKey={selectedServiceKey}
        onSelectedServiceKeyChange={setSelectedServiceKey}
        linkAlias={linkAlias}
        onLinkAliasChange={setLinkAlias}
        onConfirm={confirmLink}
      />

      <ComponentEditorDialog
        editor={componentEditor}
        registryConnections={registryConnections}
        onClose={() => setComponentEditor(null)}
        onSave={(saved) => {
          if (!componentEditor) return;
          const next = [...draft.components];
          if (componentEditor.index === null) {
            next.push(saved);
          } else {
            next[componentEditor.index] = saved;
          }
          onChange({ ...draft, components: next });
          setComponentEditor(null);
        }}
      />
    </>
  );
}
