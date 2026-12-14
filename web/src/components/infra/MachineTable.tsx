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

/**
 * Machine cards: daemon state, tools, bound agents, cluster nodes and version.
 * The card opens the machine detail; tools open their own detail; selection starts a batch update.
 */
export function MachineTable({
  machines,
  agents,
  nodes,
  updateTarget,
  onChanged,
}: {
  machines: Machine[];
  agents: Agent[];
  nodes: ClusterNode[];
  updateTarget?: { target_version: string; min_daemon_version?: string; artifact_available: boolean } | null;
  onChanged: () => void;
}) {
  const { t } = useI18n();
  const session = useSession();
  const view = useModuleViewMode();
  const canManage = session.can("infra.machine.connect");
  const canRename = session.can("infra.machine.rename");
  const canShell = session.can("infra.machine.shell");
  const [detail, setDetail] = useState<{ machine: Machine; tool: MachineTool } | null>(null);
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [updating, setUpdating] = useState<Machine[] | null>(null);
  const [terminalMachine, setTerminalMachine] = useState<Machine | null>(null);
  const [renamingMachine, setRenamingMachine] = useState<Machine | null>(null);

  const targetVersion = updateTarget?.target_version;
  // Batch update only applies to machines whose Daemon updates itself.
  const selectable = useMemo(
    () =>
      machines.filter(
        (machine) =>
          !machine.registrations?.some((registration) => registration.state === "revoked") &&
          managesOwnDaemon(machine),
      ),
    [machines],
  );
  const selectedMachines = useMemo(
    () => machines.filter((machine) => selected.has(machine.id)),
    [machines, selected],
  );
  const toggle = (machineId: string, next: boolean) => {
    setSelected((current) => {
      const copy = new Set(current);
      if (next) copy.add(machineId);
      else copy.delete(machineId);
      return copy;
    });
  };
  const allSelected = selectable.length > 0 && selectable.every((machine) => selected.has(machine.id));
  // Only machines that support managed updates and are behind the target version can be updated.
  const updatableSelected = selectedMachines.filter(
    (machine) => managesOwnDaemon(machine) && Boolean(targetVersion) && isBelow(machine.daemon_version, targetVersion),
  ).length;

  const nodesByMachine = useMemo(() => {
    const map = new Map<string, ClusterNode[]>();
    for (const node of nodes) {
      if (!node.machine_id) continue;
      map.set(node.machine_id, [...(map.get(node.machine_id) ?? []), node]);
    }
    return map;
  }, [nodes]);

  const agentsByMachine = useMemo(() => {
    const map = new Map<string, Agent[]>();
    for (const agent of agents) {
      if (!agent.machine_id) continue;
      map.set(agent.machine_id, [...(map.get(agent.machine_id) ?? []), agent]);
    }
    return map;
  }, [agents]);

  return (
    <TooltipProvider delayDuration={200}>
      {machines.map((machine) => {
          const revoked = machine.registrations?.some((registration) => registration.state === "revoked");
          const boundAgents = agentsByMachine.get(machine.id) ?? [];
          const machineNodes = nodesByMachine.get(machine.id) ?? [];
          const isSelected = selected.has(machine.id);
          const canUpdate =
            canManage &&
            !revoked &&
            Boolean(targetVersion) &&
            updateTarget?.artifact_available !== false &&
            managesOwnDaemon(machine) &&
            isBelow(machine.daemon_version, targetVersion);

          return (
            <div key={machine.id} className="group relative h-full min-w-0">
              <MachineCard
                machine={machine}
                boundAgents={boundAgents}
                machineNodes={machineNodes}
                versionCell={
                  <MachineVersionCell
                    machine={machine}
                    target={targetVersion}
                    minVersion={updateTarget?.min_daemon_version}
                  />
                }
                extraFooterActions={
                  <>
                    {canRename && !revoked ? (
                      <Button
                        size="icon-xs"
                        variant="ghost"
                        className="console-icon-pill pointer-events-auto relative z-30 size-7 rounded-full"
                        aria-label={t("infra.machine.rename")}
                        title={t("infra.machine.rename")}
                        onClick={() => setRenamingMachine(machine)}
                      >
                        <Pencil className="ic h-3.5 w-3.5" aria-hidden="true" />
                      </Button>
                    ) : null}
                    {canShell && !revoked && machine.daemon_state === "online" ? (
                      <Button
                        size="icon-xs"
                        variant="ghost"
                        className="console-icon-pill pointer-events-auto relative z-30 size-7 rounded-full"
                        aria-label={t("terminal.open")}
                        title={t("terminal.open")}
                        onClick={() => setTerminalMachine(machine)}
                      >
                        <TerminalSquare className="ic h-3.5 w-3.5" aria-hidden="true" />
                      </Button>
                    ) : null}
                    {canUpdate ? (
                      <Button
                        size="icon-xs"
                        variant="ghost"
                        className="console-icon-pill pointer-events-auto relative z-30 size-7 rounded-full"
                        aria-label={t("infra.machine.update.actionTo", { version: targetVersion ?? "" })}
                        title={t("infra.machine.update.actionTo", { version: targetVersion ?? "" })}
                        onClick={() => setUpdating([machine])}
                      >
                        <Download className="ic h-3.5 w-3.5" aria-hidden="true" />
                      </Button>
                    ) : null}
                  </>
                }
                onOpenTool={(tool) => setDetail({ machine, tool })}
                onProbed={onChanged}
              />
              {canManage && !revoked && managesOwnDaemon(machine) && view === "cards" ? (
                <span
                  className={cn(
                    "absolute right-3.5 top-3.5 z-30 flex items-center",
                    isSelected
                      ? "opacity-100"
                      : "opacity-100 desk:opacity-0 desk:group-hover:opacity-100 desk:group-focus-within:opacity-100 [@media(hover:none)]:opacity-95",
                  )}
                >
                  <Checkbox
                    aria-label={t("infra.machine.select", { name: machine.name })}
                    checked={isSelected}
                    onCheckedChange={(value) => toggle(machine.id, value === true)}
                    className="pointer-events-auto transition-opacity duration-150"
                  />
                </span>
              ) : null}
            </div>
          );
        })}

      {detail ? <RuntimeDetailDialog machine={detail.machine} tool={detail.tool} onClose={() => setDetail(null)} /> : null}

      <TerminalSheet
        open={Boolean(terminalMachine)}
        onOpenChange={(open) => {
          if (!open) setTerminalMachine(null);
        }}
        target={terminalMachine ? `machine/${terminalMachine.id}` : ""}
        label={terminalMachine?.name ?? ""}
      />

      {renamingMachine ? (
        <MachineRenameDialog
          machine={renamingMachine}
          onClose={() => setRenamingMachine(null)}
          onRenamed={onChanged}
        />
      ) : null}

      {canManage && selected.size > 0
        ? createPortal(
            <div
              role="region"
              aria-label={t("infra.machine.update.selected", { count: selected.size })}
              className="fixed inset-x-4 bottom-4 z-40 mx-auto flex max-w-[680px] animate-rise flex-wrap items-center gap-2 rounded-xl border border-line bg-surface px-3 py-2 shadow-lg motion-reduce:animate-none"
            >
              <button
                type="button"
                onClick={() => setSelected(allSelected ? new Set() : new Set(selectable.map((machine) => machine.id)))}
                className="inline-flex items-center gap-2 rounded-xs text-mini text-ink-2 transition-colors duration-150 hover:text-ink focus-visible:outline-none focus-visible:shadow-ring"
              >
                <span className="grid h-5 min-w-5 place-items-center rounded-full bg-brand-solid px-1.5 text-[11px] font-semibold leading-none text-on-brand">
                  {selected.size}
                </span>
                {t("infra.machine.update.selected", { count: selected.size })}
              </button>
              <span className="flex-1" />
              <Button size="sm" variant="ghost" onClick={() => setSelected(new Set())}>
                {t("common.cancel")}
              </Button>
              <Button
                size="sm"
                variant="primary"
                disabled={!targetVersion || updateTarget?.artifact_available === false || updatableSelected === 0}
                title={
                  updateTarget?.artifact_available === false
                    ? t("infra.machine.update.unavailable")
                    : updatableSelected === 0
                      ? t("infra.machine.update.nothingToUpdate")
                      : undefined
                }
                onClick={() => setUpdating(selectedMachines)}
              >
                <Download className="ic h-3.5 w-3.5" aria-hidden="true" />
                {targetVersion
                  ? t("infra.machine.update.actionTo", { version: targetVersion })
                  : t("infra.machine.update.action")}
              </Button>
            </div>,
            document.body,
          )
        : null}

      {updating && targetVersion ? (
        <DaemonUpdateDialog
          machines={updating}
          targetVersion={targetVersion}
          canForce={canManage}
          onClose={() => setUpdating(null)}
          onDone={() => {
            setSelected(new Set());
            onChanged();
          }}
        />
      ) : null}
    </TooltipProvider>
  );
}
