import { useEffect, useMemo, useRef, useState } from "react";
import { AlertTriangle, KeyRound, Plus, ShieldOff, Trash2 } from "lucide-react";

import { Button } from "@/components/ui/button";
import { Modal } from "@/components/ui/modal";
import { FormField } from "@/components/ui/form-field";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { RichTextInput } from "@/components/ui/rich-text-input";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Pill, Tag } from "@/components/ui/pill";
import { useToast } from "@/components/ui/toast";
import { useOperationTracker } from "@/hooks/useInfra";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import {
  cancelOperation,
  destroyCluster,
  detachCluster,
  isOperationTerminal,
  joinNode,
  retryOperation,
  rotateClusterCredential,
  type Cluster,
  type ClusterNode,
  type ClusterOperation,
  type DependencyCheck,
} from "@/lib/infra";
import type { Machine } from "@/lib/catalog";
import { useSession } from "@/lib/session";
import { InfraError, OperationProgress } from "./shared";

function checksFrom(failure: ApiFailure): DependencyCheck[] | undefined {
  const checks = failure.details.checks;
  return Array.isArray(checks) ? (checks as DependencyCheck[]) : undefined;
}

/** Detach: unbinds the platform only; on dependency conflicts, show the server's checks verbatim. */
export function DetachClusterDialog({
  cluster,
  open,
  onClose,
  onDone,
}: {
  cluster: Cluster;
  open: boolean;
  onClose: () => void;
  onDone: () => void;
}) {
  const { t } = useI18n();
  const session = useSession();
  const { toast } = useToast();
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);

  useEffect(() => {
    if (open) setFailure(null);
  }, [open]);

  const submit = async () => {
    if (busy) return;
    setBusy(true);
    setFailure(null);
    try {
      await detachCluster(session.config, session.config.workspaceId ?? "", cluster.id);
      toast({ message: t("infra.cluster.detachDone") });
      onDone();
      onClose();
    } catch (error) {
      setFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setBusy(false);
    }
  };

  return (
    <Modal
      open={open}
      onClose={onClose}
      parent={t("infra.title")}
      title={t("infra.cluster.detachTitle")}
      description={cluster.name}
      lead={<span className="grid h-9 w-9 place-items-center rounded-[10px] bg-surface-3 text-ink-2"><ShieldOff className="ic" /></span>}
      footer={
        <>
          <Button onClick={onClose}>{t("common.cancel")}</Button>
          <Button variant="danger" onClick={() => void submit()} disabled={busy}>{t("infra.cluster.detach")}</Button>
        </>
      }
    >
      <div className="rounded-xl border border-line bg-surface-2 px-3.5 py-3 text-mini text-ink-2">{t("infra.cluster.detachBody")}</div>
      {failure ? <InfraError failure={failure} checks={checksFrom(failure)} /> : null}
    </Modal>
  );
}

