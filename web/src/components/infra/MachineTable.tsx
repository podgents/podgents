import { useMemo, useState } from "react";
import { createPortal } from "react-dom";
import { Download, Pencil, TerminalSquare } from "lucide-react";

import { MachineCard } from "@/components/console/widgets/InfraWidgets";
import { useModuleViewMode } from "@/components/shell/ModulePage";
import { TerminalSheet } from "@/components/terminal/TerminalSheet";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { TooltipProvider } from "@/components/ui/tooltip";
import { useI18n } from "@/lib/i18n";
import type { Agent, Machine, MachineTool } from "@/lib/catalog";
import type { ClusterNode } from "@/lib/infra";
import { useSession } from "@/lib/session";
import { cn } from "@/lib/cn";
import { RuntimeDetailDialog } from "./RuntimeDetail";
import { DaemonUpdateDialog, MachineVersionCell, isBelow, managesOwnDaemon } from "./DaemonUpdate";
import { MachineRenameDialog } from "./MachineDetail";
import { ActionIcon } from "./primitives";

function groupByMachine<T extends { machine_id?: string | null }>(items: T[]): Map<string, T[]> {
  const map = new Map<string, T[]>();
  for (const item of items) {
    if (!item.machine_id) continue;
    const list = map.get(item.machine_id);
    if (list) list.push(item); else map.set(item.machine_id, [item]);
  }
  return map;
}

const ACTION_BTN = "console-icon-pill pointer-events-auto relative z-30 size-7 rounded-full";

