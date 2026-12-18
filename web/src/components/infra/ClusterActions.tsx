import { useEffect, useMemo, useRef, useState } from "react";
import { AlertTriangle, KeyRound, Plus, ShieldOff, Trash2 } from "lucide-react";

import { Checkbox } from "@/components/ui/checkbox";
import { Pill, Tag } from "@/components/ui/pill";
import { useToast } from "@/components/ui/toast";
import { useI18n } from "@/lib/i18n";
import {
  destroyCluster, detachCluster, isOperationTerminal, joinNode, rotateClusterCredential,
  type Cluster, type ClusterNode, type ClusterOperation,
} from "@/lib/infra";
import type { Machine } from "@/lib/catalog";
import { useSession } from "@/lib/session";
import { ChecklistBox, ConfirmActionModal, FieldFormModal, FieldGrid, ModalLead, RenderField, useAsyncAction, useOperationRunner } from "./primitives";
import { OperationProgress } from "./shared";

/** Detaches a cluster from the platform without destroying workloads. */
export function DetachClusterDialog({ cluster, open, onClose, onDone }: { cluster: Cluster; open: boolean; onClose: () => void; onDone: () => void }) {
  const { t } = useI18n(), session = useSession(), { toast } = useToast(), action = useAsyncAction();
  useEffect(() => { if (open) action.setFailure(null); }, [open]);
  return (
    <ConfirmActionModal
      open={open} onClose={onClose} title={t("infra.cluster.detachTitle")} description={cluster.name}
      lead={<ModalLead icon={<ShieldOff className="ic" />} tone="neutral" />}
      body={t("infra.cluster.detachBody")} confirmLabel={t("infra.cluster.detach")} busy={action.busy} failure={action.failure}
      onConfirm={() => !action.busy && void action.run(async () => {
        await detachCluster(session.config, session.config.workspaceId ?? "", cluster.id);
        toast({ message: t("infra.cluster.detachDone") }); onDone(); onClose();
      })}
    />
  );
}

/** Destroys a self-hosted cluster after confirming name, downtime acknowledgement, and active nodes. */
export function DestroyClusterDialog({ cluster, nodes, open, onClose, onDone }: { cluster: Cluster; nodes: ClusterNode[]; open: boolean; onClose: () => void; onDone: () => void }) {
  const { t } = useI18n(), session = useSession(), { toast } = useToast(), action = useAsyncAction();
  const [confirmName, setConfirmName] = useState(""), [ack, setAck] = useState(false), [selected, setSelected] = useState<string[]>([]);
  const activeNodes = useMemo(() => nodes.filter((n) => n.state !== "removed"), [nodes]);
  const wasOpenRef = useRef(false), prevIdsRef = useRef<Set<string>>(new Set());

  // Reset confirmation fields only on open transition so node polling preserves typed input.
  useEffect(() => {
    if (!open) { wasOpenRef.current = false; return; }
    const ids = activeNodes.map((n) => n.id);
    if (!wasOpenRef.current) {
      wasOpenRef.current = true; prevIdsRef.current = new Set(ids);
      setConfirmName(""); setAck(false); setSelected(ids); action.setFailure(null);
      return;
    }
    const activeSet = new Set(ids), prevSet = prevIdsRef.current;
    prevIdsRef.current = activeSet;
    setSelected((cur) => [...cur.filter((id) => activeSet.has(id)), ...ids.filter((id) => !prevSet.has(id) && !cur.includes(id))]);
  }, [open, activeNodes]);

  const allSelected = selected.length === activeNodes.length;
  return (
    <ConfirmActionModal
      open={open} onClose={onClose} title={t("infra.cluster.destroyTitle")} description={cluster.name} size="wide"
      lead={<ModalLead icon={<Trash2 className="ic" />} tone="err" />}
      body={t("infra.cluster.destroyBody")} bodyTone="err" confirmLabel={t("infra.cluster.destroy")}
      busy={action.busy} disabled={!ack || !allSelected || confirmName.trim() !== cluster.name} failure={action.failure}
      onConfirm={() => !action.busy && allSelected && void action.run(async () => {
        await destroyCluster(session.config, session.config.workspaceId ?? "", cluster.id, { confirm_name: confirmName.trim(), acknowledge_downtime: true, target_node_ids: selected });
        toast({ message: t("infra.cluster.destroyDone") }); onDone(); onClose();
      })}
    >
      <RenderField field={{ kind: "input", id: "destroy-name", label: t("infra.cluster.destroyConfirm", { name: cluster.name }), value: confirmName, onChange: setConfirmName, spellCheck: false }} />
      <div className="flex flex-col gap-1.5">
        <div className="flex items-center gap-2">
          <span className="text-mini font-medium text-ink-2">{t("infra.cluster.destroyNodes", { count: activeNodes.length })}</span>
          <button type="button" className="ml-auto text-tiny text-brand-500" onClick={() => setSelected(activeNodes.map((n) => n.id))}>{t("infra.cluster.destroySelectAll")}</button>
        </div>
        <ChecklistBox items={activeNodes} selected={selected} onChange={setSelected} renderRow={(node) => (
          <>
            <span className="min-w-0 flex-1 truncate font-medium text-ink">{node.name}</span>
            <Tag>{t(node.role === "control_plane" ? "infra.node.controlPlane" : "infra.node.worker")}</Tag>
            {!node.machine_id ? <Pill tone="err" size="sm">{t("infra.reason.node_without_machine")}</Pill> : null}
          </>
        )} />
      </div>
      <label htmlFor="destroy-ack" className="flex cursor-pointer items-center gap-2 text-mini text-ink-2">
        <Checkbox id="destroy-ack" checked={ack} onCheckedChange={(v) => setAck(v === true)} /><span>{t("infra.cluster.destroyAck")}</span>
      </label>
    </ConfirmActionModal>
  );
}

