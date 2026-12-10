import { useEffect, useRef, useState } from "react";
import { ChevronDown, ChevronUp, Server } from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { StatusDot } from "@/components/ui/pill";
import { Segmented } from "@/components/ui/segmented";
import { Sheet, SheetContent, SheetFooter, SheetHeader, SheetTitle } from "@/components/ui/sheet";
import { useToast } from "@/components/ui/toast";
import { useMachines, type ResourceState } from "@/hooks/useCatalog";
import type { Machine } from "@/lib/catalog";
import { ApiFailure } from "@/lib/errors";
import { BUILD_STRATEGY_KEY, setBuildTarget, type BuildStrategy, type BuildTarget } from "@/lib/delivery";
import { useI18n } from "@/lib/i18n";
import { useSession } from "@/lib/session";
import { cn } from "@/lib/cn";

function isMachineRevoked(machine: Machine, workspaceId: string | null | undefined): boolean {
  const reg = workspaceId
    ? machine.registrations?.find((item) => item.workspace_id === workspaceId)
    : machine.registrations?.[0];
  if (reg) return reg.state === "revoked";
  return Boolean(machine.revocation_reason);
}

/** Workspace build target trigger chip shown in the apps toolbar. */
export function BuildTargetChip({ target, onOpen }: { target: ResourceState<BuildTarget>; onOpen: () => void }) {
  const { t } = useI18n();
  const machines = target.data?.machines ?? [];
  const configured = machines.length > 0;
  const online = machines.some((machine) => machine.daemon_state === "online");
  const summary = configured
    ? t("apps.buildTarget.summary", {
        count: machines.length,
        strategy: t(BUILD_STRATEGY_KEY[target.data?.strategy ?? "auto"]),
      })
    : t("apps.buildTarget.unset");

  return (
    <button
      type="button"
      onClick={onOpen}
      className={cn(
        "inline-flex h-8 max-w-[210px] flex-none items-center gap-1.5 rounded-sm border px-2.5 text-mini transition-colors duration-150",
        configured
          ? "border-line bg-surface text-ink-2 hover:border-line-2"
          : "border-warn-line bg-warn-bg text-warn hover:brightness-[0.98]",
      )}
    >
      <Server className="ic h-3.5 w-3.5 flex-none" aria-hidden="true" />
      <span className="min-w-0 truncate">{summary}</span>
      {configured ? <StatusDot tone={online ? "ok" : "off"} /> : null}
    </button>
  );
}