/** Destroy self-hosted cluster: confirm name, acknowledge downtime, list existing nodes. */
export function DestroyClusterDialog({
  cluster,
  nodes,
  open,
  onClose,
  onDone,
}: {
  cluster: Cluster;
  nodes: ClusterNode[];
  open: boolean;
  onClose: () => void;
  onDone: () => void;
}) {
  const { t } = useI18n();
  const session = useSession();
  const { toast } = useToast();
  const [confirmName, setConfirmName] = useState("");
  const [ack, setAck] = useState(false);
  const [selected, setSelected] = useState<string[]>([]);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const activeNodes = useMemo(() => nodes.filter((node) => node.state !== "removed"), [nodes]);
  const wasOpenRef = useRef(false);
  const prevActiveIdsRef = useRef<Set<string>>(new Set());

  // Reset confirmation fields only when the dialog transitions from closed to open,
  // so periodic node polling does not wipe user input while the modal is open.
  useEffect(() => {
    if (!open) {
      wasOpenRef.current = false;
      return;
    }
    const currentIds = activeNodes.map((node) => node.id);
    if (!wasOpenRef.current) {
      wasOpenRef.current = true;
      prevActiveIdsRef.current = new Set(currentIds);
      setConfirmName("");
      setAck(false);
      setSelected(currentIds);
      setFailure(null);
      return;
    }
    const activeSet = new Set(currentIds);
    const prevSet = prevActiveIdsRef.current;
    prevActiveIdsRef.current = activeSet;
    setSelected((current) => {
      const kept = current.filter((id) => activeSet.has(id));
      const added = currentIds.filter((id) => !prevSet.has(id) && !kept.includes(id));
      return [...kept, ...added];
    });
  }, [open, activeNodes]);

  const allSelected = selected.length === activeNodes.length;

  const submit = async () => {
    if (busy || !allSelected) return;
    setBusy(true);
    setFailure(null);
    try {
      await destroyCluster(session.config, session.config.workspaceId ?? "", cluster.id, {
        confirm_name: confirmName.trim(),
        acknowledge_downtime: true,
        target_node_ids: selected,
      });
      toast({ message: t("infra.cluster.destroyDone") });
      onDone();
      onClose();
    } catch (error) {
      setFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setBusy(false);
    }
  };

  return (
    <Modal
      open={open}
      onClose={onClose}
      parent={t("infra.title")}
      title={t("infra.cluster.destroyTitle")}
      description={cluster.name}
      size="wide"
      lead={<span className="grid h-9 w-9 place-items-center rounded-[10px] bg-err-bg text-err"><Trash2 className="ic" /></span>}
      footer={
        <>
          <Button onClick={onClose}>{t("common.cancel")}</Button>
          <Button variant="danger" onClick={() => void submit()} disabled={busy || !ack || !allSelected || confirmName.trim() !== cluster.name}>
            {t("infra.cluster.destroy")}
          </Button>
        </>
      }
    >
      <div className="rounded-xl border border-err-line bg-err-bg px-3.5 py-3 text-mini text-ink-2">{t("infra.cluster.destroyBody")}</div>
      <FormField label={t("infra.cluster.destroyConfirm", { name: cluster.name })} htmlFor="destroy-name">
        <Input id="destroy-name" value={confirmName} onChange={(event) => setConfirmName(event.target.value)} autoComplete="off" spellCheck={false} />
      </FormField>
      <div className="flex flex-col gap-1.5">
        <div className="flex items-center gap-2">
          <span className="text-mini font-medium text-ink-2">{t("infra.cluster.destroyNodes", { count: activeNodes.length })}</span>
          <button type="button" className="ml-auto text-tiny text-brand-500" onClick={() => setSelected(activeNodes.map((node) => node.id))}>
            {t("infra.cluster.destroySelectAll")}
          </button>
        </div>
        <div className="max-h-48 overflow-auto rounded-xl border border-line">
          {activeNodes.map((node) => {
            const checked = selected.includes(node.id);
            return (
              <label key={node.id} className="flex items-center gap-2 border-b border-line-soft px-3 py-2 text-mini last:border-b-0">
                <Checkbox
                  checked={checked}
                  onCheckedChange={(next) =>
                    setSelected((current) => (next === true ? [...current, node.id] : current.filter((id) => id !== node.id)))
                  }
                />
                <span className="min-w-0 flex-1 truncate font-medium text-ink">{node.name}</span>
                <Tag>{node.role === "control_plane" ? t("infra.node.controlPlane") : t("infra.node.worker")}</Tag>
                {!node.machine_id ? <Pill tone="err" size="sm">{t("infra.reason.node_without_machine")}</Pill> : null}
              </label>
            );
          })}
        </div>
      </div>
      <label htmlFor="destroy-ack" className="flex cursor-pointer items-center gap-2 text-mini text-ink-2">
        <Checkbox id="destroy-ack" checked={ack} onCheckedChange={(next) => setAck(next === true)} />
        <span>{t("infra.cluster.destroyAck")}</span>
      </label>
      {failure ? <InfraError failure={failure} checks={checksFrom(failure)} /> : null}
    </Modal>
  );
}