/** Rotates the stored cluster access credential and optional CA certificate. */
export function RotateCredentialDialog({ cluster, open, onClose, onDone }: { cluster: Cluster; open: boolean; onClose: () => void; onDone: () => void }) {
  const { t } = useI18n(), session = useSession(), { toast } = useToast(), action = useAsyncAction();
  const [credential, setCredential] = useState(""), [caCertPem, setCaCertPem] = useState("");
  useEffect(() => { if (open) { setCredential(""); setCaCertPem(""); action.setFailure(null); } }, [open]);

  return (
    <FieldFormModal
      open={open} onClose={onClose} title={t("infra.cluster.rotateTitle")} description={cluster.name}
      lead={<ModalLead icon={<KeyRound className="ic" />} />} submitLabel={t("infra.cluster.rotate")}
      submitDisabled={!credential.trim()} busy={action.busy} failure={action.failure}
      onSubmit={() => !action.busy && credential.trim() && void action.run(async () => {
        await rotateClusterCredential(session.config, session.config.workspaceId ?? "", cluster.id, credential.trim(), caCertPem.trim() || undefined);
        toast({ message: t("infra.cluster.rotateDone") }); onDone(); onClose();
      })}
    >
      <div className="rounded-xl border border-line bg-surface-2 px-3.5 py-3 text-mini text-ink-2">{t("infra.cluster.rotateBody")}</div>
      <FieldGrid cols={1} fields={[
        { kind: "input", id: "rotate-credential", type: "password", label: t("infra.cluster.credential"), value: credential, onChange: setCredential },
        { kind: "textarea", id: "rotate-ca", label: t("infra.cluster.ca"), plain: true, spellCheck: false, value: caCertPem, onChange: setCaCertPem, placeholder: "-----BEGIN CERTIFICATE-----" },
      ]} />
    </FieldFormModal>
  );
}

/** Joins a connected Linux machine into the cluster and tracks the join operation. */
export function JoinNodeDialog({ cluster, machines, existingNodeMachineIds, open, onClose, onDone }: {
  cluster: Cluster; machines: Machine[]; existingNodeMachineIds: string[]; open: boolean; onClose: () => void; onDone: () => void;
}) {
  const { t } = useI18n(), session = useSession(), { toast } = useToast(), action = useAsyncAction();
  const [machineId, setMachineId] = useState(""), [role, setRole] = useState<"worker" | "control_plane">("worker"), [joinToken, setJoinToken] = useState("");
  const [operation, setOperation] = useState<ClusterOperation | null>(null);
  const runner = useOperationRunner(operation, (s) => { if (s.state === "succeeded") { onDone(); toast({ message: t("infra.node.joinStarted") }); onClose(); } });
  const opRunning = Boolean(runner.current && !isOperationTerminal(runner.current.state));
  const available = useMemo(() => machines.filter((m) => m.os.toLowerCase() === "linux" && !existingNodeMachineIds.includes(m.id) && !m.registrations?.some((r) => r.state === "revoked")), [machines, existingNodeMachineIds]);

  useEffect(() => { if (open) { setMachineId(""); setRole("worker"); setJoinToken(""); action.setFailure(null); setOperation(null); } }, [open]);

  const submit = () => !action.busy && !opRunning && machineId && void action.run(async () => {
    const res = await joinNode(session.config, session.config.workspaceId ?? "", cluster.id, { machine_id: machineId, role, join_token: joinToken.trim() || undefined });
    setOperation(res.operation); runner.replace(res.operation);
  });

  return (
    <FieldFormModal
      open={open} onClose={onClose} title={t("infra.node.joinTitle")} description={t("infra.node.joinBody", { cluster: cluster.name })}
      lead={<ModalLead icon={<Plus className="ic" />} />} submitLabel={t("infra.node.joinSubmit")}
      submitDisabled={opRunning || !machineId} busy={action.busy} onSubmit={submit} failure={action.failure} onRetry={submit}
    >
      <FieldGrid fields={[
        { kind: "select", id: "join-machine", label: t("infra.node.joinMachine"), value: machineId, onChange: setMachineId, placeholder: t(available.length === 0 ? "infra.node.noMachines" : "infra.precheck.selectMachine"), options: available.map((m) => ({ value: m.id, label: `${m.name} · ${m.arch}` })) },
        { kind: "select", id: "join-role", label: t("infra.node.joinRole"), value: role, onChange: (v) => setRole(v as typeof role), options: [{ value: "worker", label: t("infra.node.worker") }, { value: "control_plane", label: t("infra.node.controlPlane") }] },
      ]} />
      <RenderField field={{ kind: "input", id: "join-token", type: "password", label: t("infra.node.joinToken"), hint: t("infra.node.joinTokenHint"), value: joinToken, onChange: setJoinToken }} />
      {runner.current ? <OperationProgress operation={runner.current} onRetry={() => void runner.exec("retry", setOperation, action.setFailure)} onCancel={() => void runner.exec("cancel", (n) => { setOperation(n); toast({ message: t("infra.op.cancelled") }); onDone(); }, action.setFailure)} cancelDisabled={runner.cancelling} /> : null}
      {available.length === 0 ? <div className="flex items-center gap-2 text-tiny text-ink-3"><AlertTriangle className="ic h-3.5 w-3.5" aria-hidden="true" />{t("infra.node.noMachines")}</div> : null}
    </FieldFormModal>
  );
}