/** Machine collection grid/list with runtime tool inspection, quick shell/rename, and batch daemon updates. */
export function MachineTable({ machines, agents, nodes, updateTarget, onChanged }: {
  machines: Machine[]; agents: Agent[]; nodes: ClusterNode[];
  updateTarget?: { target_version: string; min_daemon_version?: string; artifact_available: boolean } | null;
  onChanged: () => void;
}) {
  const { t } = useI18n(), session = useSession(), view = useModuleViewMode();
  const canManage = session.can("infra.machine.connect"), canRename = session.can("infra.machine.rename"), canShell = session.can("infra.machine.shell");

  const [detail, setDetail] = useState<{ machine: Machine; tool: MachineTool } | null>(null);
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [updating, setUpdating] = useState<Machine[] | null>(null);
  const [terminalMachine, setTerminalMachine] = useState<Machine | null>(null);
  const [renamingMachine, setRenamingMachine] = useState<Machine | null>(null);

  const targetVersion = updateTarget?.target_version;
  const selectable = useMemo(() => machines.filter((m) => !m.registrations?.some((r) => r.state === "revoked") && managesOwnDaemon(m)), [machines]);
  const selectedMachines = useMemo(() => machines.filter((m) => selected.has(m.id)), [machines, selected]);
  const nodesByMachine = useMemo(() => groupByMachine(nodes), [nodes]);
  const agentsByMachine = useMemo(() => groupByMachine(agents), [agents]);
  const allSelected = selectable.length > 0 && selectable.every((m) => selected.has(m.id));
  const updatableSelected = selectedMachines.filter((m) => managesOwnDaemon(m) && Boolean(targetVersion) && isBelow(m.daemon_version, targetVersion)).length;

  return (
    <TooltipProvider delayDuration={200}>
      {machines.map((machine) => {
        const revoked = machine.registrations?.some((r) => r.state === "revoked"), isSelected = selected.has(machine.id);
        const canUpdate = canManage && !revoked && Boolean(targetVersion) && updateTarget?.artifact_available !== false && managesOwnDaemon(machine) && isBelow(machine.daemon_version, targetVersion);
        return (
          <div key={machine.id} className="group relative h-full min-w-0">
            <MachineCard
              machine={machine} boundAgents={agentsByMachine.get(machine.id) ?? []} machineNodes={nodesByMachine.get(machine.id) ?? []}
              versionCell={<MachineVersionCell machine={machine} target={targetVersion} minVersion={updateTarget?.min_daemon_version} />}
              extraFooterActions={<>
                {canRename && !revoked ? <ActionIcon icon={Pencil} label={t("infra.machine.rename")} className={ACTION_BTN} onClick={() => setRenamingMachine(machine)} /> : null}
                {canShell && !revoked && machine.daemon_state === "online" ? <ActionIcon icon={TerminalSquare} label={t("terminal.open")} className={ACTION_BTN} onClick={() => setTerminalMachine(machine)} /> : null}
                {canUpdate ? <ActionIcon icon={Download} label={t("infra.machine.update.actionTo", { version: targetVersion ?? "" })} className={ACTION_BTN} onClick={() => setUpdating([machine])} /> : null}
              </>}
              onOpenTool={(tool) => setDetail({ machine, tool })} onProbed={onChanged}
            />
            {canManage && !revoked && managesOwnDaemon(machine) && view === "cards" ? (
              <span className={cn("absolute right-3.5 top-3.5 z-30 flex items-center", isSelected ? "opacity-100" : "opacity-100 desk:opacity-0 desk:group-hover:opacity-100 desk:group-focus-within:opacity-100 [@media(hover:none)]:opacity-95")}>
                <Checkbox aria-label={t("infra.machine.select", { name: machine.name })} checked={isSelected} onCheckedChange={(v) => setSelected((c) => { const n = new Set(c); if (v === true) n.add(machine.id); else n.delete(machine.id); return n; })} className="pointer-events-auto transition-opacity duration-150" />
              </span>
            ) : null}
          </div>
        );
      })}

      {detail ? <RuntimeDetailDialog machine={detail.machine} tool={detail.tool} onClose={() => setDetail(null)} /> : null}
      <TerminalSheet open={Boolean(terminalMachine)} onOpenChange={(o) => !o && setTerminalMachine(null)} target={terminalMachine ? `machine/${terminalMachine.id}` : ""} label={terminalMachine?.name ?? ""} />
      {renamingMachine ? <MachineRenameDialog machine={renamingMachine} onClose={() => setRenamingMachine(null)} onRenamed={onChanged} /> : null}

      {canManage && selected.size > 0 ? createPortal(
        <div role="region" aria-label={t("infra.machine.update.selected", { count: selected.size })} className="fixed inset-x-4 bottom-4 z-40 mx-auto flex max-w-[680px] animate-rise flex-wrap items-center gap-2 rounded-xl border border-line bg-surface px-3 py-2 shadow-lg motion-reduce:animate-none">
          <button type="button" onClick={() => setSelected(allSelected ? new Set() : new Set(selectable.map((m) => m.id)))} className="inline-flex items-center gap-2 rounded-xs text-mini text-ink-2 transition-colors duration-150 hover:text-ink focus-visible:outline-none focus-visible:shadow-ring">
            <span className="grid h-5 min-w-5 place-items-center rounded-full bg-brand-solid px-1.5 text-[11px] font-semibold leading-none text-on-brand">{selected.size}</span>
            {t("infra.machine.update.selected", { count: selected.size })}
          </button>
          <span className="flex-1" />
          <Button size="sm" variant="ghost" onClick={() => setSelected(new Set())}>{t("common.cancel")}</Button>
          <Button size="sm" variant="primary" disabled={!targetVersion || updateTarget?.artifact_available === false || updatableSelected === 0} title={updateTarget?.artifact_available === false ? t("infra.machine.update.unavailable") : updatableSelected === 0 ? t("infra.machine.update.nothingToUpdate") : undefined} onClick={() => setUpdating(selectedMachines)}>
            <Download className="ic h-3.5 w-3.5" aria-hidden="true" />{targetVersion ? t("infra.machine.update.actionTo", { version: targetVersion }) : t("infra.machine.update.action")}
          </Button>
        </div>,
        document.body,
      ) : null}

      {updating && targetVersion ? <DaemonUpdateDialog machines={updating} targetVersion={targetVersion} canForce={canManage} onClose={() => setUpdating(null)} onDone={() => { setSelected(new Set()); onChanged(); }} /> : null}
    </TooltipProvider>
  );
}