/** Rotate managed credential: write-only; re-verify immediately after saving. */
export function RotateCredentialDialog({
  cluster,
  open,
  onClose,
  onDone,
}: {
  cluster: Cluster;
  open: boolean;
  onClose: () => void;
  onDone: () => void;
}) {
  const { t } = useI18n();
  const session = useSession();
  const { toast } = useToast();
  const [credential, setCredential] = useState("");
  const [caCertPem, setCaCertPem] = useState("");
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);

  useEffect(() => {
    if (!open) return;
    setCredential("");
    setCaCertPem("");
    setFailure(null);
  }, [open]);

  const submit = async () => {
    if (busy || !credential.trim()) return;
    setBusy(true);
    setFailure(null);
    try {
      await rotateClusterCredential(
        session.config,
        session.config.workspaceId ?? "",
        cluster.id,
        credential.trim(),
        caCertPem.trim() || undefined,
      );
      toast({ message: t("infra.cluster.rotateDone") });
      onDone();
      onClose();
    } catch (error) {
      setFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setBusy(false);
    }
  };

  return (
    <Modal
      open={open}
      onClose={onClose}
      parent={t("infra.title")}
      title={t("infra.cluster.rotateTitle")}
      description={cluster.name}
      lead={<span className="grid h-9 w-9 place-items-center rounded-[10px] bg-sage-100 text-brand-500"><KeyRound className="ic" /></span>}
      footer={
        <>
          <Button onClick={onClose}>{t("common.cancel")}</Button>
          <Button variant="primary" onClick={() => void submit()} disabled={busy || !credential.trim()}>{t("infra.cluster.rotate")}</Button>
        </>
      }
    >
      <div className="rounded-xl border border-line bg-surface-2 px-3.5 py-3 text-mini text-ink-2">{t("infra.cluster.rotateBody")}</div>
      <FormField label={t("infra.cluster.credential")} htmlFor="rotate-credential">
        <Input id="rotate-credential" type="password" value={credential} onChange={(event) => setCredential(event.target.value)} autoComplete="new-password" spellCheck={false} />
      </FormField>
      <FormField label={t("infra.cluster.ca")} htmlFor="rotate-ca">
        <RichTextInput
          id="rotate-ca"
          rows={3}
          plain
          spellCheck={false}
          value={caCertPem}
          onChange={setCaCertPem}
          placeholder="-----BEGIN CERTIFICATE-----"
        />
      </FormField>
      {failure ? <InfraError failure={failure} /> : null}
    </Modal>
  );
}

