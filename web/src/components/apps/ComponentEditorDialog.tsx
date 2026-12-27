import { useEffect, useMemo, useState } from "react";
import { Plus } from "lucide-react";

import {
  buildVarRows,
  findDuplicateVarKeys,
  healthDraftFromConfig,
  healthDraftToConfig,
  HealthCheckFields,
  joinWords,
  splitWords,
  VarRowsTable,
  type HealthDraft,
  type VarRow,
} from "@/components/apps/configHelpers";
import { ClusterTopologyFields, ExtraPortsEditor, VolumesEditor } from "@/components/apps/TopologyFieldEditors";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { FormField } from "@/components/ui/form-field";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import type { ClusterTopology, ComponentConfig, SecretWrite, WorkloadKind } from "@/lib/delivery";
import { useI18n } from "@/lib/i18n";
import type { Connection } from "@/lib/identity";

const REGISTRY_NONE = "__none__";

/** Modal editor for adding or updating a sidecar/companion component within an app topology. */
export function ComponentEditorDialog({
  editor,
  registryConnections,
  onClose,
  onSave,
}: {
  editor: { index: number | null; value: ComponentConfig } | null;
  registryConnections: Connection[];
  onClose: () => void;
  onSave: (value: ComponentConfig) => void;
}) {
  const { t } = useI18n();
  const [draft, setDraft] = useState<ComponentConfig | null>(editor?.value ?? null);
  const [varRows, setVarRows] = useState<VarRow[]>([]);
  const [health, setHealth] = useState<HealthDraft>(() => healthDraftFromConfig(editor?.value.health_check));
  const [commandText, setCommandText] = useState("");
  const [argsText, setArgsText] = useState("");
  const [cpuRequest, setCpuRequest] = useState("");
  const [cpuLimit, setCpuLimit] = useState("");
  const [memRequestMb, setMemRequestMb] = useState("");
  const [memLimitMb, setMemLimitMb] = useState("");

  useEffect(() => {
    if (!editor) {
      setDraft(null);
      setVarRows([]);
      setHealth({ type: "", path: "", port: "", command: "" });
      setCommandText("");
      setArgsText("");
      setCpuRequest("");
      setCpuLimit("");
      setMemRequestMb("");
      setMemLimitMb("");
      return;
    }
    const bytesToMb = (bytes?: number) => (bytes ? String(Math.round(bytes / (1024 * 1024))) : "");
    setDraft({
      ...editor.value,
      ports: [...(editor.value.ports ?? [])],
      volumes: [...(editor.value.volumes ?? [])],
      cluster: {
        pod_anti_affinity: editor.value.cluster?.pod_anti_affinity ?? "none",
        headless_service: Boolean(editor.value.cluster?.headless_service),
        pod_management_policy: editor.value.cluster?.pod_management_policy ?? "OrderedReady",
        min_available: editor.value.cluster?.min_available ?? "",
        autoscaling: editor.value.cluster?.autoscaling,
      },
    });
    setVarRows(buildVarRows(editor.value.env, editor.value.secrets, editor.value.secret_ops));
    setHealth(healthDraftFromConfig(editor.value.health_check));
    setCommandText(joinWords(editor.value.command));
    setArgsText(joinWords(editor.value.args));
    setCpuRequest(editor.value.resources?.cpu_request_millicores ? String(editor.value.resources.cpu_request_millicores) : "");
    setCpuLimit(editor.value.resources?.cpu_limit_millicores ? String(editor.value.resources.cpu_limit_millicores) : "");
    setMemRequestMb(bytesToMb(editor.value.resources?.memory_request_bytes));
    setMemLimitMb(bytesToMb(editor.value.resources?.memory_limit_bytes));
  }, [editor]);

  const current = editor ? (draft ?? editor.value) : null;
  const duplicateKeys = useMemo(() => findDuplicateVarKeys(varRows), [varRows]);
  if (!editor || !current) return null;

  const isSts = current.workload_kind === "statefulset";
  const vols = current.volumes ?? [];
  const ports = current.ports ?? [];
  const compCluster = current.cluster ?? {};
  const valid =
    Boolean(current.name.trim()) &&
    current.service_port >= 1 &&
    current.service_port <= 65535 &&
    duplicateKeys.length === 0;

  const setComp = (patch: Partial<ComponentConfig>) => setDraft({ ...current, ...patch });
  const patchCompCluster = (patch: Partial<ClusterTopology>) =>
    setComp({ cluster: { ...compCluster, ...patch } });

  const addVarRow = () => {
    setVarRows((cur) => [
      ...cur,
      {
        id: `comp-var:${Date.now()}:${Math.random()}`,
        key: "",
        value: "",
        sensitive: false,
        existingSecret: false,
        rotating: false,
      },
    ]);
  };

  const handleConfirm = () => {
    if (!valid) return;
    const prevSecrets = current.secrets ?? [];
    const envOut: Record<string, string> = {};
    const secretOps: SecretWrite[] = [];
    const seenSecrets = new Set<string>();

    for (const row of varRows) {
      const key = row.key.trim();
      if (!key) continue;
      if (!row.sensitive) {
        envOut[key] = row.value;
        continue;
      }
      seenSecrets.add(key);
      if (!row.existingSecret || row.rotating) {
        secretOps.push({ key, operation: "set", value: row.value });
      }
    }
    for (const prev of prevSecrets) {
      if (!seenSecrets.has(prev.key)) {
        secretOps.push({ key: prev.key, operation: "clear" });
      }
    }

    const toOptionalInt = (raw: string) => {
      const n = Number(raw.trim());
      return raw.trim() !== "" && Number.isFinite(n) && n >= 0 ? Math.round(n) : undefined;
    };
    const mbToBytes = (raw: string) => {
      const n = toOptionalInt(raw);
      return n !== undefined ? n * 1024 * 1024 : undefined;
    };

    onSave({
      ...current,
      name: current.name.trim().toLowerCase(),
      image_ref: current.image_ref?.trim() || undefined,
      registry_connection_id: current.registry_connection_id?.trim() || undefined,
      command: splitWords(commandText),
      args: splitWords(argsText),
      resources: {
        cpu_request_millicores: toOptionalInt(cpuRequest),
        cpu_limit_millicores: toOptionalInt(cpuLimit),
        memory_request_bytes: mbToBytes(memRequestMb),
        memory_limit_bytes: mbToBytes(memLimitMb),
      },
      health_check: healthDraftToConfig(health, current.health_check),
      ports,
      cluster: compCluster,
      env: envOut,
      // Keep persisted secret refs intact so backend rotation increments versions and clear revokes DB rows.
      secrets: prevSecrets,
      secret_ops: secretOps.length > 0 ? secretOps : undefined,
    });
    setDraft(null);
  };

  return (
    <Dialog
      open={Boolean(editor)}
      onOpenChange={(next) => {
        if (!next) {
          setDraft(null);
          onClose();
        }
      }}
    >
      <DialogContent className="flex max-h-[88dvh] max-w-[680px] flex-col overflow-hidden">
        <DialogHeader>
          <DialogTitle>
            {editor.index === null ? t("apps.config.addComponent") : t("apps.config.editComponent")}
          </DialogTitle>
        </DialogHeader>
        <div className="-mx-1 grid flex-1 gap-3 overflow-y-auto px-1 py-1 pb-3 sm:grid-cols-2">
          <FormField label={t("apps.config.componentName")} htmlFor="comp-name">
            <Input
              id="comp-name"
              value={current.name}
              placeholder="postgres"
              spellCheck={false}
              className="font-mono text-mini"
              onChange={(e) => setComp({ name: e.target.value })}
            />
          </FormField>

          <FormField label={t("apps.form.workloadKind")} htmlFor="comp-kind">
            <Select
              value={current.workload_kind}
              onValueChange={(v) => {
                const nextKind = v as WorkloadKind;
                setComp({
                  workload_kind: nextKind,
                  volumes: nextKind === "statefulset" ? vols : [],
                  cluster: {
                    ...compCluster,
                    headless_service: nextKind === "statefulset" ? true : Boolean(compCluster.headless_service),
                    autoscaling: nextKind === "statefulset" ? undefined : compCluster.autoscaling,
                  },
                });
              }}
            >
              <SelectTrigger id="comp-kind">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  <SelectItem value="deployment">Deployment</SelectItem>
                  <SelectItem value="statefulset">StatefulSet</SelectItem>
                </SelectGroup>
              </SelectContent>
            </Select>
          </FormField>

          <FormField label={t("apps.config.componentImage")} htmlFor="comp-img">
            <Input
              id="comp-img"
              value={current.image_ref ?? ""}
              placeholder="postgres:16-alpine"
              spellCheck={false}
              className="font-mono text-mini"
              onChange={(e) => setComp({ image_ref: e.target.value })}
            />
          </FormField>

          <FormField label={t("apps.config.componentRegistry")} htmlFor="comp-registry">
            <Select
              value={current.registry_connection_id || REGISTRY_NONE}
              onValueChange={(v) => setComp({ registry_connection_id: v === REGISTRY_NONE ? undefined : v })}
            >
              <SelectTrigger id="comp-registry">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  <SelectItem value={REGISTRY_NONE}>{t("apps.form.connectionNone")}</SelectItem>
                  {registryConnections.map((conn) => (
                    <SelectItem key={conn.id} value={conn.id}>
                      {conn.name}
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>
          </FormField>

          <FormField label={t("apps.form.port")} htmlFor="comp-port">
            <Input
              id="comp-port"
              type="number"
              min={1}
              max={65535}
              value={String(current.service_port)}
              onChange={(e) => setComp({ service_port: Number(e.target.value) || 8080 })}
            />
          </FormField>

          <FormField label={t("apps.config.componentReplicas")} htmlFor="comp-replicas">
            <Input
              id="comp-replicas"
              type="number"
              min={0}
              value={String(current.replicas)}
              onChange={(e) => setComp({ replicas: Math.max(0, Number(e.target.value) || 0) })}
            />
          </FormField>

          <FormField label="CPU Request (m)" htmlFor="comp-cpu-req">
            <Input id="comp-cpu-req" type="number" min={0} placeholder="100" value={cpuRequest} onChange={(e) => setCpuRequest(e.target.value)} />
          </FormField>

          <FormField label="CPU Limit (m)" htmlFor="comp-cpu-lim">
            <Input id="comp-cpu-lim" type="number" min={0} placeholder="500" value={cpuLimit} onChange={(e) => setCpuLimit(e.target.value)} />
          </FormField>

          <FormField label="Memory Request (MiB)" htmlFor="comp-mem-req">
            <Input id="comp-mem-req" type="number" min={0} placeholder="128" value={memRequestMb} onChange={(e) => setMemRequestMb(e.target.value)} />
          </FormField>

          <FormField label="Memory Limit (MiB)" htmlFor="comp-mem-lim">
            <Input id="comp-mem-lim" type="number" min={0} placeholder="512" value={memLimitMb} onChange={(e) => setMemLimitMb(e.target.value)} />
          </FormField>

          <FormField label={t("apps.config.command")} htmlFor="comp-cmd">
            <Input id="comp-cmd" value={commandText} spellCheck={false} className="font-mono text-mini" onChange={(e) => setCommandText(e.target.value)} />
          </FormField>

          <FormField label={t("apps.config.args")} htmlFor="comp-args">
            <Input id="comp-args" value={argsText} spellCheck={false} className="font-mono text-mini" onChange={(e) => setArgsText(e.target.value)} />
          </FormField>

          <div className="border-t border-line pt-3 sm:col-span-2">
            <HealthCheckFields
              idPrefix="comp-health"
              value={health}
              defaultPort={current.service_port}
              canEdit={true}
              onChange={setHealth}
            />
          </div>

          <div className="flex flex-col gap-3 border-t border-line pt-3 sm:col-span-2">
            <span className="text-mini font-medium text-ink">{t("apps.config.clusterTopology")}</span>
            <ClusterTopologyFields
              idPrefix="comp"
              isStateful={isSts}
              canEdit={true}
              cluster={compCluster}
              onPatch={patchCompCluster}
              gridClassName="grid gap-3 sm:grid-cols-2"
              hpaClassName="grid gap-3 rounded-lg border border-line bg-surface-2/30 p-3 sm:grid-cols-3"
            />
          </div>

          <ExtraPortsEditor
            ports={ports}
            canEdit={true}
            onChange={(next) => setComp({ ports: next })}
            rowGridClassName="sm:grid-cols-[1fr_100px_96px_auto]"
            containerClassName="gap-2 pt-3 sm:col-span-2"
          />

          <div className="flex flex-col gap-2 border-t border-line pt-3 sm:col-span-2">
            <div className="flex items-center justify-between">
              <span className="text-mini font-medium text-ink">{t("apps.config.componentVars")}</span>
              <Button size="sm" variant="outline" onClick={addVarRow}>
                <Plus className="ic h-3.5 w-3.5" aria-hidden="true" />
                {t("apps.config.addVar")}
              </Button>
            </div>
            {varRows.length > 0 ? (
              <VarRowsTable rows={varRows} canEdit={true} compact={true} onChange={setVarRows} />
            ) : null}
            {duplicateKeys.length > 0 ? (
              <p className="m-0 text-micro text-err">
                {t("apps.config.duplicateKeys", { keys: duplicateKeys.join(", ") })}
              </p>
            ) : null}
          </div>

          {isSts ? (
            <VolumesEditor
              volumes={vols}
              canEdit={true}
              onChange={(next) => setComp({ volumes: next })}
              namePlaceholder="data"
              rowGridClassName="sm:grid-cols-[1fr_1.1fr_72px_0.9fr_148px_auto]"
              containerClassName="gap-2 pt-3 sm:col-span-2"
            />
          ) : null}
        </div>
        <DialogFooter className="border-t border-line-soft pt-3">
          <Button
            variant="ghost"
            onClick={() => {
              setDraft(null);
              onClose();
            }}
          >
            {t("common.cancel")}
          </Button>
          <Button variant="primary" disabled={!valid} onClick={handleConfirm}>
            {t("common.confirm")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