/** Side sheet for selecting workspace build executor machines and scheduling strategy. */
export function BuildTargetSheet({
  target,
  open,
  onClose,
}: {
  target: ResourceState<BuildTarget>;
  open: boolean;
  onClose: () => void;
}) {
  const { t } = useI18n();
  const session = useSession();
  const { toast } = useToast();
  const machinesState = useMachines(session.config);
  const [strategy, setStrategy] = useState<BuildStrategy>("auto");
  const [selected, setSelected] = useState<string[]>([]);
  const [saving, setSaving] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);

  const hydrated = useRef(false);
  useEffect(() => {
    if (!open) {
      hydrated.current = false;
      return;
    }
    if (hydrated.current || target.loading) return;
    hydrated.current = true;
    setStrategy(target.data?.strategy ?? "auto");
    setSelected((target.data?.machines ?? []).filter((machine) => !machine.revoked).map((machine) => machine.machine_id));
    setFailure(null);
  }, [open, target.loading, target.data]);

  const machines = (machinesState.data ?? []).filter(
    (machine) => !isMachineRevoked(machine, session.config.workspaceId),
  );
  const activeMachineIds = new Set(machines.map((machine) => machine.id));
  const ordered = strategy !== "auto";
  const movable = ordered && selected.length > 1;

  const toggle = (id: string) => {
    setSelected((current) => (current.includes(id) ? current.filter((item) => item !== id) : [...current, id]));
  };

  const move = (index: number, delta: number) => {
    setSelected((current) => {
      const next = [...current];
      const targetIndex = index + delta;
      if (targetIndex < 0 || targetIndex >= next.length) return current;
      const item = next[index];
      const swap = next[targetIndex];
      if (item !== undefined && swap !== undefined) {
        next[index] = swap;
        next[targetIndex] = item;
      }
      return next;
    });
  };

  const save = async () => {
    setSaving(true);
    setFailure(null);
    try {
      const machineIds = selected.filter((id) => activeMachineIds.has(id));
      await setBuildTarget(session.config, session.config.workspaceId ?? "", { strategy, machine_ids: machineIds });
      target.reload();
      toast({ message: t("apps.buildTarget.saved") });
      onClose();
    } catch (error) {
      setFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setSaving(false);
    }
  };

  const orderedMachines = [
    ...selected.map((id) => machines.find((m) => m.id === id)).filter((m): m is NonNullable<typeof m> => Boolean(m)),
    ...machines.filter((m) => !selected.includes(m.id)),
  ];

  return (
    <Sheet open={open} onOpenChange={(next) => (!next ? onClose() : undefined)}>
      <SheetContent className="flex w-full flex-col gap-0 p-0 desk:w-[min(94vw,460px)]">
        <SheetHeader className="border-b border-line px-4 pb-3.5 pt-[calc(1rem+var(--safe-top))] desk:px-5 desk:py-4">
          <SheetTitle>{t("apps.buildTarget.title")}</SheetTitle>
        </SheetHeader>

        <div className="flex flex-1 flex-col gap-4 overflow-y-auto px-4 py-4 pb-[calc(1rem+var(--safe-bottom))] desk:px-5">
          <Segmented<BuildStrategy>
            value={strategy}
            onValueChange={setStrategy}
            size="sm"
            label={t("apps.buildTarget.strategy")}
            options={[
              { value: "auto", label: t("apps.buildTarget.strategyAuto") },
              { value: "round_robin", label: t("apps.buildTarget.strategyRoundRobin") },
              { value: "preferred", label: t("apps.buildTarget.strategyPreferred") },
            ]}
          />

          <div className="flex flex-col gap-1.5">
            {orderedMachines.map((machine) => {
              const checked = selected.includes(machine.id);
              const selectedIdx = selected.indexOf(machine.id);
              return (
                <div
                  key={machine.id}
                  className={cn(
                    "flex items-center gap-3 rounded-lg border px-3 py-2.5 transition-colors duration-150",
                    checked ? "border-brand-300 bg-surface" : "border-line bg-surface-2/40",
                  )}
                >
                  <Checkbox
                    id={`bt-${machine.id}`}
                    aria-label={machine.name}
                    checked={checked}
                    onCheckedChange={() => toggle(machine.id)}
                  />
                  <label htmlFor={`bt-${machine.id}`} className="flex min-w-0 flex-1 cursor-pointer items-center gap-2">
                    <StatusDot tone={machine.daemon_state === "online" ? "ok" : "off"} />
                    <span className="truncate text-body font-medium text-ink">{machine.name}</span>
                    <span className="ml-auto font-mono text-micro text-ink-4">
                      {[machine.os, machine.arch].filter(Boolean).join("/")}
                    </span>
                  </label>
                  {movable && checked ? (
                    <div className="flex items-center gap-0.5">
                      <Button
                        size="icon-xs"
                        variant="ghost"
                        disabled={selectedIdx === 0}
                        onClick={() => move(selectedIdx, -1)}
                        aria-label={t("apps.buildTarget.moveUp")}
                      >
                        <ChevronUp className="h-3.5 w-3.5" />
                      </Button>
                      <Button
                        size="icon-xs"
                        variant="ghost"
                        disabled={selectedIdx === selected.length - 1}
                        onClick={() => move(selectedIdx, 1)}
                        aria-label={t("apps.buildTarget.moveDown")}
                      >
                        <ChevronDown className="h-3.5 w-3.5" />
                      </Button>
                    </div>
                  ) : null}
                </div>
              );
            })}
          </div>

          {failure ? <ErrorNotice failure={failure} /> : null}
        </div>

        <SheetFooter className="border-t border-line px-5 py-3">
          <Button variant="ghost" onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button variant="primary" disabled={saving} onClick={() => void save()}>
            {t("common.save")}
          </Button>
        </SheetFooter>
      </SheetContent>
    </Sheet>
  );
}