/** Join node: select a connected Linux machine; the join token is write-only. */
export function JoinNodeDialog({
  cluster,
  machines,
  existingNodeMachineIds,
  open,
  onClose,
  onDone,
}: {
  cluster: Cluster;
  machines: Machine[];
  existingNodeMachineIds: string[];
  open: boolean;
  onClose: () => void;
  onDone: () => void;
}) {
  const { t } = useI18n();
  const session = useSession();
  const { toast } = useToast();
  const [machineId, setMachineId] = useState("");
  const [role, setRole] = useState<"worker" | "control_plane">("worker");
  const [joinToken, setJoinToken] = useState("");
  const [busy, setBusy] = useState(false);
  const [cancelling, setCancelling] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const [operation, setOperation] = useState<ClusterOperation | null>(null);
  const tracker = useOperationTracker(session.config, operation, (settled) => {
    if (settled.state === "succeeded") {
      onDone();
      toast({ message: t("infra.node.joinStarted") });
      onClose();
    }
  });
  const currentOp = tracker.operation ?? operation;
  const opRunning = Boolean(currentOp && !isOperationTerminal(currentOp.state));

  const available = machines.filter(
    (machine) =>
      machine.os.toLowerCase() === "linux" &&
      !existingNodeMachineIds.includes(machine.id) &&
      !machine.registrations?.some((registration) => registration.state === "revoked"),
  );

  useEffect(() => {
    if (!open) return;
    setMachineId("");
    setRole("worker");
    setJoinToken("");
    setFailure(null);
    setOperation(null);
  }, [open]);

  const submit = async () => {
    if (busy || opRunning || !machineId) return;
    setBusy(true);
    setFailure(null);
    try {
      const result = await joinNode(session.config, session.config.workspaceId ?? "", cluster.id, {
        machine_id: machineId,
        role,
        join_token: joinToken.trim() || undefined,
      });
      setOperation(result.operation);
      tracker.replace(result.operation);
    } catch (error) {
      setFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setBusy(false);
    }
  };

  const retry = async () => {
    if (!currentOp) return;
    try {
      const next = await retryOperation(session.config, session.config.workspaceId ?? "", currentOp.id);
      setOperation(next);
      tracker.replace(next);
    } catch (error) {
      setFailure(error instanceof ApiFailure ? error : null);
    }
  };

  const cancel = async () => {
    if (!currentOp || cancelling) return;
    setCancelling(true);
    try {
      const next = await cancelOperation(session.config, session.config.workspaceId ?? "", currentOp.id);
      setOperation(next);
      tracker.replace(next);
      toast({ message: t("infra.op.cancelled") });
      onDone();
    } catch (error) {
      setFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setCancelling(false);
    }
  };

  return (
    <Modal
      open={open}
      onClose={onClose}
      parent={t("infra.title")}
      title={t("infra.node.joinTitle")}
      description={t("infra.node.joinBody", { cluster: cluster.name })}
      lead={<span className="grid h-9 w-9 place-items-center rounded-[10px] bg-sage-100 text-brand-500"><Plus className="ic" /></span>}
      footer={
        <>
          <Button onClick={onClose}>{t("common.cancel")}</Button>
          <Button variant="primary" onClick={() => void submit()} disabled={busy || opRunning || !machineId}>{t("infra.node.joinSubmit")}</Button>
        </>
      }
    >
      <div className="grid gap-3 desk:grid-cols-2">
        <FormField label={t("infra.node.joinMachine")} htmlFor="join-machine">
          <Select value={machineId} onValueChange={setMachineId}>
            <SelectTrigger id="join-machine">
              <SelectValue placeholder={available.length === 0 ? t("infra.node.noMachines") : t("infra.precheck.selectMachine")} />
            </SelectTrigger>
            <SelectContent>
              <SelectGroup>
                {available.map((machine) => (
                  <SelectItem key={machine.id} value={machine.id}>{machine.name} · {machine.arch}</SelectItem>
                ))}
              </SelectGroup>
            </SelectContent>
          </Select>
        </FormField>
        <FormField label={t("infra.node.joinRole")} htmlFor="join-role">
          <Select value={role} onValueChange={(next) => setRole(next as typeof role)}>
            <SelectTrigger id="join-role">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectGroup>
                <SelectItem value="worker">{t("infra.node.worker")}</SelectItem>
                <SelectItem value="control_plane">{t("infra.node.controlPlane")}</SelectItem>
              </SelectGroup>
            </SelectContent>
          </Select>
        </FormField>
      </div>
      <FormField label={t("infra.node.joinToken")} htmlFor="join-token" hint={t("infra.node.joinTokenHint")}>
        <Input id="join-token" type="password" value={joinToken} onChange={(event) => setJoinToken(event.target.value)} autoComplete="new-password" spellCheck={false} />
      </FormField>
      {failure ? <InfraError failure={failure} onRetry={() => void submit()} /> : null}
      {currentOp ? (
        <OperationProgress
          operation={currentOp}
          onRetry={() => void retry()}
          onCancel={() => void cancel()}
          cancelDisabled={cancelling}
        />
      ) : null}
      {available.length === 0 ? (
        <div className="flex items-center gap-2 text-tiny text-ink-3">
          <AlertTriangle className="ic h-3.5 w-3.5" aria-hidden="true" />
          {t("infra.node.noMachines")}
        </div>
      ) : null}
    </Modal>
  );
}

